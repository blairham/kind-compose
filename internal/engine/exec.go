// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// ExitError carries a container's non-zero exit status, which the CLI turns
// into its own exit status. It is a result, not a failure of kind-compose.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// ExecOptions are `exec`'s flags.
type ExecOptions struct {
	Service string
	User    string
	Workdir string
	Command []string
	Env     []string
	Index   int
	NoTTY   bool
	Detach  bool
}

// Exec is `kind-compose exec`.
func (e *Engine) Exec(ctx context.Context, o ExecOptions) error {
	if _, ok := e.Project.Services[o.Service]; !ok {
		return fmt.Errorf("no such service: %s", o.Service)
	}
	cl, cs, err := e.connect(ctx)
	if err != nil {
		return e.noCluster(err)
	}
	pod, err := e.execTarget(ctx, cs, o.Service, o.Index)
	if err != nil {
		return err
	}
	if o.User != "" {
		e.progress("WARN exec --user is not supported on Kubernetes; running as the container's user")
	}
	command := execCommand(o)
	if o.Detach {
		return e.stream(ctx, cl, cs, pod, "exec", command, false, false)
	}
	tty := !o.NoTTY && isTerminal(os.Stdin) && isTerminal(os.Stdout)
	return e.stream(ctx, cl, cs, pod, "exec", command, true, tty)
}

// execTarget is the running replica of a service that exec runs in: index,
// or 1.
func (e *Engine) execTarget(
	ctx context.Context,
	cs *kubernetes.Clientset,
	service string,
	index int,
) (*corev1.Pod, error) {
	pods, err := e.projectPods(ctx, cs, map[string]bool{service: true}, false)
	if err != nil {
		return nil, err
	}
	return pickReplica(pods, service, index)
}

// pickReplica is the running pod of service numbered index (0 means 1).
// An index past the service's pods is reported as out of range, naming how
// many there are: a global service has one per node, which the user may
// not know, and "not running" would send them looking for a crash.
func pickReplica(pods []corev1.Pod, service string, index int) (*corev1.Pod, error) {
	if index == 0 {
		index = 1
	}
	for i := range pods {
		p := &pods[i]
		if render.Replica(p) == fmt.Sprint(index) && p.Status.Phase == corev1.PodRunning &&
			p.DeletionTimestamp == nil {
			return p, nil
		}
	}
	if n := len(pods); n > 0 && index > n {
		noun := "containers"
		if n == 1 {
			noun = "container"
		}
		return nil, fmt.Errorf("--index %d is out of range: service %q has %d %s", index, service, n, noun)
	}
	return nil, fmt.Errorf("service %q is not running", service)
}

// execCommand wraps the command for what Kubernetes exec cannot set itself:
// a working directory and extra environment.
func execCommand(o ExecOptions) []string {
	if o.Workdir == "" && len(o.Env) == 0 {
		return o.Command
	}
	prefix := []string{"env"}
	if o.Workdir != "" {
		prefix = []string{"sh", "-c", `cd "$0" && exec "$@"`, o.Workdir, "env"}
	}
	wrapped := make([]string, 0, len(prefix)+len(o.Env)+len(o.Command))
	wrapped = append(wrapped, prefix...)
	wrapped = append(wrapped, o.Env...)
	return append(wrapped, o.Command...)
}

// stream connects this terminal to a pod's exec or attach subresource.
func (e *Engine) stream(
	ctx context.Context,
	cl *target.Cluster,
	cs *kubernetes.Clientset,
	pod *corev1.Pod,
	sub string,
	command []string,
	stdin, tty bool,
) error {
	req := cs.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource(sub)
	container := pod.Spec.Containers[0].Name
	if sub == "exec" {
		req.VersionedParams(&corev1.PodExecOptions{
			Container: container, Command: command,
			Stdin: stdin, Stdout: true, Stderr: !tty, TTY: tty,
		}, scheme.ParameterCodec)
	} else {
		req.VersionedParams(&corev1.PodAttachOptions{
			Container: container, Stdin: stdin, Stdout: true, Stderr: !tty, TTY: tty,
		}, scheme.ParameterCodec)
	}
	exec, err := executor(cl.Config, req.URL().String())
	if err != nil {
		return err
	}
	opts := remotecommand.StreamOptions{Stdout: os.Stdout, Tty: tty}
	if !tty {
		opts.Stderr = os.Stderr
	}
	if stdin {
		opts.Stdin = os.Stdin
	}
	if tty {
		fd := int(os.Stdin.Fd())
		state, rawErr := term.MakeRaw(fd)
		if rawErr != nil {
			return rawErr
		}
		q := newSizeQueue(int(os.Stdout.Fd()))
		opts.TerminalSizeQueue = q
		err = exec.StreamWithContext(ctx, opts)
		q.stop()
		// Restored inline, not deferred, so a terminal left in raw mode is
		// reported rather than discarded.
		if rerr := term.Restore(fd, state); rerr != nil && err == nil {
			err = rerr
		}
	} else {
		err = exec.StreamWithContext(ctx, opts)
	}
	var exitErr utilexec.ExitError
	if errors.As(err, &exitErr) {
		return &ExitError{Code: exitErr.ExitStatus()}
	}
	return err
}

// executor prefers the WebSocket protocol and falls back to SPDY for API
// servers that predate it, as kubectl does.
func executor(cfg *rest.Config, rawURL string) (remotecommand.Executor, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	spdy, err := remotecommand.NewSPDYExecutor(cfg, http.MethodPost, u)
	if err != nil {
		return nil, err
	}
	ws, err := remotecommand.NewWebSocketExecutor(cfg, http.MethodGet, rawURL)
	if err != nil {
		return spdy, nil //nolint:nilerr // SPDY alone still works
	}
	return remotecommand.NewFallbackExecutor(ws, spdy, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
}

type sizeQueue struct {
	ch   chan remotecommand.TerminalSize
	sigs chan os.Signal
	done chan struct{}
	fd   int
}

func newSizeQueue(fd int) *sizeQueue {
	q := &sizeQueue{
		fd:   fd,
		ch:   make(chan remotecommand.TerminalSize, 1),
		sigs: make(chan os.Signal, 1),
		done: make(chan struct{}),
	}
	q.push()
	signal.Notify(q.sigs, syscall.SIGWINCH)
	go func() {
		for {
			select {
			case <-q.sigs:
				q.push()
			case <-q.done:
				return
			}
		}
	}()
	return q
}

func (q *sizeQueue) push() {
	w, h, err := term.GetSize(q.fd)
	if err != nil {
		return
	}
	select {
	case q.ch <- remotecommand.TerminalSize{Width: uint16(w), Height: uint16(h)}:
	default:
	}
}

func (q *sizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case s := <-q.ch:
		return &s
	case <-q.done:
		return nil
	}
}

func (q *sizeQueue) stop() {
	signal.Stop(q.sigs)
	close(q.done)
}

// RunOptions are `run`'s flags.
type RunOptions struct {
	Env         map[string]string
	Service     string
	Name        string
	Command     []string
	Remove      bool
	NoTTY       bool
	NoDeps      bool
	Detach      bool
	Interactive bool
	Build       bool
}

// Run is `kind-compose run`: a one-off container for a service, started after
// its dependencies, attached to this terminal.
func (e *Engine) Run(ctx context.Context, o RunOptions) error {
	if _, ok := e.Project.Services[o.Service]; !ok {
		return fmt.Errorf("no such service: %s", o.Service)
	}
	deps := e.runDeps(o)
	// Bring up the dependencies (and the cluster) first, like compose.
	up := UpOptions{
		Services:    deps,
		Detach:      true,
		NoDeps:      len(deps) == 0,
		Build:       o.Build,
		onlyCluster: len(deps) == 0,
		buildFor:    o.Service,
	}
	if err := e.Up(ctx, up); err != nil {
		return err
	}
	cl, cs, err := e.connect(ctx)
	if err != nil {
		return err
	}
	name := o.Name
	if name == "" {
		// crypto/rand.Text is base32: lowercase it and it is a valid name.
		name = dnsName(o.Service) + "-run-" + strings.ToLower(rand.Text()[:6])
	}
	tty := !o.NoTTY && isTerminal(os.Stdin) && isTerminal(os.Stdout)
	stdin := o.Interactive && !o.Detach
	pod, err := render.OneOff(e.Project, e.renderOptions(ctx), o.Service, name, o.Command, o.Env, tty, stdin)
	if err != nil {
		return err
	}
	ns := e.Namespace()
	if _, err = cs.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{FieldManager: FieldManager}); err != nil {
		return err
	}
	if o.Detach {
		_, err = fmt.Fprintln(e.Out, name)
		return err
	}
	err = e.followOneOff(ctx, cl, cs, ns, name, stdin, tty)
	if o.Remove {
		// Removed even when the run failed or was interrupted, as compose
		// does; a failed removal is reported unless the run already failed.
		if derr := deletePods(context.WithoutCancel(ctx), cs, ns, []string{name}, nil); derr != nil && err == nil {
			err = derr
		}
	}
	return err
}

// runDeps are the services run starts first: the service's dependencies,
// unless -no-deps.
func (e *Engine) runDeps(o RunOptions) []string {
	if o.NoDeps {
		return nil
	}
	var deps []string
	for d := range e.Project.Services[o.Service].DependsOn {
		if _, ok := e.Project.Services[d]; ok {
			deps = append(deps, d)
		}
	}
	return deps
}

// followOneOff waits for a one-off pod to start, connects this terminal to it
// (or follows its output), and returns its exit status.
func (e *Engine) followOneOff(
	ctx context.Context,
	cl *target.Cluster,
	cs *kubernetes.Clientset,
	ns, name string,
	stdin, tty bool,
) error {
	cur, err := waitStarted(ctx, cs, ns, name)
	if err != nil {
		return err
	}
	if err := e.attachOrFollow(ctx, cl, cs, cur, stdin, tty); err != nil {
		return err
	}
	return waitExit(ctx, cs, ns, name)
}

// waitStarted waits until a pod has left Pending: running, or already done.
func waitStarted(ctx context.Context, cs *kubernetes.Clientset, ns, name string) (*corev1.Pod, error) {
	for {
		cur, err := cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		if r := stuck(cur); r != "" {
			return nil, errors.New(r)
		}
		if cur.Status.Phase != corev1.PodPending {
			return cur, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// attachOrFollow connects this terminal to an interactive one-off, or
// prints a non-interactive one's output from the start, which attach would
// miss. A command that finishes at once is gone before attach connects, and
// the pod's phase lags behind; its output is still in the log.
func (e *Engine) attachOrFollow(
	ctx context.Context,
	cl *target.Cluster,
	cs *kubernetes.Clientset,
	cur *corev1.Pod,
	stdin, tty bool,
) error {
	if cur.Status.Phase == corev1.PodRunning && (stdin || tty) {
		serr := e.stream(ctx, cl, cs, cur, "attach", nil, stdin, tty)
		var exitErr *ExitError
		if serr == nil || errors.As(serr, &exitErr) {
			return nil
		}
		if !e.finishesSoon(ctx, cs, cur.Namespace, cur.Name) {
			return serr
		}
	}
	return e.copyLogs(ctx, cs, cur.Namespace, cur.Name)
}

// copyLogs follows a pod's whole log to standard output.
func (e *Engine) copyLogs(ctx context.Context, cs *kubernetes.Clientset, ns, name string) error {
	rc, err := cs.CoreV1().Pods(ns).GetLogs(name, &corev1.PodLogOptions{Follow: true}).Stream(ctx)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(e.Out, rc)
	closeErr := rc.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

// waitExit waits for a pod to finish and returns its exit status: nil for 0,
// an ExitError otherwise.
func waitExit(ctx context.Context, cs *kubernetes.Clientset, ns, name string) error {
	for {
		cur, err := cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if cur.Status.Phase == corev1.PodSucceeded || cur.Status.Phase == corev1.PodFailed {
			if code := exitCode(cur); code != 0 {
				return &ExitError{Code: int(code)}
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// finishesSoon reports whether a pod reaches a terminal phase within a few
// seconds.
func (e *Engine) finishesSoon(ctx context.Context, cs *kubernetes.Clientset, ns, name string) bool {
	for range 20 {
		p, err := cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return false
		}
		if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return false
}
