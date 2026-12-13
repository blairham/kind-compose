// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/blairham/kind-compose/internal/render"
)

func testPod(hash string, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web-1", Annotations: map[string]string{render.AnnotationHash: hash}},
		Status:     corev1.PodStatus{Phase: phase},
	}
}

func TestPodAction(t *testing.T) {
	want := testPod("a", "")
	deleting := testPod("a", corev1.PodRunning)
	deleting.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	cases := []struct {
		name string
		cur  *corev1.Pod
		opts UpOptions
		want string
	}{
		{"no pod", nil, UpOptions{}, actionCreate},
		{"same config, running", testPod("a", corev1.PodRunning), UpOptions{}, actionKeep},
		{"changed config", testPod("b", corev1.PodRunning), UpOptions{}, actionRecreate},
		{"changed config, -no-recreate", testPod("b", corev1.PodRunning), UpOptions{NoRecreate: true}, actionKeep},
		{"same config, -force-recreate", testPod("a", corev1.PodRunning), UpOptions{ForceRecreate: true}, actionRecreate},
		{"same config, exited", testPod("a", corev1.PodSucceeded), UpOptions{}, actionStart},
		{"changed config, exited", testPod("b", corev1.PodFailed), UpOptions{}, actionRecreate},
		{"being deleted", deleting, UpOptions{}, actionRecreate},
	}
	for _, c := range cases {
		if got := podAction(want, c.cur, c.opts); got != c.want {
			t.Errorf("%s: podAction = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSameObjectIgnoresApplyBookkeeping(t *testing.T) {
	before := `{"metadata":{"name":"x","resourceVersion":"1","generation":1,"managedFields":[{"time":"t1"}]},"data":{"k":"v"}}`
	cases := []struct {
		after string
		want  bool
	}{
		{
			`{"metadata":{"name":"x","resourceVersion":"2","generation":2,"managedFields":[{"time":"t2"}]},"data":{"k":"v"}}`,
			true,
		},
		{`{"metadata":{"name":"x","resourceVersion":"1"},"data":{"k":"changed"}}`, false},
		{`{"metadata":{"name":"x","resourceVersion":"1","labels":{"a":"b"}},"data":{"k":"v"}}`, false},
	}
	for _, c := range cases {
		got, err := sameObject([]byte(before), []byte(c.after))
		if err != nil || got != c.want {
			t.Errorf("sameObject(%s) = %v, %v; want %v", c.after, got, err, c.want)
		}
	}
}

func TestLoadBalancerOf(t *testing.T) {
	lb := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "game"},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
	}
	headless := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "web"}, Spec: corev1.ServiceSpec{ClusterIP: "None"}}
	if got := loadBalancerOf(&render.Output{Objects: []render.Object{headless, lb}}); got != "game" {
		t.Errorf("loadBalancerOf = %q, want game", got)
	}
	if got := loadBalancerOf(&render.Output{Objects: []render.Object{headless}}); got != "" {
		t.Errorf("loadBalancerOf without one = %q", got)
	}
}
