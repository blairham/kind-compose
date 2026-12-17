// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/render"
)

// stuckReasons says why a service's pods that are not ready are stuck, as
// ": pod: reason; ..." for a timeout's message, or "" when nothing says. A
// container's waiting reason comes first (ImagePullBackOff,
// CrashLoopBackOff); otherwise the pod's latest warning event. That event is
// the only sign of a pod a vcluster's host refused (over quota, or against
// pod security): it stays Pending with a SyncError and nothing else.
func (e *Engine) stuckReasons(ctx context.Context, cs kubernetes.Interface, service string) string {
	// Called once the wait's deadline has passed, with that deadline
	// removed: these few reads get their own.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pods, err := cs.CoreV1().Pods(e.Namespace()).List(ctx, metav1.ListOptions{
		LabelSelector: render.LabelProject + "=" + dnsName(e.Project.Name) + "," + render.LabelService + "=" + service,
	})
	if err != nil || len(pods.Items) == 0 {
		return ""
	}
	var events []corev1.Event
	if ev, err := cs.CoreV1().Events(e.Namespace()).List(ctx, metav1.ListOptions{
		FieldSelector: "type=Warning,involvedObject.kind=Pod",
	}); err == nil {
		events = ev.Items
	}
	var why []string
	for i := range pods.Items {
		p := &pods.Items[i]
		if r := stuckReason(p, events); r != "" {
			why = append(why, p.Name+": "+r)
		}
	}
	if len(why) == 0 {
		return ""
	}
	sort.Strings(why)
	return ": " + strings.Join(why, "; ")
}

// stuckReason is why one pod is not ready, or "".
func stuckReason(p *corev1.Pod, events []corev1.Event) string {
	for _, c := range p.Status.ContainerStatuses {
		if w := c.State.Waiting; w != nil && w.Reason != "" && w.Reason != "ContainerCreating" {
			if w.Message != "" {
				return clip(w.Reason + ": " + w.Message)
			}
			return w.Reason
		}
	}
	var latest *corev1.Event
	for i := range events {
		ev := &events[i]
		if ev.InvolvedObject.Name != p.Name || (ev.InvolvedObject.UID != "" && ev.InvolvedObject.UID != p.UID) {
			continue
		}
		if latest == nil || eventTime(ev).After(eventTime(latest)) {
			latest = ev
		}
	}
	if latest == nil {
		return ""
	}
	return clip(latest.Reason + ": " + latest.Message)
}

func eventTime(ev *corev1.Event) time.Time {
	switch {
	case !ev.EventTime.IsZero():
		return ev.EventTime.Time
	case !ev.LastTimestamp.IsZero():
		return ev.LastTimestamp.Time
	}
	return ev.FirstTimestamp.Time
}

// clip keeps a reason to one readable line.
func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 300 {
		return s[:297] + "..."
	}
	return s
}
