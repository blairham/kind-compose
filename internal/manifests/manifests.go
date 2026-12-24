// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package manifests reads kind-compose.yml's manifests: the Kubernetes
// objects a project owns besides what its compose files render (a Role, a
// RoleBinding, an Ingress, a NetworkPolicy, ...). Each entry is a file of
// YAML or JSON documents, a directory of such files, or a directory with a
// kustomization, which is built as `kubectl kustomize` builds it.
//
// Every object is put in the project's namespace and given the project's
// labels plus LabelManifest, which is how up finds the ones it no longer
// applies and down finds all of them. Cluster-scoped objects are refused: a
// project keeps to its namespace, and a cluster-wide object would outlive
// it or collide with another project's.
package manifests

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

// LabelManifest marks an object that came from manifests:, so the pruning
// of rendered objects leaves it alone and the pruning of manifests finds it.
const LabelManifest = "kind-compose/manifest"

// Marked is LabelManifest's value.
const Marked = "true"

// kustomizationFiles are the names kustomize recognizes, in its order.
var kustomizationFiles = []string{"kustomization.yaml", "kustomization.yml", "Kustomization"}

// clusterScoped are the built-in kinds that live outside any namespace, by
// group/kind. It lets convert, which has no cluster to ask, refuse them; on
// a cluster up asks the API server, which also knows custom resources.
var clusterScoped = map[string]bool{
	"/Namespace":        true,
	"/Node":             true,
	"/PersistentVolume": true,
	"/ComponentStatus":  true,
	"admissionregistration.k8s.io/MutatingWebhookConfiguration":     true,
	"admissionregistration.k8s.io/ValidatingWebhookConfiguration":   true,
	"admissionregistration.k8s.io/ValidatingAdmissionPolicy":        true,
	"admissionregistration.k8s.io/ValidatingAdmissionPolicyBinding": true,
	"apiextensions.k8s.io/CustomResourceDefinition":                 true,
	"apiregistration.k8s.io/APIService":                             true,
	"certificates.k8s.io/CertificateSigningRequest":                 true,
	"flowcontrol.apiserver.k8s.io/FlowSchema":                       true,
	"flowcontrol.apiserver.k8s.io/PriorityLevelConfiguration":       true,
	"networking.k8s.io/IngressClass":                                true,
	"node.k8s.io/RuntimeClass":                                      true,
	"rbac.authorization.k8s.io/ClusterRole":                         true,
	"rbac.authorization.k8s.io/ClusterRoleBinding":                  true,
	"scheduling.k8s.io/PriorityClass":                               true,
	"storage.k8s.io/CSIDriver":                                      true,
	"storage.k8s.io/CSINode":                                        true,
	"storage.k8s.io/StorageClass":                                   true,
	"storage.k8s.io/VolumeAttachment":                               true,
}

// ClusterScoped reports whether obj is a built-in cluster-scoped kind.
func ClusterScoped(obj *unstructured.Unstructured) bool {
	gvk := obj.GroupVersionKind()
	return clusterScoped[gvk.Group+"/"+gvk.Kind]
}

// Options say where the objects go.
type Options struct {
	Labels    map[string]string
	Namespace string
}

// Load reads every entry of paths (absolute, as config.Load leaves them)
// and returns the objects in order: entries as listed, documents as they
// appear, a directory's files by name. It refuses an object with no kind or
// name, one in another namespace, a cluster-scoped kind, and two objects of
// one kind and name.
func Load(paths []string, o Options) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	seen := map[string]string{}
	for _, p := range paths {
		objs, err := loadPath(p)
		if err != nil {
			return nil, fmt.Errorf("manifests: %s: %w", p, err)
		}
		for _, obj := range objs {
			if err := place(obj, o); err != nil {
				return nil, fmt.Errorf("manifests: %s: %w", p, err)
			}
			key := Key(obj)
			if prev, ok := seen[key]; ok {
				return nil, fmt.Errorf("manifests: %s: %s is also in %s", p, key, prev)
			}
			seen[key] = p
			out = append(out, obj)
		}
	}
	return out, nil
}

// Key names an object by group, kind and name: what makes two manifests
// the same object in one namespace.
func Key(obj *unstructured.Unstructured) string {
	gvk := obj.GroupVersionKind()
	kind := gvk.Kind
	if gvk.Group != "" {
		kind += "." + gvk.Group
	}
	return kind + "/" + obj.GetName()
}

// place checks one object and puts it in the project.
func place(obj *unstructured.Unstructured, o Options) error {
	if obj.GetAPIVersion() == "" || obj.GetKind() == "" {
		return errors.New("an object has no apiVersion or kind")
	}
	if obj.GetName() == "" {
		// server-side apply needs a name, and up must find it again
		return fmt.Errorf("%s has no metadata.name (generateName is not supported)", obj.GetKind())
	}
	if ClusterScoped(obj) {
		return fmt.Errorf("%s is cluster-scoped; a project keeps to its namespace", Key(obj))
	}
	if ns := obj.GetNamespace(); ns != "" && ns != o.Namespace {
		return fmt.Errorf("%s is in namespace %s; a project's objects go in its own (%s)", Key(obj), ns, o.Namespace)
	}
	obj.SetNamespace(o.Namespace)
	labels := obj.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	for k, v := range o.Labels {
		labels[k] = v
	}
	labels[LabelManifest] = Marked
	obj.SetLabels(labels)
	return nil
}

// loadPath reads one entry: a file, a kustomization or a directory.
func loadPath(p string) ([]*unstructured.Unstructured, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		b, rerr := os.ReadFile(p) //nolint:gosec // a file kind-compose.yml names
		if rerr != nil {
			return nil, rerr
		}
		return decode(b)
	}
	for _, k := range kustomizationFiles {
		if _, serr := os.Stat(filepath.Join(p, k)); serr == nil {
			return kustomize(p)
		}
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".yaml", ".yml", ".json":
			if !e.IsDir() {
				names = append(names, e.Name())
			}
		}
	}
	sort.Strings(names)
	var out []*unstructured.Unstructured
	for _, n := range names {
		b, rerr := os.ReadFile(filepath.Join(p, n)) //nolint:gosec // in a directory kind-compose.yml names
		if rerr != nil {
			return nil, rerr
		}
		objs, derr := decode(b)
		if derr != nil {
			return nil, fmt.Errorf("%s: %w", n, derr)
		}
		out = append(out, objs...)
	}
	return out, nil
}

// kustomize builds a kustomization directory with kustomize's defaults, as
// `kubectl kustomize` does.
func kustomize(dir string) ([]*unstructured.Unstructured, error) {
	k := krusty.MakeKustomizer(krusty.MakeDefaultOptions())
	m, err := k.Run(filesys.MakeFsOnDisk(), dir)
	if err != nil {
		return nil, err
	}
	b, err := m.AsYaml()
	if err != nil {
		return nil, err
	}
	return decode(b)
}

// decode splits YAML or JSON documents into objects, skipping empty ones and
// expanding a List into its items.
func decode(b []byte) ([]*unstructured.Unstructured, error) {
	d := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(b), 4096)
	var out []*unstructured.Unstructured
	for {
		var m map[string]any
		if err := d.Decode(&m); err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return nil, err
		}
		if len(m) == 0 {
			continue
		}
		obj := &unstructured.Unstructured{Object: m}
		if obj.IsList() {
			list, err := obj.ToList()
			if err != nil {
				return nil, err
			}
			for i := range list.Items {
				out = append(out, &list.Items[i])
			}
			continue
		}
		out = append(out, obj)
	}
}
