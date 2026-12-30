// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hashicorp/cli"
	flags "github.com/jessevdk/go-flags"

	kindcompose "github.com/blairham/kind-compose"
)

// Meta is embedded in every command: the UI, the streams, and the general
// options every command takes.
type Meta struct {
	UI cli.Ui

	// Out and Err are the raw streams: logs, builds and exec sessions write
	// to them directly rather than line by line through Ui.
	Out, Err io.Writer

	general GeneralOptions
}

// GeneralOptions are accepted by every command. They are docker compose's
// global flags, plus -config and -target for kind-compose.yml.
type GeneralOptions struct {
	Config      string   `long:"config"            short:"c"`
	Files       []string `long:"file"              short:"f"`
	ProjectName string   `long:"project-name"      short:"p"`
	ProjectDir  string   `long:"project-directory"`
	Target      string   `long:"target"`
	Backend     string   `long:"backend"`
	Cluster     string   `long:"cluster"`
	VCluster    bool     `long:"vcluster"`
	NoVCluster  bool     `long:"no-vcluster"`
	Set         []string `long:"set"`
	Profiles    []string `long:"profile"`
	EnvFiles    []string `long:"env-file"`
	DryRun      bool     `long:"dry-run"`
}

// dryRunCommands are the commands that honor -dry-run: up, down and the
// ones built on them, plus every command that changes nothing anyway. Any
// other command refuses the option rather than run for real.
var dryRunCommands = map[string]bool{
	cmdUp: true, cmdDown: true, cmdStart: true, cmdStop: true, cmdKill: true,
	cmdPs: true, cmdLogs: true, cmdPort: true, cmdConfig: true, cmdConvert: true,
	cmdImages: true, cmdLs: true, cmdKubeconfig: true, cmdDescribe: true, cmdVersion: true,
}

// generalOptionsUsage is the help block for the general options.
func generalOptionsUsage() string {
	return `
  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, eks, existing, kind-aws or docker.
    kind, existing and docker are built in; k3s, eks, kind-aws
    (localcloud-io's) and the vcluster layer are plugins, fetched and
    signature-checked on first use and pinned in kind-compose.lock. Its
    options come from backends.yaml and -set.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -set=<path>=<value>
    Override one of the backend's options, after backends.yaml and the
    flags choose it. The path is cluster.<key> (the provider's options),
    engine.<key> (the engine's), vcluster.<key> (the vcluster layer's,
    with -vcluster), addons.<name>.<key> (an add-on the backend enables)
    or blocks.kind-compose.<key> (kind-compose's own block: cluster,
    namespace, registry, ...); nested keys are dotted. The value is YAML,
    so cluster.mounts=[] is a list. Repeatable; the last one wins.
    KIND_COMPOSE_SET holds ';'-separated assignments of the same form,
    which -set overrides. It never chooses the provider, engine or
    vcluster, and applies to a kind-compose.yml target as to a backend.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.`
}

// parseOptions tune Parse.
type parseOptions struct {
	// stopAtPositional leaves everything from the first positional argument
	// on unparsed, for commands that pass a command line through (exec, run).
	stopAtPositional bool
}

// Parse reads the general options and the command's own into opts (nil when
// it has none). It returns the positional arguments, and false when parsing
// failed and the error has been printed.
func (m *Meta) Parse(name string, opts any, args []string, po ...parseOptions) ([]string, bool) {
	var p0 parseOptions
	if len(po) > 0 {
		p0 = po[0]
	}
	options := flags.Options(flags.PassDoubleDash)
	if p0.stopAtPositional {
		options |= flags.PassAfterNonOption
	}
	p := flags.NewNamedParser(appName+" "+name, options)
	if _, err := p.AddGroup("General Options", "", &m.general); err != nil {
		m.UI.Error(err.Error())
		return nil, false
	}
	if opts != nil {
		if _, err := p.AddGroup("Options", "", opts); err != nil {
			m.UI.Error(err.Error())
			return nil, false
		}
	}
	rest, err := p.ParseArgs(normaliseFlags(args, p0.stopAtPositional))
	if err != nil {
		m.UI.Error(fmt.Sprintf("Error parsing flags: %v", err))
		m.UI.Error(fmt.Sprintf("Run '%s %s -help' for the options.", appName, name))
		return nil, false
	}
	if m.general.DryRun && !dryRunCommands[name] {
		m.UI.Error(fmt.Sprintf("%s %s does not support -dry-run", appName, name))
		return nil, false
	}
	return rest, true
}

// normaliseFlags accepts Nomad's single-dash long options (-detach,
// -file=x) as well as --detach. A single letter (-d) stays a short option,
// so docker compose's spellings work unchanged.
func normaliseFlags(args []string, stopAtPositional bool) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if stopAtPositional && !strings.HasPrefix(a, "-") && !isFlagValue(out) {
			return append(out, args[i:]...)
		}
		if len(a) > 2 && a[0] == '-' && a[1] != '-' && !isShortCluster(a) {
			a = "-" + a
		}
		out = append(out, a)
	}
	return out
}

// isShortCluster reports a short option with its value attached, such as
// -fcompose.yml or -p=app, which go-flags reads natively.
func isShortCluster(a string) bool {
	return len(a) > 2 && (a[2] == '=')
}

// valueFlags are the options that take a separate value, so that with
// stopAtPositional the value is not mistaken for the first positional.
var valueFlags = map[string]bool{
	"-c":                  true,
	"--config":            true,
	"-f":                  true,
	"--file":              true,
	"-p":                  true,
	"--project-name":      true,
	"--project-directory": true,
	"--target":            true,
	"--backend":           true,
	"--cluster":           true,
	"--set":               true,
	"--profile":           true,
	"--env-file":          true,
	"-e":                  true,
	"--env":               true,
	"-u":                  true,
	"--user":              true,
	"-w":                  true,
	"--workdir":           true,
	"--index":             true,
	"--name":              true,
	"--state":             true,
}

func isFlagValue(out []string) bool {
	if len(out) == 0 {
		return false
	}
	return valueFlags[out[len(out)-1]]
}

// Engine loads the project for the general options.
func (m *Meta) Engine(ctx context.Context) (*kindcompose.Project, error) {
	return kindcompose.Open(ctx, m.options())
}

// targetDeprecated is the notice -target prints: it keeps working, and a
// kind-compose.yml target already runs as the backend it translates to.
const targetDeprecated = "WARN -target is deprecated and will be removed: name the backend in backends.yaml beside kind-compose.yml and use -backend instead"

// options are the engine options the general flags set.
func (m *Meta) options() kindcompose.Options {
	g := m.general
	out, errw := m.streams()
	if g.Target != "" {
		fmt.Fprintln(errw, targetDeprecated) //nolint:errcheck // a notice on stderr
	}
	return kindcompose.Options{
		Stdout:       out,
		Stderr:       errw,
		ConfigFile:   g.Config,
		ComposeFiles: g.Files,
		ProjectDir:   g.ProjectDir,
		ProjectName:  g.ProjectName,
		Target:       g.Target,
		Backend:      g.Backend,
		Cluster:      g.Cluster,
		VCluster:     g.VCluster,
		NoVCluster:   g.NoVCluster,
		Set:          g.Set,
		SetEnv:       os.Getenv(kindcompose.EnvSet),
		Profiles:     g.Profiles,
		EnvFiles:     g.EnvFiles,
		DryRun:       g.DryRun,
		Version:      Version,
	}
}

// result turns an engine error into an exit code. A container's own exit
// status (exec, run) is passed through, as docker compose does.
func (m *Meta) result(err error) int {
	if err == nil {
		return 0
	}
	var exit *kindcompose.ExitError
	if errors.As(err, &exit) {
		return exit.Code
	}
	m.UI.Error("Error: " + err.Error())
	return 1
}

// usage prints a wrong-arguments error with a pointer to the help.
func (m *Meta) usage(name, msg string) int {
	m.UI.Error(msg)
	m.UI.Error(fmt.Sprintf("For additional help try '%s %s -help'", appName, name))
	return 1
}

// timeout converts a -timeout option (nil when not given) for the engine.
func timeout(t *int) *int64 {
	if t == nil {
		return nil
	}
	v := int64(*t)
	return &v
}

// streams returns Meta's raw writers, defaulting to the process's.
func (m *Meta) streams() (io.Writer, io.Writer) {
	out, errw := m.Out, m.Err
	if out == nil {
		out = os.Stdout
	}
	if errw == nil {
		errw = os.Stderr
	}
	return out, errw
}
