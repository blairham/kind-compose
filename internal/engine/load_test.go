// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"reflect"
	"testing"

	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// The target loads, and fills volumes from, only the selected services'
// images, as the pods pull them.
func TestLoadRequestCarriesTheSelectedServicesFills(t *testing.T) {
	out := &render.Output{Services: []*render.Service{
		{Name: "kafka", Source: "cp-kafka", Image: "cp-kafka", Fills: []render.Fill{{Volume: "p_data", Path: "/data"}}},
		{Name: "other", Source: "x", Image: "x", Fills: []render.Fill{{Volume: "p_other", Path: "/o"}}},
		{
			Name:   "app",
			Source: "p-app",
			Image:  "registry/p-app:kc-1",
			Build:  nil,
			Fills:  []render.Fill{{Volume: "p_app", Path: "/app"}},
		},
	}}
	got := loadRequest(out, map[string]bool{"kafka": true, "app": true}, true)
	want := target.LoadRequest{
		DryRun: true,
		Images: []target.Image{{Source: "cp-kafka", Ref: "cp-kafka"}, {Source: "p-app", Ref: "registry/p-app:kc-1"}},
		Fills: []target.Fill{
			{Volume: "p_data", Image: "cp-kafka", Path: "/data"},
			{Volume: "p_app", Image: "registry/p-app:kc-1", Path: "/app"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loadRequest = %+v\nwant %+v", got, want)
	}
}
