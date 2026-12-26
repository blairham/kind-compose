// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"strconv"
	"time"

	kindcompose "github.com/blairham/kind-compose"
)

// LogsCommand prints the containers' output.
type LogsCommand struct{ Meta }

// LogsOptions are logs' own options.
type LogsOptions struct {
	Tail        string        `long:"tail"          short:"n" default:"all"`
	Since       time.Duration `long:"since"`
	Index       int           `long:"index"`
	Follow      bool          `long:"follow"        short:"f"`
	Timestamps  bool          `long:"timestamps"    short:"t"`
	NoLogPrefix bool          `long:"no-log-prefix"`
	NoColor     bool          `long:"no-color"`
}

// Name is the command's name.
func (c *LogsCommand) Name() string { return cmdLogs }

// Synopsis implements cli.Command.
func (c *LogsCommand) Synopsis() string { return "View output from containers" }

// Help implements cli.Command.
func (c *LogsCommand) Help() string {
	return helpText(`
Usage: kind-compose logs [options] [SERVICE...]

  Print the containers' output, each line prefixed with its container's name
  in a color per service. With -follow, containers that start later (a
  recreate, a scale-up, a restart) are picked up as they appear.

{{general}}

Logs Options:

  -f, -follow
    Follow log output.

  -n, -tail=<lines|all>
    Number of lines to show from the end of each container's log.

  -t, -timestamps
    Show timestamps.

  -no-log-prefix
    Don't prefix lines with the container name.

  -no-color
    Produce monochrome output.

  -since=<duration>
    Only lines newer than this, e.g. 42m.

  -index=<n>
    Only this replica of each service. A deploy.mode: global service's
    pods are numbered by node name, from 1.
`)
}

// Run implements cli.Command.
func (c *LogsCommand) Run(args []string) int {
	var opts LogsOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	tail := int64(-1)
	if opts.Tail != "all" {
		n, err := strconv.ParseInt(opts.Tail, 10, 64)
		if err != nil {
			return c.usage(c.Name(), "invalid -tail "+strconv.Quote(opts.Tail))
		}
		tail = n
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Logs(ctx(), kindcompose.LogsOptions{
		Services: services, Follow: opts.Follow, Tail: tail, Timestamps: opts.Timestamps,
		NoPrefix: opts.NoLogPrefix, NoColor: opts.NoColor, Since: opts.Since, Index: opts.Index,
	}))
}
