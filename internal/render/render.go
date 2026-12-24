// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package render translates a compose project into Kubernetes objects.
//
// It is pure: no cluster, no docker, no filesystem except through the
// callbacks in Options. Everything a target does differently (where named
// volumes live, whether bind mounts can work, what an image is called) comes in
// through Options, so the same rendering serves a local kind cluster and a
// remote one.
//
// The mapping, in short:
//
//   - each replica of a service is one Pod, named <service>-<n>. Pods rather
//     than Deployments because compose's restart policies ("no", on-failure,
//     always) and one-shot services that exit only map faithfully onto a pod's
//     own restartPolicy;
//   - each service gets a headless Service with its own name, so services
//     resolve each other by name exactly as on a compose network. Network
//     aliases and links get headless Services of their own;
//   - published ports get a NodePort Service, <service>-published, which the
//     target exposes on the host;
//   - configs and secrets become ConfigMaps and Secrets mounted at the compose
//     target path.
package render

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/blairham/kind-compose/internal/compose"
)

// Labels and annotations kind-compose puts on everything it creates.
const (
	LabelManaged    = "app.kubernetes.io/managed-by"
	ManagedBy       = "kind-compose"
	LabelProject    = "kind-compose/project"
	LabelService    = "kind-compose/service"
	LabelReplica    = "kind-compose/replica"
	LabelOneOff     = "kind-compose/oneoff"
	LabelVolume     = "kind-compose/volume"
	AnnotationHash  = "kind-compose/config-hash"
	AnnotationImage = "kind-compose/image"
)

// Condition values of depends_on.
const (
	ServiceStarted               = "service_started"
	ServiceHealthy               = "service_healthy"
	ServiceCompletedSuccessfully = "service_completed_successfully"
)

// modeHost is network_mode, pid and ipc's "share the host's".
const modeHost = "host"

// PathKind is what a host path is.
type PathKind int

// Path kinds.
const (
	PathMissing PathKind = iota
	PathDir
	PathFile
)

// Options carry everything that depends on the target.
type Options struct {
	// NamedVolume returns the volume source for a named volume when
	// ClaimVolumes is off.
	NamedVolume      func(name string) corev1.VolumeSource
	PathKind         func(path string) PathKind
	ReadFile         func(path string) ([]byte, error)
	ImageRef         func(image string, built bool) string
	ImageHealthcheck func(image string) *types.HealthCheckConfig
	Namespace        string
	HostGateway      string
	// ClaimSize and StorageClass size the PersistentVolumeClaims made when
	// ClaimVolumes is set ("" storage class: the cluster's default).
	ClaimSize    string
	StorageClass string
	BindMounts   bool
	// ClaimVolumes makes each named volume a PersistentVolumeClaim, for a
	// cluster whose nodes kind-compose does not control.
	ClaimVolumes bool
	// NoNodePorts leaves out the NodePort Service for published ports, for a
	// target that forwards to the pods directly.
	NoNodePorts bool
	// LoadBalancer, when set, publishes every service's ports through one
	// Service of type LoadBalancer (see LoadBalancer); NoNodePorts should be
	// set with it.
	LoadBalancer *LoadBalancer
	// Controllers runs long-running services (restart: always or
	// unless-stopped) under a StatefulSet, so a pod lost with its node is
	// created again: for a cluster whose nodes come and go.
	Controllers bool
	// BuiltNodeSelector is added to pods of built images: on a cluster of
	// mixed architectures, it keeps them on nodes that can run what was
	// built.
	BuiltNodeSelector map[string]string
}

// PublishedPort is one compose `ports:` entry that is published on the host.
type PublishedPort struct {
	Service   string
	Protocol  string
	HostIP    string
	Published string
	Target    uint32
}

// Service is the rendered form of one compose service.
type Service struct {
	Build     *types.BuildConfig
	DependsOn map[string]string
	Name      string
	DNSName   string
	Image     string
	Source    string
	Pods      []*corev1.Pod
	Published []PublishedPort
	// Controller, when set, runs the service's pods (Options.Controllers):
	// up applies it and deletes the pods that changed, instead of creating
	// Pods itself. Pods still lists the pods it is expected to run.
	Controller *appsv1.StatefulSet
	// DaemonSet, when set, runs a deploy.mode: global service, one pod per
	// node (Options.Controllers). Pods is then empty: the controller names
	// the pods and the nodes decide how many, so the engine finds them by
	// label (LabelGlobal) and numbers them by node. Template is the pod
	// each node gets, config hash included, and Replicas is 0.
	DaemonSet *appsv1.DaemonSet
	Template  *corev1.Pod
	// Fills are the named volumes Docker would fill from Image while they
	// are empty (Fill).
	Fills       []Fill
	Replicas    int
	Healthcheck bool
}

// Pod is a pod of the service as rendered, for what every replica shares
// (its containers and ports): the DaemonSet's template for a global
// service, the first replica otherwise, nil for a service with none.
func (s *Service) Pod() *corev1.Pod {
	if s.Template != nil {
		return s.Template
	}
	if len(s.Pods) > 0 {
		return s.Pods[0]
	}
	return nil
}

// Output is a rendered project.
type Output struct {
	// Services in dependency order: every service comes after the ones it
	// depends on.
	Services []*Service
	// Objects are the Services, ConfigMaps and Secrets the pods rely on.
	// They are applied before any pod.
	Objects []Object
	// Manifests are kind-compose.yml's manifests: objects, in the project's
	// namespace with its labels. Render leaves them empty (it reads only the
	// compose project); the engine fills them, and up applies them after
	// Objects and before any pod.
	Manifests []*unstructured.Unstructured
	// Binds are the host paths bind-mounted by any service.
	Binds []string
	// NamedVolumes are the resolved names of the named volumes in use.
	NamedVolumes []string
	// Warnings describe compose features that were ignored.
	Warnings []string
}

// Object is anything rendered besides pods.
type Object interface {
	metav1.Object
	runtime.Object
}

// Render translates the whole project.
func Render(p *types.Project, o Options) (*Output, error) {
	r := &renderer{p: p, o: o, out: &Output{}, objects: map[string]bool{}}
	return r.render()
}

type renderer struct {
	p       *types.Project
	o       Options
	out     *Output
	objects map[string]bool // kind/name already emitted
	// objectHash holds a content hash of each ConfigMap/Secret, so a pod's
	// config hash changes when the content it mounts does.
	objectHash map[string]string
	binds      map[string]bool
	volumes    map[string]bool
	objs       []Object
	// lbPorts collects every service's load-balanced ports.
	lbPorts []lbPort
	// colocated: the services each service must share a node with, on a
	// target whose volumes are claims (colocations).
	colocated map[string][]string
}

func (r *renderer) warnf(service, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if service != "" {
		msg = "service " + service + ": " + msg
	}
	r.out.Warnings = append(r.out.Warnings, msg)
}

func (r *renderer) render() (*Output, error) {
	r.objectHash = map[string]string{}
	r.binds = map[string]bool{}
	r.volumes = map[string]bool{}

	order, err := Order(r.p)
	if err != nil {
		return nil, err
	}
	names := map[string]string{} // dns name -> compose name
	for _, name := range order {
		dns := compose.DNSName(name)
		if other, ok := names[dns]; ok {
			return nil, fmt.Errorf("services %q and %q both become %q in Kubernetes; rename one", other, name, dns)
		}
		names[dns] = name
		if dns != name {
			r.warnf(name, "resolves as %q inside the cluster (Kubernetes names are lowercase letters, digits and '-')", dns)
		}
	}
	if r.o.ClaimVolumes {
		r.colocated = colocations(r.p, order)
	}
	for _, name := range order {
		s := r.p.Services[name]
		svc, err := r.service(&s)
		if err != nil {
			return nil, fmt.Errorf("service %s: %w", name, err)
		}
		r.out.Services = append(r.out.Services, svc)
	}
	r.aliases(names)
	if err := r.loadBalancer(r.lbPorts); err != nil {
		return nil, err
	}
	r.out.Objects = append(r.out.Objects, r.objs...)
	for b := range r.binds {
		r.out.Binds = append(r.out.Binds, b)
	}
	sort.Strings(r.out.Binds)
	for v := range r.volumes {
		r.out.NamedVolumes = append(r.out.NamedVolumes, v)
	}
	sort.Strings(r.out.NamedVolumes)
	return r.out, nil
}

// Order returns the service names so that each comes after its dependencies,
// alphabetical among equals so the output is stable.
func Order(p *types.Project) ([]string, error) {
	names := p.ServiceNames()
	sort.Strings(names)
	state := map[string]int{} // 0 unseen, 1 visiting, 2 done
	out := make([]string, 0, len(names))
	var visit func(n string, chain []string) error
	visit = func(n string, chain []string) error {
		switch state[n] {
		case 1:
			return fmt.Errorf("dependency cycle: %s", strings.Join(append(chain, n), " -> "))
		case 2:
			return nil
		}
		state[n] = 1
		s := p.Services[n]
		deps := make([]string, 0, len(s.DependsOn))
		for d := range s.DependsOn {
			deps = append(deps, d)
		}
		sort.Strings(deps)
		for _, d := range deps {
			if _, ok := p.Services[d]; !ok {
				if s.DependsOn[d].Required {
					return fmt.Errorf("service %s depends on undefined service %s", n, d)
				}
				continue
			}
			if err := visit(d, append(chain, n)); err != nil {
				return err
			}
		}
		state[n] = 2
		out = append(out, n)
		return nil
	}
	for _, n := range names {
		if err := visit(n, nil); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Replicas is the number of containers compose would run for s.
func Replicas(s *types.ServiceConfig) int {
	if s.Scale != nil {
		return *s.Scale
	}
	if s.Deploy != nil && s.Deploy.Replicas != nil {
		return *s.Deploy.Replicas
	}
	return 1
}

// ImageName is the image compose uses for s: its `image:`, or for a service
// that only has `build:`, <project>-<service>.
func ImageName(p *types.Project, s *types.ServiceConfig) string {
	if s.Image != "" {
		return s.Image
	}
	return p.Name + "-" + s.Name
}

func (r *renderer) service(s *types.ServiceConfig) (*Service, error) {
	dns := compose.DNSName(s.Name)
	source := ImageName(r.p, s)
	image := source
	if r.o.ImageRef != nil {
		image = r.o.ImageRef(source, s.Build != nil)
	}
	svc := &Service{
		Name:      s.Name,
		DNSName:   dns,
		Image:     image,
		Source:    source,
		Build:     s.Build,
		Replicas:  Replicas(s),
		DependsOn: map[string]string{},
		Fills:     fills(r.p, s),
	}
	for d, dep := range s.DependsOn {
		if _, ok := r.p.Services[d]; !ok {
			continue
		}
		cond := dep.Condition
		if cond == "" {
			cond = ServiceStarted
		}
		svc.DependsOn[d] = cond
	}
	global := r.global(s)
	if global && s.ContainerName != "" {
		return nil, fmt.Errorf(
			"container_name %q cannot be used with deploy.mode: global (one container per node)",
			s.ContainerName,
		)
	}
	if s.ContainerName != "" && svc.Replicas > 1 {
		return nil, fmt.Errorf("container_name %q cannot be used with %d replicas", s.ContainerName, svc.Replicas)
	}

	spec, hashParts, err := r.podSpec(s, image)
	if err != nil {
		return nil, err
	}
	if global {
		// A DaemonSet's pods always restart (the API refuses any other
		// policy), as a swarm global service's do by default.
		spec.RestartPolicy = corev1.RestartPolicyAlways
	}
	if r.o.LoadBalancer != nil && len(s.Ports) > 0 {
		ports, perr := lbPorts(s)
		if perr != nil {
			return nil, perr
		}
		nameContainerPorts(&spec.Containers[0], ports)
		r.lbPorts = append(r.lbPorts, ports...)
	}
	svc.Healthcheck = spec.Containers[0].ReadinessProbe != nil

	// The config hash covers the spec and the content of everything it
	// mounts, so changing a config file recreates the pods that read it.
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write(raw)
	for _, p := range hashParts {
		h.Write([]byte(p))
	}
	hash := hex.EncodeToString(h.Sum(nil))[:16]

	if global {
		// One pod per node: the controller names them, so Pods stays empty
		// and Template is the pod each node gets.
		tmpl := r.pod(s, dns, 0, spec, hash)
		delete(tmpl.Labels, LabelReplica)
		tmpl.Labels[LabelGlobal] = labelTrue
		svc.Replicas = 0
		svc.Template = tmpl
		svc.DaemonSet = r.daemonSet(s, dns, tmpl)
		r.headless(dns, s.Name, servicePorts(s))
		svc.Published = r.published(s, dns)
		return svc, nil
	}
	for i := 1; i <= svc.Replicas; i++ {
		name := fmt.Sprintf("%s-%d", dns, i)
		if s.ContainerName != "" {
			name = compose.DNSName(s.ContainerName)
		}
		svc.Pods = append(svc.Pods, r.pod(s, name, i, spec, hash))
	}
	if r.controlled(s) && len(svc.Pods) > 0 {
		svc.Controller = r.statefulSet(s, dns, svc.Pods[0], svc.Replicas)
	}

	r.headless(dns, s.Name, servicePorts(s))
	svc.Published = r.published(s, dns)
	return svc, nil
}

// Labels selecting the pods of a service.
func (r *renderer) selector(service string) map[string]string {
	return Selector(r.p.Name, service)
}

// Selector is the labels every pod of a project's service carries, one-off
// containers (run) included.
func Selector(project, service string) map[string]string {
	return map[string]string{
		LabelProject: compose.DNSName(project),
		LabelService: compose.DNSName(service),
	}
}

func (r *renderer) meta(name string, labels map[string]string) metav1.ObjectMeta {
	l := map[string]string{
		LabelManaged: ManagedBy,
		LabelProject: compose.DNSName(r.p.Name),
	}
	for k, v := range labels {
		l[k] = v
	}
	return metav1.ObjectMeta{Name: name, Namespace: r.o.Namespace, Labels: l}
}

func (r *renderer) pod(s *types.ServiceConfig, name string, replica int, spec corev1.PodSpec, hash string) *corev1.Pod {
	meta := r.meta(name, r.selector(s.Name))
	meta.Labels[LabelReplica] = strconv.Itoa(replica)
	if r.o.LoadBalancer != nil && len(s.Ports) > 0 {
		meta.Labels[LabelPublished] = labelTrue
	}
	meta.Annotations = map[string]string{AnnotationHash: hash}
	for k, v := range s.Labels {
		if len(validation.IsQualifiedName(k)) == 0 {
			meta.Annotations[k] = v
		}
	}
	for k, v := range s.Annotations {
		if len(validation.IsQualifiedName(k)) == 0 {
			meta.Annotations[k] = v
		}
	}
	spec = *spec.DeepCopy()
	if spec.Hostname == "" {
		spec.Hostname = name
	}
	return &corev1.Pod{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
		ObjectMeta: meta,
		Spec:       spec,
	}
}

// OneOff renders a pod for `run`: the service's spec, with a fresh name, the
// one-off label and the given overrides.
func OneOff(
	p *types.Project,
	o Options,
	service, name string,
	command []string,
	env map[string]string,
	tty, stdin bool,
) (*corev1.Pod, error) {
	s, ok := p.Services[service]
	if !ok {
		return nil, fmt.Errorf("no such service: %s", service)
	}
	r := &renderer{
		p:          p,
		o:          o,
		out:        &Output{},
		objects:    map[string]bool{},
		objectHash: map[string]string{},
		binds:      map[string]bool{},
		volumes:    map[string]bool{},
	}
	image := ImageName(p, &s)
	if o.ImageRef != nil {
		image = o.ImageRef(image, s.Build != nil)
	}
	spec, _, err := r.podSpec(&s, image)
	if err != nil {
		return nil, err
	}
	c := &spec.Containers[0]
	if len(command) > 0 {
		c.Args = command
	}
	for k, v := range env {
		c.Env = append(c.Env, corev1.EnvVar{Name: k, Value: v})
	}
	c.TTY, c.Stdin, c.StdinOnce = tty, stdin, stdin
	c.ReadinessProbe = nil
	spec.RestartPolicy = corev1.RestartPolicyNever
	pod := r.pod(&s, name, 0, spec, "")
	pod.Labels[LabelOneOff] = labelTrue
	delete(pod.Labels, LabelReplica)
	delete(pod.Labels, LabelPublished) // a one-off never takes load-balanced traffic
	return pod, nil
}

func (r *renderer) podSpec(s *types.ServiceConfig, image string) (corev1.PodSpec, []string, error) {
	var hashParts []string
	enableLinks := false
	grace := int64(10) // docker's default stop timeout, not Kubernetes' 30s
	if s.StopGracePeriod != nil {
		grace = int64(time.Duration(*s.StopGracePeriod).Seconds())
	}
	spec := corev1.PodSpec{
		RestartPolicy: restartPolicy(s),
		// kubelet would otherwise inject <SVC>_PORT=tcp://... for every
		// Service, which collides with real configuration (a service named
		// redis clobbers an app's REDIS_PORT). Compose injects none.
		EnableServiceLinks:            &enableLinks,
		TerminationGracePeriodSeconds: &grace,
		Hostname:                      hostname(s.Hostname),
	}

	c := corev1.Container{
		Name:            compose.DNSName(s.Name),
		Image:           image,
		ImagePullPolicy: pullPolicy(s.PullPolicy),
		Command:         s.Entrypoint,
		Args:            s.Command,
		WorkingDir:      s.WorkingDir,
		TTY:             s.Tty,
		Stdin:           s.StdinOpen,
		Env:             env(s.Environment),
		Ports:           containerPorts(s),
	}

	r.security(s, &spec, &c)
	resources(s, &c)
	r.gpus(s, &c)
	if err := r.volumesFor(s, &spec, &c, &hashParts); err != nil {
		return spec, nil, err
	}
	r.network(s, &spec)

	hc := s.HealthCheck
	if hc == nil && r.o.ImageHealthcheck != nil {
		hc = r.o.ImageHealthcheck(s.Image)
	}
	c.ReadinessProbe = probe(hc)
	if len(s.PostStart) > 0 || len(s.PreStop) > 0 {
		c.Lifecycle = &corev1.Lifecycle{}
		if len(s.PostStart) > 0 {
			c.Lifecycle.PostStart = &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: s.PostStart[0].Command}}
		}
		if len(s.PreStop) > 0 {
			c.Lifecycle.PreStop = &corev1.LifecycleHandler{Exec: &corev1.ExecAction{Command: s.PreStop[0].Command}}
		}
		if len(s.PostStart) > 1 || len(s.PreStop) > 1 {
			r.warnf(s.Name, "only the first post_start and pre_stop hook runs")
		}
	}

	r.unsupported(s)
	spec.Containers = []corev1.Container{c}
	r.colocate(s, &spec)
	if err := r.schedule(s, &spec, &hashParts); err != nil {
		return spec, nil, err
	}
	return spec, hashParts, nil
}

func hostname(h string) string {
	if h == "" {
		return ""
	}
	return compose.DNSName(h)
}

func restartPolicy(s *types.ServiceConfig) corev1.RestartPolicy {
	r := s.Restart
	if r == "" && s.Deploy != nil && s.Deploy.RestartPolicy != nil {
		switch s.Deploy.RestartPolicy.Condition {
		case "any":
			r = "always"
		case "on-failure":
			r = "on-failure"
		}
	}
	switch {
	case r == "always" || r == "unless-stopped":
		return corev1.RestartPolicyAlways
	case strings.HasPrefix(r, "on-failure"):
		return corev1.RestartPolicyOnFailure
	default: // compose's default is "no"
		return corev1.RestartPolicyNever
	}
}

// pullPolicy maps compose's pull_policy. Compose's default is "missing": use
// what is there, pull only when absent. That is IfNotPresent for every tag,
// including :latest, where Kubernetes would otherwise default to Always and
// fail for an image that exists only locally.
func pullPolicy(p string) corev1.PullPolicy {
	switch p {
	case types.PullPolicyAlways:
		return corev1.PullAlways
	case types.PullPolicyNever:
		return corev1.PullNever
	default:
		return corev1.PullIfNotPresent
	}
}

func env(m types.MappingWithEquals) []corev1.EnvVar {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if v != nil { // an unset variable is absent in compose too
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]corev1.EnvVar, 0, len(keys))
	for _, k := range keys {
		out = append(out, corev1.EnvVar{Name: k, Value: *m[k]})
	}
	return out
}

type portKey struct {
	proto corev1.Protocol
	port  int32
}

func protocol(p string) corev1.Protocol {
	switch strings.ToLower(p) {
	case "udp":
		return corev1.ProtocolUDP
	case "sctp":
		return corev1.ProtocolSCTP
	default:
		return corev1.ProtocolTCP
	}
}

// servicePorts are every port the service listens on: ports' targets and
// expose, deduplicated and sorted.
func servicePorts(s *types.ServiceConfig) []portKey {
	seen := map[portKey]bool{}
	out := make([]portKey, 0, len(s.Ports)+len(s.Expose))
	add := func(k portKey) {
		if k.port > 0 && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, p := range s.Ports {
		add(portKey{port: int32(p.Target), proto: protocol(p.Protocol)})
	}
	for _, e := range s.Expose {
		spec, proto, _ := strings.Cut(e, "/")
		lo, hi, isRange := strings.Cut(spec, "-")
		start, err := strconv.Atoi(lo)
		if err != nil {
			continue
		}
		end := start
		if isRange {
			if end, err = strconv.Atoi(hi); err != nil || end-start > 100 {
				continue
			}
		}
		for p := start; p <= end; p++ {
			add(portKey{port: int32(p), proto: protocol(proto)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].port != out[j].port {
			return out[i].port < out[j].port
		}
		return out[i].proto < out[j].proto
	})
	return out
}

func containerPorts(s *types.ServiceConfig) []corev1.ContainerPort {
	ports := servicePorts(s)
	out := make([]corev1.ContainerPort, 0, len(ports))
	for _, k := range ports {
		out = append(out, corev1.ContainerPort{ContainerPort: k.port, Protocol: k.proto})
	}
	return out
}

func portName(k portKey) string {
	return fmt.Sprintf("%s-%d", strings.ToLower(string(k.proto)), k.port)
}

// headless emits a selector Service with no cluster IP: DNS for name then
// returns the pod IPs directly, which is what a compose network does.
// PublishNotReadyAddresses matches docker, where a container resolves as soon
// as it runs, healthy or not.
func (r *renderer) headless(name, service string, ports []portKey) {
	if r.objects["Service/"+name] {
		return
	}
	r.objects["Service/"+name] = true
	svc := &corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: kindService},
		ObjectMeta: r.meta(name, map[string]string{LabelService: compose.DNSName(service)}),
		Spec: corev1.ServiceSpec{
			ClusterIP:                corev1.ClusterIPNone,
			Selector:                 r.selector(service),
			PublishNotReadyAddresses: true,
		},
	}
	for _, k := range ports {
		svc.Spec.Ports = append(svc.Spec.Ports, corev1.ServicePort{
			Name: portName(k), Port: k.port, Protocol: k.proto, TargetPort: intstr.FromInt32(k.port),
		})
	}
	r.objs = append(r.objs, svc)
}

// PublishedServiceName is the NodePort Service carrying a service's published
// ports.
func PublishedServiceName(dns string) string {
	const suffix = "-published"
	if len(dns)+len(suffix) > 63 {
		dns = strings.TrimRight(dns[:63-len(suffix)], "-")
	}
	return dns + suffix
}

func (r *renderer) published(s *types.ServiceConfig, dns string) []PublishedPort {
	out := make([]PublishedPort, 0, len(s.Ports))
	seen := map[portKey]bool{}
	var ports []corev1.ServicePort
	for _, p := range s.Ports {
		// Every `ports:` entry is published, on a random host port when
		// none is given; ports that are only reachable inside the network
		// are `expose:`.
		proto := protocol(p.Protocol)
		out = append(out, PublishedPort{
			Service: s.Name, Target: p.Target, Protocol: strings.ToLower(string(proto)),
			HostIP: p.HostIP, Published: p.Published,
		})
		k := portKey{port: int32(p.Target), proto: proto}
		if !seen[k] {
			seen[k] = true
			ports = append(ports, corev1.ServicePort{
				Name: portName(k), Port: k.port, Protocol: proto, TargetPort: intstr.FromInt32(k.port),
			})
		}
	}
	if len(ports) == 0 || r.o.NoNodePorts {
		return out
	}
	name := PublishedServiceName(dns)
	r.objs = append(r.objs, &corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: kindService},
		ObjectMeta: r.meta(name, map[string]string{LabelService: dns}),
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeNodePort,
			Selector: r.selector(s.Name),
			Ports:    ports,
		},
	})
	return out
}

// aliases emits a headless Service for each network alias and link alias,
// pointing at the aliased service's pods.
func (r *renderer) aliases(names map[string]string) {
	for _, name := range sortedKeys(r.p.Services) {
		s := r.p.Services[name]
		var aliases []string
		for _, n := range sortedKeys(s.Networks) {
			if cfg := s.Networks[n]; cfg != nil {
				aliases = append(aliases, cfg.Aliases...)
			}
		}
		for _, l := range s.Links {
			if target, alias, ok := strings.Cut(l, ":"); ok {
				if t, exists := r.p.Services[target]; exists {
					r.alias(names, t.Name, alias)
				}
			}
		}
		for _, a := range aliases {
			r.alias(names, name, a)
		}
	}
}

func (r *renderer) alias(names map[string]string, service, alias string) {
	dns := compose.DNSName(alias)
	if other, ok := names[dns]; ok {
		if other != service {
			r.warnf(service, "alias %q is already the name of service %s; ignoring it", alias, other)
		}
		return
	}
	s := r.p.Services[service]
	r.headless(dns, service, servicePorts(&s))
}

func (r *renderer) security(s *types.ServiceConfig, spec *corev1.PodSpec, c *corev1.Container) {
	if sc := r.containerSecurity(s); sc != nil {
		c.SecurityContext = sc
	}
	if psc := r.podSecurity(s); psc != nil {
		spec.SecurityContext = psc
	}
}

// containerSecurity maps privileged, read_only, cap_add/cap_drop and a
// numeric user; nil when the service sets none of them.
func (r *renderer) containerSecurity(s *types.ServiceConfig) *corev1.SecurityContext {
	sc := &corev1.SecurityContext{}
	used := false
	if s.Privileged {
		sc.Privileged = &s.Privileged
		used = true
	}
	if s.ReadOnly {
		sc.ReadOnlyRootFilesystem = &s.ReadOnly
		used = true
	}
	if len(s.CapAdd) > 0 || len(s.CapDrop) > 0 {
		sc.Capabilities = &corev1.Capabilities{Add: caps(s.CapAdd), Drop: caps(s.CapDrop)}
		used = true
	}
	if s.User != "" && r.runAs(s, sc) {
		used = true
	}
	if !used {
		return nil
	}
	return sc
}

// runAs sets the uid (and gid) from a numeric user: "uid[:gid]". A user
// name cannot be resolved outside the image, so it is reported and the
// image's own user is kept.
func (r *renderer) runAs(s *types.ServiceConfig, sc *corev1.SecurityContext) bool {
	user, group, hasGroup := strings.Cut(s.User, ":")
	uid, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		r.warnf(s.Name, "user %q is a name; Kubernetes needs a numeric uid, so the image's user is used", s.User)
		return false
	}
	sc.RunAsUser = &uid
	if gid, gerr := strconv.ParseInt(group, 10, 64); hasGroup && gerr == nil {
		sc.RunAsGroup = &gid
	}
	return true
}

// podSecurity maps sysctls and numeric group_add; nil when there are none.
func (r *renderer) podSecurity(s *types.ServiceConfig) *corev1.PodSecurityContext {
	psc := &corev1.PodSecurityContext{}
	for _, k := range sortedKeys(s.Sysctls) {
		psc.Sysctls = append(psc.Sysctls, corev1.Sysctl{Name: k, Value: s.Sysctls[k]})
	}
	for _, g := range s.GroupAdd {
		gid, err := strconv.ParseInt(g, 10, 64)
		if err != nil {
			r.warnf(s.Name, "group_add %q is a name; only numeric groups are supported", g)
			continue
		}
		psc.SupplementalGroups = append(psc.SupplementalGroups, gid)
	}
	if len(psc.Sysctls) == 0 && len(psc.SupplementalGroups) == 0 {
		return nil
	}
	return psc
}

func caps(in []string) []corev1.Capability {
	out := make([]corev1.Capability, 0, len(in))
	for _, c := range in {
		out = append(out, corev1.Capability(strings.TrimPrefix(strings.ToUpper(c), "CAP_")))
	}
	return out
}

func resources(s *types.ServiceConfig, c *corev1.Container) {
	var lim, res *types.Resource
	if s.Deploy != nil {
		lim, res = s.Deploy.Resources.Limits, s.Deploy.Resources.Reservations
	}
	if l := resourceList(float64(s.CPUS), int64(s.MemLimit), lim); len(l) > 0 {
		c.Resources.Limits = l
	}
	if r := resourceList(0, int64(s.MemReservation), res); len(r) > 0 {
		c.Resources.Requests = r
	}
}

// resourceList builds a limit or request from deploy.resources, falling back
// to the legacy cpus / mem_limit / mem_reservation keys.
func resourceList(cpu float64, mem int64, d *types.Resource) corev1.ResourceList {
	if d != nil && d.NanoCPUs > 0 {
		cpu = float64(d.NanoCPUs)
	}
	if d != nil && d.MemoryBytes > 0 {
		mem = int64(d.MemoryBytes)
	}
	l := corev1.ResourceList{}
	if cpu > 0 {
		l[corev1.ResourceCPU] = *resource.NewMilliQuantity(int64(cpu*1000), resource.DecimalSI)
	}
	if mem > 0 {
		l[corev1.ResourceMemory] = *resource.NewQuantity(mem, resource.BinarySI)
	}
	return l
}

func (r *renderer) network(s *types.ServiceConfig, spec *corev1.PodSpec) {
	r.namespaces(s, spec)
	spec.DNSConfig = dnsConfig(s)
	spec.HostAliases = r.hostAliases(s)
}

// namespaces maps network_mode, pid and ipc.
func (r *renderer) namespaces(s *types.ServiceConfig, spec *corev1.PodSpec) {
	switch {
	case s.NetworkMode == modeHost:
		spec.HostNetwork = true
		spec.DNSPolicy = corev1.DNSClusterFirstWithHostNet
	case s.NetworkMode == "none":
		r.warnf(s.Name, "network_mode none is not supported; the pod gets the cluster network")
	case strings.HasPrefix(s.NetworkMode, "service:"), strings.HasPrefix(s.NetworkMode, "container:"):
		r.warnf(s.Name, "network_mode %q is not supported; the pod gets its own network", s.NetworkMode)
	}
	spec.HostPID = s.Pid == modeHost
	spec.HostIPC = s.Ipc == modeHost
}

// dnsConfig adds custom DNS to the cluster's rather than substituting it:
// compose keeps resolving service names when dns: is set, and so must we.
func dnsConfig(s *types.ServiceConfig) *corev1.PodDNSConfig {
	if len(s.DNS) == 0 && len(s.DNSSearch) == 0 && len(s.DNSOpts) == 0 {
		return nil
	}
	dc := &corev1.PodDNSConfig{Nameservers: s.DNS, Searches: s.DNSSearch}
	for _, o := range s.DNSOpts {
		name, value, hasValue := strings.Cut(o, ":")
		opt := corev1.PodDNSConfigOption{Name: name}
		if hasValue {
			opt.Value = &value
		}
		dc.Options = append(dc.Options, opt)
	}
	return dc
}

// hostAliases maps extra_hosts, grouped by address; host-gateway is the
// target's address for this machine, when it has one.
func (r *renderer) hostAliases(s *types.ServiceConfig) []corev1.HostAlias {
	byIP := map[string][]string{}
	for _, host := range sortedKeys(s.ExtraHosts) {
		for _, ip := range s.ExtraHosts[host] {
			if ip == "host-gateway" {
				ip = r.o.HostGateway
			}
			if ip == "" {
				r.warnf(s.Name, "extra_hosts %s:host-gateway is not supported on this target", host)
				continue
			}
			byIP[ip] = append(byIP[ip], host)
		}
	}
	aliases := make([]corev1.HostAlias, 0, len(byIP))
	for _, ip := range sortedKeys(byIP) {
		aliases = append(aliases, corev1.HostAlias{IP: ip, Hostnames: byIP[ip]})
	}
	if len(aliases) == 0 {
		return nil
	}
	return aliases
}

// probe maps a compose healthcheck to a readiness probe. Readiness, not
// liveness: docker marks an unhealthy container unhealthy but never restarts
// it for that.
func probe(hc *types.HealthCheckConfig) *corev1.Probe {
	if hc == nil || hc.Disable || len(hc.Test) == 0 {
		return nil
	}
	var cmd []string
	switch hc.Test[0] {
	case "NONE":
		return nil
	case "CMD":
		cmd = hc.Test[1:]
	case "CMD-SHELL":
		cmd = []string{"/bin/sh", "-c", strings.Join(hc.Test[1:], " ")}
	default:
		cmd = []string{"/bin/sh", "-c", strings.Join(hc.Test, " ")}
	}
	seconds := func(d *types.Duration, def time.Duration) int32 {
		v := def
		if d != nil && *d > 0 {
			v = time.Duration(*d)
		}
		s := int32(v / time.Second)
		if s < 1 {
			s = 1
		}
		return s
	}
	retries := int32(3)
	if hc.Retries != nil {
		retries = int32(*hc.Retries)
	}
	p := &corev1.Probe{
		ProbeHandler:     corev1.ProbeHandler{Exec: &corev1.ExecAction{Command: cmd}},
		PeriodSeconds:    seconds(hc.Interval, 30*time.Second),
		TimeoutSeconds:   seconds(hc.Timeout, 30*time.Second),
		FailureThreshold: retries,
		SuccessThreshold: 1,
	}
	// During start_period docker probes every start_interval; the closest
	// equivalent is probing at that rate from the start.
	if hc.StartPeriod != nil && *hc.StartPeriod > 0 {
		p.PeriodSeconds = seconds(hc.StartInterval, 5*time.Second)
	}
	return p
}

func (r *renderer) unsupported(s *types.ServiceConfig) {
	check := func(set bool, field string) {
		if set {
			r.warnf(s.Name, "%s is not supported on Kubernetes and is ignored", field)
		}
	}
	check(len(s.Ulimits) > 0, "ulimits")
	check(len(s.Devices) > 0, "devices")
	check(len(s.SecurityOpt) > 0, "security_opt")
	check(len(s.VolumesFrom) > 0, "volumes_from")
	check(s.StopSignal != "", "stop_signal")
	check(s.MacAddress != "", "mac_address")
	check(len(s.ExternalLinks) > 0, "external_links")
	r.deployMode(s)
	for _, n := range sortedKeys(s.Networks) {
		if cfg := s.Networks[n]; cfg != nil {
			check(cfg.Ipv4Address != "" || cfg.Ipv6Address != "", "a fixed ipv4_address/ipv6_address")
		}
	}
}

// deployMode reports a deploy.mode kind-compose does not honor. `global`,
// compose's "one per node", is a DaemonSet on a target whose nodes come and
// go (global); elsewhere (a kind cluster, one node) the service is rendered
// as `replicated`, Replicas pods, and that is reported rather than done
// without a word. compose rejects replicas alongside global, but its loader
// accepts the pair, so that is reported too.
func (r *renderer) deployMode(s *types.ServiceConfig) {
	if s.Deploy == nil {
		return
	}
	switch mode := s.Deploy.Mode; mode {
	case "", "replicated":
	case "global":
		if r.global(s) {
			if s.Deploy.Replicas != nil || s.Scale != nil {
				r.warnf(s.Name, "deploy.replicas cannot be used with deploy.mode: global; "+
					"compose refuses the pair, kind-compose runs one pod per node and ignores the replicas")
			}
			if restartPolicy(s) != corev1.RestartPolicyAlways && (s.Restart != "" || s.Deploy.RestartPolicy != nil) {
				r.warnf(s.Name, "deploy.mode: global runs as a DaemonSet, whose pods always restart; the restart policy is ignored")
			}
			for _, v := range s.Volumes {
				if r.o.ClaimVolumes && v.Type == types.VolumeTypeVolume && v.Source != "" {
					r.warnf(s.Name, "deploy.mode: global mounts volume %s, a ReadWriteOnce claim: "+
						"pods on a second node will not start while another node holds it", v.Source)
				}
			}
			return
		}
		n := Replicas(s)
		r.warnf(s.Name, "deploy.mode: global (one container per node) is not supported and is ignored; "+
			"the service runs as %d %s", n, plural(n, "pod", "pods"))
		if s.Deploy.Replicas != nil {
			r.warnf(s.Name, "deploy.replicas cannot be used with deploy.mode: global; "+
				"compose refuses the pair, kind-compose renders the replicas")
		}
	default:
		r.warnf(s.Name, "deploy.mode: %s is not supported and is ignored", mode)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// cleanTarget makes a container path absolute.
func cleanTarget(base, target string) string {
	if path.IsAbs(target) {
		return path.Clean(target)
	}
	return path.Join(base, target)
}
