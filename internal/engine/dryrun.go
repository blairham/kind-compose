// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// Object actions a dry run reports, beside the pod actions.
const (
	actionConfigured = "Configured"
	actionUnchanged  = "Unchanged"
)

// dryRunAll is the API server's dry run: every admission and validation step
// runs, nothing is persisted.
var dryRunAll = []string{metav1.DryRunAll}

// upDryRun is `up --dry-run`. It makes the same decisions up makes (what to
// build, push, create, recreate, keep and remove) and reports them, and it
// sends every object and pod to the API server as a server-side dry run, so
// the cluster's own validation, admission and RBAC judge what up would
// apply. Nothing is built, pushed, created or deleted, nothing waits for a
// dependency, and nothing is published.
//
// Every problem the server reports is collected, so one run lists them all.
func (e *Engine) upDryRun(ctx context.Context, o UpOptions) error {
	sel, imageSel, err := e.upSelection(o)
	if err != nil {
		return err
	}
	out, err := e.Render(ctx)
	if err != nil {
		return err
	}
	for _, w := range out.Warnings {
		e.progress("WARN %s", w)
	}
	for _, b := range out.Binds {
		if _, serr := os.Stat(b); os.IsNotExist(serr) {
			e.progress("Creating directory %s (a missing bind source)", b)
		}
	}
	cl, err := e.Target.Up(ctx, e.Err, target.Requirements{Binds: out.Binds, Create: o.CreateCluster, DryRun: true})
	offline := errors.Is(err, target.ErrNotRunning)
	if err != nil && !offline {
		return err
	}
	platform := ""
	if !offline {
		if platform, err = e.Target.Platform(ctx); err != nil {
			return err
		}
	}
	if !o.NoBuild {
		e.planBuilds(ctx, out, imageSel, o.Build, platform)
	}
	if out, err = e.Render(ctx); err != nil {
		return err
	}
	if offline {
		e.progress(
			"WARN %s is not running yet: what follows is rendered only, not checked by an API server",
			e.Target.Describe(),
		)
		e.planOffline(out, sel)
		return nil
	}
	cs, err := kubernetes.NewForConfig(cl.Config)
	if err != nil {
		return err
	}
	return e.planCluster(ctx, cs, out, sel, imageSel, o)
}

// planCluster is the part of up's dry run that a running cluster answers.
func (e *Engine) planCluster(
	ctx context.Context,
	cs *kubernetes.Clientset,
	out *render.Output,
	sel, imageSel map[string]bool,
	o UpOptions,
) error {
	var problems []error
	if err := e.Target.LoadImages(ctx, e.Err, loadRequest(out, imageSel, true)); err != nil {
		problems = append(problems, err)
	}
	nsExists, err := e.planNamespace(ctx, cs)
	if err != nil {
		return err
	}
	if !nsExists {
		e.progress(
			"WARN namespace %s does not exist yet, and the API server checks nothing inside a namespace that does not exist: its objects and pods are rendered only",
			e.Namespace(),
		)
	}
	want, objProblems := e.planObjects(ctx, cs, out.Objects, nsExists)
	problems = append(problems, objProblems...)
	if nsExists {
		if err := e.prune(ctx, cs, want); err != nil {
			return err
		}
	}
	if err := e.applyManifests(ctx, cs, out.Manifests, nsExists); err != nil {
		problems = append(problems, err)
	}
	if nsExists {
		if err := e.orphans(ctx, cs, o.RemoveOrphans); err != nil {
			return err
		}
	}
	for _, s := range out.Services {
		if sel[s.Name] {
			problems = append(problems, e.planService(ctx, cs, s, o, nsExists)...)
		}
	}
	e.planPublish(out, sel)
	if len(problems) > 0 {
		return fmt.Errorf("dry run: up would fail on %d problem(s):\n%w", len(problems), errors.Join(problems...))
	}
	return nil
}

// planObjects reports what up would do with each Service, ConfigMap, Secret
// and claim, and returns their resource/name keys and the server's refusals.
func (e *Engine) planObjects(
	ctx context.Context,
	cs *kubernetes.Clientset,
	objs []render.Object,
	nsExists bool,
) (want map[string]bool, problems []error) {
	want = map[string]bool{}
	for _, obj := range objs {
		res := resourceFor(obj)
		want[res+"/"+obj.GetName()] = true
		action := actionCreate
		if nsExists {
			var err error
			if action, err = e.dryRunApply(ctx, cs, obj); err != nil {
				problems = append(problems, err)
				continue
			}
		}
		e.progress(" ✔ %s %s  %s", objectKind(res), obj.GetName(), action)
	}
	return want, problems
}

// planBuilds reports the builds up would run: the same choice as
// buildMissing, without building.
func (e *Engine) planBuilds(ctx context.Context, out *render.Output, sel map[string]bool, force bool, platform string) {
	for _, s := range out.Services {
		if !sel[s.Name] || s.Build == nil {
			continue
		}
		svc := e.Project.Services[s.Name]
		want := platform
		if svc.Platform != "" {
			want = svc.Platform
		}
		if !force && svc.PullPolicy != types.PullPolicyBuild && !e.needsBuild(ctx, s.Source, want) {
			continue
		}
		if want == "" {
			e.progress("[+] Building %s", s.Name)
		} else {
			e.progress("[+] Building %s (%s)", s.Name, want)
		}
	}
}

// planNamespace reports whether the project's namespace exists, and when it
// does not, asks the server to validate creating it.
func (e *Engine) planNamespace(ctx context.Context, cs *kubernetes.Clientset) (bool, error) {
	ns := e.Namespace()
	cur, err := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	switch {
	case err == nil && cur.DeletionTimestamp == nil:
		return true, nil
	case err == nil:
		e.progress("WARN namespace %s is being deleted: up would wait for that, then create it again", ns)
	case !apierrors.IsNotFound(err):
		return false, err
	}
	_, err = cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{render.LabelManaged: render.ManagedBy}},
	}, metav1.CreateOptions{DryRun: dryRunAll})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return false, fmt.Errorf("creating namespace %s: %w", ns, err)
	}
	e.progress(" ✔ Namespace %s  Created", ns)
	return false, nil
}

// dryRunApply server-side-applies one object as a dry run, and reports
// whether up would create it, change it, or leave it as it is.
func (e *Engine) dryRunApply(ctx context.Context, cs *kubernetes.Clientset, obj render.Object) (string, error) {
	res := resourceFor(obj)
	client := cs.CoreV1().RESTClient()
	got := client.Get().Namespace(e.Namespace()).Resource(res).Name(obj.GetName()).Do(ctx)
	var cur []byte
	switch err := got.Error(); {
	case apierrors.IsNotFound(err):
	case err != nil:
		return "", fmt.Errorf("reading %s/%s: %w", res, obj.GetName(), err)
	default:
		if cur, err = got.Raw(); err != nil {
			return "", err
		}
	}
	body, err := json.Marshal(obj)
	if err != nil {
		return "", err
	}
	force := true
	opts := &metav1.PatchOptions{FieldManager: FieldManager, Force: &force, DryRun: dryRunAll}
	result := client.Patch(ktypes.ApplyPatchType).
		Namespace(e.Namespace()).Resource(res).Name(obj.GetName()).
		VersionedParams(opts, metav1.ParameterCodec).
		Body(body).Do(ctx)
	// Error, not Raw's error: only Error decodes the server's Status, which
	// carries the reason ("spec.clusterIPs[0]: may not change once set").
	if aerr := result.Error(); aerr != nil {
		return "", fmt.Errorf("applying %s/%s: %w", res, obj.GetName(), aerr)
	}
	after, err := result.Raw()
	if err != nil {
		return "", err
	}
	if cur == nil {
		return actionCreate, nil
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

// sameObject compares an object as the server holds it with the server's
// answer to a dry-run apply, ignoring the bookkeeping an apply touches even
// when it changes nothing.
func sameObject(before, after []byte) (bool, error) {
	var a, b map[string]any
	if err := json.Unmarshal(before, &a); err != nil {
		return false, err
	}
	if err := json.Unmarshal(after, &b); err != nil {
		return false, err
	}
	for _, m := range []map[string]any{a, b} {
		if meta, ok := m["metadata"].(map[string]any); ok {
			for _, k := range []string{"managedFields", "resourceVersion", "generation"} {
				delete(meta, k)
			}
		}
	}
	return reflect.DeepEqual(a, b), nil
}

// planService reports what up would do with one service's pods, and has the
// server validate each pod up would create.
func (e *Engine) planService(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	o UpOptions,
	nsExists bool,
) []error {
	have := map[string]*corev1.Pod{}
	var existing []corev1.Pod
	if nsExists {
		var err error
		if existing, err = e.projectPods(ctx, cs, map[string]bool{s.Name: true}, false); err != nil {
			return []error{err}
		}
		for i := range existing {
			have[existing[i].Name] = &existing[i]
		}
	}
	if s.DaemonSet != nil {
		return e.planGlobal(ctx, cs, s, o, existing, nsExists)
	}
	// A former DaemonSet's pods go first, as reconcile removes them
	// (removeGlobalPods).
	global, existing := splitGlobal(existing)
	_, shown := unwanted(global, nil)
	for _, n := range shown {
		e.progress(" ✔ Container %s  Removed", n)
	}
	var problems []error
	if s.Controller != nil && nsExists {
		// The controller makes the pods: the server judges its template.
		if err := e.applyController(ctx, cs, resourceStatefulSets, s.Controller.Name, s.Controller, true); err != nil {
			return []error{err}
		}
	}
	want := map[string]bool{}
	for _, pod := range s.Pods {
		want[pod.Name] = true
		action := podAction(pod, have[pod.Name], o)
		e.progress(" ✔ Container %s  %s", pod.Name, action)
		if action == actionKeep {
			continue
		}
		if nsExists && s.Controller == nil {
			if err := e.dryRunPod(ctx, cs, pod); err != nil {
				problems = append(problems, err)
				continue
			}
		}
		e.progress(" ✔ Container %s  Started", pod.Name)
	}
	_, shown = unwanted(existing, want)
	for _, n := range shown {
		e.progress(" ✔ Container %s  Removed", n)
	}
	return problems
}

// planGlobal is planService for a deploy.mode: global service: what
// reconcileGlobal would do. The server judges the DaemonSet; its pods are
// the live ones, found by label and numbered by node.
func (e *Engine) planGlobal(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	o UpOptions,
	existing []corev1.Pod,
	nsExists bool,
) []error {
	var global []corev1.Pod
	for _, p := range existing {
		if render.Global(&p) {
			global = append(global, p)
		} else {
			e.progress(" ✔ Container %s  Removed", p.Name)
		}
	}
	created := true
	if nsExists {
		_, err := cs.AppsV1().DaemonSets(e.Namespace()).Get(ctx, s.DaemonSet.Name, metav1.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return []error{err}
		}
		created = err != nil
		if aerr := e.applyController(ctx, cs, resourceDaemonSets, s.DaemonSet.Name, s.DaemonSet, true); aerr != nil {
			return []error{aerr}
		}
	}
	if created {
		e.progress(" ✔ DaemonSet %s  Created", s.DaemonSet.Name)
	}
	for i := range global {
		p := &global[i]
		action := podAction(s.Template, p, o)
		e.progress(" ✔ Container %s  %s", containerName(p), action)
		if action != actionKeep {
			e.progress(" ✔ Container %s  Started", containerName(p))
		}
	}
	return nil
}

// dryRunPod has the server validate creating a pod. The pod of that name
// may exist (up would delete it first), so the check uses a generated name.
func (e *Engine) dryRunPod(ctx context.Context, cs *kubernetes.Clientset, pod *corev1.Pod) error {
	p := pod.DeepCopy()
	p.GenerateName = p.Name + "-"
	p.Name = ""
	_, err := cs.CoreV1().
		Pods(e.Namespace()).
		Create(ctx, p, metav1.CreateOptions{FieldManager: FieldManager, DryRun: dryRunAll})
	if err != nil {
		return fmt.Errorf("creating %s: %w", pod.Name, err)
	}
	return nil
}

// planOffline reports what up would create on a cluster that is not running
// yet: everything, as rendered.
func (e *Engine) planOffline(out *render.Output, sel map[string]bool) {
	e.progress(" ✔ Namespace %s  Created", e.Namespace())
	for _, obj := range out.Objects {
		e.progress(" ✔ %s %s  %s", objectKind(resourceFor(obj)), obj.GetName(), actionCreate)
	}
	for _, m := range out.Manifests {
		e.progress(" ✔ %s %s  %s", m.GetKind(), m.GetName(), actionCreate)
	}
	for _, s := range out.Services {
		if !sel[s.Name] {
			continue
		}
		if s.DaemonSet != nil {
			e.progress(" ✔ DaemonSet %s  %s", s.DaemonSet.Name, actionCreate)
		}
		for _, pod := range s.Pods {
			e.progress(" ✔ Container %s  %s", pod.Name, actionCreate)
			e.progress(" ✔ Container %s  Started", pod.Name)
		}
	}
	e.planPublish(out, sel)
}

// planPublish reports the ports up would publish on this machine.
func (e *Engine) planPublish(out *render.Output, sel map[string]bool) {
	if lb := loadBalancerOf(out); lb != "" {
		for _, s := range out.Services {
			if !sel[s.Name] {
				continue
			}
			for _, p := range s.Published {
				port := p.Published
				if port == "" {
					port = fmt.Sprint(p.Target)
				}
				e.progress("Publishing %s on load balancer %s -> %s:%d/%s", port, lb, s.Name, p.Target, p.Protocol)
			}
		}
		return
	}
	for _, s := range out.Services {
		if !sel[s.Name] {
			continue
		}
		for _, p := range s.Published {
			host := p.HostIP
			if host == "" {
				host = anyAddress
			}
			port := p.Published
			if port == "" {
				port = "<random>"
			}
			e.progress("Publishing %s:%s -> %s:%d/%s", host, port, s.Name, p.Target, p.Protocol)
		}
	}
}

// loadBalancerOf names the project's LoadBalancer Service, or "" when its
// ports are forwarded to this machine.
func loadBalancerOf(out *render.Output) string {
	for _, o := range out.Objects {
		if svc, ok := o.(*corev1.Service); ok && svc.Spec.Type == corev1.ServiceTypeLoadBalancer {
			return svc.Name
		}
	}
	return ""
}

// downDryRun is `down --dry-run`: what down would stop and remove.
func (e *Engine) downDryRun(ctx context.Context, o DownOptions) error {
	_, cs, err := e.connect(ctx)
	switch {
	case errors.Is(err, target.ErrNotRunning):
	case err != nil:
		return err
	default:
		if err := e.planRemoveAll(ctx, cs, o.Volumes); err != nil {
			return err
		}
	}
	rec, err := e.readRecord()
	if err != nil {
		return err
	}
	req := target.DownRequest{Volumes: o.Volumes, VolumeNames: union(e.volumeNames(), rec.Volumes), DryRun: true}
	if err := e.Target.Down(ctx, e.Err, req); err != nil {
		return err
	}
	return e.removeImages(ctx, e.rmiImages(o.RemoveImages, rec))
}

// planRemoveAll reports what removeAll would delete.
func (e *Engine) planRemoveAll(ctx context.Context, cs *kubernetes.Clientset, volumes bool) error {
	// Stop honors DryRun: it reports the containers and deletes nothing.
	if err := e.Stop(ctx, nil, nil); err != nil {
		return err
	}
	ns := e.Namespace()
	list := metav1.ListOptions{LabelSelector: projectSelector(e.Project.Name)}
	pods, err := cs.CoreV1().Pods(ns).List(ctx, list)
	if err != nil {
		return err
	}
	for _, p := range pods.Items {
		if p.Labels[render.LabelOneOff] == "true" {
			e.progress(" ✔ Container %s  Removed", p.Name)
		}
	}
	// prune honors DryRun too: with nothing wanted, it reports every object.
	if perr := e.prune(ctx, cs, nil); perr != nil {
		return perr
	}
	if merr := e.applyManifests(ctx, cs, nil, true); merr != nil {
		return merr
	}
	if volumes {
		pvcs, lerr := cs.CoreV1().PersistentVolumeClaims(ns).List(ctx, list)
		if lerr != nil {
			return lerr
		}
		for i := range pvcs.Items {
			e.progress(" ✔ Volume %s  Removed", pvcs.Items[i].Name)
		}
	} else if e.Target.NamespaceHoldsVolumes() {
		return nil
	}
	cur, err := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if cur.Labels[render.LabelManaged] == render.ManagedBy {
		e.progress(" ✔ Namespace %s  Removed", ns)
	}
	return nil
}
