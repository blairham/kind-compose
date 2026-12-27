// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"strings"

	"k8s.io/client-go/discovery"

	"github.com/blairham/kind-compose/internal/docker"
)

const keyEnabled = "enabled"

// The vcluster's own resource quota. Its API Service is a NodePort with two
// ports (the API and the stand-in kubelet), and the quota covers the host
// namespace it lives in, so the default of none refuses the vcluster itself.
var vclusterQuota = map[string]any{
	"services.nodeports":     32,
	"services.loadbalancers": 0,
	"count/pods":             100,
}

// vclusterValues are the chart values for a project's vcluster on host.
//
// Network policy is on, so another project's pods cannot reach this one's.
// Two holes are opened in it: ingress from the kind network, which is where
// published ports arrive (the proxy forwards to a node port, and the node
// reaches the pod from its own address, outside the pods' range); and
// egress to a Prometheus in the host's monitoring namespace, which chaos-lab
// reads container usage from. kube-dns and the vcluster's control plane are
// allowed by the chart itself.
func vclusterValues(ctx context.Context, host *Cluster, loadBalanced bool) (map[string]any, error) {
	subnets, err := kindSubnets(ctx)
	if err != nil {
		return nil, err
	}
	v := vclusterValuesFor(subnets, hasMetricsAPI(host))
	if loadBalanced {
		allowLoadBalancer(v)
	}
	return v, nil
}

// allowLoadBalancer raises the quota's services.loadbalancers from none to
// one, for a provider's publish: loadBalancer (#120): the one Service syncs
// to the host namespace the quota covers, and is refused there otherwise.
// Only then, so a vcluster without it keeps the values it was installed
// with and is not upgraded.
func allowLoadBalancer(values map[string]any) {
	if quota := valuesQuota(values); quota != nil {
		quota["services.loadbalancers"] = 1
	}
}

// valuesQuota is the resource quota in vclusterValuesFor's values, or nil.
func valuesQuota(values map[string]any) map[string]any {
	policies, ok := values["policies"].(map[string]any)
	if !ok {
		return nil
	}
	rq, ok := policies["resourceQuota"].(map[string]any)
	if !ok {
		return nil
	}
	if quota, ok := rq["quota"].(map[string]any); ok {
		return quota
	}
	return nil
}

// vclusterValuesFor is vclusterValues for the kind network's subnets, with
// the metrics server when the host serves the metrics API.
func vclusterValuesFor(subnets []string, metrics bool) map[string]any {
	ingress := make([]any, 0, len(subnets))
	for _, s := range subnets {
		ingress = append(ingress, map[string]any{"from": []any{map[string]any{"ipBlock": map[string]any{"cidr": s}}}})
	}
	v := map[string]any{
		"controlPlane": map[string]any{
			"statefulSet": map[string]any{"image": map[string]any{"repository": "loft-sh/vcluster-oss"}},
			"service":     map[string]any{"spec": map[string]any{"type": "NodePort"}},
		},
		"policies": map[string]any{
			"networkPolicy": map[string]any{
				keyEnabled: true,
				"workload": map[string]any{
					"ingress": ingress,
					"egress": []any{map[string]any{
						"to": []any{map[string]any{
							"namespaceSelector": map[string]any{
								"matchLabels": map[string]any{"kubernetes.io/metadata.name": "monitoring"},
							},
							"podSelector": map[string]any{"matchLabels": map[string]any{"app": "prometheus"}},
						}},
						"ports": []any{map[string]any{"port": 9090, "protocol": "TCP"}},
					}},
				},
			},
			"resourceQuota": map[string]any{keyEnabled: true, "quota": maps.Clone(vclusterQuota)},
			"limitRange":    map[string]any{keyEnabled: true},
		},
		// A pod runs as its own ServiceAccount's copy on the host, so a target
		// provider can grant it Pod Identity there (vcluster.HostName).
		"sync": map[string]any{"toHost": map[string]any{"serviceAccounts": map[string]any{keyEnabled: true}}},
	}
	if metrics {
		v["integrations"] = map[string]any{"metricsServer": map[string]any{keyEnabled: true}}
	}
	return v
}

// kindSubnets are the kind docker network's IPv4 and IPv6 subnets.
func kindSubnets(ctx context.Context) ([]string, error) {
	out, err := docker.Output(ctx, "network", "inspect", kindNetwork,
		"--format", "{{range .IPAM.Config}}{{.Subnet}} {{end}}")
	if err != nil {
		return nil, fmt.Errorf("the kind network's subnets: %w", err)
	}
	var subnets []string
	for s := range strings.FieldsSeq(string(out)) {
		if _, _, err := net.ParseCIDR(s); err == nil {
			subnets = append(subnets, s)
		}
	}
	if len(subnets) == 0 {
		return nil, errors.New("the kind network has no subnet")
	}
	return subnets, nil
}

// hasMetricsAPI is whether the host serves metrics.k8s.io, so the vcluster
// can pass `kubectl top` through to it.
func hasMetricsAPI(host *Cluster) bool {
	dc, err := discovery.NewDiscoveryClientForConfig(host.Config)
	if err != nil {
		return false
	}
	_, err = dc.ServerResourcesForGroupVersion("metrics.k8s.io/v1beta1")
	return err == nil
}
