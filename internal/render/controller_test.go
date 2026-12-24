// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/blairham/kind-compose/internal/render"
)

func TestLongRunningServicesGetAController(t *testing.T) {
	p := load(t, `
services:
  web: {image: nginx, restart: unless-stopped, scale: 2}
  api: {image: nginx, restart: always}
  once: {image: busybox}
  retry: {image: busybox, restart: on-failure}
  named: {image: nginx, restart: always, container_name: the-one}
`)
	o := opts()
	o.Controllers = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"once", "retry", "named"} {
		if service(t, out, name).Controller != nil {
			t.Errorf("%s got a controller: only restart always/unless-stopped without container_name does", name)
		}
	}
	web := service(t, out, "web")
	sts := web.Controller
	if sts == nil || service(t, out, "api").Controller == nil {
		t.Fatal("long-running services got no controller")
	}
	if sts.Name != "web" || *sts.Spec.Replicas != 2 || sts.Spec.Ordinals == nil || sts.Spec.Ordinals.Start != 1 {
		t.Fatalf("statefulset = %s replicas %d ordinals %+v", sts.Name, *sts.Spec.Replicas, sts.Spec.Ordinals)
	}
	// The controller's pods must be the pods kind-compose names: web-1, web-2.
	if web.Pods[0].Name != "web-1" || web.Pods[1].Name != "web-2" {
		t.Fatalf("pods = %s, %s", web.Pods[0].Name, web.Pods[1].Name)
	}
	if sts.Spec.UpdateStrategy.Type != appsv1.OnDeleteStatefulSetStrategyType {
		t.Errorf("update strategy %q: up decides which pods are replaced", sts.Spec.UpdateStrategy.Type)
	}
	if sts.Spec.PodManagementPolicy != appsv1.ParallelPodManagement {
		t.Errorf("pod management %q", sts.Spec.PodManagementPolicy)
	}
	if sts.Spec.ServiceName != "web" {
		t.Errorf("serviceName %q, want the headless Service", sts.Spec.ServiceName)
	}
	sel, err := metav1.LabelSelectorAsSelector(sts.Spec.Selector)
	if err != nil {
		t.Fatal(err)
	}
	if !sel.Matches(labels.Set(web.Pods[0].Labels)) {
		t.Error("the selector does not match the service's own pods")
	}
	oneOff := map[string]string{}
	for k, v := range web.Pods[0].Labels {
		oneOff[k] = v
	}
	oneOff[render.LabelOneOff] = "true"
	if sel.Matches(labels.Set(oneOff)) {
		t.Error("the selector adopts one-off containers")
	}
	if !sel.Matches(labels.Set(sts.Spec.Template.Labels)) {
		t.Error("the template does not match its own selector")
	}
	if sts.Spec.Template.Annotations[render.AnnotationHash] != web.Pods[0].Annotations[render.AnnotationHash] {
		t.Error("the template's config hash differs from the pods'")
	}
	if sts.Spec.Template.Spec.RestartPolicy != corev1.RestartPolicyAlways {
		t.Errorf("template restart policy %q", sts.Spec.Template.Spec.RestartPolicy)
	}
}

func TestNoControllersByDefault(t *testing.T) {
	out, err := render.Render(load(t, "services: {web: {image: nginx, restart: always}}\n"), opts())
	if err != nil {
		t.Fatal(err)
	}
	if service(t, out, "web").Controller != nil {
		t.Fatal("a kind cluster keeps bare pods")
	}
}

func TestReplicaReadsEitherLabel(t *testing.T) {
	own := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{render.LabelReplica: "2"}}}
	ctl := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{render.LabelPodIndex: "3"}}}
	if render.Replica(own) != "2" || render.Replica(ctl) != "3" {
		t.Fatalf("Replica = %q, %q", render.Replica(own), render.Replica(ctl))
	}
}

func TestControllerTemplateIsTheRenderedPod(t *testing.T) {
	p := load(t, `
services:
  web:
    image: nginx
    restart: always
    labels: {com.example.team: games}
    ports: ["8080:80"]
  idle: {image: nginx, restart: always, scale: 0}
`)
	o := opts()
	o.Controllers = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	web := service(t, out, "web")
	pod, tmpl := web.Pods[0], web.Controller.Spec.Template
	for k, v := range pod.Labels {
		if k == render.LabelReplica {
			if _, ok := tmpl.Labels[k]; ok {
				t.Errorf("the template carries the per-replica label %s", k)
			}
			continue
		}
		if tmpl.Labels[k] != v {
			t.Errorf("template label %s = %q, the pod's is %q: other features select pods by their labels", k, tmpl.Labels[k], v)
		}
	}
	for k, v := range pod.Annotations {
		if tmpl.Annotations[k] != v {
			t.Errorf("template annotation %s = %q, want %q", k, tmpl.Annotations[k], v)
		}
	}
	if tmpl.Spec.Hostname != "" {
		t.Errorf("template hostname %q: each replica must get its own", tmpl.Spec.Hostname)
	}
	if len(tmpl.Spec.Containers) != 1 || tmpl.Spec.Containers[0].Image != pod.Spec.Containers[0].Image {
		t.Error("the template's containers differ from the pod's")
	}
	if c := service(t, out, "idle").Controller; c != nil {
		t.Errorf("scale 0 rendered a controller with %d replicas", *c.Spec.Replicas)
	}
}

func TestLoadBalancedControllerPodsAreEndpoints(t *testing.T) {
	p := load(t, "services: {world: {image: nginx, restart: always, ports: [\"8085:8085\"]}}\n")
	o := lbOpts()
	o.Controllers = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := object(out, "Service", "game").(*corev1.Service)
	if lb == nil {
		t.Fatal("no load balancer")
	}
	tmpl := service(t, out, "world").Controller.Spec.Template
	if !labels.SelectorFromSet(lb.Spec.Selector).Matches(labels.Set(tmpl.Labels)) {
		t.Fatalf("the load balancer (%v) does not select the controller's pods (%v): it would have no endpoints",
			lb.Spec.Selector, tmpl.Labels)
	}
	named := false
	for _, cp := range tmpl.Spec.Containers[0].Ports {
		named = named || cp.Name == "p8085"
	}
	if !named {
		t.Fatal("the controller's pods do not declare the port the load balancer targets by name")
	}
}

// deploy.mode: global on a target with controllers is a DaemonSet (#114):
// OnDelete, its pods always restarting, selected by the global label so no
// bare pod of the service is adopted, and no pods named at render time.
func TestGlobalServiceIsADaemonSet(t *testing.T) {
	p := load(t, `
services:
  agent:
    image: busybox
    command: sleep 3600
    deploy: {mode: global}
  scaled:
    image: busybox
    restart: "no"
    deploy: {mode: global, replicas: 3}
  plain: {image: nginx, restart: always}
`)
	o := opts()
	o.Controllers = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	agent := service(t, out, "agent")
	ds := agent.DaemonSet
	if ds == nil {
		t.Fatal("deploy.mode: global rendered no DaemonSet")
	}
	if agent.Controller != nil || len(agent.Pods) != 0 || agent.Replicas != 0 {
		t.Errorf("global service: statefulset %v, %d pods, %d replicas; want only the DaemonSet",
			agent.Controller != nil, len(agent.Pods), agent.Replicas)
	}
	if ds.Name != "agent" || ds.Kind != "DaemonSet" {
		t.Errorf("daemonset %s/%s", ds.Kind, ds.Name)
	}
	if ds.Spec.UpdateStrategy.Type != appsv1.OnDeleteDaemonSetStrategyType {
		t.Errorf("update strategy %q: up decides which pods are replaced", ds.Spec.UpdateStrategy.Type)
	}
	tmpl := ds.Spec.Template
	if tmpl.Spec.RestartPolicy != corev1.RestartPolicyAlways {
		t.Errorf("template restart policy %q: the API accepts only Always for a DaemonSet", tmpl.Spec.RestartPolicy)
	}
	if tmpl.Spec.Hostname != "" {
		t.Errorf("template hostname %q: each pod must get its own", tmpl.Spec.Hostname)
	}
	if _, ok := tmpl.Labels[render.LabelReplica]; ok {
		t.Error("the template carries a replica number; the engine numbers global pods at runtime")
	}
	if agent.Template == nil || tmpl.Annotations[render.AnnotationHash] == "" ||
		tmpl.Annotations[render.AnnotationHash] != agent.Template.Annotations[render.AnnotationHash] {
		t.Error("the template's config hash is missing or differs from Service.Template's")
	}
	if !render.Global(&corev1.Pod{ObjectMeta: tmpl.ObjectMeta}) {
		t.Error("the DaemonSet's pods do not carry the global label the engine finds them by")
	}
	sel, err := metav1.LabelSelectorAsSelector(ds.Spec.Selector)
	if err != nil {
		t.Fatal(err)
	}
	if !sel.Matches(labels.Set(tmpl.Labels)) {
		t.Error("the template does not match its own selector")
	}
	bare := map[string]string{}
	for k, v := range tmpl.Labels {
		if k != render.LabelGlobal {
			bare[k] = v
		}
	}
	if sel.Matches(labels.Set(bare)) {
		t.Error("the selector adopts a bare pod of the service")
	}
	oneOff := map[string]string{render.LabelOneOff: "true"}
	for k, v := range tmpl.Labels {
		oneOff[k] = v
	}
	if sel.Matches(labels.Set(oneOff)) {
		t.Error("the selector adopts one-off containers")
	}
	if service(t, out, "plain").DaemonSet != nil {
		t.Error("a replicated service got a DaemonSet")
	}
	for _, want := range []string{
		"service scaled: deploy.replicas cannot be used with deploy.mode: global",
		"service scaled: deploy.mode: global runs as a DaemonSet, whose pods always restart",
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
		if strings.Contains(w, "not supported") || strings.Contains(w, "service agent:") {
			t.Errorf("unexpected warning: %s", w)
		}
	}
}

func TestGlobalServiceRefusesContainerName(t *testing.T) {
	p := load(t, "services: {agent: {image: busybox, container_name: one, deploy: {mode: global}}}\n")
	o := opts()
	o.Controllers = true
	if _, err := render.Render(p, o); err == nil || !strings.Contains(err.Error(), "deploy.mode: global") {
		t.Fatalf("err = %v, want container_name refused beside deploy.mode: global", err)
	}
}

func TestGlobalServiceOnClaimsIsWarned(t *testing.T) {
	p := load(
		t,
		"services: {agent: {image: busybox, deploy: {mode: global}, volumes: [\"data:/data\"]}}\nvolumes: {data: {}}\n",
	)
	o := opts()
	o.Controllers = true
	o.ClaimVolumes = true
	out, err := render.Render(p, o)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range out.Warnings {
		found = found || strings.Contains(w, "ReadWriteOnce")
	}
	if !found {
		t.Fatalf("no ReadWriteOnce warning in %v", out.Warnings)
	}
}
