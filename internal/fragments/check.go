// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// topLevel are the keys a rendered model may hold: services and what they use.
var topLevel = []string{"services", "volumes", "networks", "configs", "secrets"}

// Check refuses a rendered model that says where it runs, which only the
// project may say (docs/design-fragments.md, "What a fragment may not say"):
// a published host port, a bind mount of a host path, deploy.placement,
// x-kind-compose beyond secretEnv, host networking, a volume backed by a host device, or a
// top-level key beyond services and what they use. It returns the model's
// service names, sorted. The check is the host's, so no source plugin can
// widen it.
func Check(compose []byte) ([]string, error) {
	var m map[string]any
	if err := yaml.Unmarshal(compose, &m); err != nil {
		return nil, fmt.Errorf("the source plugin's model is not YAML: %w", err)
	}
	var errs []error
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(topLevel, k) {
			errs = append(errs, fmt.Errorf("top-level %s: a fragment may set only %s", k, strings.Join(topLevel, ", ")))
		}
	}
	services := asMap(m["services"])
	for _, name := range slices.Sorted(maps.Keys(services)) {
		errs = append(errs, checkService(name, asMap(services[name]))...)
	}
	volumes := asMap(m["volumes"])
	for _, name := range slices.Sorted(maps.Keys(volumes)) {
		if _, ok := asMap(asMap(volumes[name])["driver_opts"])["device"]; ok {
			errs = append(errs, fmt.Errorf("volume %s: driver_opts.device names a host path", name))
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("rendered fragments say where they run, which only the project may say "+
			"(through patches: or its own compose files):\n%w", errors.Join(errs...))
	}
	return slices.Sorted(maps.Keys(services)), nil
}

func checkService(name string, s map[string]any) []error {
	var errs []error
	for _, p := range asList(s["ports"]) {
		if published(p) {
			errs = append(errs, fmt.Errorf("service %s: ports: %v publishes a host port", name, p))
		}
	}
	for _, v := range asList(s["volumes"]) {
		if bind(v) {
			errs = append(errs, fmt.Errorf("service %s: volumes: %v mounts a host path", name, v))
		}
	}
	if d, ok := s["deploy"].(map[string]any); ok {
		if _, ok := d["placement"]; ok {
			errs = append(errs, fmt.Errorf("service %s: deploy.placement", name))
		}
	}
	// secretEnv places nothing: it is how a fragment reads a secret it was
	// handed (#92). Every other key of the extension says where the service
	// runs, or is one a later release may add, so it stays the project's.
	if ext, ok := s["x-kind-compose"]; ok {
		var placing []string
		m, isMap := ext.(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if k != "secretEnv" {
				placing = append(placing, k)
			}
		}
		switch {
		case !isMap:
			errs = append(errs, fmt.Errorf("service %s: x-kind-compose", name))
		case len(placing) > 0:
			errs = append(errs, fmt.Errorf("service %s: x-kind-compose.%s (a fragment may set only secretEnv)",
				name, strings.Join(placing, ", x-kind-compose.")))
		}
	}
	for _, k := range []string{"network_mode", "pid", "ipc"} {
		if s[k] == "host" {
			errs = append(errs, fmt.Errorf("service %s: %s: host", name, k))
		}
	}
	return errs
}

// asMap is v as a mapping, or nil when it is not one.
func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

// asList is v as a sequence, or nil when it is not one.
func asList(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

// published reports whether a ports: entry binds a host port: the short
// syntax with a host part ("8080:80", "127.0.0.1:8080:80"), or the long one
// with published set.
func published(p any) bool {
	switch p := p.(type) {
	case string:
		return strings.Contains(strings.SplitN(p, "/", 2)[0], ":")
	case map[string]any:
		v, ok := p["published"]
		return ok && v != nil && v != ""
	}
	return false
}

// bind reports whether a volumes: entry mounts a host path: the short syntax
// with a path source, or the long one with type: bind.
func bind(v any) bool {
	switch v := v.(type) {
	case string:
		src, _, ok := strings.Cut(v, ":")
		return ok && (strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") || strings.HasPrefix(src, "~") ||
			strings.HasPrefix(src, "$"))
	case map[string]any:
		return v["type"] == "bind"
	}
	return false
}
