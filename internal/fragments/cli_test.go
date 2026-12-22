// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments_test

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/fragments"
)

func cliProject() (*config.File, []fragments.Pin) {
	f := &config.File{
		Fragments: map[string]config.Fragment{
			"events": {From: "acme/kind-compose/fragment/kafka", Version: "^2"},
			"db":     {From: "kind-compose/fragment/postgres", Version: "^1"},
		},
		Presets: map[string]config.Preset{"min": {}, "full": {}},
		Local:   &config.Local{Preset: "min"},
	}
	pins := []fragments.Pin{
		{Address: "ghcr.io/acme/kind-compose/fragment/kafka", Version: "2.1.0", Digest: "sha256:11", Layer: "/c/11"},
		{Address: "ghcr.io/blairham/kind-compose/fragment/postgres", Version: "1.4.0", Digest: "sha256:22", Layer: "/c/22"},
	}
	return f, pins
}

func TestRequestCarriesTheCLILayer(t *testing.T) {
	f, pins := cliProject()
	plain, err := fragments.Request(f, pins, fragments.CLI{}, fragments.Services{})
	if err != nil {
		t.Fatal(err)
	}
	if plain.GetPreset().GetName() != "min" || plain.GetCli() != nil {
		t.Fatalf("no flags: preset %q, cli %v; want the local file's preset and no cli layer",
			plain.GetPreset().GetName(), plain.GetCli())
	}

	cli := fragments.CLI{
		Preset:  "full",
		Set:     []string{"events.partitions=3", "events.topics=[a, b]", "db.database=orders"},
		Feature: []string{"events:-sasl", "events:+ui"},
	}
	req, err := fragments.Request(f, pins, cli, fragments.Services{})
	if err != nil {
		t.Fatal(err)
	}
	if req.GetPreset().GetName() != "full" {
		t.Fatalf("--preset full selected %q", req.GetPreset().GetName())
	}
	with := req.GetCli().GetWithJson()
	if string(with["events"]) != `{"partitions":3,"topics":["a","b"]}` || string(with["db"]) != `{"database":"orders"}` {
		t.Fatalf("--set: %s", with)
	}
	if got := req.GetCli().GetFeatures()["events"].GetFeatures(); strings.Join(got, " ") != "-sasl +ui" {
		t.Fatalf("--feature: %v", got)
	}
	// Each flag changes the request, so the render cache never answers for
	// a different command line.
	again, err := fragments.Request(f, pins, cli, fragments.Services{})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(req, again) || proto.Equal(req, plain) {
		t.Fatal("one command line must give one request, and a different one another")
	}
}

func TestRequestRefusesBadFlags(t *testing.T) {
	f, pins := cliProject()
	cases := map[string]fragments.CLI{
		"no such preset":                  {Preset: "huge"},
		"want <instance>.<input>=<value>": {Set: []string{"events=3"}},
		`no fragment instance "nope"`:     {Set: []string{"nope.size=3"}},
		"want <instance>:+<name>":         {Feature: []string{"events:sasl"}},
		`no fragment instance "cache"`:    {Feature: []string{"cache:+ui"}},
	}
	for want, cli := range cases {
		if _, err := fragments.Request(
			f,
			pins,
			cli,
			fragments.Services{},
		); err == nil ||
			!strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", cli, err, want)
		}
	}
}
