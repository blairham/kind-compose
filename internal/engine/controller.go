// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/render"
)

// applyController server-side-applies a service's StatefulSet (a dry run
// when dryRun is set).
func (e *Engine) applyController(
	ctx context.Context,
	cs *kubernetes.Clientset,
	sts *appsv1.StatefulSet,
	dryRun bool,
) error {
	body, err := json.Marshal(sts)
	if err != nil {
		return err
	}
	force := true
	opts := &metav1.PatchOptions{FieldManager: FieldManager, Force: &force}
	if dryRun {
		opts.DryRun = dryRunAll
	}
	err = cs.AppsV1().RESTClient().Patch(ktypes.ApplyPatchType).
		Namespace(e.Namespace()).Resource("statefulsets").Name(sts.Name).
		VersionedParams(opts, metav1.ParameterCodec).
		Body(body).Do(ctx).Error()
	if err != nil {
		return fmt.Errorf("applying statefulsets/%s: %w", sts.Name, err)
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
	existing, err := e.projectPods(ctx, cs, map[string]bool{s.Name: true}, false)
	if err != nil {
		return err
	}
	have := map[string]*corev1.Pod{}
	for i := range existing {
		have[existing[i].Name] = &existing[i]
	}
	if aerr := e.applyController(ctx, cs, s.Controller, false); aerr != nil {
		return aerr
	}
	for _, pod := range s.Pods {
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
	return nil
}

// releaseController removes a service's StatefulSet, if kind-compose made
// one, leaving its pods to whoever deletes them next: stop deletes them
// with their grace period, and the controller must not create them again
// behind it. A dry run releases nothing.
func (e *Engine) releaseController(ctx context.Context, cs *kubernetes.Clientset, service string) error {
	if e.DryRun {
		return nil
	}
	name := dnsName(service)
	sts, err := cs.AppsV1().StatefulSets(e.Namespace()).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if sts.Labels[render.LabelManaged] != render.ManagedBy || sts.Labels[render.LabelProject] != dnsName(e.Project.Name) {
		return nil // not ours
	}
	orphan := metav1.DeletePropagationOrphan
	err = cs.AppsV1().StatefulSets(e.Namespace()).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &orphan})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// releaseAllControllers releases every StatefulSet of the project, those of
// services no longer in the file included.
func (e *Engine) releaseAllControllers(ctx context.Context, cs *kubernetes.Clientset) error {
	list, err := cs.AppsV1().
		StatefulSets(e.Namespace()).
		List(ctx, metav1.ListOptions{LabelSelector: projectSelector(e.Project.Name)})
	if err != nil {
		return err
	}
	for i := range list.Items {
		if err := e.releaseController(ctx, cs, list.Items[i].Name); err != nil {
			return err
		}
	}
	return nil
}
