// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// CLI is one run's fragment flags: --preset, --set and --feature.
type CLI struct {
	// Preset selects presets.<name>, in place of the local file's.
	Preset string
	// Set are <instance>.<input>=<value>; the value is read as YAML, so 3
	// is a number and [a, b] a list.
	Set []string
	// Feature are <instance>:+<name> or <instance>:-<name>.
	Feature []string
}

// Empty reports whether no flag was given.
func (c CLI) Empty() bool { return c.Preset == "" && len(c.Set) == 0 && len(c.Feature) == 0 }

var cliFeature = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*):([+-][a-z0-9][a-z0-9-]*)$`)

// layer checks c against f and returns the request's cli layer. Request
// calls it only when c sets something, so a run without flags sends none.
func (c CLI) layer(f *config.File) (*sourcev1.Cli, error) {
	out := &sourcev1.Cli{Features: map[string]*sourcev1.Features{}, WithJson: map[string][]byte{}}
	with := map[string]map[string]any{}
	for _, s := range c.Set {
		inst, input, value, err := c.parseSet(f, s)
		if err != nil {
			return nil, err
		}
		if with[inst] == nil {
			with[inst] = map[string]any{}
		}
		with[inst][input] = value
	}
	for _, inst := range slices.Sorted(maps.Keys(with)) {
		b, err := json.Marshal(with[inst])
		if err != nil {
			return nil, fmt.Errorf("--set %s: %w", inst, err)
		}
		out.WithJson[inst] = b
	}
	for _, ft := range c.Feature {
		m := cliFeature.FindStringSubmatch(ft)
		if m == nil {
			return nil, fmt.Errorf("--feature %q: want <instance>:+<name> or <instance>:-<name>", ft)
		}
		if _, ok := f.Fragments[m[1]]; !ok {
			return nil, fmt.Errorf("--feature %s: no fragment instance %q", ft, m[1])
		}
		if out.Features[m[1]] == nil {
			out.Features[m[1]] = &sourcev1.Features{}
		}
		out.Features[m[1]].Features = append(out.Features[m[1]].Features, m[2])
	}
	return out, nil
}

func (CLI) parseSet(f *config.File, s string) (inst, input string, value any, err error) {
	key, raw, ok := strings.Cut(s, "=")
	inst, input, dotted := strings.Cut(key, ".")
	if !ok || !dotted || inst == "" || input == "" {
		return "", "", nil, fmt.Errorf("--set %q: want <instance>.<input>=<value>", s)
	}
	if _, defined := f.Fragments[inst]; !defined {
		return "", "", nil, fmt.Errorf("--set %s: no fragment instance %q", s, inst)
	}
	if err = yaml.Unmarshal([]byte(raw), &value); err != nil {
		return "", "", nil, fmt.Errorf("--set %s: %w", s, err)
	}
	return inst, input, value, nil
}

// presetName is the preset a run selects: --preset, else the local file's.
func (c CLI) presetName(f *config.File) (string, error) {
	if c.Preset == "" {
		if f.Local != nil {
			return f.Local.Preset, nil
		}
		return "", nil
	}
	if _, ok := f.Presets[c.Preset]; !ok {
		return "", fmt.Errorf("--preset %s: no such preset (defined: %s)",
			c.Preset, strings.Join(slices.Sorted(maps.Keys(f.Presets)), ", "))
	}
	return c.Preset, nil
}
