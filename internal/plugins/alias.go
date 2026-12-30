// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"slices"

	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/stack-spec/backends"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
)

// usedAliases are the alias plugins (clusters.AliasPlugins) a project
// names, by full address with their ranges: the kind-aws provider and the
// eks add-on when kind-compose.yml has a provider: kind-aws target or a
// backends file a kind-aws cluster. They are required up front, so init
// pins them; one the flags or a record name is required on first use
// instead (resolveAlias).
func usedAliases(f *config.File, files ...*backends.File) map[string]string {
	uses := false
	for _, t := range f.Targets {
		uses = uses || t.Provider == clusters.KindAWS
	}
	for _, bf := range files {
		if bf == nil {
			continue
		}
		uses = uses || bf.Defaults.Cluster.Provider == clusters.KindAWS
		for _, b := range bf.Backends {
			uses = uses || b.Cluster.Provider == clusters.KindAWS
		}
	}
	out := map[string]string{}
	if uses {
		for _, a := range clusters.AliasPlugins {
			out[a.Address] = a.Constraint
		}
	}
	return out
}

// resolveAlias is the address to fetch for addr, a short address the
// runtime asks for that qualify kept: an alias's full address, required
// now with its range when nothing required it, or addr itself when it is
// no alias, or is required or overridden as it is. An alias from a
// namespace kind-compose does not trust is refused before anything is
// fetched.
func resolveAlias(h *host.Host, addr string) (string, error) {
	alias, ok := clusters.AliasPlugins[addr]
	if !ok {
		return addr, nil
	}
	a, err := h.Parse(addr)
	if err != nil {
		return "", err
	}
	if matches(h, h.Requires, a) || matches(h, h.DevOverrides, a) {
		return addr, nil
	}
	full, err := h.Parse(alias.Address)
	if err != nil {
		return "", err
	}
	if matches(h, h.DevOverrides, full) {
		return alias.Address, nil
	}
	if !slices.ContainsFunc(h.Trust, func(t host.Trust) bool { return t.Namespace == full.Namespace }) {
		path, _ := config.UserConfigPath() //nolint:errcheck // no config directory: the error names kind-compose.yml alone
		return "", &UntrustedError{Address: full, UserConfig: path}
	}
	if !matches(h, h.Requires, full) {
		if err := require(h, map[string]string{alias.Address: alias.Constraint}); err != nil {
			return "", err
		}
	}
	return alias.Address, nil
}
