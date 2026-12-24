// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"github.com/compose-spec/compose-go/v2/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// LabelPodIndex is the label the StatefulSet controller gives each of its
// pods: the pod's ordinal, which kind-compose starts at 1 so it is the
// replica number compose shows.
const LabelPodIndex = "apps.kubernetes.io/pod-index"

// LabelGlobal marks the pods of a deploy.mode: global service, which a
// DaemonSet runs. Their names are the controller's, not kind-compose's, and
// they carry no replica number: the engine finds them by label and numbers
// them when it lists them (see Replica).
const LabelGlobal = "kind-compose/global"

// Replica is a pod's replica number, from the label kind-compose writes on
// the pods it creates or the one the StatefulSet controller writes on its
// own. A DaemonSet's pods have neither until the engine numbers them.
func Replica(p *corev1.Pod) string {
	if v := p.Labels[LabelReplica]; v != "" {
		return v
	}
	return p.Labels[LabelPodIndex]
}

// Global reports whether a pod belongs to a deploy.mode: global service.
func Global(p *corev1.Pod) bool { return p.Labels[LabelGlobal] == labelTrue }

// controlled reports whether a service's pods are run by a StatefulSet:
// on a target that asks for it (a cluster whose nodes come and go), a
// service compose would keep running (restart: always or unless-stopped).
// A container_name names a single pod the controller cannot name, so such a
// service stays a bare pod.
func (r *renderer) controlled(s *types.ServiceConfig) bool {
	return r.o.Controllers && !r.global(s) && s.ContainerName == "" && restartPolicy(s) == corev1.RestartPolicyAlways
}

// global reports whether a service runs one pod per node, as a DaemonSet:
// deploy.mode: global, on a target whose nodes come and go. On a kind
// cluster (one node) it would be one pod, so there the mode is reported and
// the service rendered as replicated (deployMode).
func (r *renderer) global(s *types.ServiceConfig) bool {
	return r.o.Controllers && s.Deploy != nil && s.Deploy.Mode == "global"
}

// controllerTemplate is the pod template a controller creates a service's
// pods from: the rendered pod itself, so the controller's pods carry exactly
// what kind-compose's own would (labels other features select on, the
// config hash, the spec), less what differs per replica.
func (r *renderer) controllerTemplate(s *types.ServiceConfig, pod *corev1.Pod) corev1.PodTemplateSpec {
	tmpl := metav1.ObjectMeta{Labels: map[string]string{}, Annotations: map[string]string{}}
	for k, v := range pod.Labels {
		if k != LabelReplica {
			tmpl.Labels[k] = v
		}
	}
	for k, v := range pod.Annotations {
		tmpl.Annotations[k] = v
	}
	spec := pod.Spec.DeepCopy()
	if s.Hostname == "" {
		spec.Hostname = "" // the controller names each pod's host after the pod
	}
	return corev1.PodTemplateSpec{ObjectMeta: tmpl, Spec: *spec}
}

// controllerSelector selects a service's pods, never a one-off container of
// it (run), which a controller must not adopt.
func (r *renderer) controllerSelector(s *types.ServiceConfig) *metav1.LabelSelector {
	return &metav1.LabelSelector{
		MatchLabels: r.selector(s.Name),
		MatchExpressions: []metav1.LabelSelectorRequirement{
			{Key: LabelOneOff, Operator: metav1.LabelSelectorOpDoesNotExist},
		},
	}
}

// statefulSet runs a service's replicas. Its pods are named as kind-compose
// names its own (<service>-1 ... <service>-N, by starting the ordinals at
// 1), so everything that finds a container by name works unchanged; the
// controller only adds what bare pods lack: a pod lost with its node is
// created again.
//
// Updates are OnDelete: the controller never replaces a pod on its own.
// up decides, as it does for bare pods, which pods changed and deletes
// those, and the controller creates them again from the new template. So a
// pod is never replaced while its old self still holds a ReadWriteOnce
// volume, and an unchanged pod is never touched.
func (r *renderer) statefulSet(s *types.ServiceConfig, dns string, pod *corev1.Pod, replicas int) *appsv1.StatefulSet {
	n := int32(replicas)
	return &appsv1.StatefulSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"},
		ObjectMeta: r.meta(dns, map[string]string{LabelService: dns}),
		Spec: appsv1.StatefulSetSpec{
			Replicas:            &n,
			Ordinals:            &appsv1.StatefulSetOrdinals{Start: 1},
			ServiceName:         dns,
			Selector:            r.controllerSelector(s),
			PodManagementPolicy: appsv1.ParallelPodManagement,
			UpdateStrategy:      appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType},
			Template:            r.controllerTemplate(s, pod),
		},
	}
}

// daemonSet runs a deploy.mode: global service, one pod on every node that
// can take it. The controller names the pods and the node set decides how
// many there are, so nothing about them is known at render time: the engine
// finds them by label and numbers them by node when it lists them.
//
// Updates are OnDelete, as for a StatefulSet: up compares each pod's config
// hash with the template's and deletes those that differ, and the
// controller creates them again from the new template.
func (r *renderer) daemonSet(s *types.ServiceConfig, dns string, pod *corev1.Pod) *appsv1.DaemonSet {
	// Only pods made from this template: a bare pod the service ran before
	// (another mode, another target) is never adopted; up removes it.
	sel := r.controllerSelector(s)
	sel.MatchLabels[LabelGlobal] = labelTrue
	return &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DaemonSet"},
		ObjectMeta: r.meta(dns, map[string]string{LabelService: dns}),
		Spec: appsv1.DaemonSetSpec{
			Selector:       sel,
			UpdateStrategy: appsv1.DaemonSetUpdateStrategy{Type: appsv1.OnDeleteDaemonSetStrategyType},
			Template:       r.controllerTemplate(s, pod),
		},
	}
}
