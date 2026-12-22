// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// fakeSource answers every Render with model, counting how often it is
// started and called.
type fakeSource struct {
	model          string
	opens, renders int
}

func (f *fakeSource) Render(
	context.Context,
	*sourcev1.RenderRequest,
	...grpc.CallOption,
) (*sourcev1.RenderResponse, error) {
	f.renders++
	return &sourcev1.RenderResponse{Compose: []byte(f.model), Warnings: []string{"patched kafka-1"}}, nil
}

func (f *fakeSource) renderer(dir, digest string) fragments.Renderer {
	return fragments.Renderer{
		Dir: dir, PluginDigest: digest,
		Open: func(context.Context) (fragments.Client, func(), error) {
			f.opens++
			return f, func() {}, nil
		},
	}
}

func request(partitions string) *sourcev1.RenderRequest {
	return &sourcev1.RenderRequest{Instances: []*sourcev1.Instance{
		{
			Name:     "kafka",
			Address:  "ghcr.io/acme/kind-compose/fragment/kafka",
			WithJson: []byte(`{"partitions":` + partitions + `}`),
		},
	}}
}

func TestRenderCachesByRequest(t *testing.T) {
	dir := t.TempDir()
	src := &fakeSource{model: allowed}
	r := src.renderer(dir, "sha256:aa")

	first, err := r.Render(t.Context(), request("3"))
	if err != nil {
		t.Fatal(err)
	}
	if first.Cached || src.opens != 1 || len(first.Services) != 2 || first.Warnings[0] != "patched kafka-1" {
		t.Fatalf("first render = %+v, opens %d", first, src.opens)
	}
	if b, _ := os.ReadFile(first.Path); string(b) != allowed {
		t.Fatalf("%s holds %q", first.Path, b)
	}
	again, err := r.Render(t.Context(), request("3"))
	if err != nil {
		t.Fatal(err)
	}
	if !again.Cached || src.opens != 1 || again.Path != first.Path || len(again.Warnings) != 1 {
		t.Fatalf("an unchanged request started the plugin: %+v, opens %d", again, src.opens)
	}
	// A changed request, or a new plugin, renders again.
	if res, _ := r.Render(t.Context(), request("4")); res.Cached || src.opens != 2 {
		t.Fatalf("a changed request was answered from the cache (opens %d)", src.opens)
	}
	if res, _ := src.renderer(dir, "sha256:bb").Render(t.Context(), request("3")); res.Cached || src.opens != 3 {
		t.Fatalf("a new plugin was answered from the cache (opens %d)", src.opens)
	}
}

func TestRenderVerifyCatchesANondeterministicPlugin(t *testing.T) {
	dir := t.TempDir()
	src := &fakeSource{model: allowed}
	if _, err := src.renderer(dir, "d").Render(t.Context(), request("3")); err != nil {
		t.Fatal(err)
	}
	r := src.renderer(dir, "d")
	r.Verify = true
	if _, err := r.Render(t.Context(), request("3")); err != nil {
		t.Fatalf("the same answer twice was refused: %v", err)
	}
	src.model = allowed + "  extra: {image: x}\n"
	if _, err := r.Render(t.Context(), request("3")); !errors.Is(err, fragments.ErrNondeterministic) {
		t.Fatalf("a changed answer = %v", err)
	}
}

func TestRenderNeverCachesPlacement(t *testing.T) {
	dir := t.TempDir()
	src := &fakeSource{model: "services: {a: {ports: [\"80:80\"]}}"}
	if _, err := src.renderer(dir, "d").Render(t.Context(), request("3")); err == nil {
		t.Fatal("a model publishing a host port was accepted")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the refused model was cached: %v", entries)
	}
}

func TestRenderRechecksAnEditedCacheEntry(t *testing.T) {
	dir := t.TempDir()
	src := &fakeSource{model: allowed}
	res, err := src.renderer(dir, "d").Render(t.Context(), request("3"))
	if err != nil {
		t.Fatal(err)
	}
	// An edited model no longer matches its response: a miss, rendered again.
	if err = os.WriteFile(res.Path, []byte("services: {a: {ports: [\"80:80\"]}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := src.renderer(dir, "d").Render(t.Context(), request("3"))
	if err != nil || again.Cached || src.opens != 2 {
		t.Fatalf("an edited entry was trusted: %+v, %v, opens %d", again, err, src.opens)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(res.Path), fragments.ComposeFile)); string(b) != allowed {
		t.Fatalf("the entry was not rewritten: %s", b)
	}
}

func TestRequest(t *testing.T) {
	f := &config.File{
		Fragments: map[string]config.Fragment{
			"orders-db": {From: "kind-compose/fragment/postgres", Version: "1.4.0", With: map[string]any{"database": "orders"}},
			"events":    {From: "acme/kind-compose/fragment/kafka", Version: "^2", Features: []string{"+sasl"}},
		},
		Presets: map[string]config.Preset{
			"min": {Fragments: []string{"events"}, Features: map[string][]string{"events": {"-sasl"}}},
		},
		Patches: []config.Patch{{Delete: "services.events-ui"}, {Set: "services.events-1.environment.X", Value: "1"}},
		Local: &config.Local{Preset: "min", Fragments: map[string]config.LocalFragment{
			"events": {With: map[string]any{"partitions": 2}},
		}},
	}
	pins := []fragments.Pin{
		{Address: "ghcr.io/blairham/kind-compose/fragment/postgres", Version: "1.4.0", Digest: "sha256:22", Layer: "/c/22"},
		{Address: "ghcr.io/acme/kind-compose/fragment/zookeeper", Version: "3.0.0", Digest: "sha256:33", Layer: "/c/33"},
		{Address: "ghcr.io/acme/kind-compose/fragment/kafka", Version: "2.1.0", Digest: "sha256:11", Layer: "/c/11"},
	}
	req, err := fragments.Request(f, pins, fragments.CLI{}, fragments.Services{})
	if err != nil {
		t.Fatal(err)
	}
	addrs := make([]string, 0, len(req.GetFragments()))
	for _, p := range req.GetFragments() {
		addrs = append(addrs, p.GetAddress())
	}
	if strings.Join(
		addrs,
		" ",
	) != "ghcr.io/acme/kind-compose/fragment/kafka ghcr.io/acme/kind-compose/fragment/zookeeper "+
		"ghcr.io/blairham/kind-compose/fragment/postgres" {
		t.Fatalf("fragments not ordered by address: %v", addrs)
	}
	in := req.GetInstances()
	if len(in) != 2 || in[0].GetName() != "events" ||
		in[1].GetAddress() != "ghcr.io/blairham/kind-compose/fragment/postgres" ||
		string(in[1].GetWithJson()) != `{"database":"orders"}` {
		t.Fatalf("instances = %v", in)
	}
	p := req.GetPatches()
	if p[0].GetOp() != "delete" || len(p[0].GetValueJson()) != 0 || p[1].GetOp() != "set" ||
		string(p[1].GetValueJson()) != `"1"` {
		t.Fatalf("patches = %v", p)
	}
	if req.GetPreset().GetName() != "min" || req.GetPreset().GetFeatures()["events"].GetFeatures()[0] != "-sasl" ||
		string(req.GetLocal().GetWithJson()["events"]) != `{"partitions":2}` {
		t.Fatalf("preset %v, local %v", req.GetPreset(), req.GetLocal())
	}

	// One project always gives one key, whatever order its pins came in.
	slicesReversed := []fragments.Pin{pins[2], pins[1], pins[0]}
	again, err := fragments.Request(f, slicesReversed, fragments.CLI{}, fragments.Services{})
	if err != nil {
		t.Fatal(err)
	}
	k1, _ := fragments.Renderer{PluginDigest: "d"}.Key(req)
	k2, _ := fragments.Renderer{PluginDigest: "d"}.Key(again)
	if k1 != k2 {
		t.Fatal("the same project gave two cache keys")
	}

	if _, err = fragments.Request(
		f,
		pins[1:],
		fragments.CLI{},
		fragments.Services{},
	); err == nil ||
		!strings.Contains(err.Error(), "run kind-compose init") {
		t.Fatalf("an unpinned instance = %v", err)
	}
}
