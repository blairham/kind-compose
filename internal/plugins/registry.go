// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package plugins is kind-compose as a plugin registry host
// (github.com/blairham/plugin-registry): the plugins kind-compose.yml
// requires are resolved, signature-verified and pinned in kind-compose.lock
// on first use, then run from kind-compose's plugin directory,
// $XDG_DATA_HOME/kind-compose/plugins/registry.
package plugins

import (
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/blairham/plugin-registry/digest"
	"github.com/blairham/plugin-registry/host"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/target"
	kcplugin "github.com/blairham/kind-compose/pkg/plugin"
)

const (
	// LockFile is the lock's name, beside kind-compose.yml.
	LockFile = "kind-compose.lock"
	// providerProtocol is the target provider contract's protocol version
	// (docs/design-target-providers.md). The host accepts it and the one
	// before it.
	providerProtocol = kcplugin.ProtocolVersion
	// sourceProtocol is the source plugin contract's protocol version
	// (docs/design-fragments.md).
	sourceProtocol = 1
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
		Protocols: map[string]int{config.ProviderKind: providerProtocol, config.SourceKind: sourceProtocol},
		Requires:  f.Requires.All(),
		Mirrors:   f.Mirrors,
	}
	// down -v runs the binary up recorded, so cache prune keeps it.
	h.InUse = func() ([]digest.Digest, error) {
		recorded, err := target.RecordedProviders()
		out := make([]digest.Digest, 0, len(recorded))
		for _, d := range recorded {
			out = append(out, digest.Digest(d))
		}
		return out, err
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

// Providers resolves provider: targets' plugins through the plugin
// registry host, on first use, for the kind-compose.yml the run loaded.
type Providers struct {
	Host   func() (*host.Host, error)
	cached *host.Host
}

func (r *Providers) get() (*host.Host, error) {
	if r.cached != nil {
		return r.cached, nil
	}
	h, err := r.Host()
	if err != nil {
		return nil, err
	}
	r.cached = h
	return h, nil
}

// Provider implements target.Providers.
func (r *Providers) Provider(ctx context.Context, name string) (target.ProviderBinary, error) {
	h, err := r.get()
	if err != nil {
		return target.ProviderBinary{}, err
	}
	addr := ProviderAddress(name)
	path, err := h.Plugin(ctx, addr)
	if err != nil {
		return target.ProviderBinary{}, err
	}
	a, err := h.Parse(addr)
	if err != nil {
		return target.ProviderBinary{}, err
	}
	ver := "dev" // a dev override is in no lock
	if l, lerr := h.Lock(); lerr == nil {
		if e, ok := l.Plugins[a.String()]; ok {
			ver = e.Version
		}
	}
	d, err := target.FileDigest(path)
	if err != nil {
		return target.ProviderBinary{}, err
	}
	return target.ProviderBinary{Address: a.String(), Version: ver, Path: path, Digest: d}, nil
}

// Env implements target.Providers.
func (r *Providers) Env() []string {
	if h, err := r.get(); err == nil {
		return h.PluginEnv()
	}
	return nil
}
