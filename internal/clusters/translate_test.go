// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package clusters

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"
	kindaws "github.com/blairham/kind-aws/provider"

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
	if o, isKA := tr.Resolved.ProviderOptions.Value.(*kindaws.Options); !isKA || o.Config != cfg {
		t.Errorf("options %+v", tr.Resolved.ProviderOptions.Value)
	}
	if b := block(t, tr); b.Own || b.Cluster != "dev" || !tr.Resolved.VCluster.Value {
		t.Errorf("block %+v", b)
	}

	adopting := filepath.Join(dir, "adopt.yml")
	if err := os.WriteFile(adopting, []byte("kubeconfig: /k/config\ncontext: prod\nrds: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := FromTarget(
		"aws",
		config.Target{Provider: "kind-aws", ProviderConfig: adopting},
		home,
	); ok ||
		err != nil {
		t.Errorf("an adopting kind-aws file was translated: %v, %v", ok, err)
	}
	if _, ok, err := FromTarget("x", config.Target{Provider: "someone-else"}, home); ok || err != nil {
		t.Errorf("another provider was translated: %v, %v", ok, err)
	}
}
