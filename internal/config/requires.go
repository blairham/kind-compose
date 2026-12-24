// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/blairham/plugin-registry/address"
	"github.com/blairham/plugin-registry/version"
	"k8s.io/apimachinery/pkg/api/resource"
)

// Plugin addresses: kind-compose's plugins are published as
// [<registry>/]<namespace>/kind-compose/<kind>/<name>.
const (
	// Host is kind-compose's name in a plugin address.
	Host = "kind-compose"
	// RegistryNamespace completes a short address: kind-compose/provider/kind-aws.
	RegistryNamespace = "blairham"
	// ProviderKind is the registry's name for a target provider plugin.
	ProviderKind = "provider"
)

// Requires is kind-compose.yml's requires: block.
type Requires struct {
	// KindCompose is a version constraint on kind-compose itself, checked
	// before the rest of the file is decoded (CheckKindCompose).
	KindCompose string `json:"kindCompose,omitempty"`
	// Providers maps a provider's address (kind-compose/provider/<name>, or
	// with its namespace) to a version constraint.
	Providers map[string]string `json:"providers,omitempty"`
	// Sources maps a source plugin's address (kind-compose/source/<name>),
	// which renders fragments, to a version constraint.
	Sources map[string]string `json:"sources,omitempty"`
}

// All is every required plugin, providers and sources, as the registry host
// takes them.
func (r Requires) All() map[string]string {
	if len(r.Sources) == 0 {
		return r.Providers
	}
	all := maps.Clone(r.Providers)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, r.Sources)
	return all
}

// Trust is one signer policy: plugins in Namespace must be signed by
// Identity (a regular expression) through Issuer.
type Trust struct {
	Namespace string `json:"namespace"`
	Issuer    string `json:"issuer"`
	Identity  string `json:"identity"`
	// FragmentIdentity is matched instead of Identity for a fragment, which
	// may also be signed by publish-fragment.yml at its own <name>/v<version>
	// tag; empty holds fragments to Identity.
	FragmentIdentity string `json:"fragmentIdentity,omitempty"`
}

// checkPlugins refuses a required address that is not a kind-compose
// provider, a constraint that does not parse, and an incomplete trust entry,
// naming the entry: resolving would refuse them later, further from the typo.
func (f *File) checkPlugins() error {
	for _, g := range []struct {
		req       map[string]string
		key, kind string
		what      string
	}{
		{f.Requires.Providers, "providers", ProviderKind, "provider"},
		{f.Requires.Sources, "sources", SourceKind, "source plugin"},
	} {
		for _, k := range slices.Sorted(maps.Keys(g.req)) {
			a, err := address.Parse(k, address.Defaults{Namespace: RegistryNamespace})
			if err != nil {
				return fmt.Errorf("requires.%s: %w", g.key, err)
			}
			if a.Host != Host || a.Kind != g.kind {
				return fmt.Errorf("requires.%s: %s is not a %s %s (want %s/%s/<name>)",
					g.key, k, Host, g.what, Host, g.kind)
			}
			if _, err := version.ParseConstraint(g.req[k]); err != nil {
				return fmt.Errorf("requires.%s: %s: %w", g.key, k, err)
			}
		}
	}
	for i, t := range f.Trust {
		if t.Namespace == "" || t.Issuer == "" || t.Identity == "" {
			return fmt.Errorf("trust entry %d: %w", i+1, errIncompleteTrust)
		}
	}
	return nil
}

var errIncompleteTrust = errors.New("namespace, issuer and identity are all required")

// normalizeProvider checks a provider: target. The provider decides the
// cluster, so kind: and context: beside it are errors; kind-compose's own
// keys (namespace, registry, volumeSize, storageClass, publish) keep their
// meanings for its half.
func (f *File) normalizeProvider(name string, t Target) (Target, error) {
	switch {
	case t.Kind != nil || t.Context != "" || t.Kubeconfig != "":
		return t, fmt.Errorf("target %q: a provider decides the cluster, so kind, context and kubeconfig cannot be set", name)
	case t.ProviderConfig == "":
		return t, fmt.Errorf("target %q: provider %s needs config: <the provider's file>", name, t.Provider)
	case t.Isolation != "" && t.Isolation != IsolationNamespace && t.Isolation != IsolationVCluster:
		return t, fmt.Errorf(
			"target %q: isolation %q: want %s or %s",
			name,
			t.Isolation,
			IsolationNamespace,
			IsolationVCluster,
		)
	}
	addr := Host + "/" + ProviderKind + "/" + t.Provider
	if _, err := address.Parse(addr, address.Defaults{Namespace: RegistryNamespace}); err != nil {
		return t, fmt.Errorf("target %q: provider %q: %w", name, t.Provider, err)
	}
	if !f.requires(addr) {
		return t, fmt.Errorf("target %q: provider %s is not in requires.providers: add %s: \"<version range>\"",
			name, t.Provider, addr)
	}
	if !filepath.IsAbs(t.ProviderConfig) {
		t.ProviderConfig = filepath.Join(f.Dir, t.ProviderConfig)
	}
	// Not defaulted here: on a kind handle, a volumeSize that was set (or a
	// storageClass) is what makes volumes claims (#109); either handle
	// defaults it where it makes them.
	if _, err := resource.ParseQuantity(t.VolumeSize); t.VolumeSize != "" && err != nil {
		return t, fmt.Errorf("target %q: volumeSize %q is not a quantity such as 1Gi", name, t.VolumeSize)
	}
	t.Registry = strings.TrimSuffix(t.Registry, "/")
	return t, checkPublish(name, t.Publish)
}

// requires reports whether requires.providers names addr, short or full.
func (f *File) requires(addr string) bool {
	want, err := address.Parse(addr, address.Defaults{Namespace: RegistryNamespace})
	if err != nil {
		return false
	}
	for k := range f.Requires.Providers {
		if a, err := address.Parse(
			k,
			address.Defaults{Namespace: RegistryNamespace},
		); err == nil &&
			a.String() == want.String() {
			return true
		}
	}
	return false
}
