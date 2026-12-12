// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// RmCommand removes exited containers.
type RmCommand struct{ Meta }

// RmOptions are rm's own options.
type RmOptions struct {
	Stop    bool `long:"stop"    short:"s"`
	Force   bool `long:"force"   short:"f"`
	Volumes bool `long:"volumes" short:"v"`
}

// Name is the command's name.
func (c *RmCommand) Name() string { return cmdRm }

// Synopsis implements cli.Command.
func (c *RmCommand) Synopsis() string { return "Remove stopped service containers" }

// Help implements cli.Command.
func (c *RmCommand) Help() string {
	return helpText(`
Usage: kind-compose rm [options] [SERVICE...]

  Remove services' exited containers, one-off run containers included.

{{general}}

Rm Options:

  -s, -stop
    Stop running containers first, and remove them too.

  -f, -force
    Accepted for compatibility: kind-compose never asks for confirmation.

  -v, -volumes
    Accepted for compatibility: anonymous volumes always go with their
    container.
`)
}

// Run implements cli.Command.
func (c *RmCommand) Run(args []string) int {
	var opts RmOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Rm(ctx(), services, opts.Stop))
}
