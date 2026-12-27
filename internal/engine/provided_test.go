// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/kind-compose/internal/target"
)

// An instance the target provides makes New ask the selected target for its
// services before rendering, and the engine keeps the target it built to
// ask. A kind-aws target's data services provide them, from its file alone,
// so no cluster is needed.
func TestNewAsksTheTargetForItsServicesFirst(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	cfg := "name: shop\nrequires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n" +
		"targets:\n  aws: {provider: kind-aws, config: kind-aws.yml}\n" +
		"fragments:\n  orders:\n    target: aws\n    service: rds/orders-db\n"
	compose := "services:\n  web:\n    image: web\n    environment:\n      DB: ${FRAGMENT_ORDERS_HOST}\n"
	awsFile := "name: shop\nrds:\n- endpoint: orders-db.abc123.us-east-1.rds.amazonaws.com\n  engine: postgres\n" +
		"  version: \"16\"\n  masterUsername: app\n  masterPassword: hunter2\n"
	for name, body := range map[string]string{"kind-compose.yml": cfg, "compose.yaml": compose, "kind-aws.yml": awsFile} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The fake renderer stands in for the plugin: the provided instance's
	// output, as the plugin returns it.
	r := &fakeFragments{
		model: "services: {}\n", dir: t.TempDir(),
		outputs: map[string]string{"orders.host": "orders-db"},
	}
	e, err := New(t.Context(), Options{ProjectDir: dir, Fragments: r}, &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.Project.Services["web"].Environment["DB"]; got == nil || *got != "orders-db" {
		t.Fatalf("web's DB = %v", got)
	}
	if e.TargetName != "aws" {
		t.Fatalf("target %q", e.TargetName)
	}
	if _, ok := e.Target.(*target.Backend); !ok {
		t.Fatalf("the engine runs on %T, want the backend it asked", e.Target)
	}
	pg, ok := r.svc.Provided["rds/orders-db"]
	if r.calls != 1 || r.svc.Target != "aws" || !ok || len(pg.Outputs) == 0 {
		t.Fatalf("the render got services %+v (calls %d)", r.svc, r.calls)
	}
}

// Without an instance a target provides, nothing is asked before the
// render, and the render gets no services.
func TestNewAsksNoTargetWithoutAProvidedInstance(t *testing.T) {
	dir := fragmentProject(t, "")
	r := &fakeFragments{model: "services:\n  events-1:\n    image: kafka\n", dir: t.TempDir()}
	if _, err := New(t.Context(), Options{ProjectDir: dir, Fragments: r}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if r.svc.Target != "" || r.svc.Provided != nil {
		t.Fatalf("the render got services %+v", r.svc)
	}
}
