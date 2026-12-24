// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"fmt"
	"slices"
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

// running numbers n global pods of service on nodes node-01..node-n, all
// running, as projectPods would list them.
func running(service string, n int) []corev1.Pod {
	t0 := time.Unix(1_700_000_000, 0)
	pods := make([]corev1.Pod, 0, n)
	for i := 1; i <= n; i++ {
		p := globalPod(fmt.Sprintf("%s-x%02d", service, i), service, fmt.Sprintf("node-%02d", i), t0, false)
		p.Status.Phase = corev1.PodRunning
		pods = append(pods, p)
	}
	numberGlobal(pods)
	return pods
}

// exec --index past a global service's pods names the index and the count,
// not "not running": the service is fine, there are only that many nodes
// (#126).
func TestPickReplicaOutOfRange(t *testing.T) {
	pods := running("agent", 3)
	p, err := pickReplica(pods, "agent", 2)
	if err != nil || containerName(p) != "agent-2" {
		t.Fatalf("--index 2 = %v, %v; want agent-2", p, err)
	}
	_, err = pickReplica(pods, "agent", 5)
	want := `--index 5 is out of range: service "agent" has 3 containers`
	if err == nil || err.Error() != want {
		t.Errorf("--index 5 error = %v, want %q", err, want)
	}
	_, err = pickReplica(pods[:1], "agent", 2)
	if want := `--index 2 is out of range: service "agent" has 1 container`; err == nil || err.Error() != want {
		t.Errorf("--index 2 of one error = %v, want %q", err, want)
	}
	// with no pods at all the service is not running
	_, err = pickReplica(nil, "agent", 1)
	if want := `service "agent" is not running`; err == nil || err.Error() != want {
		t.Errorf("no pods error = %v, want %q", err, want)
	}
}

// The logs prefix is wide enough for a global service's runtime numbers,
// which the compose file cannot predict: agent-10 on ten nodes (#126).
func TestPrefixWidthGlobal(t *testing.T) {
	pods := running("agent", 10)
	if got := prefixWidth(len("agent-1"), pods, 0); got != len("agent-10") {
		t.Errorf("width = %d, want %d", got, len("agent-10"))
	}
	// logs --index 3 streams agent-3 only
	if got := prefixWidth(len("agent-1"), pods, 3); got != len("agent-3") {
		t.Errorf("width with --index 3 = %d, want %d", got, len("agent-3"))
	}
	// never narrower than the compose file's names
	if got := prefixWidth(len("database-1"), pods, 0); got != len("database-1") {
		t.Errorf("width = %d, want %d", got, len("database-1"))
	}
}

// A DaemonSet's pods being removed (the service is replicated again) are
// deleted by their real names and reported as <service>-<n> (#126).
func TestUnwantedShowsRuntimeNumber(t *testing.T) {
	pods := append(running("agent", 2), corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "agent-1", Labels: map[string]string{render.LabelService: "agent", render.LabelReplica: "1"},
	}})
	global, rest := splitGlobal(pods)
	if len(global) != 2 || len(rest) != 1 || rest[0].Name != "agent-1" {
		t.Fatalf("splitGlobal = %d global, %v rest", len(global), rest)
	}
	names, shown := unwanted(pods, map[string]bool{"agent-1": true})
	if want := []string{"agent-x01", "agent-x02"}; !slices.Equal(names, want) {
		t.Errorf("deleted %v, want %v", names, want)
	}
	if want := []string{"agent-1", "agent-2"}; !slices.Equal(shown, want) {
		t.Errorf("reported %v, want %v", shown, want)
	}
}
