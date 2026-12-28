// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each removed key is refused by name, pointing at use: and its docs, and
// never decoded as an unknown key or ignored.
func TestRemovedKeysAreRefused(t *testing.T) {
	for _, tc := range []struct{ name, file, want string }{
		{
			"fragments",
			"fragments:\n  db:\n    from: kind-compose/fragment/postgres\n    version: ^0.1\n",
			"fragments: was removed with the source plugin kind: move each instance to use: (stack fragments)",
		},
		{"an empty fragments", "fragments:\n", "fragments: was removed"},
		{"presets", "presets:\n  dev: {}\n", "presets: was removed with the source plugin kind"},
		{"patches", "patches:\n  - {delete: services.x}\n", "patches: was removed with the source plugin kind"},
		{
			"requires.sources",
			"requires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n",
			"requires.sources: was removed with the source plugin kind: kind-compose runs no source plugin",
		},
		{
			"requires.sources beside providers",
			"requires:\n  providers:\n    kind-compose/provider/kind-aws: \"^0.1\"\n  sources: {}\n",
			"requires.sources: was removed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "kind-compose.yml")
			if err := os.WriteFile(p, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(p, dir)
			if !errors.Is(err, ErrRemoved) {
				t.Fatalf("err = %v, want ErrRemoved", err)
			}
			for _, want := range []string{tc.want, p, StackFragmentsDocs} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to say %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "unknown field") {
				t.Errorf("err = %v: refused as unknown, not as removed", err)
			}
		})
	}
}

// What stays is still read: the control the refusals above are measured
// against.
func TestKeptKeysAreNotRefused(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "kind-compose.yml")
	cfg := "requires:\n  providers:\n    kind-compose/provider/kind-aws: \"^0.1\"\n  fragmentResolver: \"~0.2\"\n" +
		"use:\n  - {source: self, path: x}\n"
	if err := os.WriteFile(p, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, dir); err != nil {
		t.Fatal(err)
	}
}

// kind-compose.local.yml is refused beside kind-compose.yml, and in a
// project that has none.
func TestLocalFileIsRefused(t *testing.T) {
	for _, withFile := range []bool{true, false} {
		dir := t.TempDir()
		p := ""
		if withFile {
			p = filepath.Join(dir, "kind-compose.yml")
			if err := os.WriteFile(p, []byte("name: shop\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		local := filepath.Join(dir, LocalFileName)
		if err := os.WriteFile(local, []byte("preset: dev\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(p, dir)
		if !errors.Is(err, ErrRemoved) {
			t.Fatalf("with kind-compose.yml %t: err = %v, want ErrRemoved", withFile, err)
		}
		for _, want := range []string{"kind-compose.local.yml was removed with the source plugin kind", local, StackFragmentsDocs} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want it to say %q", err, want)
			}
		}
		if err = os.Remove(local); err != nil {
			t.Fatal(err)
		}
		if _, err = Load(p, dir); err != nil {
			t.Fatalf("with kind-compose.yml %t and no local file: %v", withFile, err)
		}
	}
}
