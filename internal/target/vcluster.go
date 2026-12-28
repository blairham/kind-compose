// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/cluster-providers/existing"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
)

// The vcluster a project runs in: cluster-providers' vcluster provider (the
// plugin cluster/provider/vcluster, through the runtime), one virtual
// cluster per project named for it, in the host namespace
// vcluster-<project> unless the backend's vcluster options name another.
const (
	vclusterAPIPort = "8443"
	labelVCNodePort = "kind-compose/vcluster-nodeport"
	// legacyRelease is the Helm release kind-compose 0.16 and earlier
	// installed each project's vcluster as, in the project's namespace.
	legacyRelease = "vc"
	// The node port range the API Service's fixed node port is chosen in.
	minNodePort = 30000
	maxNodePort = 32767
)

// VCluster runs a project in its own virtual cluster on a shared kind
// cluster: its CRDs, cluster-scoped objects and operators are its own, and
// network policy keeps other projects' pods out. Everything that happens on
// the node (images, named volumes, binds, the published-port proxy) is the
// kind target's, because the vcluster's pods run there; only the API the
// engine talks to is the vcluster's. The provider's node-port exposure makes
// its Service a NodePort on a node port kind-compose chooses, and a proxy
// container like the port proxy fronts it on this machine (ensureAPIProxy),
// since a port-forward to it drops.
type VCluster struct {
	*Kind
	rt *clusters.Runtime
	// options are the backend's vcluster options (the provider's, as
	// stack-spec decoded them), or nil.
	options any
}

// NewVCluster returns the vcluster target on a shared kind cluster, with
// the vcluster provider from rt and the backend's vcluster options.
func NewVCluster(k *Kind, rt *clusters.Runtime, options any) (*VCluster, error) {
	if !k.shared {
		return nil, errors.New("isolation: vcluster needs a shared kind cluster (shared: true)")
	}
	return &VCluster{Kind: k, rt: rt, options: options}, nil
}

// Describe implements Target.
func (v *VCluster) Describe() string {
	return "vcluster " + v.vcName() + " on kind cluster " + v.name
}

// vcName names the virtual cluster: the project's DNS name.
func (v *VCluster) vcName() string { return compose.DNSName(v.project) }

func (v *VCluster) ref() cluster.Ref { return cluster.Ref{Name: v.vcName()} }

// hostNamespace holds the vcluster on the host: the backend's
// vcluster.namespace, else its namespacePrefix (default vcluster-) and the
// vcluster's name, as the provider names it.
func (v *VCluster) hostNamespace() string {
	opts, err := v.userOptions()
	if err == nil {
		if ns, ok := opts["namespace"].(string); ok && ns != "" {
			return ns
		}
		if p, ok := opts["namespacePrefix"].(string); ok && p != "" {
			return p + v.vcName()
		}
	}
	return "vcluster-" + v.vcName()
}

func (v *VCluster) apiProxy() string { return v.name + "-" + compose.DNSName(v.project) + "-vc" }

func (v *VCluster) vcKubeconfig() string { return filepath.Join(v.dir, "vcluster.kubeconfig") }

func (v *VCluster) vcContext() string { return "vcluster-" + compose.DNSName(v.project) }

// userOptions are the backend's vcluster options as a YAML map; empty when
// it gives none.
func (v *VCluster) userOptions() (map[string]any, error) {
	out := map[string]any{}
	var raw []byte
	switch o := v.options.(type) {
	case nil:
		return out, nil
	case interface{ YAML() ([]byte, error) }: // a plugin's options, as data
		b, err := o.YAML()
		if err != nil {
			return nil, err
		}
		raw = b
	default:
		b, err := yaml.Marshal(o)
		if err != nil {
			return nil, err
		}
		raw = b
	}
	if err := yaml.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("vcluster options: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// apiExposure is where the vcluster's API is reached: the host node port of
// its Service, and the address on this machine the proxy fronts it at.
type apiExposure struct {
	address  string
	nodePort int32
}

// vcProvider is the vcluster provider on host, the kind cluster reached
// through the kubeconfig the kind target keeps, opened through the runtime
// with the backend's vcluster options plus kind-compose's: values (merged
// under the backend's own) are the chart values Ensure installs with, and
// exposure the node-port exposure Ensure and Open need. Lookup and Delete
// need neither.
func (v *VCluster) vcProvider(
	ctx context.Context, host *Cluster, values map[string]any, exposure *apiExposure,
) (cluster.Provider, error) {
	if v.rt == nil {
		return nil, errors.New("isolation: vcluster needs the vcluster provider, and no runtime was given")
	}
	opts, err := v.userOptions()
	if err != nil {
		return nil, err
	}
	if _, ok := opts["exposure"]; ok {
		return nil, errors.New(
			"the backend's vcluster options set exposure, but kind-compose exposes the vcluster's API itself (a node port fronted by its proxy container): remove it",
		)
	}
	if values != nil {
		if theirs, ok := opts["values"].(map[string]any); ok {
			values = mergeValues(values, theirs)
		}
		opts["values"] = values
	}
	if exposure != nil {
		opts["exposure"] = map[string]any{
			"type": "node-port", "nodePort": int(exposure.nodePort), "address": exposure.address,
		}
	}
	raw, err := yaml.Marshal(opts)
	if err != nil {
		return nil, err
	}
	layer := cluster.VClusterLayer()
	d, err := v.rt.Provider(ctx, layer)
	if err != nil {
		return nil, err
	}
	o, err := driverOptions(d, raw)
	if err != nil {
		return nil, err
	}
	hp, err := existing.New(existing.Options{Kubeconfig: host.Kubeconfig, Context: host.Context})
	if err != nil {
		return nil, err
	}
	return v.rt.Providers.OpenOn(ctx, layer, hp, cluster.Ref{}, o, v.rt.Settings())
}

// driverOptions decodes raw into a new value of d's options type: a
// plugin's options as data, checked against its schema, or a compiled-in
// driver's struct, strictly.
func driverOptions(d cluster.Driver, raw []byte) (any, error) {
	o := d.Options()
	if s, ok := o.(interface{ Set(b []byte) error }); ok {
		if err := s.Set(raw); err != nil {
			return nil, fmt.Errorf("%s options: %w", d.Name(), err)
		}
		return o, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(o); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s options: %w", d.Name(), err)
	}
	return o, nil
}

// mergeValues merges over onto base, maps key by key; over wins. Neither is
// changed.
func mergeValues(base, over map[string]any) map[string]any {
	out := maps.Clone(base)
	for k, ov := range over {
		bm, bok := out[k].(map[string]any)
		om, ook := ov.(map[string]any)
		if bok && ook {
			out[k] = mergeValues(bm, om)
			continue
		}
		out[k] = ov
	}
	return out
}

// expose returns where the vcluster's API is reached, starting the proxy
// container that fronts it. The node port is the running vcluster
// Service's, else the one the proxy already fronts, else a free one on the
// host, chosen from the project's name so it is stable.
func (v *VCluster) expose(ctx context.Context, host *Cluster) (*apiExposure, error) {
	np, err := v.apiNodePortOf(ctx, host)
	if err != nil {
		return nil, err
	}
	port, err := v.ensureAPIProxy(ctx, np)
	if err != nil {
		return nil, err
	}
	return &apiExposure{nodePort: np, address: net.JoinHostPort("127.0.0.1", port)}, nil
}

// apiNodePortOf chooses the API Service's node port: see expose.
func (v *VCluster) apiNodePortOf(ctx context.Context, host *Cluster) (int32, error) {
	cs, err := kubernetes.NewForConfig(host.Config)
	if err != nil {
		return 0, err
	}
	svc, err := cs.CoreV1().Services(v.hostNamespace()).Get(ctx, v.vcName(), metav1.GetOptions{})
	if err == nil {
		if np := apiNodePort(svc); np != 0 {
			return np, nil
		}
	} else if !apierrors.IsNotFound(err) {
		return 0, err
	}
	running, err := docker.Inspect(ctx, v.apiProxy())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return 0, err
	}
	all, err := cs.CoreV1().Services(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, err
	}
	used := map[int32]bool{}
	for _, s := range all.Items {
		for _, p := range s.Spec.Ports {
			used[p.NodePort] = true
		}
	}
	if running != nil {
		var np int32
		if _, serr := fmt.Sscan(running.Labels[labelVCNodePort], &np); serr == nil && np != 0 && !used[np] {
			return np, nil
		}
	}
	return freeNodePort(v.vcName()+"/"+v.name, used)
}

// freeNodePort is the first node port not in used, from one key chooses.
func freeNodePort(key string, used map[int32]bool) (int32, error) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key)) //nolint:errcheck // a hash never fails to write
	n := int32(maxNodePort - minNodePort + 1)
	start := int32(h.Sum32() % uint32(n)) //nolint:gosec // the range fits
	for i := range n {
		if p := minNodePort + (start+i)%n; !used[p] {
			return p, nil
		}
	}
	return 0, errors.New("no free node port for the vcluster's API")
}

// Up implements Target: the kind cluster, then the vcluster in it.
func (v *VCluster) Up(ctx context.Context, w io.Writer, req Requirements) (*Cluster, error) {
	host, err := v.Kind.Up(ctx, w, req)
	if err != nil {
		return nil, err
	}
	if req.DryRun {
		return v.planUp(ctx, w, host)
	}
	if rerr := v.retireLegacy(ctx, w, host); rerr != nil {
		return nil, rerr
	}
	values, err := vclusterValues(ctx, host, v.keys.lb != nil)
	if err != nil {
		return nil, err
	}
	exp, err := v.expose(ctx, host)
	if err != nil {
		return nil, err
	}
	p, err := v.vcProvider(ctx, host, values, exp)
	if err != nil {
		return nil, err
	}
	info, err := p.Ensure(ctx, cluster.Request{Ref: v.ref()})
	if errors.Is(err, cluster.ErrNotOwned) {
		return nil, fmt.Errorf("vcluster %s: namespace %s exists and was not made by kind-compose; leaving it alone",
			v.vcName(), v.hostNamespace())
	}
	if err != nil {
		return nil, err
	}
	if info.Created {
		output.Progress(w, " ✔ VCluster %s  Created", v.vcName())
	}
	return v.connectVCluster(ctx, p, host, true)
}

// planUp is Up's dry run: a running vcluster is connected to, so the server
// judges the plan; a missing one is reported, and nothing more can be.
func (v *VCluster) planUp(ctx context.Context, w io.Writer, host *Cluster) (*Cluster, error) {
	p, err := v.vcProvider(ctx, host, nil, nil)
	if err != nil {
		return nil, err
	}
	if _, err = p.Lookup(ctx, v.ref()); errors.Is(err, cluster.ErrNotFound) {
		output.Progress(w, "Creating vcluster %s", v.vcName())
		return nil, ErrNotRunning
	} else if err != nil {
		return nil, err
	}
	return v.open(ctx, host, false)
}

// open opens the running vcluster with its exposure and connects to it.
func (v *VCluster) open(ctx context.Context, host *Cluster, waitReady bool) (*Cluster, error) {
	exp, err := v.expose(ctx, host)
	if err != nil {
		return nil, err
	}
	p, err := v.vcProvider(ctx, host, nil, exp)
	if err != nil {
		return nil, err
	}
	return v.connectVCluster(ctx, p, host, waitReady)
}

// Connect implements Target.
func (v *VCluster) Connect(ctx context.Context) (*Cluster, error) {
	host, err := v.Kind.Connect(ctx)
	if err != nil {
		return nil, err
	}
	lp, err := v.vcProvider(ctx, host, nil, nil)
	if err != nil {
		return nil, err
	}
	if _, err = lp.Lookup(ctx, v.ref()); errors.Is(err, cluster.ErrNotFound) {
		return nil, ErrNotRunning
	} else if err != nil {
		return nil, err
	}
	return v.open(ctx, host, false)
}

// Bindings implements Target. Under a provider's publish: loadBalancer the
// address is read from the vcluster's own Service: on the host it is synced
// under another name (vcluster.HostName), and the vcluster copies the
// controller's status back to it (#120). The port proxy is the kind
// target's, as without the key.
func (v *VCluster) Bindings(ctx context.Context) ([]Binding, error) {
	if v.keys.lb == nil {
		return v.Kind.Bindings(ctx)
	}
	c, err := v.Connect(ctx)
	if errors.Is(err, ErrNotRunning) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return lbBindings(ctx, c.Config, c.Namespace, v.keys.lb.Name)
}

// connectVCluster opens the vcluster through the provider (which starts the
// API proxy), writes its kubeconfig with the context renamed, and connects.
// With waitReady, it waits until the vcluster serves its default
// namespace's service account, which is when a pod can first be created.
func (v *VCluster) connectVCluster(
	ctx context.Context,
	p cluster.Provider,
	host *Cluster,
	waitReady bool,
) (*Cluster, error) {
	s, err := p.Open(ctx, v.ref())
	if errors.Is(err, cluster.ErrNotFound) {
		return nil, ErrNotRunning
	}
	if err != nil {
		return nil, err
	}
	defer s.Close() //nolint:errcheck // a session holds nothing to flush
	kc, err := s.Kubeconfig(ctx)
	if err != nil {
		return nil, err
	}
	server, err := kubeconfigServer(kc)
	if err != nil {
		return nil, fmt.Errorf("vcluster %s: %w", v.vcName(), err)
	}
	raw, err := vclusterKubeconfig(kc, server, v.vcContext())
	if err != nil {
		return nil, fmt.Errorf("vcluster %s: %w", v.vcName(), err)
	}
	if werr := writeFileAtomic(v.vcKubeconfig(), raw); werr != nil {
		return nil, werr
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(raw)
	if err != nil {
		return nil, err
	}
	hostRef := *host
	hostRef.Namespace = v.hostNamespace()
	c := &Cluster{
		Config: cfg, Namespace: compose.DNSName(v.project),
		Kubeconfig: v.vcKubeconfig(), Context: v.vcContext(), Host: &hostRef, VCluster: v.vcName(),
	}
	if waitReady {
		if err = waitVClusterReady(ctx, c); err != nil {
			return nil, fmt.Errorf("vcluster %s: %w", v.vcName(), err)
		}
	}
	return c, nil
}

// kubeconfigServer is the server the kubeconfig's one cluster dials.
func kubeconfigServer(raw []byte) (string, error) {
	cfg, err := clientcmd.Load(raw)
	if err != nil {
		return "", err
	}
	for _, c := range cfg.Clusters {
		return c.Server, nil
	}
	return "", errors.New("its kubeconfig names no cluster")
}

// retireLegacy removes the vcluster kind-compose 0.16 and earlier installed
// for this project (Helm release vc in the project's namespace), which the
// provider's vcluster replaces: left running, its synced pods would hold
// the project's node ports. Its namespace is deleted only when kind-compose
// made it; otherwise the user is told what to remove. Named volumes live on
// the node, so they survive.
func (v *VCluster) retireLegacy(ctx context.Context, w io.Writer, host *Cluster) error {
	cs, err := kubernetes.NewForConfig(host.Config)
	if err != nil {
		return err
	}
	ns := compose.DNSName(v.project)
	rel, err := cs.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{LabelSelector: "owner=helm,name=" + legacyRelease})
	if err != nil || len(rel.Items) == 0 {
		return nil //nolint:nilerr // no namespace, or nothing to list: no legacy release
	}
	n, err := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if n.Labels[render.LabelManaged] != render.ManagedBy {
		return fmt.Errorf(
			"namespace %s holds the vcluster an earlier kind-compose installed (Helm release %s), and kind-compose did not create the namespace: remove the release (helm uninstall %s -n %s) and run up again",
			ns,
			legacyRelease,
			legacyRelease,
			ns,
		)
	}
	output.Progress(w, "Replacing vcluster %s with %s (named volumes are kept)", ns, v.hostNamespace())
	if err := removeContainer(ctx, v.apiProxy()); err != nil {
		return err
	}
	if err := cs.CoreV1().Namespaces().Delete(ctx, ns, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		_, gerr := cs.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
		return apierrors.IsNotFound(gerr), nil
	})
}

// removeContainer removes a container, if there is one.
func removeContainer(ctx context.Context, name string) error {
	if _, err := docker.Output(ctx, "rm", "--force", name); err != nil && !strings.Contains(err.Error(), "No such") {
		return err
	}
	return nil
}

// Down implements Target. The vcluster is kept like the namespace of a
// project without isolation; down -v deletes it, with its host namespace.
func (v *VCluster) Down(ctx context.Context, w io.Writer, req DownRequest) error {
	if req.Volumes {
		if req.DryRun {
			output.Progress(w, " ✔ VCluster %s  Removed", v.vcName())
		} else if err := v.remove(ctx, w); err != nil {
			return err
		}
	}
	return v.Kind.Down(ctx, w, req)
}

// remove deletes the vcluster, then the API proxy that fronted it.
func (v *VCluster) remove(ctx context.Context, w io.Writer) error {
	host, err := v.Kind.Connect(ctx)
	if errors.Is(err, ErrNotRunning) {
		return nil // Kind.Down says what a stopped cluster cannot do
	}
	if err != nil {
		return err
	}
	p, err := v.vcProvider(ctx, host, nil, nil)
	if err != nil {
		return err
	}
	switch err = p.Delete(ctx, v.ref()); {
	case errors.Is(err, cluster.ErrNotFound):
		return removeContainer(ctx, v.apiProxy())
	case err != nil:
		return err
	}
	if err := removeContainer(ctx, v.apiProxy()); err != nil {
		return err
	}
	output.Progress(w, " ✔ VCluster %s  Removed", v.vcName())
	if err := os.Remove(v.vcKubeconfig()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// vclusterKubeconfig is the kubeconfig vcluster wrote, pointed at server and
// with its one context renamed, so it never collides in a merged config.
func vclusterKubeconfig(raw []byte, server, contextName string) ([]byte, error) {
	if len(raw) == 0 {
		return nil, errors.New("its kubeconfig secret is empty")
	}
	cfg, err := clientcmd.Load(raw)
	if err != nil {
		return nil, err
	}
	if len(cfg.Contexts) != 1 {
		return nil, fmt.Errorf("its kubeconfig has %d contexts, want 1", len(cfg.Contexts))
	}
	for name, c := range cfg.Contexts {
		cl, ok := cfg.Clusters[c.Cluster]
		if !ok {
			return nil, fmt.Errorf("its context %s names no cluster", name)
		}
		cl.Server = server
		delete(cfg.Contexts, name)
		cfg.Contexts[contextName] = c
	}
	cfg.CurrentContext = contextName
	return clientcmd.Write(*cfg)
}

// waitVClusterReady waits until the vcluster's API answers and its default
// service account exists: a pod created before then is refused.
func waitVClusterReady(ctx context.Context, c *Cluster) error {
	cs, err := kubernetes.NewForConfig(c.Config)
	if err != nil {
		return err
	}
	var last error
	err = wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		_, last = cs.CoreV1().ServiceAccounts(metav1.NamespaceDefault).Get(ctx, "default", metav1.GetOptions{})
		return last == nil, nil
	})
	if err != nil && last != nil {
		return fmt.Errorf("API not ready: %w", last)
	}
	return err
}

// writeFileAtomic writes through a rename, so a reader never sees half a file.
func writeFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// apiNodePort is the vcluster Service's https node port.
func apiNodePort(svc *corev1.Service) int32 {
	for _, p := range svc.Spec.Ports {
		if p.Name == "https" {
			return p.NodePort
		}
	}
	return 0
}

// ensureAPIProxy runs the container that forwards a loopback port on this
// machine to the vcluster's node port, and returns that host port. One that
// runs for the same node port is kept, so the kubeconfig stays valid.
func (v *VCluster) ensureAPIProxy(ctx context.Context, nodePort int32) (string, error) {
	np := fmt.Sprint(nodePort)
	running, err := docker.Inspect(ctx, v.apiProxy())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return "", err
	}
	if running != nil && running.Labels[labelVCNodePort] == np {
		if running.State != docker.StateRunning {
			if _, err := docker.Output(ctx, "start", v.apiProxy()); err != nil {
				return "", err
			}
		}
		return v.apiProxyPort(ctx)
	}
	if running != nil {
		if _, err := docker.Output(ctx, "rm", "--force", v.apiProxy()); err != nil {
			return "", err
		}
	}
	if _, err := docker.Output(ctx,
		"run", "--detach", "--name", v.apiProxy(),
		"--network", kindNetwork, "--restart", "unless-stopped",
		flagLabel, labelCluster+"="+v.name, flagLabel, labelVCNodePort+"="+np,
		"--publish", "127.0.0.1::"+vclusterAPIPort,
		ProxyImage, "TCP-LISTEN:"+vclusterAPIPort+",fork,reuseaddr", "TCP:"+v.node()+":"+np,
	); err != nil {
		return "", fmt.Errorf("vcluster API proxy: %w", err)
	}
	return v.apiProxyPort(ctx)
}

func (v *VCluster) apiProxyPort(ctx context.Context) (string, error) {
	ports, err := docker.Ports(ctx, v.apiProxy())
	if err != nil {
		return "", err
	}
	for _, p := range ports {
		if p.ContainerPort == vclusterAPIPort+"/tcp" && p.HostPort != "" {
			return p.HostPort, nil
		}
	}
	return "", fmt.Errorf("vcluster API proxy %s publishes no port", v.apiProxy())
}
