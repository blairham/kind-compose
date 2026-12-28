// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/config"
)

// fakeStack resolves use: into doc, as the resolver and stackmap would.
type fakeStack struct {
	doc      string
	dir      string
	services []string
	calls    int
}

func (s *fakeStack) ResolveStack(context.Context, *config.File) (string, []string, []string, error) {
	s.calls++
	path := filepath.Join(s.dir, "compose.yml")
	if err := os.WriteFile(path, []byte(s.doc), 0o600); err != nil {
		return "", nil, nil, err
	}
	return path, s.services, []string{"zookeeper: locked 0.1.0"}, nil
}

// useProject writes a project using one stack fragment, whose own compose
// file defines web (depending on zookeeper) and own.
func useProject(t *testing.T, own string) string {
	t.Helper()
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	cfg := "name: shop\nuse:\n  - source: kind-fragments/zookeeper\n    version: ^0.1\n"
	compose := "services:\n  web:\n    image: web\n    depends_on: [zookeeper]\n" + own
	for name, body := range map[string]string{"kind-compose.yml": cfg, "compose.yaml": compose} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestNewMergesStackFragments(t *testing.T) {
	dir := useProject(t, "")
	s := &fakeStack{
		doc:      "services:\n  zookeeper:\n    image: zookeeper:3.9\n",
		services: []string{"zookeeper"},
		dir:      t.TempDir(),
	}
	var errw bytes.Buffer
	e, err := New(t.Context(), Options{ProjectDir: dir, Stack: s}, &bytes.Buffer{}, &errw)
	if err != nil {
		t.Fatal(err)
	}
	if s.calls != 1 || e.Project.Services["zookeeper"].Image != "zookeeper:3.9" {
		t.Fatalf("calls %d, services %v", s.calls, e.Project.ServiceNames())
	}
	if !strings.Contains(errw.String(), "stack-fragments.lock: zookeeper: locked 0.1.0") {
		t.Errorf("the lock change was not shown: %q", errw.String())
	}
	if strings.Contains(errw.String(), "deprecated") {
		t.Errorf("use: warned of a deprecation: %q", errw.String())
	}
}

func TestNewRefusesAServiceAStackFragmentAlsoDefines(t *testing.T) {
	dir := useProject(t, "  zookeeper:\n    image: mine\n")
	s := &fakeStack{
		doc:      "services:\n  zookeeper:\n    image: zookeeper\n",
		services: []string{"zookeeper"},
		dir:      t.TempDir(),
	}
	_, err := New(t.Context(), Options{ProjectDir: dir, Stack: s}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "zookeeper is defined both by a stack fragment") {
		t.Fatalf("a service defined twice = %v", err)
	}
}

func TestNewRefusesUseItCannotResolve(t *testing.T) {
	dir := useProject(t, "")
	_, err := New(t.Context(), Options{ProjectDir: dir}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "cannot resolve") {
		t.Fatalf("no resolver = %v", err)
	}
}

func TestFragmentsWarnsItIsDeprecated(t *testing.T) {
	dir := fragmentProject(t, "")
	r := &fakeFragments{model: "services:\n  events-1:\n    image: kafka\n", dir: t.TempDir()}
	var errw bytes.Buffer
	if _, err := New(t.Context(), Options{ProjectDir: dir, Fragments: r}, &bytes.Buffer{}, &errw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errw.String(), "Warning: fragments: is deprecated") {
		t.Fatalf("no deprecation warning: %q", errw.String())
	}
}
