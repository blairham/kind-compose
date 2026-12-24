// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package manifests_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/manifests"
)

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

var opts = manifests.Options{Namespace: "demo", Labels: map[string]string{"kind-compose/project": "demo"}}

const role = `apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: reader}
rules: [{apiGroups: [""], resources: [pods], verbs: [get]}]
`

func keys(t *testing.T, paths []string) []string {
	t.Helper()
	objs, err := manifests.Load(paths, opts)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		if o.GetNamespace() != "demo" {
			t.Errorf("%s: namespace %q, want demo", manifests.Key(o), o.GetNamespace())
		}
		l := o.GetLabels()
		if l["kind-compose/project"] != "demo" || l[manifests.LabelManifest] != "true" {
			t.Errorf("%s: labels %v", manifests.Key(o), l)
		}
		out = append(out, manifests.Key(o))
	}
	return out
}

func TestLoadFileDocumentsAndLists(t *testing.T) {
	dir := t.TempDir()
	f := write(t, dir, "rbac.yaml", role+"---\n---\n"+`apiVersion: v1
kind: List
items:
- {apiVersion: v1, kind: ConfigMap, metadata: {name: a, namespace: demo, labels: {own: x}}}
- {apiVersion: v1, kind: ServiceAccount, metadata: {name: bot}}
`)
	got := strings.Join(keys(t, []string{f}), " ")
	want := "Role.rbac.authorization.k8s.io/reader ConfigMap/a ServiceAccount/bot"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLoadDirectoryByName(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "m/b.yml", "{apiVersion: v1, kind: ConfigMap, metadata: {name: b}}\n")
	write(t, dir, "m/a.json", `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "a"}}`)
	write(t, dir, "m/notes.txt", "not a manifest")
	write(t, dir, "m/sub/c.yaml", "{apiVersion: v1, kind: ConfigMap, metadata: {name: c}}\n")
	got := strings.Join(keys(t, []string{filepath.Join(dir, "m")}), " ")
	if got != "ConfigMap/a ConfigMap/b" {
		t.Fatalf("got %q", got)
	}
}

func TestLoadKustomization(t *testing.T) {
	dir := t.TempDir()
	write(
		t,
		dir,
		"k/kustomization.yaml",
		"resources: [role.yaml]\nnamePrefix: app-\nconfigMapGenerator:\n- {name: cfg, literals: [a=b]}\n",
	)
	write(t, dir, "k/role.yaml", role)
	got := keys(t, []string{filepath.Join(dir, "k")})
	slices.Sort(got)
	if len(got) != 2 || got[1] != "Role.rbac.authorization.k8s.io/app-reader" ||
		!strings.HasPrefix(got[0], "ConfigMap/app-cfg-") {
		t.Fatalf("got %q", got)
	}
}

func TestLoadRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"cluster-scoped": {
			"{apiVersion: rbac.authorization.k8s.io/v1, kind: ClusterRole, metadata: {name: x}}",
			"cluster-scoped",
		},
		"a namespace": {"{apiVersion: v1, kind: Namespace, metadata: {name: x}}", "cluster-scoped"},
		"another namespace": {
			"{apiVersion: v1, kind: ConfigMap, metadata: {name: x, namespace: other}}",
			"is in namespace other",
		},
		"no name":  {"{apiVersion: v1, kind: ConfigMap, metadata: {generateName: x-}}", "no metadata.name"},
		"no kind":  {"{apiVersion: v1, metadata: {name: x}}", "no apiVersion or kind"},
		"repeated": {"{apiVersion: v1, kind: ConfigMap, metadata: {name: x}}\n---\n{apiVersion: v1, kind: ConfigMap, metadata: {name: x}}", "ConfigMap/x is also in"},
	} {
		t.Run(name, func(t *testing.T) {
			f := write(t, t.TempDir(), "m.yaml", tc.body)
			_, err := manifests.Load([]string{f}, opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
