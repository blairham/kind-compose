// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kindcompose "github.com/blairham/kind-compose"
)

// isolate keeps a test off the user's state, kubeconfig and docker.
func isolate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("KIND_COMPOSE_STATE_DIR", filepath.Join(dir, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("KUBECONFIG", filepath.Join(dir, "no-kubeconfig"))
	t.Setenv("PATH", t.TempDir())
	return dir
}

func project(t *testing.T, compose string) string {
	t.Helper()
	dir := filepath.Join(isolate(t), "app")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(compose), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestOpenRunsAProjectInProcess opens a project and converts it, with
// nothing but the public API, as an embedding program would.
func TestOpenRunsAProjectInProcess(t *testing.T) {
	dir := project(
		t,
		"name: demo\nservices:\n  web: {image: example.dev/web:1, ports: [\"8080:80\"]}\n  db: {image: example.dev/db:1}\n",
	)
	var out bytes.Buffer
	p, err := kindcompose.Open(context.Background(), kindcompose.Options{ProjectDir: dir, Stdout: &out, Version: "v9.9.9"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name() != "demo" || p.Namespace() != "demo" {
		t.Errorf("Name, Namespace = %q, %q", p.Name(), p.Namespace())
	}
	if got := strings.Join(p.Services(), ","); got != "db,web" && got != "web,db" {
		t.Errorf("Services = %q", got)
	}
	if err := p.SetScale("web", 2); err != nil {
		t.Fatal(err)
	}
	if err := p.SetScale("absent", 1); err == nil {
		t.Error("SetScale of an absent service succeeded")
	}
	if err := p.Convert(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: web-1", "name: web-2", "name: db-1", "name: web-published"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("Convert lacks %q", want)
		}
	}
}

// TestOpenWithoutStreamsDiscards: nil streams discard output, never write to
// the process's own.
func TestOpenWithoutStreamsDiscards(t *testing.T) {
	dir := project(t, "services:\n  web: {image: example.dev/web:1}\n")
	p, err := kindcompose.Open(context.Background(), kindcompose.Options{ProjectDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Convert(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestDescribeNeedsARunningProject: Describe returns a value, and with no
// cluster an error rather than printing.
func TestDescribeNeedsARunningProject(t *testing.T) {
	dir := project(t, "name: idle\nservices:\n  web: {image: example.dev/web:1}\n")
	p, err := kindcompose.Open(context.Background(), kindcompose.Options{ProjectDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	d, err := p.Describe(context.Background())
	if err == nil || d != nil {
		t.Fatalf("Describe with no cluster = %+v, %v; want an error", d, err)
	}
}

func TestFragmentsRefusesAProjectWithoutThem(t *testing.T) {
	dir := project(t, "services:\n  web: {image: example.dev/web:1}\n")
	if err := os.WriteFile(filepath.Join(dir, "kind-compose.yml"), []byte("compose: compose.yaml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := kindcompose.Fragments(kindcompose.Options{ConfigFile: filepath.Join(dir, "kind-compose.yml")})
	if !errors.Is(err, kindcompose.ErrNoFragments) {
		t.Errorf("Fragments = %v, want ErrNoFragments", err)
	}
}

func TestServeForwarderIgnoresOtherArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"up"}, {"--", kindcompose.ForwarderCommand}} {
		if ok, code := kindcompose.ServeForwarder(args, &bytes.Buffer{}); ok || code != 0 {
			t.Errorf("ServeForwarder(%q) = %v, %d", args, ok, code)
		}
	}
	var errw bytes.Buffer
	ok, code := kindcompose.ServeForwarder([]string{kindcompose.ForwarderCommand}, &errw)
	if !ok || code != 1 || !strings.Contains(errw.String(), "-state") {
		t.Errorf("ServeForwarder without -state = %v, %d, %q", ok, code, errw.String())
	}
}
