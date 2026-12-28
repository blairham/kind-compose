// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// KubeconfigCommand prints the path of the project's kubeconfig, or merges
// its context into another kubeconfig.
type KubeconfigCommand struct{ Meta }

// KubeconfigOptions are kubeconfig's own options.
type KubeconfigOptions struct {
	Export bool `long:"export"`
}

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
       kind-compose kubeconfig -export [FILE]

  Print the path of the kubeconfig for the project's cluster. kind-compose
  never writes to ~/.kube/config or changes your current context unless
  asked; point tools at this file instead:

    export KUBECONFIG=$(kind-compose kubeconfig)

Kubeconfig Options:

  -export
    Instead of printing the path, add the project's context (with its
    cluster and user) to FILE, or without one to the file kubectl writes
    to (KUBECONFIG's, or ~/.kube/config). Only entries of the same names
    are replaced, and the current context is never changed.

{{general}}
`)
}

// Run implements cli.Command.
func (c *KubeconfigCommand) Run(args []string) int {
	var opts KubeconfigOptions
	rest, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	switch {
	case !opts.Export && len(rest) > 0:
		return c.usage(c.Name(), "kubeconfig takes no arguments without -export")
	case len(rest) > 1:
		return c.usage(c.Name(), "kubeconfig -export takes at most one file")
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	if opts.Export {
		dest := ""
		if len(rest) == 1 {
			dest = rest[0]
		}
		return c.result(e.ExportKubeconfig(ctx(), dest))
	}
	return c.result(e.Kubeconfig(ctx()))
}
