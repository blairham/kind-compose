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

	"github.com/blairham/plugin-registry/host"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/engine"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/internal/plugins"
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
	// Fragments are --preset, --set and --feature.
	Fragments FragmentFlags
	// DryRun is docker compose's --dry-run: operations that change something
	// say what they would do, and change nothing.
	DryRun bool
}

// FragmentFlags choose how kind-compose.yml's fragments render for one run.
type FragmentFlags struct {
	// Preset is the preset from kind-compose.yml's presets:, in place of the
	// one kind-compose.local.yml selects.
	Preset string
	// Set are <instance>.<input>=<value> settings, above every other layer.
	Set []string
	// Feature are <instance>:+<name> or <instance>:-<name> turns.
	Feature []string
}

func (f FragmentFlags) internal() fragments.CLI {
	return fragments.CLI{Preset: f.Preset, Set: f.Set, Feature: f.Feature}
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
	return plugins.Host(o.ConfigFile, o.version(), errw)
}

func (o Options) sources() *plugins.Sources {
	_, errw := o.streams()
	return &plugins.Sources{Host: o.pluginHost, Stderr: errw}
}

func (o Options) stack() *plugins.Stack {
	_, errw := o.streams()
	return &plugins.Stack{Host: o.pluginHost, Stderr: errw}
}

func (o Options) engine() engine.Options {
	config.BuildVersion = o.version()
	return engine.Options{
		ConfigFile:    o.ConfigFile,
		ComposeFiles:  o.ComposeFiles,
		ProjectDir:    o.ProjectDir,
		ProjectName:   o.ProjectName,
		Target:        o.Target,
		Backend:       clusters.Flags{Backend: o.Backend, Cluster: o.Cluster, VCluster: o.VCluster, NoVCluster: o.NoVCluster},
		Profiles:      o.Profiles,
		EnvFiles:      o.EnvFiles,
		DryRun:        o.DryRun,
		Fragments:     o.sources(),
		Stack:         o.stack(),
		FragmentFlags: o.Fragments.internal(),
	}
}

// Project is one compose project on its selected target.
type Project struct {
	e *engine.Engine
}

// Open loads kind-compose.yml and the compose project, renders its
// fragments if it has any, and selects its target. It changes nothing.
func Open(ctx context.Context, o Options) (*Project, error) {
	out, errw := o.streams()
	e, err := engine.New(ctx, o.engine(), out, errw)
	if err != nil {
		return nil, err
	}
	return &Project{e: e}, nil
}

// Name is the project's name.
func (p *Project) Name() string { return p.e.Project.Name }

// Services are the project's service names, in the compose file's order of
// keys as compose-go reports them.
func (p *Project) Services() []string { return p.e.Project.ServiceNames() }

// TargetName is the selected target's name in kind-compose.yml.
func (p *Project) TargetName() string { return p.e.TargetName }

// Namespace is where the project's objects live.
func (p *Project) Namespace() string { return p.e.Namespace() }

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

// Up builds, loads and starts the project.
func (p *Project) Up(ctx context.Context, o UpOptions) error { return p.e.Up(ctx, o) }

// Down stops and removes the project's containers and what up made.
func (p *Project) Down(ctx context.Context, o DownOptions) error { return p.e.Down(ctx, o) }

// Start starts the services' stopped containers.
func (p *Project) Start(ctx context.Context, services []string) error {
	return p.e.Start(ctx, services)
}

// Stop stops the services' containers; timeout is the grace period in
// seconds, nil for each service's own.
func (p *Project) Stop(ctx context.Context, services []string, timeout *int64) error {
	return p.e.Stop(ctx, services, timeout)
}

// Restart restarts the services' containers.
func (p *Project) Restart(ctx context.Context, services []string, timeout *int64) error {
	return p.e.Restart(ctx, services, timeout)
}

// Kill kills the services' containers.
func (p *Project) Kill(ctx context.Context, services []string) error { return p.e.Kill(ctx, services) }

// Rm removes the services' stopped containers; stop stops them first.
func (p *Project) Rm(ctx context.Context, services []string, stop bool) error {
	return p.e.Rm(ctx, services, stop)
}

// Ps prints the project's containers.
func (p *Project) Ps(ctx context.Context, o PsOptions) error { return p.e.Ps(ctx, o) }

// Logs prints the services' logs.
func (p *Project) Logs(ctx context.Context, o LogsOptions) error { return p.e.Logs(ctx, o) }

// Exec runs a command in a running container of a service, on the
// process's own standard streams.
func (p *Project) Exec(ctx context.Context, o ExecOptions) error { return p.e.Exec(ctx, o) }

// Run runs a one-off container of a service, on the process's own
// standard streams.
func (p *Project) Run(ctx context.Context, o RunOptions) error { return p.e.Run(ctx, o) }

// Port prints the address a service's container port is published on.
func (p *Project) Port(ctx context.Context, service string, port uint32, protocol string) error {
	return p.e.Port(ctx, service, port, protocol)
}

// Images prints the images the services' containers run.
func (p *Project) Images(ctx context.Context, services []string) error {
	return p.e.Images(ctx, services)
}

// Build builds the services' images.
func (p *Project) Build(ctx context.Context, services []string, noCache, pull bool) error {
	return p.e.Build(ctx, services, noCache, pull)
}

// Pull pulls the services' images.
func (p *Project) Pull(ctx context.Context, services []string, ignoreBuildable bool) error {
	return p.e.Pull(ctx, services, ignoreBuildable)
}

// Push pushes the services' built images.
func (p *Project) Push(ctx context.Context, services []string) error { return p.e.Push(ctx, services) }

// Config prints the compose model: format "yaml" or "json", or only the
// service or volume names.
func (p *Project) Config(format string, servicesOnly, volumesOnly bool) error {
	return p.e.Config(format, servicesOnly, volumesOnly)
}

// Convert prints, as YAML, the Kubernetes objects up would apply. It needs
// no cluster.
func (p *Project) Convert(ctx context.Context) error { return p.e.Convert(ctx) }

// Kubeconfig prints the path of the kubeconfig that reaches the project's
// cluster.
func (p *Project) Kubeconfig(ctx context.Context) error { return p.e.Kubeconfig(ctx) }

// Describe is where the running project is and how to find each service's
// pods, for programs that drive it through Kubernetes.
func (p *Project) Describe(ctx context.Context) (*Description, error) { return p.e.Describe(ctx) }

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
