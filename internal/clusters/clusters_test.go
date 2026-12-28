// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package clusters

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/blairham/cluster-providers/kind"
	kindaws "github.com/blairham/kind-aws/provider"
	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/engine"
)

// fakeSource is a plugin source that finds nothing and records what it was
// asked for: the runtime's only way to a plugin.
type fakeSource struct {
	asked []string
	mu    sync.Mutex
}

var errNoPlugin = errors.New("no plugin in this test")

func (s *fakeSource) Plugin(_ context.Context, address string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, address)
	return "", errNoPlugin
}

func testRuntime(t *testing.T, src *fakeSource) *Runtime {
	t.Helper()
	o := RuntimeOptions{StateDir: t.TempDir()}
	if src != nil {
		o.Plugins = src
	}
	rt, err := NewRuntime(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() }) //nolint:errcheck // nothing to report in a test's cleanup
	if got, want := rt.Providers.Names(), []string{"docker", "existing", "kind", "kind-aws"}; !slices.Equal(got, want) {
		t.Errorf("compiled-in providers %v, want %v", got, want)
	}
	return rt
}

// project writes a backends.yaml and points the user's config directory
// at an empty one, so the user's own file is never read.
func project(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, backends.FileName()), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// backends.yaml chooses the provider and its options, kind-compose's block
// and the engine's options, all checked against the registered schemas.
func TestResolveReadsTheProjectsBackends(t *testing.T) {
	dir := project(t, `default: aws
backends:
  aws:
    cluster:
      provider: kind-aws
      options: {config: kind-aws.yml}
    engine: kind-compose
    engineOptions: {volumeSize: 5Gi}
    blocks:
      kind-compose: {cluster: shared, registry: 127.0.0.1:5001}
`)
	if !ProjectFile(dir) {
		t.Fatal("ProjectFile does not see backends.yaml")
	}
	src := &fakeSource{}
	res, _, err := Resolve(t.Context(), testRuntime(t, src), dir, Flags{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider.Value != "kind-aws" || res.Backend.Value != "aws" {
		t.Errorf("provider %q backend %q", res.Provider.Value, res.Backend.Value)
	}
	if o, ok := res.ProviderOptions.Value.(*kindaws.Options); !ok || o.Config != "kind-aws.yml" {
		t.Errorf("provider options %#v", res.ProviderOptions.Value)
	}
	if o, ok := res.EngineOptions.Value.(*EngineOptions); !ok || o.VolumeSize != "5Gi" {
		t.Errorf("engine options %#v", res.EngineOptions.Value)
	}
	if b, ok := res.Blocks[BlockName].(*Block); !ok || b.Cluster != "shared" || b.Registry != "127.0.0.1:5001" {
		t.Errorf("block %#v", res.Blocks[BlockName])
	}
	if len(src.asked) != 0 {
		t.Errorf("a backend on a compiled-in provider launched plugins: %v", src.asked)
	}
}

// With no file the flags choose, and kind is the default provider. A
// provider that is not compiled in is a plugin: only the one the backend
// names is asked for, and when it cannot be had the error says so.
func TestResolveLaunchesOnlyThePluginsItNeeds(t *testing.T) {
	dir := project(t, "")
	if ProjectFile(dir) {
		t.Error("ProjectFile sees a file that is not there")
	}
	src := &fakeSource{}
	rt := testRuntime(t, src)
	res, _, err := Resolve(t.Context(), rt, dir, Flags{}, nil, nil)
	if err != nil || res.Provider.Value != "kind" {
		t.Errorf("default = %+v, %v; want kind", res, err)
	}
	if len(src.asked) != 0 {
		t.Errorf("the default backend launched plugins: %v", src.asked)
	}
	if _, _, err = Resolve(t.Context(), rt, dir, Flags{Cluster: "k3s"}, nil, nil); !errors.Is(err, errNoPlugin) {
		t.Errorf("--cluster k3s without the plugin: %v, want the source's error", err)
	}
	if !slices.Equal(src.asked, []string{"cluster/provider/k3s"}) {
		t.Errorf("asked for %v, want only cluster/provider/k3s", src.asked)
	}
	src.asked = nil
	if _, _, err = Resolve(t.Context(), rt, dir, Flags{VCluster: true}, nil, nil); !errors.Is(err, errNoPlugin) {
		t.Errorf("--vcluster without the plugin: %v, want the source's error", err)
	}
	if !slices.Equal(src.asked, []string{"cluster/provider/vcluster"}) {
		t.Errorf("asked for %v, want only cluster/provider/vcluster", src.asked)
	}
	src.asked = nil
	var ue *backends.UnknownError
	if _, _, err = Resolve(t.Context(), rt, dir, Flags{Cluster: "nope"}, nil, nil); !errors.As(err, &ue) {
		t.Errorf("an unknown provider: %v, want an *UnknownError", err)
	}
	if len(src.asked) != 0 {
		t.Errorf("a provider with no default plugin was asked for: %v", src.asked)
	}
}

// An add-on the backend enables that is not compiled in is a plugin too.
func TestResolveLaunchesAnAddonPlugin(t *testing.T) {
	dir := project(t, "backends:\n  x:\n    addons:\n      - name: chaosmesh\n")
	src := &fakeSource{}
	if _, _, err := Resolve(
		t.Context(),
		testRuntime(t, src),
		dir,
		Flags{Backend: "x"},
		nil,
		nil,
	); !errors.Is(
		err,
		errNoPlugin,
	) {
		t.Errorf("chaosmesh without the plugin: %v, want the source's error", err)
	}
	if !slices.Equal(src.asked, []string{"cluster/addon/chaosmesh"}) {
		t.Errorf("asked for %v, want only cluster/addon/chaosmesh", src.asked)
	}
}

// --set and KIND_COMPOSE_SET override the resolved backend's options, the
// flag over the environment over the file; a path naming no section is
// refused.
func TestResolveAppliesOverrides(t *testing.T) {
	dir := project(t, "backends:\n  x:\n    cluster:\n      provider: kind\n      options: {nodeImage: from-file}\n")
	rt := testRuntime(t, nil)
	env := EnvSets("cluster.nodeImage=from-env; blocks.kind-compose.namespace=from-env ;")
	if len(env) != 2 {
		t.Fatalf("EnvSets = %q", env)
	}
	res, _, err := Resolve(
		t.Context(),
		rt,
		dir,
		Flags{Backend: "x", Sets: []string{"cluster.nodeImage=from-flag"}},
		nil,
		env,
	)
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := res.ProviderOptions.Value.(*kind.Options); !ok || o.NodeImage != "from-flag" {
		t.Errorf("provider options %#v, want the flag's node image", res.ProviderOptions.Value)
	}
	if b, ok := res.Blocks[BlockName].(*Block); !ok || b.Namespace != "from-env" {
		t.Errorf("block %#v, want the environment's namespace", res.Blocks[BlockName])
	}
	if _, _, err = Resolve(
		t.Context(),
		rt,
		dir,
		Flags{Backend: "x", Sets: []string{"nowhere.x=1"}},
		nil,
		nil,
	); err == nil {
		t.Error("an override naming no section was accepted")
	}
}

// kind-compose's commands run only its own engine.
// A backend naming an engine that is not compiled in launches that
// engine's default plugin, and nothing else.
func TestResolveLaunchesAnEnginePlugin(t *testing.T) {
	dir := project(t, "backends:\n  x:\n    engine: k8s-rigging\n")
	src := &fakeSource{}
	_, _, err := Resolve(t.Context(), testRuntime(t, src), dir, Flags{Backend: "x"}, nil, nil)
	if !errors.Is(err, errNoPlugin) {
		t.Errorf("got %v, want the source's error", err)
	}
	if want := []string{"stack/engine/k8s-rigging"}; !slices.Equal(src.asked, want) {
		t.Errorf("asked for %v, want %v", src.asked, want)
	}
}

// fakeEngine is a compiled-in stand-in for an engine plugin: it runs on
// docker sessions, as docker-compose does.
type fakeEngine struct{ name string }

func (d fakeEngine) Name() string                  { return d.name }
func (fakeEngine) Options() any                    { return nil }
func (fakeEngine) Sessions() []engine.SessionKind  { return []engine.SessionKind{engine.SessionDocker} }
func (fakeEngine) Open(any) (engine.Engine, error) { return nil, errors.New("not in this test") }

var _ engine.KindedDriver = fakeEngine{}

// A backend whose engine is another one resolves with it, on a provider
// whose sessions that engine runs on; kind-compose's commands then run
// the project's stack.yaml with it.
func TestResolveAStackEngine(t *testing.T) {
	dir := project(t, "backends:\n  x:\n    cluster: {provider: docker}\n    engine: docker-compose\n")
	engines := engine.NewRegistry()
	if err := engines.Register(fakeEngine{name: "docker-compose"}); err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(RuntimeOptions{StateDir: t.TempDir(), Engines: engines})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() }) //nolint:errcheck // nothing to report in a test's cleanup
	res, _, err := Resolve(t.Context(), rt, dir, Flags{Backend: "x"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Engine.Value != "docker-compose" || res.Provider.Value != "docker" {
		t.Errorf("engine %q on %q, want docker-compose on docker", res.Engine.Value, res.Provider.Value)
	}
}

// Every default plugin is one of the three types the runtime launches.
func TestDefaultPlugins(t *testing.T) {
	for a := range DefaultPlugins {
		if _, ok := typeOf(a); !ok {
			t.Errorf("default plugin %s is not a provider, add-on or engine", a)
		}
	}
	for _, want := range []string{"cluster/provider/k3s", "cluster/provider/eks", "cluster/provider/vcluster", "cluster/addon/chaosmesh", "stack/engine/k8s-rigging", "stack/engine/docker-compose"} {
		if _, ok := DefaultPlugins[want]; !ok {
			t.Errorf("no default for %s", want)
		}
	}
}

func typeOf(a string) (string, bool) {
	for _, p := range []string{providerType, addonType, engineType} {
		if len(a) > len(p) && a[:len(p)] == p {
			return p, true
		}
	}
	return "", false
}
