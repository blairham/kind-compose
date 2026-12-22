// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/blairham/plugin-registry/address"
	"github.com/blairham/plugin-registry/version"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

// Fragments (docs/design-fragments.md): service definitions their owners
// publish, which a source plugin renders into compose services. kind-compose
// only reads, checks and pins them; what with:, features, presets and patches
// mean is the source plugin's.
const (
	// SourceKind is the registry's name for a source plugin.
	SourceKind = "source"
	// FragmentKind is the registry's name for a fragment.
	FragmentKind = "fragment"
	// LocalFileName is one engineer's own inputs, features and preset,
	// beside kind-compose.yml and gitignored.
	LocalFileName = "kind-compose.local.yml"
)

// Fragment is one instance under fragments:. Its key, the instance name,
// prefixes every service the fragment produces.
type Fragment struct {
	// With is the fragment's inputs.
	With map[string]any `json:"with,omitempty"`
	// From is the fragment's address: [<registry>/]<namespace>/kind-compose/fragment/<name>.
	From string `json:"from"`
	// Version is a constraint, pinned in kind-compose.lock.
	Version string `json:"version"`
	// Features are the owner's toggles: +name on, -name off.
	Features []string `json:"features,omitempty"`
	// Target and Service, in place of From and Version, make an instance
	// the target provides: the service its provider declares, which fills
	// a fragment's requirement of a capability it provides.
	Target  string `json:"target,omitempty"`
	Service string `json:"service,omitempty"`
}

// Provided reports whether the instance is one a target provides.
func (fr Fragment) Provided() bool { return fr.Target != "" || fr.Service != "" }

// Preset is a named selection of fragments, features and inputs, chosen
// with --preset.
type Preset struct {
	// Features and With are by instance name.
	Features map[string][]string       `json:"features,omitempty"`
	With     map[string]map[string]any `json:"with,omitempty"`
	// Fragments are the instances the preset runs; none means every one.
	Fragments []string `json:"fragments,omitempty"`
}

// Patch is one explicit edit to the rendered model. Exactly one of Set,
// Delete, Append and Remove names the path it edits.
type Patch struct {
	Value  any    `json:"value,omitempty"`
	Set    string `json:"set,omitempty"`
	Delete string `json:"delete,omitempty"`
	Append string `json:"append,omitempty"`
	Remove string `json:"remove,omitempty"`
}

// Local is kind-compose.local.yml: one engineer's inputs, features and
// preset. It never holds patches.
type Local struct {
	Fragments map[string]LocalFragment `json:"fragments,omitempty"`
	Preset    string                   `json:"preset,omitempty"`
	Path      string                   `json:"-"`
}

// LocalFragment is one instance's local inputs and features.
type LocalFragment struct {
	With     map[string]any `json:"with,omitempty"`
	Features []string       `json:"features,omitempty"`
}

// feature is +name or -name.
var feature = regexp.MustCompile(`^[+-][a-z0-9][a-z0-9-]*$`)

// checkFragments refuses fragments: with no source plugin to render them, an
// instance name that cannot prefix a service, an address that is not a
// kind-compose fragment, a constraint that does not parse, and presets,
// patches or a local file naming what is not there.
func (f *File) checkFragments() error {
	if len(f.Fragments) == 0 {
		if len(f.Presets) > 0 || len(f.Patches) > 0 {
			return errors.New("presets: and patches: apply to fragments, and fragments: is empty")
		}
		return nil
	}
	if len(f.Requires.Sources) == 0 {
		return fmt.Errorf(
			"fragments: need a source plugin to render them: add requires.sources: %s/%s/fragments: \"<version range>\"",
			Host,
			SourceKind,
		)
	}
	for _, name := range slices.Sorted(maps.Keys(f.Fragments)) {
		if err := f.checkFragment(name, f.Fragments[name]); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Presets)) {
		if err := f.checkPreset(name, f.Presets[name]); err != nil {
			return err
		}
	}
	for i, p := range f.Patches {
		if err := checkPatch(p); err != nil {
			return fmt.Errorf("patches[%d]: %w", i, err)
		}
	}
	return f.loadLocal()
}

func (f *File) checkFragment(name string, fr Fragment) error {
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("fragments: instance %q: %s", name, strings.Join(errs, "; "))
	}
	if fr.Provided() {
		return f.checkProvided(name, fr)
	}
	if fr.From == "" || fr.Version == "" {
		return fmt.Errorf("fragments.%s: from: and version: are both required", name)
	}
	a, err := address.Parse(fr.From, address.Defaults{Namespace: RegistryNamespace})
	if err != nil {
		return fmt.Errorf("fragments.%s: %w", name, err)
	}
	if a.Host != Host || a.Kind != FragmentKind {
		return fmt.Errorf("fragments.%s: %s is not a %s fragment (want <namespace>/%s/%s/<name>)",
			name, fr.From, Host, Host, FragmentKind)
	}
	if _, err := version.ParseConstraint(fr.Version); err != nil {
		return fmt.Errorf("fragments.%s: %w", name, err)
	}
	return checkFeatures("fragments."+name, fr.Features)
}

// checkProvided refuses an instance a target provides that does not name
// both a provider target and a service, or that also says what only a
// fragment can take.
func (f *File) checkProvided(name string, fr Fragment) error {
	where := "fragments." + name
	if fr.Target == "" || fr.Service == "" {
		return fmt.Errorf("%s: target: and service: are both required", where)
	}
	if fr.From != "" || fr.Version != "" || len(fr.With) > 0 || len(fr.Features) > 0 {
		return fmt.Errorf("%s: an instance a target provides takes no from, version, with or features", where)
	}
	t, ok := f.Targets[fr.Target]
	if !ok {
		return fmt.Errorf("%s: no target named %q (defined: %v)", where, fr.Target, f.TargetNames())
	}
	if t.Provider == "" {
		return fmt.Errorf("%s: target %s has no provider, so it provides no services", where, fr.Target)
	}
	return nil
}

func checkFeatures(where string, fs []string) error {
	for _, ft := range fs {
		if !feature.MatchString(ft) {
			return fmt.Errorf("%s: feature %q: want +<name> or -<name>", where, ft)
		}
	}
	return nil
}

func (f *File) checkPreset(name string, p Preset) error {
	where := "presets." + name
	for _, inst := range p.Fragments {
		if err := f.instance(where, inst); err != nil {
			return err
		}
	}
	for _, inst := range slices.Sorted(maps.Keys(p.Features)) {
		if err := f.instance(where+".features", inst); err != nil {
			return err
		}
		if err := checkFeatures(where+".features."+inst, p.Features[inst]); err != nil {
			return err
		}
	}
	for _, inst := range slices.Sorted(maps.Keys(p.With)) {
		if err := f.instance(where+".with", inst); err != nil {
			return err
		}
	}
	return nil
}

// instance refuses a name fragments: does not define.
func (f *File) instance(where, name string) error {
	if _, ok := f.Fragments[name]; !ok {
		return fmt.Errorf("%s: no fragment instance %q (defined: %s)",
			where, name, strings.Join(slices.Sorted(maps.Keys(f.Fragments)), ", "))
	}
	return nil
}

// opDelete is the one patch operation that takes no value.
const opDelete = "delete"

func checkPatch(p Patch) error {
	var op, path string
	for _, o := range []struct{ op, path string }{
		{"set", p.Set}, {opDelete, p.Delete}, {"append", p.Append}, {"remove", p.Remove},
	} {
		if o.path == "" {
			continue
		}
		if op != "" {
			return fmt.Errorf("one operation per patch, not both %s and %s", op, o.op)
		}
		op, path = o.op, o.path
	}
	switch {
	case op == "":
		return errors.New("want one of set, delete, append or remove, naming a path")
	case op == opDelete && p.Value != nil:
		return fmt.Errorf("%s %s takes no value", op, path)
	case op != opDelete && p.Value == nil:
		return fmt.Errorf("%s %s needs a value", op, path)
	}
	return nil
}

// loadLocal reads kind-compose.local.yml beside kind-compose.yml, if there is
// one. It may name only defined instances and presets, and never patches.
func (f *File) loadLocal() error {
	if f.Path == "" {
		return nil
	}
	path := filepath.Join(f.Dir, LocalFileName)
	b, err := os.ReadFile(path) //nolint:gosec // beside the kind-compose.yml we loaded
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	l := &Local{Path: path}
	if err = yaml.UnmarshalStrict(b, l); err != nil {
		return fmt.Errorf("%s: %w (it holds fragments and a preset; patches belong in kind-compose.yml)", path, err)
	}
	if l.Preset != "" {
		if _, ok := f.Presets[l.Preset]; !ok {
			return fmt.Errorf("%s: preset %q is not one kind-compose.yml defines", path, l.Preset)
		}
	}
	for _, inst := range slices.Sorted(maps.Keys(l.Fragments)) {
		if ierr := f.instance(path, inst); ierr != nil {
			return ierr
		}
		if ferr := checkFeatures(path+": "+inst, l.Fragments[inst].Features); ferr != nil {
			return ferr
		}
	}
	f.Local = l
	return nil
}
