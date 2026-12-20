// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/target"
)

// modelRecordFile holds, for a project that uses fragments, the names every
// up has used. A fragment's names come from a render, and an update between
// up and down can change the render, so down acts on what up recorded as
// well as on what the current model says (docs/design-fragments.md,
// Lifecycle).
const modelRecordFile = "fragments-model.json"

// modelRecord is what down needs from an earlier model: the volumes down -v
// removes and the images down --rmi removes, by --rmi mode.
type modelRecord struct {
	Images  map[string][]string `json:"images,omitempty"`
	Volumes []string            `json:"volumes,omitempty"`
}

func (e *Engine) recordPath() (string, error) {
	base, err := target.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, compose.DNSName(e.Project.Name), modelRecordFile), nil
}

// usesFragments reports whether the project's model is partly rendered.
func (e *Engine) usesFragments() bool { return e.File != nil && len(e.File.Fragments) > 0 }

// readRecord returns the record, empty when there is none or the project
// uses no fragments.
func (e *Engine) readRecord() (modelRecord, error) {
	var r modelRecord
	if !e.usesFragments() {
		return r, nil
	}
	p, err := e.recordPath()
	if err != nil {
		return r, err
	}
	b, err := os.ReadFile(p) //nolint:gosec // our own state file
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}

// recordModel adds the current model's names to the record. Names an earlier
// up recorded stay: what that up created may still be there.
func (e *Engine) recordModel() error {
	if !e.usesFragments() || e.DryRun {
		return nil
	}
	r, err := e.readRecord()
	if err != nil {
		return err
	}
	r.Volumes = union(r.Volumes, e.volumeNames())
	if r.Images == nil {
		r.Images = map[string][]string{}
	}
	for _, mode := range []string{"all", "local"} {
		r.Images[mode] = union(r.Images[mode], e.currentImages(mode))
	}
	p, err := e.recordPath()
	if err != nil {
		return err
	}
	if merr := os.MkdirAll(filepath.Dir(p), 0o750); merr != nil {
		return merr
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if werr := os.WriteFile(tmp, b, 0o600); werr != nil {
		return werr
	}
	return os.Rename(tmp, p)
}

// forgetModel removes the record, once down -v has removed what it named.
func (e *Engine) forgetModel() error {
	if !e.usesFragments() || e.DryRun {
		return nil
	}
	p, err := e.recordPath()
	if err != nil {
		return err
	}
	if err = os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// union is a and b, sorted, without repeats.
func union(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}
