// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// ConfigCommand prints the resolved compose model.
type ConfigCommand struct{ Meta }

// ConfigOptions are config's own options.
type ConfigOptions struct {
	Format   string `long:"format"   default:"yaml" choice:"yaml" choice:"json"`
	Services bool   `long:"services"`
	Volumes  bool   `long:"volumes"`
	Quiet    bool   `long:"quiet"                                               short:"q"`
}

// Name is the command's name.
func (c *ConfigCommand) Name() string { return cmdConfig }

// Synopsis implements cli.Command.
func (c *ConfigCommand) Synopsis() string {
	return "Parse, resolve and render the compose file in canonical format"
}

// Help implements cli.Command.
func (c *ConfigCommand) Help() string {
	return helpText(`
Usage: kind-compose config [options]

  Print the compose model after interpolation, .env files, profiles,
  extends and overrides have been applied, exactly as docker compose
  resolves it. 'kind-compose convert' prints what it becomes in Kubernetes.

{{general}}

Config Options:

  -format=<yaml|json>
    Output format. Defaults to yaml.

  -services
    Print the service names, one per line.

  -volumes
    Print the volume names, one per line.

  -q, -quiet
    Only validate the configuration; print nothing.
`)
}

// Run implements cli.Command.
func (c *ConfigCommand) Run(args []string) int {
	var opts ConfigOptions
	rest, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	if len(rest) > 0 {
		return c.usage(c.Name(), "config takes no arguments")
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	if opts.Quiet {
		return 0
	}
	return c.result(e.Config(opts.Format, opts.Services, opts.Volumes))
}
