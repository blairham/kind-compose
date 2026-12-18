// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"os"
	"path/filepath"

	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/plugin-registry/hostcmd"
	"github.com/hashicorp/cli"

	"github.com/blairham/kind-compose/internal/config"
)

// kind-compose is a plugin registry host (github.com/blairham/plugin-registry):
// the plugins kind-compose.yml requires are resolved, signature-verified and
// pinned in kind-compose.lock on first use, then run from kind-compose's
// plugin directory, $XDG_DATA_HOME/kind-compose/plugins/registry.
const (
	// lockFile is the lock's name, beside kind-compose.yml.
	lockFile = "kind-compose.lock"
	// providersGroup holds the registry's plugin commands: providers list.
	providersGroup = "providers"
	// providerProtocol is the target provider contract's protocol version
	// (docs/design-target-providers.md). The host accepts it and the one
	// before it.
	providerProtocol = 1
)

// providerAddress is the registry address of the provider a name names.
func providerAddress(name string) string {
	return config.Host + "/" + config.ProviderKind + "/" + name
}

// registryHost is the plugin registry host for kind-compose.yml (path, or
// the one found from the working directory). With no file it requires
// nothing, but dev overrides still apply. The lock sits beside the file, or
// in the working directory when there is none.
func (m Meta) registryHost(path string) (*host.Host, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	f, err := config.Load(path, wd)
	if err != nil {
		return nil, err
	}
	h := &host.Host{
		Name:      config.Host,
		Version:   Version,
		Namespace: config.RegistryNamespace,
		LockPath:  filepath.Join(f.Dir, lockFile),
		Stderr:    m.Err,
		Protocols: map[string]int{config.ProviderKind: providerProtocol},
		Requires:  f.Requires.Providers,
		Mirrors:   f.Mirrors,
	}
	for _, t := range f.Trust {
		h.Trust = append(h.Trust, host.Trust{Namespace: t.Namespace, Issuer: t.Issuer, Identity: t.Identity})
	}
	if err := h.LoadDev(); err != nil {
		return nil, err
	}
	return h, nil
}

// registryCommands are the plugin registry's shared commands (init, update,
// providers list/search/path/mirror, cache prune, dev ...), each reading
// kind-compose.yml from the working directory upward.
func registryCommands(meta Meta) map[string]cli.CommandFactory {
	return hostcmd.Commands(hostcmd.Options{
		UI:    meta.UI,
		Out:   meta.Out,
		Name:  Name,
		Group: providersGroup,
		Host:  func() (*host.Host, error) { return meta.registryHost("") },
	})
}
