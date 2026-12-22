// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/pkg/plugin/targetv1"
)

// providedProject has a fragment instance and one the aws target provides,
// msk/events, which needs no pin.
func providedProject() (*config.File, []fragments.Pin, fragments.Services) {
	f := &config.File{Fragments: map[string]config.Fragment{
		"ui":     {From: "acme/kind-compose/fragment/kafka-ui", Version: "^0"},
		"events": {Target: "aws", Service: "msk/events"},
	}}
	pins := []fragments.Pin{
		{Address: "ghcr.io/acme/kind-compose/fragment/kafka-ui", Version: "0.1.0", Digest: "sha256:11", Layer: "/c/11"},
	}
	svc := fragments.Services{Target: "aws", Provided: map[string]*targetv1.ProvidedService{
		"msk/events": {
			Capabilities: map[string]*targetv1.Capability{"kafka": {Outputs: []string{"bootstrap"}}},
			Outputs:      map[string]string{"bootstrap": "b-1.events:9092", "zookeeper": "z-1.events:2181"},
		},
	}}
	return f, pins, svc
}

func TestRequestCarriesAProvidedInstance(t *testing.T) {
	f, pins, svc := providedProject()
	req, err := fragments.Request(f, pins, fragments.CLI{}, svc)
	if err != nil {
		t.Fatal(err)
	}
	ins := req.GetInstances()
	if len(ins) != 2 || ins[0].GetName() != "events" || ins[1].GetName() != "ui" {
		t.Fatalf("instances = %v", ins)
	}
	p := ins[0].GetProvided()
	if ins[0].GetAddress() != "" || p.GetTarget() != "aws" || p.GetService() != "msk/events" ||
		p.GetOutputs()["bootstrap"] != "b-1.events:9092" ||
		!slices.Equal(p.GetCapabilities()["kafka"].GetOutputs(), []string{"bootstrap"}) {
		t.Fatalf("events = %v", ins[0])
	}
	if ins[1].GetProvided() != nil {
		t.Fatalf("a fragment instance carries provided: %v", ins[1])
	}
}

func TestRequestRefusesAProvidedInstance(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*config.File, *fragments.Services)
		want string
	}{
		{
			"another target selected",
			func(_ *config.File, s *fragments.Services) { s.Target, s.Provided = "local", nil },
			"fragments.events: target aws provides it, and the project runs on target local",
		},
		{
			"no such service",
			func(f *config.File, _ *fragments.Services) {
				f.Fragments["events"] = config.Fragment{Target: "aws", Service: "msk/orders"}
			},
			`target aws provides no service "msk/orders" (it provides: msk/events)`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, pins, svc := providedProject()
			tc.edit(f, &svc)
			if _, err := fragments.Request(f, pins, fragments.CLI{}, svc); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}
