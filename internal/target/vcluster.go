// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/blairham/kind-compose/internal/compose"
	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
)

// The vcluster a project runs in: OSS, pinned, one Helm release per project
// in the project's namespace on the host.
const (
	VClusterVersion = "0.38.1"
	vclusterRepo    = "https://charts.loft.sh"
	vclusterChart   = "vcluster"
	vclusterRelease = "vc"
	vclusterAPIPort = "8443"
	labelVCNodePort = "kind-compose/vcluster-nodeport"
)

// VCluster runs a project in its own virtual cluster on a shared kind
// cluster: its CRDs, cluster-scoped objects and operators are its own, and
// network policy keeps other projects' pods out. Everything that happens on
// the node (images, named volumes, binds, the published-port proxy) is the
// kind target's, because the vcluster's pods run there; only the API the
// engine talks to is the vcluster's, reached through a proxy container like
// the port proxy, since a port-forward to it drops.
type VCluster struct {
	*Kind
}

// NewVCluster returns the vcluster target on a shared kind cluster.
func NewVCluster(k *Kind) (*VCluster, error) {
	if !k.shared {
		return nil, errors.New("isolation: vcluster needs a shared kind cluster (shared: true)")
	}
	return &VCluster{Kind: k}, nil
}

// Describe implements Target.
func (v *VCluster) Describe() string {
	return "vcluster " + v.hostNamespace() + " on kind cluster " + v.name
}

// hostNamespace holds the vcluster on the host: the project's name, as a
// project without isolation would use.
func (v *VCluster) hostNamespace() string { return compose.DNSName(v.project) }

func (v *VCluster) apiProxy() string { return v.name + "-" + compose.DNSName(v.project) + "-vc" }

func (v *VCluster) vcKubeconfig() string { return filepath.Join(v.dir, "vcluster.kubeconfig") }

func (v *VCluster) vcContext() string { return "vcluster-" + compose.DNSName(v.project) }

// Up implements Target: the kind cluster, then the vcluster in it.
func (v *VCluster) Up(ctx context.Context, w io.Writer, req Requirements) (*Cluster, error) {
	host, err := v.Kind.Up(ctx, w, req)
	if err != nil {
		return nil, err
	}
	if req.DryRun {
		return v.planUp(ctx, w, host)
	}
	if nsErr := v.ensureNamespace(ctx, host); nsErr != nil {
		return nil, nsErr
	}
	values, err := vclusterValues(ctx, host, v.keys.lb != nil)
	if err != nil {
		return nil, err
	}
	res, err := ensureVCluster(ctx, host, v.hostNamespace(), values, filepath.Join(v.dir, "helm"))
	if err != nil {
		return nil, err
	}
	if res != vclusterPresent {
		output.Progress(w, " ✔ VCluster %s  %s", v.hostNamespace(), res)
	}
	return v.connectVCluster(ctx, host, true)
}

// planUp is Up's dry run: a running vcluster is connected to, so the server
// judges the plan; a missing one is reported, and nothing more can be.
func (v *VCluster) planUp(ctx context.Context, w io.Writer, host *Cluster) (*Cluster, error) {
	installed, err := vclusterInstalled(host, v.hostNamespace())
	if err != nil {
		return nil, err
	}
	if !installed {
		output.Progress(w, "Creating vcluster %s", v.hostNamespace())
		return nil, ErrNotRunning
	}
	return v.connectVCluster(ctx, host, false)
}

// Connect implements Target.
func (v *VCluster) Connect(ctx context.Context) (*Cluster, error) {
	host, err := v.Kind.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(v.vcKubeconfig()); errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotRunning
	}
	return v.connectVCluster(ctx, host, false)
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

// ensureNamespace creates the host namespace labeled as kind-compose's, so
// down -v may delete it; one that exists without the label is used as it
// is and never deleted.
func (v *VCluster) ensureNamespace(ctx context.Context, host *Cluster) error {
	cs, err := kubernetes.NewForConfig(host.Config)
	if err != nil {
		return err
	}
	_, err = cs.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: v.hostNamespace(), Labels: map[string]string{render.LabelManaged: render.ManagedBy},
	}}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

// connectVCluster makes sure the API proxy runs, writes the vcluster's
// kubeconfig pointed at it, and connects. With wait, it waits until the
// vcluster serves its default namespace's service account, which is when a
// pod can first be created.
func (v *VCluster) connectVCluster(ctx context.Context, host *Cluster, waitReady bool) (*Cluster, error) {
	hostCS, err := kubernetes.NewForConfig(host.Config)
	if err != nil {
		return nil, err
	}
	svc, err := hostCS.CoreV1().Services(v.hostNamespace()).Get(ctx, vclusterRelease, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, ErrNotRunning
	}
	if err != nil {
		return nil, err
	}
	nodePort := apiNodePort(svc)
	if nodePort == 0 {
		return nil, fmt.Errorf("vcluster %s: its Service has no https node port", v.hostNamespace())
	}
	hostPort, err := v.ensureAPIProxy(ctx, nodePort)
	if err != nil {
		return nil, err
	}
	secret, err := hostCS.CoreV1().Secrets(v.hostNamespace()).Get(ctx, "vc-"+vclusterRelease, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if !waitReady {
			return nil, ErrNotRunning
		}
		secret, err = waitForSecret(ctx, hostCS, v.hostNamespace(), "vc-"+vclusterRelease)
	}
	if err != nil {
		return nil, err
	}
	raw, err := vclusterKubeconfig(
		secret.Data["config"],
		"https://"+net.JoinHostPort("127.0.0.1", hostPort),
		v.vcContext(),
	)
	if err != nil {
		return nil, fmt.Errorf("vcluster %s: %w", v.hostNamespace(), err)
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
		Kubeconfig: v.vcKubeconfig(), Context: v.vcContext(), Host: &hostRef,
	}
	if waitReady {
		if err = waitVClusterReady(ctx, c); err != nil {
			return nil, fmt.Errorf("vcluster %s: %w", v.hostNamespace(), err)
		}
	}
	return c, nil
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
	existing, err := docker.Inspect(ctx, v.apiProxy())
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return "", err
	}
	if existing != nil && existing.Labels[labelVCNodePort] == np {
		if existing.State != docker.StateRunning {
			if _, err := docker.Output(ctx, "start", v.apiProxy()); err != nil {
				return "", err
			}
		}
		return v.apiProxyPort(ctx)
	}
	if existing != nil {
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

func waitForSecret(ctx context.Context, cs kubernetes.Interface, ns, name string) (*corev1.Secret, error) {
	var s *corev1.Secret
	err := wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		var err error
		s, err = cs.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
		return err == nil, nil
	})
	if err != nil {
		return nil, fmt.Errorf("vcluster kubeconfig secret %s/%s: %w", ns, name, err)
	}
	return s, nil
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

// Down implements Target. The vcluster is kept like the namespace of a
// project without isolation; down -v uninstalls it and deletes its host
// namespace, if kind-compose created it.
func (v *VCluster) Down(ctx context.Context, w io.Writer, req DownRequest) error {
	if req.Volumes {
		if req.DryRun {
			output.Progress(w, " ✔ VCluster %s  Removed", v.hostNamespace())
		} else if err := v.remove(ctx, w); err != nil {
			return err
		}
	}
	return v.Kind.Down(ctx, w, req)
}

// remove uninstalls the vcluster, deletes the host namespace if it is
// kind-compose's, and removes the API proxy.
func (v *VCluster) remove(ctx context.Context, w io.Writer) error {
	if _, err := docker.Output(
		ctx,
		"rm",
		"--force",
		v.apiProxy(),
	); err != nil &&
		!strings.Contains(err.Error(), "No such") {
		return err
	}
	host, err := v.Kind.Connect(ctx)
	if errors.Is(err, ErrNotRunning) {
		return nil // Kind.Down says what a stopped cluster cannot do
	}
	if err != nil {
		return err
	}
	removed, err := uninstallVCluster(host, v.hostNamespace())
	if err != nil {
		return err
	}
	if removed {
		output.Progress(w, " ✔ VCluster %s  Removed", v.hostNamespace())
	}
	cs, err := kubernetes.NewForConfig(host.Config)
	if err != nil {
		return err
	}
	ns, err := cs.CoreV1().Namespaces().Get(ctx, v.hostNamespace(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if ns.Labels[render.LabelManaged] != render.ManagedBy {
		return nil
	}
	if err := cs.CoreV1().
		Namespaces().
		Delete(ctx, ns.Name, metav1.DeleteOptions{}); err != nil &&
		!apierrors.IsNotFound(err) {
		return err
	}
	output.Progress(w, " ✔ Namespace %s  Removed", ns.Name)
	return nil
}
