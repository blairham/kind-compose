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

// secretEnv gives the container environment variables from a Secret's keys,
// sorted by name and after the literal environment; a name environment: also
// sets, or a reference missing its secret or key, is an error.
func TestExtensionSecretEnv(t *testing.T) {
	p := load(t, `
services:
  sync:
    image: busybox
    environment: {AWS_REGION: us-east-1}
    x-kind-compose:
      secretEnv:
        AWS_SECRET_ACCESS_KEY: {secret: kind-aws-iam, key: app.data-sync.AWS_SECRET_ACCESS_KEY}
        AWS_ACCESS_KEY_ID: {secret: kind-aws-iam, key: app.data-sync.AWS_ACCESS_KEY_ID}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	env := service(t, out, "sync").Pods[0].Spec.Containers[0].Env
	if len(env) != 3 || env[0].Name != "AWS_REGION" || env[0].Value != "us-east-1" {
		t.Fatalf("env = %+v", env)
	}
	for i, want := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"} {
		e := env[i+1]
		if e.Name != want || e.Value != "" || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil ||
			e.ValueFrom.SecretKeyRef.Name != "kind-aws-iam" || e.ValueFrom.SecretKeyRef.Key != "app.data-sync."+want {
			t.Errorf("env[%d] = %+v, want %s from kind-aws-iam", i+1, e, want)
		}
	}
	for name, yml := range map[string]string{
		"also in environment":  "    environment: {A: x}\n    x-kind-compose: {secretEnv: {A: {secret: s, key: k}}}\n",
		"needs secret and key": "    x-kind-compose: {secretEnv: {A: {secret: s}}}\n",
	} {
		p := load(t, "services:\n  sync:\n    image: busybox\n"+yml)
		if _, err := render.Render(p, opts()); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
