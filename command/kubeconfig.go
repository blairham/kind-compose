// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// KubeconfigCommand prints the path of the project's kubeconfig.
type KubeconfigCommand struct{ Meta }

// Name is the command's name.
func (c *KubeconfigCommand) Name() string { return cmdKubeconfig }

// Synopsis implements cli.Command.
func (c *KubeconfigCommand) Synopsis() string {
	return "Print the path of the project's kubeconfig (for kubectl, k9s, ...)"
}

// Help implements cli.Command.
func (c *KubeconfigCommand) Help() string {
	return helpText(`
Usage: kind-compose kubeconfig [options]

  Print the path of the kubeconfig for the project's cluster. kind-compose
  never writes to ~/.kube/config or changes your current context; point
  tools at this file instead:

    export KUBECONFIG=$(kind-compose kubeconfig)

{{general}}
`)
}

// Run implements cli.Command.
func (c *KubeconfigCommand) Run(args []string) int {
	if _, ok := c.Parse(c.Name(), nil, args); !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	return c.result(e.Kubeconfig(ctx()))
}
