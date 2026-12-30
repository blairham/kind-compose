// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package plugins is kind-compose as a plugin registry host
// (github.com/blairham/plugin-registry): the plugins kind-compose.yml
// requires are resolved, signature-verified and pinned in kind-compose.lock
// on first use, then run from the store every plugin-registry host shares,
// $XDG_DATA_HOME/plugin-registry/plugins.
package plugins

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	cpplugin "github.com/blairham/cluster-providers/plugin"
	"github.com/blairham/plugin-registry/family"
	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/stack-fragments/resolver"
	engineplugin "github.com/blairham/stack-spec/plugin"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
)

const (
	// LockFile is the lock's name, beside kind-compose.yml.
	LockFile = "kind-compose.lock"
	// providerProtocol is the provider plugins' protocol version. kind-compose
	// no longer runs a provider plugin as a target; it resolves one only for
	// plugin exec, which runs the plugin's own command line.
	providerProtocol = 1
)

// ProviderAddress is the registry address of the provider a name names.
func ProviderAddress(name string) string {
	return config.Host + "/" + config.ProviderKind + "/" + name
}

// Host is the plugin registry host for kind-compose.yml (path, or the one
// found from dir, the project directory, else the working directory), as
// kind-compose version is. With no file it requires nothing, but dev
// overrides still apply. The lock sits beside the file, or in that
// directory when there is none.
func Host(path, dir, version string, stderr io.Writer) (*host.Host, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		dir = wd
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	f, err := config.Load(path, dir)
	if err != nil {
		return nil, err
	}
	h := &host.Host{
		Name:      config.Host,
		Version:   version,
		Namespace: config.RegistryNamespace,
		LockPath:  filepath.Join(f.Dir, LockFile),
		Stderr:    stderr,
		// A kind-compose provider is resolved only for plugin exec, which
		// runs its own command line: nothing speaks a protocol to it, so it
		// has no family.
		Protocols: map[string]int{config.ProviderKind: providerProtocol},
		// The cluster-providers runtime launches cluster providers,
		// add-ons and stack engines.
		Families: []family.Family{cpplugin.ProviderFamily(), cpplugin.AddonFamily(), engineplugin.Family()},
		Requires: map[string]string{},
		Mirrors:  f.Mirrors,
	}
	if f.UsesFragments() {
		// use: resolves through stack-fragments' resolver plugin, pinned in
		// kind-compose.lock like every other plugin.
		h.Families = append(h.Families, resolver.Family)
		h.Requires[resolver.Address] = f.Requires.ResolverConstraint()
	}
	project, user, err := clusters.Files(context.Background(), f.Dir)
	if err != nil {
		return nil, err
	}
	// The default plugins first, with the aliases the project names, then
	// the backends files' plugins:, then kind-compose.yml's
	// requires.providers: a later one replaces an earlier one for the same
	// plugin, however its address is spelled.
	for _, layer := range []map[string]string{
		clusters.DefaultPlugins, usedAliases(f, project, user), clusters.FilePlugins(project, user), f.Requires.Providers,
	} {
		if err := require(h, layer); err != nil {
			return nil, err
		}
	}
	uc, err := config.LoadUser()
	if err != nil {
		return nil, err
	}
	trusted := Trusted(uc.Trust, f.Trust)
	applyTrust(h, trusted)
	if err := h.LoadDev(); err != nil {
		return nil, err
	}
	if err := checkTrusted(h, trusted, uc.Path); err != nil {
		return nil, err
	}
	return h, nil
}

// require adds layer's constraints to h's requires, each replacing any
// entry that names the same plugin by another spelling (short or full).
func require(h *host.Host, layer map[string]string) error {
	for _, k := range slices.Sorted(maps.Keys(layer)) {
		a, err := h.Parse(k)
		if err != nil {
			return fmt.Errorf("plugin %s: %w", k, err)
		}
		for have := range h.Requires {
			if b, perr := h.Parse(have); perr == nil && b == a {
				delete(h.Requires, have)
			}
		}
		h.Requires[k] = layer[k]
	}
	return nil
}

// Source finds the plugins the cluster-providers runtime launches (its
// runtime.Source): the host is built on first use, so a command that
// launches no plugin never reads the lock.
type Source struct {
	Host func() (*host.Host, error)
	h    *host.Host
	mu   sync.Mutex
}

// Plugin returns the binary for address, pinning it in kind-compose.lock
// first unless the lock is frozen. A short address finds a plugin required
// from another namespace (qualify), or the alias kind-compose has for it
// (resolveAlias): cluster/provider/kind-aws is localcloud-io's.
func (s *Source) Plugin(ctx context.Context, address string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.h == nil {
		h, err := s.Host()
		if err != nil {
			return "", err
		}
		s.h = h
	}
	full, err := qualify(s.h, address)
	if err != nil {
		return "", err
	}
	if full == address {
		if full, err = resolveAlias(s.h, address); err != nil {
			return "", err
		}
	}
	return s.h.Plugin(ctx, full)
}
