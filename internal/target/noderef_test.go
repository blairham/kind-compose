// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import "testing"

func TestNodeImageRef(t *testing.T) {
	cases := map[string]string{
		"chaos-basic-api":                   "docker.io/library/chaos-basic-api:latest",
		"chaos-basic-api:v2":                "docker.io/library/chaos-basic-api:v2",
		"blairham/api":                      "docker.io/blairham/api:latest",
		"ghcr.io/owner/api:1.0":             "ghcr.io/owner/api:1.0",
		"localhost:5000/api":                "localhost:5000/api:latest",
		"registry.example.com:443/team/api": "registry.example.com:443/team/api:latest",
		"api@sha256:abc":                    "docker.io/library/api@sha256:abc",
	}
	for in, want := range cases {
		if got := nodeImageRef(in); got != want {
			t.Errorf("nodeImageRef(%q) = %q, want %q", in, got, want)
		}
	}
}
