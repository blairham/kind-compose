// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/plugin-registry/host"
)

const (
	kindAWSPlugin = "localcloud-io/cluster/provider/kind-aws"
	eksPlugin     = "localcloud-io/cluster/addon/eks"
	aliasRange    = ">= 0.2.0, < 0.3.0"
)

// A project that names provider kind-aws (a kind-compose.yml target, or a
// backends file's cluster) requires localcloud-io's kind-aws provider and
// eks add-on up front, so init pins them; one that names neither requires
// neither.
func TestHostRequiresTheAliasesAProjectNames(t *testing.T) {
	dir, _ := trustProject(t, "")
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.Requires[kindAWSPlugin]; ok {
		t.Errorf("a project without kind-aws requires %v", h.Requires)
	}
	writeFile(t, filepath.Join(dir, "kind-compose.yml"),
		"targets:\n  aws:\n    provider: kind-aws\n    config: kind-aws.yml\n")
	writeFile(t, filepath.Join(dir, "kind-aws.yml"), "name: dev\n")
	if h, err = Host("", dir, "dev", nil); err != nil {
		t.Fatal(err)
	}
	if h.Requires[kindAWSPlugin] != aliasRange || h.Requires[eksPlugin] != aliasRange {
		t.Errorf("a kind-aws target requires %v", h.Requires)
	}

	dir, _ = trustProject(t, "")
	writeFile(t, filepath.Join(dir, "backends.yaml"),
		"backends:\n  aws:\n    cluster: {provider: kind-aws}\n")
	if h, err = Host("", dir, "dev", nil); err != nil {
		t.Fatal(err)
	}
	if h.Requires[kindAWSPlugin] != aliasRange || h.Requires[eksPlugin] != aliasRange {
		t.Errorf("a kind-aws backend requires %v", h.Requires)
	}
}

// The runtime asks for cluster/provider/kind-aws; when nothing required
// it (a backend the flags chose), the source requires localcloud-io's
// with its range and fetches that. A project that requires blairham's
// short address keeps it.
func TestResolveAlias(t *testing.T) {
	dir, _ := trustProject(t, "")
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolveAlias(h, "cluster/provider/kind-aws")
	if err != nil || got != kindAWSPlugin || h.Requires[kindAWSPlugin] != aliasRange {
		t.Errorf("resolveAlias = %q, %v; requires %v", got, err, h.Requires)
	}
	if got, err = resolveAlias(h, "cluster/provider/k3s"); err != nil || got != "cluster/provider/k3s" {
		t.Errorf("a plugin with no alias: %q, %v", got, err)
	}
	h.Requires["cluster/addon/eks"] = "0.x"
	if got, err = resolveAlias(h, "cluster/addon/eks"); err != nil || got != "cluster/addon/eks" {
		t.Errorf("a required short address: %q, %v", got, err)
	}
}

// With localcloud-io not trusted (a host whose trust leaves it out),
// provider kind-aws is refused before anything is fetched or required,
// naming the plugin, the namespace and where to trust it.
func TestResolveAliasRefusesAnUntrustedNamespace(t *testing.T) {
	dir, userFile := trustProject(t, "")
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.Trust = []host.Trust{host.DefaultTrust("blairham")}
	_, err = resolveAlias(h, "cluster/provider/kind-aws")
	var ue *UntrustedError
	if !errors.As(err, &ue) {
		t.Fatalf("resolveAlias error = %v, want an UntrustedError", err)
	}
	for _, want := range []string{
		"ghcr.io/" + kindAWSPlugin, `namespace "localcloud-io" is not trusted`, "trust: in " + userFile, "#trusted-namespaces",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if _, ok := h.Requires[kindAWSPlugin]; ok {
		t.Error("a refused alias was required")
	}
}
