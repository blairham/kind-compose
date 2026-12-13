// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"github.com/compose-spec/compose-go/v2/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// LabelPodIndex is the label the StatefulSet controller gives each of its
// pods: the pod's ordinal, which kind-compose starts at 1 so it is the
// replica number compose shows.
const LabelPodIndex = "apps.kubernetes.io/pod-index"

// Replica is a pod's replica number, from the label kind-compose writes on
// the pods it creates or the one the StatefulSet controller writes on its
// own.
func Replica(p *corev1.Pod) string {
	if v := p.Labels[LabelReplica]; v != "" {
		return v
	}
	return p.Labels[LabelPodIndex]
}

// controlled reports whether a service's pods are run by a StatefulSet:
// on a target that asks for it (a cluster whose nodes come and go), a
// service compose would keep running (restart: always or unless-stopped).
// A container_name names a single pod the controller cannot name, so such a
// service stays a bare pod.
func (r *renderer) controlled(s *types.ServiceConfig) bool {
	return r.o.Controllers && s.ContainerName == "" && restartPolicy(s) == corev1.RestartPolicyAlways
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
func (r *renderer) statefulSet(
	s *types.ServiceConfig,
	dns string,
	spec corev1.PodSpec,
	hash string,
	replicas int,
) *appsv1.StatefulSet {
	labels := r.selector(s.Name)
	tmpl := r.meta("", labels)
	tmpl.Name, tmpl.Namespace = "", ""
	tmpl.Annotations = map[string]string{AnnotationHash: hash}
	for k, v := range s.Labels {
		if len(validation.IsQualifiedName(k)) == 0 {
			tmpl.Annotations[k] = v
		}
	}
	for k, v := range s.Annotations {
		if len(validation.IsQualifiedName(k)) == 0 {
			tmpl.Annotations[k] = v
		}
	}
	n := int32(replicas)
	return &appsv1.StatefulSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"},
		ObjectMeta: r.meta(dns, map[string]string{LabelService: dns}),
		Spec: appsv1.StatefulSetSpec{
			Replicas:    &n,
			Ordinals:    &appsv1.StatefulSetOrdinals{Start: 1},
			ServiceName: dns,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
				// a one-off container of the service (run) is never adopted
				MatchExpressions: []metav1.LabelSelectorRequirement{
					{Key: LabelOneOff, Operator: metav1.LabelSelectorOpDoesNotExist},
				},
			},
			PodManagementPolicy: appsv1.ParallelPodManagement,
			UpdateStrategy:      appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType},
			Template:            corev1.PodTemplateSpec{ObjectMeta: tmpl, Spec: *spec.DeepCopy()},
		},
	}
}
