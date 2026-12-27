// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/forward"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
)

// archLabel is the well-known node label naming its CPU architecture.
const archLabel = "kubernetes.io/arch"

// Remote is an existing cluster reached through an explicit kube context —
// EKS, GKE, a colleague's kind, anything kubectl can reach. kind-compose
// never creates, stops or deletes it, and never uses the current context.
//
// What differs from kind: built images are pushed to a registry, for the
// nodes' architecture; named volumes are PersistentVolumeClaims; bind
// mounts cannot work; published ports are forwarded by a background
// process (package forward).
type Remote struct {
	// describe replaces "context <name>" in messages.
	describe     string
	project      string
	kubeContext  string
	kubeconfig   string
	namespace    string
	registry     string
	volumeSize   string
	storageClass string
	dir          string
	// lb, when set, publishes ports through a LoadBalancer Service.
	lb    *render.LoadBalancer
	arch  string // the nodes' architecture, once Platform has run
	mixed bool   // nodes of more than one architecture
}

// NewRemote returns the target for a context: entry.
func NewRemote(project string, t config.Target) (*Remote, error) {
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	ns := t.Namespace
	if ns == "" {
		ns = compose.DNSName(project)
	}
	size := t.VolumeSize
	if size == "" {
		size = config.DefaultVolumeSize
	}
	var lb *render.LoadBalancer
	if t.LoadBalanced() {
		name := t.Publish.Name
		if name == "" {
			name = compose.DNSName(project) + "-published"
		}
		lb = &render.LoadBalancer{Name: name, Class: t.Publish.LoadBalancerClass, Annotations: t.Publish.Annotations}
	}
	return &Remote{
		lb:           lb,
		project:      project,
		kubeContext:  t.Context,
		kubeconfig:   t.Kubeconfig,
		namespace:    ns,
		registry:     t.Registry,
		volumeSize:   size,
		storageClass: t.StorageClass,
		// Per context too: one project on two clusters keeps two
		// forwarders.
		dir: filepath.Join(base, compose.DNSName(project), "context-"+compose.DNSName(t.Context)),
	}, nil
}

// Describe implements Target.
func (r *Remote) Describe() string {
	if r.describe != "" {
		return r.describe
	}
	return "context " + r.kubeContext
}

// Namespace implements Target.
func (r *Remote) Namespace() string { return r.namespace }

// NamespaceHoldsVolumes implements Target: volumes are claims in it.
func (r *Remote) NamespaceHoldsVolumes() bool { return true }

// Up implements Target: the cluster must exist; it is only reached, so a
// dry run reaches it too.
func (r *Remote) Up(ctx context.Context, _ io.Writer, _ Requirements) (*Cluster, error) {
	return r.Connect(ctx)
}

// Connect implements Target.
func (r *Remote) Connect(ctx context.Context) (*Cluster, error) {
	cfg, err := forward.RestConfig(r.kubeconfig, r.kubeContext)
	if err != nil {
		return nil, err
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := cs.Discovery().ServerVersion(); err != nil {
		return nil, fmt.Errorf("reaching context %s: %w%s", r.kubeContext, err, credentialHint(err))
	}
	path := r.kubeconfig
	if path == "" {
		path = userKubeconfig()
	}
	return &Cluster{Config: cfg, Namespace: r.namespace, Kubeconfig: path, Context: r.kubeContext}, ctx.Err()
}

// credentialHint explains the usual cause when a kubeconfig's credential
// plugin (aws eks get-token, gke-gcloud-auth-plugin, ...) fails.
func credentialHint(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "getting credentials") || strings.Contains(msg, "exec"):
		return " (the context's credential plugin failed: for EKS, log in with `aws sso login` or set AWS_PROFILE)"
	case strings.Contains(msg, "Unauthorized") || strings.Contains(msg, "Forbidden"):
		return " (the context's credentials were refused)"
	default:
		return ""
	}
}

// Platform implements Target: the architecture of the cluster's nodes. A
// cluster of mixed nodes gets the most common one, and pods of built images
// are kept on nodes of that architecture (RenderOptions).
func (r *Remote) Platform(ctx context.Context) (string, error) {
	cfg, err := forward.RestConfig(r.kubeconfig, r.kubeContext)
	if err != nil {
		return "", err
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return "", err
	}
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("reading the nodes' architecture: %w", err)
	}
	counts := map[string]int{}
	for i := range nodes.Items {
		n := &nodes.Items[i]
		arch := n.Labels[archLabel]
		if arch == "" {
			arch = n.Status.NodeInfo.Architecture
		}
		if arch != "" {
			counts[arch]++
		}
	}
	r.arch, r.mixed = pickArch(counts)
	if r.arch == "" {
		return "", nil
	}
	return "linux/" + r.arch, nil
}

// pickArch is the most common architecture (ties: alphabetical), and
// whether the nodes disagree.
func pickArch(counts map[string]int) (arch string, mixed bool) {
	names := make([]string, 0, len(counts))
	for a := range counts {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, a := range names {
		if arch == "" || counts[a] > counts[arch] {
			arch = a
		}
	}
	return arch, len(names) > 1
}

// RenderOptions implements Target.
func (r *Remote) RenderOptions(o *render.Options) {
	o.BindMounts = false
	o.ClaimVolumes = true
	o.ClaimSize = r.volumeSize
	o.StorageClass = r.storageClass
	o.NoNodePorts = true
	o.LoadBalancer = r.lb
	// Nodes of a real cluster are replaced (upgrades, spot reclaims, scale
	// down); a bare pod is not rescheduled when its node goes.
	o.Controllers = true
	o.ImageRef = func(image string, built bool) string {
		if !built {
			return image
		}
		return r.builtRef(image)
	}
	if r.mixed && r.arch != "" {
		o.BuiltNodeSelector = map[string]string{archLabel: r.arch}
	}
}

// builtRef is where a built image is pushed and pulled from:
// <registry>/<name>:<content tag>. The tag is the image's own ID, so every
// rebuild is a new reference and nodes never run a stale image cached under
// a reused tag. A name that already names a registry host is kept as is.
func (r *Remote) builtRef(image string) string { return builtRef(r.registry, image) }

// builtRef is Remote.builtRef for any target that pushes to registry.
func builtRef(registry, image string) string {
	repo := image
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	switch {
	case hasRegistryHost(repo):
	case registry != "":
		repo = registry + "/" + repo
	default:
		return image // nowhere to push it: LoadImages says so
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tag := "latest"
	if id := strings.TrimPrefix(docker.ImageID(ctx, image), "sha256:"); len(id) >= 12 {
		tag = "kc-" + id[:12]
	}
	return repo + ":" + tag
}

func hasRegistryHost(repo string) bool {
	first, _, found := strings.Cut(repo, "/")
	return found && (strings.ContainsAny(first, ".:") || first == "localhost")
}

// LoadImages implements Target: built images are tagged and pushed; every
// other image the cluster pulls from where its name says.
func (r *Remote) LoadImages(ctx context.Context, w io.Writer, req LoadRequest) error {
	for _, im := range req.Images {
		if im.Built && (im.Ref == im.Source || !strings.Contains(im.Ref, "/")) {
			return fmt.Errorf(
				"%s builds %s, but target context %s names no registry to push it to: set registry: in kind-compose.yml",
				r.project,
				im.Source,
				r.kubeContext,
			)
		}
	}
	return pushBuilt(ctx, w, r.dir, req, nil)
}

// pushBuilt tags and pushes the request's built images to their Refs,
// skipping those dir's record says were pushed already: a Ref is a content
// tag, so what it names never changes once pushed. to, when set, is where
// a Ref is pushed from this machine, when that differs from the name the
// nodes pull (a provider's registry_push); the record keeps what was
// pushed, so a changed push address pushes again.
func pushBuilt(ctx context.Context, w io.Writer, dir string, req LoadRequest, to func(string) string) error {
	pushed := readPushed(dir)
	for _, im := range req.Images {
		if !im.Built {
			continue
		}
		ref := im.Ref
		if to != nil {
			ref = to(ref)
		}
		if pushed[ref] {
			continue
		}
		label := ref
		if ref != im.Ref {
			label = ref + " (pulled as " + im.Ref + ")"
		}
		if req.DryRun {
			output.Progress(w, "Pushing image %s", label)
			continue
		}
		if err := docker.Tag(ctx, im.Source, ref); err != nil {
			return err
		}
		output.Progress(w, "Pushing image %s", label)
		if err := docker.Push(ctx, w, ref); err != nil {
			return fmt.Errorf("pushing %s: %w%s", ref, err, pushHint(ref))
		}
		pushed[ref] = true
		if err := writePushed(dir, pushed); err != nil {
			return err
		}
	}
	return nil
}

// pushHint explains the usual causes of a failed push to ECR.
func pushHint(ref string) string {
	host, _, _ := strings.Cut(ref, "/")
	if !strings.Contains(host, ".dkr.ecr.") {
		return ""
	}
	region := ""
	if parts := strings.Split(host, "."); len(parts) >= 4 {
		region = parts[3]
	}
	return fmt.Sprintf(
		" (ECR: log docker in with `aws ecr get-login-password --region %s | docker login --username AWS --password-stdin %s`, and create the repository first: ECR does not create one on push)",
		region,
		host,
	)
}

func pushedPath(dir string) string { return filepath.Join(dir, "pushed.json") }

func readPushed(dir string) map[string]bool {
	m := map[string]bool{}
	b, err := os.ReadFile(pushedPath(dir)) //nolint:gosec // our own state folder
	if err != nil {
		return m
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]bool{}
	}
	return m
}

func writePushed(dir string, m map[string]bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(pushedPath(dir), b, 0o600)
}

// Publish implements Target: the background forwarder (package forward),
// replaced only when the set of ports changes.
func (r *Remote) Publish(ctx context.Context, ports []Port) error {
	if r.lb != nil {
		// The LoadBalancer Service is one of the project's objects, applied
		// with the rest; a forwarder from an earlier forward setup goes.
		return forward.Stop(ctx, r.dir)
	}
	spec := forward.Spec{Kubeconfig: r.kubeconfig, Context: r.kubeContext, Namespace: r.namespace}
	for _, p := range ports {
		if p.Protocol != "tcp" {
			output.Progress(
				os.Stderr,
				"WARN service %s: %d/%s is not published: port-forwarding carries TCP only",
				p.Service,
				p.Target,
				p.Protocol,
			)
			continue
		}
		spec.Ports = append(spec.Ports, forward.Port{
			Service:   p.Service,
			Target:    p.Target,
			HostIP:    p.HostIP,
			Published: p.Published,
			Selector: render.LabelProject + "=" + compose.DNSName(r.project) + "," +
				render.LabelService + "=" + compose.DNSName(p.Service) + ",!" + render.LabelOneOff,
		})
	}
	sort.Slice(spec.Ports, func(i, j int) bool {
		if spec.Ports[i].Service != spec.Ports[j].Service {
			return spec.Ports[i].Service < spec.Ports[j].Service
		}
		return spec.Ports[i].Target < spec.Ports[j].Target
	})
	return forward.Start(ctx, r.dir, spec)
}

// Bindings implements Target.
func (r *Remote) Bindings(ctx context.Context) ([]Binding, error) {
	if r.lb != nil {
		return r.lbBindings(ctx)
	}
	rec, ok := forward.Running(ctx, r.dir)
	if !ok {
		return nil, nil
	}
	out := make([]Binding, 0, len(rec.Bindings))
	for _, b := range rec.Bindings {
		out = append(
			out,
			Binding{Service: b.Service, Target: b.Target, Protocol: "tcp", HostIP: b.HostIP, HostPort: b.HostPort},
		)
	}
	return out, nil
}

// Down implements Target: stop forwarding. The cluster is never touched;
// the engine deletes the project's objects (and, with Volumes, its claims).
func (r *Remote) Down(ctx context.Context, w io.Writer, req DownRequest) error {
	if req.DryRun {
		if _, ok := forward.Running(ctx, r.dir); ok {
			output.Progress(w, "Stopping port forwarding for %s", r.Describe())
		}
		return nil
	}
	if err := forward.Stop(ctx, r.dir); err != nil {
		return err
	}
	if req.Volumes {
		if err := os.RemoveAll(r.dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// lbBindings reads the published ports back from the LoadBalancer Service:
// its address once the controller has provisioned one, and which service
// each port belongs to from the Service's own annotation.
func (r *Remote) lbBindings(ctx context.Context) ([]Binding, error) {
	cfg, err := forward.RestConfig(r.kubeconfig, r.kubeContext)
	if err != nil {
		return nil, err
	}
	return lbBindings(ctx, cfg, r.namespace, r.lb.Name)
}

// lbBindings reads the bindings of the LoadBalancer Service name in ns.
func lbBindings(ctx context.Context, cfg *rest.Config, ns, name string) ([]Binding, error) {
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	svc, err := cs.CoreV1().Services(ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	host := "<pending>"
	if ing := svc.Status.LoadBalancer.Ingress; len(ing) > 0 {
		host = ing[0].Hostname
		if host == "" {
			host = ing[0].IP
		}
	}
	owners := render.ParsePortsAnnotation(svc.Annotations[render.AnnotationPorts])
	out := make([]Binding, 0, len(svc.Spec.Ports))
	for _, p := range svc.Spec.Ports {
		service, target, proto, ok := parseOwner(owners[p.Name])
		if !ok {
			continue
		}
		out = append(out, Binding{
			Service: service, Target: target, Protocol: proto, HostIP: host, HostPort: fmt.Sprint(p.Port),
		})
	}
	return out, nil
}

// parseOwner reads "service:target/proto".
func parseOwner(v string) (service string, target uint32, proto string, ok bool) {
	service, rest, found := strings.Cut(v, ":")
	if !found {
		return "", 0, "", false
	}
	port, proto, found := strings.Cut(rest, "/")
	if !found {
		return "", 0, "", false
	}
	n, err := strconv.ParseUint(port, 10, 16) // a port number
	if err != nil {
		return "", 0, "", false
	}
	return service, uint32(n), proto, true
}
