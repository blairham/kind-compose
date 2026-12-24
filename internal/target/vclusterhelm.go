// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"helm.sh/helm/v4/pkg/action"
	ci "helm.sh/helm/v4/pkg/chart"
	"helm.sh/helm/v4/pkg/chart/loader"
	"helm.sh/helm/v4/pkg/cli"
	"helm.sh/helm/v4/pkg/kube"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	rv1 "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage/driver"
	"k8s.io/client-go/discovery"

	"github.com/blairham/kind-compose/internal/docker"
)

// What ensureVCluster did.
type vclusterResult string

const (
	vclusterPresent  vclusterResult = "Running"
	vclusterCreated  vclusterResult = "Created"
	vclusterUpgraded vclusterResult = "Recreated"
)

const (
	vclusterTimeout = 5 * time.Minute
	keyEnabled      = "enabled"
)

// errNoRelease is release's answer when ns holds none.
var errNoRelease = errors.New("no vcluster release")

// The vcluster's own resource quota. Its API Service is a NodePort with two
// ports (the API and the stand-in kubelet), and the quota covers the host
// namespace it lives in, so the default of none refuses the vcluster itself.
var vclusterQuota = map[string]any{
	"services.nodeports":     32,
	"services.loadbalancers": 0,
	"count/pods":             100,
}

// vclusterValues are the chart values for a project's vcluster on host.
//
// Network policy is on, so another project's pods cannot reach this one's.
// Two holes are opened in it: ingress from the kind network, which is where
// published ports arrive (the proxy forwards to a node port, and the node
// reaches the pod from its own address, outside the pods' range); and
// egress to a Prometheus in the host's monitoring namespace, which chaos-lab
// reads container usage from. kube-dns and the vcluster's control plane are
// allowed by the chart itself.
func vclusterValues(ctx context.Context, host *Cluster, loadBalanced bool) (map[string]any, error) {
	subnets, err := kindSubnets(ctx)
	if err != nil {
		return nil, err
	}
	v := vclusterValuesFor(subnets, hasMetricsAPI(host))
	if loadBalanced {
		allowLoadBalancer(v)
	}
	return v, nil
}

// allowLoadBalancer raises the quota's services.loadbalancers from none to
// one, for a provider's publish: loadBalancer (#120): the one Service syncs
// to the host namespace the quota covers, and is refused there otherwise.
// Only then, so a vcluster without it keeps the values it was installed
// with and is not upgraded.
func allowLoadBalancer(values map[string]any) {
	if quota := valuesQuota(values); quota != nil {
		quota["services.loadbalancers"] = 1
	}
}

// valuesQuota is the resource quota in vclusterValuesFor's values, or nil.
func valuesQuota(values map[string]any) map[string]any {
	policies, ok := values["policies"].(map[string]any)
	if !ok {
		return nil
	}
	rq, ok := policies["resourceQuota"].(map[string]any)
	if !ok {
		return nil
	}
	if quota, ok := rq["quota"].(map[string]any); ok {
		return quota
	}
	return nil
}

// vclusterValuesFor is vclusterValues for the kind network's subnets, with
// the metrics server when the host serves the metrics API.
func vclusterValuesFor(subnets []string, metrics bool) map[string]any {
	var ingress []any
	for _, s := range subnets {
		ingress = append(ingress, map[string]any{"from": []any{map[string]any{"ipBlock": map[string]any{"cidr": s}}}})
	}
	v := map[string]any{
		"controlPlane": map[string]any{
			"statefulSet": map[string]any{"image": map[string]any{"repository": "loft-sh/vcluster-oss"}},
			"service":     map[string]any{"spec": map[string]any{"type": "NodePort"}},
		},
		"policies": map[string]any{
			"networkPolicy": map[string]any{
				keyEnabled: true,
				"workload": map[string]any{
					"ingress": ingress,
					"egress": []any{map[string]any{
						"to": []any{map[string]any{
							"namespaceSelector": map[string]any{
								"matchLabels": map[string]any{"kubernetes.io/metadata.name": "monitoring"},
							},
							"podSelector": map[string]any{"matchLabels": map[string]any{"app": "prometheus"}},
						}},
						"ports": []any{map[string]any{"port": 9090, "protocol": "TCP"}},
					}},
				},
			},
			"resourceQuota": map[string]any{keyEnabled: true, "quota": maps.Clone(vclusterQuota)},
			"limitRange":    map[string]any{keyEnabled: true},
		},
		// A pod runs as its own ServiceAccount's copy on the host, so a target
		// provider can grant it Pod Identity there (vcluster.HostName).
		"sync": map[string]any{"toHost": map[string]any{"serviceAccounts": map[string]any{keyEnabled: true}}},
	}
	if metrics {
		v["integrations"] = map[string]any{"metricsServer": map[string]any{keyEnabled: true}}
	}
	return v
}

// kindSubnets are the kind docker network's IPv4 and IPv6 subnets.
func kindSubnets(ctx context.Context) ([]string, error) {
	out, err := docker.Output(ctx, "network", "inspect", kindNetwork,
		"--format", "{{range .IPAM.Config}}{{.Subnet}} {{end}}")
	if err != nil {
		return nil, fmt.Errorf("the kind network's subnets: %w", err)
	}
	var subnets []string
	for s := range strings.FieldsSeq(string(out)) {
		if _, _, err := net.ParseCIDR(s); err == nil {
			subnets = append(subnets, s)
		}
	}
	if len(subnets) == 0 {
		return nil, errors.New("the kind network has no subnet")
	}
	return subnets, nil
}

// hasMetricsAPI is whether the host serves metrics.k8s.io, so the vcluster
// can pass `kubectl top` through to it.
func hasMetricsAPI(host *Cluster) bool {
	dc, err := discovery.NewDiscoveryClientForConfig(host.Config)
	if err != nil {
		return false
	}
	_, err = dc.ServerResourcesForGroupVersion("metrics.k8s.io/v1beta1")
	return err == nil
}

// helmConfig is Helm's client for the host, with its chart cache under
// cacheDir, never the user's Helm config.
func helmConfig(host *Cluster, ns, cacheDir string) (*action.Configuration, *cli.EnvSettings, error) {
	if host.Context == "" {
		return nil, nil, errors.New("vcluster: no kube context; refusing to use the current one")
	}
	settings := cli.New()
	settings.KubeConfig, settings.KubeContext = host.Kubeconfig, host.Context
	if cacheDir != "" {
		settings.RepositoryConfig = filepath.Join(cacheDir, "repositories.yaml")
		settings.RepositoryCache = filepath.Join(cacheDir, "repository")
		settings.RegistryConfig = filepath.Join(cacheDir, "registry.json")
		if err := os.MkdirAll(settings.RepositoryCache, 0o750); err != nil {
			return nil, nil, err
		}
	}
	settings.SetNamespace(ns)
	cfg := action.NewConfiguration()
	if err := cfg.Init(settings.RESTClientGetter(), ns, "secret"); err != nil {
		return nil, nil, fmt.Errorf("helm on %s: %w", host.Context, err)
	}
	return cfg, settings, nil
}

// release is the vcluster release in ns, or errNoRelease.
func release(cfg *action.Configuration) (*rv1.Release, error) {
	rel, err := action.NewGet(cfg).Run(vclusterRelease)
	if errors.Is(err, driver.ErrReleaseNotFound) {
		return nil, errNoRelease
	}
	if err != nil {
		return nil, err
	}
	r, ok := rel.(*rv1.Release)
	if !ok {
		return nil, fmt.Errorf("unexpected release type %T", rel)
	}
	return r, nil
}

// vclusterInstalled is whether ns holds a deployed vcluster.
func vclusterInstalled(host *Cluster, ns string) (bool, error) {
	cfg, _, err := helmConfig(host, ns, "")
	if err != nil {
		return false, err
	}
	r, err := release(cfg)
	if errors.Is(err, errNoRelease) {
		return false, nil
	}
	return err == nil && r.Info != nil && r.Info.Status == rcommon.StatusDeployed, err
}

// ensureVCluster installs the pinned vcluster in ns with values, upgrades
// one that runs another version or other values, and leaves one that
// matches alone.
func ensureVCluster(
	ctx context.Context,
	host *Cluster,
	ns string,
	values map[string]any,
	cacheDir string,
) (vclusterResult, error) {
	cfg, settings, err := helmConfig(host, ns, cacheDir)
	if err != nil {
		return "", err
	}
	r, err := release(cfg)
	if errors.Is(err, errNoRelease) {
		r, err = nil, nil
	}
	if err != nil {
		return "", fmt.Errorf("vcluster release in %s: %w", ns, err)
	}
	if upToDate(r, values) {
		return vclusterPresent, nil
	}
	ch, err := vclusterChartFor(settings)
	if err != nil {
		return "", err
	}
	if r == nil {
		in := action.NewInstall(cfg)
		in.ReleaseName, in.Namespace = vclusterRelease, ns
		in.WaitStrategy, in.Timeout = kube.StatusWatcherStrategy, vclusterTimeout
		if _, err := in.RunWithContext(ctx, ch, values); err != nil {
			return "", fmt.Errorf("vcluster %s: install in %s: %w", VClusterVersion, ns, err)
		}
		return vclusterCreated, nil
	}
	up := action.NewUpgrade(cfg)
	up.Namespace = ns
	up.WaitStrategy, up.Timeout = kube.StatusWatcherStrategy, vclusterTimeout
	if _, err := up.RunWithContext(ctx, vclusterRelease, ch, values); err != nil {
		return "", fmt.Errorf("vcluster %s: upgrade in %s: %w", VClusterVersion, ns, err)
	}
	return vclusterUpgraded, nil
}

// upToDate is whether r is the pinned vcluster, deployed with values.
func upToDate(r *rv1.Release, values map[string]any) bool {
	return r != nil && r.Info != nil && r.Info.Status == rcommon.StatusDeployed && r.Chart != nil &&
		r.Chart.Metadata != nil && r.Chart.Metadata.Version == VClusterVersion && sameValues(r.Config, values)
}

// vclusterChartFor fetches the pinned chart into settings' cache and loads it.
func vclusterChartFor(settings *cli.EnvSettings) (ci.Charter, error) {
	locate := action.ChartPathOptions{RepoURL: vclusterRepo, Version: VClusterVersion}
	path, err := locate.LocateChart(vclusterChart, settings)
	if err != nil {
		return nil, fmt.Errorf("vcluster %s: fetch chart: %w", VClusterVersion, err)
	}
	ch, err := loader.Load(path)
	if err != nil {
		return nil, fmt.Errorf("vcluster %s: load chart: %w", VClusterVersion, err)
	}
	return ch, nil
}

// sameValues compares a release's stored values with ours. Helm stores
// them decoded from JSON, so ours go through the same round trip first.
func sameValues(stored, want map[string]any) bool {
	return reflect.DeepEqual(normalize(stored), normalize(want))
}

func normalize(m map[string]any) any {
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

// uninstallVCluster removes the vcluster release in ns; false if there was
// none.
func uninstallVCluster(host *Cluster, ns string) (bool, error) {
	cfg, _, err := helmConfig(host, ns, "")
	if err != nil {
		return false, err
	}
	if _, err = release(cfg); errors.Is(err, errNoRelease) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	// Not waiting for the deletes: the caller deletes the namespace next,
	// and the watcher was seen to wait on deletes that had finished.
	un := action.NewUninstall(cfg)
	un.WaitStrategy, un.Timeout = kube.HookOnlyStrategy, time.Minute
	if _, err := un.Run(vclusterRelease); err != nil {
		return false, fmt.Errorf("vcluster: uninstall in %s: %w", ns, err)
	}
	return true, nil
}
