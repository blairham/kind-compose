// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"

	"github.com/blairham/kind-compose/internal/config"
)

// The kubeconfig vcluster writes points at its in-cluster Service and names
// its context after itself; the one kind-compose hands out points at the API
// proxy on this machine, under a context named for the project.
func TestVClusterKubeconfigIsPointedAtTheProxy(t *testing.T) {
	raw := []byte(`apiVersion: v1
kind: Config
clusters: [{name: my-vcluster, cluster: {server: "https://vc.basic:443", certificate-authority-data: Zm9v}}]
users: [{name: my-vcluster, user: {client-certificate-data: Zm9v, client-key-data: Zm9v}}]
contexts: [{name: my-vcluster, context: {cluster: my-vcluster, user: my-vcluster}}]
current-context: my-vcluster
`)
	out, err := vclusterKubeconfig(raw, "https://127.0.0.1:32769", "vcluster-basic")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := clientcmd.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	ctx, ok := cfg.Contexts["vcluster-basic"]
	if !ok || cfg.CurrentContext != "vcluster-basic" || len(cfg.Contexts) != 1 {
		t.Fatalf("contexts %v, current %q; want only vcluster-basic", cfg.Contexts, cfg.CurrentContext)
	}
	if got := cfg.Clusters[ctx.Cluster].Server; got != "https://127.0.0.1:32769" {
		t.Errorf("server %q, want the proxy", got)
	}
	if _, err := vclusterKubeconfig(nil, "https://x", "c"); err == nil {
		t.Error("an empty secret gave a kubeconfig")
	}
}

// Isolation needs a cluster other projects share: a project's own cluster
// is isolated already.
func TestVClusterNeedsASharedCluster(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	own, err := New("app", "local", config.Target{Kind: &config.KindTarget{Isolation: config.IsolationVCluster}}, nil)
	if err == nil || !strings.Contains(err.Error(), "shared") {
		t.Fatalf("target %v, err %v; want a refusal naming shared", own, err)
	}
	tg, err := New("app", "local", config.Target{Kind: &config.KindTarget{
		Name: "k8s", Shared: true, Isolation: config.IsolationVCluster,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	vc, ok := tg.(*VCluster)
	if !ok {
		t.Fatalf("target %T, want *VCluster", tg)
	}
	if vc.Describe() != "vcluster app on kind cluster k8s" || vc.apiProxy() != "k8s-app-vc" || vc.Namespace() != "app" {
		t.Errorf("describe %q, proxy %q, namespace %q", vc.Describe(), vc.apiProxy(), vc.Namespace())
	}
}

// Values Helm stored come back decoded from JSON; ours must compare equal to
// them, or every up would upgrade the vcluster.
func TestSameValuesSurvivesHelmsRoundTrip(t *testing.T) {
	want := map[string]any{"policies": map[string]any{"resourceQuota": map[string]any{
		"enabled": true, "quota": map[string]any{"services.nodeports": 32},
	}}}
	stored, ok := normalize(want).(map[string]any)
	if !ok || !sameValues(stored, want) {
		t.Fatalf("stored %v does not match %v", stored, want)
	}
	changed := map[string]any{"policies": map[string]any{"resourceQuota": map[string]any{
		"enabled": false, "quota": map[string]any{"services.nodeports": 32},
	}}}
	if sameValues(normalize(changed).(map[string]any), want) { //nolint:forcetypeassert // normalize of a map
		t.Error("changed values compare equal")
	}
}
