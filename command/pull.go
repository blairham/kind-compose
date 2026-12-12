// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// PullCommand pulls the services' images.
type PullCommand struct{ Meta }

// PullOptions are pull's own options.
type PullOptions struct {
	IgnoreBuildable bool `long:"ignore-buildable"`
}

// Name is the command's name.
func (c *PullCommand) Name() string { return cmdPull }

// Synopsis implements cli.Command.
func (c *PullCommand) Synopsis() string { return "Pull service images" }

// Help implements cli.Command.
func (c *PullCommand) Help() string {
	return helpText(`
Usage: kind-compose pull [options] [SERVICE...]

  Pull the services' images into the local docker, with docker's registry
  credentials. up loads images docker has into the cluster; an image docker
  lacks is pulled by the cluster's node itself.

{{general}}

Pull Options:

  -ignore-buildable
    Skip services that have a build: section.
`)
}

// Run implements cli.Command.
func (c *PullCommand) Run(args []string) int {
	var opts PullOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Pull(ctx(), services, opts.IgnoreBuildable))
}
