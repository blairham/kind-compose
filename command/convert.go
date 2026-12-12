// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// ConvertCommand prints the Kubernetes objects up would apply.
type ConvertCommand struct{ Meta }

// Name is the command's name.
func (c *ConvertCommand) Name() string { return cmdConvert }

// Synopsis implements cli.Command.
func (c *ConvertCommand) Synopsis() string { return "Print the Kubernetes objects up would apply" }

// Help implements cli.Command.
func (c *ConvertCommand) Help() string {
	return helpText(`
Usage: kind-compose convert [options]

  Print, as YAML, the Kubernetes objects up would apply for the target:
  each service's headless Service, NodePort Service for published ports,
  ConfigMaps and Secrets for configs and secrets, and one Pod per replica.
  Compose features that have no Kubernetes equivalent are reported as
  warnings on standard error. Needs no cluster.

{{general}}
`)
}

// Run implements cli.Command.
func (c *ConvertCommand) Run(args []string) int {
	rest, ok := c.Parse(c.Name(), nil, args)
	if !ok {
		return 1
	}
	if len(rest) > 0 {
		return c.usage(c.Name(), "convert takes no arguments")
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Convert(ctx()))
}
