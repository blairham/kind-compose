// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/engine"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// ErrNoFragments means kind-compose.yml uses no fragments.
var ErrNoFragments = errors.New("kind-compose.yml uses no fragments")

// FragmentInstance is one instance under kind-compose.yml's fragments:.
type FragmentInstance struct {
	// Name is the instance's key in fragments:.
	Name string
	// Fragment is the fragment's registry address; empty when the target
	// provides the instance.
	Fragment string
	// Version is the version kind-compose.lock pins; empty when the lock
	// pins none.
	Version string
	// Target and Service name the target's service the instance is, when
	// the target provides it.
	Target, Service string
	// Features are the features kind-compose.yml and kind-compose.local.yml
	// turn on (+name) or off (-name), in that order.
	Features []string
}

// Provided reports whether the target provides the instance.
func (f FragmentInstance) Provided() bool { return f.Target != "" }

// fragmentsFile is kind-compose.yml, refused when it uses no fragments.
func (o Options) fragmentsFile() (*config.File, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	config.BuildVersion = o.version()
	f, err := config.Load(o.ConfigFile, wd)
	if err != nil {
		return nil, err
	}
	if len(f.Fragments) == 0 {
		return nil, ErrNoFragments
	}
	return f, nil
}

// Fragments are kind-compose.yml's fragment instances, sorted by name, with
// the versions kind-compose.lock pins.
func Fragments(o Options) ([]FragmentInstance, error) {
	f, err := o.fragmentsFile()
	if err != nil {
		return nil, err
	}
	h, err := o.pluginHost()
	if err != nil {
		return nil, err
	}
	l, err := h.Lock()
	if err != nil {
		return nil, fmt.Errorf("fragments need kind-compose.lock; run kind-compose init: %w", err)
	}
	out := make([]FragmentInstance, 0, len(f.Fragments))
	for _, name := range slices.Sorted(maps.Keys(f.Fragments)) {
		fr := f.Fragments[name]
		if fr.Provided() {
			out = append(out, FragmentInstance{Name: name, Target: fr.Target, Service: fr.Service})
			continue
		}
		addr, aerr := fragments.Address(fr)
		if aerr != nil {
			return nil, fmt.Errorf("fragments.%s: %w", name, aerr)
		}
		inst := FragmentInstance{Name: name, Fragment: addr, Features: slices.Clone(fr.Features)}
		if e, ok := l.Fragments[addr]; ok {
			inst.Version = e.Version
		}
		if f.Local != nil {
			inst.Features = append(inst.Features, f.Local.Fragments[name].Features...)
		}
		out = append(out, inst)
	}
	return out, nil
}

// InspectFragment asks the source plugin what a fragment takes and gives,
// at the version kind-compose.lock pins. name is an instance from
// fragments:, or any fragment address the lock pins.
func InspectFragment(ctx context.Context, o Options, name string) (*sourcev1.InspectResponse, error) {
	f, err := o.fragmentsFile()
	if err != nil {
		return nil, err
	}
	addr := name
	if fr, isInstance := f.Fragments[name]; isInstance {
		if fr.Provided() {
			return nil, fmt.Errorf("%s is target %s's service %s, not a fragment: kind-compose describe shows it",
				name, fr.Target, fr.Service)
		}
		if addr, err = fragments.Address(fr); err != nil {
			return nil, err
		}
	}
	return o.sources().Inspect(ctx, f, addr)
}

// FragmentRender is the model kind-compose.yml's fragments render to, as up
// would render it.
type FragmentRender struct {
	// Model is the rendered compose model.
	Model []byte
	// Provenance is every layer that set each value, lowest first.
	Provenance []*sourcev1.Provenance
}

// ErrPresetSelected means a render was asked to use no preset while
// kind-compose.local.yml selects one.
var ErrPresetSelected = errors.New("kind-compose.local.yml selects a preset")

// RenderFragments renders kind-compose.yml's fragments as up would, with
// o.Fragments. noPreset renders with no preset at all, and is refused
// when kind-compose.local.yml selects one.
func RenderFragments(ctx context.Context, o Options, noPreset bool) (*FragmentRender, error) {
	f, err := o.fragmentsFile()
	if err != nil {
		return nil, err
	}
	if noPreset && f.Local != nil && f.Local.Preset != "" {
		return nil, fmt.Errorf("%w: none means no preset, and %s selects %s",
			ErrPresetSelected, config.LocalFileName, f.Local.Preset)
	}
	svc, err := engine.TargetServices(ctx, o.engine())
	if err != nil {
		return nil, err
	}
	res, err := o.sources().RenderFragments(ctx, f, o.Fragments.internal(), svc)
	if err != nil {
		return nil, err
	}
	model, err := os.ReadFile(res.Path)
	if err != nil {
		return nil, err
	}
	return &FragmentRender{Model: model, Provenance: res.Provenance}, nil
}
