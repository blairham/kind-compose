// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/target"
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

// A kind-compose.yml target runs as the backend it translates to. One whose
// plugin an earlier release recorded, and one no provider here runs, are
// refused, each naming what to do.
func TestTargetForTranslates(t *testing.T) {
	state := t.TempDir()
	t.Setenv("KIND_COMPOSE_STATE_DIR", state)
	dir := t.TempDir()
	f := &config.File{Dir: dir}
	rt, err := newRuntime(Options{}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	targetFor := func(project, tname string, tcfg config.Target, f *config.File) (string, target.Target, error) {
		return targetFor(t.Context(), rt, Options{}, project, tname, tcfg, f)
	}
	if _, tg, err := targetFor("shop", "local", config.Target{Kind: &config.KindTarget{}}, f); err != nil {
		t.Fatal(err)
	} else if _, ok := tg.(*target.Backend); !ok {
		t.Errorf("a kind target runs as %T, want *target.Backend", tg)
	}

	cfg := filepath.Join(dir, "kind-aws.yml")
	if err := os.WriteFile(cfg, []byte("name: dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	aws := config.Target{Provider: "kind-aws", ProviderConfig: cfg}
	if _, tg, err := targetFor("shop", "aws", aws, f); err != nil {
		t.Fatal(err)
	} else if _, ok := tg.(*target.Backend); !ok {
		t.Errorf("a kind-aws target runs as %T, want *target.Backend", tg)
	}

	rec := filepath.Join(state, "shop", "provider-aws")
	if err := os.MkdirAll(rec, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec, "provider.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	var recErr *target.ProviderRecordError
	if _, tg, err := targetFor("shop", "aws", aws, f); !errors.As(err, &recErr) {
		t.Errorf("a kind-aws target its plugin set up runs as %T (%v), want ProviderRecordError", tg, err)
	}
	var plugErr *target.PluginTargetError
	if _, tg, err := targetFor("shop", "x", config.Target{Provider: "someone-else"}, f); !errors.As(err, &plugErr) {
		t.Errorf("another provider's target runs as %T (%v), want PluginTargetError", tg, err)
	}
}
