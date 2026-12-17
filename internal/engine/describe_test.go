// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"k8s.io/apimachinery/pkg/labels"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

func describeFixture(
	t *testing.T,
	yml string,
	controllers bool,
	bindings []target.Binding,
) (Description, *render.Output) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(file, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := compose.Load(context.Background(), compose.Options{Files: []string{file}, WorkingDir: dir, Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.Render(p, render.Options{Namespace: "demo", ReadFile: os.ReadFile, Controllers: controllers})
	if err != nil {
		t.Fatal(err)
	}
	c := &target.Cluster{Kubeconfig: "/state/demo/kubeconfig", Context: "kind-k8s", Namespace: "demo"}
	return describe(p.Name, "local", targetTypeKind, "kind cluster k8s", c, out, bindings), out
}

func TestDescribeReportsWhereTheProjectIs(t *testing.T) {
	d, _ := describeFixture(t, "services:\n  web: {image: nginx}\n", false, nil)
	if d.Project != "demo" || d.Target != "local" || d.TargetType != "kind" || d.Cluster != "kind cluster k8s" ||
		d.Kubeconfig != "/state/demo/kubeconfig" || d.Context != "kind-k8s" || d.Namespace != "demo" {
		t.Errorf("describe = %+v", d)
	}
}

func TestDescribeSelectorsFindTheServicesPods(t *testing.T) {
	d, out := describeFixture(t, `
services:
  web: {image: nginx, ports: ["8080:80"], scale: 2}
  my_api: {image: nginx, expose: ["9000"]}
`, false, []target.Binding{
		{Service: "web", Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "8080", Target: 80},
		{Service: "other", Protocol: "tcp", HostIP: "127.0.0.1", HostPort: "9999", Target: 1},
	})
	if len(d.Services) != 2 || d.Services[0].Name != "my_api" || d.Services[1].Name != "web" {
		t.Fatalf("services = %+v, want my_api and web, sorted", d.Services)
	}
	for _, sd := range d.Services {
		sel, err := labels.Parse(sd.LabelSelector)
		if err != nil {
			t.Fatalf("%s: labelSelector %q: %v", sd.Name, sd.LabelSelector, err)
		}
		match := labels.SelectorFromSet(sd.MatchLabels)
		for _, rs := range out.Services {
			for _, pod := range rs.Pods {
				own := rs.Name == sd.Name
				if match.Matches(labels.Set(pod.Labels)) != own || sel.Matches(labels.Set(pod.Labels)) != own {
					t.Errorf("%s's selectors on pod %s: matched=%v, want %v", sd.Name, pod.Name, !own, own)
				}
				if !own {
					continue
				}
				oneOff := labels.Set{render.LabelOneOff: "true"}
				for k, v := range pod.Labels {
					oneOff[k] = v
				}
				if sel.Matches(oneOff) {
					t.Errorf("%s: labelSelector %q selects a one-off container", sd.Name, sd.LabelSelector)
				}
				if !match.Matches(oneOff) {
					t.Errorf("%s: matchLabels should still select a one-off container", sd.Name)
				}
				found := false
				for _, ctr := range pod.Spec.Containers {
					found = found || ctr.Name == sd.Container
				}
				if !found {
					t.Errorf("%s: pod %s has no container %q", sd.Name, pod.Name, sd.Container)
				}
			}
		}
	}
	api, web := d.Services[0], d.Services[1]
	if api.Container != "my-api" || web.Replicas != 2 {
		t.Errorf("my_api container %q, web replicas %d", api.Container, web.Replicas)
	}
	if len(api.Ports) != 1 || api.Ports[0].Port != 9000 || len(web.Ports) != 1 || web.Ports[0].Port != 80 {
		t.Errorf("ports: my_api %+v, web %+v", api.Ports, web.Ports)
	}
	if len(web.Published) != 1 || web.Published[0].HostPort != "8080" || len(api.Published) != 0 {
		t.Errorf("published: web %+v, my_api %+v", web.Published, api.Published)
	}
	if web.Controller != nil {
		t.Errorf("web has a controller on a target without them: %+v", web.Controller)
	}
}

func TestDescribeNamesTheController(t *testing.T) {
	d, out := describeFixture(t, `
services:
  db: {image: postgres, restart: always}
  job: {image: busybox}
`, true, nil)
	db, job := d.Services[0], d.Services[1]
	sts := out.Services[0].Controller
	if out.Services[0].Name != "db" {
		sts = out.Services[1].Controller
	}
	if sts == nil || db.Controller == nil || db.Controller.Kind != "StatefulSet" || db.Controller.Name != sts.Name {
		t.Errorf("db controller = %+v, rendered %v", db.Controller, sts)
	}
	if job.Controller != nil {
		t.Errorf("a one-shot service got a controller: %+v", job.Controller)
	}
}

func TestDescribeTargetType(t *testing.T) {
	f := &config.File{Targets: map[string]config.Target{
		"local": {Kind: &config.KindTarget{}},
		"eks":   {Context: "arn:aws:eks:region:account:cluster/dev"},
	}}
	for name, want := range map[string]string{"local": "kind", "eks": "context", "": "kind"} {
		if got := (&Engine{File: f, TargetName: name}).targetType(); got != want {
			t.Errorf("target %q: targetType = %q, want %q", name, got, want)
		}
	}
}

// A project in a vcluster names the real cluster under it, so a tool can put
// what must run once per real cluster (a Prometheus reading the kubelets)
// there; a project without isolation names none.
func TestDescribeNamesTheHostUnderAVCluster(t *testing.T) {
	d, out := describeFixture(t, "services:\n  web: {image: nginx}\n", false, nil)
	if d.Host != nil {
		t.Errorf("host %+v without isolation", d.Host)
	}
	c := &target.Cluster{
		Kubeconfig: "/state/demo/vcluster.kubeconfig", Context: "vcluster-demo", Namespace: "demo",
		Host: &target.Cluster{Kubeconfig: "/state/demo/kubeconfig", Context: "kind-k8s", Namespace: "demo"},
	}
	d = describe("demo", "local", targetTypeKind, "vcluster demo on kind cluster k8s", c, out, nil)
	if d.Context != "vcluster-demo" || d.Host == nil || *d.Host != (HostDescription{
		Kubeconfig: "/state/demo/kubeconfig", Context: "kind-k8s", Namespace: "demo",
	}) {
		t.Errorf("describe context %q, host %+v", d.Context, d.Host)
	}
}
