// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/config"
)

func TestRequiresProviders(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"short address", "requires:\n  providers:\n    kind-compose/provider/kind-aws: \"~> 0.9\"\n", ""},
		{"full address", "requires:\n  providers:\n    ghcr.io/blairham/kind-compose/provider/kind-aws: \"^0.9\"\n", ""},
		{
			"another host's provider", "requires:\n  providers:\n    chaos-lab/provider/k3s: \"~> 0.1\"\n",
			"chaos-lab/provider/k3s is neither a kind-compose provider",
		},
		{
			"not a provider", "requires:\n  providers:\n    kind-compose/source/fragments: \"~> 0.1\"\n",
			"is neither a kind-compose provider",
		},
		{"a runtime provider", "requires:\n  providers:\n    cluster/provider/k3s: \"~> 0.1\"\n", ""},
		{"a runtime add-on", "requires:\n  providers:\n    blairham/cluster/addon/chaosmesh: \"~> 0.1\"\n", ""},
		{"a runtime engine", "requires:\n  providers:\n    ghcr.io/blairham/stack/engine/k8s-rigging: \"~> 0.1\"\n", ""},
		{
			"another type", "requires:\n  providers:\n    stack/fragment-resolver/default: \"~> 0.1\"\n",
			"is neither a kind-compose provider",
		},
		{
			"bad constraint", "requires:\n  providers:\n    kind-compose/provider/kind-aws: \"v1\"\n",
			"kind-compose/provider/kind-aws",
		},
		{"incomplete trust", "trust:\n  - namespace: blairham\n", "trust entry 1"},
		{"unknown key", "requires:\n  plugins:\n    x: \"1\"\n", "unknown field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "kind-compose.yml", c.body)
			f, err := config.Load("", dir)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("Load: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("Load error = %v, want one containing %q", err, c.wantErr)
			case c.wantErr == "" && len(f.Requires.Providers) != 1:
				t.Fatalf("requires.providers = %v", f.Requires.Providers)
			}
		})
	}
}

func TestProviderTargets(t *testing.T) {
	req := "requires:\n  providers:\n    kind-compose/provider/kind-aws: \"~> 0.9\"\n"
	cases := []struct {
		name, body, wantErr string
	}{
		{"valid", req + "targets:\n  local: {provider: kind-aws, config: kind-aws.yml, isolation: vcluster}\n", ""},
		// kind-compose runs a provider target itself, so it needs no plugin.
		{"not required", "targets:\n  local: {provider: kind-aws, config: kind-aws.yml}\n", ""},
		{"no config", req + "targets:\n  local: {provider: kind-aws}\n", "needs config:"},
		{
			"with kind",
			req + "targets:\n  local: {provider: kind-aws, config: k.yml, kind: {}}\n",
			"a provider decides the cluster",
		},
		{
			"with context",
			req + "targets:\n  local: {provider: kind-aws, config: k.yml, context: eks}\n",
			"a provider decides the cluster",
		},
		{
			"bad isolation",
			req + "targets:\n  local: {provider: kind-aws, config: k.yml, isolation: vm}\n",
			"isolation \"vm\"",
		},
		{"config without provider", "targets:\n  local: {kind: {}, config: k.yml}\n", "are for provider: targets"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "kind-compose.yml", c.body)
			f, err := config.Load("", dir)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("Load: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("Load error = %v, want one containing %q", err, c.wantErr)
			case c.wantErr == "":
				got := f.Targets["local"]
				if got.ProviderConfig != filepath.Join(dir, "kind-aws.yml") || got.VolumeSize != "" {
					t.Fatalf("target not normalized: %+v", got)
				}
			}
		})
	}
}
