// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/blairham/kind-compose/internal/render"
)

// What follows is what a stack-spec engine asks of a running project beyond
// the compose commands: per-service state, a crash of one replica, and an
// exec on streams the caller owns.

// ServiceState is one service's pods: those not being deleted.
type ServiceState struct {
	Name      string
	Message   string
	Pods      []string
	Replicas  int
	Ready     int
	Running   int
	Completed int
	Failed    int
}

// ServiceStates reports every service of the project, in the project's
// order, including those with no pods.
func (e *Engine) ServiceStates(ctx context.Context) ([]ServiceState, error) {
	_, cs, err := e.connect(ctx)
	if err != nil {
		return nil, err
	}
	pods, err := e.projectPods(ctx, cs, nil, false)
	if err != nil {
		return nil, err
	}
	by := map[string]*ServiceState{}
	out := make([]ServiceState, 0, len(e.Project.Services))
	for _, n := range e.Project.ServiceNames() {
		out = append(out, ServiceState{Name: n})
	}
	for i := range out {
		by[dnsName(out[i].Name)] = &out[i]
	}
	for i := range pods {
		p := &pods[i]
		s := by[p.Labels[render.LabelService]]
		if s != nil && p.DeletionTimestamp == nil {
			s.add(p)
		}
	}
	return out, nil
}

// add counts one pod.
func (s *ServiceState) add(p *corev1.Pod) {
	s.Pods = append(s.Pods, p.Name)
	s.Replicas++
	switch p.Status.Phase {
	case corev1.PodSucceeded:
		s.Completed++
	case corev1.PodFailed:
		s.Failed++
		s.note(p.Status.Message)
	case corev1.PodRunning:
		s.Running++
		if podReady(p) {
			s.Ready++
		}
	}
	for _, c := range p.Status.ContainerStatuses {
		w := c.State.Waiting
		if w == nil || w.Reason == "" || w.Reason == reasonCreating {
			continue
		}
		if unrunnable[w.Reason] && p.Status.Phase != corev1.PodFailed {
			s.Failed++
		}
		s.note(w.Reason + ": " + w.Message)
	}
}

// reasonCreating is a container still being made: waiting, but not stuck.
const reasonCreating = "ContainerCreating"

// unrunnable are the waiting reasons of a container that will not start
// without a change.
var unrunnable = map[string]bool{
	"CrashLoopBackOff": true, "ImagePullBackOff": true, "ErrImagePull": true,
	"InvalidImageName": true, "CreateContainerConfigError": true,
}

func (s *ServiceState) note(msg string) {
	if s.Message == "" {
		s.Message = msg
	}
}

// ErrNoReplica means a service has no pod to act on.
var ErrNoReplica = errors.New("no such replica")

// KillReplicas deletes a service's pods without a grace period, as a crash
// would end them, and leaves their controller in place, so the service's
// restart policy decides what follows: a long-running service's controller
// starts them again. index picks one replica (from 1); 0 kills them all.
func (e *Engine) KillReplicas(ctx context.Context, service string, index int) error {
	_, cs, err := e.connect(ctx)
	if err != nil {
		return err
	}
	pods, err := e.projectPods(ctx, cs, map[string]bool{service: true}, false)
	if err != nil {
		return err
	}
	zero := int64(0)
	killed := 0
	for i := range pods {
		p := &pods[i]
		if index != 0 && render.Replica(p) != fmt.Sprint(index) {
			continue
		}
		err := cs.CoreV1().Pods(p.Namespace).Delete(ctx, p.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero})
		if err != nil {
			return err
		}
		e.progress(" ✔ Container %s  Killed", containerName(p))
		killed++
	}
	if killed == 0 {
		return fmt.Errorf("service %q: %w", service, ErrNoReplica)
	}
	return nil
}

// ExecStreams runs command in one running replica of service (index from
// 1; 0 picks the first ready one) on the caller's streams, without a
// terminal, and returns its exit code.
func (e *Engine) ExecStreams(
	ctx context.Context,
	service string,
	index int,
	command []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) (int, error) {
	cl, cs, err := e.connect(ctx)
	if err != nil {
		return 0, err
	}
	pods, err := e.projectPods(ctx, cs, map[string]bool{service: true}, false)
	if err != nil {
		return 0, err
	}
	var pod *corev1.Pod
	if index == 0 {
		for i := range pods {
			if p := &pods[i]; p.Status.Phase == corev1.PodRunning && p.DeletionTimestamp == nil && podReady(p) {
				pod = p
				break
			}
		}
		if pod == nil {
			return 0, fmt.Errorf("service %q: %w: none is ready", service, ErrNoReplica)
		}
	} else if pod, err = pickReplica(pods, service, index); err != nil {
		return 0, err
	}
	req := cs.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec")
	req.VersionedParams(&corev1.PodExecOptions{
		Container: pod.Spec.Containers[0].Name, Command: command,
		Stdin: stdin != nil, Stdout: stdout != nil, Stderr: stderr != nil,
	}, scheme.ParameterCodec)
	exec, err := executor(cl.Config, req.URL().String())
	if err != nil {
		return 0, err
	}
	// The two streams are copied concurrently, and a caller may pass one
	// writer for both (a buffer collecting the output): writes are
	// serialized so neither stream races the other.
	var mu sync.Mutex
	opts := remotecommand.StreamOptions{Stdin: stdin}
	if stdout != nil {
		opts.Stdout = &lockedWriter{mu: &mu, w: stdout}
	}
	if stderr != nil {
		opts.Stderr = &lockedWriter{mu: &mu, w: stderr}
	}
	err = exec.StreamWithContext(ctx, opts)
	var exitErr utilexec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus(), nil
	}
	return 0, err
}

// lockedWriter is a writer that shares a lock with another.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
