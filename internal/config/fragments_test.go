// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/config"
)

const (
	sources = "requires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n"
	kafka   = "fragments:\n  kafka:\n    from: acme/kind-compose/fragment/kafka\n    version: \"^2.1\"\n" +
		"    with: {topics: [orders], partitions: 3}\n    features: [+sasl]\n"
)

func TestFragments(t *testing.T) {
	cases := []struct {
		name, body, local, wantErr string
	}{
		{
			"valid", sources + kafka +
				"presets:\n  minimal:\n    fragments: [kafka]\n    features: {kafka: [-sasl]}\n    with: {kafka: {partitions: 1}}\n" +
				"patches:\n  - set: services.kafka-1.environment.RETENTION\n    value: \"1\"\n  - delete: services.kafka-ui\n",
			"preset: minimal\nfragments:\n  kafka:\n    with: {partitions: 2}\n    features: [-sasl]\n", "",
		},
		{"no source plugin", kafka, "", "add requires.sources: kind-compose/source/fragments"},
		{
			"source under providers", "requires:\n  providers:\n    kind-compose/source/fragments: \"^0.1\"\n", "",
			"is not a kind-compose provider",
		},
		{
			"provider under sources", "requires:\n  sources:\n    kind-compose/provider/kind-aws: \"^0.1\"\n", "",
			"is not a kind-compose source plugin",
		},
		{
			"instance name",
			sources + "fragments:\n  Kafka_1:\n    from: acme/kind-compose/fragment/kafka\n    version: \"^2\"\n",
			"",
			`instance "Kafka_1"`,
		},
		{
			"missing version", sources + "fragments:\n  kafka:\n    from: acme/kind-compose/fragment/kafka\n", "",
			"from: and version: are both required",
		},
		{
			"not a fragment",
			sources + "fragments:\n  kafka:\n    from: acme/kind-compose/provider/kafka\n    version: \"^2\"\n",
			"",
			"is not a kind-compose fragment",
		},
		{
			"bad constraint",
			sources + "fragments:\n  kafka:\n    from: acme/kind-compose/fragment/kafka\n    version: v2\n",
			"",
			"fragments.kafka",
		},
		{
			"bad feature",
			sources + "fragments:\n  kafka:\n    from: acme/kind-compose/fragment/kafka\n    version: \"^2\"\n    features: [sasl]\n",
			"",
			`feature "sasl"`,
		},
		{
			"preset names no instance", sources + kafka + "presets:\n  p:\n    fragments: [zookeeper]\n", "",
			`presets.p: no fragment instance "zookeeper"`,
		},
		{
			"preset feature", sources + kafka + "presets:\n  p:\n    features: {kafka: [sasl]}\n", "",
			`presets.p.features.kafka: feature "sasl"`,
		},
		{
			"two operations", sources + kafka + "patches:\n  - set: a\n    delete: b\n    value: 1\n", "",
			"patches[0]: one operation per patch",
		},
		{"no operation", sources + kafka + "patches:\n  - value: 1\n", "", "patches[0]: want one of"},
		{"set without value", sources + kafka + "patches:\n  - set: a.b\n", "", "set a.b needs a value"},
		{"delete with value", sources + kafka + "patches:\n  - delete: a.b\n    value: 1\n", "", "delete a.b takes no value"},
		{"patches without fragments", "patches:\n  - delete: a\n", "", "fragments: is empty"},
		{
			"local names no instance", sources + kafka, "fragments:\n  zookeeper:\n    with: {a: 1}\n",
			`no fragment instance "zookeeper"`,
		},
		{"local patches", sources + kafka, "patches:\n  - delete: a\n", "patches belong in kind-compose.yml"},
		{"local preset", sources + kafka, "preset: nope\n", `preset "nope" is not one kind-compose.yml defines`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "kind-compose.yml", c.body)
			if c.local != "" {
				write(t, dir, config.LocalFileName, c.local)
			}
			f, err := config.Load("", dir)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("Load: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("Load error = %v, want one containing %q", err, c.wantErr)
			case c.wantErr != "":
				return
			}
			fr := f.Fragments["kafka"]
			if fr.From != "acme/kind-compose/fragment/kafka" || fr.With["partitions"] != float64(3) ||
				fr.Features[0] != "+sasl" {
				t.Fatalf("fragments.kafka = %+v", fr)
			}
			if f.Local == nil || f.Local.Preset != "minimal" || f.Local.Fragments["kafka"].With["partitions"] != float64(2) {
				t.Fatalf("local = %+v", f.Local)
			}
			if len(f.Patches) != 2 || f.Patches[1].Delete != "services.kafka-ui" {
				t.Fatalf("patches = %+v", f.Patches)
			}
			if all := f.Requires.All(); all["kind-compose/source/fragments"] != "^0.1" {
				t.Fatalf("Requires.All() = %v", all)
			}
		})
	}
}

// An instance a target provides names a provider target and its service,
// and nothing only a fragment takes.
func TestProvidedInstances(t *testing.T) {
	head := "requires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n" +
		"  providers:\n    kind-compose/provider/kind-aws: \"^0.9\"\n" +
		"targets:\n  aws: {provider: kind-aws, config: kind-aws.yml}\n  local: {kind: {}}\n" +
		"default: aws\nfragments:\n  events:\n"
	cases := []struct{ name, instance, wantErr string }{
		{"valid", "    target: aws\n    service: msk/events\n", ""},
		{"no service", "    target: aws\n", "fragments.events: target: and service: are both required"},
		{"no target", "    service: msk/events\n", "fragments.events: target: and service: are both required"},
		{
			"with from", "    target: aws\n    service: msk/events\n    from: acme/kind-compose/fragment/kafka\n",
			"takes no from, version, with or features",
		},
		{
			"with inputs", "    target: aws\n    service: msk/events\n    with: {a: 1}\n",
			"takes no from, version, with or features",
		},
		{"unknown target", "    target: gcp\n    service: msk/events\n", `no target named "gcp"`},
		{"not a provider", "    target: local\n    service: msk/events\n", "target local has no provider"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "kind-compose.yml", head+c.instance)
			f, err := config.Load("", dir)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("Load error = %v, want one containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if fr := f.Fragments["events"]; !fr.Provided() || fr.Target != "aws" || fr.Service != "msk/events" {
				t.Fatalf("fragments.events = %+v", fr)
			}
		})
	}
}

// A project that uses no fragments reads no local file, and sees no new
// requirement.
func TestNoFragmentsIgnoresTheLocalFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "kind-compose.yml", "name: plain\n")
	write(t, dir, config.LocalFileName, "anything: at all\n")
	f, err := config.Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if f.Local != nil || len(f.Requires.All()) != 0 {
		t.Fatalf("local %+v, requires %v", f.Local, f.Requires.All())
	}
}
