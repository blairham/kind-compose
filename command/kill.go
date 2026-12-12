// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// KillCommand stops services without a grace period.
type KillCommand struct{ Meta }

// Name is the command's name.
func (c *KillCommand) Name() string { return cmdKill }

// Synopsis implements cli.Command.
func (c *KillCommand) Synopsis() string { return "Force stop service containers" }

// Help implements cli.Command.
func (c *KillCommand) Help() string {
	return helpText(`
Usage: kind-compose kill [options] [SERVICE...]

  Stop services' containers immediately, with no grace period.

{{general}}
`)
}

// Run implements cli.Command.
func (c *KillCommand) Run(args []string) int {
	services, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Kill(ctx(), services))
}
