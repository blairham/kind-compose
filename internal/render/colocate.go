// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// hostnameTopology is the node label a "same node" affinity keys on.
const hostnameTopology = "kubernetes.io/hostname"

// colocations finds, for a target whose named volumes are claims, the
// services each long-running service must share a node with.
//
// On compose, two services that mount one named volume share it; a claim
// is ReadWriteOnce (what every block-storage class offers), so it attaches
// to one node, and a second pod on another node never starts. So a service
// that runs alongside an earlier one (in dependency order) on a shared
// volume gets a required affinity to it. Only services that keep running
// (restart: always or unless-stopped) count: a one-shot finishes before
// what depends on it starts, and a finished pod releases its volume.
func colocations(p *types.Project, order []string) map[string][]string {
	byVolume := map[string][]string{}
	out := map[string][]string{}
	for _, name := range order {
		s := p.Services[name]
		if restartPolicy(&s) != corev1.RestartPolicyAlways {
			continue
		}
		seen := map[string]bool{}
		for _, v := range s.Volumes {
			if v.Type != types.VolumeTypeVolume || v.Source == "" {
				continue
			}
			vol := v.Source
			if cfg, ok := p.Volumes[v.Source]; ok && cfg.Name != "" {
				vol = cfg.Name
			}
			for _, other := range byVolume[vol] {
				if !seen[other] {
					seen[other] = true
					out[name] = append(out[name], other)
				}
			}
			byVolume[vol] = append(byVolume[vol], name)
		}
	}
	return out
}

// colocate requires a service's pods to run on the node of each service it
// shares a volume with (see colocations).
func (r *renderer) colocate(s *types.ServiceConfig, spec *corev1.PodSpec) {
	with := r.colocated[s.Name]
	if len(with) == 0 || r.global(s) {
		// a global service runs on every node: pinning it to one would
		// leave the rest of its pods unschedulable
		return
	}
	terms := make([]corev1.PodAffinityTerm, 0, len(with))
	for _, other := range with {
		terms = append(terms, corev1.PodAffinityTerm{
			LabelSelector: &metav1.LabelSelector{MatchLabels: r.selector(other)},
			TopologyKey:   hostnameTopology,
		})
	}
	if spec.Affinity == nil {
		spec.Affinity = &corev1.Affinity{}
	}
	spec.Affinity.PodAffinity = &corev1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: terms}
}
