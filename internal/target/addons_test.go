// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/blairham/cluster-providers/addon"
	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/stack-spec/backends"

	"github.com/blairham/kind-compose/internal/clusters"
)

// fakeAddon records what is done with it, under its name.
type fakeAddon struct {
	calls *[]string
	name  string
}

func (a fakeAddon) Name() string  { return a.name }
func (a fakeAddon) Options() any  { return nil }
func (a fakeAddon) call(c string) { *a.calls = append(*a.calls, c+" "+a.name) }

func (a fakeAddon) Open(context.Context, any, cluster.Settings) (addon.Addon, error) { return a, nil }

func (a fakeAddon) Install(context.Context, cluster.Session) (*addon.Status, error) {
	a.call("install")
	return &addon.Status{Installed: true, Ready: true}, nil
}

func (a fakeAddon) Status(context.Context, cluster.Session) (*addon.Status, error) {
	return &addon.Status{}, nil
}

func (a fakeAddon) Uninstall(context.Context, cluster.Session) error {
	a.call("uninstall")
	return nil
}

// A backend's add-ons are installed through the runtime on the cluster up
// made, in order, and removed by down -v, last first; plain down keeps them.
func TestBackendInstallsItsAddons(t *testing.T) {
	b, _ := backendFixture(t, clusters.Block{Cluster: "c"})
	var calls []string
	for _, n := range []string{"one", "two"} {
		if err := b.rt.Addons.Register(fakeAddon{calls: &calls, name: n}); err != nil {
			t.Fatal(err)
		}
	}
	b.res.Addons = []backends.AddonValue{{Name: "one"}, {Name: "two"}}
	if _, err := b.Up(t.Context(), io.Discard, Requirements{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"install one", "install two"}; !slices.Equal(calls, want) {
		t.Errorf("up: %v, want %v", calls, want)
	}
	calls = nil
	if err := b.Down(t.Context(), io.Discard, DownRequest{}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Errorf("plain down touched the add-ons: %v", calls)
	}
	if err := b.Down(t.Context(), io.Discard, DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"uninstall two", "uninstall one"}; !slices.Equal(calls, want) {
		t.Errorf("down -v: %v, want %v", calls, want)
	}
}
