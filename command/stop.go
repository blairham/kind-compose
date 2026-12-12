// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// StopCommand stops services.
type StopCommand struct{ Meta }

// StopOptions are stop's own options.
type StopOptions struct {
	Timeout *int `long:"timeout" short:"t"`
}

// Name is the command's name.
func (c *StopCommand) Name() string { return cmdStop }

// Synopsis implements cli.Command.
func (c *StopCommand) Synopsis() string { return "Stop services" }

// Help implements cli.Command.
func (c *StopCommand) Help() string {
	return helpText(`
Usage: kind-compose stop [options] [SERVICE...]

  Stop services, dependents before what they depend on. A Kubernetes pod
  cannot be stopped and kept, so stopping removes the container; start or up
  creates it again. Named volumes are untouched.

{{general}}

Stop Options:

  -t, -timeout=<seconds>
    The shutdown grace period, overriding each service's stop_grace_period.
`)
}

// Run implements cli.Command.
func (c *StopCommand) Run(args []string) int {
	var opts StopOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Stop(ctx(), services, timeout(opts.Timeout)))
}
