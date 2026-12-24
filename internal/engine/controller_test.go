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

func globalPod(name, service, node string, created time.Time, deleting bool) corev1.Pod {
	p := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Labels:            map[string]string{render.LabelService: service, render.LabelGlobal: "true"},
			CreationTimestamp: metav1.NewTime(created),
		},
		Spec: corev1.PodSpec{NodeName: node},
	}
	if deleting {
		now := metav1.NewTime(created)
		p.DeletionTimestamp = &now
	}
	return p
}

// A DaemonSet's pods are numbered per service by node name, from 1; pods
// being deleted and pods not yet on a node come last, so a live pod keeps
// its number while its replacement is created (#114).
func TestNumberGlobalSortsByNode(t *testing.T) {
	t0 := time.Unix(1_700_000_000, 0)
	pods := []corev1.Pod{
		globalPod("agent-zz9", "agent", "worker-b", t0, false),
		globalPod("agent-old", "agent", "worker-a", t0, true),
		globalPod("agent-new", "agent", "worker-a", t0.Add(time.Second), false),
		globalPod("agent-pnd", "agent", "", t0, false),
		globalPod("logs-a", "logs", "worker-b", t0, false),
		{ObjectMeta: metav1.ObjectMeta{Name: "web-1", Labels: map[string]string{
			render.LabelService: "web", render.LabelReplica: "1",
		}}},
	}
	numberGlobal(pods)
	want := map[string]string{
		"agent-new": "agent-1",
		"agent-zz9": "agent-2",
		"agent-pnd": "agent-3",
		"agent-old": "agent-4",
		"logs-a":    "logs-1",
		"web-1":     "web-1",
	}
	for i := range pods {
		p := &pods[i]
		if got := containerName(p); got != want[p.Name] {
			t.Errorf("%s shows as %s, want %s", p.Name, got, want[p.Name])
		}
	}
	// exec --index and logs --index read the number as they read a bare pod's
	if render.Replica(&pods[0]) != "2" {
		t.Errorf("Replica(agent-zz9) = %q, want 2", render.Replica(&pods[0]))
	}
}
