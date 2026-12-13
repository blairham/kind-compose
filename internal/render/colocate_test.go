// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"testing"

	"github.com/blairham/kind-compose/internal/render"
)

func TestServicesSharingAVolumeShareANode(t *testing.T) {
	p := load(t, `
services:
  bridge: {image: busybox, restart: always, volumes: [exchange:/bridge]}
  world:
    image: busybox
    restart: unless-stopped
    volumes: [exchange:/x, data:/data]
  sync:
    image: busybox
    volumes: [data:/data]
  alone: {image: busybox, restart: always, volumes: [own:/own]}
  watcher: {image: busybox, restart: always, volumes: [alias:/w]}
volumes:
  exchange: {external: true, name: live-exchange}
  alias: {external: true, name: live-exchange}
  data: {}
  own: {}
`)
	o := opts()
	o.ClaimVolumes = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	affinity := func(svc string) []string {
		a := service(t, out, svc).Pods[0].Spec.Affinity
		if a == nil || a.PodAffinity == nil {
			return nil
		}
		var with []string
		for _, term := range a.PodAffinity.RequiredDuringSchedulingIgnoredDuringExecution {
			if term.TopologyKey != "kubernetes.io/hostname" {
				t.Errorf("%s: topology %q, want the node", svc, term.TopologyKey)
			}
			with = append(with, term.LabelSelector.MatchLabels[render.LabelService])
		}
		return with
	}
	// Order is alphabetical among equals: bridge, then watcher, then world;
	// each follows the earlier ones on its volumes. sync is a one-shot.
	if got := affinity("world"); len(got) != 2 || got[0] != "bridge" || got[1] != "watcher" {
		t.Errorf("world must share the node of bridge and watcher: %v", got)
	}
	// two keys naming one volume are one volume
	if got := affinity("watcher"); len(got) != 1 || got[0] != "bridge" {
		t.Errorf("watcher mounts live-exchange under another key, so it follows bridge: %v", got)
	}
	for _, svc := range []string{"bridge", "sync", "alone"} {
		if got := affinity(svc); got != nil {
			t.Errorf("%s got an affinity to %v", svc, got)
		}
	}
	// On a target whose volumes are not claims (kind's node directories), nothing is pinned.
	out, err = render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	if a := service(t, out, "world").Pods[0].Spec.Affinity; a != nil {
		t.Errorf("kind target got an affinity: %+v", a)
	}
}
