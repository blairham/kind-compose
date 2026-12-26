// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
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
//	      secretEnv:
//	        AWS_ACCESS_KEY_ID: {secret: kind-aws-iam, key: app.data-sync.AWS_ACCESS_KEY_ID}
const ExtensionKey = "x-kind-compose"

// extension is ExtensionKey's content. Unknown keys are an error, so a typo
// is reported instead of silently doing nothing.
type extension struct {
	ServiceAccount string              `json:"serviceAccount,omitempty"`
	Tolerations    []corev1.Toleration `json:"tolerations,omitempty"`
	// SecretEnv names environment variables whose values are a Secret's
	// keys, in the project's namespace: what compose's literal environment
	// cannot say, such as credentials made by the same up.
	SecretEnv map[string]secretKey `json:"secretEnv,omitempty"`
	// ReadinessHTTP is an httpGet readiness probe, for an image with no
	// shell or HTTP client for a healthcheck to run. It replaces the probe a
	// healthcheck would give; docker keeps the healthcheck.
	ReadinessHTTP *httpProbe `json:"readinessHTTP,omitempty"`
	// ReadinessTCP is a tcpSocket readiness probe: ready while the container
	// accepts a connection on port. Like readinessHTTP, it replaces a
	// healthcheck's probe.
	ReadinessTCP *tcpProbe `json:"readinessTCP,omitempty"`
}

// httpProbe is a readiness probe by HTTP GET: ready while path answers 2xx or
// 3xx on the container's port.
type httpProbe struct {
	Path   string `json:"path"`
	Scheme string `json:"scheme,omitempty"` // HTTP (the default) or HTTPS
	Port   int32  `json:"port"`
}

// tcpProbe is a readiness probe by TCP connect.
type tcpProbe struct {
	Port int32 `json:"port"`
}

// readinessTCP is the extension's tcpSocket probe for service s, or why it
// is not one.
func readinessTCP(s *types.ServiceConfig, p *tcpProbe) (*corev1.Probe, error) {
	if p.Port < 1 || p.Port > 65535 {
		return nil, fmt.Errorf("service %s: %s: readinessTCP port must be 1 to 65535", s.Name, ExtensionKey)
	}
	return &corev1.Probe{
		ProbeHandler:  corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(p.Port)}},
		PeriodSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 3,
	}, nil
}

// readinessHTTP is the extension's httpGet probe for service s, or why it is
// not one.
func readinessHTTP(s *types.ServiceConfig, p *httpProbe) (*corev1.Probe, error) {
	bad := func(why string) error {
		return fmt.Errorf("service %s: %s: readinessHTTP %s", s.Name, ExtensionKey, why)
	}
	if !strings.HasPrefix(p.Path, "/") {
		return nil, bad("path must start with /")
	}
	if p.Port < 1 || p.Port > 65535 {
		return nil, bad("port must be 1 to 65535")
	}
	scheme := corev1.URISchemeHTTP
	switch strings.ToUpper(p.Scheme) {
	case "", "HTTP":
	case "HTTPS":
		scheme = corev1.URISchemeHTTPS
	default:
		return nil, bad("scheme must be HTTP or HTTPS")
	}
	return &corev1.Probe{
		ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{
			Path: p.Path, Port: intstr.FromInt32(p.Port), Scheme: scheme,
		}},
		PeriodSeconds: 5, TimeoutSeconds: 2, FailureThreshold: 3,
	}, nil
}

// secretKey is one key of a Secret: {secret, key}, or {composeSecret}, one of
// the project's own compose secrets, whose Secret kind-compose renders (a
// fragment's secret, kind-compose #92: its object's name is kind-compose's
// business, not the fragment's).
type secretKey struct {
	Secret        string `json:"secret,omitempty"`
	Key           string `json:"key,omitempty"`
	ComposeSecret string `json:"composeSecret,omitempty"`
}

// secretEnv adds the extension's secretEnv to c, sorted by name. A name
// environment: also sets is an error: which one wins would be a guess. A
// composeSecret's content is part of the pod's hash, as a mounted secret's
// is, so a changed password recreates the pod.
func (r *renderer) secretEnv(s *types.ServiceConfig, ext extension, c *corev1.Container, hashParts *[]string) error {
	names := make([]string, 0, len(ext.SecretEnv))
	for name := range ext.SecretEnv {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ref := ext.SecretEnv[name]
		if ref.ComposeSecret != "" {
			if ref.Secret != "" || ref.Key != "" {
				return fmt.Errorf("service %s: %s: secretEnv %s takes composeSecret or secret and key, not both",
					s.Name, ExtensionKey, name)
			}
			var err error
			if ref, err = r.composeSecret(s, name, ref.ComposeSecret, hashParts); err != nil {
				return err
			}
		}
		if ref.Secret == "" || ref.Key == "" {
			return fmt.Errorf("service %s: %s: secretEnv %s needs secret and key", s.Name, ExtensionKey, name)
		}
		if _, ok := s.Environment[name]; ok {
			return fmt.Errorf("service %s: %s: secretEnv %s is also in environment", s.Name, ExtensionKey, name)
		}
		c.Env = append(c.Env, corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: ref.Secret},
				Key:                  ref.Key,
			},
		}})
	}
	return nil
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
// x-kind-compose service account and tolerations; and the extension's
// readinessHTTP and secretEnv, on the service's container.
func (r *renderer) schedule(s *types.ServiceConfig, spec *corev1.PodSpec, hashParts *[]string) error {
	ext, err := serviceExtension(s)
	if err != nil {
		return err
	}
	spec.NodeSelector = r.nodeSelector(s)
	spec.ServiceAccountName = ext.ServiceAccount
	spec.Tolerations = ext.Tolerations
	if ext.ReadinessHTTP != nil {
		p, err := readinessHTTP(s, ext.ReadinessHTTP)
		if err != nil {
			return err
		}
		spec.Containers[0].ReadinessProbe = p
	}
	if ext.ReadinessTCP != nil {
		if ext.ReadinessHTTP != nil {
			return fmt.Errorf("service %s: %s: readinessHTTP and readinessTCP are two probes; give one", s.Name, ExtensionKey)
		}
		p, err := readinessTCP(s, ext.ReadinessTCP)
		if err != nil {
			return err
		}
		spec.Containers[0].ReadinessProbe = p
	}
	return r.secretEnv(s, ext, &spec.Containers[0], hashParts)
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

// composeSecret is the Secret and key the project's compose secret key
// renders to, rendering it if no service mounts it. An external secret is
// the user's own object, with keys of its own: name one with secret and key.
func (r *renderer) composeSecret(s *types.ServiceConfig, env, key string, hashParts *[]string) (secretKey, error) {
	obj, ok := r.p.Secrets[key]
	if !ok {
		return secretKey{}, fmt.Errorf("service %s: %s: secretEnv %s: secret %q is not defined",
			s.Name, ExtensionKey, env, key)
	}
	if bool(obj.External) {
		return secretKey{}, fmt.Errorf("service %s: %s: secretEnv %s: secret %q is external: name it with secret and key",
			s.Name, ExtensionKey, env, key)
	}
	src, hash, err := r.fileObject(s.Name, kindSecret, key, types.FileObjectConfig(obj), types.FileReferenceConfig{})
	if err != nil {
		return secretKey{}, err
	}
	*hashParts = append(*hashParts, hash)
	return secretKey{Secret: src.Secret.SecretName, Key: contentKey}, nil
}
