// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"os"
	"path/filepath"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

const kindKubeconfig = `apiVersion: v1
kind: Config
clusters:
- cluster: {server: "https://127.0.0.1:41234"}
  name: kind-k8s
users:
- name: kind-k8s
  user: {token: kind-token}
contexts:
- context: {cluster: kind-k8s, user: kind-k8s}
  name: kind-k8s
current-context: kind-k8s
`

const userConfig = `apiVersion: v1
kind: Config
clusters:
- cluster: {server: "https://prod.example.invalid"}
  name: prod
users:
- name: prod
  user: {token: prod-token}
contexts:
- context: {cluster: prod, user: prod}
  name: prod
current-context: prod
`

func TestExportKeepsEverythingAndTheCurrentContext(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(dest, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := exportContext([]byte(kindKubeconfig), "", dest)
	if err != nil {
		t.Fatal(err)
	}
	got, err := clientcmd.LoadFromFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if name != "kind-k8s" || got.Contexts["kind-k8s"] == nil || got.Clusters["kind-k8s"] == nil ||
		got.AuthInfos["kind-k8s"] == nil {
		t.Fatalf("kind-k8s not exported: %+v", got.Contexts)
	}
	if got.CurrentContext != "prod" {
		t.Fatalf("current context = %q; exporting must never switch it", got.CurrentContext)
	}
	if got.Contexts["prod"] == nil || got.AuthInfos["prod"].Token != "prod-token" {
		t.Fatal("an existing context was lost or changed")
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600: it holds credentials", fi.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".kind-compose-kubeconfig-*")); len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
}

func TestExportIntoNoKubeconfig(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "kube", "config")
	if _, err := exportContext([]byte(kindKubeconfig), "", dest); err != nil {
		t.Fatal(err)
	}
	got, err := clientcmd.LoadFromFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got.Contexts["kind-k8s"] == nil || got.CurrentContext != "" {
		t.Fatalf("contexts %v, current %q: the context is added and never made current, even in a new file",
			got.Contexts, got.CurrentContext)
	}
}

// ExportContext reads the project's kubeconfig file, merges the context it
// names, and refuses to merge a file into itself.
func TestExportContextFromAFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "project.kubeconfig")
	if err := os.WriteFile(src, []byte(kindKubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "config")
	if name, err := ExportContext(src, "kind-k8s", dest); err != nil || name != "kind-k8s" {
		t.Fatalf("export: %q, %v", name, err)
	}
	if _, err := ExportContext(src, "nope", dest); err == nil {
		t.Error("a context the project's kubeconfig lacks was exported")
	}
	if _, err := ExportContext(src, "", src); err == nil {
		t.Error("the project's kubeconfig was merged into itself")
	}
}

func TestUserKubeconfigFollowsKUBECONFIG(t *testing.T) {
	// kubectl's rule: the first file in KUBECONFIG that exists, else the last.
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	t.Setenv("KUBECONFIG", a+string(os.PathListSeparator)+b)
	if got := UserKubeconfig(); got != b {
		t.Fatalf("none exist: UserKubeconfig = %s, want the last, %s", got, b)
	}
	if err := os.WriteFile(a, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := UserKubeconfig(); got != a {
		t.Fatalf("first exists: UserKubeconfig = %s, want %s", got, a)
	}
}
