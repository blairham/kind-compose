// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package kindcompose runs a docker-compose project on Kubernetes, in
// process: the engine the kind-compose command line is built on, and the
// only package it uses to run projects.
//
// Open a project with the options the command line's general flags set,
// then call the operation a command would:
//
//	p, err := kindcompose.Open(ctx, kindcompose.Options{ProjectDir: dir, Stderr: os.Stderr})
//	if err != nil { ... }
//	err = p.Up(ctx, kindcompose.UpOptions{Detach: true, Wait: true})
//	d, err := p.Describe(ctx) // where it runs and how to find each service's pods
//	err = p.Down(ctx, kindcompose.DownOptions{Volumes: true, RemoveImages: "local"})
//
// Operations that print what a command prints (ps, logs, config, convert,
// images, port, kubeconfig) write it to [Options.Stdout]; progress and
// warnings go to [Options.Stderr]. Either may be nil to discard it.
// Describe returns a value instead.
//
// A program that embeds the engine and runs projects on context targets
// must call [ServeForwarder] first thing in main: up starts the background
// port-forwarder by running the program's own executable again.
package kindcompose

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"strings"

	"github.com/blairham/plugin-registry/host"
	stackengine "github.com/blairham/stack-spec/engine"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/engine"
	"github.com/blairham/kind-compose/internal/plugins"
	"github.com/blairham/kind-compose/internal/stackrun"
)

// Options say which project to open and how; they are docker compose's
// global options and kind-compose's own. The zero value opens the project
// found from the working directory, as the command line does with no flags.
type Options struct {
	// Stdout receives what a command prints; nil discards it.
	Stdout io.Writer
	// Stderr receives progress and warnings; nil discards them.
	Stderr io.Writer
	// ConfigFile is kind-compose.yml (-c). Empty means the first
	// kind-compose.yml or kind-compose.yaml found from the working directory
	// upward; without one, the compose file found there runs on a local kind
	// cluster.
	ConfigFile string
	// ProjectDir is the directory the compose files' relative paths resolve
	// against (--project-directory).
	ProjectDir string
	// ProjectName overrides the project's name (-p).
	ProjectName string
	// Target is the target from kind-compose.yml to run on (--target).
	Target string
	// Backend chooses a backend from backends.yaml (--backend), Cluster a
	// cluster provider (--cluster), and VCluster and NoVCluster whether a
	// vcluster is layered on it (--vcluster, --no-vcluster). With any of
	// them, or a backends.yaml beside kind-compose.yml and no Target, the
	// project runs on a cluster from cluster-providers.
	Backend    string
	Cluster    string
	VCluster   bool
	NoVCluster bool
	// Set are path=value overrides of the backend's options (--set), as
	// stack-spec's backends.Override takes them: cluster.<key>= (the
	// provider's options), engine.<key>=, vcluster.<key>= (with the
	// vcluster on), addons.<name>.<key>= (an add-on the backend enables) or
	// blocks.<name>.<key>= (blocks.kind-compose.<key>= is kind-compose's
	// own block). A value is YAML. They win over SetEnv.
	Set []string
	// SetEnv is KIND_COMPOSE_SET's value: ';'-separated assignments of the
	// same form, applied before Set. The command line fills it from the
	// environment; the library never reads it.
	SetEnv string
	// Version is the kind-compose version kind-compose.yml's
	// requires.kindCompose is checked against, and the one the plugin
	// registry reports. Empty means the version of this module the program
	// was built with.
	Version string
	// ComposeFiles override kind-compose.yml's compose: list (-f).
	ComposeFiles []string
	// Profiles are the compose profiles to enable (--profile).
	Profiles []string
	// EnvFiles are read instead of .env (--env-file).
	EnvFiles []string
	// DryRun is docker compose's --dry-run: operations that change something
	// say what they would do, and change nothing.
	DryRun bool
}

// modulePath is this module's import path, to find its version in a
// program's build information.
const modulePath = "github.com/blairham/kind-compose"

// version is o.Version, else this module's version in the running
// program's build information, else "dev".
func (o Options) version() string {
	if o.Version != "" {
		return o.Version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if bi.Main.Path == modulePath && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			return bi.Main.Version
		}
		for _, d := range bi.Deps {
			if d.Path == modulePath {
				return d.Version
			}
		}
	}
	return "dev"
}

func (o Options) streams() (io.Writer, io.Writer) {
	out, errw := o.Stdout, o.Stderr
	if out == nil {
		out = io.Discard
	}
	if errw == nil {
		errw = io.Discard
	}
	return out, errw
}

func (o Options) pluginHost() (*host.Host, error) {
	_, errw := o.streams()
	config.BuildVersion = o.version()
	return plugins.Host(o.ConfigFile, o.ProjectDir, o.version(), errw)
}

func (o Options) stack() *plugins.Stack {
	_, errw := o.streams()
	return &plugins.Stack{Host: o.pluginHost, Stderr: errw}
}

func (o Options) engine() engine.Options {
	config.BuildVersion = o.version()
	return engine.Options{
		ConfigFile:   o.ConfigFile,
		ComposeFiles: o.ComposeFiles,
		ProjectDir:   o.ProjectDir,
		ProjectName:  o.ProjectName,
		Target:       o.Target,
		Backend: clusters.Flags{
			Backend: o.Backend, Cluster: o.Cluster, VCluster: o.VCluster, NoVCluster: o.NoVCluster, Sets: o.Set,
		},
		SetEnv:   clusters.EnvSets(o.SetEnv),
		Profiles: o.Profiles,
		EnvFiles: o.EnvFiles,
		DryRun:   o.DryRun,
		Stack:    o.stack(),
		Plugins:  &plugins.Source{Host: o.pluginHost},
		Engines:  compiledEngines(),
	}
}

// compiledEngines is the stack engines compiled in: kind-compose's own.
// Every other engine a backend names is a plugin (stack/engine/<name>).
func compiledEngines() *stackengine.Registry {
	r := stackengine.NewRegistry()
	if err := r.Register(Driver()); err != nil {
		panic(err) // one driver in a fresh registry cannot clash
	}
	return r
}

// Project is one project on its selected target: a compose project, or,
// on a backend whose engine is not kind-compose, the project's stack.yaml
// run by that engine.
type Project struct {
	e *engine.Engine
	s *stackrun.Env
}

// refuse is the error for an operation a stack engine does not offer, nil
// for a compose project.
func (p *Project) refuse(op string) error {
	if p.s == nil {
		return nil
	}
	return &stackrun.RefusedError{Command: op, Engine: p.s.Engine()}
}

// Open loads kind-compose.yml and the compose project, renders its
// fragments if it has any, and selects its target. It changes nothing.
//
// On a backend whose engine is not kind-compose (backends.yaml's engine:,
// a plugin such as k8s-rigging or docker-compose), the project is its
// stack.yaml instead, beside backends.yaml, run by that engine: only Up,
// Down and Ps work, and every other operation is refused naming the
// engine.
func Open(ctx context.Context, o Options) (*Project, error) {
	out, errw := o.streams()
	eo := o.engine()
	plan, err := engine.Prepare(ctx, eo, "", errw)
	if err != nil {
		return nil, err
	}
	if plan.StackEngine() != "" {
		s, serr := openStack(ctx, plan, eo, o, out, errw)
		if serr != nil || s != nil {
			return s, serr
		}
	}
	e, err := engine.New(ctx, plan, eo, out, errw)
	if err != nil {
		return nil, err
	}
	return &Project{e: e}, nil
}

// openStack opens the project's stack.yaml on a stack engine's backend,
// resolved again under the stack's own record; nil when that record says
// the environment is a compose project's after all.
func openStack(
	ctx context.Context, plan *engine.Plan, eo engine.Options, o Options, out, errw io.Writer,
) (*Project, error) {
	dir := plan.File.Dir
	s, err := stackrun.LoadStack(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("the backend's engine is %s, which runs the project's stack.yaml: %w",
			plan.StackEngine(), err)
	}
	name := stackrun.Name(o.ProjectName, s, dir)
	if aerr := plan.Again(ctx, eo, name); aerr != nil {
		return nil, aerr
	}
	if plan.StackEngine() == "" {
		return nil, nil //nolint:nilnil // a compose project after all
	}
	if o.DryRun {
		return nil, fmt.Errorf("--dry-run: the backend's engine %s cannot say what it would do", plan.StackEngine())
	}
	state, err := engine.StateDir()
	if err != nil {
		return nil, err
	}
	env, err := stackrun.Open(plan.Runtime, plan.Resolved, s, stackrun.Options{
		Dir: dir, Name: name, StateDir: state, Out: out, Err: errw,
	})
	if err != nil {
		return nil, err
	}
	return &Project{s: env}, nil
}

// Name is the project's name.
func (p *Project) Name() string {
	if p.s != nil {
		return p.s.Name()
	}
	return p.e.Project.Name
}

// Services are the project's service names, in the compose file's order of
// keys as compose-go reports them (a stack's, sorted).
func (p *Project) Services() []string {
	if p.s != nil {
		return p.s.Services()
	}
	return p.e.Project.ServiceNames()
}

// TargetName is the selected target's name in kind-compose.yml, or the
// backend's.
func (p *Project) TargetName() string {
	if p.s != nil {
		return p.s.Backend()
	}
	return p.e.TargetName
}

// Namespace is where the project's objects live; empty for a stack, whose
// engine decides.
func (p *Project) Namespace() string {
	if p.s != nil {
		return ""
	}
	return p.e.Namespace()
}

// Engine is the engine that runs the project: kind-compose, or the
// backend's stack engine.
func (p *Project) Engine() string {
	if p.s != nil {
		return p.s.Engine()
	}
	return EngineName
}

// The options of the operations. They mirror the commands' flags.
type (
	// UpOptions are up's.
	UpOptions = engine.UpOptions
	// DownOptions are down's. RemoveImages is "", "local" or "all".
	DownOptions = engine.DownOptions
	// PsOptions are ps's.
	PsOptions = engine.PsOptions
	// LogsOptions are logs'.
	LogsOptions = engine.LogsOptions
	// ExecOptions are exec's.
	ExecOptions = engine.ExecOptions
	// RunOptions are run's.
	RunOptions = engine.RunOptions
)

// ExitError is a command run in a container (exec, run) that exited with
// a non-zero code.
type ExitError = engine.ExitError

// Up builds, loads and starts the project. A stack is brought up whole by
// its engine: of up's options, only Detach, Wait, WaitTimeout (which bounds
// the engine) and CreateCluster apply, and any other is refused.
func (p *Project) Up(ctx context.Context, o UpOptions) error {
	if p.s == nil {
		return p.e.Up(ctx, o)
	}
	if err := stackUpOptions(p.s.Engine(), o); err != nil {
		return err
	}
	return p.s.Up(ctx, stackrun.UpOptions{Create: o.CreateCluster, Timeout: o.WaitTimeout})
}

// stackUpOptions refuses an up option a stack engine cannot honor.
func stackUpOptions(eng string, o UpOptions) error {
	var given []string
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"services", len(o.Services) > 0},
		{"--build", o.Build},
		{"--no-build", o.NoBuild},
		{"--force-recreate", o.ForceRecreate},
		{"--no-recreate", o.NoRecreate},
		{"--no-deps", o.NoDeps},
		{"--remove-orphans", o.RemoveOrphans},
		{"--no-log-prefix", o.NoLogPrefix},
		{"--timestamps", o.Timestamps},
		{"--export-kubeconfig", o.ExportKubeconfig},
	} {
		if f.set {
			given = append(given, f.name)
		}
	}
	if len(given) == 0 {
		return nil
	}
	return fmt.Errorf("up %s: the backend's engine %s brings the whole stack up, and takes none of them",
		strings.Join(given, ", "), eng)
}

// Down stops and removes the project's containers and what up made. A
// stack's engine removes it; Volumes also removes its volumes, the
// backend's add-ons and a vcluster kind-compose layered, and any other
// option is refused.
func (p *Project) Down(ctx context.Context, o DownOptions) error {
	if p.s == nil {
		return p.e.Down(ctx, o)
	}
	if o.RemoveImages != "" || o.RemoveOrphans || o.Timeout != nil {
		return fmt.Errorf("down --rmi, --remove-orphans and --timeout: the backend's engine %s takes none of them",
			p.s.Engine())
	}
	return p.s.Down(ctx, stackrun.DownOptions{Volumes: o.Volumes})
}

// Start starts the services' stopped containers.
func (p *Project) Start(ctx context.Context, services []string) error {
	if err := p.refuse("start"); err != nil {
		return err
	}
	return p.e.Start(ctx, services)
}

// Stop stops the services' containers; timeout is the grace period in
// seconds, nil for each service's own.
func (p *Project) Stop(ctx context.Context, services []string, timeout *int64) error {
	if err := p.refuse("stop"); err != nil {
		return err
	}
	return p.e.Stop(ctx, services, timeout)
}

// Restart restarts the services' containers.
func (p *Project) Restart(ctx context.Context, services []string, timeout *int64) error {
	if err := p.refuse("restart"); err != nil {
		return err
	}
	return p.e.Restart(ctx, services, timeout)
}

// Kill kills the services' containers.
func (p *Project) Kill(ctx context.Context, services []string) error {
	if err := p.refuse("kill"); err != nil {
		return err
	}
	return p.e.Kill(ctx, services)
}

// Rm removes the services' stopped containers; stop stops them first.
func (p *Project) Rm(ctx context.Context, services []string, stop bool) error {
	if err := p.refuse("rm"); err != nil {
		return err
	}
	return p.e.Rm(ctx, services, stop)
}

// Ps prints the project's containers; a stack's engine prints its status,
// each service's state and ready replicas (only -q of ps's options
// applies, and any other is refused).
func (p *Project) Ps(ctx context.Context, o PsOptions) error {
	if p.s == nil {
		return p.e.Ps(ctx, o)
	}
	if (o.Format != "" && o.Format != "table") || len(o.Services) > 0 || len(o.Status) > 0 || o.ListOnly {
		return fmt.Errorf("ps --format, --filter, --services and service names: the backend's engine %s "+
			"reports the stack's status only", p.s.Engine())
	}
	return p.s.Status(ctx, o.Quiet)
}

// Logs prints the services' logs.
func (p *Project) Logs(ctx context.Context, o LogsOptions) error {
	if err := p.refuse("logs"); err != nil {
		return err
	}
	return p.e.Logs(ctx, o)
}

// Exec runs a command in a running container of a service, on the
// process's own standard streams.
func (p *Project) Exec(ctx context.Context, o ExecOptions) error {
	if err := p.refuse("exec"); err != nil {
		return err
	}
	return p.e.Exec(ctx, o)
}

// Run runs a one-off container of a service, on the process's own
// standard streams.
func (p *Project) Run(ctx context.Context, o RunOptions) error {
	if err := p.refuse("run"); err != nil {
		return err
	}
	return p.e.Run(ctx, o)
}

// Port prints the address a service's container port is published on.
func (p *Project) Port(ctx context.Context, service string, port uint32, protocol string) error {
	if err := p.refuse("port"); err != nil {
		return err
	}
	return p.e.Port(ctx, service, port, protocol)
}

// Images prints the images the services' containers run.
func (p *Project) Images(ctx context.Context, services []string) error {
	if err := p.refuse("images"); err != nil {
		return err
	}
	return p.e.Images(ctx, services)
}

// Build builds the services' images.
func (p *Project) Build(ctx context.Context, services []string, noCache, pull bool) error {
	if err := p.refuse("build"); err != nil {
		return err
	}
	return p.e.Build(ctx, services, noCache, pull)
}

// Pull pulls the services' images.
func (p *Project) Pull(ctx context.Context, services []string, ignoreBuildable bool) error {
	if err := p.refuse("pull"); err != nil {
		return err
	}
	return p.e.Pull(ctx, services, ignoreBuildable)
}

// Push pushes the services' built images.
func (p *Project) Push(ctx context.Context, services []string) error {
	if err := p.refuse("push"); err != nil {
		return err
	}
	return p.e.Push(ctx, services)
}

// Config prints the compose model: format "yaml" or "json", or only the
// service or volume names.
func (p *Project) Config(format string, servicesOnly, volumesOnly bool) error {
	if err := p.refuse("config"); err != nil {
		return err
	}
	return p.e.Config(format, servicesOnly, volumesOnly)
}

// Convert prints, as YAML, the Kubernetes objects up would apply. It needs
// no cluster.
func (p *Project) Convert(ctx context.Context) error {
	if err := p.refuse("convert"); err != nil {
		return err
	}
	return p.e.Convert(ctx)
}

// Kubeconfig prints the path of the kubeconfig that reaches the project's
// cluster.
func (p *Project) Kubeconfig(ctx context.Context) error {
	if err := p.refuse("kubeconfig"); err != nil {
		return err
	}
	return p.e.Kubeconfig(ctx)
}

// ExportKubeconfig merges the project's context, with its cluster and
// user, into the kubeconfig at dest (empty: kubectl's own file, as
// KUBECONFIG or ~/.kube/config names it), never changing its current
// context. Nothing else kind-compose does writes outside its state
// directory.
func (p *Project) ExportKubeconfig(ctx context.Context, dest string) error {
	if err := p.refuse("kubeconfig --export"); err != nil {
		return err
	}
	return p.e.ExportKubeconfig(ctx, dest)
}

// Describe is where the running project is and how to find each service's
// pods, for programs that drive it through Kubernetes.
func (p *Project) Describe(ctx context.Context) (*Description, error) {
	if err := p.refuse("describe"); err != nil {
		return nil, err
	}
	return p.e.Describe(ctx)
}

// The parts of a [Description].
type (
	// Description is the running project; `kind-compose describe` prints it
	// as JSON.
	Description = engine.Description
	// HostDescription is the real cluster under a virtual one.
	HostDescription = engine.HostDescription
	// ServiceDescription is one service.
	ServiceDescription = engine.ServiceDescription
	// ControllerDescription names the workload that runs a service's pods.
	ControllerDescription = engine.ControllerDescription
	// PublishedPort is a container port reachable from this machine.
	PublishedPort = engine.PublishedPort
	// PortDescription is a port a service's container declares.
	PortDescription = engine.PortDescription
)

// Ls prints every project kind-compose has state for on this machine;
// all includes stopped ones.
func Ls(ctx context.Context, w io.Writer, all bool) error {
	return engine.Ls(ctx, w, all)
}

// SetScale runs n replicas of service for the operations that follow on p,
// in place of what the compose file says: up's -scale. It changes nothing
// in the files.
func (p *Project) SetScale(service string, n int) error {
	if err := p.refuse("up --scale"); err != nil {
		return err
	}
	if n < 0 {
		return fmt.Errorf("scale %s=%d: a replica count cannot be negative", service, n)
	}
	svc, ok := p.e.Project.Services[service]
	if !ok {
		return fmt.Errorf("no such service: %s", service)
	}
	svc.Scale = &n
	if svc.Deploy != nil {
		svc.Deploy.Replicas = &n
	}
	p.e.Project.Services[service] = svc
	return nil
}
