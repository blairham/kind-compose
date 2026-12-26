// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import "encoding/json"

// DescribeCommand prints the running project as JSON.
type DescribeCommand struct{ Meta }

// Name is the command's name.
func (c *DescribeCommand) Name() string { return cmdDescribe }

// Synopsis implements cli.Command.
func (c *DescribeCommand) Synopsis() string {
	return "Print where the running project is and how to find its pods, as JSON"
}

// Help implements cli.Command.
func (c *DescribeCommand) Help() string {
	return helpText(`
Usage: kind-compose describe [options]

  Print the running project as one JSON object, for tools that drive it
  through Kubernetes rather than through kind-compose: the kubeconfig, the
  context, the namespace and the target's type (kind for a kind cluster
  kind-compose manages, context for an existing cluster), and for each
  service the labels that select its pods, its container's name and ports,
  the ports published on this machine, and the StatefulSet or DaemonSet
  that runs it when one does.

  Under isolation: vcluster the kubeconfig and context are the vcluster's,
  and host names the real cluster under it: its kubeconfig, its context and
  the namespace that holds the vcluster.

  matchLabels also selects the service's one-off containers (run);
  labelSelector, in kubectl's -l syntax, leaves them out.

  The project must be running: run kind-compose up first.

{{general}}
`)
}

// Run implements cli.Command.
func (c *DescribeCommand) Run(args []string) int {
	if _, ok := c.Parse(c.Name(), nil, args); !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	d, err := e.Describe(ctx())
	if err != nil {
		return c.result(err)
	}
	out, _ := c.streams()
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return c.result(enc.Encode(d))
}
