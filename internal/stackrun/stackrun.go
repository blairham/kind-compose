// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package stackrun runs a project's stack.yaml with a backend's engine when
// that engine is not kind-compose (backends.yaml's engine: k8s-rigging, or
// docker-compose on the docker provider). The engine comes from the
// cluster-providers runtime, a plugin like any other, and runs on a session
// to the backend's cluster: the provider's own, or a vcluster layered on it.
//
// Only up, down and status are offered: the other compose commands mean
// something only for a compose project, and are refused naming the engine.
package stackrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/runtime"
	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/engine"
	"github.com/blairham/stack-spec/plugin"
	"github.com/blairham/stack-spec/stack"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/output"
)

// Owner is the owner every environment kind-compose brings up carries.
const Owner = clusters.Owner

// Env is a project's stack on a backend whose engine is not kind-compose.
type Env struct {
	rt      *clusters.Runtime
	res     *backends.Resolved
	block   clusters.Block
	stack   *stack.Stack
	out     io.Writer
	errw    io.Writer
	name    string
	dir     string
	backend string
	state   string
}

// Options are what [Open] needs besides the resolved backend.
type Options struct {
	Out      io.Writer
	Err      io.Writer
	Dir      string
	Name     string
	StateDir string
}

// ErrNoStack is a project on a stack engine's backend without stack.yaml.
var ErrNoStack = errors.New("no stack.yaml")

// LoadStack reads and validates dir's stack.yaml (and stack.local.yaml,
// when present).
func LoadStack(ctx context.Context, dir string) (*stack.Stack, error) {
	if _, err := os.Stat(filepath.Join(dir, stack.DefaultFiles()[0])); errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w in %s", ErrNoStack, dir)
	}
	s, err := stack.Load(ctx, stack.LoadOptions{Root: os.DirFS(dir)})
	if err != nil {
		return nil, err
	}
	if err := stack.Validate(s); err != nil {
		return nil, err
	}
	return s, nil
}

// Name is the environment's name for a stack in dir: name if given, else
// the stack's own, else the directory's.
func Name(name string, s *stack.Stack, dir string) string {
	switch {
	case name != "":
	case s != nil && s.Name != "":
		name = s.Name
	default:
		name = filepath.Base(dir)
	}
	return compose.DNSName(name)
}

// Open returns the environment for the stack s on the resolved backend.
func Open(rt *clusters.Runtime, res *backends.Resolved, s *stack.Stack, o Options) (*Env, error) {
	e := &Env{
		rt: rt, res: res, stack: s, out: o.Out, errw: o.Err,
		name: Name(o.Name, s, o.Dir), dir: o.Dir,
	}
	if e.out == nil {
		e.out = io.Discard
	}
	if e.errw == nil {
		e.errw = io.Discard
	}
	e.state = filepath.Join(o.StateDir, e.name)
	if blk, ok := res.Blocks[clusters.BlockName].(*clusters.Block); ok && blk != nil {
		e.block = *blk
	}
	if e.block.Create != "" && !config.ValidCreate(e.block.Create) {
		return nil, fmt.Errorf("blocks.%s.create is %q, want %s or %s",
			clusters.BlockName, e.block.Create, config.CreateIfMissing, config.CreateNever)
	}
	e.backend = res.Backend.Value
	if e.backend == "" {
		e.backend = res.Provider.Value
	}
	return e, nil
}

// Name is the environment's name.
func (e *Env) Name() string { return e.name }

// Engine is the backend's engine.
func (e *Env) Engine() string { return e.res.Engine.Value }

// Backend is the backend's name, or its provider's when it has none.
func (e *Env) Backend() string { return e.backend }

// Services are the stack's service names, sorted.
func (e *Env) Services() []string {
	out := make([]string, 0, len(e.stack.Services))
	for n := range e.stack.Services {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// ref is the environment as the engine knows it.
func (e *Env) ref() engine.Ref { return engine.Ref{Name: e.name, Owner: Owner} }

// clusterRef is the backend's cluster: the block's cluster:, else, for a
// provider that makes clusters by name, kind-compose-<name>, else the
// provider's default (the existing provider's context, the docker daemon).
func (e *Env) clusterRef() cluster.Ref {
	if e.block.Cluster != "" {
		return cluster.Ref{Name: e.block.Cluster}
	}
	switch e.res.Provider.Value {
	case "kind", "kind-aws", "k3s":
		return cluster.Ref{Name: "kind-compose-" + e.name}
	}
	return cluster.Ref{}
}

// vclusterRef is the vcluster layered on the cluster: one per environment.
func (e *Env) vclusterRef() cluster.Ref { return cluster.Ref{Name: e.name} }

// UpOptions are up's.
type UpOptions struct {
	// Create is up's -create-cluster: empty means the block's create:.
	Create string
	// Timeout bounds the engine's up; zero means none.
	Timeout time.Duration
}

// Up brings the cluster up (making it when missing, unless create is
// never), layers the vcluster when the backend asks for one, runs the
// stack with the engine, installs the backend's add-ons, and records how
// the environment was made. A cluster that exists is used as it is, never
// claimed.
func (e *Env) Up(ctx context.Context, o UpOptions) error {
	eng, err := e.engine(ctx)
	if err != nil {
		return err
	}
	create := e.block.Create
	if o.Create != "" {
		create = o.Create
	}
	p, ref, err := e.provider(ctx, true, create)
	if err != nil {
		return err
	}
	defer closeProvider(p)
	sess, err := p.Open(ctx, ref)
	if err != nil {
		return err
	}
	defer sess.Close() //nolint:errcheck // a session holds nothing to flush
	if cerr := eng.Check(ctx, e.stack, sess); cerr != nil {
		return cerr
	}
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	output.Progress(e.errw, "Running stack %s with %s", e.name, e.Engine())
	env, err := eng.Up(ctx, e.stack, sess, e.ref(), engine.UpOptions{Events: e.events()})
	if err != nil {
		return err
	}
	if err := e.addons(ctx, sess, true); err != nil {
		return err
	}
	for _, ep := range env.Endpoints {
		output.Progress(e.errw, "Service %s at %s", ep.Service, ep.URL)
	}
	return e.writeRecord()
}

// DownOptions are down's.
type DownOptions struct {
	// Volumes is down -v: the engine removes the stack's volumes, the
	// backend's add-ons are uninstalled, and the vcluster kind-compose
	// layered is deleted, as is the cluster under a block with own.
	Volumes bool
}

// Down removes the stack. A cluster that is not there has nothing on it.
func (e *Env) Down(ctx context.Context, o DownOptions) error {
	eng, err := e.engine(ctx)
	if err != nil {
		return err
	}
	p, ref, err := e.provider(ctx, false, "")
	if errors.Is(err, cluster.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer closeProvider(p)
	sess, err := p.Open(ctx, ref)
	if err != nil {
		return err
	}
	err = eng.Down(ctx, sess, e.ref(), engine.DownOptions{Events: e.events(), KeepVolumes: !o.Volumes})
	if err == nil && o.Volumes {
		err = e.addons(ctx, sess, false)
	}
	_ = sess.Close() //nolint:errcheck // a session holds nothing to flush
	if err != nil || !o.Volumes {
		return err
	}
	if e.res.VCluster.Value || e.block.Own {
		output.Progress(e.errw, "Deleting %s %s", p.Name(), describeRef(ref))
		if err := p.Delete(ctx, ref); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(e.state, recordFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Status prints each service's state, as ps does: NAME, STATE, READY.
func (e *Env) Status(ctx context.Context, quiet bool) error {
	eng, err := e.engine(ctx)
	if err != nil {
		return err
	}
	p, ref, err := e.provider(ctx, false, "")
	if errors.Is(err, cluster.ErrNotFound) {
		return e.printStatus(nil, quiet)
	}
	if err != nil {
		return err
	}
	defer closeProvider(p)
	sess, err := p.Open(ctx, ref)
	if err != nil {
		return err
	}
	defer sess.Close() //nolint:errcheck // a session holds nothing to flush
	st, err := eng.Status(ctx, sess, e.ref())
	if err != nil {
		return err
	}
	return e.printStatus(st, quiet)
}

func (e *Env) printStatus(st *engine.Status, quiet bool) error {
	var services []engine.ServiceStatus
	if st != nil {
		services = st.Services
	}
	if quiet {
		for _, s := range services {
			if _, err := fmt.Fprintln(e.out, s.Name); err != nil {
				return err
			}
		}
		return nil
	}
	tw := tabwriter.NewWriter(e.out, 0, 4, 3, ' ', 0)
	if _, err := fmt.Fprintln(tw, "NAME\tSTATE\tREADY\tMESSAGE"); err != nil {
		return err
	}
	for _, s := range services {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%d/%d\t%s\n", s.Name, s.State, s.Ready, s.Replicas, s.Message); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// engine opens the backend's engine: a plugin, launched through the
// runtime, with the backend's engine options.
func (e *Env) engine(ctx context.Context) (engine.Engine, error) {
	d, err := e.rt.Engine(ctx, e.Engine())
	if err != nil {
		return nil, err
	}
	opts := e.res.EngineOptions.Value
	if err := e.projectDir(opts); err != nil {
		return nil, err
	}
	return d.Open(opts)
}

// projectDirOption is the engine option naming the directory a stack's
// build contexts are relative to, for an engine whose options declare it.
const projectDirOption = "projectDir"

// projectDir sets an engine plugin's projectDir option to the stack's
// directory when the engine declares the option and no backend or flag set
// it: a plugin process runs in kind-compose's working directory, which need
// not be the stack's.
func (e *Env) projectDir(opts any) error {
	raw, ok := opts.(*plugin.RawOptions)
	if !ok || raw.Schema() == nil || raw.Schema().Properties[projectDirOption] == nil {
		return nil
	}
	if _, set := e.res.OptionLayers["engine."+projectDirOption]; set {
		return nil
	}
	dir, err := filepath.Abs(e.dir)
	if err != nil {
		return err
	}
	b, err := yaml.Marshal(map[string]string{projectDirOption: dir})
	if err != nil {
		return err
	}
	return raw.Set(b)
}

// provider opens the environment's provider and finds its cluster: the
// backend's, or the vcluster layered on it. With ensure, a missing one is
// made unless create is never; without, a missing one is
// cluster.ErrNotFound.
func (e *Env) provider(ctx context.Context, ensure bool, create string) (cluster.Provider, cluster.Ref, error) {
	name := e.res.Provider.Value
	p, err := e.rt.Open(ctx, name, e.res.ProviderOptions.Value)
	if err != nil {
		return nil, cluster.Ref{}, err
	}
	ref := e.clusterRef()
	if err = e.find(ctx, p, ref, ensure, create); err != nil {
		closeProvider(p)
		return nil, cluster.Ref{}, err
	}
	if !e.res.VCluster.Value {
		return p, ref, nil
	}
	layer := cluster.VClusterLayer()
	if _, err = e.rt.Provider(ctx, layer); err != nil {
		closeProvider(p)
		return nil, cluster.Ref{}, err
	}
	vp, err := e.rt.Providers.OpenOn(ctx, layer, p, ref, e.res.VClusterOptions.Value, e.rt.Settings())
	if err != nil {
		closeProvider(p)
		return nil, cluster.Ref{}, fmt.Errorf("opening %s on %s: %w", layer, name, err)
	}
	vref := e.vclusterRef()
	if ensure {
		_, err = vp.Lookup(ctx, vref)
		if errors.Is(err, cluster.ErrNotFound) {
			output.Progress(e.errw, "Creating vcluster %s", vref.Name)
			_, err = vp.Ensure(ctx, cluster.Request{Ref: vref})
		}
	} else {
		_, err = vp.Lookup(ctx, vref)
	}
	if err != nil {
		closeProvider(vp)
		return nil, cluster.Ref{}, err
	}
	return vp, vref, nil
}

// find looks the cluster up, making it when ensure allows.
func (e *Env) find(ctx context.Context, p cluster.Provider, ref cluster.Ref, ensure bool, create string) error {
	_, err := p.Lookup(ctx, ref)
	if !ensure || !errors.Is(err, cluster.ErrNotFound) {
		return err
	}
	if create == config.CreateNever {
		return fmt.Errorf("%s cluster %s does not exist, and create is %s", p.Name(), describeRef(ref), config.CreateNever)
	}
	output.Progress(e.errw, "Creating %s cluster %s", p.Name(), describeRef(ref))
	_, err = p.Ensure(ctx, cluster.Request{Ref: ref})
	return err
}

// addons installs (or, with up false, uninstalls, last first) the
// backend's add-ons on the session.
func (e *Env) addons(ctx context.Context, sess cluster.Session, up bool) error {
	choices := runtime.AddonChoices(e.res)
	if len(choices) == 0 {
		return nil
	}
	if k := engine.KindOf(sess); k != engine.SessionKubernetes {
		return fmt.Errorf("add-on %s needs a kubernetes cluster, but provider %s makes %s sessions",
			choices[0].Name, e.res.Provider.Value, k)
	}
	if !up {
		slices.Reverse(choices)
	}
	for _, ch := range choices {
		if _, err := e.rt.Addon(ctx, ch.Name); err != nil {
			return err
		}
		a, err := e.rt.Addons.Open(ctx, ch.Name, ch.Value, e.rt.Settings())
		if err != nil {
			return fmt.Errorf("opening %s: %w", ch.Name, err)
		}
		if up {
			output.Progress(e.errw, "Installing add-on %s", ch.Name)
			_, err = a.Install(ctx, sess)
		} else {
			output.Progress(e.errw, "Uninstalling add-on %s", ch.Name)
			err = a.Uninstall(ctx, sess)
		}
		if err != nil {
			return fmt.Errorf("add-on %s: %w", ch.Name, err)
		}
	}
	return nil
}

// events reports the engine's progress on the progress stream.
func (e *Env) events() engine.EventSink {
	return engine.EventFunc(func(ev engine.Event) {
		switch {
		case ev.Service != "" && ev.Message != "":
			output.Progress(e.errw, "Service %s  %s: %s", ev.Service, ev.Phase, ev.Message)
		case ev.Service != "":
			output.Progress(e.errw, "Service %s  %s", ev.Service, ev.Phase)
		case ev.Message != "":
			output.Progress(e.errw, "%s: %s", ev.Phase, ev.Message)
		default:
			output.Progress(e.errw, "%s", ev.Phase)
		}
	})
}

// recordFile is the record of how the environment was made, read by the
// next run's backend resolution: the same file a compose project's backend
// writes.
const recordFile = "backend.json"

func (e *Env) writeRecord() error {
	raw, err := json.Marshal(e.res.Record())
	if err != nil {
		return err
	}
	if merr := os.MkdirAll(e.state, 0o700); merr != nil {
		return merr
	}
	tmp, err := os.CreateTemp(e.state, recordFile+".*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()           //nolint:errcheck // the write failed already
		_ = os.Remove(tmp.Name()) //nolint:errcheck // best effort
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name()) //nolint:errcheck // best effort
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(e.state, recordFile))
}

func describeRef(ref cluster.Ref) string {
	if ref.Name == "" {
		return "(default)"
	}
	return ref.Name
}

func closeProvider(p cluster.Provider) {
	if c, ok := p.(io.Closer); ok {
		_ = c.Close() //nolint:errcheck // closing what was only read
	}
}

// RefusedError is a command the backend's engine does not offer: only up,
// down and ps (the engine's status) run a stack.
type RefusedError struct {
	Command string
	Engine  string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("%s runs a compose project, and this backend's engine is %s, which runs stack.yaml: "+
		"only up, down and ps work with it", e.Command, e.Engine)
}
