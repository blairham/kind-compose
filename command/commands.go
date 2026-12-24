// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package command is the kind-compose command line, laid out as Nomad's is:
// one type per command, each embedding Meta, gathered by Commands into a
// hashicorp/cli factory. The commands and their options are docker
// compose's, so the same muscle memory works.
package command

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/hashicorp/cli"
	goplugin "github.com/hashicorp/go-plugin"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/forward"
	"github.com/blairham/kind-compose/internal/interrupt"
)

// Version is stamped via -ldflags at build time.
var Version = "dev"

// Name is the command's name; kcompose is the short alias, installed as a
// link beside it.
const (
	Name  = "kind-compose"
	Alias = "kcompose"
)

// appName is the name this run was invoked as, when it is one of the two we
// ship under, so help never tells someone who typed kcompose to run a
// kind-compose they may not have on their PATH. Anything else (go run's temp
// binary, a test binary, a user's own link) falls back to Name.
var appName = Name

func nameFromArgv0(argv0 string) string {
	if base := filepath.Base(argv0); base == Alias {
		return Alias
	}
	return Name
}

// brand rewrites the command name in text for the name this run was invoked
// as. Only "kind-compose " followed by a space is a command; kind-compose.yml
// and the kind-compose-<project> cluster names are not.
func brand(s string) string {
	if appName == Name {
		return s
	}
	return strings.ReplaceAll(s, Name+" ", appName+" ")
}

// Command names, shared by the factory, each command's Name and the help.
const (
	cmdUp         = "up"
	cmdDown       = "down"
	cmdPs         = "ps"
	cmdLogs       = "logs"
	cmdExec       = "exec"
	cmdRun        = "run"
	cmdBuild      = "build"
	cmdPull       = "pull"
	cmdPush       = "push"
	cmdStart      = "start"
	cmdStop       = "stop"
	cmdRestart    = "restart"
	cmdKill       = "kill"
	cmdRm         = "rm"
	cmdPort       = "port"
	cmdConfig     = "config"
	cmdConvert    = "convert"
	cmdImages     = "images"
	cmdLs         = "ls"
	cmdKubeconfig = "kubeconfig"
	cmdDescribe   = "describe"
	cmdVersion    = "version"
	cmdPluginExec = "plugin exec"
)

// Commands returns every command by name.
func Commands(meta Meta) map[string]cli.CommandFactory {
	m := func() Meta { return meta }
	cmds := map[string]cli.CommandFactory{
		cmdUp:         func() (cli.Command, error) { return &UpCommand{Meta: m()}, nil },
		cmdDown:       func() (cli.Command, error) { return &DownCommand{Meta: m()}, nil },
		cmdPs:         func() (cli.Command, error) { return &PsCommand{Meta: m()}, nil },
		cmdLogs:       func() (cli.Command, error) { return &LogsCommand{Meta: m()}, nil },
		cmdExec:       func() (cli.Command, error) { return &ExecCommand{Meta: m()}, nil },
		cmdRun:        func() (cli.Command, error) { return &RunCommand{Meta: m()}, nil },
		cmdBuild:      func() (cli.Command, error) { return &BuildCommand{Meta: m()}, nil },
		cmdPull:       func() (cli.Command, error) { return &PullCommand{Meta: m()}, nil },
		cmdPush:       func() (cli.Command, error) { return &PushCommand{Meta: m()}, nil },
		cmdStart:      func() (cli.Command, error) { return &StartCommand{Meta: m()}, nil },
		cmdStop:       func() (cli.Command, error) { return &StopCommand{Meta: m()}, nil },
		cmdRestart:    func() (cli.Command, error) { return &RestartCommand{Meta: m()}, nil },
		cmdKill:       func() (cli.Command, error) { return &KillCommand{Meta: m()}, nil },
		cmdRm:         func() (cli.Command, error) { return &RmCommand{Meta: m()}, nil },
		cmdPort:       func() (cli.Command, error) { return &PortCommand{Meta: m()}, nil },
		cmdConfig:     func() (cli.Command, error) { return &ConfigCommand{Meta: m()}, nil },
		cmdConvert:    func() (cli.Command, error) { return &ConvertCommand{Meta: m()}, nil },
		cmdImages:     func() (cli.Command, error) { return &ImagesCommand{Meta: m()}, nil },
		cmdLs:         func() (cli.Command, error) { return &LsCommand{Meta: m()}, nil },
		cmdKubeconfig: func() (cli.Command, error) { return &KubeconfigCommand{Meta: m()}, nil },
		cmdDescribe:   func() (cli.Command, error) { return &DescribeCommand{Meta: m()}, nil },
		cmdVersion:    func() (cli.Command, error) { return &VersionCommand{Meta: m()}, nil },

		cmdPluginExec: func() (cli.Command, error) { return &PluginExecCommand{Meta: m()}, nil },

		forward.DaemonCommand: func() (cli.Command, error) { return &ForwardDaemonCommand{Meta: m()}, nil },
	}
	// The plugin registry's shared commands: init, update, providers ...,
	// cache prune, dev ... None shares a name with a compose command.
	maps.Copy(cmds, registryCommands(meta))
	maps.Copy(cmds, fragmentCommands(m))
	for name, synopsis := range groups {
		cmds[name] = func() (cli.Command, error) { return &groupCommand{name: name, synopsis: synopsis}, nil }
	}
	return cmds
}

// Run runs the command line with the process's streams and returns the exit
// code.
func Run(args []string) int {
	appName = nameFromArgv0(os.Args[0])
	// The plugins this run starts are killed however it ends: by its own
	// closes, here on the way out, or by Ctrl-C or SIGTERM before either
	// (#104). CleanupClients must run only once.
	cleanup := sync.OnceFunc(goplugin.CleanupClients)
	interrupt.Install(cleanup)
	defer cleanup()
	return RunCustom(args, os.Stdin, os.Stdout, os.Stderr)
}

// RunCustom runs the command line with the given streams. Tests use it.
func RunCustom(args []string, in io.Reader, out, errOut io.Writer) int {
	// kind-compose.yml's requires.kindCompose is checked against this build.
	config.BuildVersion = Version
	meta := Meta{UI: &cli.BasicUi{Reader: in, Writer: out, ErrorWriter: errOut}, Out: out, Err: errOut}
	args = hoistGlobals(args)
	c := &cli.CLI{
		Name:           appName,
		Version:        Version,
		Args:           args,
		Commands:       Commands(meta),
		HelpFunc:       helpFunc(),
		HiddenCommands: hiddenCommands,
		HelpWriter:     out,
		ErrorWriter:    errOut,
	}
	code, err := c.Run()
	if err != nil {
		meta.UI.Error("Error executing CLI: " + err.Error())
		return 1
	}
	return code
}

// hoistGlobals moves global options written before the command name, as
// docker compose takes them (`kind-compose -f a.yml up`), to after it, where
// hashicorp/cli hands them to the command's parser.
func hoistGlobals(args []string) []string {
	var globals []string
	i := 0
	for i < len(args) {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" || a == "--" {
			break
		}
		switch strings.TrimLeft(a, "-") {
		case "help", "h", "version", "v":
			return args // the CLI's own -help and -version
		}
		globals = append(globals, a)
		i++
		name := strings.TrimLeft(a, "-")
		if !strings.Contains(a, "=") && (valueFlags["-"+name] || valueFlags["--"+name]) {
			if i < len(args) {
				globals = append(globals, args[i])
				i++
			}
		}
	}
	if len(globals) == 0 || i >= len(args) {
		return args
	}
	out := append([]string{args[i]}, globals...)
	return append(out, args[i+1:]...)
}

// hiddenCommands run but are never listed: they are kind-compose's own
// plumbing, not commands for people.
var hiddenCommands = []string{forward.DaemonCommand}

func hidden(name string) bool {
	for _, h := range hiddenCommands {
		if h == name {
			return true
		}
	}
	return false
}

// commonCommands lead the top-level help, in the order a session uses them.
var commonCommands = []string{cmdUp, cmdDown, cmdPs, cmdLogs, cmdExec, cmdRun, cmdBuild}

// helpFunc lists the common commands first, then the rest, as Nomad does.
func helpFunc() cli.HelpFunc {
	return func(commands map[string]cli.CommandFactory) string {
		var b strings.Builder
		b.WriteString("Usage: kind-compose [-version] [-help] <command> [args]\n\n")
		b.WriteString(styles.title.Render("kind-compose") + ": run docker-compose projects on Kubernetes.\n")
		common := map[string]bool{}
		for _, n := range commonCommands {
			common[n] = true
		}
		var other []string
		for n := range commands {
			if !common[n] && !hidden(n) {
				other = append(other, n)
			}
		}
		sort.Strings(other)
		helpList(&b, commands, "Common commands", commonCommands)
		helpList(&b, commands, "Other commands", other)
		b.WriteString(
			"\nEvery command takes docker compose's global options (-f, -p, -profile, ...)\nplus -config and -target; 'kind-compose <command> -help' shows them.\n",
		)
		return brand(b.String())
	}
}

// helpList writes one titled group of commands with their synopses.
func helpList(b *strings.Builder, commands map[string]cli.CommandFactory, title string, names []string) {
	b.WriteString("\n" + styles.heading.Render(title) + ":\n")
	width := 0
	for _, n := range names {
		width = max(width, len(n))
	}
	for _, n := range names {
		f, ok := commands[n]
		if !ok {
			continue
		}
		c, err := f()
		if err != nil {
			continue
		}
		fmt.Fprintf(b, "    %s    %s\n", styles.accent.Render(pad(n, width)), c.Synopsis())
	}
}

// helpText trims a command's help and adds the general options block where
// the text asks for it.
func helpText(s string) string {
	return brand(strings.TrimSpace(strings.ReplaceAll(s, "{{general}}", "General Options:\n"+generalOptionsUsage())))
}

func pad(v any, n int) string {
	s := fmt.Sprint(v)
	if w := len([]rune(s)); w < n {
		return s + strings.Repeat(" ", n-w)
	}
	return s
}

// ctx is the context commands run under.
func ctx() context.Context { return context.Background() }
