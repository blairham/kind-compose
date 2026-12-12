// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// BuildCommand builds the services' images.
type BuildCommand struct{ Meta }

// BuildOptions are build's own options.
type BuildOptions struct {
	NoCache bool `long:"no-cache"`
	Pull    bool `long:"pull"`
}

// Name is the command's name.
func (c *BuildCommand) Name() string { return cmdBuild }

// Synopsis implements cli.Command.
func (c *BuildCommand) Synopsis() string { return "Build or rebuild services" }

// Help implements cli.Command.
func (c *BuildCommand) Help() string {
	return helpText(`
Usage: kind-compose build [options] [SERVICE...]

  Build the images of services with a build: section, with docker build as
  docker compose does. An image with no image: name is called
  <project>-<service>. up loads built images into the cluster.

{{general}}

Build Options:

  -no-cache
    Do not use the build cache.

  -pull
    Always attempt to pull a newer version of the base images.
`)
}

// Run implements cli.Command.
func (c *BuildCommand) Run(args []string) int {
	var opts BuildOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Build(ctx(), services, opts.NoCache, opts.Pull))
}
