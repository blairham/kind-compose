// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// RestartCommand restarts services.
type RestartCommand struct{ Meta }

// RestartOptions are restart's own options.
type RestartOptions struct {
	Timeout *int `long:"timeout" short:"t"`
}

// Name is the command's name.
func (c *RestartCommand) Name() string { return cmdRestart }

// Synopsis implements cli.Command.
func (c *RestartCommand) Synopsis() string { return "Restart service containers" }

// Help implements cli.Command.
func (c *RestartCommand) Help() string {
	return helpText(`
Usage: kind-compose restart [options] [SERVICE...]

  Stop and start services' containers.

{{general}}

Restart Options:

  -t, -timeout=<seconds>
    The shutdown grace period, overriding each service's stop_grace_period.
`)
}

// Run implements cli.Command.
func (c *RestartCommand) Run(args []string) int {
	var opts RestartOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Restart(ctx(), services, timeout(opts.Timeout)))
}
