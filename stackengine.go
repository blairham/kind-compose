// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/engine"
	"github.com/blairham/stack-spec/stack"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/blairham/kind-compose/internal/compose"
	kcengine "github.com/blairham/kind-compose/internal/engine"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/stackmap"
	"github.com/blairham/kind-compose/internal/target"
)

// EngineName is kind-compose's name in a stack-spec engine registry and in
// backends.yaml.
const EngineName = stackmap.Engine

// EngineOptions are the engine's options in backends.yaml (a backend's
// engine options) and on the command line.
type EngineOptions struct {
	// VolumeSize is the size of each named volume's claim; empty means 1Gi.
	VolumeSize string `yaml:"volumeSize" long:"volume-size" value-name:"SIZE" description:"size of each named volume's claim"`
	// StorageClass is the claims' StorageClass; empty means the cluster's
	// default.
	StorageClass string `yaml:"storageClass" long:"storage-class" value-name:"NAME" description:"StorageClass of the volumes' claims"`
}

// Driver registers kind-compose in a stack-spec engine registry.
func Driver() engine.Driver { return stackDriver{} }

type stackDriver struct{}

func (stackDriver) Name() string { return EngineName }
func (stackDriver) Options() any { return &EngineOptions{} }

func (stackDriver) Open(options any) (engine.Engine, error) {
	var o EngineOptions
	switch v := options.(type) {
	case nil:
	case *EngineOptions:
		if v != nil {
			o = *v
		}
	default:
		return nil, fmt.Errorf("engine %s: options are %T, want *kindcompose.EngineOptions", EngineName, options)
	}
	return &StackEngine{opts: o}, nil
}

// Entry describes the engine to stack-spec's backends package.
func Entry() backends.Entry {
	return backends.Entry{Name: EngineName, Options: func() any { return &EngineOptions{} }}
}

// StackEngine is kind-compose as a stack-spec engine: it maps a stack onto
// a compose project (a compose block carries what the neutral model cannot
// say) and runs it on the session's cluster as kind-compose runs a compose
// file on a context target, keeping nothing on this machine. It is safe for
// concurrent use.
type StackEngine struct {
	opts EngineOptions
}

var _ engine.Engine = (*StackEngine)(nil)

// Name returns [EngineName].
func (*StackEngine) Name() string { return EngineName }

// Capabilities reports what the engine does. It builds no images, and
// publishes no host ports: services are reached by name inside the
// cluster. It claims compose blocks; a kubernetes block is refused.
func (*StackEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{
		Features: []engine.Feature{
			engine.FeatureExec, engine.FeatureKill, engine.FeatureLogs, engine.FeatureReadiness,
			engine.FeatureRestart, engine.FeatureScale, engine.FeatureSecrets, engine.FeatureVolumes,
		},
		Blocks: []stack.BlockKind{stack.Compose},
	}
}

// Check refuses a stack the engine cannot run, changing nothing: what
// stack-spec's shared check finds (an unclaimed block, a missing
// capability), and what compose on a session cannot honor (a bind mount, a
// secret as a file, a compose block that does not decode).
func (e *StackEngine) Check(_ context.Context, s *stack.Stack, _ engine.Session) error {
	var problems []error
	var ce *engine.CheckError
	if err := engine.CheckStack(EngineName, e.Capabilities(), s); errors.As(err, &ce) {
		problems = append(problems, ce.Problems...)
	} else if err != nil {
		return err
	}
	problems = append(problems, stackmap.Check(s)...)
	if len(problems) == 0 {
		return nil
	}
	return &engine.CheckError{Engine: EngineName, Problems: problems}
}

// The record is a ConfigMap in the environment's namespace: what later
// calls need without the stack (its compose document and ports), and whose
// environment it is.
const (
	recordName     = "kind-compose-stack"
	recordLabel    = "kind-compose/stack"
	keyDocument    = "compose.yaml"
	keyProject     = "project"
	keyName        = "name"
	keyOwner       = "owner"
	keyClusterID   = "cluster"
	keyProvider    = "provider"
	keyClusterName = "clusterName"
	keyEndpoints   = "endpoints.json"
	keyScalePrefix = "scale."
)

// env is one environment's connection and names.
type env struct {
	ref       engine.Ref
	project   string
	namespace string
	config    *rest.Config
	cs        *kubernetes.Clientset
	cluster   engine.Cluster
}

func (e *StackEngine) connect(ctx context.Context, sess engine.Session, ref engine.Ref, project string) (*env, error) {
	if project == "" {
		project = ref.Name
	}
	if ref.Owner != "" {
		project += "-" + ref.Owner
	}
	ns := compose.DNSName(project)
	if ns == "" {
		return nil, fmt.Errorf(
			"engine %s: environment %q has no letter or digit to name a namespace by",
			EngineName,
			ref.Name,
		)
	}
	kc, err := sess.Kubeconfig(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(kc)
	if err != nil {
		return nil, fmt.Errorf("engine %s: the session's kubeconfig: %w", EngineName, err)
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &env{ref: ref, project: project, namespace: ns, config: cfg, cs: cs, cluster: sess.Cluster()}, nil
}

// record reads the environment's record: engine.ErrNotFound when there is
// none, engine.ErrWrongCluster when it was made on another cluster.
func (v *env) record(ctx context.Context) (*corev1.ConfigMap, error) {
	cm, err := v.cs.CoreV1().ConfigMaps(v.namespace).Get(ctx, recordName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("environment %q: %w", v.ref.Name, engine.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	if cm.Data[keyName] != v.ref.Name || cm.Data[keyOwner] != v.ref.Owner {
		return nil, &OccupiedError{Namespace: v.namespace, Name: cm.Data[keyName], Owner: cm.Data[keyOwner]}
	}
	if id := cm.Data[keyClusterID]; id != "" && v.cluster.ID != "" && id != v.cluster.ID {
		return nil, fmt.Errorf("environment %q was made on cluster %s: %w", v.ref.Name, id, engine.ErrWrongCluster)
	}
	return cm, nil
}

// OccupiedError means the namespace an environment would use holds another
// one: two stacks whose compose.project names agree, or an owner that
// makes one name out of two. Up refuses it; to every other call it is
// engine.ErrNotFound, since the environment asked for is not there.
type OccupiedError struct {
	Namespace, Name, Owner string
}

func (e *OccupiedError) Error() string {
	return fmt.Sprintf("namespace %s holds environment %q (owner %q)", e.Namespace, e.Name, e.Owner)
}

// Is makes an OccupiedError an engine.ErrNotFound.
func (e *OccupiedError) Is(err error) bool { return err == engine.ErrNotFound }

// open finds the environment ref names and the project it runs.
func (e *StackEngine) open(ctx context.Context, sess engine.Session, ref engine.Ref) (*env, *corev1.ConfigMap, error) {
	// The project's name may come from the stack's compose block, which
	// only Up sees; every environment's record says which it is.
	v, err := e.connect(ctx, sess, ref, "")
	if err != nil {
		return nil, nil, err
	}
	cm, err := v.record(ctx)
	if err == nil || !errors.Is(err, engine.ErrNotFound) {
		return v, cm, err
	}
	// Not under the environment's own name: a stack with compose.project.
	sel := metav1.ListOptions{LabelSelector: recordLabel + "=true"}
	all, lerr := v.cs.CoreV1().ConfigMaps(metav1.NamespaceAll).List(ctx, sel)
	if lerr != nil {
		return nil, nil, err // the first answer, not a listing the session may not allow
	}
	for i := range all.Items {
		c := &all.Items[i]
		if c.Name != recordName || c.Data[keyName] != ref.Name || c.Data[keyOwner] != ref.Owner {
			continue
		}
		w, werr := e.connect(ctx, sess, ref, c.Data[keyProject])
		if werr != nil {
			return nil, nil, werr
		}
		// The project already carries the owner.
		w.project, w.namespace = c.Data[keyProject], c.Namespace
		rec, rerr := w.record(ctx)
		return w, rec, rerr
	}
	return nil, nil, err
}

// project is the internal engine for the recorded project, writing its
// progress to errw and its output to out.
func (e *StackEngine) project(
	ctx context.Context,
	v *env,
	cm *corev1.ConfigMap,
	out, errw io.Writer,
) (*kcengine.Engine, error) {
	p, err := compose.LoadModel(ctx, v.project, "/", []byte(cm.Data[keyDocument]))
	if err != nil {
		return nil, fmt.Errorf("engine %s: reading environment %q's record: %w", EngineName, v.ref.Name, err)
	}
	for key, val := range cm.Data {
		name, ok := strings.CutPrefix(key, keyScalePrefix)
		if !ok {
			continue
		}
		n, err := strconv.Atoi(val)
		if svc, known := p.Services[name]; known && err == nil {
			svc.Scale = &n
			if svc.Deploy != nil {
				svc.Deploy.Replicas = &n
			}
			p.Services[name] = svc
		}
	}
	t := target.NewSession(v.config, target.SessionOptions{
		Name:         clusterName(v.cluster),
		Namespace:    v.namespace,
		VolumeSize:   e.opts.VolumeSize,
		StorageClass: e.opts.StorageClass,
	})
	return &kcengine.Engine{Project: p, Target: t, Out: out, Err: errw, Hermetic: true}, nil
}

func clusterName(c engine.Cluster) string {
	switch {
	case c.Provider != "" && c.Name != "":
		return c.Provider + "/" + c.Name
	case c.Name != "":
		return c.Name
	default:
		return "of the session"
	}
}

// Up brings s up as ref and returns once every service is ready.
func (e *StackEngine) Up(
	ctx context.Context,
	s *stack.Stack,
	sess engine.Session,
	ref engine.Ref,
	opts engine.UpOptions,
) (*engine.Environment, error) {
	ev := newEvents(opts.Events)
	ev.emit(engine.PhaseCheck, "", "checking the stack")
	if err := e.Check(ctx, s, sess); err != nil {
		ev.emit(engine.PhaseFailure, "", err.Error())
		return nil, err
	}
	name, err := stackmap.ProjectName(s, ref.Name)
	if err != nil {
		return nil, err
	}
	doc, err := stackmap.Document(s)
	if err != nil {
		return nil, err
	}
	v, err := e.connect(ctx, sess, ref, name)
	if err != nil {
		return nil, err
	}
	var occupied *OccupiedError
	if _, rerr := v.record(ctx); errors.As(rerr, &occupied) || (rerr != nil && !errors.Is(rerr, engine.ErrNotFound)) {
		return nil, rerr
	}
	endpoints := endpointsOf(s, v.namespace)
	eps, err := json.Marshal(endpoints)
	if err != nil {
		return nil, err
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: recordName, Namespace: v.namespace,
			Labels: map[string]string{recordLabel: "true", render.LabelManaged: render.ManagedBy},
		},
		Data: map[string]string{
			keyDocument: string(doc), keyProject: v.project, keyName: ref.Name, keyOwner: ref.Owner,
			keyClusterID: v.cluster.ID, keyProvider: v.cluster.Provider, keyClusterName: v.cluster.Name,
			keyEndpoints: string(eps),
		},
	}
	ev.emit(engine.PhaseApply, "", "recording environment "+ref.Name+" in namespace "+v.namespace)
	// Recorded before anything else is made, so a Down after an Up that
	// failed part way still finds what to remove.
	if werr := e.writeRecord(ctx, v, cm); werr != nil {
		return nil, werr
	}
	kc, err := e.project(ctx, v, cm, io.Discard, ev.writer())
	if err != nil {
		return nil, err
	}
	err = kc.Up(ctx, kcengine.UpOptions{Detach: true, Wait: true, NoBuild: true, RemoveOrphans: true})
	ev.flush()
	if err != nil {
		ev.emit(engine.PhaseFailure, "", err.Error())
		return nil, err
	}
	ev.emit(engine.PhaseDone, "", "environment "+ref.Name+" is ready")
	return &engine.Environment{Ref: ref, Engine: EngineName, Cluster: v.cluster, Endpoints: endpoints}, nil
}

// writeRecord makes the namespace, labeled as kind-compose's own so a Down
// removes it, and replaces the record in it.
func (e *StackEngine) writeRecord(ctx context.Context, v *env, cm *corev1.ConfigMap) error {
	_, err := v.cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: v.namespace, Labels: map[string]string{render.LabelManaged: render.ManagedBy}},
	}, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	cms := v.cs.CoreV1().ConfigMaps(v.namespace)
	cur, err := cms.Get(ctx, recordName, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		_, err = cms.Create(ctx, cm, metav1.CreateOptions{})
	case err == nil:
		cm.ResourceVersion = cur.ResourceVersion
		_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	}
	return err
}

// endpointsOf are where s's ports are reached inside the cluster: each
// service's name in the environment's namespace.
func endpointsOf(s *stack.Stack, namespace string) []engine.Endpoint {
	var out []engine.Endpoint
	for _, name := range sortedKeys(s.Services) {
		for _, p := range s.Services[name].Ports {
			proto := "tcp"
			if p.Protocol == stack.UDP {
				proto = "udp"
			}
			out = append(out, engine.Endpoint{
				Service: name,
				URL:     fmt.Sprintf("%s://%s.%s.svc:%d", proto, compose.DNSName(name), namespace, p.Container),
				Port:    p,
			})
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Down removes the environment: its containers and objects, its named
// volumes unless KeepVolumes, and its namespace with them. One that does
// not exist is not an error.
func (e *StackEngine) Down(ctx context.Context, sess engine.Session, ref engine.Ref, opts engine.DownOptions) error {
	ev := newEvents(opts.Events)
	v, cm, err := e.open(ctx, sess, ref)
	if errors.Is(err, engine.ErrNotFound) {
		ev.emit(engine.PhaseDone, "", "environment "+ref.Name+" does not exist")
		return nil
	}
	if err != nil {
		return err
	}
	kc, err := e.project(ctx, v, cm, io.Discard, ev.writer())
	if err != nil {
		return err
	}
	err = kc.Down(ctx, kcengine.DownOptions{Volumes: !opts.KeepVolumes, RemoveOrphans: true})
	ev.flush()
	if err != nil {
		ev.emit(engine.PhaseFailure, "", err.Error())
		return err
	}
	// Last, so a Down that failed part way can be run again.
	err = v.cs.CoreV1().ConfigMaps(v.namespace).Delete(ctx, recordName, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	ev.emit(engine.PhaseDone, "", "environment "+ref.Name+" removed")
	return nil
}

// Status reports each service's state.
func (e *StackEngine) Status(ctx context.Context, sess engine.Session, ref engine.Ref) (*engine.Status, error) {
	v, cm, err := e.open(ctx, sess, ref)
	if err != nil {
		return nil, err
	}
	kc, err := e.project(ctx, v, cm, io.Discard, io.Discard)
	if err != nil {
		return nil, err
	}
	states, err := kc.ServiceStates(ctx)
	if err != nil {
		return nil, err
	}
	st := &engine.Status{Ref: ref}
	for _, s := range states {
		st.Services = append(st.Services, engine.ServiceStatus{
			Name: s.Name, State: stateOf(s), Message: s.Message, Replicas: s.Replicas, Ready: s.Ready,
		})
	}
	slices.SortFunc(st.Services, func(a, b engine.ServiceStatus) int { return strings.Compare(a.Name, b.Name) })
	return st, nil
}

func stateOf(s kcengine.ServiceState) engine.State {
	switch {
	case s.Failed > 0:
		return engine.StateFailed
	case s.Replicas > 0 && s.Completed == s.Replicas:
		return engine.StateComplete
	case s.Replicas > 0 && s.Ready == s.Replicas:
		return engine.StateReady
	case s.Running > 0:
		return engine.StateRunning
	default:
		return engine.StatePending
	}
}

// Describe reports what kind-compose made for each service.
func (e *StackEngine) Describe(ctx context.Context, sess engine.Session, ref engine.Ref) (*engine.Description, error) {
	v, cm, err := e.open(ctx, sess, ref)
	if err != nil {
		return nil, err
	}
	kc, err := e.project(ctx, v, cm, io.Discard, io.Discard)
	if err != nil {
		return nil, err
	}
	d, err := kc.Describe(ctx)
	if err != nil {
		return nil, err
	}
	states, err := kc.ServiceStates(ctx)
	if err != nil {
		return nil, err
	}
	pods := map[string][]string{}
	for _, s := range states {
		pods[s.Name] = s.Pods
	}
	out := &engine.Description{Ref: ref}
	for _, s := range d.Services {
		objs := []string{"Service/" + compose.DNSName(s.Name)}
		if s.Controller != nil {
			objs = append(objs, s.Controller.Kind+"/"+s.Controller.Name)
		}
		for _, p := range pods[s.Name] {
			objs = append(objs, "Pod/"+p)
		}
		out.Services = append(out.Services, engine.ServiceDescription{Name: s.Name, Objects: objs})
	}
	slices.SortFunc(out.Services, func(a, b engine.ServiceDescription) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Endpoints reports where each service's ports are reached: by name,
// inside the cluster.
func (e *StackEngine) Endpoints(ctx context.Context, sess engine.Session, ref engine.Ref) ([]engine.Endpoint, error) {
	_, cm, err := e.open(ctx, sess, ref)
	if err != nil {
		return nil, err
	}
	var eps []engine.Endpoint
	if err := json.Unmarshal([]byte(cm.Data[keyEndpoints]), &eps); err != nil {
		return nil, fmt.Errorf("engine %s: reading environment %q's record: %w", EngineName, ref.Name, err)
	}
	return eps, nil
}

// service opens the environment of svc and checks the service is in it.
func (e *StackEngine) service(
	ctx context.Context,
	sess engine.Session,
	svc engine.ServiceRef,
	out, errw io.Writer,
) (*env, *corev1.ConfigMap, *kcengine.Engine, error) {
	v, cm, err := e.open(ctx, sess, svc.Env)
	if err != nil {
		return nil, nil, nil, err
	}
	kc, err := e.project(ctx, v, cm, out, errw)
	if err != nil {
		return nil, nil, nil, err
	}
	if _, ok := kc.Project.Services[svc.Service]; !ok {
		return nil, nil, nil, fmt.Errorf("service %q of environment %q: %w", svc.Service, svc.Env.Name, engine.ErrNotFound)
	}
	return v, cm, kc, nil
}

// Scale sets a service's replica count, and records it, so a later Restart
// keeps it. An Up of the stack again resets it to the stack's.
func (e *StackEngine) Scale(ctx context.Context, sess engine.Session, svc engine.ServiceRef, replicas int) error {
	if replicas < 0 {
		return fmt.Errorf("scale %s to %d: a replica count cannot be negative", svc.Service, replicas)
	}
	v, cm, _, err := e.service(ctx, sess, svc, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	cm.Data[keyScalePrefix+svc.Service] = strconv.Itoa(replicas)
	if _, uerr := v.cs.CoreV1().ConfigMaps(v.namespace).Update(ctx, cm, metav1.UpdateOptions{}); uerr != nil {
		return uerr
	}
	kc, err := e.project(ctx, v, cm, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	return kc.Up(ctx, kcengine.UpOptions{Services: []string{svc.Service}, Detach: true, NoBuild: true, NoDeps: true})
}

// Restart stops every replica of a service and starts it again.
func (e *StackEngine) Restart(ctx context.Context, sess engine.Session, svc engine.ServiceRef) error {
	_, _, kc, err := e.service(ctx, sess, svc, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	return kc.Restart(ctx, []string{svc.Service}, nil)
}

// replica is a stack-spec replica index (from 0) as kind-compose's replica
// number (from 1); nil is 0, every replica.
func replica(r *int) (int, error) {
	if r == nil {
		return 0, nil
	}
	if *r < 0 {
		return 0, fmt.Errorf("replica %d: %w", *r, engine.ErrNotFound)
	}
	return *r + 1, nil
}

// Kill deletes replicas without a grace period, as a crash would; a
// long-running service's controller starts them again.
func (e *StackEngine) Kill(
	ctx context.Context,
	sess engine.Session,
	svc engine.ServiceRef,
	opts engine.KillOptions,
) error {
	n, err := replica(opts.Replica)
	if err != nil {
		return err
	}
	_, _, kc, err := e.service(ctx, sess, svc, io.Discard, io.Discard)
	if err != nil {
		return err
	}
	err = kc.KillReplicas(ctx, svc.Service, n)
	if errors.Is(err, kcengine.ErrNoReplica) {
		return fmt.Errorf("%w: %w", err, engine.ErrNotFound)
	}
	return err
}

// Logs writes a service's logs to w.
func (e *StackEngine) Logs(
	ctx context.Context,
	sess engine.Session,
	svc engine.ServiceRef,
	opts engine.LogOptions,
	w io.Writer,
) error {
	n, err := replica(opts.Replica)
	if err != nil {
		return err
	}
	_, _, kc, err := e.service(ctx, sess, svc, w, io.Discard)
	if err != nil {
		return err
	}
	tail := int64(-1)
	if opts.Tail > 0 {
		tail = int64(opts.Tail)
	}
	return kc.Logs(ctx, kcengine.LogsOptions{
		Services: []string{svc.Service}, Tail: tail, Index: n, Follow: opts.Follow, NoPrefix: true, NoColor: true,
	})
}

// Exec runs a command in one replica of a service.
func (e *StackEngine) Exec(
	ctx context.Context,
	sess engine.Session,
	svc engine.ServiceRef,
	req engine.ExecRequest,
) (*engine.ExecResult, error) {
	n, err := replica(req.Replica)
	if err != nil {
		return nil, err
	}
	_, _, kc, err := e.service(ctx, sess, svc, io.Discard, io.Discard)
	if err != nil {
		return nil, err
	}
	code, err := kc.ExecStreams(ctx, svc.Service, n, req.Command, req.Stdin, req.Stdout, req.Stderr)
	if err != nil {
		if errors.Is(err, kcengine.ErrNoReplica) {
			err = fmt.Errorf("%w: %w", err, engine.ErrNotFound)
		}
		return nil, err
	}
	return &engine.ExecResult{ExitCode: code}, nil
}

// Ready reports whether every replica of a service is ready.
func (e *StackEngine) Ready(ctx context.Context, sess engine.Session, svc engine.ServiceRef) (bool, error) {
	_, _, kc, err := e.service(ctx, sess, svc, io.Discard, io.Discard)
	if err != nil {
		return false, err
	}
	states, err := kc.ServiceStates(ctx)
	if err != nil {
		return false, err
	}
	for _, s := range states {
		if s.Name == svc.Service {
			return s.Replicas > 0 && s.Ready == s.Replicas, nil
		}
	}
	return false, nil
}

// events turns kind-compose's progress lines into stack-spec events.
type events struct {
	sink engine.EventSink
	buf  bytes.Buffer
	mu   sync.Mutex
}

func newEvents(sink engine.EventSink) *events { return &events{sink: sink} }

func (ev *events) emit(phase engine.Phase, service, msg string) {
	if ev.sink == nil {
		return
	}
	ev.sink.Event(engine.Event{Time: time.Now(), Phase: phase, Service: service, Message: msg})
}

func (ev *events) writer() io.Writer { return lineWriter{ev} }

type lineWriter struct{ ev *events }

func (w lineWriter) Write(p []byte) (int, error) {
	w.ev.mu.Lock()
	defer w.ev.mu.Unlock()
	w.ev.buf.Write(p)
	for {
		line, err := w.ev.buf.ReadString('\n')
		if err != nil {
			// An unfinished line waits for the rest.
			partial := line
			w.ev.buf.Reset()
			w.ev.buf.WriteString(partial)
			return len(p), nil
		}
		w.ev.line(line)
	}
}

// flush emits a last line written without a newline.
func (ev *events) flush() {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	sc := bufio.NewScanner(&ev.buf)
	for sc.Scan() {
		ev.line(sc.Text())
	}
	ev.buf.Reset()
}

// line is one progress line, such as " ✔ Container web-1  Started".
func (ev *events) line(line string) {
	msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "✔"))
	if msg == "" {
		return
	}
	phase := engine.PhaseApply
	switch {
	case strings.Contains(msg, "Waiting") || strings.Contains(msg, "Healthy"):
		phase = engine.PhaseWait
	case strings.Contains(msg, "Removed") || strings.Contains(msg, "Stopped") ||
		strings.Contains(msg, "Killed") || strings.Contains(msg, "Deleted"):
		phase = engine.PhaseRemove
	}
	service := ""
	if f := strings.Fields(msg); len(f) >= 2 && f[0] == "Container" {
		service = strings.TrimRight(f[1], "-0123456789")
	}
	ev.emit(phase, service, msg)
}
