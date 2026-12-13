// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

// ExtensionKey is the service-level extension kind-compose reads: settings a
// pod needs on Kubernetes that compose has no spelling for. docker compose
// ignores every x- key, so a file that uses it still runs under docker.
//
//	services:
//	  sync:
//	    x-kind-compose:
//	      serviceAccount: data-sync
//	      tolerations:
//	        - {key: workload, operator: Equal, value: batch, effect: NoSchedule}
const ExtensionKey = "x-kind-compose"

// extension is ExtensionKey's content. Unknown keys are an error, so a typo
// is reported instead of silently doing nothing.
type extension struct {
	ServiceAccount string              `json:"serviceAccount,omitempty"`
	Tolerations    []corev1.Toleration `json:"tolerations,omitempty"`
}

// serviceExtension decodes a service's x-kind-compose block.
func serviceExtension(s *types.ServiceConfig) (extension, error) {
	var ext extension
	raw, ok := s.Extensions[ExtensionKey]
	if !ok || raw == nil {
		return ext, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return ext, fmt.Errorf("service %s: %s: %w", s.Name, ExtensionKey, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ext); err != nil {
		return ext, fmt.Errorf("service %s: %s: %w", s.Name, ExtensionKey, err)
	}
	return ext, nil
}

// schedule applies what decides where and as whom a service's pods run:
// placement constraints, the target's selector for built images, and the
// x-kind-compose service account and tolerations.
func (r *renderer) schedule(s *types.ServiceConfig, spec *corev1.PodSpec) error {
	ext, err := serviceExtension(s)
	if err != nil {
		return err
	}
	spec.NodeSelector = r.nodeSelector(s)
	spec.ServiceAccountName = ext.ServiceAccount
	spec.Tolerations = ext.Tolerations
	return nil
}

// nodeSelector maps deploy.placement.constraints (Swarm's
// `node.labels.<key> == <value>`, node.hostname, node.platform.os/arch) onto
// a nodeSelector, merged with the target's selector for built images. What a
// selector cannot say (!=, preferences, max_replicas_per_node) is reported,
// never dropped silently.
func (r *renderer) nodeSelector(s *types.ServiceConfig) map[string]string {
	sel := map[string]string{}
	if s.Build != nil {
		for k, v := range r.o.BuiltNodeSelector {
			sel[k] = v
		}
	}
	if s.Deploy != nil {
		pl := s.Deploy.Placement
		for _, c := range pl.Constraints {
			key, value, ok := placementConstraint(c)
			if !ok {
				r.warnf(
					s.Name,
					"placement constraint %q is not supported (only == on node.labels, node.hostname, node.platform) and is ignored",
					c,
				)
				continue
			}
			sel[key] = value
		}
		if len(pl.Preferences) > 0 {
			r.warnf(s.Name, "placement preferences are not supported and are ignored")
		}
		if pl.MaxReplicas > 0 {
			r.warnf(s.Name, "placement max_replicas_per_node is not supported and is ignored")
		}
	}
	if len(sel) == 0 {
		return nil
	}
	return sel
}

// placementConstraint reads one `<attribute> == <value>` constraint as a node
// label and value.
func placementConstraint(c string) (key, value string, ok bool) {
	attr, value, found := strings.Cut(c, "==")
	if !found {
		return "", "", false
	}
	attr, value = strings.TrimSpace(attr), strings.TrimSpace(value)
	if value == "" || strings.HasSuffix(attr, "!") {
		return "", "", false
	}
	switch {
	case strings.HasPrefix(attr, "node.labels."):
		key = strings.TrimPrefix(attr, "node.labels.")
	case attr == "node.hostname":
		key = "kubernetes.io/hostname"
	case attr == "node.platform.os":
		key = "kubernetes.io/os"
	case attr == "node.platform.arch":
		key = "kubernetes.io/arch"
		value = goArch(value)
	default:
		return "", "", false
	}
	return key, value, key != ""
}

// goArch turns Swarm's architecture names (uname's) into Kubernetes' (Go's).
func goArch(a string) string {
	switch a {
	case "x86_64":
		return "amd64"
	case "aarch64":
		return "arm64"
	}
	return a
}
