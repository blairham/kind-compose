// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/config"
)

func TestCheckKindCompose(t *testing.T) {
	cases := []struct {
		name, constraint, build, wantErr string
	}{
		{"no constraint", "", "0.1.0", ""},
		{"satisfied", ">= 0.15", "0.15.0", ""},
		{"satisfied with leading v", ">= 0.15", "v0.16.2", ""},
		{
			"too old",
			">= 0.15",
			"0.14.3",
			"requires kind-compose >= 0.15 (requires.kindCompose), but this is kind-compose 0.14.3",
		},
		{"too old, git tag", ">= 0.15", "v0.14.3", "this is kind-compose 0.14.3"},
		{"too new", "< 0.15", "0.15.0", "this is kind-compose 0.15.0"},
		{"dev", ">= 99", "dev", ""},
		{"commits past a tag", ">= 99", "v0.14.3-4-gd9904d7", ""},
		{"dirty tag", ">= 99", "v0.14.3-dirty", ""},
		{"bare commit", ">= 99", "d9904d7", ""},
		{"bad constraint", "v0.15", "0.15.0", "requires.kindCompose"},
		{"bad constraint on dev", "v0.15", "dev", "requires.kindCompose"},
		{"latest", "latest", "0.15.0", "names no version"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := config.CheckKindCompose(c.constraint, c.build)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("CheckKindCompose: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("CheckKindCompose error = %v, want one containing %q", err, c.wantErr)
			}
		})
	}
}

// The version is checked before the strict decode, so a file written for a
// newer kind-compose is refused for its version, not its first unknown key.
func TestRequiresKindComposeBeforeUnknownKeys(t *testing.T) {
	old := config.BuildVersion
	t.Cleanup(func() { config.BuildVersion = old })
	config.BuildVersion = "0.14.3"
	newer := "requires:\n  kindCompose: \">= 0.15\"\nsomethingNew: true\n"
	cases := []struct {
		name, body, wantErr string
	}{
		{"newer file", newer, "but this is kind-compose 0.14.3"},
		{"satisfied", "requires:\n  kindCompose: \">= 0.14\"\n", ""},
		{"satisfied, unknown key", "requires:\n  kindCompose: \">= 0.14\"\nsomethingNew: true\n", "unknown field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "kind-compose.yml", c.body)
			f, err := config.Load("", dir)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("Load: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("Load error = %v, want one containing %q", err, c.wantErr)
			case c.wantErr == "" && f.Requires.KindCompose != ">= 0.14":
				t.Fatalf("requires.kindCompose = %q", f.Requires.KindCompose)
			}
		})
	}
}
