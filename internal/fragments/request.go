// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package fragments is kind-compose's side of the source plugin contract
// (docs/design-fragments.md): the render request built from kind-compose.yml
// and the pinned fragments, the render cache keyed on that request, and the
// check that what comes back says nothing about where it runs.
package fragments

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/blairham/plugin-registry/address"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// Pin is one pinned, verified fragment and where its layer is.
type Pin struct {
	Address string
	Version string
	Digest  string
	// Layer is the path to the fragment's tar.
	Layer string
}

// Services are what the selected target's provider offers fragments
// (ConfigureResponse.provided), by service name. Target is the selected
// target's name; it is empty, and Provided nil, when nothing asked.
type Services struct {
	Provided map[string]*targetv1.ProvidedService
	Target   string
}

// Address is the full address an instance's from: names, as the lock keys
// it.
func Address(fr config.Fragment) (string, error) {
	a, err := address.Parse(fr.From, address.Defaults{Namespace: config.RegistryNamespace})
	if err != nil {
		return "", err
	}
	return a.String(), nil
}

// Request is the render request for f: every pin, f's instances, the preset
// cli or else the local file selects, f's patches, the local file's inputs,
// and cli's --set and --feature. Everything is ordered, so one project and
// one command line always give one request. svc is the selected target's
// services, which an instance a target provides takes its outputs from.
func Request(f *config.File, pins []Pin, cli CLI, svc Services) (*sourcev1.RenderRequest, error) {
	req := &sourcev1.RenderRequest{}
	pinned := map[string]bool{}
	for _, p := range slices.SortedFunc(slices.Values(pins), func(a, b Pin) int {
		return strings.Compare(a.Address, b.Address)
	}) {
		pinned[p.Address] = true
		req.Fragments = append(req.Fragments, &sourcev1.Fragment{
			Address: p.Address, Version: p.Version, Digest: p.Digest, Layer: p.Layer,
		})
	}
	for _, name := range slices.Sorted(maps.Keys(f.Fragments)) {
		in, err := anyInstance(name, f.Fragments[name], pinned, svc)
		if err != nil {
			return nil, err
		}
		req.Instances = append(req.Instances, in)
	}
	for _, p := range f.Patches {
		sp, err := patch(p)
		if err != nil {
			return nil, err
		}
		req.Patches = append(req.Patches, sp)
	}
	name, err := cli.presetName(f)
	if err != nil {
		return nil, err
	}
	if name != "" {
		if req.Preset, err = preset(name, f.Presets[name]); err != nil {
			return nil, err
		}
	}
	if len(cli.Set) > 0 || len(cli.Feature) > 0 {
		if req.Cli, err = cli.layer(f); err != nil {
			return nil, err
		}
	}
	if f.Local != nil {
		if req.Local, err = local(f.Local); err != nil {
			return nil, err
		}
	}
	return req, nil
}

// instance is one fragments: entry, which the lock must pin.
func instance(name string, fr config.Fragment, pinned map[string]bool) (*sourcev1.Instance, error) {
	addr, err := Address(fr)
	if err != nil {
		return nil, fmt.Errorf("fragments.%s: %w", name, err)
	}
	if !pinned[addr] {
		return nil, fmt.Errorf("fragments.%s: %s is not in kind-compose.lock; run kind-compose init", name, addr)
	}
	with, err := jsonOf(fr.With)
	if err != nil {
		return nil, fmt.Errorf("fragments.%s.with: %w", name, err)
	}
	return &sourcev1.Instance{Name: name, Address: addr, WithJson: with, Features: fr.Features}, nil
}

// anyInstance is one fragments: entry, of either kind.
func anyInstance(name string, fr config.Fragment, pinned map[string]bool, svc Services) (*sourcev1.Instance, error) {
	if fr.Provided() {
		return provided(name, fr, svc)
	}
	return instance(name, fr, pinned)
}

// provided is one fragments: entry the target provides: the service the
// selected target's provider declares under that name.
func provided(name string, fr config.Fragment, svc Services) (*sourcev1.Instance, error) {
	if fr.Target != svc.Target {
		return nil, fmt.Errorf("fragments.%s: target %s provides it, and the project runs on target %s",
			name, fr.Target, svc.Target)
	}
	s, ok := svc.Provided[fr.Service]
	if !ok {
		return nil, fmt.Errorf("fragments.%s: target %s provides no service %q (it provides: %s)",
			name, fr.Target, fr.Service, strings.Join(slices.Sorted(maps.Keys(svc.Provided)), ", "))
	}
	p := &sourcev1.Provided{
		Target: fr.Target, Service: fr.Service,
		Capabilities: map[string]*sourcev1.Capability{}, Outputs: s.GetOutputs(),
	}
	for c, guaranteed := range s.GetCapabilities() {
		p.Capabilities[c] = &sourcev1.Capability{Outputs: guaranteed.GetOutputs(), Secrets: guaranteed.GetSecrets()}
	}
	// target.Provider.Provided has checked each is one key in the project's
	// namespace.
	for k, ref := range s.GetSecrets() {
		if p.Secrets == nil {
			p.Secrets = map[string]*sourcev1.SecretKey{}
		}
		p.Secrets[k] = &sourcev1.SecretKey{Secret: ref.GetName(), Key: ref.GetKeys()[0]}
	}
	return &sourcev1.Instance{Name: name, Provided: p}, nil
}

// local is kind-compose.local.yml's inputs and features.
func local(l *config.Local) (*sourcev1.Local, error) {
	out := &sourcev1.Local{Features: map[string]*sourcev1.Features{}, WithJson: map[string][]byte{}}
	for inst, lf := range l.Fragments {
		if len(lf.Features) > 0 {
			out.Features[inst] = &sourcev1.Features{Features: lf.Features}
		}
		if len(lf.With) == 0 {
			continue
		}
		b, err := jsonOf(lf.With)
		if err != nil {
			return nil, fmt.Errorf("%s: %s.with: %w", l.Path, inst, err)
		}
		out.WithJson[inst] = b
	}
	return out, nil
}

func preset(name string, p config.Preset) (*sourcev1.Preset, error) {
	out := &sourcev1.Preset{
		Name: name, Fragments: p.Fragments,
		Features: map[string]*sourcev1.Features{}, WithJson: map[string][]byte{},
	}
	for inst, fs := range p.Features {
		out.Features[inst] = &sourcev1.Features{Features: fs}
	}
	for inst, w := range p.With {
		b, err := jsonOf(w)
		if err != nil {
			return nil, fmt.Errorf("presets.%s.with.%s: %w", name, inst, err)
		}
		out.WithJson[inst] = b
	}
	return out, nil
}

func patch(p config.Patch) (*sourcev1.Patch, error) {
	op, path := "set", p.Set
	switch {
	case p.Delete != "":
		op, path = "delete", p.Delete
	case p.Append != "":
		op, path = "append", p.Append
	case p.Remove != "":
		op, path = "remove", p.Remove
	}
	out := &sourcev1.Patch{Op: op, Path: path}
	if p.Value != nil {
		b, err := json.Marshal(p.Value)
		if err != nil {
			return nil, fmt.Errorf("patch %s %s: %w", op, path, err)
		}
		out.ValueJson = b
	}
	return out, nil
}

// jsonOf is v as JSON, with keys sorted (encoding/json's own order), and
// nothing for an empty map.
func jsonOf(v map[string]any) ([]byte, error) {
	if len(v) == 0 {
		return nil, nil
	}
	return json.Marshal(v)
}
