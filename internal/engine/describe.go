// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// Description is `kind-compose describe`: where a running project is and how
// to find each service's pods, for tools that drive the project through
// Kubernetes rather than through kind-compose.
type Description struct {
	Project string `json:"project"`
	Target  string `json:"target"`
	// TargetType is "kind" for a kind cluster kind-compose manages, or
	// "context" for an existing cluster reached through a kube context.
	TargetType string `json:"targetType"`
	Cluster    string `json:"cluster"`
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context"`
	Namespace  string `json:"namespace"`
	// Host is set when the project runs in a virtual cluster
	// (isolation: vcluster): the cluster that runs it, and the namespace
	// that holds it there. Kubeconfig and Context above are the virtual
	// cluster's. What must run once per real cluster, or read the real
	// nodes (a Prometheus scraping the kubelets), belongs on Host.
	Host     *HostDescription     `json:"host,omitempty"`
	Services []ServiceDescription `json:"services"`
	// Provider is a provider: target's Describe of the services it installed
	// beside the project (endpoints, credentials as Secret references, the
	// CA), as the provider reported it. Absent for other targets.
	Provider json.RawMessage `json:"provider,omitempty"`
}

// HostDescription is the real cluster under a virtual one.
type HostDescription struct {
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context"`
	Namespace  string `json:"namespace"`
}

// ServiceDescription is one service of a Description.
type ServiceDescription struct {
	// Controller is set when a controller runs the service's pods, on remote
	// targets: a StatefulSet (restart: always or unless-stopped) or a
	// DaemonSet (deploy.mode: global, Replicas 0); nil means bare pods.
	Controller *ControllerDescription `json:"controller,omitempty"`
	// MatchLabels selects the service's pods, one-off containers (run)
	// included; LabelSelector is the same selector without them.
	MatchLabels   map[string]string `json:"matchLabels"`
	Name          string            `json:"name"`
	LabelSelector string            `json:"labelSelector"`
	Container     string            `json:"container"`
	Ports         []PortDescription `json:"ports,omitempty"`
	Published     []PublishedPort   `json:"published,omitempty"`
	Replicas      int               `json:"replicas"`
}

// ControllerDescription names the workload that runs a service's pods.
type ControllerDescription struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// PublishedPort is a container port reachable from this machine.
type PublishedPort struct {
	HostIP   string `json:"hostIP"`
	HostPort string `json:"hostPort"`
	Protocol string `json:"protocol"`
	Target   uint32 `json:"target"`
}

// PortDescription is a port the service's container declares.
type PortDescription struct {
	Protocol string `json:"protocol"`
	Port     int32  `json:"port"`
}

// Describe is `kind-compose describe`: the running project.
func (e *Engine) Describe(ctx context.Context) (*Description, error) {
	c, err := e.Target.Connect(ctx)
	if err != nil {
		return nil, e.noCluster(err)
	}
	o := e.renderOptions(ctx)
	// Neither callback changes what describe reports, and both ask docker.
	o.ImageHealthcheck, o.ImageRef = nil, nil
	out, err := render.Render(e.Project, o)
	if err != nil {
		return nil, err
	}
	bindings, err := e.Target.Bindings(ctx)
	if err != nil {
		return nil, err
	}
	d := describe(e.Project.Name, e.TargetName, e.targetType(), e.Target.Describe(), c, out, bindings)
	if pd, ok := e.Target.(target.ProviderDescriber); ok {
		if d.Provider, err = pd.ProviderDescription(ctx); err != nil {
			return nil, err
		}
	}
	return &d, nil
}

// Target types in a Description.
const (
	targetTypeKind    = "kind"
	targetTypeContext = "context"
	// targetTypeCluster is a session's cluster, which no kind-compose.yml
	// names.
	targetTypeCluster = "cluster"
)

func (e *Engine) targetType() string {
	if e.File == nil {
		return targetTypeCluster
	}
	if t, ok := e.File.Targets[e.TargetName]; ok && t.Kind == nil {
		return targetTypeContext
	}
	return targetTypeKind
}

// describe assembles a Description from what the engine looked up.
func describe(
	project, targetName, targetType, cluster string,
	c *target.Cluster,
	out *render.Output,
	bindings []target.Binding,
) Description {
	d := Description{
		Project:    project,
		Target:     targetName,
		TargetType: targetType,
		Cluster:    cluster,
		Kubeconfig: c.Kubeconfig,
		Context:    c.Context,
		Namespace:  c.Namespace,
		Services:   make([]ServiceDescription, 0, len(out.Services)),
	}
	if h := c.Host; h != nil {
		d.Host = &HostDescription{Kubeconfig: h.Kubeconfig, Context: h.Context, Namespace: h.Namespace}
	}
	for _, s := range out.Services {
		labels := render.Selector(project, s.Name)
		sd := ServiceDescription{
			Name:          s.Name,
			MatchLabels:   labels,
			LabelSelector: labelSelector(labels) + ",!" + render.LabelOneOff,
			Container:     s.DNSName,
			Replicas:      s.Replicas,
		}
		if s.Controller != nil {
			sd.Controller = &ControllerDescription{Kind: "StatefulSet", Name: s.Controller.Name}
		}
		if s.DaemonSet != nil {
			sd.Controller = &ControllerDescription{Kind: "DaemonSet", Name: s.DaemonSet.Name}
		}
		sd.Ports = containerPorts(s)
		sd.Published = published(bindings, s.Name)
		d.Services = append(d.Services, sd)
	}
	sort.Slice(d.Services, func(i, j int) bool { return d.Services[i].Name < d.Services[j].Name })
	return d
}

// containerPorts are the ports of s's own container in its pod template.
func containerPorts(s *render.Service) []PortDescription {
	pod := s.Pod()
	if pod == nil {
		return nil
	}
	var out []PortDescription
	for _, ctr := range pod.Spec.Containers {
		if ctr.Name != s.DNSName {
			continue
		}
		for _, p := range ctr.Ports {
			out = append(out, PortDescription{Port: p.ContainerPort, Protocol: string(p.Protocol)})
		}
	}
	return out
}

// published are the ports bindings publish on this machine for service.
func published(bindings []target.Binding, service string) []PublishedPort {
	var out []PublishedPort
	for _, b := range bindings {
		if b.Service == service {
			out = append(out, PublishedPort{HostIP: b.HostIP, HostPort: b.HostPort, Protocol: b.Protocol, Target: b.Target})
		}
	}
	return out
}

// labelSelector writes matchLabels as kubectl's -l syntax, keys sorted.
func labelSelector(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+labels[k])
	}
	return strings.Join(parts, ",")
}
