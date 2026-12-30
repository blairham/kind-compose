// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"
	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/engine"

	"github.com/blairham/kind-compose/internal/clusters"
)

// fakeDriver is a cluster provider whose one cluster is missing until
// Ensure makes it, and whose session's kubeconfig reaches kubeconfig.
type fakeDriver struct {
	calls      *[]string
	kubeconfig []byte
	exists     bool
	// owner is the cluster's owner mark.
	owner string
	// refuse is how many Lookups are refused before one answers.
	refuse int
}

func (*fakeDriver) Name() string { return "fake" }
func (*fakeDriver) Options() any { return nil }

func (d *fakeDriver) Open(_ context.Context, _ any, s cluster.Settings) (cluster.Provider, error) {
	if s.Owner != clusters.Owner || !filepath.IsAbs(s.StateDir) {
		return nil, errors.New("settings without kind-compose's owner and an absolute state directory")
	}
	return &fakeClusters{d: d}, nil
}

type fakeClusters struct {
	d *fakeDriver
	cluster.NoGrants
}

func (*fakeClusters) Name() string { return "fake" }

func (p *fakeClusters) call(c string) { *p.d.calls = append(*p.d.calls, c) }

func (p *fakeClusters) Lookup(_ context.Context, ref cluster.Ref) (*cluster.Info, error) {
	p.call("lookup " + ref.Name)
	if p.d.refuse > 0 {
		p.d.refuse--
		return nil, errors.New("forbidden")
	}
	if !p.d.exists {
		return nil, &cluster.NotFoundError{Provider: "fake", Ref: ref}
	}
	return &cluster.Info{Ref: ref, Provider: "fake", Owner: p.d.owner}, nil
}

func (p *fakeClusters) Ensure(_ context.Context, req cluster.Request) (*cluster.Info, error) {
	if req.Adopt {
		p.call("adopt " + req.Ref.Name)
	} else {
		p.call("ensure " + req.Ref.Name)
	}
	p.d.exists, p.d.owner = true, clusters.Owner
	return &cluster.Info{Ref: req.Ref, Provider: "fake", Owner: clusters.Owner, Created: true}, nil
}

func (p *fakeClusters) Delete(_ context.Context, ref cluster.Ref) error {
	p.call("delete " + ref.Name)
	return nil
}

func (p *fakeClusters) Open(_ context.Context, ref cluster.Ref) (cluster.Session, error) {
	p.call("open " + ref.Name)
	return fakeClusterSession{kubeconfig: p.d.kubeconfig}, nil
}

func (*fakeClusters) Describe(context.Context, cluster.Ref) (*cluster.Description, error) {
	return &cluster.Description{}, nil
}

type fakeClusterSession struct{ kubeconfig []byte }

func (fakeClusterSession) Cluster() engine.Cluster                      { return engine.Cluster{Provider: "fake"} }
func (s fakeClusterSession) Kubeconfig(context.Context) ([]byte, error) { return s.kubeconfig, nil }
func (fakeClusterSession) Capabilities() cluster.Capabilities           { return cluster.Capabilities{} }
func (fakeClusterSession) Host() (cluster.Session, bool)                { return nil, false }
func (fakeClusterSession) Names() cluster.NameMap                       { return nil }
func (fakeClusterSession) Close() error                                 { return nil }

// backendFixture is a Backend on the fake provider, whose cluster's API
// server answers the version check.
func backendFixture(t *testing.T, block clusters.Block) (*Backend, *fakeDriver) {
	t.Helper()
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"major":"1","minor":"33","gitVersion":"v1.33.0"}`))
	}))
	t.Cleanup(api.Close)
	kc := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: " + api.URL + "}\n" +
		"contexts:\n- name: their-context\n  context: {cluster: c, user: u}\nusers:\n- name: u\n  user: {token: x}\ncurrent-context: their-context\n"
	d := &fakeDriver{calls: &[]string{}, kubeconfig: []byte(kc), owner: clusters.Owner}
	reg := cluster.NewRegistry()
	if err := reg.Register(d); err != nil {
		t.Fatal(err)
	}
	res := &backends.Resolved{
		Provider: backends.Value[string]{Value: "fake"},
		Backend:  backends.Value[string]{Value: "dev"},
		Blocks:   map[string]any{clusters.BlockName: &block},
	}
	b, err := NewBackend("shop", res, testRuntime(t, reg), BackendOptions{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return b, d
}

// testRuntime is the runtime on providers (nil: the compiled-in ones), with
// no plugins and its state in a scratch directory.
func testRuntime(t *testing.T, providers *cluster.Registry) *clusters.Runtime {
	t.Helper()
	rt, err := clusters.NewRuntime(clusters.RuntimeOptions{Providers: providers, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() }) //nolint:errcheck // nothing to report in a test's cleanup
	return rt
}

// A missing cluster is made by its provider, and the project runs on it
// through the kubeconfig its session gives, written to the state directory
// with one context of kind-compose's; the record says how it was made.
func TestBackendEnsuresAMissingClusterAndRunsOnIt(t *testing.T) {
	b, d := backendFixture(t, clusters.Block{Cluster: "c"})
	if _, ok := b.inner.(*Remote); !ok {
		t.Fatalf("inner target %T, want *Remote for a cluster with no node to reach", b.inner)
	}
	if b.Describe() != "fake cluster c" || b.Namespace() != "shop" {
		t.Errorf("describe %q, namespace %q", b.Describe(), b.Namespace())
	}
	c, err := b.Up(t.Context(), io.Discard, Requirements{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"lookup c", "ensure c", "open c"}; !slices.Equal(*d.calls, want) {
		t.Errorf("calls %v, want %v", *d.calls, want)
	}
	if c.Context != backendContext || c.Kubeconfig != b.kubeconfig() {
		t.Errorf("cluster reached through %s in %s", c.Context, c.Kubeconfig)
	}
	raw, err := os.ReadFile(b.kubeconfig())
	if err != nil || !strings.Contains(string(raw), "current-context: "+backendContext) ||
		strings.Contains(string(raw), "their-context") {
		t.Errorf("kubeconfig %s (%v): want its one context renamed", raw, err)
	}
	rec, err := ReadBackendRecord("shop")
	if err != nil || rec == nil || rec.Provider != "fake" || rec.Backend != "dev" {
		t.Errorf("record %+v, %v", rec, err)
	}

	*d.calls = nil
	if _, err := b.Up(t.Context(), io.Discard, Requirements{}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*d.calls, "ensure c") {
		t.Errorf("an existing cluster was ensured again: %v", *d.calls)
	}

	if err := b.Down(t.Context(), io.Discard, DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*d.calls, "delete c") {
		t.Error("down -v deleted the provider's cluster")
	}
	if rec, _ := ReadBackendRecord("shop"); rec != nil {
		t.Errorf("down -v left the record %+v", rec)
	}
}

// create: never refuses a missing cluster, and a dry run reports making it
// and makes nothing.
func TestBackendCreatesNothingWhenToldNot(t *testing.T) {
	b, _ := backendFixture(t, clusters.Block{Cluster: "c", Create: "never"})
	if _, err := b.Up(
		t.Context(),
		io.Discard,
		Requirements{},
	); err == nil ||
		!strings.Contains(err.Error(), "does not exist") {
		t.Errorf("create never: %v", err)
	}
	b, d := backendFixture(t, clusters.Block{Cluster: "c"})
	var out strings.Builder
	if _, err := b.Up(t.Context(), &out, Requirements{DryRun: true}); !errors.Is(err, ErrNotRunning) {
		t.Errorf("dry run: %v, want ErrNotRunning", err)
	}
	if slices.Contains(*d.calls, "ensure c") || !strings.Contains(out.String(), "Creating fake cluster c") {
		t.Errorf("dry run calls %v, said %q", *d.calls, out.String())
	}
}

func resolvedFor(provider string, options any, vcluster bool) *backends.Resolved {
	return &backends.Resolved{
		Provider:        backends.Value[string]{Value: provider},
		ProviderOptions: backends.Value[any]{Value: options},
		VCluster:        backends.Value[bool]{Value: vcluster},
	}
}

// A kind or kind-aws cluster is a kind cluster named for its ref, so the
// project runs on it as on a shared kind cluster kind-compose never
// creates itself, or in a vcluster on it; anything else cannot carry one.
func TestBackendOnAKindClusterIsASharedKindTarget(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	drivers := testRuntime(t, nil)
	b, err := NewBackend("shop", resolvedFor("kind", nil, false), drivers, BackendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	k, ok := b.inner.(*Kind)
	if !ok || !k.shared || k.name != "kind-compose-shop" || k.createPolicy != "never" {
		t.Fatalf("inner %T %+v, want a shared kind target on kind-compose-shop that is never created", b.inner, b.inner)
	}
	b, err = NewBackend("shop", resolvedFor(clusters.KindAWS, kindAWSOptions(t, clusters.KindAWSOptions{}), true),
		drivers, BackendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.inner.(*VCluster); !ok {
		t.Errorf("inner %T, want *VCluster", b.inner)
	}
	if _, err := NewBackend(
		"shop",
		resolvedFor("existing", &existing.Options{}, true),
		drivers,
		BackendOptions{},
	); err == nil {
		t.Error("a vcluster on an existing cluster was accepted")
	}
}

// Relative paths in provider options are the project's, as
// kind-compose.yml's are.
func TestBackendPathsAreTheProjects(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	drivers := testRuntime(t, nil)
	o := &existing.Options{Kubeconfig: "kube/config", Context: "x"}
	if _, err := NewBackend(
		"shop",
		resolvedFor("existing", o, false),
		drivers,
		BackendOptions{Dir: "/work/shop"},
	); err != nil {
		t.Fatal(err)
	}
	if o.Kubeconfig != "/work/shop/kube/config" {
		t.Errorf("kubeconfig %q, want it under the project", o.Kubeconfig)
	}
}

// A kind-aws cluster's data services are the project's: their outputs come
// from the eks add-on plugin, opened with the file, the project's
// namespace and servicesOnly, before any cluster exists. The file's path
// is the project's.
func TestBackendOffersKindAWSOutputs(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	file := "name: dev\nrds:\n- endpoint: orders-db.abc123.us-east-1.rds.amazonaws.com\n  engine: postgres\n" +
		"  version: \"16\"\n  masterUsername: app\n  masterPassword: hunter2\n"
	if err := os.WriteFile(filepath.Join(dir, "kind-aws.yml"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	drivers := testRuntime(t, nil)
	eks := withEKS(t, drivers)
	opts := kindAWSOptions(t, clusters.KindAWSOptions{Config: "kind-aws.yml"})
	b, err := NewBackend("shop", resolvedFor(clusters.KindAWS, opts, false), drivers, BackendOptions{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := clusters.KindAWSOptionsOf(b.res.ProviderOptions.Value); o.Config != filepath.Join(dir, "kind-aws.yml") {
		t.Errorf("config %q, want it under the project", o.Config)
	}
	prefix, out, err := b.Outputs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if prefix != "KIND_AWS_" || out["KIND_AWS_NAMESPACE"] != "shop" {
		t.Errorf("outputs %q %v", prefix, out)
	}
	if len(eks.opened) != 1 || eks.opened[0] != (eksOptions{Config: file, Namespace: "shop", ServicesOnly: true}) {
		t.Errorf("eks add-on opened with %+v", eks.opened)
	}

	// A file without data services installs nothing and offers nothing.
	if err = os.WriteFile(filepath.Join(dir, "kind-aws.yml"), []byte("name: dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts = kindAWSOptions(t, clusters.KindAWSOptions{Config: "kind-aws.yml"})
	if b, err = NewBackend(
		"shop",
		resolvedFor(clusters.KindAWS, opts, false),
		drivers,
		BackendOptions{Dir: dir},
	); err != nil {
		t.Fatal(err)
	}
	if prefix, out, err = b.Outputs(t.Context()); err != nil || prefix != "" || out != nil || len(eks.opened) != 1 {
		t.Errorf("no data services: %q %v %v, opened %d", prefix, out, err, len(eks.opened))
	}
}

// kind-compose adds the bind mounts' roots to a kind or kind-aws cluster's
// mounts, and makes a kind-aws cluster without its data services, which
// the backend installs into the project's namespace. The backend's own
// options are left as they were, and so are the plugin's other options.
func TestProviderOptionsAddMountsAndClusterOnly(t *testing.T) {
	ka := kindAWSOptions(t, clusters.KindAWSOptions{Config: "kind-aws.yml", Mounts: []string{"/data"}})
	if err := ka.Set([]byte("image: mine:dev\n")); err != nil {
		t.Fatal(err)
	}
	v, err := providerOptions(clusters.KindAWS, ka, []string{"/work"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := clusters.KindAWSOptionsOf(v)
	if err != nil || !got.ClusterOnly || !slices.Equal(got.Mounts, []string{"/data", "/work"}) ||
		got.Config != "kind-aws.yml" {
		t.Errorf("kind-aws options %+v, %v", got, err)
	}
	yv, ok := v.(interface{ YAML() ([]byte, error) })
	if !ok {
		t.Fatalf("kind-aws options are %T, want the plugin's", v)
	}
	if raw, _ := yv.YAML(); !strings.Contains(string(raw), "image: mine:dev") {
		t.Errorf("the plugin's other options were dropped: %s", raw)
	}
	if own, _ := clusters.KindAWSOptionsOf(ka); own.ClusterOnly || len(own.Mounts) != 1 {
		t.Errorf("the backend's own options changed: %+v", own)
	}
	if v, err = providerOptions(clusters.KindAWS, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := clusters.KindAWSOptionsOf(v); !got.ClusterOnly {
		t.Errorf("no kind-aws options gave %+v", got)
	}
	k := &kind.Options{NodeImage: "kindest/node:v1.33.0"}
	kv, _ := providerOptions("kind", k, []string{"/work"})
	kg, ok := kv.(*kind.Options)
	if !ok || len(kg.Mounts) != 1 || kg.Mounts[0].HostPath != "/work" || len(k.Mounts) != 0 {
		t.Errorf("kind options %+v from %+v", kg, k)
	}
	e := &existing.Options{Context: "x"}
	if ev, _ := providerOptions("existing", e, []string{"/work"}); ev != any(e) {
		t.Error("another provider's options were changed")
	}
}

// A cluster the project owns is deleted by down -v when kind-compose made
// it; one an earlier release made for the project (its state file says
// so) is adopted first; any other is refused by up and left by down -v.
func TestBackendOwnsItsCluster(t *testing.T) {
	b, d := backendFixture(t, clusters.Block{Cluster: "c", Own: true})
	if _, err := b.Up(t.Context(), io.Discard, Requirements{}); err != nil {
		t.Fatal(err)
	}
	if err := b.Down(t.Context(), io.Discard, DownRequest{}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*d.calls, "delete c") {
		t.Error("plain down deleted the project's cluster")
	}
	if err := b.Down(t.Context(), io.Discard, DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*d.calls, "delete c") {
		t.Errorf("down -v left the project's own cluster: %v", *d.calls)
	}

	b, d = backendFixture(t, clusters.Block{Cluster: "c", Own: true})
	d.exists, d.owner = true, ""
	if _, err := b.Up(
		t.Context(),
		io.Discard,
		Requirements{},
	); err == nil ||
		!strings.Contains(err.Error(), "not created by kind-compose") {
		t.Errorf("up on somebody's cluster: %v", err)
	}
	var out strings.Builder
	if err := b.Down(t.Context(), &out, DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*d.calls, "delete c") || !strings.Contains(out.String(), "is left") {
		t.Errorf("down -v on somebody's cluster: calls %v, said %q", *d.calls, out.String())
	}

	b, d = backendFixture(t, clusters.Block{Cluster: "c", Own: true})
	d.exists, d.owner = true, ""
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dir, "state.json"), []byte(`{"cluster":"c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Up(t.Context(), io.Discard, Requirements{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(*d.calls, "adopt c") {
		t.Errorf("a cluster an earlier release made for the project was not adopted: %v", *d.calls)
	}
}

// A node just started answers before its RBAC is ready: lookup asks again
// then, and only then.
func TestLookupWaitsForANodeJustStarted(t *testing.T) {
	b, d := backendFixture(t, clusters.Block{Cluster: "c"})
	d.exists = true
	every := lookupEvery
	lookupEvery = time.Millisecond
	t.Cleanup(func() { lookupEvery = every })
	p, err := b.open(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d.refuse = 3
	if _, err := b.lookup(t.Context(), p, true); err != nil {
		t.Errorf("a node just started: %v", err)
	}
	d.refuse = 1
	if _, err := b.lookup(t.Context(), p, false); err == nil {
		t.Error("a refusal from a node that was already running was retried")
	}
}

// A kind-aws file that adopts a cluster gives the project its data services
// on the existing provider's cluster: the block's ServicesFile, offered as
// a kind-aws cluster's own file is.
func TestBackendOffersAnAdoptedFilesServices(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	file := filepath.Join(dir, "kind-aws.yml")
	body := "context: prod\nrds:\n- endpoint: orders-db.abc123.us-east-1.rds.amazonaws.com\n  engine: postgres\n" +
		"  version: \"16\"\n  masterUsername: app\n  masterPassword: hunter2\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	drivers := testRuntime(t, nil)
	eks := withEKS(t, drivers)
	res := resolvedFor("existing", &existing.Options{Kubeconfig: filepath.Join(dir, "config"), Context: "prod"}, false)
	res.Blocks = map[string]any{clusters.BlockName: &clusters.Block{Namespace: "shop", ServicesFile: file}}
	b, err := NewBackend("shop", res, drivers, BackendOptions{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	prefix, out, err := b.Outputs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if prefix != "KIND_AWS_" || out["KIND_AWS_NAMESPACE"] != "shop" {
		t.Errorf("outputs %q %v", prefix, out)
	}
	if len(eks.opened) != 1 || eks.opened[0] != (eksOptions{Config: body, Namespace: "shop", ServicesOnly: true}) {
		t.Errorf("eks add-on opened with %+v", eks.opened)
	}
}

// up installs the data services into the project's namespace after the
// project, servicesOnly, and down -v uninstalls them; down alone keeps
// them.
func TestBackendInstallsTheDataServicesOnly(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "kind-aws.yml")
	if err := os.WriteFile(file, []byte("context: c\ns3: {buckets: [b]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := backendFixture(t, clusters.Block{Cluster: "c", Namespace: "shop", ServicesFile: file})
	eks := withEKS(t, b.rt)
	if _, err := b.Up(t.Context(), io.Discard, Requirements{}); err != nil {
		t.Fatal(err)
	}
	if err := b.Down(t.Context(), io.Discard, DownRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := b.Down(t.Context(), io.Discard, DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"install shop", "uninstall shop"}; !slices.Equal(eks.calls, want) {
		t.Errorf("eks add-on calls %v, want %v", eks.calls, want)
	}
	for _, o := range eks.opened {
		if !o.ServicesOnly || o.Namespace != "shop" {
			t.Errorf("eks add-on opened with %+v", o)
		}
	}
}
