// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/render"
)

func TestPickArch(t *testing.T) {
	cases := []struct {
		counts map[string]int
		arch   string
		mixed  bool
	}{
		{counts: map[string]int{"amd64": 3}, arch: "amd64"},
		{counts: map[string]int{"amd64": 1, "arm64": 4}, arch: "arm64", mixed: true},
		{counts: map[string]int{"arm64": 2, "amd64": 2}, arch: "amd64", mixed: true}, // tie: alphabetical
		{counts: map[string]int{}, arch: ""},
	}
	for _, c := range cases {
		arch, mixed := pickArch(c.counts)
		if arch != c.arch || mixed != c.mixed {
			t.Errorf("pickArch(%v) = %s %v, want %s %v", c.counts, arch, mixed, c.arch, c.mixed)
		}
	}
}

func TestBuiltRef(t *testing.T) {
	r := &Remote{registry: "123456789012.dkr.ecr.us-east-1.amazonaws.com"}
	// No local image: the tag falls back, and the registry is prefixed.
	if got := r.builtRef(
		"kc-test-nope-web",
	); got != "123456789012.dkr.ecr.us-east-1.amazonaws.com/kc-test-nope-web:latest" {
		t.Errorf("builtRef = %s", got)
	}
	if got := r.builtRef("ghcr.io/me/app:1.2"); !strings.HasPrefix(got, "ghcr.io/me/app:") {
		t.Errorf("a name with its own registry host must keep it: %s", got)
	}
	if got := (&Remote{}).builtRef("app-web"); got != "app-web" {
		t.Errorf("with no registry there is nowhere to push; got %s", got)
	}
	for repo, want := range map[string]bool{
		"ghcr.io/me/app": true, "localhost/app": true, "localhost:5000/app": true,
		"me/app": false, "app": false,
	} {
		if got := hasRegistryHost(repo); got != want {
			t.Errorf("hasRegistryHost(%s) = %v", repo, got)
		}
	}
}

func TestPushHint(t *testing.T) {
	h := pushHint("123456789012.dkr.ecr.eu-west-2.amazonaws.com/app:kc-abc")
	if !strings.Contains(h, "--region eu-west-2") || !strings.Contains(h, "does not create") {
		t.Errorf("ECR hint = %q", h)
	}
	if pushHint("ghcr.io/me/app:1") != "" {
		t.Error("no ECR hint for another registry")
	}
}

func TestParseOwnerReadsThePortsAnnotation(t *testing.T) {
	owners := render.ParsePortsAnnotation("p1119=login:1119/tcp,u53=dns:53/udp")
	svc, target, proto, ok := parseOwner(owners["u53"])
	if !ok || svc != "dns" || target != 53 || proto != "udp" {
		t.Fatalf("parseOwner(%q) = %q %d %q %v", owners["u53"], svc, target, proto, ok)
	}
	for _, bad := range []string{"", "login", "login:x/tcp", "login:1119", "login:70000/tcp"} {
		if _, _, _, ok := parseOwner(bad); ok {
			t.Errorf("parseOwner(%q) accepted", bad)
		}
	}
}
