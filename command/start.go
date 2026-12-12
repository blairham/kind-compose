// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// StartCommand starts services that are not running.
type StartCommand struct{ Meta }

// Name is the command's name.
func (c *StartCommand) Name() string { return cmdStart }

// Synopsis implements cli.Command.
func (c *StartCommand) Synopsis() string { return "Start services" }

// Help implements cli.Command.
func (c *StartCommand) Help() string {
	return helpText(`
Usage: kind-compose start [options] [SERVICE...]

  Create the containers of services that have none (after a stop), without
  building or recreating anything, starting the cluster first if it is
  stopped.

{{general}}
`)
}

// Run implements cli.Command.
func (c *StartCommand) Run(args []string) int {
	services, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Start(ctx(), services))
}
