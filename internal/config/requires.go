// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/blairham/plugin-registry/address"
	"github.com/blairham/plugin-registry/version"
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
	// Providers maps a provider's address (kind-compose/provider/<name>, or
	// with its namespace) to a version constraint.
	Providers map[string]string `json:"providers,omitempty"`
}

// Trust is one signer policy: plugins in Namespace must be signed by
// Identity (a regular expression) through Issuer.
type Trust struct {
	Namespace string `json:"namespace"`
	Issuer    string `json:"issuer"`
	Identity  string `json:"identity"`
}

// checkPlugins refuses a required address that is not a kind-compose
// provider, a constraint that does not parse, and an incomplete trust entry,
// naming the entry: resolving would refuse them later, further from the typo.
func (f *File) checkPlugins() error {
	req := f.Requires.Providers
	for _, k := range slices.Sorted(maps.Keys(req)) {
		a, err := address.Parse(k, address.Defaults{Namespace: RegistryNamespace})
		if err != nil {
			return fmt.Errorf("requires.providers: %w", err)
		}
		if a.Host != Host || a.Kind != ProviderKind {
			return fmt.Errorf("requires.providers: %s is not a %s provider (want %s/%s/<name>)",
				k, Host, Host, ProviderKind)
		}
		if _, err := version.ParseConstraint(req[k]); err != nil {
			return fmt.Errorf("requires.providers: %s: %w", k, err)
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
