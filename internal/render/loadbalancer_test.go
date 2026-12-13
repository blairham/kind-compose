// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/blairham/kind-compose/internal/render"
)

func lbOpts() render.Options {
	o := opts()
	o.ClaimVolumes, o.NoNodePorts = true, true
	o.LoadBalancer = &render.LoadBalancer{
		Name:        "game",
		Class:       "service.k8s.aws/nlb",
		Annotations: map[string]string{"service.beta.kubernetes.io/aws-load-balancer-scheme": "internet-facing"},
	}
	return o
}

func TestOneLoadBalancerCarriesEveryServicesPorts(t *testing.T) {
	p := load(t, `
services:
  world: {image: busybox, ports: ["8085:8085"]}
  login: {image: busybox, ports: ["1119:1119", "8081:8081", "53:53/udp"]}
  db: {image: busybox, expose: ["3306"]}
`)
	out, err := render.Render(p, lbOpts())
	if err != nil {
		t.Fatal(err)
	}
	svc, _ := object(out, "Service", "game").(*corev1.Service)
	if svc == nil {
		t.Fatalf("no LoadBalancer Service: %v", out.Objects)
	}
	if svc.Spec.Type != corev1.ServiceTypeLoadBalancer || svc.Spec.LoadBalancerClass == nil ||
		*svc.Spec.LoadBalancerClass != "service.k8s.aws/nlb" {
		t.Fatalf("spec = %+v", svc.Spec)
	}
	if svc.Annotations["service.beta.kubernetes.io/aws-load-balancer-scheme"] != "internet-facing" {
		t.Errorf("annotations not carried: %v", svc.Annotations)
	}
	got := map[string]string{}
	for _, sp := range svc.Spec.Ports {
		got[sp.Name] = sp.TargetPort.String() + "/" + string(sp.Protocol)
		if sp.TargetPort.StrVal != sp.Name {
			t.Errorf("port %s targets %v, want its own name", sp.Name, sp.TargetPort)
		}
	}
	want := map[string]string{"p8085": "p8085/TCP", "p1119": "p1119/TCP", "p8081": "p8081/TCP", "u53": "u53/UDP"}
	if len(got) != len(want) {
		t.Fatalf("ports = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("port %s = %q, want %q", k, got[k], v)
		}
	}
	if svc.Spec.Selector[render.LabelPublished] != "true" || svc.Spec.Selector[render.LabelService] != "" {
		t.Errorf("selector = %v: it must select every published pod of the project, not one service", svc.Spec.Selector)
	}
	// Each pod declares only its own ports' names, so it is an endpoint for those alone.
	names := func(name string) map[string]bool {
		m := map[string]bool{}
		for _, cp := range service(t, out, name).Pods[0].Spec.Containers[0].Ports {
			if cp.Name != "" {
				m[cp.Name] = true
			}
		}
		return m
	}
	if w := names("world"); len(w) != 1 || !w["p8085"] {
		t.Errorf("world's named ports = %v", w)
	}
	if l := names("login"); len(l) != 3 || l["p8085"] {
		t.Errorf("login's named ports = %v", l)
	}
	if service(t, out, "db").Pods[0].Labels[render.LabelPublished] != "" {
		t.Error("a service that publishes nothing must not be selected")
	}
	if service(t, out, "world").Pods[0].Labels[render.LabelPublished] != "true" {
		t.Error("a publishing service's pods must be selected")
	}
	if !strings.Contains(svc.Annotations[render.AnnotationPorts], "p8085=world:8085/tcp") {
		t.Errorf("ports annotation = %q", svc.Annotations[render.AnnotationPorts])
	}
	for _, o := range out.Objects {
		if s, ok := o.(*corev1.Service); ok && s.Spec.Type == corev1.ServiceTypeNodePort {
			t.Errorf("NodePort Service %s rendered beside the load balancer", s.Name)
		}
	}
}

func TestLoadBalancerRefusals(t *testing.T) {
	cases := map[string]string{
		"published twice on the load balancer": `
services:
  a: {image: busybox, ports: ["80:80"]}
  b: {image: busybox, ports: ["80:8080"]}
`,
		"not a range": `
services:
  a: {image: busybox, ports: ["8000-8001:80"]}
`,
		"is published twice; through a load balancer": `
services:
  a: {image: busybox, ports: ["8080:80", "8081:80"]}
`,
	}
	for want, yml := range cases {
		if _, err := render.Render(load(t, yml), lbOpts()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want an error containing %q", err, want)
		}
	}
}

func TestOneOffIsNeverLoadBalanced(t *testing.T) {
	p := load(t, `
services:
  web: {image: nginx, ports: ["80:80"]}
`)
	pod, err := render.OneOff(p, lbOpts(), "web", "web-run-1", nil, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if pod.Labels[render.LabelPublished] != "" {
		t.Fatal("a one-off container must not take load-balanced traffic")
	}
}
