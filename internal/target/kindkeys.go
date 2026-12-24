// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"strings"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/render"
)

// remoteKeys are a provider target's registry, volumeSize, storageClass and
// publish, honored on the kind cluster its provider gives (#109), so a
// cluster shaped like the one it imitates (kind-aws: gp3 storage classes, a
// load balancer controller, an ECR stand-in) runs the project as that
// cluster would. A plain kind: target has none of them.
type remoteKeys struct {
	// lb publishes through one LoadBalancer Service instead of the port
	// proxy.
	lb *render.LoadBalancer
	// registry is where built images are pushed, instead of loaded; the
	// nodes pull them from there.
	registry string
	// push is the handle's registry_push (#121): a registry host the nodes
	// pull from, mapped to the address docker on this machine pushes it at.
	// It lets registry: keep the name the project uses on the real cluster
	// (an ECR host) while the push goes to the provider's stand-in.
	push map[string]string
	// claimSize and storageClass are set with claims: named volumes are
	// claims instead of node directories.
	claimSize    string
	storageClass string
	claims       bool
}

// remoteKeysOf is t's keys a kind handle honors.
func remoteKeysOf(project string, t config.Target) remoteKeys {
	k := remoteKeys{registry: t.Registry, storageClass: t.StorageClass, claimSize: t.VolumeSize}
	if t.StorageClass != "" || t.VolumeSize != "" {
		k.claims = true
		if k.claimSize == "" {
			k.claimSize = config.DefaultVolumeSize
		}
	}
	if t.LoadBalanced() {
		name := t.Publish.Name
		if name == "" {
			name = compose.DNSName(project) + "-published"
		}
		k.lb = &render.LoadBalancer{Name: name, Class: t.Publish.LoadBalancerClass, Annotations: t.Publish.Annotations}
	}
	return k
}

// renderOptions applies the keys over the kind target's options.
func (rk remoteKeys) renderOptions(o *render.Options) {
	if rk.claims {
		o.ClaimVolumes = true
		o.ClaimSize = rk.claimSize
		o.StorageClass = rk.storageClass
	}
	if rk.lb != nil {
		o.LoadBalancer = rk.lb
		o.NoNodePorts = true
	}
	if rk.registry != "" {
		registry := rk.registry
		o.ImageRef = func(image string, built bool) string {
			if !built {
				return image
			}
			return builtRef(registry, image)
		}
	}
}

// pushes reports whether im is pushed to the registry rather than loaded.
func (rk remoteKeys) pushes(im Image) bool {
	return rk.registry != "" && im.Built && im.Ref != im.Source && strings.Contains(im.Ref, "/")
}

// pushRef is where docker pushes ref from this machine: ref with its
// registry host replaced by the handle's push address for that host, or ref
// itself when the handle maps no such host. The repository and tag are
// kept, so the nodes find what was pushed under ref.
func (rk remoteKeys) pushRef(ref string) string {
	host, rest, found := strings.Cut(ref, "/")
	if !found {
		return ref
	}
	for name, addr := range rk.push {
		if addr != "" && strings.EqualFold(name, host) {
			return addr + "/" + rest
		}
	}
	return ref
}

// publishLoadBalanced is Publish under publish: loadBalancer: the Service
// is one of the project's objects, applied with the rest, so all that is
// left is to remove a port proxy an earlier up started.
func (k *Kind) publishLoadBalanced(ctx context.Context) error {
	if _, err := docker.Inspect(ctx, k.proxy()); errors.Is(err, docker.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	_, err := docker.Output(ctx, "rm", "--force", k.proxy())
	return err
}

// lbBindings reads the published ports back from the LoadBalancer Service.
func (k *Kind) lbBindings(ctx context.Context) ([]Binding, error) {
	c, err := k.Connect(ctx)
	if errors.Is(err, ErrNotRunning) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return lbBindings(ctx, c.Config, k.Namespace(), k.keys.lb.Name)
}
