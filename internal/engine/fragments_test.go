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
	"github.com/blairham/kind-compose/internal/fragments"
)

// fakeFragments renders model, as a source plugin would have.
type fakeFragments struct {
	model   string
	dir     string
	svc     fragments.Services // the services the last render was given
	outputs map[string]string  // what the render returns, keyed <instance>.<output>
	calls   int
}

func (f *fakeFragments) RenderFragments(
	_ context.Context, _ *config.File, _ fragments.CLI, svc fragments.Services,
) (fragments.Result, error) {
	f.calls++
	f.svc = svc
	path := filepath.Join(f.dir, fragments.ComposeFile)
	if err := os.WriteFile(path, []byte(f.model), 0o600); err != nil {
		return fragments.Result{}, err
	}
	names, err := fragments.Check([]byte(f.model))
	vars, verr := fragments.Variables(f.outputs)
	if verr != nil {
		return fragments.Result{}, verr
	}
	return fragments.Result{
		Path: path, Services: names, Outputs: vars, Warnings: []string{"patched events-1"},
	}, err
}

// fragmentProject writes a project using one fragment instance, events, and
// whose own compose file defines web (depending on events-1) and own.
func fragmentProject(t *testing.T, own string) string {
	t.Helper()
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	cfg := "name: shop\nrequires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n" +
		"fragments:\n  events:\n    from: acme/kind-compose/fragment/kafka\n    version: \"^2\"\n"
	compose := "services:\n  web:\n    image: web\n    depends_on: [events-1]\n" + own
	for name, body := range map[string]string{"kind-compose.yml": cfg, "compose.yaml": compose} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestNewMergesRenderedFragments(t *testing.T) {
	dir := fragmentProject(t, "")
	r := &fakeFragments{model: "services:\n  events-1:\n    image: kafka:${KAFKA_TAG:-3}\n", dir: t.TempDir()}
	var errw bytes.Buffer
	e, err := New(t.Context(), Options{ProjectDir: dir, Fragments: r}, &bytes.Buffer{}, &errw)
	if err != nil {
		t.Fatal(err)
	}
	if r.calls != 1 || e.Project.Name != "shop" {
		t.Fatalf("calls %d, project %q", r.calls, e.Project.Name)
	}
	ev, ok := e.Project.Services["events-1"]
	if !ok || ev.Image != "kafka:3" {
		t.Fatalf("the fragment's service, interpolated as compose's own: %+v (ok %t)", ev, ok)
	}
	if _, ok := e.Project.Services["web"].DependsOn["events-1"]; !ok {
		t.Fatal("the project's service lost its dependency on the fragment's")
	}
	if !strings.Contains(errw.String(), "Warning: patched events-1") {
		t.Fatalf("the plugin's warning was not shown: %q", errw.String())
	}
}

func TestNewRefusesAServiceDefinedTwice(t *testing.T) {
	dir := fragmentProject(t, "  events-1:\n    image: mine\n")
	r := &fakeFragments{model: "services:\n  events-1:\n    image: kafka\n", dir: t.TempDir()}
	_, err := New(t.Context(), Options{ProjectDir: dir, Fragments: r}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "events-1 is defined both by fragment instance events and by") ||
		!strings.Contains(err.Error(), "patches:") {
		t.Fatalf("a service defined twice = %v", err)
	}
}

func TestNewRefusesFragmentsItCannotRender(t *testing.T) {
	dir := fragmentProject(t, "")
	_, err := New(t.Context(), Options{ProjectDir: dir}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "cannot render") {
		t.Fatalf("no renderer = %v", err)
	}
}
