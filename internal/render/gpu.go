// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// gpus maps compose's GPU requests (gpus:, and deploy.resources.reservations
// .devices entries with the gpu capability) onto the extended resource the
// vendor's device plugin advertises, so the scheduler places the pod on a
// node with a free GPU and the plugin hands it one. An extended resource is
// requested by its limit alone; Kubernetes sets the request to match.
//
// What a resource count cannot say is reported: count: all (compose's
// default when a device entry gives no count) asks for one GPU, and
// device_ids ask for as many GPUs as they name, any of them.
func (r *renderer) gpus(s *types.ServiceConfig, c *corev1.Container) {
	reqs := append([]types.DeviceRequest{}, s.Gpus...)
	if s.Deploy != nil && s.Deploy.Resources.Reservations != nil {
		for _, d := range s.Deploy.Resources.Reservations.Devices {
			if hasCapability(d.Capabilities, "gpu") {
				reqs = append(reqs, d)
				continue
			}
			r.warnf(s.Name, "device reservation with capabilities %v is not supported and is ignored", d.Capabilities)
		}
	}
	counts := map[corev1.ResourceName]int64{}
	for _, d := range reqs {
		name, ok := gpuResource(d.Driver)
		if !ok {
			r.warnf(s.Name, "GPU driver %q has no known Kubernetes resource and is ignored (nvidia and amd are)", d.Driver)
			continue
		}
		n := int64(d.Count)
		switch {
		case len(d.IDs) > 0:
			n = int64(len(d.IDs))
			r.warnf(s.Name, "device_ids cannot pick a GPU on Kubernetes: requesting %d of %s, any of them", n, name)
		case n <= 0:
			n = 1
			r.warnf(s.Name, "a request for all GPUs cannot be expressed on Kubernetes: requesting 1 %s", name)
		}
		counts[name] += n
	}
	if len(counts) == 0 {
		return
	}
	if c.Resources.Limits == nil {
		c.Resources.Limits = corev1.ResourceList{}
	}
	for name, n := range counts {
		c.Resources.Limits[name] = *resource.NewQuantity(n, resource.DecimalSI)
	}
}

// gpuResource is the device plugin's resource for a compose GPU driver.
func gpuResource(driver string) (corev1.ResourceName, bool) {
	switch driver {
	case "", "nvidia":
		return "nvidia.com/gpu", true
	case "amd":
		return "amd.com/gpu", true
	}
	return "", false
}

func hasCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}
