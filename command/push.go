// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// PushCommand pushes the services' built images.
type PushCommand struct{ Meta }

// Name is the command's name.
func (c *PushCommand) Name() string { return cmdPush }

// Synopsis implements cli.Command.
func (c *PushCommand) Synopsis() string { return "Push service images" }

// Help implements cli.Command.
func (c *PushCommand) Help() string {
	return helpText(`
Usage: kind-compose push [options] [SERVICE...]

  Push the images of services that have both build: and image:, with
  docker push.

{{general}}
`)
}

// Run implements cli.Command.
func (c *PushCommand) Run(args []string) int {
	services, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Push(ctx(), services))
}
