// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/signal"
	"syscall"

	"github.com/blairham/plugin-registry/host"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/forward"
	"github.com/blairham/kind-compose/internal/interrupt"
	"github.com/blairham/kind-compose/internal/plugins"
)

// LockFile is the plugin lock's name, beside kind-compose.yml.
const LockFile = plugins.LockFile

// PluginHost is the plugin registry host (github.com/blairham/plugin-registry)
// for the kind-compose.yml o names, or the one found from the working
// directory: what kind-compose.yml requires, pinned in kind-compose.lock
// beside it, with plugins in the store every host shares,
// $XDG_DATA_HOME/plugin-registry/plugins.
// The registry's shared commands (init, update, providers ...) take it.
func PluginHost(o Options) (*host.Host, error) { return o.pluginHost() }

// FragmentUses are the fragment instances the kind-compose.yml o names uses,
// as the plugin registry host pins them; instances a target provides are
// left out.
func FragmentUses(o Options) ([]host.FragmentUse, error) {
	config.BuildVersion = o.version()
	return plugins.FragmentUses(o.ConfigFile)
}

// ForwarderCommand is the first argument up runs the program's own
// executable with to start the background port-forwarder of a context
// target. A program that embeds the engine passes its arguments to
// [ServeForwarder] before doing anything else.
const ForwarderCommand = forward.DaemonCommand

// ServeForwarder runs the background port-forwarder when args (os.Args[1:])
// are the ones up started this executable with, and returns true with the
// exit code; otherwise it returns false at once. The forwarder runs until
// SIGTERM or SIGINT. errw receives its errors.
//
//	func main() {
//		if ok, code := kindcompose.ServeForwarder(os.Args[1:], os.Stderr); ok {
//			os.Exit(code)
//		}
//		...
//	}
func ServeForwarder(args []string, errw io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != ForwarderCommand {
		return false, 0
	}
	return true, RunForwarder(args[1:], errw)
}

// RunForwarder is the port-forwarder's body: args are its own options
// (-state <dir>). It returns the exit code.
func RunForwarder(args []string, errw io.Writer) int {
	fs := flag.NewFlagSet(ForwarderCommand, flag.ContinueOnError)
	fs.SetOutput(errw)
	state := fs.String("state", "", "the project's state folder")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if *state == "" {
		fmt.Fprintln(errw, "Error: -state is required") //nolint:errcheck // nowhere else to report it
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := forward.Run(ctx, *state); err != nil {
		fmt.Fprintln(errw, "Error: "+err.Error()) //nolint:errcheck // nowhere else to report it
		return 1
	}
	return 0
}

// HandleInterrupts makes Ctrl-C and SIGTERM end the process the way the
// command line does: cleanup runs (stopping the plugins this run started),
// then the process exits, unless an operation that must finish first is
// holding the signals. Command lines call it once; a long-running program
// with its own signal handling need not.
func HandleInterrupts(cleanup func()) { interrupt.Install(cleanup) }

// ProviderAddress is the plugin registry address of the provider plugin
// a provider: target names.
func ProviderAddress(name string) string { return plugins.ProviderAddress(name) }
