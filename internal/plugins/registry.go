// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package plugins is kind-compose as a plugin registry host
// (github.com/blairham/plugin-registry): the plugins kind-compose.yml
// requires are resolved, signature-verified and pinned in kind-compose.lock
// on first use, then run from the store every plugin-registry host shares,
// $XDG_DATA_HOME/plugin-registry/plugins.
package plugins

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/blairham/plugin-registry/family"
	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/stack-fragments/resolver"

	"github.com/blairham/kind-compose/internal/config"
	kcplugin "github.com/blairham/kind-compose/pkg/plugin"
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
// found from the working directory), as kind-compose version is. With no
// file it requires nothing, but dev overrides still apply. The lock sits
// beside the file, or in the working directory when there is none.
func Host(path, version string, stderr io.Writer) (*host.Host, error) {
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
		Version:   version,
		Namespace: config.RegistryNamespace,
		LockPath:  filepath.Join(f.Dir, LockFile),
		Stderr:    stderr,
		// A provider is resolved only for plugin exec, which runs its own
		// command line: nothing speaks a protocol to it, so it has no family.
		Protocols: map[string]int{config.ProviderKind: providerProtocol},
		Families:  []family.Family{kcplugin.SourceFamily},
		Requires:  f.Requires.All(),
		Mirrors:   f.Mirrors,
	}
	if f.UsesFragments() {
		// use: resolves through stack-fragments' resolver plugin, pinned in
		// kind-compose.lock like every other plugin.
		h.Families = append(h.Families, resolver.Family)
		h.Requires = maps.Clone(h.Requires)
		if h.Requires == nil {
			h.Requires = map[string]string{}
		}
		h.Requires[resolver.Address] = f.Requires.ResolverConstraint()
	}
	for _, t := range f.Trust {
		h.Trust = append(h.Trust, host.Trust{
			Namespace: t.Namespace, Issuer: t.Issuer, Identity: t.Identity, FragmentIdentity: t.FragmentIdentity,
		})
	}
	if err := h.LoadDev(); err != nil {
		return nil, err
	}
	return h, nil
}

// FragmentUses are the fragment instances kind-compose.yml (path, or the one
// found from the working directory) uses, as the registry host takes them.
func FragmentUses(path string) ([]host.FragmentUse, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	f, err := config.Load(path, wd)
	if err != nil {
		return nil, err
	}
	uses := make([]host.FragmentUse, 0, len(f.Fragments))
	for _, name := range slices.Sorted(maps.Keys(f.Fragments)) {
		fr := f.Fragments[name]
		if fr.Provided() {
			continue // the target provides it: there is nothing to pin
		}
		uses = append(uses, host.FragmentUse{Name: name, From: fr.From, Version: fr.Version})
	}
	return uses, nil
}
