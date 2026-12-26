// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import kindcompose "github.com/blairham/kind-compose"

// PsCommand lists the project's containers.
type PsCommand struct{ Meta }

// PsOptions are ps's own options.
type PsOptions struct {
	Format   string   `long:"format"   default:"table" choice:"table" choice:"json"`
	Status   []string `long:"status"`
	All      bool     `long:"all"                                                   short:"a"`
	Quiet    bool     `long:"quiet"                                                 short:"q"`
	Services bool     `long:"services"`
}

// Name is the command's name.
func (c *PsCommand) Name() string { return cmdPs }

// Synopsis implements cli.Command.
func (c *PsCommand) Synopsis() string { return "List containers" }

// Help implements cli.Command.
func (c *PsCommand) Help() string {
	return helpText(`
Usage: kind-compose ps [options] [SERVICE...]

  List the project's containers (pods) with docker's columns: name, image,
  command, service, age, status (with health when the service has a
  healthcheck) and ports, published ones as host:port->port/proto.

{{general}}

Ps Options:

  -a, -all
    Show exited containers too.

  -q, -quiet
    Only display names.

  -format=<table|json>
    Output format. json prints one object per line, as docker compose does.

  -services
    Display service names only.

  -status=<state>
    Only containers in this state: running, restarting, created, exited.
    Repeatable.
`)
}

// Run implements cli.Command.
func (c *PsCommand) Run(args []string) int {
	var opts PsOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Ps(ctx(), kindcompose.PsOptions{
		Services: services, All: opts.All, Quiet: opts.Quiet, Format: opts.Format,
		ListOnly: opts.Services, Status: opts.Status,
	}))
}
