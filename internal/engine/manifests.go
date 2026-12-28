// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/restmapper"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/manifests"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// manifestRecordFile names the resources (group/version/resource) up has
// applied manifests of. Pruning lists only those, rather than every resource
// the cluster serves, so a project without manifests costs nothing, and a
// kind dropped from manifests: is still found and deleted.
const manifestRecordFile = "manifests.json"

// loadManifests reads kind-compose.yml's manifests: into out, refusing one
// that names an object the compose files render too.
func (e *Engine) loadManifests(out *render.Output) error {
	if e.File == nil || len(e.File.Manifests) == 0 {
		return nil
	}
	objs, err := manifests.Load(e.File.Manifests, manifests.Options{
		Namespace: e.Namespace(),
		Labels: map[string]string{
			render.LabelManaged: render.ManagedBy,
			render.LabelProject: compose.DNSName(e.Project.Name),
		},
	})
	if err != nil {
		return err
	}
	rendered := map[string]bool{}
	for _, o := range out.Objects {
		rendered[objectKind(resourceFor(o))+"/"+o.GetName()] = true
	}
	for _, m := range objs {
		if rendered[manifests.Key(m)] {
			return fmt.Errorf("manifests: %s is also rendered from the compose files; rename one", manifests.Key(m))
		}
	}
	out.Manifests = objs
	return nil
}

// manifestPlan is one manifest object resolved against the cluster.
type manifestPlan struct {
	obj      *unstructured.Unstructured
	resource schema.GroupVersionResource
	kind     string
}

// applyManifests server-side-applies the project's manifest objects and
// deletes the ones it applied before and no longer names. With objs nil it
// deletes them all: down. Under DryRun it reports, and with nsExists false
// (a dry run into a namespace still to be created) it asks the server only
// what each kind is.
func (e *Engine) applyManifests(
	ctx context.Context,
	cs *kubernetes.Clientset,
	objs []*unstructured.Unstructured,
	nsExists bool,
) error {
	recorded, err := e.readManifestRecord()
	if err != nil {
		return err
	}
	if len(objs) == 0 && len(recorded) == 0 {
		return nil
	}
	groups, err := restmapper.GetAPIGroupResources(cs.Discovery())
	if err != nil {
		return fmt.Errorf("manifests: discovering the cluster's resources: %w", err)
	}
	mapper := restmapper.NewDiscoveryRESTMapper(groups)
	plans, current, err := resolveManifests(mapper, objs)
	if err != nil {
		return err
	}
	// Recorded before anything is applied, so an up that fails part way
	// still leaves down the kinds of what it made.
	if werr := e.writeManifestRecord(union(recorded, current)); werr != nil {
		return werr
	}
	want, err := e.applyPlans(ctx, cs, plans, nsExists)
	if err != nil {
		return err
	}
	if e.DryRun && !nsExists {
		return nil
	}
	if perr := e.pruneManifests(ctx, cs, mapper, union(recorded, current), want); perr != nil {
		return perr
	}
	// Everything not applied now is gone: only the current kinds remain.
	return e.writeManifestRecord(current)
}

// resolveManifests maps each object to its resource on the cluster,
// refusing a cluster-scoped kind, and returns the resources in use.
func resolveManifests(mapper meta.RESTMapper, objs []*unstructured.Unstructured) ([]manifestPlan, []string, error) {
	plans := make([]manifestPlan, 0, len(objs))
	current := make([]string, 0, len(objs))
	for _, obj := range objs {
		gvk := obj.GroupVersionKind()
		m, err := mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err != nil {
			return nil, nil, fmt.Errorf("manifests: %s: %w", manifests.Key(obj), err)
		}
		if m.Scope.Name() != meta.RESTScopeNameNamespace {
			return nil, nil, fmt.Errorf("manifests: %s is cluster-scoped; a project keeps to its namespace", manifests.Key(obj))
		}
		plans = append(plans, manifestPlan{obj: obj, resource: m.Resource, kind: gvk.Kind})
		current = append(current, gvrString(m.Resource))
	}
	return plans, union(current, nil), nil
}

// applyPlans applies each object (a dry run reports each, and collects
// every refusal), returning their resource/name keys.
func (e *Engine) applyPlans(
	ctx context.Context,
	cs *kubernetes.Clientset,
	plans []manifestPlan,
	nsExists bool,
) (map[string]bool, error) {
	want := map[string]bool{}
	var problems []error
	for _, p := range plans {
		want[gvrString(p.resource)+"/"+p.obj.GetName()] = true
		if e.DryRun && !nsExists {
			e.progress(" ✔ %s %s  %s", p.kind, p.obj.GetName(), actionCreate)
			continue
		}
		action, err := e.applyManifest(ctx, cs, p)
		switch {
		case err != nil && !e.DryRun:
			return nil, err
		case err != nil:
			problems = append(problems, err)
		case e.DryRun:
			e.progress(" ✔ %s %s  %s", p.kind, p.obj.GetName(), action)
		}
	}
	return want, errors.Join(problems...)
}

// applyManifest applies one object, refusing to take over one of that name
// that is not this project's: kind-compose never touches what it did not
// create.
func (e *Engine) applyManifest(ctx context.Context, cs *kubernetes.Clientset, p manifestPlan) (string, error) {
	client := cs.CoreV1().RESTClient()
	name := p.obj.GetName()
	where := resourcePath(p.resource, e.Namespace(), name)
	got := client.Get().AbsPath(where).Do(ctx)
	var cur []byte
	switch err := got.Error(); {
	case apierrors.IsNotFound(err):
	case err != nil:
		return "", fmt.Errorf("reading %s %s: %w", p.kind, name, err)
	default:
		if cur, err = got.Raw(); err != nil {
			return "", err
		}
		var live unstructured.Unstructured
		if uerr := json.Unmarshal(cur, &live.Object); uerr != nil {
			return "", uerr
		}
		if !e.ownsManifest(live.GetLabels()) {
			return "", fmt.Errorf("manifests: %s %s already exists in namespace %s and is not this project's; "+
				"kind-compose does not take over objects it did not create", p.kind, name, e.Namespace())
		}
	}
	body, err := json.Marshal(p.obj.Object)
	if err != nil {
		return "", err
	}
	req := client.Patch(ktypes.ApplyPatchType).AbsPath(where).
		Param("fieldManager", FieldManager).Param("force", "true")
	if e.DryRun {
		req = req.Param("dryRun", "All")
	}
	result := req.Body(body).Do(ctx)
	if aerr := result.Error(); aerr != nil {
		return "", fmt.Errorf("applying %s %s: %w", p.kind, name, aerr)
	}
	if cur == nil {
		return actionCreate, nil
	}
	after, err := result.Raw()
	if err != nil {
		return "", err
	}
	same, err := sameObject(cur, after)
	if err != nil {
		return "", err
	}
	if same {
		return actionUnchanged, nil
	}
	return actionConfigured, nil
}

// pruneManifests deletes the project's manifest objects of the given
// resources that want does not name.
func (e *Engine) pruneManifests(
	ctx context.Context,
	cs *kubernetes.Clientset,
	mapper meta.RESTMapper,
	resources []string,
	want map[string]bool,
) error {
	for _, r := range resources {
		gvr, ok := parseGVR(r)
		if !ok {
			continue
		}
		kind, kerr := mapper.KindFor(gvr)
		if kerr != nil {
			continue // the kind is no longer served: nothing of it is left
		}
		if err := e.pruneResource(ctx, cs, gvr, kind.Kind, want); err != nil {
			return err
		}
	}
	return nil
}

// pruneResource deletes the project's manifest objects of one resource that
// want does not name.
func (e *Engine) pruneResource(
	ctx context.Context,
	cs *kubernetes.Clientset,
	gvr schema.GroupVersionResource,
	kind string,
	want map[string]bool,
) error {
	client := cs.CoreV1().RESTClient()
	selector := projectSelector(e.Project.Name) + "," + manifests.LabelManifest + "=" + manifests.Marked
	raw, err := client.Get().AbsPath(resourcePath(gvr, e.Namespace(), "")).
		Param("labelSelector", selector).Do(ctx).Raw()
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("listing %s: %w", gvr.Resource, err)
	}
	var list unstructured.UnstructuredList
	if err := list.UnmarshalJSON(raw); err != nil {
		return err
	}
	for i := range list.Items {
		name := list.Items[i].GetName()
		if want[gvrString(gvr)+"/"+name] {
			continue
		}
		e.progress(" ✔ %s %s  Removed", kind, name)
		if e.DryRun {
			continue
		}
		derr := client.Delete().AbsPath(resourcePath(gvr, e.Namespace(), name)).Do(ctx).Error()
		if derr != nil && !apierrors.IsNotFound(derr) {
			return fmt.Errorf("deleting %s %s: %w", kind, name, derr)
		}
	}
	return nil
}

// ownsManifest reports whether labels are this project's manifest labels.
func (e *Engine) ownsManifest(labels map[string]string) bool {
	return labels[render.LabelManaged] == render.ManagedBy &&
		labels[render.LabelProject] == compose.DNSName(e.Project.Name) &&
		labels[manifests.LabelManifest] == manifests.Marked
}

// resourcePath is the API path of a namespaced resource, or of one object
// of it when name is set.
func resourcePath(gvr schema.GroupVersionResource, ns, name string) string {
	base := "/api/" + gvr.Version
	if gvr.Group != "" {
		base = "/apis/" + gvr.Group + "/" + gvr.Version
	}
	return path.Join(base, "namespaces", ns, gvr.Resource, name)
}

func gvrString(r schema.GroupVersionResource) string {
	return r.Group + "/" + r.Version + "/" + r.Resource
}

func parseGVR(s string) (schema.GroupVersionResource, bool) {
	var r schema.GroupVersionResource
	g, rest, ok := strings.Cut(s, "/")
	if !ok {
		return r, false
	}
	v, res, ok := strings.Cut(rest, "/")
	if !ok || v == "" || res == "" {
		return r, false
	}
	return schema.GroupVersionResource{Group: g, Version: v, Resource: res}, true
}

func (e *Engine) manifestRecordPath() (string, error) {
	base, err := target.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, compose.DNSName(e.Project.Name), manifestRecordFile), nil
}

// readManifestRecord returns the recorded resources, none when there is no
// record.
func (e *Engine) readManifestRecord() ([]string, error) {
	if e.Hermetic {
		return nil, nil
	}
	p, err := e.manifestRecordPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p) //nolint:gosec // our own state file
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r []string
	err = json.Unmarshal(b, &r)
	return r, err
}

// union is a and b, sorted, without repeats.
func union(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

// writeManifestRecord replaces the record; with no resources it removes it.
// A dry run writes nothing.
func (e *Engine) writeManifestRecord(resources []string) error {
	if e.DryRun || e.Hermetic {
		return nil
	}
	p, err := e.manifestRecordPath()
	if err != nil {
		return err
	}
	if len(resources) == 0 {
		if err = os.Remove(p); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if merr := os.MkdirAll(filepath.Dir(p), 0o750); merr != nil {
		return merr
	}
	b, err := json.MarshalIndent(resources, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if werr := os.WriteFile(tmp, b, 0o600); werr != nil {
		return werr
	}
	return os.Rename(tmp, p)
}

// manifestDocs are out's manifests, for convert.
func manifestDocs(out *render.Output) []any {
	docs := make([]any, 0, len(out.Manifests))
	for _, m := range out.Manifests {
		docs = append(docs, m.Object)
	}
	return docs
}
