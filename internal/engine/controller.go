// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/render"
)

// The controllers kind-compose runs services under, by API resource.
const (
	resourceStatefulSets = "statefulsets"
	resourceDaemonSets   = "daemonsets"
)

// applyController server-side-applies a service's StatefulSet or DaemonSet
// (a dry run when dryRun is set).
func (e *Engine) applyController(
	ctx context.Context,
	cs *kubernetes.Clientset,
	resource, name string,
	obj any,
	dryRun bool,
) error {
	body, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	force := true
	opts := &metav1.PatchOptions{FieldManager: FieldManager, Force: &force}
	if dryRun {
		opts.DryRun = dryRunAll
	}
	err = cs.AppsV1().RESTClient().Patch(ktypes.ApplyPatchType).
		Namespace(e.Namespace()).Resource(resource).Name(name).
		VersionedParams(opts, metav1.ParameterCodec).
		Body(body).Do(ctx).Error()
	if err != nil {
		return fmt.Errorf("applying %s/%s: %w", resource, name, err)
	}
	return nil
}

// reconcileControlled makes a controlled service match its rendering: the
// StatefulSet carries the new template, and the pods that changed are
// deleted so the controller creates them again from it. Unchanged pods are
// left alone; missing ones the controller creates by itself.
func (e *Engine) reconcileControlled(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	o UpOptions,
) error {
	// A service that was global runs under a StatefulSet now: its
	// DaemonSet must not keep a pod on every node.
	if err := e.releaseKind(ctx, cs, resourceDaemonSets, s.Name); err != nil {
		return err
	}
	existing, err := e.projectPods(ctx, cs, map[string]bool{s.Name: true}, false)
	if err != nil {
		return err
	}
	if existing, err = e.removeGlobalPods(ctx, cs, existing); err != nil {
		return err
	}
	have := map[string]*corev1.Pod{}
	for i := range existing {
		have[existing[i].Name] = &existing[i]
	}
	if aerr := e.applyController(ctx, cs, resourceStatefulSets, s.Controller.Name, s.Controller, false); aerr != nil {
		return aerr
	}
	want := map[string]bool{}
	for _, pod := range s.Pods {
		want[pod.Name] = true
		action := podAction(pod, have[pod.Name], o)
		e.progress(" ✔ Container %s  %s", pod.Name, action)
		switch action {
		case actionKeep:
			continue
		case actionStart, actionRecreate:
			if derr := deletePods(ctx, cs, e.Namespace(), []string{pod.Name}, nil); derr != nil {
				return derr
			}
		}
		e.progress(" ✔ Container %s  Started", pod.Name)
	}
	return e.removeExtra(ctx, cs, existing, want)
}

// reconcileGlobal makes a deploy.mode: global service match its rendering.
// The DaemonSet carries the new template; each of its pods whose config
// hash differs from the template's is deleted, so the controller creates
// it again from the new one (OnDelete, as for a StatefulSet). Pods the
// service ran before as bare pods or under a StatefulSet are removed first:
// the DaemonSet's selector never adopts them.
func (e *Engine) reconcileGlobal(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	o UpOptions,
) error {
	if err := e.releaseKind(ctx, cs, resourceStatefulSets, s.Name); err != nil {
		return err
	}
	existing, err := e.projectPods(ctx, cs, map[string]bool{s.Name: true}, false)
	if err != nil {
		return err
	}
	global, _ := splitGlobal(existing)
	// everything not the DaemonSet's goes
	if err := e.removeExtra(ctx, cs, existing, globalNames(global)); err != nil {
		return err
	}
	_, gerr := cs.AppsV1().DaemonSets(e.Namespace()).Get(ctx, s.DaemonSet.Name, metav1.GetOptions{})
	created := apierrors.IsNotFound(gerr)
	if gerr != nil && !created {
		return gerr
	}
	if aerr := e.applyController(ctx, cs, resourceDaemonSets, s.DaemonSet.Name, s.DaemonSet, false); aerr != nil {
		return aerr
	}
	if created {
		e.progress(" ✔ DaemonSet %s  Created", s.DaemonSet.Name)
	}
	for i := range global {
		p := &global[i]
		name := containerName(p)
		action := podAction(s.Template, p, o)
		e.progress(" ✔ Container %s  %s", name, action)
		if action == actionKeep {
			continue
		}
		if derr := deletePods(ctx, cs, e.Namespace(), []string{p.Name}, nil); derr != nil {
			return derr
		}
		e.progress(" ✔ Container %s  Started", name)
	}
	return nil
}

func globalNames(pods []corev1.Pod) map[string]bool {
	names := map[string]bool{}
	for _, p := range pods {
		names[p.Name] = true
	}
	return names
}

// numberGlobal gives the pods of each deploy.mode: global service the
// replica number a DaemonSet does not: their place in the service's pods
// sorted by node name, from 1. Pods being deleted, and pods not yet on a
// node, sort after the rest, so a live pod keeps its number while a
// replaced one goes. The number is written into the pods' labels in memory
// (never to the cluster), so Replica, exec --index and logs --index read it
// as they read a bare pod's. It is stable while the node set is.
func numberGlobal(pods []corev1.Pod) {
	byService := map[string][]*corev1.Pod{}
	for i := range pods {
		p := &pods[i]
		if render.Global(p) {
			svc := p.Labels[render.LabelService]
			byService[svc] = append(byService[svc], p)
		}
	}
	for _, group := range byService {
		sort.SliceStable(group, func(i, j int) bool { return globalLess(group[i], group[j]) })
		for n, p := range group {
			p.Labels[render.LabelReplica] = fmt.Sprint(n + 1)
		}
	}
}

func globalLess(a, b *corev1.Pod) bool {
	if (a.DeletionTimestamp == nil) != (b.DeletionTimestamp == nil) {
		return a.DeletionTimestamp == nil
	}
	if (a.Spec.NodeName == "") != (b.Spec.NodeName == "") {
		return a.Spec.NodeName != ""
	}
	if a.Spec.NodeName != b.Spec.NodeName {
		return a.Spec.NodeName < b.Spec.NodeName
	}
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

// containerName is the name kind-compose shows for a pod: its own, which is
// <service>-<n> for every pod kind-compose or a StatefulSet names, and
// <service>-<n> by its runtime number for a DaemonSet's (numberGlobal),
// whose real name is the controller's.
func containerName(p *corev1.Pod) string {
	if render.Global(p) {
		if n := render.Replica(p); n != "" {
			return p.Labels[render.LabelService] + "-" + n
		}
	}
	return p.Name
}

// releaseController removes a service's StatefulSet and DaemonSet, if
// kind-compose made them, leaving their pods to whoever deletes them next:
// stop deletes them with their grace period, and the controller must not
// create them again behind it. A dry run releases nothing.
func (e *Engine) releaseController(ctx context.Context, cs *kubernetes.Clientset, service string) error {
	if err := e.releaseKind(ctx, cs, resourceStatefulSets, service); err != nil {
		return err
	}
	return e.releaseKind(ctx, cs, resourceDaemonSets, service)
}

// releaseKind deletes one controller of a service with orphan propagation,
// if it exists and is this project's.
func (e *Engine) releaseKind(ctx context.Context, cs *kubernetes.Clientset, resource, service string) error {
	if e.DryRun {
		return nil
	}
	name := dnsName(service)
	var meta metav1.Object
	var err error
	switch resource {
	case resourceDaemonSets:
		meta, err = cs.AppsV1().DaemonSets(e.Namespace()).Get(ctx, name, metav1.GetOptions{})
	default:
		meta, err = cs.AppsV1().StatefulSets(e.Namespace()).Get(ctx, name, metav1.GetOptions{})
	}
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	labels := meta.GetLabels()
	if labels[render.LabelManaged] != render.ManagedBy || labels[render.LabelProject] != dnsName(e.Project.Name) {
		return nil // not ours
	}
	orphan := metav1.DeletePropagationOrphan
	opts := metav1.DeleteOptions{PropagationPolicy: &orphan}
	switch resource {
	case resourceDaemonSets:
		err = cs.AppsV1().DaemonSets(e.Namespace()).Delete(ctx, name, opts)
	default:
		err = cs.AppsV1().StatefulSets(e.Namespace()).Delete(ctx, name, opts)
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// releaseAllControllers releases every StatefulSet and DaemonSet of the
// project, those of services no longer in the file included.
func (e *Engine) releaseAllControllers(ctx context.Context, cs *kubernetes.Clientset) error {
	list := metav1.ListOptions{LabelSelector: projectSelector(e.Project.Name)}
	sets, err := cs.AppsV1().StatefulSets(e.Namespace()).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range sets.Items {
		if rerr := e.releaseKind(ctx, cs, resourceStatefulSets, sets.Items[i].Name); rerr != nil {
			return rerr
		}
	}
	daemons, err := cs.AppsV1().DaemonSets(e.Namespace()).List(ctx, list)
	if err != nil {
		return err
	}
	for i := range daemons.Items {
		if rerr := e.releaseKind(ctx, cs, resourceDaemonSets, daemons.Items[i].Name); rerr != nil {
			return rerr
		}
	}
	return nil
}
