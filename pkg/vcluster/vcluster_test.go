// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package vcluster

import "testing"

// Names vcluster 0.38.1 gave objects it synced to the host.
func TestHostNameMatchesVCluster(t *testing.T) {
	for _, c := range []struct{ name, ns, vc, want string }{
		{"data-sync", "probe", "vcpi", "data-sync-x-probe-x-vcpi"},
		{
			"validatingadmissionpolicy-status-controller", "kube-system", "vcpi",
			"validatingadmissionpolicy-status-controller-x-kube-s-35d9acc771",
		},
	} {
		if got := HostName(c.name, c.ns, c.vc); got != c.want {
			t.Errorf("HostName(%s, %s, %s) = %s, want %s", c.name, c.ns, c.vc, got, c.want)
		}
	}
	// Exactly 63 characters is kept as it is.
	n := "a23456789012345678901234567890123456789012345678901234"
	if got := HostName(n, "ns", "v"); got != n+"-x-ns-x-v" || len(got) != 63 {
		t.Errorf("63 characters: %s (%d)", got, len(got))
	}
}
