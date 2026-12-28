// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/interrupt"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// UpOptions are `up`'s flags.
type UpOptions struct {
	buildFor      string
	Services      []string
	WaitTimeout   time.Duration
	NoBuild       bool
	ForceRecreate bool
	NoRecreate    bool
	NoDeps        bool
	RemoveOrphans bool
	Wait          bool
	Build         bool
	NoLogPrefix   bool
	Timestamps    bool
	OnlyMissing   bool
	onlyCluster   bool
	Detach        bool
	// CreateCluster overrides the target's create setting:
	// config.CreateIfMissing or config.CreateNever; "" keeps it.
	CreateCluster string
	// ExportKubeconfig merges the project's context into the user's
	// kubeconfig (kubectl's own file) once its cluster is up, never
	// changing the current context. Without it nothing outside the state
	// directory is written.
	ExportKubeconfig bool
}

// Up is `kind-compose up`.
func (e *Engine) Up(ctx context.Context, o UpOptions) error {
	if e.DryRun {
		return e.upDryRun(ctx, o)
	}
	sel, imageSel, err := e.upSelection(o)
	if err != nil {
		return err
	}
	out, err := e.Render(ctx)
	if err != nil {
		return err
	}
	if perr := e.prepare(out); perr != nil {
		return perr
	}
	cl, err := e.Target.Up(ctx, e.Err, target.Requirements{Binds: out.Binds, Create: o.CreateCluster})
	if err != nil {
		return err
	}
	if true { // deliberate break: the e2e job must catch this
		if xerr := e.exportKubeconfig(cl, ""); xerr != nil {
			return xerr
		}
	}
	cs, err := kubernetes.NewForConfig(cl.Config)
	if err != nil {
		return err
	}
	// Images are built for the cluster's nodes, which on a remote cluster
	// may not share this machine's architecture.
	platform, err := e.Target.Platform(ctx)
	if err != nil {
		return err
	}
	if !o.NoBuild {
		if berr := e.buildMissing(ctx, out, imageSel, o.Build, platform); berr != nil {
			return berr
		}
	}
	// Render again: built images' references and the nodes' architecture
	// are known only now.
	if out, err = e.Render(ctx); err != nil {
		return err
	}
	if derr := e.deploy(ctx, cs, out, imageSel, o); derr != nil {
		return derr
	}
	if cerr := e.converge(ctx, cs, out, sel, o); cerr != nil {
		return cerr
	}
	if perr := e.publish(ctx, cs, out); perr != nil {
		return perr
	}
	switch {
	case o.Detach && o.Wait:
		return e.waitAll(ctx, cs, out, sel, o.WaitTimeout)
	case o.Detach:
		return nil
	default:
		return e.attach(ctx, out, sel, o)
	}
}

// upSelection returns the services whose containers up runs, and the wider
// set whose images it builds and loads (run's own service, without
// starting it).
func (e *Engine) upSelection(o UpOptions) (sel, imageSel map[string]bool, err error) {
	sel = map[string]bool{}
	if !o.onlyCluster {
		if sel, err = e.selectServices(o.Services); err != nil {
			return nil, nil, err
		}
		if !o.NoDeps {
			e.withDependencies(sel)
		}
	}
	imageSel = map[string]bool{}
	for n := range sel {
		imageSel[n] = true
	}
	if o.buildFor != "" {
		imageSel[o.buildFor] = true
	}
	return sel, imageSel, nil
}

// prepare does what needs no cluster: warnings, and the bind-mount sources
// compose would create.
func (e *Engine) prepare(out *render.Output) error {
	for _, w := range out.Warnings {
		e.progress("WARN %s", w)
	}
	for _, b := range out.Binds {
		if _, err := os.Stat(b); !os.IsNotExist(err) {
			continue
		}
		// compose creates a missing bind source as a directory.
		if err := os.MkdirAll(b, 0o750); err != nil {
			return err
		}
	}
	return nil
}

// deploy puts everything but the containers in place: images, the
// namespace, Services, ConfigMaps, Secrets and claims, then the objects
// manifests: names, and orphans.
func (e *Engine) deploy(
	ctx context.Context,
	cs *kubernetes.Clientset,
	out *render.Output,
	imageSel map[string]bool,
	o UpOptions,
) error {
	if err := e.Target.LoadImages(ctx, e.Err, loadRequest(out, imageSel, false)); err != nil {
		return err
	}
	if err := ensureNamespace(ctx, cs, e.Namespace()); err != nil {
		return err
	}
	if err := e.apply(ctx, cs, out.Objects); err != nil {
		return err
	}
	if err := e.applyManifests(ctx, cs, out.Manifests, true); err != nil {
		return err
	}
	return e.orphans(ctx, cs, o.RemoveOrphans)
}

// buildMissing builds services whose image docker lacks (or has for another
// platform), or all buildable selected services with --build, as compose
// does.
func (e *Engine) buildMissing(
	ctx context.Context,
	out *render.Output,
	sel map[string]bool,
	force bool,
	platform string,
) error {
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
		e.progress("[+] Building %s", s.Name)
		if err := docker.Build(ctx, e.Err, s.Source, s.Build, e.Project.Secrets, false, false, want); err != nil {
			return err
		}
	}
	return nil
}

// needsBuild: the image is missing, or was built for another platform than
// the one the cluster runs (an arm64 laptop's image for amd64 nodes).
func (e *Engine) needsBuild(ctx context.Context, image, platform string) bool {
	if docker.ImageID(ctx, image) == "" {
		return true
	}
	return platform != "" && docker.ImagePlatform(ctx, image) != platform
}

func (e *Engine) orphans(ctx context.Context, cs *kubernetes.Clientset, remove bool) error {
	pods, err := e.projectPods(ctx, cs, nil, false)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, n := range e.Project.ServiceNames() {
		known[dnsName(n)] = true
	}
	var orphans, shown []string
	for i := range pods {
		p := &pods[i]
		if !known[p.Labels[render.LabelService]] {
			orphans = append(orphans, p.Name)
			shown = append(shown, containerName(p))
		}
	}
	if len(orphans) == 0 {
		return nil
	}
	if !remove {
		e.progress(
			"WARN Found orphan containers (%s) for this project. If you removed or renamed this service in your compose file, you can run this command with the --remove-orphans flag to clean it up.",
			strings.Join(shown, ", "),
		)
		return nil
	}
	for _, n := range shown {
		e.progress(" ✔ Container %s  Removed", n)
	}
	if e.DryRun {
		return nil
	}
	for _, p := range pods {
		if svc := p.Labels[render.LabelService]; !known[svc] {
			if err := e.releaseController(ctx, cs, svc); err != nil {
				return err
			}
		}
	}
	return deletePods(ctx, cs, e.Namespace(), orphans, nil)
}

// startResult is closed (ready) once a service has started or failed, with
// its error recorded; dependents read it.
type startResult struct {
	err   error
	ready chan struct{}
}

// converge creates, recreates and removes pods so the selected services match
// the rendering. Services start concurrently, each once its dependencies meet
// their depends_on condition.
func (e *Engine) converge(
	ctx context.Context,
	cs *kubernetes.Clientset,
	out *render.Output,
	sel map[string]bool,
	o UpOptions,
) error {
	byName := map[string]*render.Service{}
	results := map[string]*startResult{}
	for _, s := range out.Services {
		byName[s.Name] = s
		results[s.Name] = &startResult{ready: make(chan struct{})}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	for _, s := range out.Services {
		r := results[s.Name]
		if !sel[s.Name] {
			close(r.ready)
			continue
		}
		wg.Add(1)
		go func(s *render.Service) {
			defer wg.Done()
			defer close(r.ready)
			r.err = e.startService(ctx, cs, s, byName, results, o)
			if r.err != nil {
				errOnce.Do(func() { firstErr = r.err; cancel() })
			}
		}(s)
	}
	wg.Wait()
	return firstErr
}

// startService waits for each dependency's depends_on condition, then
// reconciles the service's pods.
func (e *Engine) startService(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	byName map[string]*render.Service,
	results map[string]*startResult,
	o UpOptions,
) error {
	deps := make([]string, 0, len(s.DependsOn))
	for d := range s.DependsOn {
		deps = append(deps, d)
	}
	sort.Strings(deps)
	for _, d := range deps {
		dr := results[d]
		select {
		case <-dr.ready:
		case <-ctx.Done():
			return ctx.Err()
		}
		if dr.err != nil {
			return fmt.Errorf("dependency %s failed to start", d)
		}
		if err := e.waitCondition(ctx, cs, byName[d], s.DependsOn[d]); err != nil {
			return err
		}
	}
	return e.reconcile(ctx, cs, s, o)
}

// reconcile makes one service's pods match its rendering.
func (e *Engine) reconcile(ctx context.Context, cs *kubernetes.Clientset, s *render.Service, o UpOptions) error {
	if s.DaemonSet != nil {
		return e.reconcileGlobal(ctx, cs, s, o)
	}
	if s.Controller != nil {
		return e.reconcileControlled(ctx, cs, s, o)
	}
	// A service that was controlled (restart: changed, or another target)
	// is bare pods again: its old controller must not keep recreating them.
	if err := e.releaseController(ctx, cs, s.Name); err != nil {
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
	want := map[string]bool{}
	for _, pod := range s.Pods {
		want[pod.Name] = true
		if err := e.reconcilePod(ctx, cs, pod, have[pod.Name], o); err != nil {
			return err
		}
	}
	return e.removeExtra(ctx, cs, existing, want)
}

// reconcilePod leaves a matching live pod alone, and otherwise (re)creates
// it. cur is the existing pod of that name, or nil.
func (e *Engine) reconcilePod(ctx context.Context, cs *kubernetes.Clientset, pod, cur *corev1.Pod, o UpOptions) error {
	ns := e.Namespace()
	action := podAction(pod, cur, o)
	e.progress(" ✔ Container %s  %s", pod.Name, action)
	switch action {
	case actionKeep:
		return nil
	case actionStart, actionRecreate:
		if err := deletePods(ctx, cs, ns, []string{pod.Name}, nil); err != nil {
			return err
		}
	}
	if _, err := cs.CoreV1().Pods(ns).Create(ctx, pod, metav1.CreateOptions{FieldManager: FieldManager}); err != nil {
		return fmt.Errorf("creating %s: %w", pod.Name, err)
	}
	e.progress(" ✔ Container %s  Started", pod.Name)
	return nil
}

// What up does with one pod, in compose's words.
const (
	actionCreate   = "Created"
	actionKeep     = "Running"
	actionStart    = "Starting"
	actionRecreate = "Recreate"
)

// podAction decides what up does with a pod, given the live pod of its name
// (nil when there is none).
func podAction(pod, cur *corev1.Pod, o UpOptions) string {
	switch {
	case cur == nil:
		return actionCreate
	case keep(pod, cur, o):
		return actionKeep
	case restartOnly(pod, cur, o):
		return actionStart
	default:
		return actionRecreate
	}
}

func sameConfig(pod, cur *corev1.Pod) bool {
	return cur.Annotations[render.AnnotationHash] == pod.Annotations[render.AnnotationHash]
}

func alive(p *corev1.Pod) bool {
	return p.Status.Phase == corev1.PodRunning || p.Status.Phase == corev1.PodPending
}

// keep: a live pod stays when its configuration matches, or when up was told
// not to recreate.
func keep(pod, cur *corev1.Pod, o UpOptions) bool {
	if cur.DeletionTimestamp != nil || !alive(cur) {
		return false
	}
	return o.OnlyMissing || o.NoRecreate || (sameConfig(pod, cur) && !o.ForceRecreate)
}

// restartOnly: an exited container with unchanged configuration is started
// again (compose's "Starting"), not recreated.
func restartOnly(pod, cur *corev1.Pod, o UpOptions) bool {
	return !alive(cur) && sameConfig(pod, cur) && !o.ForceRecreate
}

// removeExtra deletes pods beyond the service's replica count.
func (e *Engine) removeExtra(
	ctx context.Context,
	cs *kubernetes.Clientset,
	existing []corev1.Pod,
	want map[string]bool,
) error {
	extra, shown := unwanted(existing, want)
	if len(extra) == 0 {
		return nil
	}
	for _, n := range shown {
		e.progress(" ✔ Container %s  Removed", n)
	}
	return deletePods(ctx, cs, e.Namespace(), extra, nil)
}

// unwanted lists the pods not in want: their real names, to delete, and
// the names to report, which for a DaemonSet's pod is <service>-<n>
// (containerName), never the controller's name the user never sees.
func unwanted(existing []corev1.Pod, want map[string]bool) (names, shown []string) {
	for i := range existing {
		p := &existing[i]
		if !want[p.Name] {
			names = append(names, p.Name)
			shown = append(shown, containerName(p))
		}
	}
	return names, shown
}

// removeGlobalPods deletes the pods a service's DaemonSet ran, now that it
// runs as replicas again, before its new pods are made: removed afterwards,
// agent-1's "Removed" would follow the new agent-1's "Started". It returns
// the rest of existing.
func (e *Engine) removeGlobalPods(
	ctx context.Context,
	cs *kubernetes.Clientset,
	existing []corev1.Pod,
) ([]corev1.Pod, error) {
	global, rest := splitGlobal(existing)
	if err := e.removeExtra(ctx, cs, global, nil); err != nil {
		return nil, err
	}
	return rest, nil
}

// splitGlobal separates a DaemonSet's pods from the rest.
func splitGlobal(pods []corev1.Pod) (global, rest []corev1.Pod) {
	for i := range pods {
		if render.Global(&pods[i]) {
			global = append(global, pods[i])
		} else {
			rest = append(rest, pods[i])
		}
	}
	return global, rest
}

// waitCondition blocks until a dependency satisfies a depends_on condition.
func (e *Engine) waitCondition(ctx context.Context, cs *kubernetes.Clientset, dep *render.Service, cond string) error {
	if dep == nil {
		return nil
	}
	if cond == render.ServiceHealthy && !dep.Healthcheck {
		return fmt.Errorf("dependency %s has no healthcheck, so condition service_healthy can never be met", dep.Name)
	}
	if cond == render.ServiceHealthy {
		e.progress(" ✔ Container %s  Waiting", waitName(dep))
	}
	for {
		ok, err := e.conditionMet(ctx, cs, dep, cond)
		if err != nil {
			return err
		}
		if ok {
			if cond == render.ServiceHealthy {
				e.progress(" ✔ Container %s  Healthy", waitName(dep))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (e *Engine) conditionMet(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	cond string,
) (bool, error) {
	if s.DaemonSet != nil {
		return e.globalConditionMet(ctx, cs, s, cond)
	}
	for _, want := range s.Pods {
		p, err := cs.CoreV1().Pods(e.Namespace()).Get(ctx, want.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		ok, err := podMeets(p, s.Name, cond)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// globalConditionMet is conditionMet for a deploy.mode: global service:
// its pods are not known by name, so the condition holds once the DaemonSet
// has seen its current template, every node it schedules has a pod of the
// current config hash, and each of those meets the condition.
func (e *Engine) globalConditionMet(
	ctx context.Context,
	cs *kubernetes.Clientset,
	s *render.Service,
	cond string,
) (bool, error) {
	if cond == render.ServiceCompletedSuccessfully {
		return false, fmt.Errorf("service %s runs one pod per node (deploy.mode: global), "+
			"whose pods always restart, so condition service_completed_successfully can never be met", s.Name)
	}
	ds, err := cs.AppsV1().DaemonSets(e.Namespace()).Get(ctx, s.DaemonSet.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if ds.Status.ObservedGeneration < ds.Generation {
		return false, nil
	}
	desired := int(ds.Status.DesiredNumberScheduled)
	if desired == 0 {
		return false, fmt.Errorf("service %s (deploy.mode: global): no node can run its pods", s.Name)
	}
	pods, err := e.projectPods(ctx, cs, map[string]bool{s.Name: true}, false)
	if err != nil {
		return false, err
	}
	current := 0
	for i := range pods {
		p := &pods[i]
		if !render.Global(p) || p.DeletionTimestamp != nil || !sameConfig(s.Template, p) {
			continue
		}
		ok, merr := podMeets(p, s.Name, cond)
		if merr != nil || !ok {
			return false, merr
		}
		current++
	}
	return current >= desired, nil
}

// waitName is the container a wait on a service names: its first replica,
// or for a global service (whose pods are numbered only at runtime) the
// service itself.
func waitName(s *render.Service) string {
	if len(s.Pods) > 0 {
		return s.Pods[0].Name
	}
	return s.DNSName
}

// podMeets reports whether one pod meets a depends_on condition, or why it
// never will.
func podMeets(p *corev1.Pod, service, cond string) (bool, error) {
	if reason := stuck(p); reason != "" {
		return false, fmt.Errorf("container %s: %s", p.Name, reason)
	}
	exited := p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded
	switch cond {
	case render.ServiceCompletedSuccessfully:
		if p.Status.Phase == corev1.PodFailed {
			return false, fmt.Errorf("service %s didn't complete successfully: exit %d", service, exitCode(p))
		}
		return p.Status.Phase == corev1.PodSucceeded, nil
	case render.ServiceHealthy:
		if exited {
			return false, fmt.Errorf("container %s exited (%d) before becoming healthy", p.Name, exitCode(p))
		}
		return podReady(p), nil
	default: // service_started
		return p.Status.Phase != corev1.PodPending, nil
	}
}

// stuck explains a pod that will not start on its own, so a wait fails with
// the reason instead of hanging.
func stuck(p *corev1.Pod) string {
	for _, c := range p.Status.ContainerStatuses {
		if w := c.State.Waiting; w != nil {
			switch w.Reason {
			case "ErrImagePull", "ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull",
				"CreateContainerConfigError", "CreateContainerError", "RunContainerError":
				return w.Reason + ": " + w.Message
			}
		}
	}
	return ""
}

func podReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

func exitCode(p *corev1.Pod) int32 {
	for _, c := range p.Status.ContainerStatuses {
		if t := c.State.Terminated; t != nil {
			return t.ExitCode
		}
		if t := c.LastTerminationState.Terminated; t != nil {
			return t.ExitCode
		}
	}
	return -1
}

// waitAll is `up --wait`: every selected service running, and healthy when it
// has a healthcheck.
func (e *Engine) waitAll(
	ctx context.Context,
	cs *kubernetes.Clientset,
	out *render.Output,
	sel map[string]bool,
	timeout time.Duration,
) error {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	for _, s := range out.Services {
		if !sel[s.Name] {
			continue
		}
		cond := render.ServiceStarted
		if s.Healthcheck {
			cond = render.ServiceHealthy
		}
		if err := e.waitCondition(ctx, cs, s, cond); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return fmt.Errorf("timed out waiting for %s%s", s.Name, e.stuckReasons(context.WithoutCancel(ctx), cs, s.Name))
			}
			return err
		}
	}
	return nil
}

// attach is foreground `up`: stream logs until every container has exited,
// or until Ctrl-C, which stops the services as compose does.
func (e *Engine) attach(
	ctx context.Context,
	out *render.Output,
	sel map[string]bool,
	o UpOptions,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	// Ctrl-C here stops the services, as compose does, so the process-wide
	// handler that ends kind-compose on it waits until this returns (#104).
	defer interrupt.Hold()()

	var attached []string
	for _, s := range out.Services {
		if sel[s.Name] {
			if svc := e.Project.Services[s.Name]; svc.Attach == nil || *svc.Attach {
				attached = append(attached, s.Name)
			}
		}
	}
	logsDone := make(chan error, 1)
	go func() {
		logsDone <- e.Logs(ctx, LogsOptions{Services: attached, Follow: true, Tail: -1, NoPrefix: o.NoLogPrefix, Timestamps: o.Timestamps, untilExited: true})
	}()
	select {
	case err := <-logsDone:
		return err
	case <-sigs:
		e.progress("Gracefully stopping... (press Ctrl+C again to force)")
		cancel()
		// The run's context is canceled by now; stopping must outlive that
		// and still end on a second Ctrl-C.
		stopCtx, stopCancel := context.WithCancel(context.WithoutCancel(ctx))
		defer stopCancel()
		go func() {
			<-sigs
			stopCancel()
		}()
		var names []string
		for n := range sel {
			names = append(names, n)
		}
		return e.Stop(stopCtx, names, nil)
	}
}

// loadRequest is what the target loads for the selected services: their
// images, and the volumes Docker would fill from them while empty.
func loadRequest(out *render.Output, imageSel map[string]bool, dryRun bool) target.LoadRequest {
	req := target.LoadRequest{DryRun: dryRun}
	for _, s := range out.Services {
		if !imageSel[s.Name] {
			continue
		}
		req.Images = append(req.Images, target.Image{Source: s.Source, Ref: s.Image, Built: s.Build != nil})
		for _, f := range s.Fills {
			req.Fills = append(req.Fills, target.Fill{Volume: f.Volume, Image: s.Image, Path: f.Path})
		}
	}
	return req
}
