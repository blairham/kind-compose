// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"fmt"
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
	own, err := New("app", "local", config.Target{Kind: &config.KindTarget{Isolation: config.IsolationVCluster}})
	if err == nil || !strings.Contains(err.Error(), "shared") {
		t.Fatalf("target %v, err %v; want a refusal naming shared", own, err)
	}
	tg, err := New("app", "local", config.Target{Kind: &config.KindTarget{
		Name: "k8s", Shared: true, Isolation: config.IsolationVCluster,
	}})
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

// A vcluster syncs ServiceAccounts to the host, so a provider can grant a
// pod Pod Identity there.
func TestVClusterSyncsServiceAccountsToTheHost(t *testing.T) {
	v := vclusterValuesFor([]string{"172.18.0.0/16"}, false)
	if got := fmt.Sprint(v["sync"]); got != "map[toHost:map[serviceAccounts:map[enabled:true]]]" {
		t.Errorf("sync = %s", got)
	}
}

// A provider's publish: loadBalancer raises the vcluster's quota to one
// LoadBalancer Service, which syncs to the host namespace it covers; without
// it the quota stays at none, so an existing vcluster is not upgraded.
func TestVClusterQuotaAllowsTheLoadBalancer(t *testing.T) {
	quota := func(v map[string]any) any { return valuesQuota(v)["services.loadbalancers"] }
	v := vclusterValuesFor([]string{"172.18.0.0/16"}, false)
	if got := quota(v); got != 0 {
		t.Errorf("services.loadbalancers = %v without the key, want 0", got)
	}
	allowLoadBalancer(v)
	if got := quota(v); got != 1 {
		t.Errorf("services.loadbalancers = %v with the key, want 1", got)
	}
	if got := vclusterQuota["services.loadbalancers"]; got != 0 {
		t.Errorf("allowLoadBalancer changed the shared default to %v", got)
	}
}

// The backend's vcluster values are merged over kind-compose's, map by map,
// and neither input changes.
func TestMergeValues(t *testing.T) {
	base := map[string]any{"policies": map[string]any{"quota": 1, "limit": 2}, "sync": "x"}
	over := map[string]any{"policies": map[string]any{"quota": 9}, "extra": true}
	got := mergeValues(base, over)
	if fmt.Sprint(got) != "map[extra:true policies:map[limit:2 quota:9] sync:x]" {
		t.Errorf("merged %v", got)
	}
	if fmt.Sprint(base) != "map[policies:map[limit:2 quota:1] sync:x]" {
		t.Errorf("base changed to %v", base)
	}
}

// The API's node port is chosen from the project's key and skips the ones
// in use, so it is stable and never collides.
func TestFreeNodePort(t *testing.T) {
	p, err := freeNodePort("app/k8s", nil)
	if err != nil || p < minNodePort || p > maxNodePort {
		t.Fatalf("port %d, %v", p, err)
	}
	if again, _ := freeNodePort("app/k8s", nil); again != p {
		t.Errorf("not stable: %d then %d", p, again)
	}
	next, err := freeNodePort("app/k8s", map[int32]bool{p: true})
	if err != nil || next == p {
		t.Errorf("a used port was chosen: %d (%v)", next, err)
	}
	all := map[int32]bool{}
	for i := int32(minNodePort); i <= maxNodePort; i++ {
		all[i] = true
	}
	if _, err := freeNodePort("app/k8s", all); err == nil {
		t.Error("a port was found where none is free")
	}
}

// The backend's vcluster options name the host namespace, and kind-compose
// refuses an exposure of their own: it fronts the API itself.
func TestVClusterOptionsFromTheBackend(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	k, err := NewKind("app", &config.KindTarget{Name: "k8s", Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVCluster(k, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.hostNamespace() != "vcluster-app" {
		t.Errorf("default host namespace %q", v.hostNamespace())
	}
	v.options = map[string]any{"namespace": "team-a"}
	if v.hostNamespace() != "team-a" {
		t.Errorf("host namespace %q, want the backend's", v.hostNamespace())
	}
	v.options = map[string]any{"namespacePrefix": "vc-"}
	if v.hostNamespace() != "vc-app" {
		t.Errorf("host namespace %q, want the backend's prefix", v.hostNamespace())
	}
	v.rt = testRuntime(t, nil)
	v.options = map[string]any{"exposure": map[string]any{"type": "port-forward"}}
	if _, err := v.vcProvider(
		t.Context(),
		&Cluster{},
		nil,
		nil,
	); err == nil ||
		!strings.Contains(err.Error(), "exposure") {
		t.Errorf("an exposure in the backend's options: %v, want a refusal", err)
	}
}
