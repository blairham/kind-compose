// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package clusters

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	kindaws "github.com/blairham/kind-aws/provider"
	"github.com/blairham/stack-spec/backends"
)

func registry(t *testing.T) *backends.Registry {
	t.Helper()
	d, err := Drivers()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := d.Names(), []string{"eks", "existing", "k3s", "kind", "kind-aws"}; !slices.Equal(got, want) {
		t.Errorf("providers %v, want %v", got, want)
	}
	r, err := Registry(d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// project writes a backends.yaml and points the user's config directory
// at an empty one, so the user's own file is never read.
func project(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, backends.FileName()), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// backends.yaml chooses the provider and its options, kind-compose's block
// and the engine's options, all checked against the registered schemas.
func TestResolveReadsTheProjectsBackends(t *testing.T) {
	dir := project(t, `default: aws
backends:
  aws:
    cluster:
      provider: kind-aws
      options: {config: kind-aws.yml}
    engine: kind-compose
    engineOptions: {volumeSize: 5Gi}
    blocks:
      kind-compose: {cluster: shared, registry: 127.0.0.1:5001}
`)
	if !ProjectFile(dir) {
		t.Fatal("ProjectFile does not see backends.yaml")
	}
	res, err := Resolve(t.Context(), registry(t), dir, Flags{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider.Value != "kind-aws" || res.Backend.Value != "aws" {
		t.Errorf("provider %q backend %q", res.Provider.Value, res.Backend.Value)
	}
	if o, ok := res.ProviderOptions.Value.(*kindaws.Options); !ok || o.Config != "kind-aws.yml" {
		t.Errorf("provider options %#v", res.ProviderOptions.Value)
	}
	if o, ok := res.EngineOptions.Value.(*EngineOptions); !ok || o.VolumeSize != "5Gi" {
		t.Errorf("engine options %#v", res.EngineOptions.Value)
	}
	if b, ok := res.Blocks[BlockName].(*Block); !ok || b.Cluster != "shared" || b.Registry != "127.0.0.1:5001" {
		t.Errorf("block %#v", res.Blocks[BlockName])
	}
}

// With no file the flags choose, and kind is the default provider.
func TestResolveFlagsAndDefaults(t *testing.T) {
	dir := project(t, "")
	if ProjectFile(dir) {
		t.Error("ProjectFile sees a file that is not there")
	}
	res, err := Resolve(t.Context(), registry(t), dir, Flags{}, nil)
	if err != nil || res.Provider.Value != "kind" {
		t.Errorf("default = %+v, %v; want kind", res, err)
	}
	res, err = Resolve(t.Context(), registry(t), dir, Flags{Cluster: "k3s"}, nil)
	if err != nil || res.Provider.Value != "k3s" {
		t.Errorf("--cluster k3s = %+v, %v", res, err)
	}
	if _, err = Resolve(t.Context(), registry(t), dir, Flags{Cluster: "nope"}, nil); err == nil {
		t.Error("an unknown provider was accepted")
	}
}

// kind-compose's commands run only its own engine.
func TestResolveRefusesAnotherEngine(t *testing.T) {
	dir := project(t, "backends:\n  x:\n    engine: k8s-rigging\n")
	r := registry(t)
	if err := r.AddEngine(backends.Entry{Name: "k8s-rigging"}); err != nil {
		t.Fatal(err)
	}
	var ee *EngineError
	if _, err := Resolve(
		t.Context(),
		r,
		dir,
		Flags{Backend: "x"},
		nil,
	); !errors.As(err, &ee) ||
		ee.Engine != "k8s-rigging" {
		t.Errorf("got %v, want an *EngineError", err)
	}
}
