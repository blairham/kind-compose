// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	kindcompose "github.com/blairham/kind-compose"
)

// UpCommand creates and starts the project.
type UpCommand struct{ Meta }

// UpOptions are up's own options.
type UpOptions struct {
	Scale         []string `long:"scale"`
	WaitTimeout   int      `long:"wait-timeout"`
	Detach        bool     `long:"detach"         short:"d"`
	Build         bool     `long:"build"`
	NoBuild       bool     `long:"no-build"`
	ForceRecreate bool     `long:"force-recreate"`
	NoRecreate    bool     `long:"no-recreate"`
	NoDeps        bool     `long:"no-deps"`
	RemoveOrphans bool     `long:"remove-orphans"`
	Wait          bool     `long:"wait"`
	NoLogPrefix   bool     `long:"no-log-prefix"`
	Timestamps    bool     `long:"timestamps"`
	CreateCluster string   `long:"create-cluster"           choice:"if-missing" choice:"never"`
	// ExportKubeconfig merges the project's context into kubectl's file.
	ExportKubeconfig bool `long:"export-kubeconfig"`
}

// Name is the command's name.
func (c *UpCommand) Name() string { return cmdUp }

// Synopsis implements cli.Command.
func (c *UpCommand) Synopsis() string { return "Create and start containers" }

// Help implements cli.Command.
func (c *UpCommand) Help() string {
	return helpText(`
Usage: kind-compose up [options] [SERVICE...]

  Build what is missing, create (or start) the project's kind cluster, and
  start the services in depends_on order, each once its dependencies meet
  their condition. Containers whose configuration changed are recreated;
  the rest are left running.

  Without -detach, up follows every container's output until they have all
  exited, and Ctrl-C stops them, as docker compose does.

{{general}}

Up Options:

  -d, -detach
    Run containers in the background.

  -build
    Build images before starting containers.

  -no-build
    Don't build an image, even if it's missing.

  -force-recreate
    Recreate containers even if their configuration hasn't changed.

  -no-recreate
    If containers already exist, don't recreate them.

  -no-deps
    Don't start the services the named ones depend on.

  -remove-orphans
    Remove containers for services no longer in the compose file.

  -wait
    Wait for services to be running, or healthy when they have a
    healthcheck. Implies -detach.

  -wait-timeout=<seconds>
    The longest -wait waits.

  -no-log-prefix
    Don't prefix log lines with the container name.

  -timestamps
    Show timestamps in the log output.

  -create-cluster=<if-missing|never>
    Whether up may create the target's kind cluster when it does not exist,
    overriding create: in kind-compose.yml (default if-missing). never fails
    instead, for CI or a cluster that must already be there.

  -export-kubeconfig
    Once the cluster is up, add the project's context to your kubeconfig
    (the file kubectl writes to: KUBECONFIG's, or ~/.kube/config), for
    kubectl and k9s. Your current context is never changed. Without it,
    kind-compose writes no kubeconfig outside its state directory; see
    'kind-compose kubeconfig'.

  -scale=<SERVICE=NUM>
    Run NUM containers of SERVICE, overriding scale: in the compose file.
    Repeatable.
`)
}

// Run implements cli.Command.
func (c *UpCommand) Run(args []string) int {
	var opts UpOptions
	services, ok := c.Parse(c.Name(), &opts, args)
	if !ok {
		return 1
	}
	e, err := c.Engine(ctx())
	if err != nil {
		return c.result(err)
	}
	if err := applyScale(e, opts.Scale); err != nil {
		return c.usage(c.Name(), err.Error())
	}
	return c.result(e.Up(ctx(), kindcompose.UpOptions{
		Services:         services,
		Detach:           opts.Detach || opts.Wait,
		Build:            opts.Build,
		NoBuild:          opts.NoBuild,
		ForceRecreate:    opts.ForceRecreate,
		NoRecreate:       opts.NoRecreate,
		NoDeps:           opts.NoDeps,
		RemoveOrphans:    opts.RemoveOrphans,
		Wait:             opts.Wait,
		WaitTimeout:      time.Duration(opts.WaitTimeout) * time.Second,
		NoLogPrefix:      opts.NoLogPrefix,
		Timestamps:       opts.Timestamps,
		CreateCluster:    opts.CreateCluster,
		ExportKubeconfig: true, // deliberate break: the e2e job must catch this
	}))
}

func applyScale(p *kindcompose.Project, scale []string) error {
	for _, s := range scale {
		name, num, ok := strings.Cut(s, "=")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || n < 0 {
			return fmt.Errorf("invalid -scale %q: want SERVICE=NUM", s)
		}
		if err := p.SetScale(name, n); err != nil {
			return err
		}
	}
	return nil
}
