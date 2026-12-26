// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/plugin-registry/hostcmd"
	"github.com/hashicorp/cli"

	kindcompose "github.com/blairham/kind-compose"
)

// kind-compose is a plugin registry host (github.com/blairham/plugin-registry):
// kindcompose.PluginHost builds it from kind-compose.yml.

const (
	// lockFile is the lock's name, beside kind-compose.yml.
	lockFile = kindcompose.LockFile
	// providersGroup holds the registry's plugin commands: providers list.
	providersGroup = "providers"
)

// registryHost is the plugin registry host for kind-compose.yml (path, or
// the one found from the working directory).
func (m Meta) registryHost(path string) (*host.Host, error) {
	_, errw := m.streams()
	return kindcompose.PluginHost(kindcompose.Options{ConfigFile: path, Stderr: errw, Version: Version})
}

// registryCommands are the plugin registry's shared commands (init, update,
// providers list/search/path/mirror, cache prune, dev ...), each reading the
// kind-compose.yml -c names, or the one found from the working directory
// upward (#99).
func registryCommands(meta Meta) map[string]cli.CommandFactory {
	var path string // -c, set by configCommand before the command runs
	cmds := hostcmd.Commands(hostcmd.Options{
		UI:    meta.UI,
		Out:   meta.Out,
		Name:  Name,
		Group: providersGroup,
		Host:  func() (*host.Host, error) { return meta.registryHost(path) },
		// init and update pin the fragments kind-compose.yml uses, after its
		// plugins, so a fragment's requires.plugins are checked against them.
		Fragments: func() ([]host.FragmentUse, error) {
			return kindcompose.FragmentUses(kindcompose.Options{ConfigFile: path, Version: Version})
		},
	})
	for name, factory := range cmds {
		cmds[name] = func() (cli.Command, error) {
			c, err := factory()
			if err != nil {
				return nil, err
			}
			return configCommand{Command: c, path: &path, ui: meta.UI}, nil
		}
	}
	return cmds
}
