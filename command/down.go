// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import kindcompose "github.com/blairham/kind-compose"

// DownCommand stops and removes the project.
type DownCommand struct{ Meta }

// DownOptions are down's own options.
type DownOptions struct {
	Timeout       *int   `long:"timeout"        short:"t"`
	Rmi           string `long:"rmi"                      choice:"local" choice:"all"`
	Volumes       bool   `long:"volumes"        short:"v"`
	RemoveOrphans bool   `long:"remove-orphans"`
}

// Name is the command's name.
func (c *DownCommand) Name() string { return cmdDown }

// Synopsis implements cli.Command.
func (c *DownCommand) Synopsis() string {
	return "Stop and remove containers; the cluster keeps running"
}

// Help implements cli.Command.
func (c *DownCommand) Help() string {
	return helpText(`
Usage: kind-compose down [options]

  Stop and remove the project's containers and Kubernetes objects. The
  cluster keeps running: named volumes live on a kind cluster's node and are
  kept, as docker compose keeps them, and the next up uses them again.

{{general}}

Down Options:

  -v, -volumes
    Remove named volumes too: on the project's own kind cluster this
    deletes the cluster; on a shared one it removes only the project's
    volumes.

  -rmi=<local|all>
    Remove images used by services: local removes only those built from a
    build: section without an image: name; all removes every one. On a
    shared kind cluster they are removed from its node too (by tag, so
    another project's image of the same content stays).

  -remove-orphans
    Remove containers for services no longer in the compose file (down
    always removes every container of the project).

  -t, -timeout=<seconds>
    The shutdown grace period, overriding each service's stop_grace_period.
`)
}

// Run implements cli.Command.
func (c *DownCommand) Run(args []string) int {
	var opts DownOptions
	rest, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	if len(rest) > 0 {
		return c.usage(c.Name(), "down takes no arguments")
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Down(ctx(), kindcompose.DownOptions{
		Volumes: opts.Volumes, RemoveImages: opts.Rmi, RemoveOrphans: opts.RemoveOrphans, Timeout: timeout(opts.Timeout),
	}))
}
