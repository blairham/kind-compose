// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/blairham/plugin-registry/address"
	"github.com/blairham/plugin-registry/host"

	"github.com/blairham/kind-compose/internal/config"
)

// TrustDocs is where the trust: entries are documented.
const TrustDocs = "https://github.com/blairham/kind-compose/blob/main/docs/reference/kind-compose-yml.md#trusted-namespaces"

// LocalcloudNamespace is localcloud-io's namespace, which kind-compose
// trusts by default: the kind-aws provider and the eks add-on are its.
const LocalcloudNamespace = "localcloud-io"

// BuiltinTrust is the namespaces kind-compose trusts by default, sorted:
//
//   - blairham: its repositories' publish-plugin.yml at a tag for plugins,
//     and its plugin-registry repository's index.yml on main for its index;
//   - localcloud-io: its repositories' publish-plugin.yml at a tag for
//     plugins, and localcloud-io/localcloud's index.yml on main for its
//     index, which no plugin-registry repository builds.
//
// An entry for either in the user's config file or kind-compose.yml
// replaces it.
func BuiltinTrust() []config.Trust {
	t := host.DefaultTrust(config.RegistryNamespace)
	return []config.Trust{
		{
			Namespace:        t.Namespace,
			Issuer:           t.Issuer,
			Identity:         t.Identity,
			FragmentIdentity: t.FragmentIdentity,
			IndexIdentity:    host.IndexTrust(config.RegistryNamespace).Identity,
		},
		{
			Namespace: LocalcloudNamespace,
			Issuer:    "https://token.actions.githubusercontent.com",
			Identity:  `^https://github\.com/localcloud-io/[^/]+/\.github/workflows/publish-plugin\.yml@refs/tags/`,
			Index:     "ghcr.io/localcloud-io/registry-index:latest",
			IndexIdentity: `^https://github\.com/localcloud-io/localcloud/\.github/workflows/index\.yml` +
				`@refs/heads/main$`,
		},
	}
}

// Trusted is the namespaces kind-compose trusts: the built-in ones, then
// the user's config file's entries, then kind-compose.yml's, each replacing
// a lower layer's entry for the same namespace. It is sorted by namespace,
// and every entry's index identity is filled in.
func Trusted(layers ...[]config.Trust) []config.Trust {
	byNS := map[string]config.Trust{}
	for _, t := range BuiltinTrust() {
		byNS[t.Namespace] = t
	}
	for _, layer := range layers {
		for _, t := range layer {
			if t.IndexIdentity == "" {
				t.IndexIdentity = host.IndexTrust(t.Namespace).Identity
			}
			byNS[t.Namespace] = t
		}
	}
	out := slices.Collect(maps.Values(byNS))
	slices.SortFunc(out, func(a, b config.Trust) int { return cmp.Compare(a.Namespace, b.Namespace) })
	return out
}

// applyTrust sets h's plugin and index trust to trusted's: a namespace not
// in it has nothing trusted, for its plugins and for its index.
func applyTrust(h *host.Host, trusted []config.Trust) {
	h.Trust, h.IndexTrust = nil, nil
	for _, t := range trusted {
		h.Trust = append(h.Trust, host.Trust{
			Namespace: t.Namespace, Issuer: t.Issuer, Identity: t.Identity, FragmentIdentity: t.FragmentIdentity,
		})
		h.IndexTrust = append(h.IndexTrust, host.Trust{
			Namespace: t.Namespace, Issuer: t.Issuer, Identity: t.IndexIdentity,
		})
	}
}

// UntrustedError reports a required plugin whose namespace kind-compose does
// not trust.
type UntrustedError struct {
	// Address is the plugin, in full.
	Address address.Address
	// UserConfig is the user's config file, where the namespace may be
	// trusted for every project; empty when there is no config directory.
	UserConfig string
}

func (e *UntrustedError) Error() string {
	where := "kind-compose.yml's trust:"
	if e.UserConfig != "" {
		where += " or to trust: in " + e.UserConfig
	}
	return fmt.Sprintf("plugin %s: namespace %q is not trusted: add an entry for it (namespace, issuer, identity, "+
		"and its index's indexIdentity) to %s; see %s", e.Address, e.Address.Namespace, where, TrustDocs)
}

// checkTrusted refuses a required plugin whose namespace is not trusted,
// before anything is fetched from it. A dev override is a local build that
// is never verified, so it needs no trust.
func checkTrusted(h *host.Host, trusted []config.Trust, userConfig string) error {
	for _, k := range slices.Sorted(maps.Keys(h.Requires)) {
		a, err := h.Parse(k)
		if err != nil {
			return fmt.Errorf("plugin %s: %w", k, err)
		}
		if !matches(h, h.DevOverrides, a) &&
			!slices.ContainsFunc(trusted, func(t config.Trust) bool { return t.Namespace == a.Namespace }) {
			return &UntrustedError{Address: a, UserConfig: userConfig}
		}
	}
	return nil
}

// qualify is the required address a plugin the runtime asks for by its
// short address names. The cluster-providers runtime launches an add-on,
// provider or engine as <type>/<name>, which the host completes with the
// default namespace, so a plugin required from another namespace
// (localcloud-io/cluster/addon/<name>, from a backends file's plugins:)
// would never be found. A short address that is itself required or
// overridden is kept, as is one no other namespace's requirement matches;
// two that do are an error.
func qualify(h *host.Host, addr string) (string, error) {
	a, err := h.Parse(addr)
	if err != nil {
		return "", err
	}
	if matches(h, h.Requires, a) || matches(h, h.DevOverrides, a) {
		return addr, nil
	}
	var found []string
	for _, k := range slices.Sorted(maps.Keys(h.Requires)) {
		b, perr := h.Parse(k)
		if perr == nil && b.Registry == a.Registry && b.Host == a.Host && b.Kind == a.Kind && b.Name == a.Name {
			found = append(found, k)
		}
	}
	switch len(found) {
	case 0:
		return addr, nil
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("plugin %s: required from more than one namespace (%s): require only one",
		addr, strings.Join(found, ", "))
}

// matches reports whether a key of m parses as a.
func matches(h *host.Host, m map[string]string, a address.Address) bool {
	for k := range m {
		if b, err := h.Parse(k); err == nil && b == a {
			return true
		}
	}
	return false
}
