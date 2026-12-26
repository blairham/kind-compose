// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	kindcompose "github.com/blairham/kind-compose"
)

// ForwardDaemonCommand is the hidden background process that publishes a
// remote target's ports: started by up, stopped by down.
type ForwardDaemonCommand struct{ Meta }

// ForwardDaemonOptions are the daemon's own options.
type ForwardDaemonOptions struct {
	State string `long:"state" required:"true"`
}

// Name is the command's name.
func (c *ForwardDaemonCommand) Name() string { return kindcompose.ForwarderCommand }

// Synopsis implements cli.Command.
func (c *ForwardDaemonCommand) Synopsis() string {
	return "Publish a remote target's ports (started by up, stopped by down)"
}

// Help implements cli.Command.
func (c *ForwardDaemonCommand) Help() string {
	return helpText(`
Usage: kind-compose port-forward-daemon -state=<dir>

  The background process up starts to publish a remote target's ports on
  this machine, and down stops. Not meant to be run by hand.

Options:

  -state=<dir>
    The project's state folder, holding the forwarding spec.
`)
}

// Run implements cli.Command.
func (c *ForwardDaemonCommand) Run(args []string) int {
	var opts ForwardDaemonOptions
	if _, ok := c.Parse(c.Name(), &opts, args); !ok {
		return 1
	}
	_, errw := c.streams()
	return kindcompose.RunForwarder([]string{"-state", opts.State}, errw)
}
