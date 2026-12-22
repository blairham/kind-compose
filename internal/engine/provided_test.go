// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/kind-compose/internal/target"
	"github.com/blairham/kind-compose/pkg/plugin"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// The test binary is also a target provider, when started as one.
func TestMain(m *testing.M) {
	if plugin.Launched() && os.Getenv("ENGINE_FAKE_LOG") != "" {
		plugin.Serve(&fakeProvider{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeProvider provides one service, msk/events, and logs each Configure
// with the project it was asked for.
type fakeProvider struct {
	targetv1.UnimplementedTargetProviderServer
}

func (fakeProvider) Configure(_ context.Context, r *targetv1.ConfigureRequest) (*targetv1.ConfigureResponse, error) {
	if f, err := os.OpenFile(os.Getenv("ENGINE_FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		f.WriteString("Configure " + r.GetCommon().GetProject() + "\n") //nolint:errcheck // test log
		f.Close()                                                       //nolint:errcheck,gosec // test log
	}
	return &targetv1.ConfigureResponse{
		Handles: []string{"remote"},
		Provided: map[string]*targetv1.ProvidedService{"msk/events": {
			Capabilities: map[string]*targetv1.Capability{"kafka": {Outputs: []string{"bootstrap"}}},
			Outputs:      map[string]string{"bootstrap": "b-1.events:9092"},
		}},
	}, nil
}

// selfProviders resolves every provider to this test binary.
type selfProviders struct{ t *testing.T }

func (p selfProviders) Provider(context.Context, string) (target.ProviderBinary, error) {
	d, err := target.FileDigest(os.Args[0])
	if err != nil {
		p.t.Fatal(err)
	}
	return target.ProviderBinary{
		Address: "ghcr.io/blairham/kind-compose/provider/fake", Version: "0.1.0", Path: os.Args[0], Digest: d,
	}, nil
}

func (selfProviders) Env() []string { return nil }

// An instance the target provides makes New ask the selected target's
// provider for its services before rendering, for the project's own name,
// and the engine keeps the target it built to ask rather than starting the
// provider again.
func TestNewAsksTheTargetForItsServicesFirst(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("ENGINE_FAKE_LOG", log)
	dir := t.TempDir()
	cfg := "name: shop\nrequires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n" +
		"  providers:\n    kind-compose/provider/fake: \"^0.1\"\n" +
		"targets:\n  aws: {provider: fake, config: fake.yml}\n" +
		"fragments:\n  events:\n    target: aws\n    service: msk/events\n"
	compose := "services:\n  web:\n    image: web\n    environment:\n      KAFKA: ${FRAGMENT_EVENTS_BOOTSTRAP}\n"
	for name, body := range map[string]string{"kind-compose.yml": cfg, "compose.yaml": compose, "fake.yml": "{}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The fake renderer stands in for the plugin: the provided instance's
	// output, as the plugin returns it.
	r := &fakeFragments{
		model: "services: {}\n", dir: t.TempDir(),
		outputs: map[string]string{"events.bootstrap": "b-1.events:9092"},
	}
	e, err := New(t.Context(), Options{ProjectDir: dir, Fragments: r, Providers: selfProviders{t}},
		&bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.Project.Services["web"].Environment["KAFKA"]; got == nil || *got != "b-1.events:9092" {
		t.Fatalf("web's KAFKA = %v", got)
	}
	if e.TargetName != "aws" {
		t.Fatalf("target %q", e.TargetName)
	}
	if r.calls != 1 || r.svc.Target != "aws" ||
		r.svc.Provided["msk/events"].GetOutputs()["bootstrap"] != "b-1.events:9092" {
		t.Fatalf("the render got services %+v (calls %d)", r.svc, r.calls)
	}
	b, err := os.ReadFile(log)
	if err != nil || string(b) != "Configure shop\n" {
		t.Fatalf("provider calls = %q, %v; want one Configure for project shop", b, err)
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
