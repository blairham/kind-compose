// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"text/tabwriter"

	"github.com/blairham/kind-compose/internal/engine"
)

// LsCommand lists projects.
type LsCommand struct{ Meta }

// LsOptions are ls's own options.
type LsOptions struct {
	All bool `long:"all" short:"a"`
}

// Name is the command's name.
func (c *LsCommand) Name() string { return cmdLs }

// Synopsis implements cli.Command.
func (c *LsCommand) Synopsis() string { return "List running projects" }

// Help implements cli.Command.
func (c *LsCommand) Help() string {
	return helpText(`
Usage: kind-compose ls [options]

  List the projects kind-compose has a kind cluster for, with the cluster's
  state.

{{general}}

Ls Options:

  -a, -all
    Show stopped projects too.
`)
}

// Run implements cli.Command.
func (c *LsCommand) Run(args []string) int {
	var opts LsOptions
	if _, ok := c.Parse(c.Name(), &opts, args); !ok {
		return 1
	}
	out, _ := c.streams()
	return c.result(engine.Ls(ctx(), tabwriter.NewWriter(out, 0, 0, 3, ' ', 0), opts.All))
}
