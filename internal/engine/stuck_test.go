// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func warning(pod, reason, msg string, at time.Time) corev1.Event {
	return corev1.Event{
		InvolvedObject: corev1.ObjectReference{Kind: "Pod", Name: pod},
		Type:           corev1.EventTypeWarning, Reason: reason, Message: msg,
		LastTimestamp: metav1.NewTime(at),
	}
}

// A pod a vcluster's host refused has no container status at all; its only
// trace is a SyncError event, which must win over older warnings.
func TestStuckReasonQuotesTheLatestWarning(t *testing.T) {
	now := time.Now()
	p := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "priv-1"}}
	events := []corev1.Event{
		warning("priv-1", "FailedScheduling", "0/1 nodes", now.Add(-time.Minute)),
		warning("priv-1", "SyncError", "violates PodSecurity\n \"baseline\"", now),
		warning("other-1", "SyncError", "not this pod", now.Add(time.Minute)),
	}
	if got := stuckReason(p, events); got != `SyncError: violates PodSecurity "baseline"` {
		t.Errorf("reason %q", got)
	}
}

// A container's own waiting reason says more than an event.
func TestStuckReasonPrefersTheContainersWaitingReason(t *testing.T) {
	p := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web-1"},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
				Reason: "ImagePullBackOff", Message: "pull access denied",
			}},
		}}},
	}
	events := []corev1.Event{warning("web-1", "Failed", "something", time.Now())}
	if got := stuckReason(p, events); got != "ImagePullBackOff: pull access denied" {
		t.Errorf("reason %q", got)
	}
	p.Status.ContainerStatuses[0].State.Waiting = &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}
	if got := stuckReason(p, events); !strings.HasPrefix(got, "Failed:") {
		t.Errorf("ContainerCreating is not a reason; got %q", got)
	}
}
