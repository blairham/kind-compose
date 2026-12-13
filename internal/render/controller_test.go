// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render_test

import (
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
