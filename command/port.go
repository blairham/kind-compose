// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import "strconv"

// PortCommand prints where a container port is published.
type PortCommand struct{ Meta }

// PortOptions are port's own options.
type PortOptions struct {
	Protocol string `long:"protocol" default:"tcp" choice:"tcp" choice:"udp"`
	Index    int    `long:"index"`
}

// Name is the command's name.
func (c *PortCommand) Name() string { return cmdPort }

// Synopsis implements cli.Command.
func (c *PortCommand) Synopsis() string { return "Print the public port for a port binding" }

// Help implements cli.Command.
func (c *PortCommand) Help() string {
	return helpText(`
Usage: kind-compose port [options] SERVICE PRIVATE_PORT

  Print the host address a service's published port is reachable on.

{{general}}

Port Options:

  -protocol=<tcp|udp>
    The port's protocol. Defaults to tcp.

  -index=<n>
    Accepted for compatibility: a published port reaches every replica.
`)
}

// Run implements cli.Command.
func (c *PortCommand) Run(args []string) int {
	var opts PortOptions
	rest, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	if len(rest) != 2 {
		return c.usage(c.Name(), "port needs a service and a private port")
	}
	p, err := strconv.ParseUint(rest[1], 10, 32)
	if err != nil {
		return c.usage(c.Name(), "invalid port "+strconv.Quote(rest[1]))
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Port(ctx(), rest[0], uint32(p), opts.Protocol))
}
