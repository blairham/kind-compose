// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"reflect"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/render"
)

func port(service string, target uint32, proto, ip, published string, nodePort int32) Port {
	return Port{
		PublishedPort: render.PublishedPort{
			Service:   service,
			Target:    target,
			Protocol:  proto,
			HostIP:    ip,
			Published: published,
		},
		NodePort: nodePort,
	}
}

func TestPublishSpec(t *testing.T) {
	for want, p := range map[string]Port{
		"30001":                port("web", 80, "tcp", "", "", 30001),
		"8080:30001":           port("web", 80, "tcp", "", "8080", 30001),
		"127.0.0.1:8080:30001": port("web", 80, "tcp", "127.0.0.1", "8080", 30001),
		"127.0.0.1::30001":     port("web", 80, "tcp", "127.0.0.1", "", 30001),
		"5353:30002/udp":       port("dns", 53, "udp", "", "5353", 30002),
		"8000-8005:30003":      port("web", 80, "tcp", "", "8000-8005", 30003),
	} {
		if got := publishSpec(p); got != want {
			t.Errorf("publishSpec(%+v) = %q, want %q", p, got, want)
		}
	}
}

func TestProxyPlan(t *testing.T) {
	// The same target published twice shares one forward; the order of the
	// input does not change the plan, so an unchanged set is not republished.
	a := []Port{
		port("web", 80, "tcp", "", "8081", 30001),
		port("dns", 53, "udp", "", "5353", 30002),
		port("web", 80, "tcp", "127.0.0.1", "8080", 30001),
	}
	b := []Port{a[2], a[1], a[0]}
	pa, fa, ra := proxyPlan(a, "node")
	pb, fb, rb := proxyPlan(b, "node")
	if !reflect.DeepEqual(pa, pb) || !reflect.DeepEqual(fa, fb) || !reflect.DeepEqual(ra, rb) {
		t.Fatalf("plan depends on input order:\n%v\n%v", pa, pb)
	}
	if len(pa) != 6 || len(fa) != 2 || len(ra) != 2 {
		t.Fatalf("publish=%v forwards=%v record=%v", pa, fa, ra)
	}
	if !strings.Contains(fa[0], "TCP-LISTEN:30001") || !strings.Contains(fa[1], "UDP-LISTEN:30002") ||
		!strings.HasSuffix(fa[1], "UDP:node:30002") {
		t.Fatalf("forwards = %v", fa)
	}
}

func TestProxyNamePerProjectOnSharedClusters(t *testing.T) {
	owned := &Kind{name: "kind-compose-app", project: "app"}
	a := &Kind{name: "k8s", project: "app", shared: true}
	b := &Kind{name: "k8s", project: "my_api", shared: true}
	if owned.proxy() != "kind-compose-app-ports" {
		t.Errorf("owned proxy = %s", owned.proxy())
	}
	if a.proxy() == b.proxy() || a.proxy() != "k8s-app-ports" || b.proxy() != "k8s-my-api-ports" {
		t.Errorf("shared proxies must differ per project: %s %s", a.proxy(), b.proxy())
	}
}

func TestSafeVolumeName(t *testing.T) {
	for name, want := range map[string]bool{
		"app_data": true, "app-data.1": true,
		"": false, ".": false, "..": false, "../etc": false, "a/b": false, "a\\b": false, "a\x00b": false,
	} {
		if got := safeVolumeName(name); got != want {
			t.Errorf("safeVolumeName(%q) = %v, want %v", name, got, want)
		}
	}
}
