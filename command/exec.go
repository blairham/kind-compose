// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import kindcompose "github.com/blairham/kind-compose"

// ExecCommand runs a command in a running container.
type ExecCommand struct{ Meta }

// ExecOptions are exec's own options.
type ExecOptions struct {
	User        string   `long:"user"        short:"u"`
	Workdir     string   `long:"workdir"     short:"w"`
	Env         []string `long:"env"         short:"e"`
	Index       int      `long:"index"`
	NoTTY       bool     `long:"no-TTY"      short:"T"`
	Detach      bool     `long:"detach"      short:"d"`
	Interactive bool     `long:"interactive" short:"i"`
}

// Name is the command's name.
func (c *ExecCommand) Name() string { return cmdExec }

// Synopsis implements cli.Command.
func (c *ExecCommand) Synopsis() string { return "Execute a command in a running container" }

// Help implements cli.Command.
func (c *ExecCommand) Help() string {
	return helpText(`
Usage: kind-compose exec [options] SERVICE COMMAND [ARGS...]

  Run a command in a running container of SERVICE, with a terminal when
  this one is a terminal. The command's exit status becomes kind-compose's.
  Options after SERVICE belong to COMMAND.

{{general}}

Exec Options:

  -T, -no-TTY
    Disable pseudo-TTY allocation.

  -d, -detach
    Run the command in the background.

  -e, -env=<KEY=VAL>
    Set an environment variable. Repeatable.

  -u, -user=<user>
    Accepted for compatibility; Kubernetes exec runs as the container's
    user, and a warning says so.

  -w, -workdir=<path>
    Run the command in this directory.

  -index=<n>
    Which replica of the service. Defaults to 1. A deploy.mode: global
    service's pods are numbered by node name, from 1.

  -i, -interactive
    Accepted for compatibility: standard input is always attached.
`)
}

// Run implements cli.Command.
func (c *ExecCommand) Run(args []string) int {
	var opts ExecOptions
	rest, ok := c.Parse(c.Name(), &opts, args, parseOptions{stopAtPositional: true})
	if !ok {
		return 1
	}
	if len(rest) < 2 {
		return c.usage(c.Name(), "exec needs a service and a command")
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Exec(ctx(), kindcompose.ExecOptions{
		Service: rest[0], Command: rest[1:], Index: opts.Index, NoTTY: opts.NoTTY, Detach: opts.Detach,
		Env: opts.Env, User: opts.User, Workdir: opts.Workdir,
	}))
}
