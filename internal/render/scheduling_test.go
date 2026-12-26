// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"os"
	"path/filepath"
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

// secretEnv's composeSecret names one of the project's own compose secrets
// (a fragment's, #92): it reads the Secret kind-compose renders for it, the
// one a service mounting it gets, rendered even when no service mounts it,
// and its content is part of the pod's hash.
func TestExtensionSecretEnvComposeSecret(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	v1, v2, tok := write("v1", "v1"), write("v2", "v2"), write("tok", "t")
	yml := `
services:
  db:
    image: postgres
    secrets: [db-password]
  exporter:
    image: exporter
    x-kind-compose:
      secretEnv:
        DATA_SOURCE_PASS: {composeSecret: db-password}
  lone:
    image: busybox
    x-kind-compose:
      secretEnv:
        TOKEN: {composeSecret: token}
secrets:
  db-password: {file: V1}
  token: {file: TOK}
`
	yml = strings.NewReplacer("V1", v1, "TOK", tok).Replace(yml)
	out, err := render.Render(load(t, yml), opts())
	if err != nil {
		t.Fatal(err)
	}
	var mounted string
	for _, v := range service(t, out, "db").Pods[0].Spec.Volumes {
		if v.Secret != nil {
			mounted = v.Secret.SecretName
		}
	}
	ref := func(svc string) *corev1.SecretKeySelector {
		t.Helper()
		env := service(t, out, svc).Pods[0].Spec.Containers[0].Env
		if len(env) != 1 || env[0].ValueFrom == nil || env[0].ValueFrom.SecretKeyRef == nil {
			t.Fatalf("%s env = %+v", svc, env)
		}
		return env[0].ValueFrom.SecretKeyRef
	}
	if r := ref("exporter"); mounted == "" || r.Name != mounted || r.Key != "content" {
		t.Fatalf("exporter reads %s/%s; db mounts %q (key content)", r.Name, r.Key, mounted)
	}
	lone := ref("lone").Name
	if object(out, "Secret", lone) == nil {
		t.Fatalf("no Secret %s rendered for a secret only secretEnv names", lone)
	}

	hash := func(y string) string {
		t.Helper()
		out, err := render.Render(load(t, y), opts())
		if err != nil {
			t.Fatal(err)
		}
		return service(t, out, "exporter").Pods[0].Annotations[render.AnnotationHash]
	}
	if hash(yml) == hash(strings.Replace(yml, v1, v2, 1)) {
		t.Fatal("a changed composeSecret must change the reading pod's hash")
	}

	for name, yml := range map[string]string{
		`secret "nope" is not defined`: "    x-kind-compose: {secretEnv: {A: {composeSecret: nope}}}\n",
		"not both":                     "    x-kind-compose: {secretEnv: {A: {composeSecret: s, key: k}}}\n",
		`secret "s" is external`:       "    x-kind-compose: {secretEnv: {A: {composeSecret: s}}}\nsecrets:\n  s: {external: true}\n",
	} {
		if !strings.Contains(yml, "secrets:\n") {
			yml += "secrets:\n  s: {environment: X}\n"
		}
		p := load(t, "services:\n  sync:\n    image: busybox\n"+yml)
		if _, err := render.Render(p, opts()); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// On a kind target (no Controllers) deploy.mode: global cannot be honored
// (one node: one pod); it must be reported, not dropped (#114), and so must
// replicas beside it, which compose itself refuses.
func TestGlobalDeployModeIsReported(t *testing.T) {
	p := load(t, `
services:
  agent:
    image: busybox
    deploy:
      mode: global
  scaled:
    image: busybox
    deploy:
      mode: global
      replicas: 3
  plain:
    image: busybox
    deploy:
      mode: replicated
      replicas: 2
  job:
    image: busybox
    deploy:
      mode: replicated-job
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(service(t, out, "agent").Pods); n != 1 {
		t.Errorf("agent renders %d pods, want 1", n)
	}
	for _, want := range []string{
		"service agent: deploy.mode: global (one container per node) is not supported and is ignored; the service runs as 1 pod",
		"service scaled: deploy.mode: global (one container per node) is not supported and is ignored; the service runs as 3 pods",
		"service scaled: deploy.replicas cannot be used with deploy.mode: global",
		"service job: deploy.mode: replicated-job is not supported",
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
		if strings.Contains(w, "service plain:") || strings.Contains(w, "service agent: deploy.replicas") {
			t.Errorf("unexpected warning: %s", w)
		}
	}
}

// readinessTCP is a tcpSocket readiness probe, counted as a healthcheck; a
// bad port, or both probes at once, is an error.
func TestExtensionReadinessTCP(t *testing.T) {
	p := load(t, "services:\n  db:\n    image: example/db\n    x-kind-compose: {readinessTCP: {port: 5432}}\n")
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	db := service(t, out, "db")
	got := db.Pods[0].Spec.Containers[0].ReadinessProbe
	if got == nil || got.TCPSocket == nil || got.TCPSocket.Port.IntValue() != 5432 || got.Exec != nil {
		t.Fatalf("probe = %+v", got)
	}
	if !db.Healthcheck {
		t.Error("a service with readinessTCP is not counted as health-checked")
	}
	for want, ext := range map[string]string{
		"port must be 1 to 65535": "{readinessTCP: {port: 0}}",
		"two probes":              "{readinessTCP: {port: 1}, readinessHTTP: {path: /, port: 1}}",
	} {
		p := load(t, "services:\n  db:\n    image: busybox\n    x-kind-compose: "+ext+"\n")
		if _, err := render.Render(p, opts()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", ext, err)
		}
	}
}
