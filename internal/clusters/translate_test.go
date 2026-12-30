// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package clusters

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"

	"github.com/blairham/kind-compose/internal/config"
)

func home() (string, error) { return "/home/someone", nil }

func block(t *testing.T, tr Translated) *Block {
	t.Helper()
	b, ok := tr.Resolved.Blocks[BlockName].(*Block)
	if !ok {
		t.Fatalf("no kind-compose block in %+v", tr.Resolved.Blocks)
	}
	return b
}

// The project's own kind cluster is the kind provider's, owned; a shared
// one is not owned, mounts the home directory when made, and may carry a
// vcluster.
func TestFromTargetKind(t *testing.T) {
	tr, ok, err := FromTarget("local", config.Target{Kind: &config.KindTarget{NodeImage: "kindest/node:v1.33.0"}}, home)
	if err != nil || !ok {
		t.Fatalf("ok %v, %v", ok, err)
	}
	o, isKind := tr.Resolved.ProviderOptions.Value.(*kind.Options)
	if tr.Resolved.Provider.Value != kind.Name() || !isKind || o.NodeImage != "kindest/node:v1.33.0" ||
		len(o.Mounts) != 0 {
		t.Errorf("provider %q options %+v", tr.Resolved.Provider.Value, tr.Resolved.ProviderOptions.Value)
	}
	if b := block(t, tr); !b.Own || b.Cluster != "" || tr.Name != "local" || tr.Resolved.VCluster.Value {
		t.Errorf("owned kind target gave %+v", b)
	}

	tr, _, err = FromTarget("shared", config.Target{Kind: &config.KindTarget{
		Name: "k8s", Shared: true, Create: config.CreateNever, Isolation: config.IsolationVCluster,
	}}, home)
	if err != nil {
		t.Fatal(err)
	}
	o, _ = tr.Resolved.ProviderOptions.Value.(*kind.Options)
	if b := block(t, tr); b.Own || b.Cluster != "k8s" || b.Create != config.CreateNever || !tr.Resolved.VCluster.Value ||
		len(o.Mounts) != 1 || o.Mounts[0].HostPath != "/home/someone" {
		t.Errorf("shared kind target gave %+v, options %+v", b, o)
	}
}

// A context target is the existing provider, with the remote keys in
// kind-compose's block and the engine's options.
func TestFromTargetContext(t *testing.T) {
	tr, ok, err := FromTarget("eks", config.Target{
		Context: "prod", Kubeconfig: "/k/config", Namespace: "shop", Registry: "r.example.com",
		VolumeSize: "5Gi", Publish: &config.Publish{Type: config.PublishLoadBalancer},
	}, home)
	if err != nil || !ok {
		t.Fatalf("ok %v, %v", ok, err)
	}
	o, isExisting := tr.Resolved.ProviderOptions.Value.(*existing.Options)
	if !isExisting || o.Context != "prod" || o.Kubeconfig != "/k/config" {
		t.Errorf("options %+v", tr.Resolved.ProviderOptions.Value)
	}
	b := block(t, tr)
	eo, _ := tr.Resolved.EngineOptions.Value.(*EngineOptions)
	if b.Own || b.Namespace != "shop" || b.Registry != "r.example.com" || b.Publish == nil ||
		b.Publish.Type != config.PublishLoadBalancer || eo == nil || eo.VolumeSize != "5Gi" {
		t.Errorf("block %+v, engine options %+v", b, eo)
	}
}

// A kind-aws provider target is the kind-aws provider, on the cluster its
// file names, never owned; one that adopts an existing cluster, and any
// other provider's, keep running through their plugins.
func TestFromTargetProviders(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "kind-aws.yml")
	if err := os.WriteFile(cfg, []byte("name: dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, ok, err := FromTarget(
		"aws",
		config.Target{Provider: "kind-aws", ProviderConfig: cfg, Isolation: config.IsolationVCluster},
		home,
	)
	if err != nil || !ok {
		t.Fatalf("ok %v, %v", ok, err)
	}
	if tr.Resolved.Provider.Value != KindAWS {
		t.Errorf("provider %q", tr.Resolved.Provider.Value)
	}
	if o, oerr := KindAWSOptionsOf(tr.Resolved.ProviderOptions.Value); oerr != nil || o.Config != cfg {
		t.Errorf("options %+v, %v", tr.Resolved.ProviderOptions.Value, oerr)
	}
	if b := block(t, tr); b.Own || b.Cluster != "dev" || !tr.Resolved.VCluster.Value {
		t.Errorf("block %+v", b)
	}
	// The cluster is named by the file: one without a name is refused.
	noName := filepath.Join(dir, "noname.yml")
	if err = os.WriteFile(noName, []byte("region: us-west-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = FromTarget("aws", config.Target{Provider: "kind-aws", ProviderConfig: noName}, home); err == nil ||
		!strings.Contains(err.Error(), "name is required") {
		t.Errorf("a kind-aws file without a name gave %v", err)
	}

	// A file that adopts a cluster by its context is the existing provider
	// on that context, its kubeconfig against the file's directory, and the
	// file's data services in the project's namespace.
	adopting := filepath.Join(dir, "adopt.yml")
	if err = os.WriteFile(adopting, []byte("kubeconfig: k/config\ncontext: prod\nrds: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, ok, err = FromTarget("aws", config.Target{Provider: "kind-aws", ProviderConfig: adopting, Namespace: "shop"}, home)
	if err != nil || !ok {
		t.Fatalf("an adopting kind-aws file: ok %v, %v", ok, err)
	}
	if o, isExisting := tr.Resolved.ProviderOptions.Value.(*existing.Options); !isExisting ||
		o.Context != "prod" || o.Kubeconfig != filepath.Join(dir, "k", "config") {
		t.Errorf("adopting options %+v", tr.Resolved.ProviderOptions.Value)
	}
	if b := block(t, tr); b.Own || b.Cluster != "" || b.ServicesFile != adopting || b.Namespace != "shop" {
		t.Errorf("adopting block %+v", b)
	}

	// One that adopts a vcluster is the existing provider on the
	// vcluster's host (its kubeconfig against the file's directory), with
	// the vcluster layer in the file's host namespace, adopting the
	// vcluster by its name and never owning it; the data services go into
	// the project's namespace inside it.
	vc := filepath.Join(dir, "adopt-vc.yml")
	if err = os.WriteFile(vc, []byte("context: vcluster-shop\nvcluster: "+
		"{name: shop, hostContext: kind-k8s, hostKubeconfig: host/config, hostNamespace: team-shop}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, ok, err = FromTarget("aws", config.Target{Provider: "kind-aws", ProviderConfig: vc, Namespace: "shop"}, home)
	if err != nil || !ok {
		t.Fatalf("an adopting vcluster file: ok %v, %v", ok, err)
	}
	if o, isExisting := tr.Resolved.ProviderOptions.Value.(*existing.Options); !isExisting ||
		o.Context != "kind-k8s" || o.Kubeconfig != filepath.Join(dir, "host", "config") {
		t.Errorf("adopting vcluster options %+v", tr.Resolved.ProviderOptions.Value)
	}
	vo, _ := tr.Resolved.VClusterOptions.Value.(map[string]any)
	if !tr.Resolved.VCluster.Value || vo["namespace"] != "team-shop" {
		t.Errorf("vcluster %v, options %v", tr.Resolved.VCluster.Value, tr.Resolved.VClusterOptions.Value)
	}
	if b := block(t, tr); b.Own || !b.Adopt || b.VCluster != "shop" || b.ServicesFile != vc || b.Namespace != "shop" {
		t.Errorf("adopting vcluster block %+v", b)
	}
	// One without its host is refused, naming what it needs.
	bad := filepath.Join(dir, "adopt-vc-bad.yml")
	if err = os.WriteFile(bad, []byte("context: vcluster-shop\nvcluster: {name: shop, hostContext: kind-k8s}\n"),
		0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = FromTarget("aws", config.Target{Provider: "kind-aws", ProviderConfig: bad}, home); err == nil ||
		!strings.Contains(err.Error(), "hostNamespace") {
		t.Errorf("a vcluster without its host namespace gave %v", err)
	}
	if _, ok, err := FromTarget("x", config.Target{Provider: "someone-else"}, home); ok || err != nil {
		t.Errorf("another provider was translated: %v, %v", ok, err)
	}
}

// A context target with no kubeconfig: is the kubeconfig kubectl reads,
// as a context target always was: the KUBECONFIG file that holds the
// context, else the file kubectl writes to. The existing provider takes only a path.
func TestFromTargetContextDefaultKubeconfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, kctx string) string {
		p := filepath.Join(dir, name)
		raw := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: https://127.0.0.1:1}\n" +
			"users:\n- name: u\n  user: {}\ncontexts:\n- name: " + kctx + "\n  context: {cluster: c, user: u}\n"
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := write("a", "dev"), write("b", "prod")
	t.Setenv("KUBECONFIG", a+string(os.PathListSeparator)+b)
	tr, ok, err := FromTarget("eks", config.Target{Context: "prod"}, home)
	if err != nil || !ok {
		t.Fatalf("ok %v, %v", ok, err)
	}
	if o, _ := tr.Resolved.ProviderOptions.Value.(*existing.Options); o == nil || o.Kubeconfig != b {
		t.Errorf("options %+v, want kubeconfig %s", tr.Resolved.ProviderOptions.Value, b)
	}

	// No file holds it: the file kubectl writes to, KUBECONFIG's first.
	// (Never HOME: client-go reads it once, at init, and the test must not
	// reach the real ~/.kube/config.)
	c := write("c", "dev")
	t.Setenv("KUBECONFIG", c+string(os.PathListSeparator)+a)
	tr, _, err = FromTarget("eks", config.Target{Context: "prod"}, home)
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := tr.Resolved.ProviderOptions.Value.(*existing.Options); o == nil || o.Kubeconfig != c {
		t.Errorf("options %+v, want kubeconfig %s", tr.Resolved.ProviderOptions.Value, c)
	}
}
