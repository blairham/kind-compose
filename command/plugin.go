// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/hashicorp/cli"

	kindcompose "github.com/blairham/kind-compose"
)

// PluginExecCommand runs a plugin's own command line at the version the lock
// pins: `kind-compose plugin exec kind-aws -- s3 sync ...`. A plugin binary
// is also its tool's CLI; this reaches that CLI without a second install.
type PluginExecCommand struct{ Meta }

// Name is the command's name.
func (c *PluginExecCommand) Name() string { return cmdPluginExec }

// Synopsis implements cli.Command.
func (c *PluginExecCommand) Synopsis() string {
	return "Run a required provider's own command line at its locked version"
}

// Help implements cli.Command.
func (c *PluginExecCommand) Help() string {
	return brand(`Usage: kind-compose plugin exec [-c <path>] <provider> [--] [args...]

  Runs the provider kind-compose.yml requires (kind-compose/provider/<provider>)
  at the version kind-compose.lock pins, with args, as its own command line:

    kind-compose plugin exec kind-aws -- s3 sync ./data s3://bucket

  The binary is fetched and verified first when this machine lacks it, and a
  dev override (kind-compose dev link) runs in its place. The exit code is the
  plugin's own.

General Options:

  -c, -config=<path>
    The kind-compose.yml whose requires: and lock to use, given before the
    provider's name. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward.`)
}

// Run implements cli.Command.
func (c *PluginExecCommand) Run(args []string) int {
	// -c is read only before the provider's name: what follows is the
	// provider's own command line.
	configPath, args, err := takeConfig(args, true)
	if err != nil {
		c.UI.Error("Error parsing flags: " + err.Error())
		return 1
	}
	if len(args) == 0 || args[0] == "--" {
		c.UI.Error(c.Help())
		return 1
	}
	name, rest := args[0], args[1:]
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, err := c.registryHost(configPath)
	if err != nil {
		c.UI.Error(appName + " " + cmdPluginExec + ": " + err.Error())
		return 1
	}
	path, err := h.Plugin(ctx, kindcompose.ProviderAddress(name))
	if err != nil {
		c.UI.Error(appName + " " + cmdPluginExec + ": " + err.Error())
		return 1
	}
	stop() // the plugin gets the user's interrupt as its own
	//nolint:gosec // a verified, pinned plugin the project requires
	cmd := exec.CommandContext(context.WithoutCancel(ctx), path, rest...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, c.Out, c.Err
	cmd.Env = append(os.Environ(), h.PluginEnv()...)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		c.UI.Error(appName + " " + cmdPluginExec + ": " + err.Error())
		return 1
	}
	return 0
}

// groupCommand is the parent of a group of subcommands (providers list,
// cache prune, ...): it describes the group and lists them.
type groupCommand struct{ name, synopsis string }

// groups are the parents of the plugin registry's subcommands.
var groups = map[string]string{
	providersGroup: "Search, list and locate the target providers kind-compose.yml requires",
	"cache":        "Manage kind-compose's downloaded plugins",
	"dev":          "Run local builds in place of plugins",
	"plugin":       "Run a plugin's own command line",
	fragmentsGroup: "Inspect the fragments kind-compose.yml composes and what they render",
}

// Synopsis implements cli.Command.
func (c *groupCommand) Synopsis() string { return c.synopsis }

// Help implements cli.Command.
func (c *groupCommand) Help() string {
	return brand("Usage: kind-compose " + c.name + " <subcommand> [args]\n\n  " + c.synopsis + ".")
}

// Run implements cli.Command: the CLI prints the help and the subcommands.
func (c *groupCommand) Run([]string) int { return cli.RunResultHelp }
