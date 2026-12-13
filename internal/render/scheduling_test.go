// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/blairham/kind-compose/internal/render"
)

func TestPlacementConstraintsBecomeANodeSelector(t *testing.T) {
	p := load(t, `
services:
  model:
    image: ollama/ollama
    deploy:
      placement:
        constraints:
          - node.labels.example.com/workload == ollama
          - node.platform.arch == aarch64
          - node.role != manager
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	got := service(t, out, "model").Pods[0].Spec.NodeSelector
	if got["example.com/workload"] != "ollama" || got["kubernetes.io/arch"] != "arm64" || len(got) != 2 {
		t.Fatalf("nodeSelector = %v", got)
	}
	warned := false
	for _, w := range out.Warnings {
		warned = warned || strings.Contains(w, "node.role != manager")
	}
	if !warned {
		t.Fatalf("an unsupported constraint must be reported, not dropped: %v", out.Warnings)
	}
}

func TestExtensionSetsServiceAccountAndTolerations(t *testing.T) {
	p := load(t, `
services:
  sync:
    image: busybox
    x-kind-compose:
      serviceAccount: data-sync
      tolerations:
        - {key: workload, operator: Equal, value: batch, effect: NoSchedule}
  plain: {image: busybox}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	spec := service(t, out, "sync").Pods[0].Spec
	if spec.ServiceAccountName != "data-sync" {
		t.Errorf("serviceAccountName = %q, want data-sync", spec.ServiceAccountName)
	}
	want := corev1.Toleration{
		Key:      "workload",
		Operator: corev1.TolerationOpEqual,
		Value:    "batch",
		Effect:   corev1.TaintEffectNoSchedule,
	}
	if len(spec.Tolerations) != 1 || spec.Tolerations[0] != want {
		t.Errorf("tolerations = %+v, want [%+v]", spec.Tolerations, want)
	}
	plain := service(t, out, "plain").Pods[0].Spec
	if plain.ServiceAccountName != "" || plain.Tolerations != nil {
		t.Errorf("a service without the extension got %q %+v", plain.ServiceAccountName, plain.Tolerations)
	}
	if service(t, out, "sync").Pods[0].Annotations[render.AnnotationHash] == "" {
		t.Error("no config hash")
	}
}

func TestExtensionTypoIsAnError(t *testing.T) {
	p := load(t, `
services:
  sync:
    image: busybox
    x-kind-compose: {serviceAcount: data-sync}
`)
	if _, err := render.Render(p, opts()); err == nil || !strings.Contains(err.Error(), "serviceAcount") {
		t.Fatalf("a misspelled key must be an error naming it, got %v", err)
	}
}
