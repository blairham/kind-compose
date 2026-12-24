// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestManifestResourcePaths(t *testing.T) {
	for _, tc := range []struct {
		gvr        schema.GroupVersionResource
		name, want string
	}{
		{schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}, "a", "/api/v1/namespaces/demo/configmaps/a"},
		{
			schema.GroupVersionResource{Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "roles"},
			"",
			"/apis/rbac.authorization.k8s.io/v1/namespaces/demo/roles",
		},
	} {
		if got := resourcePath(tc.gvr, "demo", tc.name); got != tc.want {
			t.Errorf("resourcePath(%v, %q) = %q, want %q", tc.gvr, tc.name, got, tc.want)
		}
		// the record keeps a resource as a string; it must read back the same
		if back, ok := parseGVR(gvrString(tc.gvr)); !ok || back != tc.gvr {
			t.Errorf("parseGVR(gvrString(%v)) = %v, %v", tc.gvr, back, ok)
		}
	}
	for _, bad := range []string{"", "v1", "/v1", "a/b/"} {
		if _, ok := parseGVR(bad); ok {
			t.Errorf("parseGVR(%q) accepted", bad)
		}
	}
}
