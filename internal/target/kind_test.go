// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/blairham/kind-compose/internal/target"
)

func TestMountRoots(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "conf", "app.ini")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got := target.MountRoots([]string{
		filepath.Join(dir, "src", "web"),
		filepath.Join(dir, "src"),
		file, // a file is covered by its directory
		"/data/other",
		"/data/other-sibling", // a shared prefix is not containment
	})
	want := []string{"/data/other", "/data/other-sibling", filepath.Join(dir, "conf"), filepath.Join(dir, "src")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MountRoots = %v, want %v", got, want)
	}
}

func TestCovers(t *testing.T) {
	roots := []string{"/a/b", "/c/"}
	for path, want := range map[string]bool{
		"/a/b": true, "/a/b/x/y": true, "/c/d": true,
		"/a/bc": false, "/a": false, "/d": false,
	} {
		if got := target.Covers(roots, []string{path}); got != want {
			t.Errorf("Covers(%v, %s) = %v, want %v", roots, path, got, want)
		}
	}
	if !target.Covers(roots, nil) {
		t.Error("nothing needed is always covered")
	}
}

func TestStateDirHonoursOverrides(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", "")
	t.Setenv("XDG_DATA_HOME", "/xdg")
	if d, _ := target.StateDir(); d != "/xdg/kind-compose" {
		t.Errorf("XDG: %s", d)
	}
	t.Setenv("KIND_COMPOSE_STATE_DIR", "/explicit")
	if d, _ := target.StateDir(); d != "/explicit" {
		t.Errorf("explicit: %s", d)
	}
}
