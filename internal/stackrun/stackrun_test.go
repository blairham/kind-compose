// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package stackrun

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/engine"
	"github.com/blairham/stack-spec/plugin"
	"github.com/blairham/stack-spec/stack"

	"github.com/blairham/kind-compose/internal/clusters"
)

// calls records what the fakes were asked, in order.
type calls struct{ got []string }

func (c *calls) add(s string) { c.got = append(c.got, s) }

// fakeDriver is a provider whose one cluster is missing until Ensure.
type fakeDriver struct {
	c      *calls
	exists bool
}

func (*fakeDriver) Name() string { return "fake" }
func (*fakeDriver) Options() any { return nil }

func (d *fakeDriver) Open(context.Context, any, cluster.Settings) (cluster.Provider, error) {
	return &fakeProvider{d: d}, nil
}

type fakeProvider struct {
	d *fakeDriver
	cluster.NoGrants
}

func (*fakeProvider) Name() string { return "fake" }

func (p *fakeProvider) Lookup(_ context.Context, ref cluster.Ref) (*cluster.Info, error) {
	p.d.c.add("lookup " + ref.Name)
	if !p.d.exists {
		return nil, &cluster.NotFoundError{Provider: "fake", Ref: ref}
	}
	return &cluster.Info{Ref: ref, Provider: "fake"}, nil
}

func (p *fakeProvider) Ensure(_ context.Context, req cluster.Request) (*cluster.Info, error) {
	p.d.c.add("ensure " + req.Ref.Name)
	p.d.exists = true
	return &cluster.Info{Ref: req.Ref, Provider: "fake", Created: true}, nil
}

func (p *fakeProvider) Delete(_ context.Context, ref cluster.Ref) error {
	p.d.c.add("delete " + ref.Name)
	p.d.exists = false
	return nil
}

func (p *fakeProvider) Open(_ context.Context, ref cluster.Ref) (cluster.Session, error) {
	p.d.c.add("open " + ref.Name)
	return fakeSession{}, nil
}

func (*fakeProvider) Describe(context.Context, cluster.Ref) (*cluster.Description, error) {
	return &cluster.Description{}, nil
}

type fakeSession struct{}

func (fakeSession) Cluster() engine.Cluster                    { return engine.Cluster{Provider: "fake"} }
func (fakeSession) Kubeconfig(context.Context) ([]byte, error) { return nil, nil }
func (fakeSession) Capabilities() cluster.Capabilities         { return cluster.Capabilities{} }
func (fakeSession) Host() (cluster.Session, bool)              { return nil, false }
func (fakeSession) Names() cluster.NameMap                     { return nil }
func (fakeSession) Close() error                               { return nil }

// fakeEngine stands in for an engine plugin such as k8s-rigging.
type fakeEngine struct{ c *calls }

func (fakeEngine) Name() string { return "rig" }
func (fakeEngine) Options() any { return nil }

func (d fakeEngine) Open(any) (engine.Engine, error) { return &fakeRun{c: d.c}, nil }

type fakeRun struct {
	engine.Engine // the methods these tests never reach
	c             *calls
}

func (*fakeRun) Check(context.Context, *stack.Stack, engine.Session) error { return nil }

func (r *fakeRun) Up(
	_ context.Context,
	s *stack.Stack,
	_ engine.Session,
	ref engine.Ref,
	_ engine.UpOptions,
) (*engine.Environment, error) {
	r.c.add("up " + ref.Name + " " + ref.Owner + " " + strings.Join(sortedKeys(s.Services), ","))
	return &engine.Environment{Ref: ref}, nil
}

func (r *fakeRun) Down(_ context.Context, _ engine.Session, ref engine.Ref, o engine.DownOptions) error {
	if o.KeepVolumes {
		r.c.add("down " + ref.Name + " keep")
	} else {
		r.c.add("down " + ref.Name + " volumes")
	}
	return nil
}

func (r *fakeRun) Status(_ context.Context, _ engine.Session, ref engine.Ref) (*engine.Status, error) {
	r.c.add("status " + ref.Name)
	return &engine.Status{Ref: ref, Services: []engine.ServiceStatus{
		{Name: "web", State: engine.StateReady, Replicas: 1, Ready: 1},
	}}, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// fixture is an Env on the fake provider and engine, for the stack.yaml
// in a scratch project directory.
func fixture(t *testing.T, block clusters.Block, out io.Writer) (*Env, *fakeDriver, *calls, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stack.yaml"),
		[]byte("apiVersion: v1alpha1\nname: shop\nservices:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &calls{}
	d := &fakeDriver{c: c}
	providers := cluster.NewRegistry()
	if err := providers.Register(d); err != nil {
		t.Fatal(err)
	}
	engines := engine.NewRegistry()
	if err := engines.Register(fakeEngine{c: c}); err != nil {
		t.Fatal(err)
	}
	rt, err := clusters.NewRuntime(clusters.RuntimeOptions{Providers: providers, Engines: engines, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() }) //nolint:errcheck // nothing to report in a test's cleanup
	s, err := LoadStack(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	res := &backends.Resolved{
		Provider: backends.Value[string]{Value: "fake"},
		Engine:   backends.Value[string]{Value: "rig"},
		Backend:  backends.Value[string]{Value: "dev"},
		Blocks:   map[string]any{clusters.BlockName: &block},
	}
	state := t.TempDir()
	e, err := Open(rt, res, s, Options{Dir: dir, StateDir: state, Out: out})
	if err != nil {
		t.Fatal(err)
	}
	return e, d, c, state
}

// up makes the missing cluster, runs the stack with the backend's engine
// under the stack's name and kind-compose's owner, and records the
// environment; down keeps the cluster, and down -v deletes it only under a
// block with own.
func TestUpRunsTheStackWithTheEngine(t *testing.T) {
	e, _, c, state := fixture(t, clusters.Block{Cluster: "c", Own: true}, io.Discard)
	if e.Name() != "shop" || e.Engine() != "rig" || e.Backend() != "dev" {
		t.Fatalf("name %q, engine %q, backend %q", e.Name(), e.Engine(), e.Backend())
	}
	if err := e.Up(t.Context(), UpOptions{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"lookup c", "ensure c", "open c", "up shop kind-compose web"}
	if !slices.Equal(c.got, want) {
		t.Errorf("up: %q, want %q", c.got, want)
	}
	if _, err := os.Stat(filepath.Join(state, "shop", recordFile)); err != nil {
		t.Errorf("no record: %v", err)
	}
	c.got = nil
	if err := e.Down(t.Context(), DownOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"lookup c", "open c", "down shop keep"}; !slices.Equal(c.got, want) {
		t.Errorf("down: %q, want %q", c.got, want)
	}
	c.got = nil
	if err := e.Down(t.Context(), DownOptions{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"lookup c", "open c", "down shop volumes", "delete c"}; !slices.Equal(c.got, want) {
		t.Errorf("down -v: %q, want %q", c.got, want)
	}
	if _, err := os.Stat(filepath.Join(state, "shop", recordFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("down -v left the record: %v", err)
	}
}

// A cluster kind-compose was not told it owns is never deleted, and with
// create: never a missing one is refused, not made.
func TestDownKeepsAClusterItDoesNotOwn(t *testing.T) {
	e, d, c, _ := fixture(t, clusters.Block{Cluster: "c", Create: "never"}, io.Discard)
	if err := e.Up(t.Context(), UpOptions{}); err == nil || !strings.Contains(err.Error(), "create is never") {
		t.Fatalf("up with create: never = %v", err)
	}
	d.exists = true
	c.got = nil
	if err := e.Down(t.Context(), DownOptions{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(c.got, "delete c") {
		t.Errorf("down -v deleted a cluster it does not own: %q", c.got)
	}
}

// ps prints the engine's status; with no cluster there is nothing to ask.
func TestStatusPrintsTheEnginesStatus(t *testing.T) {
	var out bytes.Buffer
	e, d, c, _ := fixture(t, clusters.Block{Cluster: "c"}, &out)
	if err := e.Status(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(c.got, "status shop") || strings.Contains(out.String(), "web") {
		t.Errorf("status asked the engine with no cluster: %q, %q", c.got, out.String())
	}
	d.exists = true
	out.Reset()
	if err := e.Status(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "web") || !strings.Contains(out.String(), "ready") ||
		!strings.Contains(out.String(), "1/1") {
		t.Errorf("status printed %q", out.String())
	}
}

// A stack engine's backend without stack.yaml is refused by name.
func TestLoadStackWithoutAFile(t *testing.T) {
	if _, err := LoadStack(t.Context(), t.TempDir()); !errors.Is(err, ErrNoStack) {
		t.Errorf("got %v, want ErrNoStack", err)
	}
}

func TestName(t *testing.T) {
	s := &stack.Stack{Name: "Shop_Front"}
	for _, c := range []struct {
		name  string
		s     *stack.Stack
		dir   string
		want  string
		label string
	}{
		{"given", s, "/x/dir", "given", "-p wins"},
		{"", s, "/x/dir", "shop-front", "the stack's name"},
		{"", &stack.Stack{}, "/x/dir", "dir", "the directory's"},
	} {
		if got := Name(c.name, c.s, c.dir); got != c.want {
			t.Errorf("%s: %q, want %q", c.label, got, c.want)
		}
	}
}

// An engine plugin that declares projectDir gets the stack's directory,
// unless a backend or flag set it; one that does not declare it gets
// nothing.
func TestProjectDir(t *testing.T) {
	schema := &plugin.Schema{Properties: map[string]*plugin.Schema{"projectDir": {}, "poll": {}}}
	dir := t.TempDir()
	for _, c := range []struct {
		label  string
		schema *plugin.Schema
		set    string
		layers map[string]backends.Layer
		want   string
	}{
		{"declared and unset", schema, "", nil, "projectDir: " + dir + "\n"},
		{"set by a backend", schema, "projectDir: /elsewhere\n", map[string]backends.Layer{"engine.projectDir": backends.LayerBackend}, "projectDir: /elsewhere\n"},
		{"another option set", schema, "poll: 1s\n", map[string]backends.Layer{"engine.poll": backends.LayerBackend}, "poll: 1s\nprojectDir: " + dir + "\n"},
		{"not declared", &plugin.Schema{Properties: map[string]*plugin.Schema{"poll": {}}}, "", nil, ""},
	} {
		raw := plugin.NewRawOptions(c.schema)
		if err := raw.Set([]byte(c.set)); err != nil {
			t.Fatalf("%s: %v", c.label, err)
		}
		e := &Env{dir: dir, res: &backends.Resolved{OptionLayers: c.layers}}
		if err := e.projectDir(raw); err != nil {
			t.Fatalf("%s: %v", c.label, err)
		}
		got, err := raw.YAML()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != c.want {
			t.Errorf("%s: options are %q, want %q", c.label, got, c.want)
		}
	}
	// Options that are not a plugin's are left alone.
	if err := (&Env{dir: dir, res: &backends.Resolved{}}).projectDir(struct{}{}); err != nil {
		t.Error(err)
	}
}
