// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
)

// A backend runs when a backend flag is given, or when the project has a
// backends.yaml and no --target; --target beside a backend flag is refused.
func TestUsesBackend(t *testing.T) {
	with := t.TempDir()
	if err := os.WriteFile(filepath.Join(with, "backends.yaml"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	without := t.TempDir()
	for _, tc := range []struct {
		err  error
		name string
		dir  string
		o    Options
		want bool
	}{
		{name: "neither", dir: without},
		{name: "a file", dir: with, want: true},
		{name: "a file and --target", dir: with, o: Options{Target: "local"}},
		{name: "a flag", dir: without, o: Options{Backend: clusters.Flags{Cluster: "kind"}}, want: true},
		{name: "--vcluster", dir: without, o: Options{Backend: clusters.Flags{VCluster: true}}, want: true},
		{name: "a flag and --target", dir: without, o: Options{Target: "local", Backend: clusters.Flags{Backend: "x"}}, err: errTargetAndBackend},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := usesBackend(tc.o, &config.File{Dir: tc.dir})
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Errorf("usesBackend = %v, %v; want %v, %v", got, err, tc.want, tc.err)
			}
		})
	}
}
