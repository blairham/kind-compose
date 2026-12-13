// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/render"
)

func load(t *testing.T, yml string) *types.Project {
	t.Helper()
	dir := t.TempDir()
	f := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(f, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := compose.Load(context.Background(), compose.Options{Files: []string{f}, WorkingDir: dir, Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func opts() render.Options {
	return render.Options{
		Namespace: "demo",
		NamedVolume: func(name string) corev1.VolumeSource {
			return corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/vols/" + name}}
		},
		BindMounts: true,
		PathKind:   func(string) render.PathKind { return render.PathDir },
		ReadFile:   os.ReadFile,
	}
}

func service(t *testing.T, out *render.Output, name string) *render.Service {
	t.Helper()
	for _, s := range out.Services {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no service %s", name)
	return nil
}

func object(out *render.Output, kind, name string) render.Object {
	for _, o := range out.Objects {
		if o.GetObjectKind().GroupVersionKind().Kind == kind && o.GetName() == name {
			return o
		}
	}
	return nil
}

func TestDependencyOrder(t *testing.T) {
	p := load(t, `
services:
  web: {image: nginx, depends_on: {api: {condition: service_healthy}}}
  api: {image: app, depends_on: [db]}
  db: {image: postgres}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(out.Services))
	for _, s := range out.Services {
		got = append(got, s.Name)
	}
	if strings.Join(got, ",") != "db,api,web" {
		t.Fatalf("order = %v, want db,api,web", got)
	}
	if c := service(t, out, "web").DependsOn["api"]; c != render.ServiceHealthy {
		t.Fatalf("web->api condition = %q", c)
	}
	if c := service(t, out, "api").DependsOn["db"]; c != render.ServiceStarted {
		t.Fatalf("api->db condition = %q", c)
	}
}

func TestCycleIsAnError(t *testing.T) {
	// compose-go refuses the cycle while loading; Order must too, for
	// projects built in code.
	p := &types.Project{Name: "demo", Services: types.Services{
		"a": {Name: "a", Image: "x", DependsOn: types.DependsOnConfig{"b": {Required: true}}},
		"b": {Name: "b", Image: "x", DependsOn: types.DependsOnConfig{"a": {Required: true}}},
	}}
	if _, err := render.Render(p, opts()); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("err = %v, want a cycle error", err)
	}
}

func TestPodShape(t *testing.T) {
	p := load(t, `
services:
  api:
    build: .
    entrypoint: [/bin/app]
    command: [serve, --port, "8080"]
    environment: {B: "2", A: "1"}
    ports: ["8080:8080", "9090"]
    expose: ["7000"]
    restart: on-failure
    scale: 2
    user: "1000:2000"
    healthcheck: {test: ["CMD-SHELL", "curl -f localhost:8080"], interval: 5s, retries: 4}
    stop_grace_period: 3s
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	s := service(t, out, "api")
	if s.Image != "demo-api" {
		t.Errorf("image = %q, want demo-api (compose's <project>-<service>)", s.Image)
	}
	if len(s.Pods) != 2 || s.Pods[0].Name != "api-1" || s.Pods[1].Name != "api-2" {
		t.Fatalf("pods = %d, names %v", len(s.Pods), s.Pods)
	}
	pod := s.Pods[0]
	c := pod.Spec.Containers[0]
	if strings.Join(c.Command, " ") != "/bin/app" || strings.Join(c.Args, " ") != "serve --port 8080" {
		t.Errorf("command=%v args=%v", c.Command, c.Args)
	}
	if len(c.Env) != 2 || c.Env[0].Name != "A" {
		t.Errorf("env not sorted: %v", c.Env)
	}
	if pod.Spec.RestartPolicy != corev1.RestartPolicyOnFailure {
		t.Errorf("restart = %v", pod.Spec.RestartPolicy)
	}
	if *pod.Spec.EnableServiceLinks {
		t.Error("service links must be off")
	}
	if *pod.Spec.TerminationGracePeriodSeconds != 3 {
		t.Errorf("grace = %d", *pod.Spec.TerminationGracePeriodSeconds)
	}
	if *c.SecurityContext.RunAsUser != 1000 || *c.SecurityContext.RunAsGroup != 2000 {
		t.Errorf("user not mapped: %+v", c.SecurityContext)
	}
	pr := c.ReadinessProbe
	if pr == nil || pr.Exec.Command[0] != "/bin/sh" || pr.PeriodSeconds != 5 || pr.FailureThreshold != 4 {
		t.Errorf("probe = %+v", pr)
	}
	if !s.Healthcheck {
		t.Error("Healthcheck flag not set")
	}
	if c.ImagePullPolicy != corev1.PullIfNotPresent {
		t.Errorf("pull policy = %v", c.ImagePullPolicy)
	}

	h, _ := object(out, "Service", "api").(*corev1.Service)
	if h == nil || h.Spec.ClusterIP != corev1.ClusterIPNone || !h.Spec.PublishNotReadyAddresses {
		t.Fatalf("headless service = %+v", h)
	}
	if len(h.Spec.Ports) != 3 {
		t.Errorf("headless ports = %v, want 7000, 8080, 9090", h.Spec.Ports)
	}
	np, _ := object(out, "Service", "api-published").(*corev1.Service)
	if np == nil || np.Spec.Type != corev1.ServiceTypeNodePort || len(np.Spec.Ports) != 2 {
		t.Fatalf("published service = %+v", np)
	}
	if len(s.Published) != 2 || s.Published[1].Published != "" {
		t.Errorf("published = %+v; 9090 must publish on a random port", s.Published)
	}
}

func TestDefaultRestartIsNever(t *testing.T) {
	p := load(t, "services:\n  job: {image: busybox}\n")
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	if rp := service(t, out, "job").Pods[0].Spec.RestartPolicy; rp != corev1.RestartPolicyNever {
		t.Fatalf("restart = %v, want Never (compose default is \"no\")", rp)
	}
	if object(out, "Service", "job-published") != nil {
		t.Fatal("a service with no ports must not get a published Service")
	}
}

func TestHashTracksConfigContent(t *testing.T) {
	yml := `
services:
  web: {image: nginx, configs: [{source: site, target: /etc/site.conf}], secrets: [token]}
configs:
  site: {content: "v1"}
secrets:
  token: {environment: TOKEN}
`
	hash := func(y string) string {
		out, err := render.Render(load(t, y), opts())
		if err != nil {
			t.Fatal(err)
		}
		return service(t, out, "web").Pods[0].Annotations[render.AnnotationHash]
	}
	a, b := hash(yml), hash(strings.Replace(yml, `"v1"`, `"v2"`, 1))
	if a == b {
		t.Fatal("changing a config's content must change the pod hash")
	}

	out, err := render.Render(load(t, yml), opts())
	if err != nil {
		t.Fatal(err)
	}
	mounts := service(t, out, "web").Pods[0].Spec.Containers[0].VolumeMounts
	paths := map[string]bool{}
	for _, m := range mounts {
		paths[m.MountPath] = true
	}
	if !paths["/etc/site.conf"] || !paths["/run/secrets/token"] {
		t.Fatalf("mounts = %v", mounts)
	}
	if object(out, "ConfigMap", "config-demo-site") == nil && object(out, "ConfigMap", "config-site") == nil {
		t.Fatalf("no ConfigMap rendered: %v", out.Objects)
	}
}

func TestVolumes(t *testing.T) {
	p := load(t, `
services:
  db:
    image: postgres
    volumes: [data:/var/lib/postgresql/data, ./init:/docker-entrypoint-initdb.d:ro, /scratch]
    tmpfs: [/tmp]
volumes:
  data: {}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	spec := service(t, out, "db").Pods[0].Spec
	if len(spec.Volumes) != 4 {
		t.Fatalf("volumes = %+v", spec.Volumes)
	}
	if hp := spec.Volumes[0].HostPath; hp == nil || hp.Path != "/vols/demo_data" {
		t.Errorf("named volume = %+v, want the resolved name demo_data", spec.Volumes[0])
	}
	if hp := spec.Volumes[1].HostPath; hp == nil || !strings.HasSuffix(hp.Path, "/init") {
		t.Errorf("bind = %+v", spec.Volumes[1])
	}
	if !spec.Containers[0].VolumeMounts[1].ReadOnly {
		t.Error(":ro not honored")
	}
	if spec.Volumes[2].EmptyDir == nil || spec.Volumes[3].EmptyDir.Medium != corev1.StorageMediumMemory {
		t.Errorf("anonymous/tmpfs = %+v %+v", spec.Volumes[2], spec.Volumes[3])
	}
	if len(out.Binds) != 1 || len(out.NamedVolumes) != 1 {
		t.Errorf("binds=%v named=%v", out.Binds, out.NamedVolumes)
	}
}

func TestBindMountRefusedWhenUnsupported(t *testing.T) {
	p := load(t, "services:\n  a: {image: x, volumes: [./src:/src]}\n")
	o := opts()
	o.BindMounts = false
	if _, err := render.Render(p, o); err == nil || !strings.Contains(err.Error(), "bind mount") {
		t.Fatalf("err = %v, want a bind mount refusal", err)
	}
}

func TestAliasesAndNames(t *testing.T) {
	p := load(t, `
services:
  my_db:
    image: postgres
    networks: {default: {aliases: [database]}}
`)
	out, err := render.Render(p, opts())
	if err != nil {
		t.Fatal(err)
	}
	if object(out, "Service", "my-db") == nil || object(out, "Service", "database") == nil {
		t.Fatalf("objects = %v", out.Objects)
	}
	if len(out.Warnings) == 0 || !strings.Contains(out.Warnings[0], `"my-db"`) {
		t.Fatalf("expected a rename warning, got %v", out.Warnings)
	}
}

func TestRemoteVolumesAndPorts(t *testing.T) {
	p := load(t, `
services:
  db: {image: postgres, volumes: [data:/var/lib/postgresql/data]}
  replica: {image: postgres, volumes: [data:/backup]}
  web: {image: nginx, ports: ["8080:80"]}
volumes:
  data: {}
`)
	o := opts()
	o.ClaimVolumes, o.ClaimSize, o.StorageClass, o.NoNodePorts = true, "5Gi", "gp3", true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	pvc, _ := object(out, "PersistentVolumeClaim", "demo-data").(*corev1.PersistentVolumeClaim)
	if pvc == nil {
		t.Fatalf("no claim rendered: %v", out.Objects)
	}
	n := 0
	for _, obj := range out.Objects {
		if obj.GetObjectKind().GroupVersionKind().Kind == "PersistentVolumeClaim" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d claims for one volume mounted by two services, want 1", n)
	}
	if q := pvc.Spec.Resources.Requests[corev1.ResourceStorage]; q.String() != "5Gi" ||
		*pvc.Spec.StorageClassName != "gp3" {
		t.Fatalf("claim spec = %+v", pvc.Spec)
	}
	if src := service(t, out, "db").Pods[0].Spec.Volumes[0].PersistentVolumeClaim; src == nil ||
		src.ClaimName != "demo-data" {
		t.Fatalf("db does not mount the claim: %+v", service(t, out, "db").Pods[0].Spec.Volumes)
	}
	if object(out, "Service", "web-published") != nil {
		t.Fatal("NoNodePorts must leave out the NodePort Service")
	}
	if len(service(t, out, "web").Published) != 1 {
		t.Fatal("published ports must still be reported for forwarding")
	}
}

func TestRemoteExternalObjectsAreReferencedNotRendered(t *testing.T) {
	p := load(t, `
services:
  app:
    image: busybox
    volumes: [models:/models, mine:/mine]
    secrets: [{source: certs, target: /etc/certs}]
    configs: [{source: conf, target: /etc/conf}]
volumes:
  models: {external: true, name: live-models}
  mine: {}
secrets:
  certs: {external: true}
configs:
  conf: {external: true}
`)
	o := opts()
	o.ClaimVolumes, o.ClaimSize = true, "1Gi"
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	if object(out, "PersistentVolumeClaim", "live-models") != nil {
		t.Fatal("an external volume must not be rendered as a claim: up would change it and down -v delete it")
	}
	if object(out, "PersistentVolumeClaim", "demo-mine") == nil {
		t.Fatal("the project's own volume must still be rendered")
	}
	pod := service(t, out, "app").Pods[0]
	claims := map[string]bool{}
	for _, v := range pod.Spec.Volumes {
		if v.PersistentVolumeClaim != nil {
			claims[v.PersistentVolumeClaim.ClaimName] = true
		}
	}
	if !claims["live-models"] {
		t.Fatalf("app does not mount the existing claim live-models: %+v", pod.Spec.Volumes)
	}
	for _, m := range pod.Spec.Containers[0].VolumeMounts {
		if (m.MountPath == "/etc/certs" || m.MountPath == "/etc/conf") && m.SubPath != "" {
			t.Errorf(
				"external %s mounted with subPath %q: an external object has its own keys, so it is mounted whole",
				m.MountPath,
				m.SubPath,
			)
		}
	}
}
