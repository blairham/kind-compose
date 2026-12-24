// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/pkg/plugin"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// The test binary is also the fake provider: go-plugin launches it with the
// handshake cookie set, and TestMain serves fakeProvider instead of running
// tests. FAKE_* variables, inherited from the test, steer it, and it appends
// the name of every call it answers to $FAKE_LOG.
func TestMain(m *testing.M) {
	if plugin.Launched() && os.Getenv("FAKE_LOG") != "" {
		plugin.Serve(&fakeProvider{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type fakeProvider struct {
	targetv1.UnimplementedTargetProviderServer
}

func record(call string, c *targetv1.Common, extra string) {
	f, err := os.OpenFile(os.Getenv("FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()                                                                       //nolint:errcheck // test log
	fmt.Fprintf(f, "%s dry=%t target=%s %s\n", call, c.GetDryRun(), c.GetTarget(), extra) //nolint:errcheck // test log
}

func (fakeProvider) Configure(_ context.Context, r *targetv1.ConfigureRequest) (*targetv1.ConfigureResponse, error) {
	record("Configure", r.GetCommon(), "")
	return &targetv1.ConfigureResponse{
		Handles:         []string{cmp.Or(os.Getenv("FAKE_HANDLE"), "remote")},
		VclusterInstall: os.Getenv("FAKE_VCLUSTER") != "",
		Warnings:        []string{"a fake provider"},
		OutputPrefix:    os.Getenv("FAKE_PREFIX"),
		Outputs:         fakeOutputs(),
		Provided:        fakeProvided(),
	}, nil
}

// fakeProvided are FAKE_PROVIDED: a JSON object of services, each with
// "capabilities" (capability to the outputs it guarantees), "outputs", and
// optionally "guaranteedSecrets" (capability to the secrets it guarantees)
// and "secrets" (name to a SecretRef).
func fakeProvided() map[string]*targetv1.ProvidedService {
	var in map[string]struct {
		Capabilities      map[string][]string `json:"capabilities"`
		Outputs           map[string]string   `json:"outputs"`
		GuaranteedSecrets map[string][]string `json:"guaranteedSecrets"`
		Secrets           map[string]struct {
			Namespace string   `json:"namespace"`
			Name      string   `json:"name"`
			Keys      []string `json:"keys"`
		} `json:"secrets"`
	}
	if json.Unmarshal([]byte(os.Getenv("FAKE_PROVIDED")), &in) != nil {
		return nil
	}
	out := map[string]*targetv1.ProvidedService{}
	for name, s := range in {
		ps := &targetv1.ProvidedService{Capabilities: map[string]*targetv1.Capability{}, Outputs: s.Outputs}
		for c, outs := range s.Capabilities {
			ps.Capabilities[c] = &targetv1.Capability{Outputs: outs, Secrets: s.GuaranteedSecrets[c]}
		}
		for k, r := range s.Secrets {
			if ps.Secrets == nil {
				ps.Secrets = map[string]*targetv1.SecretRef{}
			}
			ps.Secrets[k] = &targetv1.SecretRef{Namespace: r.Namespace, Name: r.Name, Keys: r.Keys}
		}
		out[name] = ps
	}
	return out
}

// fakeOutputs are FAKE_OUTPUTS, name=value pairs separated by spaces.
func fakeOutputs() map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Fields(os.Getenv("FAKE_OUTPUTS")) {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

// Describe answers FAKE_DESCRIBE, a DescribeResponse in protojson; without
// it the fake implements no Describe.
func (fakeProvider) Describe(_ context.Context, r *targetv1.DescribeRequest) (*targetv1.DescribeResponse, error) {
	record("Describe", r.GetCommon(), "")
	raw := os.Getenv("FAKE_DESCRIBE")
	if raw == "" {
		return nil, status.Error(codes.Unimplemented, "no Describe")
	}
	d := &targetv1.DescribeResponse{}
	return d, protojson.Unmarshal([]byte(raw), d)
}

func (fakeProvider) Ensure(r *targetv1.EnsureRequest, s grpc.ServerStreamingServer[targetv1.Event]) error {
	record("Ensure", r.GetCommon(), "create="+r.GetCreate().String())
	if os.Getenv("FAKE_ENSURE") == "notfound" {
		return status.Error(codes.NotFound, "no cluster, and told not to create one")
	}
	if err := s.Send(
		&targetv1.Event{Event: &targetv1.Event_Progress{Progress: &targetv1.Progress{Line: "Cluster fake  Ready"}}},
	); err != nil {
		return err
	}
	own := targetv1.Ownership_OWNERSHIP_SHARED
	if os.Getenv("FAKE_OWNED") != "" {
		own = targetv1.Ownership_OWNERSHIP_OWNED
	}
	return s.Send(&targetv1.Event{Event: &targetv1.Event_Result{Result: &targetv1.EnsureResult{Cluster: &targetv1.Cluster{
		Id: "fake-1", Kubeconfig: os.Getenv("FAKE_KUBECONFIG"), Context: "fake", Ownership: own,
		Handle: &targetv1.Cluster_Remote{Remote: &targetv1.RemoteHandle{}},
	}}}})
}

func (fakeProvider) Install(r *targetv1.InstallRequest, _ grpc.ServerStreamingServer[targetv1.Event]) error {
	record("Install", r.GetCommon(), "into="+r.GetInto().GetContext()+"/"+r.GetInto().GetNamespace())
	return nil
}

func (fakeProvider) Uninstall(r *targetv1.UninstallRequest, _ grpc.ServerStreamingServer[targetv1.Event]) error {
	record("Uninstall", r.GetCommon(), "into="+r.GetInto().GetContext()+"/"+r.GetInto().GetNamespace())
	return nil
}

func (fakeProvider) Delete(r *targetv1.DeleteRequest, _ grpc.ServerStreamingServer[targetv1.Event]) error {
	record("Delete", r.GetCommon(), "cluster="+r.GetCluster().GetId())
	if os.Getenv("FAKE_DELETE") == "fail" {
		return status.Error(codes.Unavailable, "the cluster's API server is unreachable")
	}
	return nil
}

// testProviders resolves every provider to this test binary.
type testProviders struct{ t *testing.T }

func (p testProviders) Provider(context.Context, string) (ProviderBinary, error) {
	d, err := FileDigest(os.Args[0])
	if err != nil {
		p.t.Fatal(err)
	}
	return ProviderBinary{
		Address: "ghcr.io/blairham/kind-compose/provider/fake",
		Version: "0.1.0",
		Path:    os.Args[0],
		Digest:  d,
	}, nil
}

func (testProviders) Env() []string { return nil }

// providerFixture is a provider target whose fake provider hands back a
// remote cluster: a stub API server that answers the version check.
type providerFixture struct {
	p   *Provider
	log string
}

func newProviderFixture(t *testing.T, cfg config.Target) providerFixture {
	t.Helper()
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"major":"1","minor":"33","gitVersion":"v1.33.0"}`))
	}))
	t.Cleanup(api.Close)
	kc := filepath.Join(t.TempDir(), "kubeconfig")
	body := "apiVersion: v1\nkind: Config\nclusters:\n- name: fake\n  cluster: {server: " + api.URL + "}\n" +
		"contexts:\n- name: fake\n  context: {cluster: fake, user: fake}\nusers:\n- name: fake\n  user: {token: x}\ncurrent-context: fake\n"
	if err := os.WriteFile(kc, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_LOG", log)
	t.Setenv("FAKE_KUBECONFIG", kc)
	t.Setenv("FAKE_OWNED", "")
	t.Setenv("FAKE_ENSURE", "")
	t.Setenv("FAKE_VCLUSTER", "")
	t.Setenv("FAKE_HANDLE", "")
	t.Setenv("FAKE_PREFIX", "")
	t.Setenv("FAKE_OUTPUTS", "")
	t.Setenv("FAKE_DESCRIBE", "")
	t.Setenv("FAKE_DELETE", "")
	cfg.Provider, cfg.ProviderConfig = "fake", "/project/fake.yml"
	p, err := NewProvider("shop", "local", cfg, testProviders{t})
	if err != nil {
		t.Fatal(err)
	}
	return providerFixture{p: p, log: log}
}

// calls returns, and forgets, the calls the provider has answered.
func (f providerFixture) calls(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(f.log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.log); err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func wantCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("calls:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Fatalf("call %d = %q, want %q", i+1, got[i], want[i])
		}
	}
}

func TestProviderUpInstallsIntoTheProjectNamespaceAndRecords(t *testing.T) {
	f := newProviderFixture(t, config.Target{Namespace: "shop-ns"})
	var w bytes.Buffer
	c, err := f.p.Up(t.Context(), &w, Requirements{Create: config.CreateNever})
	if err != nil {
		t.Fatal(err)
	}
	if c.Context != "fake" || c.Namespace != "shop-ns" {
		t.Fatalf("cluster = %s/%s, want the handle's context and the target's namespace", c.Context, c.Namespace)
	}
	wantCalls(t, f.calls(t),
		"Configure dry=false target=local",
		"Ensure dry=false target=local create=CREATE_NEVER",
		"Install dry=false target=local into=fake/shop-ns")
	if strings.Contains(w.String(), `"@level"`) {
		t.Errorf("go-plugin's own log reached the output:\n%s", w.String())
	}
	if !strings.Contains(w.String(), "Cluster fake  Ready") || !strings.Contains(w.String(), "Warning: a fake provider") {
		t.Fatalf("the provider's progress and warnings were not shown:\n%s", w.String())
	}

	// Every later command works from the record; only up calls Ensure.
	again, err := NewProvider("shop", "local", f.p.cfg, testProviders{t})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("Connect called the provider: %v", got)
	}
	if !strings.Contains(again.Describe(), "provider fake") {
		t.Fatalf("Describe = %q", again.Describe())
	}
}

func TestProviderDownLeavesTheProviderAlone(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	t.Setenv("FAKE_OWNED", "1")
	if _, err := f.p.Up(t.Context(), discard(), Requirements{}); err != nil {
		t.Fatal(err)
	}
	f.calls(t)
	if err := f.p.Down(t.Context(), discard(), DownRequest{}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("plain down called the provider: %v", got)
	}
	if _, err := os.Stat(f.p.statePath()); err != nil {
		t.Fatalf("plain down dropped the record: %v", err)
	}
}

func TestProviderDownVolumes(t *testing.T) {
	for _, owned := range []bool{true, false} {
		t.Run(fmt.Sprintf("owned=%t", owned), func(t *testing.T) {
			f := newProviderFixture(t, config.Target{})
			if owned {
				t.Setenv("FAKE_OWNED", "1")
			}
			if _, err := f.p.Up(t.Context(), discard(), Requirements{}); err != nil {
				t.Fatal(err)
			}
			f.calls(t)
			if err := f.p.Down(t.Context(), discard(), DownRequest{Volumes: true}); err != nil {
				t.Fatal(err)
			}
			want := []string{"Uninstall dry=false target=local into=fake/shop"}
			if owned {
				want = append(want, "Delete dry=false target=local cluster=fake-1")
			}
			wantCalls(t, f.calls(t), want...)
			if _, err := os.Stat(f.p.dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("down -v left the target's state: %v", err)
			}
		})
	}
}

// A kind handle's inner down -v removes the project's state directory, which
// holds the provider target's record (#129). A Delete that fails after it
// must leave the record, so down -v can be run again until Delete succeeds.
func TestProviderDownVolumesRetriesAFailedDelete(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	t.Setenv("FAKE_DELETE", "fail")
	// A docker with no containers: the shared kind cluster's node and its
	// port proxy are already gone, so its down -v only removes state.
	fake := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(
		fake,
		[]byte("#!/bin/sh\necho \"Error: No such container: $*\" >&2\nexit 1\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	was := docker.Binary
	docker.Binary = fake
	t.Cleanup(func() { docker.Binary = was })

	bin, err := testProviders{t}.Provider(t.Context(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	c, err := protojson.Marshal(&targetv1.Cluster{
		Id: "fake-1", Ownership: targetv1.Ownership_OWNERSHIP_OWNED,
		Handle: &targetv1.Cluster_Kind{Kind: &targetv1.KindHandle{Name: "aws"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = f.p.writeState(
		&providerState{Binary: bin, Into: installedInto{Context: "kind-aws", Namespace: "shop"}, Cluster: c},
	)
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Dir(f.p.dir)
	if err = os.WriteFile(filepath.Join(project, "images.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	err = f.p.Down(t.Context(), discard(), DownRequest{Volumes: true})
	if err == nil || !strings.Contains(err.Error(), "Delete") {
		t.Fatalf("Down = %v, want Delete's failure", err)
	}
	wantCalls(t, f.calls(t), "Uninstall dry=false target=local", "Delete dry=false target=local cluster=fake-1")
	if _, err = os.Stat(f.p.statePath()); err != nil {
		t.Fatalf("a failed Delete lost the record, so down -v cannot be run again: %v", err)
	}
	if _, err = os.Stat(filepath.Join(project, "images.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the kind target's own state survived its down -v: %v", err)
	}

	// The retry is a new command, working only from the record.
	t.Setenv("FAKE_DELETE", "")
	again, err := NewProvider("shop", "local", f.p.cfg, testProviders{t})
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Down(t.Context(), discard(), DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f.calls(t), "Uninstall dry=false target=local", "Delete dry=false target=local cluster=fake-1")
	if _, err := os.Stat(project); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("down -v left the project's state: %v", err)
	}
}

func TestProviderDownRunsTheBinaryThatSetItUp(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	if _, err := f.p.Up(t.Context(), discard(), Requirements{}); err != nil {
		t.Fatal(err)
	}
	f.calls(t)
	// The recorded binary is gone: its digest no longer matches.
	s, err := f.p.readState()
	if err != nil || s == nil {
		t.Fatalf("no state: %v", err)
	}
	s.Binary.Digest = "sha256:0000"
	if err = f.p.writeState(s); err != nil {
		t.Fatal(err)
	}
	err = f.p.Down(t.Context(), discard(), DownRequest{Volumes: true})
	if err == nil || !strings.Contains(err.Error(), "0.1.0") ||
		!strings.Contains(err.Error(), "no longer on this machine") {
		t.Fatalf("Down = %v, want a refusal naming the version that set the target up", err)
	}
	if got := f.calls(t); len(got) != 0 {
		t.Fatalf("a different binary was run: %v", got)
	}
}

func TestProviderDryRunWithNoCluster(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	t.Setenv("FAKE_ENSURE", "notfound")
	_, err := f.p.Up(t.Context(), discard(), Requirements{DryRun: true})
	if !errors.Is(err, ErrNotRunning) {
		t.Fatalf("Up = %v, want ErrNotRunning", err)
	}
	wantCalls(t, f.calls(t), "Configure dry=true", "Ensure dry=true")
	if _, err := os.Stat(f.p.statePath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a dry run recorded state")
	}
}

func TestProviderRefusesVClusterItCannotInstallInto(t *testing.T) {
	f := newProviderFixture(t, config.Target{Isolation: config.IsolationVCluster})
	_, err := f.p.Up(t.Context(), discard(), Requirements{})
	if err == nil || !strings.Contains(err.Error(), "cannot install into a vcluster") {
		t.Fatalf("Up = %v, want a refusal", err)
	}
	wantCalls(t, f.calls(t), "Configure")
}

func TestProviderStateIsJSON(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	if _, err := f.p.Up(t.Context(), discard(), Requirements{}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.p.statePath())
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"binary", "cluster", "into"} {
		if _, ok := s[k]; !ok {
			t.Fatalf("state has no %q:\n%s", k, b)
		}
	}
}

func discard() *bytes.Buffer { return &bytes.Buffer{} }

// Render runs before up's Ensure, so before the first up a provider target
// renders as the handle Configure names: a kind cluster takes binds, a
// remote one does not.
func TestProviderRendersAsItsConfiguredHandleBeforeUp(t *testing.T) {
	for _, c := range []struct {
		handle string
		binds  bool
	}{{"kind", true}, {"remote", false}} {
		t.Run(c.handle, func(t *testing.T) {
			f := newProviderFixture(t, config.Target{})
			t.Setenv("FAKE_HANDLE", c.handle)
			var o render.Options
			f.p.RenderOptions(&o)
			if o.BindMounts != c.binds {
				t.Errorf("BindMounts = %v, want %v", o.BindMounts, c.binds)
			}
			f.p.RenderOptions(&o)
			wantCalls(t, f.calls(t), "Configure")
		})
	}
}

func TestProviderOutputs(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	t.Setenv("FAKE_PREFIX", "FAKE_")
	t.Setenv("FAKE_OUTPUTS", "FAKE_DB_ENDPOINT=db.fake.example FAKE_DB_PORT=5432")
	prefix, out, err := f.p.Outputs(t.Context())
	if err != nil || prefix != "FAKE_" || out["FAKE_DB_ENDPOINT"] != "db.fake.example" || len(out) != 2 {
		t.Fatalf("Outputs = %q %v %v", prefix, out, err)
	}
	wantCalls(t, f.calls(t), "Configure dry=true target=local")
	if _, _, err := f.p.Outputs(t.Context()); err != nil || len(f.calls(t)) != 0 {
		t.Errorf("a second Outputs asked the provider again (%v)", err)
	}

	for _, tc := range []struct{ prefix, outputs, want string }{
		{"FAKE_", "FAKE_A=1 OTHER_B=2", "outside its prefix FAKE_: OTHER_B"},
		{"fake_", "fake_A=1", `output prefix "fake_" is not upper case`},
		{"FAKE", "FAKE_A=1", `output prefix "FAKE" is not upper case ending in _`},
	} {
		f := newProviderFixture(t, config.Target{})
		t.Setenv("FAKE_PREFIX", tc.prefix)
		t.Setenv("FAKE_OUTPUTS", tc.outputs)
		if _, _, err := f.p.Outputs(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("prefix %q outputs %q: %v, want %q", tc.prefix, tc.outputs, err, tc.want)
		}
	}
}

// The services a provider offers fragments come from the same Configure as
// its outputs, and a capability guaranteeing an output the service lacks is
// the provider's error.
func TestProviderProvided(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	t.Setenv("FAKE_PROVIDED",
		`{"msk/events": {"capabilities": {"kafka": ["bootstrap"]}, "outputs": {"bootstrap": "b-1.events:9092"}}}`)
	got, err := f.p.Provided(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := got["msk/events"]
	if s.GetOutputs()["bootstrap"] != "b-1.events:9092" ||
		!slices.Equal(s.GetCapabilities()["kafka"].GetOutputs(), []string{"bootstrap"}) {
		t.Fatalf("Provided = %v", got)
	}
	wantCalls(t, f.calls(t), "Configure dry=true target=local")

	f = newProviderFixture(t, config.Target{})
	t.Setenv("FAKE_PROVIDED", `{"msk/events": {"capabilities": {"kafka": ["bootstrap"]}, "outputs": {}}}`)
	if _, err := f.p.Provided(t.Context()); err == nil ||
		!strings.Contains(err.Error(), "msk/events guarantees bootstrap for kafka and has no such output") {
		t.Fatalf("a guarantee with no output = %v", err)
	}
}

// A provided service's secrets are references to one key of a Secret in the
// project's namespace (#92): a guarantee with no such secret, a ref with no
// key or two, and one in another namespace are the provider's errors.
func TestProviderProvidedSecrets(t *testing.T) {
	const svc = `{"rds/orders": {"capabilities": {"postgres": ["host"]}, "outputs": {"host": "orders.example"}, ` +
		`"guaranteedSecrets": {"postgres": ["password"]}, "secrets": {"password": %s}}}`
	f := newProviderFixture(t, config.Target{})
	ns := f.p.Namespace()
	t.Setenv("FAKE_PROVIDED", fmt.Sprintf(svc, `{"namespace": "`+ns+`", "name": "orders", "keys": ["POSTGRES_PASSWORD"]}`))
	got, err := f.p.Provided(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := got["rds/orders"]
	if r := s.GetSecrets()["password"]; r.GetName() != "orders" ||
		!slices.Equal(s.GetCapabilities()["postgres"].GetSecrets(), []string{"password"}) {
		t.Fatalf("Provided = %v", got)
	}
	for want, ref := range map[string]string{
		"guarantees secret password for postgres and has no such secret": `null`,
		`names "orders" with keys [a b]; want a name and one key`:        `{"name": "orders", "keys": ["a", "b"]}`,
		`names "" with keys [a]; want a name and one key`:                `{"keys": ["a"]}`,
		"is in namespace elsewhere, not the project's " + ns:             `{"namespace": "elsewhere", "name": "orders", "keys": ["a"]}`,
	} {
		f := newProviderFixture(t, config.Target{})
		p := fmt.Sprintf(svc, ref)
		if ref == "null" {
			p = strings.Replace(p, `, "secrets": {"password": null}`, "", 1)
		}
		t.Setenv("FAKE_PROVIDED", p)
		if _, err := f.p.Provided(t.Context()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

// After Install, up compares the outputs with Describe: one that names an
// endpoint Describe does not report fails it.
func TestProviderUpChecksOutputsAgainstDescribe(t *testing.T) {
	const describe = `{"services":[` +
		`{"type":"rds","name":"orders","endpoints":[{"role":"primary","host":"orders.fake.example","port":3306}]},` +
		`{"type":"msk","name":"events","endpoints":[{"host":"b-1.events.example","port":9094},{"host":"b-2.events.example","port":9094}]},` +
		`{"type":"s3","name":"my.bucket"}]}`
	for _, tc := range []struct{ name, outputs, describe, want string }{
		{"agrees", "FAKE_DB=orders.fake.example FAKE_PORT=3306 FAKE_BOOT=b-1.events.example:9094,b-2.events.example:9094 FAKE_BUCKET=my.bucket", describe, ""},
		{"no Describe", "FAKE_DB=elsewhere.example", "", ""},
		{"wrong host", "FAKE_DB=order.fake.example", describe, "FAKE_DB names order.fake.example, which Describe does not report"},
		{"wrong port", "FAKE_BOOT=b-1.events.example:9092", describe, "FAKE_BOOT names b-1.events.example:9092, but Describe reports port [9094]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newProviderFixture(t, config.Target{})
			t.Setenv("FAKE_PREFIX", "FAKE_")
			t.Setenv("FAKE_OUTPUTS", tc.outputs)
			t.Setenv("FAKE_DESCRIBE", tc.describe)
			_, err := f.p.Up(t.Context(), discard(), Requirements{})
			if tc.want == "" && err != nil {
				t.Fatalf("up: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("up: %v, want %q", err, tc.want)
			}
			wantCalls(t, f.calls(t), "Configure dry=false", "Ensure", "Install", "Describe dry=false")
		})
	}
}

// describe's provider object is the recorded binary's Describe; nothing
// before up, and nothing from a provider without Describe.
func TestProviderDescription(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	if d, err := f.p.ProviderDescription(t.Context()); d != nil || err != nil {
		t.Fatalf("before up: %s, %v; want nothing", d, err)
	}
	if _, err := f.p.Up(t.Context(), discard(), Requirements{}); err != nil {
		t.Fatal(err)
	}
	f.calls(t)
	if d, err := f.p.ProviderDescription(t.Context()); d != nil || err != nil {
		t.Fatalf("without Describe: %s, %v; want nothing", d, err)
	}
	t.Setenv(
		"FAKE_DESCRIBE",
		`{"services":[{"type":"rds","name":"orders","credentials":[{"namespace":"shop","name":"rds-orders","keys":["password"]}]}]}`,
	)
	d, err := f.p.ProviderDescription(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Services []struct {
			Name        string `json:"name"`
			Credentials []struct {
				Name string `json:"name"`
			} `json:"credentials"`
		} `json:"services"`
	}
	if err := json.Unmarshal(d, &got); err != nil || len(got.Services) != 1 || got.Services[0].Name != "orders" ||
		got.Services[0].Credentials[0].Name != "rds-orders" {
		t.Fatalf("description %s (%v), want the provider's services", d, err)
	}
	// The recorded binary, asked once without Describe and once with.
	wantCalls(t, f.calls(t), "Describe dry=false", "Describe dry=false")
}

// cache prune keeps what up recorded: RecordedProviders lists every
// project's recorded binary, and refuses on a record it cannot read.
func TestRecordedProviders(t *testing.T) {
	f := newProviderFixture(t, config.Target{})
	if got, err := RecordedProviders(); err != nil || len(got) != 0 {
		t.Fatalf("before up: %v, %v; want nothing", got, err)
	}
	if _, err := f.p.Up(t.Context(), discard(), Requirements{}); err != nil {
		t.Fatal(err)
	}
	want, err := FileDigest(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if got, err := RecordedProviders(); err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("after up: %v, %v; want [%s]", got, err, want)
	}
	if err := os.WriteFile(f.p.statePath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordedProviders(); err == nil {
		t.Fatal("an unreadable record was skipped; prune would remove what it names")
	}
}

// Every call carries the install namespace, so Configure's outputs may
// depend on it; it is Install's into.namespace.
func TestCommonCarriesTheInstallNamespace(t *testing.T) {
	for _, tc := range []struct{ ns, want string }{{"", "shop"}, {"shop-ns", "shop-ns"}} {
		f := newProviderFixture(t, config.Target{Namespace: tc.ns})
		if got := f.p.common(true).GetNamespace(); got != tc.want {
			t.Errorf("namespace: %q: Common.Namespace = %q, want %q", tc.ns, got, tc.want)
		}
		c, err := f.p.Up(t.Context(), discard(), Requirements{})
		if err != nil {
			t.Fatal(err)
		}
		if c.Namespace != tc.want {
			t.Errorf("namespace: %q: installed into %q, want %q", tc.ns, c.Namespace, tc.want)
		}
	}
}

// A kind handle honors storageClass, volumeSize, publish: loadBalancer and
// registry (#109), under isolation: vcluster too (#120), so a target that
// sets them is not refused.
func TestProviderKindHandleRemoteKeys(t *testing.T) {
	keys := []struct {
		cfg config.Target
		key string
	}{
		{key: "storageClass", cfg: config.Target{StorageClass: "gp3"}},
		{key: "volumeSize", cfg: config.Target{VolumeSize: "5Gi"}},
		{key: "publish", cfg: config.Target{Publish: &config.Publish{Type: config.PublishLoadBalancer}}},
		{key: "registry", cfg: config.Target{Registry: "localhost:5001"}},
	}
	for _, c := range keys {
		for _, isolation := range []string{"", config.IsolationVCluster} {
			t.Run(c.key+" is honored "+isolation, func(t *testing.T) {
				cfg := c.cfg
				cfg.Isolation = isolation
				f := newProviderFixture(t, cfg)
				t.Setenv("FAKE_HANDLE", "kind")
				if isolation != "" {
					t.Setenv("FAKE_VCLUSTER", "1")
				}
				// Up goes on to the kind cluster, which does not exist here, so
				// its error is expected; what matters is that Ensure was asked.
				_, _ = f.p.Up(t.Context(), discard(), Requirements{})
				if calls := f.calls(t); len(calls) < 2 || !strings.HasPrefix(calls[1], "Ensure") {
					t.Fatalf("calls = %v, want Configure then Ensure", calls)
				}
			})
		}
	}
}

// Under isolation: vcluster the handle's target is the vcluster, and it
// carries the same keys as the kind target it wraps (#120).
func TestProviderVClusterHandleRendersRemoteKeys(t *testing.T) {
	f := newProviderFixture(t, config.Target{
		Isolation:    config.IsolationVCluster,
		VolumeSize:   "2Gi",
		Registry:     "localhost:5001",
		Publish:      &config.Publish{Type: config.PublishLoadBalancer, LoadBalancerClass: "service.k8s.aws/nlb"},
		StorageClass: "gp3",
	})
	in, err := f.p.innerFor(&targetv1.Cluster{Handle: &targetv1.Cluster_Kind{Kind: &targetv1.KindHandle{Name: "aws"}}})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := in.(*VCluster)
	if !ok {
		t.Fatalf("inner target = %T, want *VCluster", in)
	}
	var o render.Options
	v.RenderOptions(&o)
	if !o.ClaimVolumes || o.StorageClass != "gp3" || o.ClaimSize != "2Gi" || !v.NamespaceHoldsVolumes() {
		t.Errorf("claims: ClaimVolumes %v, StorageClass %q, ClaimSize %q", o.ClaimVolumes, o.StorageClass, o.ClaimSize)
	}
	if o.LoadBalancer == nil || o.LoadBalancer.Class != "service.k8s.aws/nlb" || !o.NoNodePorts {
		t.Errorf("LoadBalancer = %+v, NoNodePorts %v", o.LoadBalancer, o.NoNodePorts)
	}
	if o.ImageRef == nil || !strings.HasPrefix(o.ImageRef("shop-web", true), "localhost:5001/shop-web:") {
		t.Error("built images are not pushed under the registry")
	}
}

// The kind handle's target carries the keys: claims of the class and size,
// one LoadBalancer Service instead of the proxy's NodePorts, and built
// images under the registry's content tag.
func TestProviderKindHandleRendersRemoteKeys(t *testing.T) {
	f := newProviderFixture(t, config.Target{
		StorageClass: "gp3",
		Registry:     "localhost:5001",
		Publish:      &config.Publish{Type: config.PublishLoadBalancer, LoadBalancerClass: "service.k8s.aws/nlb"},
	})
	in, err := f.p.innerFor(&targetv1.Cluster{Handle: &targetv1.Cluster_Kind{Kind: &targetv1.KindHandle{Name: "aws"}}})
	if err != nil {
		t.Fatal(err)
	}
	var o render.Options
	in.RenderOptions(&o)
	if !o.ClaimVolumes || o.StorageClass != "gp3" || o.ClaimSize != config.DefaultVolumeSize {
		t.Errorf("claims: ClaimVolumes %v, StorageClass %q, ClaimSize %q", o.ClaimVolumes, o.StorageClass, o.ClaimSize)
	}
	if !in.NamespaceHoldsVolumes() {
		t.Error("NamespaceHoldsVolumes = false with claims")
	}
	if o.LoadBalancer == nil || o.LoadBalancer.Name != "shop-published" ||
		o.LoadBalancer.Class != "service.k8s.aws/nlb" || !o.NoNodePorts {
		t.Errorf("LoadBalancer = %+v, NoNodePorts %v", o.LoadBalancer, o.NoNodePorts)
	}
	if o.ImageRef == nil {
		t.Fatal("no ImageRef with a registry")
	}
	if got := o.ImageRef("shop-web", true); !strings.HasPrefix(got, "localhost:5001/shop-web:") {
		t.Errorf("built ImageRef = %s", got)
	}
	if got := o.ImageRef("redis:7", false); got != "redis:7" {
		t.Errorf("pulled ImageRef = %s", got)
	}
	if !o.BindMounts || o.NamedVolume == nil {
		t.Error("the kind target's own options were dropped")
	}

	plain, err := newProviderFixture(t, config.Target{}).p.innerFor(
		&targetv1.Cluster{Handle: &targetv1.Cluster_Kind{Kind: &targetv1.KindHandle{Name: "aws"}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var po render.Options
	plain.RenderOptions(&po)
	if po.ClaimVolumes || po.LoadBalancer != nil || po.ImageRef != nil || plain.NamespaceHoldsVolumes() {
		t.Errorf("a kind handle without the keys renders %+v", po)
	}
}

// A kind handle's registry_push (#121) lets registry: keep the ECR name:
// the pods pull under that name, while the push goes to the address the
// handle maps it to. A registry the handle does not map pushes as named.
func TestProviderKindHandleRegistryPush(t *testing.T) {
	const ecr = "123456789012.dkr.ecr.us-east-1.amazonaws.com"
	handle := &targetv1.Cluster{Handle: &targetv1.Cluster_Kind{Kind: &targetv1.KindHandle{
		Name:         "aws",
		RegistryPush: map[string]string{ecr: "127.0.0.1:5000"},
	}}}
	for _, c := range []struct {
		name, registry, wantPull, wantPush string
	}{
		{"mapped", ecr + "/team", ecr + "/team/shop-web:", "127.0.0.1:5000/team/shop-web:"},
		{"mapped, no path", ecr, ecr + "/shop-web:", "127.0.0.1:5000/shop-web:"},
		{"mapped, other case", strings.ToUpper(ecr), strings.ToUpper(ecr) + "/shop-web:", "127.0.0.1:5000/shop-web:"},
		{"not mapped", "localhost:5001", "localhost:5001/shop-web:", "localhost:5001/shop-web:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newProviderFixture(t, config.Target{Registry: c.registry})
			in, err := f.p.innerFor(handle)
			if err != nil {
				t.Fatal(err)
			}
			var o render.Options
			in.RenderOptions(&o)
			ref := o.ImageRef("shop-web", true)
			if !strings.HasPrefix(ref, c.wantPull) {
				t.Fatalf("pod image = %s, want %s...", ref, c.wantPull)
			}
			k, ok := in.(*Kind)
			if !ok {
				t.Fatalf("inner = %T, want *Kind", in)
			}
			var out bytes.Buffer
			req := LoadRequest{DryRun: true, Images: []Image{{Source: "shop-web", Ref: ref, Built: true}}}
			if err := pushBuilt(t.Context(), &out, t.TempDir(), req, k.keys.pushRef); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "Pushing image "+c.wantPush) {
				t.Errorf("push = %q, want to %s...", out.String(), c.wantPush)
			}
		})
	}
}

func TestRemoteKeysPushRef(t *testing.T) {
	rk := remoteKeys{push: map[string]string{"ecr.example.com": "127.0.0.1:5000", "empty.example.com": ""}}
	for ref, want := range map[string]string{
		"ecr.example.com/a/b:kc-1":   "127.0.0.1:5000/a/b:kc-1",
		"ecr.example.com:443/a:kc-1": "ecr.example.com:443/a:kc-1", // another host
		"other.example.com/a:kc-1":   "other.example.com/a:kc-1",
		"empty.example.com/a:kc-1":   "empty.example.com/a:kc-1", // no address, no mapping
		"shop-web":                   "shop-web",
	} {
		if got := rk.pushRef(ref); got != want {
			t.Errorf("pushRef(%s) = %s, want %s", ref, got, want)
		}
	}
	if got := (remoteKeys{}).pushRef("ecr.example.com/a:1"); got != "ecr.example.com/a:1" {
		t.Errorf("pushRef with no map = %s", got)
	}
}

// Only a built image with a registry reference is pushed; the rest load.
func TestRemoteKeysPushes(t *testing.T) {
	rk := remoteKeys{registry: "localhost:5001"}
	for _, c := range []struct {
		im   Image
		want bool
	}{
		{Image{Source: "shop-web", Ref: "localhost:5001/shop-web:kc-0123456789ab", Built: true}, true},
		{Image{Source: "redis:7", Ref: "redis:7"}, false},
		{Image{Source: "shop-web", Ref: "shop-web", Built: true}, false},
	} {
		if got := rk.pushes(c.im); got != c.want {
			t.Errorf("pushes(%+v) = %v, want %v", c.im, got, c.want)
		}
	}
	if (remoteKeys{}).pushes(Image{Source: "a", Ref: "r/a:1", Built: true}) {
		t.Error("pushes with no registry")
	}
}
