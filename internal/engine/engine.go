// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package engine implements the compose commands against a target.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/internal/manifests"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// FieldManager owns the fields kind-compose applies.
const FieldManager = "kind-compose"

// Options are the global flags.
type Options struct {
	ConfigFile   string   // kind-compose.yml (-c)
	ComposeFiles []string // overrides the file's compose list (-f)
	ProjectDir   string
	ProjectName  string
	Target       string
	Profiles     []string
	EnvFiles     []string
	// DryRun is docker compose's --dry-run: commands that change something
	// say what they would do, and change nothing.
	DryRun bool
	// Fragments renders kind-compose.yml's fragments: through its source
	// plugin; nil refuses a project that has any.
	Fragments FragmentRenderer
	// Stack resolves kind-compose.yml's use: (stack fragments); nil refuses
	// a project that has any.
	Stack StackResolver
	// FragmentFlags are --preset, --set and --feature.
	FragmentFlags fragments.CLI
	// Backend are the backend flags: with one, or a backends.yaml beside
	// kind-compose.yml and no Target, the project runs on a backend.
	Backend clusters.Flags
}

// FragmentRenderer renders a project's fragments into a compose file
// (docs/design-fragments.md).
type FragmentRenderer interface {
	RenderFragments(
		ctx context.Context,
		f *config.File,
		cli fragments.CLI,
		svc fragments.Services,
	) (fragments.Result, error)
}

// anyAddress is how docker shows a port published on every interface.
const anyAddress = "0.0.0.0"

// dryRunPrefix marks every progress line of a dry run, as docker compose's
// does.
const dryRunPrefix = "DRY-RUN MODE - "

// Engine runs commands for one project on one target.
type Engine struct {
	Target     target.Target
	Out        io.Writer
	Err        io.Writer
	File       *config.File
	Project    *types.Project
	TargetName string
	mu         sync.Mutex
	// DryRun: see Options.DryRun.
	DryRun bool
	// Hermetic is an engine embedded with a project it did not load from
	// files (a stack-spec stack): it keeps no state on this machine and runs
	// no docker, so it never reads the image's healthcheck, records
	// manifests or removes images. Such a project has no manifests or
	// builds for any of that to matter.
	Hermetic bool
}

// project is what New reads before it loads anything: kind-compose.yml,
// the project's own compose files, and the options compose loads them with.
func project(o Options) (*config.File, compose.Options, error) {
	wd := o.ProjectDir
	if wd == "" {
		var err error
		if wd, err = os.Getwd(); err != nil {
			return nil, compose.Options{}, err
		}
	}
	f, err := config.Load(o.ConfigFile, wd)
	if err != nil {
		return nil, compose.Options{}, err
	}
	files := f.Compose
	if len(o.ComposeFiles) > 0 {
		files = nil
		for _, c := range o.ComposeFiles {
			abs, aerr := filepath.Abs(c)
			if aerr != nil {
				return nil, compose.Options{}, aerr
			}
			files = append(files, abs)
		}
	}
	if len(files) == 0 {
		return nil, compose.Options{}, fmt.Errorf("no compose file found in %s (looked for %v); name one with -f",
			f.Dir, config.ComposeFileNames)
	}
	name := o.ProjectName
	if name == "" {
		name = f.Name
	}
	workDir := o.ProjectDir
	if workDir == "" {
		workDir = filepath.Dir(files[0])
	}
	return f, compose.Options{
		Files: files, WorkingDir: workDir, Name: name, Profiles: o.Profiles, EnvFiles: o.EnvFiles,
	}, nil
}

// projectTarget is the selected target for the loaded project: the one
// built before rendering, if there was one, which must have been built for
// the same project name, else a new one.
func projectTarget(
	ctx context.Context,
	o Options,
	f *config.File,
	project string,
	early *early,
) (string, target.Target, error) {
	if early != nil {
		if early.project != project {
			return "", nil, fmt.Errorf("the project's name read early, %s, is not the name it loaded with, %s",
				early.project, project)
		}
		return early.name, early.target, nil
	}
	return selectTarget(ctx, o, f, project)
}

// New loads kind-compose.yml and the compose project, and picks the target.
func New(ctx context.Context, o Options, out, errw io.Writer) (*Engine, error) {
	f, co, err := project(o)
	if err != nil {
		return nil, err
	}
	svc, early, err := targetServices(ctx, o, f, co)
	if err != nil {
		return nil, err
	}
	switch {
	case f.UsesFragments():
		if !o.FragmentFlags.Empty() {
			return nil, errors.New("the --preset, --set and --feature flags apply to fragments: only, not to use")
		}
		if co.Files, err = withUses(ctx, o.Stack, f, co.Files, errw); err != nil {
			return nil, err
		}
	case len(f.Fragments) > 0:
		if _, err = fmt.Fprintln(errw, fragmentsDeprecated); err != nil {
			return nil, err
		}
		var outputs map[string]string
		if co.Files, outputs, err = withFragments(ctx, o.Fragments, f, o.FragmentFlags, svc, co.Files, errw); err != nil {
			return nil, err
		}
		co.Outputs = []compose.OutputSet{{From: "the fragments", Prefix: fragments.OutputPrefix, Values: outputs}}
	case !o.FragmentFlags.Empty():
		return nil, errors.New("--preset, --set and --feature apply to fragments, and kind-compose.yml uses none")
	}
	p, err := compose.Load(ctx, co)
	if err != nil {
		return nil, err
	}
	tname, t, err := projectTarget(ctx, o, f, p.Name, early)
	if err != nil {
		return nil, err
	}
	// A provider's outputs need the project's name, which the first load
	// settles; the project is then loaded again with them.
	if out, ok := t.(target.Outputter); ok {
		prefix, outputs, oerr := out.Outputs(ctx)
		if oerr != nil {
			return nil, oerr
		}
		co.Outputs = append(co.Outputs, compose.OutputSet{From: "the provider", Prefix: prefix, Values: outputs})
		co.Name = p.Name
		if p, err = compose.Load(ctx, co); err != nil {
			return nil, err
		}
	}
	if o.DryRun {
		// Everything a dry run reports goes to the progress stream,
		// targets' messages included, and every line of it is marked.
		errw = &output.PrefixWriter{W: errw, Prefix: dryRunPrefix}
	}
	return &Engine{File: f, Project: p, TargetName: tname, Target: t, Out: out, Err: errw, DryRun: o.DryRun}, nil
}

// Namespace is where the project's objects live.
func (e *Engine) Namespace() string { return e.Target.Namespace() }

func (e *Engine) progress(format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	output.Progress(e.Err, format, args...)
}

// Render renders the project for the current target.
func (e *Engine) Render(ctx context.Context) (*render.Output, error) {
	out, err := render.Render(e.Project, e.renderOptions(ctx))
	if err != nil {
		return nil, err
	}
	if err := e.loadManifests(out); err != nil {
		return nil, err
	}
	return out, nil
}

func dnsName(s string) string { return compose.DNSName(s) }

func (e *Engine) renderOptions(ctx context.Context) render.Options {
	o := render.Options{
		Namespace: e.Namespace(),
		ReadFile:  os.ReadFile,
		ImageHealthcheck: func(image string) *types.HealthCheckConfig {
			return docker.Healthcheck(ctx, image)
		},
	}
	if e.Hermetic {
		o.ImageHealthcheck = nil
	}
	e.Target.RenderOptions(&o)
	return o
}

// connect returns a client for the running cluster.
func (e *Engine) connect(ctx context.Context) (*target.Cluster, *kubernetes.Clientset, error) {
	c, err := e.Target.Connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	cs, err := kubernetes.NewForConfig(c.Config)
	if err != nil {
		return nil, nil, err
	}
	return c, cs, nil
}

// selectServices validates service names; none means all.
func (e *Engine) selectServices(names []string) (map[string]bool, error) {
	sel := map[string]bool{}
	if len(names) == 0 {
		for _, n := range e.Project.ServiceNames() {
			sel[n] = true
		}
		return sel, nil
	}
	for _, n := range names {
		if _, ok := e.Project.Services[n]; !ok {
			return nil, fmt.Errorf("no such service: %s", n)
		}
		sel[n] = true
	}
	return sel, nil
}

// withDependencies adds every service the selected ones depend on.
func (e *Engine) withDependencies(sel map[string]bool) {
	var add func(n string)
	add = func(n string) {
		sel[n] = true
		for d := range e.Project.Services[n].DependsOn {
			if _, ok := e.Project.Services[d]; ok && !sel[d] {
				add(d)
			}
		}
	}
	for n := range sel {
		add(n)
	}
}

func projectSelector(project string) string {
	return render.LabelProject + "=" + compose.DNSName(project)
}

// ensureNamespace creates the project's namespace when missing.
func ensureNamespace(ctx context.Context, cs *kubernetes.Clientset, ns string) error {
	// A namespace still terminating from a down that just ran accepts no
	// new objects: wait it out, then create it afresh.
	if err := waitNamespaceGone(ctx, cs, ns, true); err != nil {
		return err
	}
	_, err := cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{render.LabelManaged: render.ManagedBy}},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return waitDefaultServiceAccount(ctx, cs, ns)
}

// waitDefaultServiceAccount waits for a namespace's default service account,
// which Kubernetes creates a moment after the namespace: a pod created before
// it exists is refused ("serviceaccount default not found").
func waitDefaultServiceAccount(ctx context.Context, cs *kubernetes.Clientset, ns string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		_, err := cs.CoreV1().ServiceAccounts(ns).Get(ctx, "default", metav1.GetOptions{})
		if err == nil {
			return nil
		}
		if !apierrors.IsNotFound(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("namespace %s has no default service account yet: %w", ns, ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// waitNamespaceGone waits until a namespace no longer exists. With
// onlyTerminating it returns at once for a namespace that exists and is not
// being deleted.
func waitNamespaceGone(ctx context.Context, cs *kubernetes.Clientset, name string, onlyTerminating bool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	for {
		ns, err := cs.CoreV1().Namespaces().Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if onlyTerminating && ns.DeletionTimestamp == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("namespace %s is still being deleted: %w", name, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

// objectKind names a resource in progress messages, in compose's words
// where compose has them (a claim is a volume).
func objectKind(resource string) string {
	switch resource {
	case "services":
		return "Service"
	case "configmaps":
		return "ConfigMap"
	case "secrets":
		return "Secret"
	case "persistentvolumeclaims":
		return "Volume"
	}
	return resource
}

func resourceFor(o render.Object) string {
	switch o.(type) {
	case *corev1.Service:
		return "services"
	case *corev1.ConfigMap:
		return "configmaps"
	case *corev1.Secret:
		return "secrets"
	case *corev1.PersistentVolumeClaim:
		return "persistentvolumeclaims"
	}
	return ""
}

// apply server-side-applies the rendered objects and deletes the project's
// objects that are no longer rendered.
func (e *Engine) apply(ctx context.Context, cs *kubernetes.Clientset, objs []render.Object) error {
	want, err := e.applyObjects(ctx, cs, objs)
	if err != nil {
		return err
	}
	return e.prune(ctx, cs, want)
}

// applyObjects server-side-applies objs and returns their resource/name keys.
func (e *Engine) applyObjects(
	ctx context.Context,
	cs *kubernetes.Clientset,
	objs []render.Object,
) (map[string]bool, error) {
	want := map[string]bool{}
	force := true
	opts := &metav1.PatchOptions{FieldManager: FieldManager, Force: &force}
	for _, o := range objs {
		res := resourceFor(o)
		body, err := json.Marshal(o)
		if err != nil {
			return nil, err
		}
		err = cs.CoreV1().RESTClient().Patch(ktypes.ApplyPatchType).
			Namespace(e.Namespace()).Resource(res).Name(o.GetName()).
			VersionedParams(opts, metav1.ParameterCodec).
			Body(body).Do(ctx).Error()
		if err != nil {
			return nil, fmt.Errorf("applying %s/%s: %w", res, o.GetName(), err)
		}
		want[res+"/"+o.GetName()] = true
	}
	return want, nil
}

// prune deletes the project's Services, ConfigMaps and Secrets that are no
// longer rendered, as compose removes what the file no longer names. Objects
// from manifests: are applyManifests's.
func (e *Engine) prune(ctx context.Context, cs *kubernetes.Clientset, want map[string]bool) error {
	ns := e.Namespace()
	core := cs.CoreV1()
	list := metav1.ListOptions{LabelSelector: projectSelector(e.Project.Name) + ",!" + manifests.LabelManifest}
	svcs, err := core.Services(ns).List(ctx, list)
	if err != nil {
		return err
	}
	cms, err := core.ConfigMaps(ns).List(ctx, list)
	if err != nil {
		return err
	}
	secrets, err := core.Secrets(ns).List(ctx, list)
	if err != nil {
		return err
	}
	stale := func(res string, names []string, del func(context.Context, string, metav1.DeleteOptions) error) error {
		for _, n := range names {
			if want[res+"/"+n] {
				continue
			}
			if e.DryRun {
				e.progress(" ✔ %s %s  Removed", objectKind(res), n)
				continue
			}
			if derr := del(ctx, n, metav1.DeleteOptions{}); derr != nil && !apierrors.IsNotFound(derr) {
				return derr
			}
		}
		return nil
	}
	var svcNames, cmNames, secretNames []string
	for i := range svcs.Items {
		svcNames = append(svcNames, svcs.Items[i].Name)
	}
	for i := range cms.Items {
		cmNames = append(cmNames, cms.Items[i].Name)
	}
	for i := range secrets.Items {
		secretNames = append(secretNames, secrets.Items[i].Name)
	}
	if err := stale("services", svcNames, core.Services(ns).Delete); err != nil {
		return err
	}
	if err := stale("configmaps", cmNames, core.ConfigMaps(ns).Delete); err != nil {
		return err
	}
	return stale("secrets", secretNames, core.Secrets(ns).Delete)
}

// publish reads back the NodePorts Kubernetes assigned and hands them to the
// target.
func (e *Engine) publish(ctx context.Context, cs *kubernetes.Clientset, out *render.Output) error {
	var ports []target.Port
	for _, s := range out.Services {
		if len(s.Published) == 0 {
			continue
		}
		svc, err := cs.CoreV1().Services(e.Namespace()).Get(ctx, render.PublishedServiceName(s.DNSName), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			// No NodePort Service: the target forwards to the pods itself.
			for _, p := range s.Published {
				ports = append(ports, target.Port{PublishedPort: p})
			}
			continue
		}
		if err != nil {
			return err
		}
		for _, p := range s.Published {
			for _, sp := range svc.Spec.Ports {
				if sp.Port == int32(p.Target) && strings.EqualFold(string(sp.Protocol), p.Protocol) {
					ports = append(ports, target.Port{PublishedPort: p, NodePort: sp.NodePort})
				}
			}
		}
	}
	return e.Target.Publish(ctx, ports)
}

// projectPods lists the project's pods, optionally only for some services.
func (e *Engine) projectPods(
	ctx context.Context,
	cs *kubernetes.Clientset,
	services map[string]bool,
	oneOffs bool,
) ([]corev1.Pod, error) {
	list, err := cs.CoreV1().
		Pods(e.Namespace()).
		List(ctx, metav1.ListOptions{LabelSelector: projectSelector(e.Project.Name)})
	if err != nil {
		return nil, err
	}
	dnsToName := map[string]string{}
	for _, n := range e.Project.ServiceNames() {
		dnsToName[compose.DNSName(n)] = n
	}
	var pods []corev1.Pod
	for _, p := range list.Items {
		if !oneOffs && p.Labels[render.LabelOneOff] == "true" {
			continue
		}
		if services != nil {
			if n, ok := dnsToName[p.Labels[render.LabelService]]; !ok || !services[n] {
				continue
			}
		}
		pods = append(pods, p)
	}
	numberGlobal(pods)
	sort.SliceStable(pods, func(i, j int) bool {
		if a, b := containerName(&pods[i]), containerName(&pods[j]); a != b {
			return a < b
		}
		return pods[i].Name < pods[j].Name
	})
	return pods, nil
}

// deletePods deletes pods and waits until they are gone, honoring each one's
// grace period unless timeout overrides it.
func deletePods(ctx context.Context, cs *kubernetes.Clientset, ns string, names []string, timeout *int64) error {
	uids := map[string]ktypes.UID{}
	for _, n := range names {
		cur, err := cs.CoreV1().Pods(ns).Get(ctx, n, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		uids[n] = cur.UID
		err = cs.CoreV1().Pods(ns).Delete(ctx, n, metav1.DeleteOptions{
			GracePeriodSeconds: timeout,
			// only the pod looked at: one recreated in between is another pod
			Preconditions: &metav1.Preconditions{UID: &cur.UID},
		})
		if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
			return err
		}
	}
	for _, n := range names {
		if uid, ok := uids[n]; ok {
			if err := waitGone(ctx, cs, ns, n, uid); err != nil {
				return err
			}
		}
	}
	return nil
}

// waitGone waits until the pod with this UID no longer exists. A pod of the
// same name with another UID is a new pod (a StatefulSet recreates a
// deleted pod under its name at once), so it does not count.
func waitGone(ctx context.Context, cs *kubernetes.Clientset, ns, name string, uid ktypes.UID) error {
	for {
		cur, err := cs.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) || (err == nil && cur.UID != uid) {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// ErrNoCluster reports a command that needs a running cluster.
func (e *Engine) noCluster(err error) error {
	if errors.Is(err, target.ErrNotRunning) {
		return fmt.Errorf(
			"project %s is not running on %s (run `kind-compose up` first)",
			e.Project.Name,
			e.Target.Describe(),
		)
	}
	return err
}
