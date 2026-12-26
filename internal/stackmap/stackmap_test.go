// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package stackmap_test

import (
	"strings"
	"testing"

	"github.com/blairham/stack-spec/stack"
	corev1 "k8s.io/api/core/v1"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/stackmap"
)

const shop = `name: shop
compose: {project: storefront}
services:
  db:
    image: postgres:17
    environment: {POSTGRES_DB: shop}
    ports: [{name: pg, container: 5432}]
    volumes: [{type: volume, source: data, target: /var/lib/postgresql/data}]
    secrets: {POSTGRES_PASSWORD: {ref: db-credentials, key: password}}
    readiness: {exec: [pg_isready], interval: 5s, retries: 10}
    resources: {cpuRequest: 250m, memoryLimit: 512Mi}
  migrate:
    image: example/migrate:1
    command: [migrate, up]
    dependsOn: {db: {condition: ready}}
  web:
    image: example/web:2
    ports: [{name: http, container: 8080}, {container: 8125, protocol: udp}]
    replicas: 2
    readiness: {http: {path: /healthz, port: http}}
    dependsOn: {migrate: {condition: completed}, db: {condition: started}}
    volumes: [{type: tmpfs, target: /tmp, tmpfs: {size: 64Mi}}]
    compose: {user: "1000", labels: {tier: front}, serviceAccount: web, stopGracePeriod: 20s}
  cache:
    image: redis:7
    readiness: {tcp: {port: "6379"}}
`

func project(t *testing.T, doc string) *render.Output {
	t.Helper()
	s, err := stack.Decode("stack.yaml", []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if errs := stackmap.Check(s); len(errs) > 0 {
		t.Fatal(errs)
	}
	name, err := stackmap.ProjectName(s, "env")
	if err != nil {
		t.Fatal(err)
	}
	y, err := stackmap.Document(s)
	if err != nil {
		t.Fatal(err)
	}
	p, err := compose.LoadModel(t.Context(), name, "/", y)
	if err != nil {
		t.Fatalf("loading the mapped document: %v\n%s", err, y)
	}
	out, err := render.Render(p, render.Options{Namespace: name, ClaimVolumes: true, ClaimSize: "1Gi", NoNodePorts: true})
	if err != nil {
		t.Fatalf("rendering the mapped project: %v\n%s", err, y)
	}
	return out
}

func svc(t *testing.T, out *render.Output, name string) (*render.Service, *corev1.Container) {
	t.Helper()
	for _, s := range out.Services {
		if s.Name == name {
			return s, &s.Pods[0].Spec.Containers[0]
		}
	}
	t.Fatalf("no service %s", name)
	return nil, nil
}

func env(c *corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

// Every part of the neutral model reaches the rendered pods with compose's
// meaning, through the same loader and renderer as a compose file.
func TestDocumentMapsTheModel(t *testing.T) {
	out := project(t, shop)

	db, c := svc(t, out, "db")
	if c.Image != "postgres:17" || env(c, "POSTGRES_DB") == nil || env(c, "POSTGRES_DB").Value != "shop" {
		t.Errorf("db container = %s %+v", c.Image, c.Env)
	}
	if e := env(c, "POSTGRES_PASSWORD"); e == nil || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil ||
		e.ValueFrom.SecretKeyRef.Name != "db-credentials" || e.ValueFrom.SecretKeyRef.Key != "password" {
		t.Errorf("the secret reference did not reach the environment: %+v", e)
	}
	if p := c.ReadinessProbe; p == nil || p.Exec == nil || p.Exec.Command[0] != "pg_isready" || p.PeriodSeconds != 5 {
		t.Errorf("db readiness = %+v", p)
	}
	if !db.Healthcheck {
		t.Error("db is not counted as health-checked")
	}
	if r := c.Resources; r.Requests.Cpu().MilliValue() != 250 || r.Limits.Memory().Value() != 512<<20 {
		t.Errorf("db resources = %+v", r)
	}
	claim := false
	for _, v := range db.Pods[0].Spec.Volumes {
		claim = claim || v.PersistentVolumeClaim != nil && strings.Contains(v.PersistentVolumeClaim.ClaimName, "data")
	}
	if !claim {
		t.Errorf("the named volume is no claim: %+v", db.Pods[0].Spec.Volumes)
	}

	web, c := svc(t, out, "web")
	if len(web.Pods) != 2 {
		t.Errorf("web has %d pods, want the stack's 2 replicas", len(web.Pods))
	}
	if p := c.ReadinessProbe; p == nil || p.HTTPGet == nil || p.HTTPGet.Path != "/healthz" ||
		p.HTTPGet.Port.IntValue() != 8080 {
		t.Errorf("web readiness = %+v", p)
	}
	ports := map[string]bool{}
	for _, p := range c.Ports {
		ports[string(p.Protocol)+"/"+p.Name] = true
		ports[string(p.Protocol)] = true
	}
	if len(c.Ports) != 2 || !ports["UDP"] {
		t.Errorf("web ports = %+v, want 8080/tcp and 8125/udp", c.Ports)
	}
	pod := web.Pods[0]
	if pod.Spec.ServiceAccountName != "web" || pod.Labels["tier"] != "front" && pod.Annotations["tier"] != "front" {
		t.Errorf("web's compose block did not reach the pod: sa=%q labels=%v", pod.Spec.ServiceAccountName, pod.Labels)
	}
	if g := pod.Spec.TerminationGracePeriodSeconds; g == nil || *g != 20 {
		t.Errorf("web grace period = %v, want 20", g)
	}
	if u := c.SecurityContext; u == nil || u.RunAsUser == nil || *u.RunAsUser != 1000 {
		t.Errorf("web user = %+v", u)
	}

	_, c = svc(t, out, "cache")
	if p := c.ReadinessProbe; p == nil || p.TCPSocket == nil || p.TCPSocket.Port.IntValue() != 6379 {
		t.Errorf("cache readiness = %+v", p)
	}

	// A service another waits on to complete runs once; the rest restart.
	migrate, _ := svc(t, out, "migrate")
	if r := migrate.Pods[0].Spec.RestartPolicy; r != corev1.RestartPolicyNever {
		t.Errorf("migrate restart policy = %s, want Never", r)
	}
	if r := db.Pods[0].Spec.RestartPolicy; r != corev1.RestartPolicyAlways {
		t.Errorf("db restart policy = %s, want Always", r)
	}
}

// The project is the stack's compose.project, else the environment's name.
func TestProjectName(t *testing.T) {
	for doc, want := range map[string]string{
		"compose: {project: storefront}\nservices: {web: {image: nginx}}\n": "storefront",
		"services: {web: {image: nginx}}\n":                                 "env",
	} {
		s, err := stack.Decode("stack.yaml", []byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := stackmap.ProjectName(s, "env"); err != nil || got != want {
			t.Errorf("ProjectName = %q, %v; want %q", got, err, want)
		}
	}
}

// What compose cannot honor is refused by Check and never dropped from the
// document.
func TestCheckRefuses(t *testing.T) {
	for doc, want := range map[string]string{
		"services: {web: {image: nginx, volumes: [{type: bind, source: ./x, target: /x}]}}\n": "bind mount",
		"services: {web: {image: nginx, secrets: {K: {ref: k, file: /run/k}}}}\n":             "mounted as a file",
		"services: {web: {image: nginx, compose: {restart: sometimes}}}\n":                    "restart",
		"services: {web: {image: nginx, compose: {nope: 1}}}\n":                               "nope",
		"compose: {project: x, nope: 1}\nservices: {web: {image: nginx}}\n":                   "nope",
		"services: {web: {image: nginx, compose: {stopGracePeriod: later}}}\n":                "stopGracePeriod",
		"services: {web: {image: nginx, readiness: {tcp: {port: web}}}}\n":                    "readiness port",
	} {
		s, err := stack.Decode("stack.yaml", []byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		errs := stackmap.Check(s)
		if len(errs) == 0 || !strings.Contains(errs[0].Error(), want) {
			t.Errorf("%s: Check = %v, want %q", doc, errs, want)
		}
		if _, err := stackmap.Document(s); err == nil {
			t.Errorf("%s: Document mapped a stack Check refuses", doc)
		}
	}
}
