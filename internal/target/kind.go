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
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/kind/pkg/apis/config/v1alpha4"
	"sigs.k8s.io/kind/pkg/cluster"
	"sigs.k8s.io/kind/pkg/cluster/nodes"
	"sigs.k8s.io/kind/pkg/cluster/nodeutils"
	kindcmd "sigs.k8s.io/kind/pkg/cmd"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
)

// Where things live on the kind node.
const (
	nodeVolumeRoot = "/var/lib/kind-compose"
	nodeVolumes    = nodeVolumeRoot + "/volumes"
	kindNetwork    = "kind"
	// ProxyImage forwards published ports from the host to the node.
	ProxyImage = "alpine/socat:1.8.0.3"

	flagLabel      = "--label"
	labelCluster   = "kind-compose/cluster"
	labelPortsHash = "kind-compose/ports-hash"
	labelPorts     = "kind-compose/ports"
)

// Kind is a kind cluster that belongs to one project.
//
// Its lifecycle mirrors a compose project's: `up` creates or starts it,
// `down` stops its node container (named volumes live on the node, so they
// survive, as docker volumes survive `docker compose down`), and `down -v`
// deletes it.
//
// Published ports go through a small proxy container on the kind network
// rather than the node's own port mappings, because those are fixed when the
// cluster is created: adding a port to the compose file would otherwise mean
// recreating the cluster.
type Kind struct {
	// provider is detected on first use, not at construction: config,
	// convert and the like need no container runtime at all.
	provider     *cluster.Provider
	providerErr  error
	project      string
	name         string
	nodeImage    string
	dir          string
	createPolicy string
	// keep is an entry of dir that down -v leaves: a provider target's own
	// directory, whose record Delete still needs (#129).
	keep         string
	providerOnce sync.Once
	shared       bool
	// keys are a provider target's remote keys, on its kind handle.
	keys remoteKeys
}

type kindState struct {
	Cluster string   `json:"cluster"`
	Mounts  []string `json:"mounts"`
	Shared  bool     `json:"shared,omitempty"`
}

// NewKind returns the kind target for a project.
func NewKind(project string, cfg *config.KindTarget) (*Kind, error) {
	base, err := StateDir()
	if err != nil {
		return nil, err
	}
	name := cfg.Name
	if name == "" {
		name = "kind-compose-" + compose.DNSName(project)
	}
	create := cfg.Create
	if create == "" {
		create = config.CreateIfMissing
	}
	return &Kind{
		project:      project,
		name:         name,
		nodeImage:    cfg.NodeImage,
		dir:          filepath.Join(base, compose.DNSName(project)),
		createPolicy: create,
		shared:       cfg.Shared,
	}, nil
}

// clusters returns kind's provider for the container runtime (docker,
// podman or nerdctl), detecting it on first use.
func (k *Kind) clusters() (*cluster.Provider, error) {
	k.providerOnce.Do(func() {
		opt, err := cluster.DetectNodeProvider()
		if err != nil {
			k.providerErr = fmt.Errorf("kind needs a container runtime (docker, podman or nerdctl): %w", err)
			return
		}
		k.provider = cluster.NewProvider(opt, cluster.ProviderWithLogger(kindcmd.NewLogger()))
	})
	return k.provider, k.providerErr
}

// Describe implements Target.
func (k *Kind) Describe() string { return "kind cluster " + k.name }

// Namespace implements Target: the project's name.
func (k *Kind) Namespace() string { return compose.DNSName(k.project) }

// Platform implements Target: kind runs on this docker, whose default
// platform is the node's.
func (k *Kind) Platform(context.Context) (string, error) { return "", nil }

// NamespaceHoldsVolumes implements Target: volumes live on the node, unless
// a provider's storageClass or volumeSize makes them claims.
func (k *Kind) NamespaceHoldsVolumes() bool { return k.keys.claims }

func (k *Kind) node() string { return k.name + "-control-plane" }

// proxy names the port proxy. On a shared cluster each project has its own,
// so one project's up or down never touches another's ports.
func (k *Kind) proxy() string {
	if k.shared {
		return k.name + "-" + compose.DNSName(k.project) + "-ports"
	}
	return k.name + "-ports"
}
func (k *Kind) kubeconfig() string { return filepath.Join(k.dir, "kubeconfig") }
func (k *Kind) statePath() string  { return filepath.Join(k.dir, "state.json") }

func (k *Kind) readState() (*kindState, error) {
	b, err := os.ReadFile(k.statePath()) //nolint:gosec // our own state file
	if err != nil {
		return nil, err
	}
	var s kindState
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (k *Kind) writeState(s *kindState) error {
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(k.statePath(), b, 0o600)
}

// Up implements Target.
func (k *Kind) Up(ctx context.Context, w io.Writer, req Requirements) (*Cluster, error) {
	roots := MountRoots(req.Binds)
	node, err := docker.Inspect(ctx, k.node())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return nil, err
	}
	create := k.createPolicy
	if req.Create != "" {
		create = req.Create
	}
	switch {
	case node == nil && create == config.CreateNever:
		return nil, fmt.Errorf(
			"kind cluster %s does not exist, and create is %s: create it, or run up -create-cluster=%s",
			k.name, config.CreateNever, config.CreateIfMissing,
		)
	case req.DryRun:
		return k.planUp(ctx, w, node, roots)
	case node == nil:
		err = k.createCluster(ctx, w, roots)
	case k.shared:
		err = k.useShared(ctx, w, node, roots)
	default:
		err = k.useOwned(ctx, w, node, roots)
	}
	if err != nil {
		return nil, err
	}
	// A stopped port proxy needs nothing here: Publish replaces any proxy
	// that is not running.
	return k.connect(ctx, true)
}

// planUp is Up's dry run: it says what Up would do to the cluster, refuses
// what Up would refuse, and changes nothing. It connects only when the
// cluster is running and would be used as it is; otherwise it returns
// ErrNotRunning.
func (k *Kind) planUp(ctx context.Context, w io.Writer, node *docker.Container, roots []string) (*Cluster, error) {
	if node == nil {
		output.Progress(w, "Creating %s", k.Describe())
		return nil, ErrNotRunning
	}
	if !k.shared {
		state, stateErr := k.readState()
		if stateErr != nil || state.Cluster != k.name || state.Shared {
			return nil, fmt.Errorf(
				"kind cluster %s already exists and was not created by kind-compose for this project; set kind.name in kind-compose.yml to use another name, or shared: true to use it alongside its other users",
				k.name,
			)
		}
		if !Covers(state.Mounts, roots) {
			output.Progress(
				w,
				"Recreating %s to mount %s (named volumes are kept)",
				k.Describe(),
				strings.Join(MountRoots(append(state.Mounts, roots...)), ", "),
			)
			return nil, ErrNotRunning
		}
	} else if _, err := k.sharedMounts(ctx, roots); err != nil {
		return nil, err
	}
	if node.State != docker.StateRunning {
		output.Progress(w, "Starting %s", k.Describe())
		return nil, ErrNotRunning
	}
	return k.connect(ctx, false)
}

// createCluster creates the missing cluster. A shared one also mounts the
// home directory, so later projects' bind mounts work without a rebuild it
// will never get, and its context is added to the user's kubeconfig, where
// kubectl and k9s look for it.
func (k *Kind) createCluster(ctx context.Context, w io.Writer, roots []string) error {
	if !k.shared {
		return k.create(w, roots)
	}
	mounts := roots
	if home, err := os.UserHomeDir(); err == nil {
		mounts = MountRoots(append(append([]string{}, roots...), home))
	}
	if err := k.create(w, mounts); err != nil {
		return err
	}
	p, err := k.clusters()
	if err != nil {
		return err
	}
	raw, err := p.KubeConfig(k.name, false)
	if err != nil {
		return err
	}
	dest := userKubeconfig()
	name, err := exportContext([]byte(raw), dest)
	if err != nil {
		return fmt.Errorf("adding the %s context to %s: %w", k.name, dest, err)
	}
	output.Progress(w, "Added context %s to %s (current context unchanged)", name, dest)
	return ctx.Err()
}

// useShared uses an existing shared cluster as it is: started if stopped,
// never recreated, so a bind mount outside the paths it already mounts is an
// error rather than a rebuild of somebody else's cluster.
func (k *Kind) useShared(ctx context.Context, w io.Writer, node *docker.Container, roots []string) error {
	if node.State != docker.StateRunning {
		output.Progress(w, "Starting %s", k.Describe())
		if _, err := docker.Output(ctx, "start", k.node()); err != nil {
			return err
		}
	}
	mounted, err := k.sharedMounts(ctx, roots)
	if err != nil {
		return err
	}
	return k.writeState(&kindState{Cluster: k.name, Mounts: mounted, Shared: true})
}

// sharedMounts returns what a shared cluster's node mounts, refusing bind
// mounts outside it: kind-compose never recreates a shared cluster.
func (k *Kind) sharedMounts(ctx context.Context, roots []string) ([]string, error) {
	mounted, err := docker.BindSources(ctx, k.node())
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, r := range roots {
		if !Covers(mounted, []string{r}) {
			missing = append(missing, r)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf(
			"shared kind cluster %s does not mount %s, and kind-compose never recreates a shared cluster: move the bind mount under a path it mounts (%s), or recreate %s with that path in extraMounts",
			k.name,
			strings.Join(missing, ", "),
			strings.Join(mounted, ", "),
			k.name,
		)
	}
	return mounted, nil
}

// useOwned starts the project's own cluster, recreating it for bind mounts
// it does not cover. It refuses a cluster of that name it did not create.
func (k *Kind) useOwned(ctx context.Context, w io.Writer, node *docker.Container, roots []string) error {
	state, stateErr := k.readState()
	if stateErr != nil || state.Cluster != k.name || state.Shared {
		// Never touch a cluster kind-compose did not create: it is
		// somebody's, and it may hold work.
		return fmt.Errorf(
			"kind cluster %s already exists and was not created by kind-compose for this project; set kind.name in kind-compose.yml to use another name, or shared: true to use it alongside its other users",
			k.name,
		)
	}
	if node.State != docker.StateRunning {
		output.Progress(w, "Starting %s", k.Describe())
		if _, err := docker.Output(ctx, "start", k.node()); err != nil {
			return err
		}
	}
	if !Covers(state.Mounts, roots) {
		return k.recreate(ctx, w, MountRoots(append(state.Mounts, roots...)))
	}
	return nil
}

func (k *Kind) create(w io.Writer, mounts []string) error {
	output.Progress(w, "Creating %s", k.Describe())
	cfg := &v1alpha4.Cluster{
		TypeMeta: v1alpha4.TypeMeta{Kind: "Cluster", APIVersion: "kind.x-k8s.io/v1alpha4"},
		Nodes:    []v1alpha4.Node{{Role: v1alpha4.ControlPlaneRole}},
	}
	for _, m := range mounts {
		cfg.Nodes[0].ExtraMounts = append(cfg.Nodes[0].ExtraMounts, v1alpha4.Mount{HostPath: m, ContainerPath: m})
	}
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return err
	}
	opts := []cluster.CreateOption{
		cluster.CreateWithV1Alpha4Config(cfg),
		// An explicit kubeconfig path: kind would otherwise write its
		// context into ~/.kube/config and make it current.
		cluster.CreateWithKubeconfigPath(k.kubeconfig()),
		cluster.CreateWithWaitForReady(3 * time.Minute),
		cluster.CreateWithDisplayUsage(false),
		cluster.CreateWithDisplaySalutation(false),
	}
	if k.nodeImage != "" {
		opts = append(opts, cluster.CreateWithNodeImage(k.nodeImage))
	}
	p, err := k.clusters()
	if err != nil {
		return err
	}
	if err := p.Create(k.name, opts...); err != nil {
		return fmt.Errorf("creating kind cluster %s: %w", k.name, err)
	}
	// A new cluster holds none of the images loaded into an earlier one.
	if err := os.Remove(k.loadedPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return k.writeState(&kindState{Cluster: k.name, Mounts: mounts, Shared: k.shared})
}

// recreate rebuilds the cluster with more host mounts, which kind can only
// set at creation, carrying the named volumes across.
func (k *Kind) recreate(ctx context.Context, w io.Writer, mounts []string) error {
	output.Progress(w, "Recreating %s to mount %s (named volumes are kept)", k.Describe(), strings.Join(mounts, ", "))
	backup, err := k.saveVolumes(ctx)
	if err != nil {
		return err
	}
	p, perr := k.clusters()
	if perr != nil {
		return perr
	}
	if derr := p.Delete(k.name, k.kubeconfig()); derr != nil {
		return derr
	}
	if cerr := k.create(w, mounts); cerr != nil {
		return fmt.Errorf("%w (named volumes are saved in %s)", cerr, backup)
	}
	return k.restoreVolumes(ctx, backup)
}

// saveVolumes saves the node's named volumes to a tar file in the state
// directory, before the cluster is deleted to be made again.
func (k *Kind) saveVolumes(ctx context.Context) (string, error) {
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return "", err
	}
	backup := filepath.Join(k.dir, "volumes.tar")
	f, err := os.OpenFile(backup, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) //nolint:gosec // our own state folder
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, docker.Binary, "exec", k.node(), "sh", "-c",
		"mkdir -p "+nodeVolumes+" && tar -C "+nodeVolumeRoot+" -cf - volumes")
	cmd.Stdout = f
	runErr := cmd.Run()
	if cerr := f.Close(); cerr != nil && runErr == nil {
		runErr = cerr
	}
	if runErr != nil {
		return "", fmt.Errorf("saving named volumes before recreating the cluster: %w", runErr)
	}
	return backup, nil
}

// restoreVolumes puts saveVolumes' tar file back on the node, and removes
// it once that has worked.
func (k *Kind) restoreVolumes(ctx context.Context, backup string) error {
	in, err := os.Open(backup) //nolint:gosec // our own backup, written by saveVolumes
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, docker.Binary, "exec", "-i", k.node(), "sh", "-c",
		"mkdir -p "+nodeVolumeRoot+" && tar -C "+nodeVolumeRoot+" -xf -")
	cmd.Stdin = in
	out, restoreErr := cmd.CombinedOutput()
	if cerr := in.Close(); cerr != nil && restoreErr == nil {
		restoreErr = cerr
	}
	if restoreErr != nil {
		return fmt.Errorf("restoring named volumes (saved in %s): %w: %s", backup, restoreErr, out)
	}
	return os.Remove(backup)
}

// Connect implements Target.
func (k *Kind) Connect(ctx context.Context) (*Cluster, error) {
	return k.connect(ctx, false)
}

func (k *Kind) connect(ctx context.Context, wait bool) (*Cluster, error) {
	node, err := docker.Inspect(ctx, k.node())
	if errors.Is(err, docker.ErrNotFound) || (node != nil && node.State != docker.StateRunning) {
		return nil, ErrNotRunning
	}
	if err != nil {
		return nil, err
	}
	p, err := k.clusters()
	if err != nil {
		return nil, err
	}
	raw, err := p.KubeConfig(k.name, false)
	if err != nil {
		return nil, err
	}
	if merr := os.MkdirAll(k.dir, 0o700); merr != nil {
		return nil, merr
	}
	// Write through a rename: a reader must never see a half-written file.
	tmp := k.kubeconfig() + ".tmp"
	if werr := os.WriteFile(tmp, []byte(raw), 0o600); werr != nil {
		return nil, werr
	}
	if rerr := os.Rename(tmp, k.kubeconfig()); rerr != nil {
		return nil, rerr
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig([]byte(raw))
	if err != nil {
		return nil, err
	}
	c := &Cluster{
		Config:     cfg,
		Namespace:  compose.DNSName(k.project),
		Kubeconfig: k.kubeconfig(),
		Context:    "kind-" + k.name,
	}
	if wait {
		if err := k.waitReady(ctx, c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// waitReady waits until the cluster can run the project: the API server
// answers, and every kube-system pod (CoreDNS, kube-proxy, the CNI) has become
// Ready since the node container last started. A node that was stopped comes
// back with the API server first and stale pod statuses that still say Ready;
// a service started then cannot resolve its dependencies by name. Comparing
// against the node's own start time, from the same clock the kubelet uses,
// keeps host/VM clock drift out of it.
func (k *Kind) waitReady(ctx context.Context, c *Cluster) error {
	cs, err := kubernetes.NewForConfig(c.Config)
	if err != nil {
		return err
	}
	node, err := docker.Inspect(ctx, k.node())
	if err != nil {
		return err
	}
	since := node.StartedAt.Truncate(time.Second)
	deadline := time.Now().Add(3 * time.Minute)
	last := errors.New("not ready")
	for time.Now().Before(deadline) {
		last = systemReady(ctx, cs, since)
		if last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("the cluster did not become ready: %w", last)
}

func systemReady(ctx context.Context, cs *kubernetes.Clientset, since time.Time) error {
	if _, err := cs.Discovery().RESTClient().Get().AbsPath("/readyz").DoRaw(ctx); err != nil {
		return err
	}
	pods, err := cs.CoreV1().Pods("kube-system").List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	if len(pods.Items) == 0 {
		return errors.New("no system pods yet")
	}
	for _, p := range pods.Items {
		if p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		ready := false
		for _, c := range p.Status.Conditions {
			if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue && !c.LastTransitionTime.Time.Before(since) {
				ready = true
			}
		}
		if !ready {
			return fmt.Errorf("%s is not ready", p.Name)
		}
	}
	return nil
}

// RenderOptions implements Target.
func (k *Kind) RenderOptions(o *render.Options) {
	dirOrCreate := corev1.HostPathDirectoryOrCreate
	o.NamedVolume = func(name string) corev1.VolumeSource {
		return corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{
			Path: nodeVolumes + "/" + name, Type: &dirOrCreate,
		}}
	}
	o.BindMounts = true
	o.PathKind = func(p string) render.PathKind {
		fi, err := os.Stat(p)
		switch {
		case err != nil:
			return render.PathMissing
		case fi.IsDir():
			return render.PathDir
		default:
			return render.PathFile
		}
	}
	k.keys.renderOptions(o)
}

// LoadImages implements Target. Images docker has locally are copied into the
// node, skipping any already loaded at the same docker image ID; anything
// else the node pulls itself.
//
// The skip is keyed on a record of what was loaded, not on comparing IDs with
// the node: under docker's containerd image store, docker reports the
// manifest-list digest while the node reports the config digest, so the two
// never match and every up would reload every image.
//
// With a provider's registry, built images are pushed there instead, and
// the nodes pull them; with its claims, the pods fill their own volumes
// (render's fillClaims), as on a remote target.
func (k *Kind) LoadImages(ctx context.Context, w io.Writer, req LoadRequest) error {
	images := make([]string, 0, len(req.Images))
	push := LoadRequest{DryRun: req.DryRun}
	for _, im := range req.Images {
		if k.keys.pushes(im) {
			push.Images = append(push.Images, im)
			continue
		}
		images = append(images, im.Source)
	}
	if err := pushBuilt(ctx, w, k.dir, push, k.keys.pushRef); err != nil {
		return err
	}
	p, err := k.clusters()
	if err != nil {
		return err
	}
	nodeList, err := p.ListInternalNodes(k.name)
	if err != nil {
		return err
	}
	arch := docker.ServerArch(ctx)
	loaded := k.readLoaded()
	for _, image := range images {
		id := docker.ImageID(ctx, image)
		if id == "" {
			continue // not local: the node pulls it
		}
		for _, n := range nodeList {
			if lerr := k.loadImage(ctx, w, n, image, id, arch, loaded, req.DryRun); lerr != nil {
				return lerr
			}
		}
	}
	if len(nodeList) == 0 || k.keys.claims {
		return nil // no cluster yet (a dry run), or claims the pods fill
	}
	return k.fillVolumes(ctx, w, req.Fills, req.DryRun)
}

// loadImage loads one image into one node unless the record says it is
// there already, and records it.
func (k *Kind) loadImage(
	ctx context.Context,
	w io.Writer,
	n nodes.Node,
	image, id, arch string,
	loaded map[string]string,
	dryRun bool,
) error {
	if loaded[image] == id && nodeHas(n, image) {
		return nil
	}
	output.Progress(w, "Loading image %s into %s", image, k.Describe())
	if dryRun {
		return nil
	}
	if err := loadInto(ctx, n, image, arch); err != nil {
		return err
	}
	loaded[image] = id
	return k.writeLoaded(loaded)
}

// nodeHas reports whether a node holds an image (it may have been pruned).
func nodeHas(n nodes.Node, image string) bool {
	_, err := nodeutils.ImageID(n, image)
	return err == nil
}

// loadInto streams one image from docker into a node.
func loadInto(ctx context.Context, n nodes.Node, image, arch string) error {
	r, wait, err := docker.Save(ctx, image, arch)
	if err != nil {
		return err
	}
	loadErr := nodeutils.LoadImageArchive(n, r)
	// Close before waiting: if the load stopped early, docker save is
	// blocked writing to this pipe and would never exit.
	if cerr := r.Close(); cerr != nil && loadErr == nil {
		loadErr = cerr
	}
	if werr := wait(); werr != nil {
		return werr
	}
	if loadErr != nil {
		return fmt.Errorf("loading %s into %s: %w", image, n, loadErr)
	}
	return nil
}
func (k *Kind) loadedPath() string { return filepath.Join(k.dir, "images.json") }

// readLoaded returns image -> docker image ID last loaded into the node.
func (k *Kind) readLoaded() map[string]string {
	m := map[string]string{}
	b, err := os.ReadFile(k.loadedPath()) //nolint:gosec // our own state file
	if err != nil {
		return m // none yet: load everything
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return map[string]string{} // unreadable: load everything again
	}
	return m
}

func (k *Kind) writeLoaded(m map[string]string) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(k.loadedPath(), b, 0o600)
}

type proxyPort struct {
	Protocol string `json:"protocol"`
	Service  string `json:"service"`
	NodePort int32  `json:"nodePort"`
	Target   uint32 `json:"target"`
}

// Publish implements Target: one proxy container, on the kind network,
// publishing every port docker-style and forwarding it to the node's
// NodePort. Its labels record the mapping for Bindings. A provider's
// publish: loadBalancer needs no proxy.
func (k *Kind) Publish(ctx context.Context, ports []Port) error {
	if k.keys.lb != nil {
		return k.publishLoadBalanced(ctx)
	}
	publish, forwards, record := proxyPlan(ports, k.node())
	recordJSON, err := json.Marshal(record)
	if err != nil {
		return err
	}
	hash := shortHash(fmt.Sprintf("%x", publish))
	existing, err := docker.Inspect(ctx, k.proxy())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return err
	}
	if existing != nil {
		if existing.Labels[labelPortsHash] == hash && existing.State == docker.StateRunning && len(ports) > 0 {
			return nil
		}
		if _, rerr := docker.Output(ctx, "rm", "--force", k.proxy()); rerr != nil {
			return rerr
		}
	}
	if len(ports) == 0 {
		return nil
	}
	if _, rerr := docker.Output(ctx, k.proxyArgs(hash, string(recordJSON), publish, forwards)...); rerr != nil {
		return fmt.Errorf("publishing ports: %w", rerr)
	}
	return nil
}

// proxyArgs is the `docker run` command line of the port proxy.
func (k *Kind) proxyArgs(hash, record string, publish, forwards []string) []string {
	args := make([]string, 0, 19+len(publish))
	args = append(args,
		"run", "--detach", "--name", k.proxy(),
		"--network", kindNetwork,
		"--restart", "unless-stopped",
		flagLabel, labelCluster+"="+k.name,
		flagLabel, labelPortsHash+"="+hash,
		flagLabel, labelPorts+"="+record,
		"--entrypoint", "/bin/sh",
	)
	args = append(args, publish...)
	return append(args, ProxyImage, "-c", strings.Join(forwards, " & ")+" & wait")
}

// proxyPlan turns published ports into the proxy's docker --publish flags,
// one socat forward per NodePort and protocol, and the record Bindings reads
// back. The order is stable so an unchanged set hashes the same.
func proxyPlan(ports []Port, node string) (publish, forwards []string, record []proxyPort) {
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].NodePort != ports[j].NodePort {
			return ports[i].NodePort < ports[j].NodePort
		}
		return ports[i].Published < ports[j].Published
	})
	seen := map[string]bool{}
	for _, p := range ports {
		publish = append(publish, "--publish", publishSpec(p))
		key := fmt.Sprint(p.NodePort, p.Protocol)
		if seen[key] {
			continue
		}
		seen[key] = true
		record = append(record, proxyPort{NodePort: p.NodePort, Protocol: p.Protocol, Service: p.Service, Target: p.Target})
		proto := "TCP"
		if p.Protocol == "udp" {
			proto = "UDP"
		}
		forwards = append(forwards,
			fmt.Sprintf("socat %[1]s-LISTEN:%[2]d,fork,reuseaddr %[1]s:%[3]s:%[2]d", proto, p.NodePort, node))
	}
	return publish, forwards, record
}

// publishSpec is docker's --publish value: [ip:][hostPort:]containerPort[/udp],
// with ip:: for a random port on one address.
func publishSpec(p Port) string {
	spec := fmt.Sprint(p.NodePort)
	if p.Protocol == "udp" {
		spec += "/udp"
	}
	switch {
	case p.HostIP != "" && p.Published != "":
		return p.HostIP + ":" + p.Published + ":" + spec
	case p.HostIP != "":
		return p.HostIP + "::" + spec
	case p.Published != "":
		return p.Published + ":" + spec
	default:
		return spec
	}
}

func shortHash(s string) string {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return fmt.Sprintf("%016x", h)
}

// Bindings implements Target.
func (k *Kind) Bindings(ctx context.Context) ([]Binding, error) {
	if k.keys.lb != nil {
		return k.lbBindings(ctx)
	}
	c, err := docker.Inspect(ctx, k.proxy())
	if errors.Is(err, docker.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record []proxyPort
	if uerr := json.Unmarshal([]byte(c.Labels[labelPorts]), &record); uerr != nil {
		return nil, uerr
	}
	bound, err := docker.Ports(ctx, k.proxy())
	if err != nil {
		return nil, err
	}
	out := make([]Binding, 0, len(record))
	for _, r := range record {
		key := fmt.Sprintf("%d/%s", r.NodePort, r.Protocol)
		for _, b := range bound {
			if b.ContainerPort == key {
				out = append(
					out,
					Binding{Service: r.Service, Target: r.Target, Protocol: r.Protocol, HostIP: b.HostIP, HostPort: b.HostPort},
				)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].HostIP < out[j].HostIP
	})
	return out, nil
}

// Down implements Target.
func (k *Kind) Down(ctx context.Context, w io.Writer, req DownRequest) error {
	if req.DryRun {
		return k.planDown(ctx, w, req)
	}
	if _, err := docker.Output(ctx, "rm", "--force", k.proxy()); err != nil && !strings.Contains(err.Error(), "No such") {
		return err
	}
	node, err := docker.Inspect(ctx, k.node())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return err
	}
	if k.shared {
		if err := k.removeNodeImages(ctx, w, node, req.Images); err != nil {
			return err
		}
		return k.downShared(ctx, w, node, req)
	}
	return k.downOwned(ctx, w, node, req)
}

// removeNodeImages drops down --rmi's images from a shared cluster's running
// node, and from the record of what was loaded, so the next up loads them
// again. It removes each image's own tag, never an image ID: two projects
// that built the same content share an ID, and removing it would take the
// other project's image from under its running pods. An owned cluster needs
// none of this: it is stopped or deleted with its images.
func (k *Kind) removeNodeImages(ctx context.Context, w io.Writer, node *docker.Container, images []string) error {
	if len(images) == 0 || node == nil || node.State != docker.StateRunning {
		return nil
	}
	loaded := k.readLoaded()
	for _, image := range images {
		output.Progress(w, "Removing image %s from %s", image, k.Describe())
		out, err := docker.Output(ctx, "exec", k.node(), "ctr", "--namespace", "k8s.io", "images", "rm", nodeImageRef(image))
		if err != nil && !strings.Contains(err.Error()+string(out), "not found") {
			return fmt.Errorf("removing image %s from %s: %w", image, k.Describe(), err)
		}
		delete(loaded, image)
	}
	if _, err := os.Stat(k.dir); err != nil {
		return nil //nolint:nilerr // no state dir: nothing recorded to drop
	}
	return k.writeLoaded(loaded)
}

// nodeImageRef is how containerd on a node names an image docker calls
// image: a fully qualified reference with a tag.
func nodeImageRef(image string) string {
	ref := image
	if i := strings.Index(ref, "@"); i < 0 {
		last := ref[strings.LastIndex(ref, "/")+1:]
		if !strings.Contains(last, ":") {
			ref += ":latest"
		}
	}
	first, _, hasSlash := strings.Cut(ref, "/")
	switch {
	case !hasSlash:
		return "docker.io/library/" + ref
	case strings.ContainsAny(first, ".:") || first == "localhost":
		return ref
	default:
		return "docker.io/" + ref
	}
}

// planDown is Down's dry run: what would be stopped, deleted or removed.
func (k *Kind) planDown(ctx context.Context, w io.Writer, req DownRequest) error {
	node, err := docker.Inspect(ctx, k.node())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return err
	}
	if node == nil {
		return nil
	}
	running := node.State == docker.StateRunning
	if k.shared {
		if req.Volumes && running && !k.keys.claims {
			for _, v := range req.VolumeNames {
				output.Progress(w, " ✔ Volume %s  Removed", v)
			}
		}
		return nil
	}
	if state, serr := k.readState(); serr != nil || state.Cluster != k.name || state.Shared {
		return fmt.Errorf("kind cluster %s was not created by kind-compose for this project; leaving it alone", k.name)
	}
	switch {
	case req.Volumes:
		output.Progress(w, "Deleting %s", k.Describe())
	case running:
		output.Progress(w, "Stopping %s", k.Describe())
	}
	return nil
}

// downOwned stops the project's own cluster, or deletes it with Volumes.
func (k *Kind) downOwned(ctx context.Context, w io.Writer, node *docker.Container, req DownRequest) error {
	state, stateErr := k.readState()
	if node != nil && (stateErr != nil || state.Cluster != k.name || state.Shared) {
		return fmt.Errorf("kind cluster %s was not created by kind-compose for this project; leaving it alone", k.name)
	}
	switch {
	case req.Volumes && node != nil:
		output.Progress(w, "Deleting %s", k.Describe())
		p, err := k.clusters()
		if err != nil {
			return err
		}
		if err := p.Delete(k.name, k.kubeconfig()); err != nil {
			return err
		}
		return k.removeState()
	case req.Volumes:
		return k.removeState()
	case node != nil && node.State == docker.StateRunning:
		output.Progress(w, "Stopping %s", k.Describe())
		_, err := docker.Output(ctx, "stop", k.node())
		return err
	default:
		return nil
	}
}

// downShared leaves a shared cluster running. With Volumes it removes only
// this project's named volumes from the node, and the project's state.
func (k *Kind) downShared(ctx context.Context, w io.Writer, node *docker.Container, req DownRequest) error {
	if !req.Volumes {
		return nil
	}
	if k.keys.claims {
		// The volumes are claims, which the engine deleted with the
		// project's objects.
		return k.removeState()
	}
	if node != nil && node.State == docker.StateRunning {
		for _, v := range req.VolumeNames {
			if !safeVolumeName(v) {
				return fmt.Errorf("refusing to remove volume %q: not a plain name", v)
			}
			output.Progress(w, " ✔ Volume %s  Removed", v)
			if _, err := docker.Output(ctx, "exec", k.node(), "rm", "-rf", nodeVolumes+"/"+v); err != nil {
				return err
			}
		}
	} else if len(req.VolumeNames) > 0 && node != nil {
		return fmt.Errorf(
			"shared kind cluster %s is stopped, so its volumes cannot be removed; start it and run down -v again",
			k.name,
		)
	}
	return k.removeState()
}

// removeState removes the project's state directory, down -v's last step,
// sparing keep: a provider target removes its own directory itself, once
// Delete has succeeded, so a failed Delete can be run again.
func (k *Kind) removeState() error {
	if k.keep == "" {
		return os.RemoveAll(k.dir)
	}
	entries, err := os.ReadDir(k.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == k.keep {
			continue
		}
		if err := os.RemoveAll(filepath.Join(k.dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// safeVolumeName: a volume name becomes a path on the node, so it must be
// one path element.
func safeVolumeName(v string) bool {
	return v != "" && v != "." && v != ".." && !strings.ContainsAny(v, "/\\\x00")
}

// MountRoots reduces host paths to the smallest set of directories covering
// them all. A file is covered by its directory, so a later edit that adds a
// sibling file needs no new mount.
func MountRoots(paths []string) []string {
	dirs := make([]string, 0, len(paths))
	for _, p := range paths {
		p = filepath.Clean(p)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			p = filepath.Dir(p)
		}
		dirs = append(dirs, p)
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) < len(dirs[j]) })
	var roots []string
	for _, d := range dirs {
		if !Covers(roots, []string{d}) {
			roots = append(roots, d)
		}
	}
	sort.Strings(roots)
	return roots
}

// Covers reports whether every path in need is inside one of roots.
func Covers(roots, need []string) bool {
	for _, n := range need {
		ok := false
		for _, r := range roots {
			if n == r || strings.HasPrefix(n, strings.TrimSuffix(r, "/")+"/") {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}
