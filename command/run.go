// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"os"
	"strings"

	kindcompose "github.com/blairham/kind-compose"
)

// RunCommand runs a one-off container for a service.
type RunCommand struct{ Meta }

// RunOptions are run's own options.
type RunOptions struct {
	ContainerName string   `long:"name"`
	Env           []string `long:"env"            short:"e"`
	Rm            bool     `long:"rm"`
	NoTTY         bool     `long:"no-TTY"         short:"T"`
	Detach        bool     `long:"detach"         short:"d"`
	NoInteractive bool     `long:"no-interactive"`
	NoDeps        bool     `long:"no-deps"`
	Build         bool     `long:"build"`
	Interactive   bool     `long:"interactive"    short:"i"`
}

// Name is the command's name.
func (c *RunCommand) Name() string { return cmdRun }

// Synopsis implements cli.Command.
func (c *RunCommand) Synopsis() string { return "Run a one-off command on a service" }

// Help implements cli.Command.
func (c *RunCommand) Help() string {
	return helpText(`
Usage: kind-compose run [options] SERVICE [COMMAND] [ARGS...]

  Start SERVICE's dependencies, then run a one-off container from SERVICE's
  configuration, replacing its command when one is given, attached to this
  terminal. It never restarts, and its exit status becomes kind-compose's.
  Options after SERVICE belong to COMMAND.

{{general}}

Run Options:

  -rm
    Remove the container when it exits.

  -T, -no-TTY
    Disable pseudo-TTY allocation.

  -d, -detach
    Run the container in the background and print its name.

  -no-interactive
    Don't attach standard input.

  -e, -env=<KEY[=VAL]>
    Set an environment variable; without a value, take it from this
    environment. Repeatable.

  -no-deps
    Don't start the services SERVICE depends on.

  -name=<name>
    Name the container.

  -build
    Build the image before starting the container.

  -i, -interactive
    Accepted for compatibility: standard input is attached by default.
`)
}

// Run implements cli.Command.
func (c *RunCommand) Run(args []string) int {
	var opts RunOptions
	rest, ok := c.Parse(c.Name(), &opts, args, parseOptions{stopAtPositional: true})
	if !ok {
		return 1
	}
	if len(rest) < 1 {
		return c.usage(c.Name(), "run needs a service")
	}
	env := map[string]string{}
	for _, kv := range opts.Env {
		k, v, found := strings.Cut(kv, "=")
		if !found {
			v = os.Getenv(k)
		}
		env[k] = v
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Run(ctx(), kindcompose.RunOptions{
		Service: rest[0], Command: rest[1:], Env: env, Remove: opts.Rm, NoTTY: opts.NoTTY,
		NoDeps: opts.NoDeps, Detach: opts.Detach, Interactive: !opts.NoInteractive,
		Name: opts.ContainerName, Build: opts.Build,
	}))
}
