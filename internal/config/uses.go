// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/blairham/plugin-registry/version"
)

// Stack fragments (github.com/blairham/stack-fragments): kind-compose.yml's
// use: and registries: are stack-fragments' consumer keys, with its meaning.
// kind-compose reads neither: the fragment resolver plugin reads them from
// kind-compose.yml itself, resolves them, pins them in StackLockFile and
// renders each into a stack-spec overlay, which the engine maps onto compose.

// StackLockFile is the stack fragments' lock, beside kind-compose.yml.
const StackLockFile = "stack-fragments.lock"

// DefaultResolverConstraint is the fragment resolver's version range when
// requires.fragmentResolver gives none.
const DefaultResolverConstraint = ">= 0.0.0, < 1.0.0"

// errUseAndFragments refuses the two generations of fragments in one file.
var errUseAndFragments = errors.New(
	"use: and fragments: cannot be combined: move the fragments: instances to use: (fragments: is deprecated)",
)

// UsesFragments reports whether the file uses stack fragments.
func (f *File) UsesFragments() bool { return len(f.Use) > 0 }

// ResolverConstraint is the fragment resolver's version range.
func (r Requires) ResolverConstraint() string {
	if r.FragmentResolver != "" {
		return r.FragmentResolver
	}
	return DefaultResolverConstraint
}

// checkUses refuses use: beside fragments:, registries: without use:, and a
// requires.fragmentResolver that does not parse. What a use says is checked
// by the resolver, which reads it.
func (f *File) checkUses() error {
	if f.Requires.FragmentResolver != "" {
		if _, err := version.ParseConstraint(f.Requires.FragmentResolver); err != nil {
			return fmt.Errorf("requires.fragmentResolver: %w", err)
		}
	}
	switch {
	case len(f.Use) > 0 && len(f.Fragments) > 0:
		return errUseAndFragments
	case len(f.Registries) > 0 && len(f.Use) == 0:
		return errors.New("registries: name where use: sources come from, and use: is empty")
	}
	return nil
}

// rawUses keeps use: and registries: as written, for the resolver.
type (
	rawUses       = []json.RawMessage
	rawRegistries = map[string]json.RawMessage
)
