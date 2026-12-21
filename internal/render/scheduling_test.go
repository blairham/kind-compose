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

// readinessHTTP is an httpGet readiness probe, in place of the one a
// healthcheck would give, and the service counts as having a healthcheck; a
// bad path, port or scheme is an error naming it.
func TestExtensionReadinessHTTP(t *testing.T) {
	p := load(t, `
services:
  api:
    image: example/api
    healthcheck: {test: ["CMD", "true"]}
    x-kind-compose:
      readinessHTTP: {path: /readyz, port: 8443, scheme: https}
  probeonly:
    image: example/api
    x-kind-compose: {readinessHTTP: {path: /ready, port: 8080}}
  plain:
    image: example/api
    healthcheck: {test: ["CMD", "true"]}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	api := service(t, out, "api")
	got := api.Pods[0].Spec.Containers[0].ReadinessProbe
	if got == nil || got.HTTPGet == nil || got.Exec != nil || got.HTTPGet.Path != "/readyz" ||
		got.HTTPGet.Port.IntValue() != 8443 || got.HTTPGet.Scheme != corev1.URISchemeHTTPS {
		t.Fatalf("probe = %+v", got)
	}
	if !api.Healthcheck || !service(t, out, "probeonly").Healthcheck {
		t.Error("a service with readinessHTTP is not counted as health-checked")
	}
	plain := service(t, out, "plain")
	if pr := plain.Pods[0].Spec.Containers[0].ReadinessProbe; pr == nil || pr.Exec == nil {
		t.Errorf("a service without the extension lost its healthcheck probe: %+v", pr)
	}
	// The same service without the key: only the probe differs.
	bare, err := render.Render(
		load(t, "services:\n  api:\n    image: example/api\n    healthcheck: {test: [\"CMD\", \"true\"]}\n"),
		opts(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if api.Pods[0].Annotations[render.AnnotationHash] == service(t, bare, "api").Pods[0].Annotations[render.AnnotationHash] {
		t.Error("the probe is not in the config hash")
	}
	for want, ext := range map[string]string{
		"path must start with /":       "{path: readyz, port: 8080}",
		"port must be 1 to 65535":      "{path: /readyz}",
		"scheme must be HTTP or HTTPS": "{path: /readyz, port: 8080, scheme: tcp}",
	} {
		p := load(t, "services:\n  api:\n    image: busybox\n    x-kind-compose: {readinessHTTP: "+ext+"}\n")
		if _, err := render.Render(p, opts()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", ext, err)
		}
	}
}
