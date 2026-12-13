// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/blairham/kind-compose/internal/render"
)

func TestGPURequestsBecomeDevicePluginResources(t *testing.T) {
	p := load(t, `
services:
  model:
    image: ollama/ollama
    deploy:
      resources:
        limits: {memory: 12G}
        reservations:
          devices:
            - {driver: nvidia, count: 1, capabilities: [gpu]}
  shorthand:
    image: busybox
    gpus: all
  amd:
    image: busybox
    deploy:
      resources:
        reservations:
          devices:
            - {driver: amd, count: 2, capabilities: [gpu]}
  picked:
    image: busybox
    deploy:
      resources:
        reservations:
          devices:
            - {driver: nvidia, device_ids: ["0", "3"], capabilities: [gpu]}
  tpu:
    image: busybox
    deploy:
      resources:
        reservations:
          devices:
            - {capabilities: [tpu]}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	limit := func(svc, res string) string {
		q, ok := service(t, out, svc).Pods[0].Spec.Containers[0].Resources.Limits[corev1.ResourceName(res)]
		if !ok {
			return ""
		}
		return q.String()
	}
	cases := []struct{ svc, res, want string }{
		{"model", "nvidia.com/gpu", "1"},
		{"shorthand", "nvidia.com/gpu", "1"},
		{"amd", "amd.com/gpu", "2"},
		{"picked", "nvidia.com/gpu", "2"},
		{"tpu", "nvidia.com/gpu", ""},
	}
	for _, c := range cases {
		if got := limit(c.svc, c.res); got != c.want {
			t.Errorf("%s %s limit = %q, want %q", c.svc, c.res, got, c.want)
		}
	}
	if limit("model", "memory") != "12Gi" {
		t.Errorf("the GPU replaced the memory limit: %q", limit("model", "memory"))
	}
	for _, want := range []string{
		"service shorthand: a request for all GPUs",
		"service picked: device_ids cannot pick",
		"service tpu: device reservation with capabilities [tpu]",
	} {
		found := false
		for _, w := range out.Warnings {
			found = found || strings.Contains(w, want)
		}
		if !found {
			t.Errorf("no warning %q in %v", want, out.Warnings)
		}
	}
	for _, w := range out.Warnings {
		if strings.Contains(w, "gpus is not supported") {
			t.Errorf("gpus: is mapped now, but still reported as ignored: %s", w)
		}
	}
}
