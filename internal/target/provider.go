// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/pkg/plugin"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// ProviderBinary is a provider plugin's binary, as the plugin registry
// resolved it.
type ProviderBinary struct {
	Address string `json:"address"`
	Version string `json:"version"`
	Path    string `json:"path"`
	Digest  string `json:"digest"` // sha256:<hex> of the file at Path
}

// Providers finds the provider plugins kind-compose.yml requires. The
// command line supplies it from the plugin registry host.
type Providers interface {
	// Provider resolves, verifies and installs the provider by name.
	Provider(ctx context.Context, name string) (ProviderBinary, error)
	// Env is added to a provider process's environment (dev overrides).
	Env() []string
}

// FileDigest is sha256:<hex> of the file at path.
func FileDigest(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // a plugin binary the registry resolved
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// Provider is a target whose cluster, and the services beside the project,
// come from a target provider plugin (docs/design-target-providers.md). The
// provider's Ensure returns a cluster handle, and the project runs on that
// cluster through the target kind-compose already has for it: a shared kind
// cluster it never creates, stops or deletes, or a context: target.
type Provider struct {
	inner      Target
	configured *targetv1.ConfigureResponse // a dry-run Configure's answer, asked once
	providers  Providers
	state      *providerState
	cfg        config.Target
	project    string
	name       string
	dir        string
}

// providerState is what up records for the commands after it: the binary
// that set the target up (down runs that one, not whatever the lock names
// now), the handle, and where the services went.
type providerState struct {
	Binary  ProviderBinary  `json:"binary"`
	Into    installedInto   `json:"into"`
	Cluster json.RawMessage `json:"cluster"`
}

type installedInto struct {
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context"`
	Namespace  string `json:"namespace"`
	// VCluster is set under isolation: vcluster, where the above is the
	// vcluster's.
	VCluster *installedVCluster `json:"vcluster,omitempty"`
}

type installedVCluster struct {
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context"`
	Namespace  string `json:"namespace"` // where the vcluster runs on the host
	Name       string `json:"name"`
}

// installedIn is where Install puts the services: c, and under isolation:
// vcluster its host and the vcluster's name.
func installedIn(c *Cluster) installedInto {
	in := installedInto{Kubeconfig: c.Kubeconfig, Context: c.Context, Namespace: c.Namespace}
	if c.Host != nil {
		in.VCluster = &installedVCluster{
			Kubeconfig: c.Host.Kubeconfig, Context: c.Host.Context, Namespace: c.Host.Namespace,
			Name: vclusterRelease,
		}
	}
	return in
}

func (i installedInto) kube() *targetv1.Kube {
	return &targetv1.Kube{Kubeconfig: i.Kubeconfig, Context: i.Context, Namespace: i.Namespace}
}

func (i installedInto) vcluster() *targetv1.VCluster {
	if i.VCluster == nil {
		return nil
	}
	v := i.VCluster
	return &targetv1.VCluster{
		Host: &targetv1.Kube{Kubeconfig: v.Kubeconfig, Context: v.Context, Namespace: v.Namespace},
		Name: v.Name,
	}
}

// NewProvider returns the provider target name of kind-compose.yml.
func NewProvider(project, name string, t config.Target, providers Providers) (*Provider, error) {
	if providers == nil {
		return nil, fmt.Errorf("target %q: provider targets need kind-compose's plugin registry", name)
	}
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	return &Provider{
		project:   project,
		name:      name,
		cfg:       t,
		providers: providers,
		dir:       filepath.Join(base, compose.DNSName(project), "provider-"+compose.DNSName(name)),
	}, nil
}

func (p *Provider) statePath() string { return filepath.Join(p.dir, "provider.json") }

func (p *Provider) readState() (*providerState, error) {
	if p.state != nil {
		return p.state, nil
	}
	b, err := os.ReadFile(p.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // no state: never set up
	}
	if err != nil {
		return nil, err
	}
	var s providerState
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", p.statePath(), err)
	}
	p.state = &s
	return &s, nil
}

func (p *Provider) writeState(s *providerState) error {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	p.state = s
	return os.Rename(tmp, p.statePath())
}

func (s *providerState) cluster() (*targetv1.Cluster, error) {
	c := &targetv1.Cluster{}
	return c, protojson.Unmarshal(s.Cluster, c)
}

// common is what every request carries.
func (p *Provider) common(dryRun bool) *targetv1.Common {
	return &targetv1.Common{
		Project:   p.project,
		Target:    p.name,
		Config:    p.cfg.ProviderConfig,
		StateDir:  filepath.Join(p.dir, "plugin"),
		Namespace: p.Namespace(),
		DryRun:    dryRun,
	}
}

// open starts a provider binary, refusing one whose content is no longer
// what was recorded.
func (p *Provider) open(ctx context.Context, bin ProviderBinary, w io.Writer) (*plugin.Provider, error) {
	got, err := FileDigest(bin.Path)
	if err != nil || got != bin.Digest {
		return nil, fmt.Errorf("the provider that set target %s up, %s %s (%s), is no longer on this machine: "+
			"pin %s in kind-compose.lock and run kind-compose init", p.name, bin.Address, bin.Version, bin.Digest, bin.Version)
	}
	if err := os.MkdirAll(filepath.Join(p.dir, "plugin"), 0o700); err != nil {
		return nil, err
	}
	return plugin.Open(ctx, bin.Path, p.providers.Env(), w)
}

// inner is the target the handle names.
func (p *Provider) innerFor(c *targetv1.Cluster) (Target, error) {
	switch h := c.GetHandle().(type) {
	case *targetv1.Cluster_Kind:
		k, err := NewKind(p.project, &config.KindTarget{
			Name: h.Kind.GetName(), Shared: true, Create: config.CreateNever,
		})
		if err != nil || p.cfg.Isolation != config.IsolationVCluster {
			if k != nil {
				k.keys = remoteKeysOf(p.project, p.cfg)
				k.keys.push = h.Kind.GetRegistryPush()
			}
			return k, err
		}
		return NewVCluster(k)
	case *targetv1.Cluster_Remote:
		if p.cfg.Isolation == config.IsolationVCluster {
			return nil, fmt.Errorf("target %s: isolation: vcluster needs a kind cluster, and provider %s gave a remote one",
				p.name, p.cfg.Provider)
		}
		t := p.cfg
		t.Context, t.Kubeconfig = c.GetContext(), c.GetKubeconfig()
		return NewRemote(p.project, t)
	default:
		return nil, fmt.Errorf("provider %s returned a cluster with no handle", p.cfg.Provider)
	}
}

// recorded is the inner target from up's recorded state, or ErrNotRunning.
func (p *Provider) recorded() (Target, error) {
	if p.inner != nil {
		return p.inner, nil
	}
	s, err := p.readState()
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("target %s has not been brought up: %w", p.name, ErrNotRunning)
	}
	c, err := s.cluster()
	if err != nil {
		return nil, err
	}
	in, err := p.innerFor(c)
	if err != nil {
		return nil, err
	}
	p.inner = in
	return in, nil
}

// Describe implements Target.
func (p *Provider) Describe() string {
	if in, err := p.recorded(); err == nil {
		return in.Describe() + " (provider " + p.cfg.Provider + ")"
	}
	return "provider " + p.cfg.Provider + " (target " + p.name + ")"
}

// Up implements Target: Configure, Ensure, the handle's own target's Up,
// then Install into what that returned.
func (p *Provider) Up(ctx context.Context, out io.Writer, req Requirements) (*Cluster, error) {
	w := &lockedWriter{w: out} // the provider's stderr is copied in from another goroutine
	bin, err := p.providers.Provider(ctx, p.cfg.Provider)
	if err != nil {
		return nil, err
	}
	prov, err := p.open(ctx, bin, w)
	if err != nil {
		return nil, err
	}
	defer prov.Close()
	progress := func(line string) { output.Progress(w, "%s", line) }
	cluster, err := p.ensure(ctx, prov, req, progress)
	if err != nil {
		return nil, err
	}
	if _, ok := cluster.GetHandle().(*targetv1.Cluster_Kind); ok {
		if rerr := p.refuseOnKind(); rerr != nil {
			return nil, rerr
		}
	}
	in, err := p.innerFor(cluster)
	if err != nil {
		return nil, err
	}
	c, err := in.Up(ctx, w, req)
	if err != nil {
		return nil, err
	}
	into := installedIn(c)
	install, err := prov.Install(ctx, &targetv1.InstallRequest{
		Common: p.common(req.DryRun), Cluster: cluster, Into: into.kube(), Vcluster: into.vcluster(),
	})
	if err == nil {
		_, err = plugin.Stream(install, progress)
	}
	if err != nil {
		return nil, p.callErr("Install", err)
	}
	p.inner = in
	if req.DryRun {
		return c, nil
	}
	if cerr := p.checkOutputs(ctx, prov, cluster, into); cerr != nil {
		return nil, cerr
	}
	raw, err := protojson.Marshal(cluster)
	if err != nil {
		return nil, err
	}
	err = p.writeState(&providerState{
		Binary: bin, Cluster: raw, Into: into,
	})
	return c, err
}

// ensure configures the provider and has it ensure the cluster, returning
// the handle. With no cluster and create: never, a dry run is ErrNotRunning.
func (p *Provider) ensure(
	ctx context.Context,
	prov *plugin.Provider,
	req Requirements,
	progress func(string),
) (*targetv1.Cluster, error) {
	conf, err := prov.Configure(ctx, &targetv1.ConfigureRequest{Common: p.common(req.DryRun)})
	if err != nil {
		return nil, p.callErr("Configure", err)
	}
	p.configured = conf
	for _, warning := range conf.GetWarnings() {
		progress("Warning: " + warning)
	}
	if p.cfg.Isolation == config.IsolationVCluster && !conf.GetVclusterInstall() {
		return nil, fmt.Errorf("target %s: provider %s cannot install into a vcluster", p.name, p.cfg.Provider)
	}
	// Refused before Ensure when the provider's file makes a kind cluster, so
	// nothing is created for a project that cannot run as it says.
	if h := conf.GetHandles(); len(h) == 1 && h[0] == "kind" {
		if rerr := p.refuseOnKind(); rerr != nil {
			return nil, rerr
		}
	}
	stream, err := prov.Ensure(ctx, &targetv1.EnsureRequest{Common: p.common(req.DryRun), Create: createOf(req.Create)})
	if err != nil {
		return nil, p.callErr("Ensure", err)
	}
	res, err := plugin.Stream(stream, progress)
	switch {
	case status.Code(err) == codes.NotFound && req.DryRun:
		return nil, ErrNotRunning
	case status.Code(err) == codes.NotFound:
		return nil, fmt.Errorf("provider %s: %s", p.cfg.Provider, status.Convert(err).Message())
	case err != nil:
		return nil, p.callErr("Ensure", err)
	case res.GetCluster() == nil:
		return nil, fmt.Errorf("provider %s: Ensure ended without a cluster", p.cfg.Provider)
	}
	return res.GetCluster(), nil
}

// callErr is a provider's error as the user reads it: a refusal
// (FailedPrecondition) or a config problem (InvalidArgument) as the provider
// wrote it, anything else with the call that failed.
func (p *Provider) callErr(call string, err error) error {
	s := status.Convert(err)
	switch s.Code() {
	case codes.FailedPrecondition, codes.InvalidArgument:
		return fmt.Errorf("provider %s: %s", p.cfg.Provider, s.Message())
	default:
		return fmt.Errorf("provider %s: %s: %s", p.cfg.Provider, call, s.Message())
	}
}

func createOf(v string) targetv1.Create {
	if v == config.CreateNever {
		return targetv1.Create_CREATE_NEVER
	}
	return targetv1.Create_CREATE_IF_MISSING
}

// Connect implements Target, through the recorded handle: only up calls
// Ensure.
func (p *Provider) Connect(ctx context.Context) (*Cluster, error) {
	in, err := p.recorded()
	if err != nil {
		return nil, err
	}
	return in.Connect(ctx)
}

// Namespace implements Target.
func (p *Provider) Namespace() string {
	if in, err := p.recorded(); err == nil {
		return in.Namespace()
	}
	if p.cfg.Namespace != "" && p.cfg.Isolation != config.IsolationVCluster {
		return p.cfg.Namespace
	}
	return compose.DNSName(p.project) // a vcluster's project namespace is always this
}

// Platform implements Target.
func (p *Provider) Platform(ctx context.Context) (string, error) {
	in, err := p.recorded()
	if err != nil {
		return "", err
	}
	return in.Platform(ctx)
}

// RenderOptions implements Target. Before the first up there is no handle;
// the project is then rendered as for a remote cluster, which assumes the
// least.
func (p *Provider) RenderOptions(o *render.Options) {
	if in, err := p.recorded(); err == nil {
		in.RenderOptions(o)
		return
	}
	// Before the first up there is no handle yet, but render runs first:
	// render as the handle the provider says its file produces, so a kind
	// cluster's binds are not refused as a remote cluster's would be. The
	// kind target's Up still checks them against the mounts Ensure reports.
	if p.configuredHandle() == "kind" {
		if in, err := p.innerFor(&targetv1.Cluster{
			Handle: &targetv1.Cluster_Kind{Kind: &targetv1.KindHandle{}},
		}); err == nil {
			in.RenderOptions(o)
			return
		}
	}
	if r, err := NewRemote(p.project, p.cfg); err == nil {
		r.RenderOptions(o)
	}
}

// configuredHandle is the one handle the provider's Configure says its file
// produces, or "" when it names none, several, or the provider cannot be
// started (up reports that error itself).
func (p *Provider) configuredHandle() string {
	conf, err := p.configure(context.Background())
	if err != nil || len(conf.GetHandles()) != 1 {
		return ""
	}
	return conf.GetHandles()[0]
}

// configure is the provider's answer to a dry-run Configure, asked once:
// it depends on the provider's file alone.
func (p *Provider) configure(ctx context.Context) (*targetv1.ConfigureResponse, error) {
	if p.configured != nil {
		return p.configured, nil
	}
	bin, err := p.providers.Provider(ctx, p.cfg.Provider)
	if err != nil {
		return nil, err
	}
	prov, err := p.open(ctx, bin, io.Discard)
	if err != nil {
		return nil, err
	}
	defer prov.Close()
	conf, err := prov.Configure(ctx, &targetv1.ConfigureRequest{Common: p.common(true)})
	if err != nil {
		return nil, p.callErr("Configure", err)
	}
	p.configured = conf
	return conf, nil
}

// Outputs implements Outputter: the values the project's compose files may
// interpolate, and their prefix. A name outside the prefix, or a prefix that
// is not upper case ending in _, is the provider's error.
func (p *Provider) Outputs(ctx context.Context) (prefix string, outputs map[string]string, err error) {
	conf, err := p.configure(ctx)
	if err != nil {
		return "", nil, err
	}
	prefix, outputs = conf.GetOutputPrefix(), conf.GetOutputs()
	if len(outputs) == 0 {
		return prefix, nil, nil
	}
	if !validPrefix.MatchString(prefix) {
		return "", nil, fmt.Errorf("provider %s: output prefix %q is not upper case ending in _", p.cfg.Provider, prefix)
	}
	var bad []string
	for name := range outputs {
		if !strings.HasPrefix(name, prefix) {
			bad = append(bad, name)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return "", nil, fmt.Errorf("provider %s: outputs outside its prefix %s: %s",
			p.cfg.Provider, prefix, strings.Join(bad, ", "))
	}
	return prefix, outputs, nil
}

var validPrefix = regexp.MustCompile(`^[A-Z][A-Z0-9_]*_$`)

// Provided implements ServiceProvider. A capability that guarantees an
// output the service does not have is the provider's error.
func (p *Provider) Provided(ctx context.Context) (map[string]*targetv1.ProvidedService, error) {
	conf, err := p.configure(ctx)
	if err != nil {
		return nil, err
	}
	var bad []string
	ns := p.Namespace()
	for name, s := range conf.GetProvided() {
		for c, guaranteed := range s.GetCapabilities() {
			for _, o := range guaranteed.GetOutputs() {
				if _, ok := s.GetOutputs()[o]; !ok {
					bad = append(bad, fmt.Sprintf("%s guarantees %s for %s and has no such output", name, o, c))
				}
			}
			for _, k := range guaranteed.GetSecrets() {
				if _, ok := s.GetSecrets()[k]; !ok {
					bad = append(bad, fmt.Sprintf("%s guarantees secret %s for %s and has no such secret", name, k, c))
				}
			}
		}
		// secretEnv reads one key of a Secret in the project's namespace.
		for k, ref := range s.GetSecrets() {
			switch {
			case ref.GetName() == "" || len(ref.GetKeys()) != 1:
				bad = append(bad, fmt.Sprintf("%s's secret %s names %q with keys %v; want a name and one key",
					name, k, ref.GetName(), ref.GetKeys()))
			case ref.GetNamespace() != "" && ref.GetNamespace() != ns:
				bad = append(bad, fmt.Sprintf("%s's secret %s is in namespace %s, not the project's %s",
					name, k, ref.GetNamespace(), ns))
			}
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return nil, fmt.Errorf("provider %s: %s", p.cfg.Provider, strings.Join(bad, "; "))
	}
	return conf.GetProvided(), nil
}

// LoadImages implements Target.
func (p *Provider) LoadImages(ctx context.Context, w io.Writer, req LoadRequest) error {
	in, err := p.recorded()
	if err != nil {
		return err
	}
	return in.LoadImages(ctx, w, req)
}

// NamespaceHoldsVolumes implements Target.
func (p *Provider) NamespaceHoldsVolumes() bool {
	in, err := p.recorded()
	return err != nil || in.NamespaceHoldsVolumes()
}

// Publish implements Target.
func (p *Provider) Publish(ctx context.Context, ports []Port) error {
	in, err := p.recorded()
	if err != nil {
		return err
	}
	return in.Publish(ctx, ports)
}

// Bindings implements Target.
func (p *Provider) Bindings(ctx context.Context) ([]Binding, error) {
	in, err := p.recorded()
	if err != nil {
		return nil, err
	}
	return in.Bindings(ctx)
}

// Down implements Target. Plain down leaves the provider alone: its cluster
// and services stay. With Volumes, the provider's services go first
// (Uninstall), then the project's volumes (the handle's target), then the
// cluster if the provider owns it (Delete), all through the binary that set
// the target up.
func (p *Provider) Down(ctx context.Context, out io.Writer, req DownRequest) error {
	w := &lockedWriter{w: out} // the provider's stderr is copied in from another goroutine
	s, err := p.readState()
	if err != nil || s == nil {
		return err
	}
	in, err := p.recorded()
	if err != nil {
		return err
	}
	if !req.Volumes {
		return in.Down(ctx, w, req)
	}
	c, err := s.cluster()
	if err != nil {
		return err
	}
	prov, err := p.open(ctx, s.Binary, w)
	if err != nil {
		return err
	}
	defer prov.Close()
	progress := func(line string) { output.Progress(w, "%s", line) }
	un, err := prov.Uninstall(ctx, &targetv1.UninstallRequest{
		Common: p.common(req.DryRun), Cluster: c, Into: s.Into.kube(), Vcluster: s.Into.vcluster(),
	})
	if err == nil {
		_, err = plugin.Stream(un, progress)
	}
	if err != nil {
		return p.callErr("Uninstall", err)
	}
	if err := in.Down(ctx, w, req); err != nil {
		return err
	}
	if c.GetOwnership() == targetv1.Ownership_OWNERSHIP_OWNED {
		del, err := prov.Delete(ctx, &targetv1.DeleteRequest{Common: p.common(req.DryRun), Cluster: c})
		if err == nil {
			_, err = plugin.Stream(del, progress)
		}
		if err != nil {
			return p.callErr("Delete", err)
		}
	}
	if req.DryRun {
		return nil
	}
	p.state, p.inner = nil, nil
	return os.RemoveAll(p.dir)
}

// lockedWriter serializes writes: kind-compose's progress lines and the
// provider's own stderr, which go-plugin copies from another goroutine, share
// one stream.
type lockedWriter struct {
	w  io.Writer
	mu sync.Mutex
}

func (l *lockedWriter) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(b)
}

// checkOutputs fails up when an output contradicts what the provider's
// Describe reports, now that the services exist. An output is checked when
// its value is host-shaped: a host, host:port, or a comma list of them, where
// a host has a dot. Each host must be one Describe reports for an endpoint
// (with that port, when one is given) or the name of a service it reports,
// as a bucket is. Anything else, a bare port or a plain name, is not
// checked. A provider that does not implement Describe is not checked.
func (p *Provider) checkOutputs(
	ctx context.Context, prov *plugin.Provider, cluster *targetv1.Cluster, into installedInto,
) error {
	_, outputs, err := p.Outputs(ctx)
	if err != nil || len(outputs) == 0 {
		return err
	}
	d, err := prov.Describe(ctx, &targetv1.DescribeRequest{
		Common: p.common(false), Cluster: cluster, Into: into.kube(), Vcluster: into.vcluster(),
	})
	if status.Code(err) == codes.Unimplemented {
		return nil
	}
	if err != nil {
		return p.callErr("Describe", err)
	}
	if bad := contradicted(outputs, d); len(bad) > 0 {
		return fmt.Errorf("provider %s: outputs that Describe contradicts: %s", p.cfg.Provider, strings.Join(bad, "; "))
	}
	return nil
}

// contradicted are the outputs whose hosts d does not report, described.
func contradicted(outputs map[string]string, d *targetv1.DescribeResponse) []string {
	ports := map[string][]uint32{} // host → its endpoints' ports
	names := map[string]bool{}
	for _, s := range d.GetServices() {
		names[s.GetName()] = true
		for _, e := range s.GetEndpoints() {
			ports[e.GetHost()] = append(ports[e.GetHost()], e.GetPort())
		}
	}
	var bad []string
	for _, name := range slices.Sorted(maps.Keys(outputs)) {
		for _, part := range strings.Split(outputs[name], ",") {
			host, port, hasPort := strings.Cut(strings.TrimSpace(part), ":")
			if !hostShaped.MatchString(host) || names[host] {
				continue
			}
			known, ok := ports[host]
			n, perr := strconv.ParseUint(port, 10, 32)
			switch {
			case !ok:
				bad = append(bad, fmt.Sprintf("%s names %s, which Describe does not report", name, host))
			case hasPort && (perr != nil || !slices.Contains(known, uint32(n))):
				bad = append(bad, fmt.Sprintf("%s names %s:%s, but Describe reports port %v there", name, host, port, known))
			}
		}
	}
	return bad
}

// hostShaped is a DNS name with at least one dot.
var hostShaped = regexp.MustCompile(
	`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`,
)

// ProviderDescription implements ProviderDescriber: the recorded binary's
// Describe of what Install made, as protojson. Nothing recorded (no up yet),
// or a provider that does not implement Describe, is nil.
func (p *Provider) ProviderDescription(ctx context.Context) (json.RawMessage, error) {
	s, err := p.readState()
	if err != nil || s == nil {
		return nil, err
	}
	c, err := s.cluster()
	if err != nil {
		return nil, err
	}
	prov, err := p.open(ctx, s.Binary, io.Discard)
	if err != nil {
		return nil, err
	}
	defer prov.Close()
	d, err := prov.Describe(ctx, &targetv1.DescribeRequest{
		Common: p.common(false), Cluster: c, Into: s.Into.kube(), Vcluster: s.Into.vcluster(),
	})
	if status.Code(err) == codes.Unimplemented {
		return nil, nil
	}
	if err != nil {
		return nil, p.callErr("Describe", err)
	}
	return protojson.MarshalOptions{UseProtoNames: false}.Marshal(d)
}

// RecordedProviders are the digests of the provider binaries every project's
// provider: target recorded under the state directory: down -v runs exactly
// those, so cache prune must keep them whatever the locks pin now. A record
// that cannot be read is an error, so prune refuses rather than guess.
// Projects run with another KIND_COMPOSE_STATE_DIR are not seen.
func RecordedProviders() ([]string, error) {
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	projects, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, proj := range projects {
		if !proj.IsDir() {
			continue
		}
		if out, err = recordedIn(filepath.Join(base, proj.Name()), out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// recordedIn adds to out the binaries one project's provider targets recorded.
func recordedIn(project string, out []string) ([]string, error) {
	targets, err := os.ReadDir(project)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		if !t.IsDir() || !strings.HasPrefix(t.Name(), "provider-") {
			continue
		}
		s, err := (&Provider{dir: filepath.Join(project, t.Name())}).readState()
		if err != nil {
			return nil, err
		}
		if s != nil && s.Binary.Digest != "" && !slices.Contains(out, s.Binary.Digest) {
			out = append(out, s.Binary.Digest)
		}
	}
	return out, nil
}

// refuseOnKind refuses the target's own keys a kind handle cannot honor.
// Without isolation it honors them all (#109: remoteKeys). Under
// isolation: vcluster it honors none yet: the claims, the LoadBalancer
// Service and its address would be the vcluster's, synced to the host under
// other names, and that has not been built or measured. Ignoring them would
// hide that the project did not run as it said (#100).
func (p *Provider) refuseOnKind() error {
	if p.cfg.Isolation != config.IsolationVCluster {
		return nil
	}
	var keys []string
	if p.cfg.StorageClass != "" {
		keys = append(keys, "storageClass")
	}
	if p.cfg.VolumeSize != "" {
		keys = append(keys, "volumeSize")
	}
	if p.cfg.LoadBalanced() {
		keys = append(keys, "publish")
	}
	if p.cfg.Registry != "" {
		keys = append(keys, "registry")
	}
	if len(keys) == 0 {
		return nil
	}
	return fmt.Errorf("target %s: provider %s gives a kind cluster, and under isolation: vcluster kind-compose "+
		"cannot honor %s there yet: remove %s from the target, or the isolation",
		p.name, p.cfg.Provider, strings.Join(keys, ", "), strings.Join(keys, ", "))
}
