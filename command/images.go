// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// ImagesCommand lists the services' images.
type ImagesCommand struct{ Meta }

// Name is the command's name.
func (c *ImagesCommand) Name() string { return cmdImages }

// Synopsis implements cli.Command.
func (c *ImagesCommand) Synopsis() string { return "List images used by the services" }

// Help implements cli.Command.
func (c *ImagesCommand) Help() string {
	return helpText(`
Usage: kind-compose images [options] [SERVICE...]

  List each service's image and its ID in the local docker (blank when
  docker does not have it).

{{general}}
`)
}

// Run implements cli.Command.
func (c *ImagesCommand) Run(args []string) int {
	services, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Images(ctx(), services))
}
