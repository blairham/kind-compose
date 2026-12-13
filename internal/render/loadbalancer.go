// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// LabelPublished marks the pods a LoadBalancer Service selects: the
// replicas of services that publish ports, never one-off containers.
const LabelPublished = "kind-compose/published"

// kindService is a Service's kind, and labelTrue a label's "yes".
const (
	kindService = "Service"
	labelTrue   = "true"
)

// AnnotationPorts on the LoadBalancer Service maps each of its port names to
// the compose service and port it carries ("web:80/tcp"), so ps and port can
// say which service a load-balanced port belongs to.
const AnnotationPorts = "kind-compose/ports"

// LoadBalancer publishes a project's ports through one Service of type
// LoadBalancer instead of forwarding them to this machine.
type LoadBalancer struct {
	Annotations map[string]string
	// Name is the Service's name.
	Name string
	// Class is spec.loadBalancerClass, e.g. service.k8s.aws/nlb; "" lets
	// the cluster's default controller take it.
	Class string
}

// lbPort is one published port on the load balancer.
type lbPort struct {
	name    string
	service string
	proto   corev1.Protocol
	port    int32
	target  int32
}

// lbPorts names a service's published ports for a load balancer. One
// Service carries every service's ports and targets each by name, so a pod
// is an endpoint only for the ports it declares: the name is unique per
// load balancer port (p8080, u53 for UDP), and a container port can carry
// only one name, so it may be published once.
func lbPorts(s *types.ServiceConfig) ([]lbPort, error) {
	var out []lbPort
	byTarget := map[portKey]string{}
	for _, p := range s.Ports {
		proto := protocol(p.Protocol)
		port := int32(p.Target)
		if p.Published != "" {
			n, err := strconv.ParseInt(p.Published, 10, 32)
			if err != nil {
				return nil, fmt.Errorf("published port %q: a load balancer needs a single port, not a range", p.Published)
			}
			port = int32(n)
		}
		prefix := "p"
		if proto == corev1.ProtocolUDP {
			prefix = "u"
		}
		name := fmt.Sprintf("%s%d", prefix, port)
		k := portKey{port: int32(p.Target), proto: proto}
		if other, ok := byTarget[k]; ok && other != name {
			return nil, fmt.Errorf(
				"container port %d/%s is published twice; through a load balancer each container port is published once",
				k.port, strings.ToLower(string(proto)),
			)
		}
		byTarget[k] = name
		out = append(out, lbPort{name: name, service: s.Name, port: port, target: int32(p.Target), proto: proto})
	}
	return out, nil
}

// nameContainerPorts gives the container ports a load balancer targets
// their names.
func nameContainerPorts(c *corev1.Container, ports []lbPort) {
	for i := range c.Ports {
		for _, p := range ports {
			if c.Ports[i].ContainerPort == p.target && c.Ports[i].Protocol == p.proto {
				c.Ports[i].Name = p.name
			}
		}
	}
}

// loadBalancer emits the project's LoadBalancer Service over every
// service's published ports.
func (r *renderer) loadBalancer(ports []lbPort) error {
	lb := r.o.LoadBalancer
	if lb == nil || len(ports) == 0 {
		return nil
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].name < ports[j].name })
	owners := map[string]string{}
	var specPorts []corev1.ServicePort
	for _, p := range ports {
		desc := fmt.Sprintf("%s:%d/%s", p.service, p.target, strings.ToLower(string(p.proto)))
		if other, ok := owners[p.name]; ok {
			return fmt.Errorf("port %s is published twice on the load balancer (%s and %s)", p.name[1:], other, desc)
		}
		owners[p.name] = desc
		specPorts = append(specPorts, corev1.ServicePort{
			Name: p.name, Port: p.port, Protocol: p.proto, TargetPort: intstr.FromString(p.name),
		})
	}
	annotations := map[string]string{}
	for k, v := range lb.Annotations {
		annotations[k] = v
	}
	annotations[AnnotationPorts] = portsAnnotation(owners)
	meta := r.meta(lb.Name, nil)
	meta.Annotations = annotations
	svc := &corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: kindService},
		ObjectMeta: meta,
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeLoadBalancer,
			Selector: map[string]string{
				LabelProject:   r.meta("", nil).Labels[LabelProject],
				LabelPublished: labelTrue,
			},
			Ports: specPorts,
		},
	}
	if lb.Class != "" {
		class := lb.Class
		svc.Spec.LoadBalancerClass = &class
	}
	r.objs = append(r.objs, svc)
	return nil
}

// portsAnnotation writes AnnotationPorts: "p8080=web:80/tcp,...", sorted.
func portsAnnotation(owners map[string]string) string {
	names := make([]string, 0, len(owners))
	for n := range owners {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, n+"="+owners[n])
	}
	return strings.Join(parts, ",")
}

// ParsePortsAnnotation reads AnnotationPorts back: port name → "service:target/proto".
func ParsePortsAnnotation(v string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(v, ",") {
		if name, owner, ok := strings.Cut(part, "="); ok {
			out[name] = owner
		}
	}
	return out
}
