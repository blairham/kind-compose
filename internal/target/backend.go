// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/blairham/cluster-providers/addon"
	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"
	cpplugin "github.com/blairham/cluster-providers/plugin"
	"github.com/blairham/cluster-providers/runtime"
	"github.com/blairham/stack-spec/backends"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
)

// backendContext is the one context in a backend's kubeconfig file.
const backendContext = "kind-compose"

// Backend is a project on a cluster from a cluster provider (kind, k3s,
// kind-aws, eks, existing), chosen by backends.yaml or the backend flags
// through stack-spec's backends package, with a vcluster layered on it when
// the backend says so.
//
// The provider makes the cluster; how kind-compose runs a project on it is
// the target it already has for that kind of cluster. A kind or kind-aws
// cluster is a kind cluster named for its ref, so the project runs on it
// as on a shared kind cluster (Kind, and VCluster when layered): images
// loaded into the node, named volumes on it, ports through the proxy. Any
// other is reached through the kubeconfig its session gives, written to
// the project's state directory, as a context target is (Remote): images
// pushed to a registry, claims, ports forwarded.
//
// kind-compose never stops or deletes a provider's cluster: down keeps it,
// and down -v removes only the project's volumes and what it installed.
type Backend struct {
	block clusters.Block
	inner Target
	rt    *clusters.Runtime
	res   *backends.Resolved
	// services is a kind-aws file with data services, which the eks
	// add-on installs into the project's namespace: its contents.
	services []byte
	project  string
	dir      string
	provider string
	ref      cluster.Ref
	nodes    bool
	// vcSession is the session to an adopted vcluster, held open for the
	// process: an exposure such as a port-forward lives as long as it does.
	vcSession cluster.Session
}

// BackendOptions are what a Backend needs besides the resolved backend.
type BackendOptions struct {
	// Dir is the project's directory, where backends.yaml is: relative
	// paths in provider options are made absolute against it.
	Dir string
	// VolumeSize and StorageClass are the engine's options.
	VolumeSize   string
	StorageClass string
}

// nodeProviders are the providers whose clusters are kind clusters named
// for their ref.
var nodeProviders = []string{kind.Name(), clusters.KindAWS}

// NewBackend returns the target for a resolved backend, on clusters from
// rt.
func NewBackend(project string, res *backends.Resolved, rt *clusters.Runtime, o BackendOptions) (*Backend, error) {
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	b := &Backend{
		rt: rt, res: res, project: project,
		dir:      filepath.Join(base, compose.DNSName(project)),
		provider: res.Provider.Value,
	}
	if blk, ok := res.Blocks[clusters.BlockName].(*clusters.Block); ok && blk != nil {
		b.block = *blk
	}
	if b.block.Create != "" && !config.ValidCreate(b.block.Create) {
		return nil, fmt.Errorf("blocks.%s.create is %q, want %s or %s",
			clusters.BlockName, b.block.Create, config.CreateIfMissing, config.CreateNever)
	}
	if perr := b.absolutePaths(o.Dir); perr != nil {
		return nil, perr
	}
	b.ref = cluster.Ref{Name: b.block.Cluster}
	b.nodes = slices.Contains(nodeProviders, b.provider)
	if b.ref.Name == "" && (b.nodes || b.provider == "k3s") {
		b.ref.Name = "kind-compose-" + compose.DNSName(project)
	}
	if b.services, err = b.servicesFile(); err != nil {
		return nil, err
	}
	t := config.Target{
		Namespace: b.block.Namespace, Registry: b.block.Registry,
		VolumeSize: o.VolumeSize, StorageClass: o.StorageClass,
	}
	if p := b.block.Publish; p != nil {
		t.Publish = &config.Publish{
			Type:              p.Type,
			Name:              p.Name,
			LoadBalancerClass: p.LoadBalancerClass,
			Annotations:       p.Annotations,
		}
	}
	if b.inner, err = b.innerTarget(t); err != nil {
		return nil, err
	}
	return b, nil
}

// innerTarget is how the project runs on the cluster: see Backend.
func (b *Backend) innerTarget(t config.Target) (Target, error) {
	if !b.nodes {
		if b.res.VCluster.Value && !b.adoptsVCluster() {
			return nil, fmt.Errorf(
				"a vcluster needs a kind cluster kind-compose reaches the node of (%v), and the backend's provider is %s",
				nodeProviders,
				b.provider,
			)
		}
		t.Context, t.Kubeconfig = b.contextName(), b.kubeconfig()
		r, err := NewRemote(b.project, t)
		if err != nil {
			return nil, err
		}
		r.describe = b.provider + " cluster " + b.ref.Name
		if b.adoptsVCluster() {
			r.describe = "vcluster " + b.block.VCluster + " on " + b.provider + " cluster " + b.contextName()
		}
		return r, nil
	}
	k, err := NewKind(b.project, &config.KindTarget{Name: b.ref.Name, Shared: true, Create: config.CreateNever})
	if err != nil {
		return nil, err
	}
	k.keys = remoteKeysOf(b.project, t)
	k.keep = backendRecord
	if !b.res.VCluster.Value {
		return k, nil
	}
	return NewVCluster(k, b.rt, b.res.VClusterOptions.Value)
}

// absolutePaths makes the provider options' file paths absolute against
// the project's directory, as kind-compose.yml's are.
func (b *Backend) absolutePaths(dir string) error {
	abs := func(p *string) {
		if *p != "" && !filepath.IsAbs(*p) && dir != "" {
			*p = filepath.Join(dir, *p)
		}
	}
	if b.provider == clusters.KindAWS {
		o, err := clusters.KindAWSOptionsOf(b.res.ProviderOptions.Value)
		if err != nil || o.Config == "" || filepath.IsAbs(o.Config) || dir == "" {
			return err
		}
		v, err := clusters.WithKindAWSOptions(b.res.ProviderOptions.Value, clusters.KindAWSOptions{
			Config: filepath.Join(dir, o.Config),
		})
		if err != nil {
			return err
		}
		b.res.ProviderOptions.Value = v
		return nil
	}
	switch o := b.res.ProviderOptions.Value.(type) {
	case *existing.Options:
		abs(&o.Kubeconfig)
	case *kind.Options:
		for i := range o.Mounts {
			abs(&o.Mounts[i].HostPath)
		}
	}
	return nil
}

// servicesFile is the kind-aws file whose data services the project gets,
// when it holds any: a kind-aws cluster's own file, or the block's
// ServicesFile on any other cluster. They run in the project's namespace,
// installed by the eks add-on (servicesOnly), not in a kind-aws cluster's
// own instance. The file is the provider's and the add-on's to check.
func (b *Backend) servicesFile() ([]byte, error) {
	path := b.block.ServicesFile
	if b.provider == clusters.KindAWS && path == "" {
		o, err := clusters.KindAWSOptionsOf(b.res.ProviderOptions.Value)
		if err != nil {
			return nil, err
		}
		path = o.Config
	}
	if path == "" {
		return nil, nil
	}
	f, raw, err := clusters.ReadKindAWSFile(path)
	if err != nil {
		return nil, fmt.Errorf("kind-aws config %s: %w", path, err)
	}
	if !f.HasServices() {
		return nil, nil
	}
	return raw, nil
}

const backendRecord = "backend.json"

func (b *Backend) kubeconfig() string { return filepath.Join(b.dir, "backend.kubeconfig") }

// record is how the project's environment was made, for the next run's
// backend resolution.
func (b *Backend) writeRecord() error {
	raw, err := json.Marshal(b.res.Record())
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(b.dir, backendRecord), raw)
}

// ReadBackendRecord is the record up wrote for project, or nil.
func ReadBackendRecord(project string) (*backends.Record, error) {
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(base, compose.DNSName(project), backendRecord)) //nolint:gosec // our own state
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // none is not an error
	}
	if err != nil {
		return nil, err
	}
	var r backends.Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", backendRecord, err)
	}
	return &r, nil
}

// open opens the provider. Up passes the bind mounts' roots, which a kind
// or kind-aws cluster mounts when it is made.
func (b *Backend) open(ctx context.Context, roots []string) (cluster.Provider, error) {
	opts, err := providerOptions(b.provider, b.res.ProviderOptions.Value, roots)
	if err != nil {
		return nil, err
	}
	return b.rt.Open(ctx, b.provider, opts)
}

// RuntimeStateDir is where the providers kind-compose opens keep their
// files: .clusters in the state directory.
func RuntimeStateDir() (string, error) {
	base, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(base, ".clusters"))
}

// providerOptions are the backend's provider options with what kind-compose
// adds: the bind mounts' roots on a kind or kind-aws cluster's nodes, and a
// kind-aws cluster made without its data services, which the backend
// installs into the project's namespace instead. The backend's own options
// are never changed.
func providerOptions(provider string, opts any, roots []string) (any, error) {
	if provider == clusters.KindAWS {
		o, err := clusters.KindAWSOptionsOf(opts)
		if err != nil {
			return nil, err
		}
		return clusters.WithKindAWSOptions(opts, clusters.KindAWSOptions{
			ClusterOnly: true,
			Mounts:      append(slices.Clone(o.Mounts), uncovered(o.Mounts, roots)...),
		})
	}
	switch o := opts.(type) {
	case *kind.Options:
		var c kind.Options
		if o != nil {
			c = *o
		}
		c.Mounts = slices.Clone(c.Mounts)
		have := make([]string, 0, len(c.Mounts))
		for _, m := range c.Mounts {
			have = append(have, m.HostPath)
		}
		for _, r := range uncovered(have, roots) {
			c.Mounts = append(c.Mounts, kind.Mount{HostPath: r})
		}
		return &c, nil
	}
	return opts, nil
}

// uncovered are the roots no path in have covers: mounting one twice would
// fail the node's creation.
func uncovered(have, roots []string) []string {
	var out []string
	for _, r := range roots {
		if !Covers(have, []string{r}) {
			out = append(out, r)
		}
	}
	return out
}

// Describe implements Target.
func (b *Backend) Describe() string { return b.inner.Describe() }

// Namespace implements Target.
func (b *Backend) Namespace() string { return b.inner.Namespace() }

// Platform implements Target.
func (b *Backend) Platform(ctx context.Context) (string, error) { return b.inner.Platform(ctx) }

// RenderOptions implements Target.
func (b *Backend) RenderOptions(o *render.Options) { b.inner.RenderOptions(o) }

// NamespaceHoldsVolumes implements Target.
func (b *Backend) NamespaceHoldsVolumes() bool { return b.inner.NamespaceHoldsVolumes() }

// LoadImages implements Target.
func (b *Backend) LoadImages(ctx context.Context, w io.Writer, req LoadRequest) error {
	return b.inner.LoadImages(ctx, w, req)
}

// Publish implements Target.
func (b *Backend) Publish(ctx context.Context, ports []Port) error {
	return b.inner.Publish(ctx, ports)
}

// Bindings implements Target.
func (b *Backend) Bindings(ctx context.Context) ([]Binding, error) { return b.inner.Bindings(ctx) }

// Connect implements Target.
func (b *Backend) Connect(ctx context.Context) (*Cluster, error) {
	if b.adoptsVCluster() {
		if err := b.openAdopted(ctx, nil, false); err != nil {
			return nil, err
		}
	}
	return b.inner.Connect(ctx)
}

// Up implements Target: the provider makes the cluster when it is missing
// (unless create is never), then the project runs on it, then a kind-aws
// cluster's data services are installed into the project's namespace.
func (b *Backend) Up(ctx context.Context, w io.Writer, req Requirements) (*Cluster, error) {
	roots := MountRoots(req.Binds)
	p, err := b.open(ctx, roots)
	if err != nil {
		return nil, err
	}
	create := b.block.Create
	if req.Create != "" {
		create = req.Create
	}
	started, err := b.startNode(ctx, w, req.DryRun)
	if err != nil {
		return nil, err
	}
	info, err := b.lookup(ctx, p, started)
	created := false
	switch {
	case errors.Is(err, cluster.ErrNotFound) && create == config.CreateNever:
		return nil, fmt.Errorf("%s cluster %s does not exist, and create is %s", b.provider, b.ref.Name, config.CreateNever)
	case errors.Is(err, cluster.ErrNotFound) && req.DryRun:
		output.Progress(w, "Creating %s cluster %s", b.provider, b.ref.Name)
		return nil, ErrNotRunning
	case errors.Is(err, cluster.ErrNotFound):
		output.Progress(w, "Creating %s cluster %s", b.provider, b.ref.Name)
		if _, err = p.Ensure(ctx, cluster.Request{Ref: b.ref}); err != nil {
			return nil, err
		}
		created = true
	case err != nil:
		return nil, err
	}
	if b.block.Own && !created {
		if cerr := b.claim(ctx, w, p, info, roots, req.DryRun); cerr != nil {
			return nil, cerr
		}
	}
	switch {
	case b.adoptsVCluster():
		if verr := b.openAdopted(ctx, p, !req.DryRun); verr != nil {
			return nil, verr
		}
	case !b.nodes:
		if kerr := b.writeKubeconfig(ctx, p); kerr != nil {
			return nil, kerr
		}
	}
	c, err := b.inner.Up(ctx, w, req)
	if err != nil || req.DryRun {
		return c, err
	}
	if err := b.install(ctx, w, p, c, true); err != nil {
		return nil, err
	}
	if err := b.addons(ctx, w, p, c, true); err != nil {
		return nil, err
	}
	return c, b.writeRecord()
}

// contextName is the one context in the backend's kubeconfig file: the
// existing cluster's own context, so a context target that now runs as a
// backend keeps its port-forwarder, or kind-compose.
func (b *Backend) contextName() string {
	if o, ok := b.res.ProviderOptions.Value.(*existing.Options); ok && o != nil && o.Context != "" {
		return o.Context
	}
	return backendContext
}

// writeKubeconfig writes the session's kubeconfig for the inner context
// target and its port-forwarder, its one context renamed.
func (b *Backend) writeKubeconfig(ctx context.Context, p cluster.Provider) error {
	s, err := p.Open(ctx, b.ref)
	if err != nil {
		return err
	}
	defer s.Close() //nolint:errcheck // a session holds nothing to flush
	return b.writeSessionKubeconfig(ctx, s)
}

// writeSessionKubeconfig writes s's kubeconfig as writeKubeconfig does.
func (b *Backend) writeSessionKubeconfig(ctx context.Context, s cluster.Session) error {
	raw, err := s.Kubeconfig(ctx)
	if err != nil {
		return err
	}
	cfg, err := clientcmd.Load(raw)
	if err != nil {
		return err
	}
	cur, ok := cfg.Contexts[cfg.CurrentContext]
	if !ok {
		for _, c := range cfg.Contexts {
			cur = c
			break
		}
	}
	if cur == nil {
		return fmt.Errorf("%s cluster %s: its kubeconfig has no context", b.provider, b.ref.Name)
	}
	cfg.Contexts = map[string]*clientcmdapi.Context{b.contextName(): cur}
	cfg.CurrentContext = b.contextName()
	out, err := clientcmd.Write(*cfg)
	if err != nil {
		return err
	}
	return writeFileAtomic(b.kubeconfig(), out)
}

// install installs (or, with up false, uninstalls) a kind-aws cluster's
// data services into the project's namespace, on the cluster's session,
// or the vcluster's when one is layered on it.
func (b *Backend) install(ctx context.Context, w io.Writer, p cluster.Provider, c *Cluster, up bool) error {
	if b.services == nil {
		return nil
	}
	s, err := b.session(ctx, p, c)
	if err != nil {
		return err
	}
	defer s.Close() //nolint:errcheck // a session holds nothing to flush
	a, err := b.servicesAddon(ctx)
	if err != nil {
		return err
	}
	if !up {
		output.Progress(w, "Uninstalling kind-aws data services from %s", b.inner.Namespace())
		return a.Uninstall(ctx, s)
	}
	output.Progress(w, "Installing kind-aws data services into %s", b.inner.Namespace())
	if _, err = a.Install(ctx, s); err != nil {
		return b.servicesError(err)
	}
	return nil
}

// servicesError is err from installing the data services, with what to do
// when the eks add-on refused the cluster (*cluster.UnsupportedError,
// before it changed anything): it installs nothing cluster-wide, so on a
// cluster or vcluster a kind-aws file adopts, what it names missing (such
// as cert-manager, for a data service that serves TLS) is the user's to
// install there. The add-on's error is kept whole and still matches.
func (b *Backend) servicesError(err error) error {
	var ue *cluster.UnsupportedError
	if !errors.As(err, &ue) {
		return fmt.Errorf("installing the kind-aws data services into %s: %w", b.inner.Namespace(), err)
	}
	return fmt.Errorf(
		"the kind-aws data services cannot be installed into %s on %s: %w; "+
			"kind-compose installs them alone and nothing cluster-wide, so install what is missing "+
			"(cert-manager, for a data service that serves TLS) on that cluster, then run up again; "+
			"a kind-aws cluster made before localcloud-aws 0.3.0 can be recreated instead",
		b.inner.Namespace(), b.Describe(), err,
	)
}

// session is the session the add-on installs on: the cluster's, or the
// vcluster's, layered on it.
func (b *Backend) session(ctx context.Context, p cluster.Provider, c *Cluster) (cluster.Session, error) {
	if b.adoptsVCluster() {
		vp, err := b.layer(ctx, p)
		if err != nil {
			return nil, err
		}
		if _, err = vp.Lookup(ctx, b.vclusterRef()); errors.Is(err, cluster.ErrNotFound) {
			return nil, ErrNotRunning
		} else if err != nil {
			return nil, err
		}
		return vp.Open(ctx, b.vclusterRef())
	}
	vc, ok := b.inner.(*VCluster)
	if !ok {
		return p.Open(ctx, b.ref)
	}
	host := c
	if c != nil && c.Host != nil {
		host = c.Host
	}
	if host == nil {
		hc, err := vc.Kind.Connect(ctx)
		if err != nil {
			return nil, err
		}
		host = hc
	}
	lp, err := vc.vcProvider(ctx, host, nil, nil)
	if err != nil {
		return nil, err
	}
	if _, err = lp.Lookup(ctx, vc.ref()); errors.Is(err, cluster.ErrNotFound) {
		return nil, ErrNotRunning
	} else if err != nil {
		return nil, err
	}
	exp, err := vc.expose(ctx, host)
	if err != nil {
		return nil, err
	}
	vp, err := vc.vcProvider(ctx, host, nil, exp)
	if err != nil {
		return nil, err
	}
	return vp.Open(ctx, vc.ref())
}

// addons installs (or, with up false, uninstalls, last first) the backend's
// add-ons (its addons: lists, --addon and overrides) on the environment's
// cluster: the provider's, or the vcluster's layered on it. Each comes from
// the runtime: compiled in, or the plugin cluster/addon/<name>.
//
// The runtime's own Up is not used: it ensures the cluster itself, where
// kind-compose has already looked it up, created it only as create allows,
// claimed or recreated it and started its node, and it would refuse a
// shared cluster kind-compose did not make.
func (b *Backend) addons(ctx context.Context, w io.Writer, p cluster.Provider, c *Cluster, up bool) error {
	choices := runtime.AddonChoices(b.res)
	if len(choices) == 0 {
		return nil
	}
	s, err := b.session(ctx, p, c)
	if err != nil {
		return err
	}
	defer s.Close() //nolint:errcheck // a session holds nothing to flush
	opened := make([]addon.Addon, 0, len(choices))
	for _, ch := range choices {
		a, err := b.openAddon(ctx, ch)
		if err != nil {
			return err
		}
		opened = append(opened, a)
	}
	if !up {
		for _, a := range slices.Backward(opened) {
			output.Progress(w, "Uninstalling add-on %s", a.Name())
			if err := a.Uninstall(ctx, s); err != nil {
				return fmt.Errorf("uninstalling %s: %w", a.Name(), err)
			}
		}
		return nil
	}
	for _, a := range opened {
		output.Progress(w, "Installing add-on %s", a.Name())
		if _, err := a.Install(ctx, s); err != nil {
			return fmt.Errorf("installing %s: %w", a.Name(), err)
		}
	}
	return nil
}

// openAddon opens one add-on with the options stack-spec decoded for it.
func (b *Backend) openAddon(ctx context.Context, ch runtime.AddonChoice) (addon.Addon, error) {
	if _, err := b.rt.Addon(ctx, ch.Name); err != nil {
		return nil, err
	}
	a, err := b.rt.Addons.Open(ctx, ch.Name, ch.Value, b.rt.Settings())
	if err != nil {
		return nil, fmt.Errorf("opening add-on %s: %w", ch.Name, err)
	}
	return a, nil
}

// Down implements Target. With volumes it uninstalls the data services
// first, and removes the record last.
func (b *Backend) Down(ctx context.Context, w io.Writer, req DownRequest) error {
	if req.Volumes && !req.DryRun && (b.services != nil || len(b.res.Addons) > 0) {
		if err := b.uninstall(ctx, w); err != nil {
			return err
		}
	}
	// Read before the inner down -v removes the project's state.
	legacy := b.block.Own && b.madeByEarlierRelease()
	if err := b.inner.Down(ctx, w, req); err != nil {
		return err
	}
	if req.Volumes && b.block.Own {
		if err := b.deleteOwn(ctx, w, req.DryRun, legacy); err != nil {
			return err
		}
	}
	if req.Volumes && !req.DryRun {
		if err := os.Remove(filepath.Join(b.dir, backendRecord)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Remove(b.kubeconfig()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// uninstall removes the add-ons, then the data services, from a cluster
// that is still there.
func (b *Backend) uninstall(ctx context.Context, w io.Writer) error {
	p, err := b.open(ctx, nil)
	if err != nil {
		return err
	}
	switch _, err = p.Lookup(ctx, b.ref); {
	case errors.Is(err, cluster.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	if err := b.addons(ctx, w, p, nil, false); errors.Is(err, ErrNotRunning) {
		return nil // a vcluster already gone took its add-ons with it
	} else if err != nil {
		return err
	}
	return b.install(ctx, w, p, nil, false)
}

// Outputs implements Outputter: a kind-aws cluster's data services' names,
// KIND_AWS_..., as its target provider plugin offered them.
func (b *Backend) Outputs(ctx context.Context) (prefix string, outputs map[string]string, err error) {
	o, err := b.addonOutputs(ctx)
	if err != nil || o == nil {
		return "", nil, err
	}
	return o.Prefix, o.Values, nil
}

func (b *Backend) addonOutputs(ctx context.Context) (*addon.Outputs, error) {
	if b.services == nil {
		return nil, nil //nolint:nilnil // none is not an error
	}
	a, err := b.servicesAddon(ctx)
	if err != nil {
		return nil, err
	}
	out, ok := a.(addon.Outputter)
	if !ok {
		return nil, nil //nolint:nilnil // none is not an error
	}
	return out.Outputs(ctx)
}

// servicesAddon is the eks add-on (the localcloud-io plugin, through the
// runtime) for the kind-aws file's data services in the project's
// namespace: servicesOnly, so it never installs or removes the cluster's
// own add-ons, which are the provider's (or the adopted cluster's).
func (b *Backend) servicesAddon(ctx context.Context) (addon.Addon, error) {
	d, err := b.rt.Addon(ctx, clusters.EKSAddon)
	if err != nil {
		return nil, err
	}
	opts, ok := d.Options().(*cpplugin.RawOptions)
	if !ok {
		return nil, fmt.Errorf("add-on %s: options are %T, want the plugin's", clusters.EKSAddon, d.Options())
	}
	body, err := yaml.Marshal(map[string]any{
		"config":       string(b.services),
		"namespace":    b.inner.Namespace(),
		"servicesOnly": true,
	})
	if err != nil {
		return nil, err
	}
	if err = opts.Set(body); err != nil {
		return nil, fmt.Errorf("add-on %s: %w", clusters.EKSAddon, err)
	}
	a, err := b.rt.Addons.Open(ctx, clusters.EKSAddon, opts, b.rt.Settings())
	if err != nil {
		return nil, fmt.Errorf("opening add-on %s: %w", clusters.EKSAddon, err)
	}
	return a, nil
}

// kindTarget is the kind target the project runs on, under a vcluster or
// not; nil for a cluster kind-compose does not reach the node of.
func (b *Backend) kindTarget() *Kind {
	switch t := b.inner.(type) {
	case *Kind:
		return t
	case *VCluster:
		return t.Kind
	}
	return nil
}

// startNode starts a kind or kind-aws cluster's stopped node, as an earlier
// release's down left the project's own cluster.
func (b *Backend) startNode(ctx context.Context, w io.Writer, dryRun bool) (bool, error) {
	k := b.kindTarget()
	if k == nil {
		return false, nil
	}
	node, err := docker.Inspect(ctx, k.node())
	if errors.Is(err, docker.ErrNotFound) {
		return false, nil
	}
	if err != nil || node.State == docker.StateRunning {
		return false, err
	}
	output.Progress(w, "Starting %s", k.Describe())
	if dryRun {
		return false, ErrNotRunning
	}
	_, err = docker.Output(ctx, "start", k.node())
	return err == nil, err
}

// startedWait is how long lookup keeps asking about a node it just started,
// every lookupEvery.
var (
	startedWait = 3 * time.Minute
	lookupEvery = 2 * time.Second
)

// lookup asks the provider about the cluster. On a node just started the
// API server answers before its RBAC has finished bootstrapping, so the
// provider's first questions can be refused: those are asked again until
// startedWait has passed.
func (b *Backend) lookup(ctx context.Context, p cluster.Provider, started bool) (*cluster.Info, error) {
	info, err := p.Lookup(ctx, b.ref)
	if !started {
		return info, err
	}
	deadline := time.Now().Add(startedWait)
	for err != nil && !errors.Is(err, cluster.ErrNotFound) && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lookupEvery):
		}
		info, err = p.Lookup(ctx, b.ref)
	}
	return info, err
}

// errNotOurs refuses a cluster the project should own that kind-compose did
// not make for it.
func (b *Backend) errNotOurs() error {
	return fmt.Errorf(
		"%s cluster %s already exists and was not created by kind-compose for this project; name another cluster, or use it as a shared one",
		b.provider,
		b.ref.Name,
	)
}

// claim makes an existing cluster the project's own: it adopts one an
// earlier release made for this project (its state file says so), refuses
// any other kind-compose did not make, and recreates a kind or kind-aws
// cluster whose nodes do not mount the project's bind mounts, carrying the
// named volumes across.
func (b *Backend) claim(
	ctx context.Context,
	w io.Writer,
	p cluster.Provider,
	info *cluster.Info,
	roots []string,
	dryRun bool,
) error {
	if info.Owner != clusters.Owner {
		if !b.madeByEarlierRelease() {
			return b.errNotOurs()
		}
		if !dryRun {
			if _, err := p.Ensure(ctx, cluster.Request{Ref: b.ref, Adopt: true}); err != nil {
				return err
			}
		}
	}
	k := b.kindTarget()
	if k == nil {
		return nil
	}
	mounted, err := docker.BindSources(ctx, k.node())
	if err != nil {
		return err
	}
	if Covers(mounted, roots) {
		return nil
	}
	mounts := MountRoots(append(slices.DeleteFunc(mounted, kindsOwnMount), roots...))
	output.Progress(w, "Recreating %s to mount %s (named volumes are kept)", k.Describe(), strings.Join(mounts, ", "))
	if dryRun {
		return ErrNotRunning
	}
	backup, err := k.saveVolumes(ctx)
	if err != nil {
		return err
	}
	if derr := p.Delete(ctx, b.ref); derr != nil {
		return derr
	}
	np, err := b.open(ctx, mounts)
	if err != nil {
		return err
	}
	if _, err = np.Ensure(ctx, cluster.Request{Ref: b.ref}); err != nil {
		return fmt.Errorf("%w (named volumes are saved in %s)", err, backup)
	}
	// A new cluster holds none of the images loaded into the old one.
	if err = os.Remove(k.loadedPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return k.restoreVolumes(ctx, backup)
}

// kindsOwnMount is a bind mount kind gives every node itself.
func kindsOwnMount(path string) bool { return path == "/lib/modules" }

// madeByEarlierRelease reports a cluster an earlier kind-compose made as
// this project's own kind cluster, before clusters came from providers.
func (b *Backend) madeByEarlierRelease() bool {
	s, err := (&Kind{dir: b.dir}).readState()
	return err == nil && s.Cluster == b.ref.Name && !s.Shared
}

// deleteOwn deletes the project's own cluster for down -v when kind-compose
// made it: through the provider, after adopting one an earlier release
// made for the project (legacy). One kind-compose did not make is left.
func (b *Backend) deleteOwn(ctx context.Context, w io.Writer, dryRun, legacy bool) error {
	p, err := b.open(ctx, nil)
	if err != nil {
		return err
	}
	info, err := p.Lookup(ctx, b.ref)
	if errors.Is(err, cluster.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Owner != clusters.Owner && !legacy {
		output.Progress(w, "%s cluster %s is left: kind-compose did not create it", b.provider, b.ref.Name)
		return nil
	}
	output.Progress(w, "Deleting %s cluster %s", b.provider, b.ref.Name)
	if dryRun {
		return nil
	}
	if info.Owner != clusters.Owner {
		if _, err = p.Ensure(ctx, cluster.Request{Ref: b.ref, Adopt: true}); err != nil {
			return err
		}
	}
	return p.Delete(ctx, b.ref)
}
