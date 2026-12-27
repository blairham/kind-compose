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

	"github.com/blairham/cluster-providers/addon"
	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"
	kindawsaddons "github.com/blairham/kind-aws/addons"
	kindawsconfig "github.com/blairham/kind-aws/addons/config"
	kindaws "github.com/blairham/kind-aws/provider"
	"github.com/blairham/stack-spec/backends"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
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
	block    clusters.Block
	inner    Target
	drivers  *cluster.Registry
	res      *backends.Resolved
	services *kindawsconfig.File
	project  string
	dir      string
	provider string
	ref      cluster.Ref
	nodes    bool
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
var nodeProviders = []string{kind.Name(), kindaws.Name()}

// NewBackend returns the target for a resolved backend.
func NewBackend(project string, res *backends.Resolved, drivers *cluster.Registry, o BackendOptions) (*Backend, error) {
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	b := &Backend{
		drivers: drivers, res: res, project: project,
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
	b.absolutePaths(o.Dir)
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
		if b.res.VCluster.Value {
			return nil, fmt.Errorf(
				"a vcluster needs a kind cluster kind-compose reaches the node of (%v), and the backend's provider is %s",
				nodeProviders,
				b.provider,
			)
		}
		t.Context, t.Kubeconfig = backendContext, b.kubeconfig()
		r, err := NewRemote(b.project, t)
		if err != nil {
			return nil, err
		}
		r.describe = b.provider + " cluster " + b.ref.Name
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
	return NewVCluster(k)
}

// absolutePaths makes the provider options' file paths absolute against
// the project's directory, as kind-compose.yml's are.
func (b *Backend) absolutePaths(dir string) {
	abs := func(p *string) {
		if *p != "" && !filepath.IsAbs(*p) && dir != "" {
			*p = filepath.Join(dir, *p)
		}
	}
	switch o := b.res.ProviderOptions.Value.(type) {
	case *kindaws.Options:
		abs(&o.Config)
	case *existing.Options:
		abs(&o.Kubeconfig)
	case *kind.Options:
		for i := range o.Mounts {
			abs(&o.Mounts[i].HostPath)
		}
	}
}

// servicesFile is a kind-aws cluster's file when it holds data services:
// they run in the project's namespace, as kind-aws's target provider
// installed them, not in the cluster's own instance.
func (b *Backend) servicesFile() (*kindawsconfig.File, error) {
	o, ok := b.res.ProviderOptions.Value.(*kindaws.Options)
	if !ok || o == nil || o.Config == "" {
		return nil, nil //nolint:nilnil // none is not an error
	}
	raw, err := os.ReadFile(o.Config)
	if err != nil {
		return nil, fmt.Errorf("kind-aws config: %w", err)
	}
	// The cluster sections are the provider's to check; only the data
	// services are read here, and a file without any installs nothing.
	var probe kindawsconfig.File
	if err = yaml.Unmarshal(raw, &probe); err != nil || !probe.HasServices() {
		return nil, nil //nolint:nilerr,nilnil // the provider reports a file it cannot read
	}
	f, err := kindawsconfig.ParseServices(raw, os.Getenv)
	if err != nil {
		return nil, fmt.Errorf("kind-aws config %s: %w", o.Config, err)
	}
	return f, nil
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
	opts := providerOptions(b.res.ProviderOptions.Value, roots)
	settings := cluster.Settings{
		Owner:    clusters.Owner,
		StateDir: filepath.Join(b.dir, "..", ".clusters"),
		Env:      os.Environ(),
	}
	if abs, err := filepath.Abs(settings.StateDir); err == nil {
		settings.StateDir = abs
	}
	return b.drivers.Open(ctx, b.provider, opts, settings)
}

// providerOptions are the backend's provider options with what kind-compose
// adds: the bind mounts' roots on a kind or kind-aws cluster's nodes, and a
// kind-aws cluster made without its data services, which the backend
// installs into the project's namespace instead. The backend's own options
// are never changed.
func providerOptions(opts any, roots []string) any {
	switch o := opts.(type) {
	case *kind.Options:
		var c kind.Options
		if o != nil {
			c = *o
		}
		c.Mounts = slices.Clone(c.Mounts)
		for _, r := range roots {
			c.Mounts = append(c.Mounts, kind.Mount{HostPath: r})
		}
		return &c
	case *kindaws.Options:
		var c kindaws.Options
		if o != nil {
			c = *o
		}
		c.ClusterOnly = true
		c.Mounts = append(slices.Clone(c.Mounts), roots...)
		return &c
	case nil:
		return nil
	}
	return opts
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
func (b *Backend) Connect(ctx context.Context) (*Cluster, error) { return b.inner.Connect(ctx) }

// Up implements Target: the provider makes the cluster when it is missing
// (unless create is never), then the project runs on it, then a kind-aws
// cluster's data services are installed into the project's namespace.
func (b *Backend) Up(ctx context.Context, w io.Writer, req Requirements) (*Cluster, error) {
	p, err := b.open(ctx, MountRoots(req.Binds))
	if err != nil {
		return nil, err
	}
	create := b.block.Create
	if req.Create != "" {
		create = req.Create
	}
	switch _, err = p.Lookup(ctx, b.ref); {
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
	case err != nil:
		return nil, err
	}
	if !b.nodes {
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
	return c, b.writeRecord()
}

// writeKubeconfig writes the session's kubeconfig for the inner context
// target and its port-forwarder, its one context renamed.
func (b *Backend) writeKubeconfig(ctx context.Context, p cluster.Provider) error {
	s, err := p.Open(ctx, b.ref)
	if err != nil {
		return err
	}
	defer s.Close() //nolint:errcheck // a session holds nothing to flush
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
	cfg.Contexts = map[string]*clientcmdapi.Context{backendContext: cur}
	cfg.CurrentContext = backendContext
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
	a := kindawsaddons.Services(kindawsaddons.ServicesOptions{File: b.services, Namespace: b.inner.Namespace()})
	if !up {
		output.Progress(w, "Uninstalling kind-aws data services from %s", b.inner.Namespace())
		return a.Uninstall(ctx, s)
	}
	output.Progress(w, "Installing kind-aws data services into %s", b.inner.Namespace())
	_, err = a.Install(ctx, s)
	return err
}

// session is the session the add-on installs on: the cluster's, or the
// vcluster's, layered on it.
func (b *Backend) session(ctx context.Context, p cluster.Provider, c *Cluster) (cluster.Session, error) {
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
	vp, err := vc.vcProvider(host, nil)
	if err != nil {
		return nil, err
	}
	return vp.Open(ctx, vc.ref())
}

// Down implements Target. With volumes it uninstalls the data services
// first, and removes the record last.
func (b *Backend) Down(ctx context.Context, w io.Writer, req DownRequest) error {
	if req.Volumes && !req.DryRun && b.services != nil {
		if err := b.uninstall(ctx, w); err != nil {
			return err
		}
	}
	if err := b.inner.Down(ctx, w, req); err != nil {
		return err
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

// uninstall removes the data services from a cluster that is still there.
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
	return b.install(ctx, w, p, nil, false)
}

// Outputs implements Outputter: a kind-aws cluster's data services' names,
// KIND_AWS_..., as its target provider offered them.
func (b *Backend) Outputs(ctx context.Context) (prefix string, outputs map[string]string, err error) {
	o, err := b.addonOutputs(ctx)
	if err != nil || o == nil {
		return "", nil, err
	}
	return o.Prefix, o.Values, nil
}

// Provided implements ServiceProvider: the services a kind-aws cluster's
// data services provide to fragments.
func (b *Backend) Provided(ctx context.Context) (map[string]*targetv1.ProvidedService, error) {
	o, err := b.addonOutputs(ctx)
	if err != nil || o == nil {
		return nil, err
	}
	out := make(map[string]*targetv1.ProvidedService, len(o.Services))
	for name, s := range o.Services {
		ps := &targetv1.ProvidedService{
			Capabilities: map[string]*targetv1.Capability{},
			Outputs:      s.Outputs,
			Secrets:      map[string]*targetv1.SecretRef{},
		}
		for cname, c := range s.Capabilities {
			ps.Capabilities[cname] = &targetv1.Capability{Outputs: c.Outputs, Secrets: c.Secrets}
		}
		for sname, r := range s.Secrets {
			ps.Secrets[sname] = &targetv1.SecretRef{Namespace: r.Namespace, Name: r.Name, Keys: r.Keys}
		}
		out[name] = ps
	}
	return out, nil
}

func (b *Backend) addonOutputs(ctx context.Context) (*addon.Outputs, error) {
	if b.services == nil {
		return nil, nil //nolint:nilnil // none is not an error
	}
	a := kindawsaddons.Services(kindawsaddons.ServicesOptions{File: b.services, Namespace: b.inner.Namespace()})
	out, ok := a.(addon.Outputter)
	if !ok {
		return nil, nil //nolint:nilnil // none is not an error
	}
	return out.Outputs(ctx)
}
