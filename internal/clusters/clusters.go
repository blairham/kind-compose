// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package clusters is where kind-compose's clusters come from: the
// cluster-providers runtime, with kind, existing and docker compiled in
// and every other provider, add-on and engine a plugin it
// launches, registered with stack-spec's backends package beside
// kind-compose's engine entry and its own block, so backends.yaml, the
// backend flags and --set are checked against one set of names and option
// schemas.
package clusters

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/blairham/cluster-providers/addon"
	"github.com/blairham/cluster-providers/addons/prometheus"
	"github.com/blairham/cluster-providers/addons/standins"
	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/docker"
	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"
	"github.com/blairham/cluster-providers/runtime"
	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/engine"
)

// Owner is the owner mark on every cluster kind-compose creates through a
// provider: Delete is refused for any other.
const Owner = "kind-compose"

// Engine is kind-compose's name as a stack-spec engine.
const Engine = "kind-compose"

// BlockName is kind-compose's own block in a backend (blocks.kind-compose).
const BlockName = "kind-compose"

// EnvSet is the environment variable holding ';'-separated --set
// assignments, as stack-spec's backends.Override names it for a tool.
const EnvSet = "KIND_COMPOSE_SET"

// EngineOptions are the engine's options in backends.yaml (a backend's
// engine options) and on the command line.
type EngineOptions struct {
	// VolumeSize is the size of each named volume's claim; empty means 1Gi.
	VolumeSize string `yaml:"volumeSize" long:"volume-size" value-name:"SIZE" description:"size of each named volume's claim"`
	// StorageClass is the claims' StorageClass; empty means the cluster's
	// default.
	StorageClass string `yaml:"storageClass" long:"storage-class" value-name:"NAME" description:"StorageClass of the volumes' claims"`
}

// EngineEntry describes the engine to stack-spec's backends package.
func EngineEntry() backends.Entry {
	return backends.Entry{Name: Engine, Options: func() any { return &EngineOptions{} }}
}

// Block is what the CLI needs of a backend that neither the provider nor
// the engine says: which cluster, and how a project on it is reached.
type Block struct {
	Publish   *Publish `yaml:"publish"`
	Cluster   string   `yaml:"cluster"`
	Create    string   `yaml:"create"`
	Namespace string   `yaml:"namespace"`
	Registry  string   `yaml:"registry"`
	// Own says the cluster is the project's own, as a kind-compose.yml kind
	// target that is not shared: up recreates it to mount a bind outside
	// what it mounts (named volumes carried across), adopts one an earlier
	// release made for this project, and down -v deletes it. Only a cluster
	// kind-compose made is ever deleted.
	Own bool `yaml:"own"`
	// ServicesFile is a kind-aws file whose data services the project gets
	// in its namespace on whatever cluster the provider gives: a
	// kind-compose.yml kind-aws target whose file adopts a cluster by its
	// context. Only FromTarget sets it; backends.yaml cannot.
	ServicesFile string `yaml:"-"`
	// VCluster names the vcluster a kind-aws file adopts (vcluster:), on
	// the host the provider gives: the project runs inside it, on the
	// vcluster layer opened over that host with the backend's vcluster
	// options, and Adopt lets the layer take one it did not make. Only
	// FromTarget sets them; backends.yaml cannot.
	VCluster string `yaml:"-"`
	Adopt    bool   `yaml:"-"`
}

// Publish is a backend's publish block, as kind-compose.yml's.
type Publish struct {
	Annotations       map[string]string `yaml:"annotations"`
	Type              string            `yaml:"type"`
	Name              string            `yaml:"name"`
	LoadBalancerClass string            `yaml:"loadBalancerClass"`
}

// Compiled returns the cluster providers compiled into kind-compose: kind,
// existing and docker. Every other provider (k3s, eks, kind-aws, the
// vcluster layer) is a plugin the runtime launches.
func Compiled() (*cluster.Registry, error) {
	r := cluster.NewRegistry()
	for _, d := range []cluster.Driver{kind.Driver(), existing.Driver(), docker.Driver()} {
		if err := r.Register(d); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// compiledAddons are the add-ons compiled in: prometheus and standins.
func compiledAddons() (*addon.Registry, error) {
	r := addon.NewRegistry()
	for _, d := range []addon.Driver{prometheus.Driver(), standins.Driver()} {
		if err := r.Register(d); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// The plugin types kind-compose launches through the runtime.
const (
	providerType = runtime.ProviderType + "/"
	addonType    = runtime.AddonType + "/"
	engineType   = "stack/engine/"
)

// DefaultPlugins are the plugins every project may use without naming them
// in requires.providers, with the version range kind-compose pins for
// each: a provider, add-on or engine a backend names that is not compiled
// in resolves to one of these. They are required through the plugin host
// like any other, so they are pinned in kind-compose.lock on first use, and
// kind-compose init fetches them for offline use. A project's own
// requires.providers or backends.yaml plugins: entry for one replaces its
// range here.
var DefaultPlugins = map[string]string{
	providerType + "k3s":          zeroDotZero,
	providerType + "eks":          zeroDotZero,
	providerType + "vcluster":     ">= 0.1.0, < 0.2.0", // 0.1.0 brings the node-port exposure
	addonType + "chaosmesh":       zeroDotZero,
	engineType + "k8s-rigging":    ">= 0.1.0, < 0.2.0", // 0.1.0 brings image builds and projectDir
	engineType + "docker-compose": zeroDotZero,
}

// zeroDotZero is any 0.0.x release: a 0.x minor may break its options.
const zeroDotZero = ">= 0.0.0, < 0.1.0"

// Alias is a plugin from another namespace that kind-compose resolves a
// short address to, as it would a default plugin, but requires only when
// a project uses it: so a project that never names it never fetches it.
type Alias struct {
	// Address is the plugin's full address.
	Address string
	// Constraint is the version range kind-compose pins it to.
	Constraint string
}

// AliasPlugins are the aliases, by the short address the runtime asks
// for: provider kind-aws is localcloud-io's kind-aws provider, and add-on
// eks its eks add-on, which installs a kind-aws file's data services
// (servicesOnly, which 0.2.0 brings; 0.3.0's provider installs cert-manager
// on every cluster it makes, for the TLS data services).
var AliasPlugins = map[string]Alias{
	providerType + KindAWS: {Address: KindAWSPlugin, Constraint: localcloudAWS},
	addonType + EKSAddon:   {Address: EKSAddonPlugin, Constraint: localcloudAWS},
}

// localcloudAWS is the localcloud-aws release the kind-aws provider and
// the eks add-on come from: both from the same one.
const localcloudAWS = ">= 0.3.0, < 0.4.0"

// defaultPlugin reports whether short, a short address, is a default
// plugin or an alias.
func defaultPlugin(short string) bool {
	_, isDefault := DefaultPlugins[short]
	_, isAlias := AliasPlugins[short]
	return isDefault || isAlias
}

// Runtime is the cluster-providers runtime kind-compose brings clusters up
// with, and the registries it opens them from.
type Runtime struct {
	*runtime.Runtime
	// Providers and Addons hold the compiled-in drivers and every plugin
	// the runtime has launched.
	Providers *cluster.Registry
	Addons    *addon.Registry
	// Engines hold the compiled-in stack engines (kind-compose's, when the
	// caller gave it) and every engine plugin the runtime has launched.
	Engines *engine.Registry
}

// RuntimeOptions configure [NewRuntime].
type RuntimeOptions struct {
	Plugins   runtime.Source
	Stderr    io.Writer
	Providers *cluster.Registry
	// Engines are the compiled-in stack engines: kind-compose's own, which
	// the module root registers (kindcompose.Driver). Nil means none, and
	// the backends registry then gets kind-compose's entry alone.
	Engines  *engine.Registry
	StateDir string
	Env      []string
}

// NewRuntime returns the runtime: the compiled-in providers and add-ons,
// and the plugins o.Plugins finds.
func NewRuntime(o RuntimeOptions) (*Runtime, error) {
	providers := o.Providers
	if providers == nil {
		var err error
		if providers, err = Compiled(); err != nil {
			return nil, err
		}
	}
	addons, err := compiledAddons()
	if err != nil {
		return nil, err
	}
	stateDir := o.StateDir
	if stateDir != "" {
		if abs, aerr := filepath.Abs(stateDir); aerr == nil {
			stateDir = abs
		}
	}
	engines := o.Engines
	if engines == nil {
		engines = engine.NewRegistry()
	}
	rt, err := runtime.New(runtime.Options{
		Providers: providers,
		Addons:    addons,
		Engines:   engines,
		Plugins:   o.Plugins,
		Stderr:    o.Stderr,
		Tool:      Engine,
		Owner:     Owner,
		StateDir:  stateDir,
		Env:       o.Env,
	})
	if err != nil {
		return nil, err
	}
	return &Runtime{Runtime: rt, Providers: providers, Addons: addons, Engines: engines}, nil
}

// Open opens the named provider with options: compiled in, or the plugin
// launched first.
func (r *Runtime) Open(ctx context.Context, name string, options any) (cluster.Provider, error) {
	if _, err := r.Provider(ctx, name); err != nil {
		return nil, err
	}
	return r.Providers.Open(ctx, name, options, r.Settings())
}

// Registry returns a stack-spec backends registry with every provider,
// add-on and engine the runtime has (compiled in, launched, and the plugins
// named: addresses, or provider names), kind-compose's engine and its block.
func (r *Runtime) Registry(ctx context.Context, plugins ...string) (*backends.Registry, error) {
	b := backends.NewRegistry()
	if err := r.AddTo(ctx, b, plugins...); err != nil {
		return nil, err
	}
	if !slices.Contains(r.Engines.Names(), Engine) {
		if err := b.AddEngine(EngineEntry()); err != nil {
			return nil, err
		}
	}
	if err := b.AddBlock(backends.BlockDecoder{Name: BlockName, New: func() any { return &Block{} }}); err != nil {
		return nil, err
	}
	return b, nil
}

// Flags are the backend flags the CLI takes. kind-compose fills
// stack-spec's flags by hand rather than through its go-flags groups: a
// provider's option flags would clash with the general ones (kind-aws's
// --config with kind-compose's own), so provider options come from
// backends.yaml and --set only.
type Flags struct {
	Backend    string
	Cluster    string
	VCluster   bool
	NoVCluster bool
	// Sets are --set's assignments, applied with backends.Override after
	// the backend is resolved: cluster.<key>=, engine.<key>=,
	// vcluster.<key>=, addons.<name>.<key>= or blocks.<name>.<key>=.
	Sets []string
}

// Given reports whether any backend flag was given. --set alone is not
// one: it changes a backend's options, not whether one is used.
func (f Flags) Given() bool { return f.Backend != "" || f.Cluster != "" || f.VCluster || f.NoVCluster }

// EnvSets are the assignments in value, KIND_COMPOSE_SET's form:
// ';'-separated, empty ones skipped.
func EnvSets(value string) []string {
	var out []string
	for a := range strings.SplitSeq(value, ";") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// UserFile is the user's backends.yaml: kind-compose/backends.yaml in the
// user's config directory.
func UserFile() (dir, name string, err error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(base, "kind-compose"), backends.FileName(), nil
}

// ProjectFile reports whether dir holds a backends.yaml.
func ProjectFile(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, backends.FileName()))
	return err == nil
}

// Files are the backends files that apply to a project in dir: its own
// backends.yaml and the user's. Either may be nil.
func Files(ctx context.Context, dir string) (project, user *backends.File, err error) {
	if project, err = load(ctx, dir, backends.FileName()); err != nil {
		return nil, nil, err
	}
	if udir, uname, uerr := UserFile(); uerr == nil {
		if user, err = load(ctx, udir, uname); err != nil {
			return nil, nil, err
		}
	}
	return project, user, nil
}

// FilePlugins are the plugins: entries of the files, the project's winning
// over the user's, address by address.
func FilePlugins(files ...*backends.File) map[string]string {
	out := map[string]string{}
	for _, f := range slices.Backward(files) {
		if f == nil {
			continue
		}
		for a, p := range f.Plugins {
			out[a] = p.Constraint
		}
	}
	return out
}

// Resolve resolves the backend for a project in dir: its backends.yaml,
// the user's, the flags, and record, how the environment was made when it
// exists; then env (KIND_COMPOSE_SET's assignments) and the flags' --set
// are applied with backends.Override.
//
// Only the plugins the backend needs are launched: the files' plugins:
// entries, and a default plugin (DefaultPlugins) for each provider,
// add-on, engine or vcluster layer the backend names that is not compiled
// in. The registry the backend was resolved against is returned with it.
func Resolve(
	ctx context.Context,
	rt *Runtime,
	dir string,
	f Flags,
	record *backends.Record,
	env []string,
) (*backends.Resolved, *backends.Registry, error) {
	project, user, err := Files(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	var plugins []string
	for a := range FilePlugins(project, user) {
		plugins = append(plugins, a)
	}
	slices.Sort(plugins)
	in := backends.Input{
		Flags:   &backends.Flags{Backend: f.Backend, Cluster: f.Cluster, VCluster: f.VCluster, NoVCluster: f.NoVCluster},
		Project: project,
		User:    user,
		Record:  record,
	}
	var (
		reg *backends.Registry
		res *backends.Resolved
	)
	for {
		if reg, err = rt.Registry(ctx, plugins...); err != nil {
			return nil, nil, err
		}
		res, err = backends.Resolve(in, reg)
		need := missingPlugins(reg, res, err)
		need = slices.DeleteFunc(need, func(a string) bool { return slices.Contains(plugins, a) })
		if len(need) == 0 {
			break
		}
		plugins = append(plugins, need...)
	}
	if err != nil {
		return nil, nil, err
	}
	if err := backends.Override(res, reg, env, f.Sets); err != nil {
		return nil, nil, err
	}
	return res, reg, nil
}

// missingPlugins are the default plugins a resolution lacked: one for each
// unknown provider, add-on or engine DefaultPlugins has, and the vcluster
// layer when the backend asks for one (or gives it options) and it is not
// registered.
func missingPlugins(reg *backends.Registry, res *backends.Resolved, err error) []string {
	var out []string
	add := func(a string) {
		if defaultPlugin(a) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	hasVCluster := slices.Contains(reg.Names(backends.KindVCluster), cluster.VClusterLayer())
	for _, e := range leafErrors(err) {
		var ue *backends.UnknownError
		var oe *backends.OptionError
		switch {
		case errors.As(e, &ue) && ue.Name != "":
			switch ue.Kind {
			case backends.KindProvider:
				add(providerType + ue.Name)
			case backends.KindAddon:
				add(addonType + ue.Name)
			case backends.KindEngine:
				add(engineType + ue.Name)
			}
		case errors.As(e, &oe) && oe.Kind == backends.KindVCluster && !hasVCluster:
			add(providerType + cluster.VClusterLayer())
		}
	}
	if err == nil && res != nil && res.VCluster.Value && !hasVCluster {
		add(providerType + cluster.VClusterLayer())
	}
	return out
}

// leafErrors flattens err's joined and wrapped errors into the ones that
// wrap nothing further, in order.
func leafErrors(err error) []error {
	if err == nil {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok { //nolint:errorlint // walking the tree itself
		var out []error
		for _, e := range j.Unwrap() {
			out = append(out, leafErrors(e)...)
		}
		return out
	}
	return []error{err}
}

// load reads dir/name; a missing file is an empty one.
func load(ctx context.Context, dir, name string) (*backends.File, error) {
	return backends.Load(ctx, os.DirFS(dir), name)
}
