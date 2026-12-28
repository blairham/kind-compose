// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package clusters

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/blairham/cluster-providers/existing"
	"github.com/blairham/cluster-providers/kind"
	kindawsconfig "github.com/blairham/kind-aws/addons/config"
	kindaws "github.com/blairham/kind-aws/provider"
	"github.com/blairham/stack-spec/backends"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/config"
)

// Translated is a kind-compose.yml target as the backend it runs as.
type Translated struct {
	Resolved *backends.Resolved
	// Name is the target's name, the backend's.
	Name string
}

// adopts reports a kind-aws file that adopts an existing cluster rather
// than describing one to make.
func adopts(path string) bool {
	raw, err := os.ReadFile(path) //nolint:gosec // the project's own file
	if err != nil {
		return false
	}
	var peek kindawsconfig.File
	return yaml.Unmarshal(raw, &peek) == nil && peek.Adopted()
}

// FromTarget translates a kind-compose.yml target into a backend: a kind
// target into the kind provider, a context target into the existing
// provider, and a kind-aws provider target into the kind-aws provider, or,
// when its file adopts a cluster by its context, into the existing provider
// with the file's data services. ok is false for a target no provider here
// can run (another provider plugin's). home is the home
// directory a shared kind cluster kind-compose makes mounts.
func FromTarget(name string, t config.Target, home func() (string, error)) (tr Translated, ok bool, err error) {
	res := &backends.Resolved{
		Backend:       backends.Value[string]{Value: name},
		Engine:        backends.Value[string]{Value: Engine},
		EngineOptions: backends.Value[any]{Value: &EngineOptions{VolumeSize: t.VolumeSize, StorageClass: t.StorageClass}},
	}
	block := &Block{Namespace: t.Namespace, Registry: t.Registry}
	if p := t.Publish; p != nil {
		block.Publish = &Publish{
			Annotations:       p.Annotations,
			Type:              p.Type,
			Name:              p.Name,
			LoadBalancerClass: p.LoadBalancerClass,
		}
	}
	switch {
	case t.Kind != nil:
		k := t.Kind
		opts := &kind.Options{NodeImage: k.NodeImage}
		block.Cluster, block.Create, block.Own = k.Name, k.Create, !k.Shared
		if k.Shared {
			// Never recreated, so it mounts the home directory for every
			// later project's binds, as kind-compose has always made one.
			if h, herr := home(); herr == nil && h != "" {
				opts.Mounts = append(opts.Mounts, kind.Mount{HostPath: h})
			}
		}
		res.Provider.Value, res.ProviderOptions.Value = kind.Name(), opts
		res.VCluster.Value = k.Isolation == config.IsolationVCluster
	case t.Context != "":
		kc := t.Kubeconfig
		if kc == "" {
			kc = DefaultKubeconfig(t.Context)
		}
		res.Provider.Value = existing.Name()
		res.ProviderOptions.Value = &existing.Options{Kubeconfig: kc, Context: t.Context}
	case t.Provider == kindaws.Name():
		opts := &kindaws.Options{Config: t.ProviderConfig}
		if adopts(t.ProviderConfig) {
			if err := adopted(name, t, res, block); err != nil {
				return Translated{}, false, err
			}
			break
		}
		if t.ProviderConfig != "" {
			// The plugin named the cluster after the file; the provider
			// names it by the ref, so the ref keeps that name and the
			// project finds the cluster it ran on.
			f, lerr := kindawsconfig.LoadWithEnv(t.ProviderConfig, os.Getenv)
			if lerr != nil {
				return Translated{}, false, fmt.Errorf("target %s: kind-aws config: %w", name, lerr)
			}
			block.Cluster = f.ClusterName()
		}
		res.Provider.Value, res.ProviderOptions.Value = kindaws.Name(), opts
		res.VCluster.Value = t.Isolation == config.IsolationVCluster
	default:
		return Translated{}, false, nil
	}
	res.Blocks = map[string]any{BlockName: block}
	return Translated{Resolved: res, Name: name}, true, nil
}

// DefaultKubeconfig is the file kubectl reads kubeContext from when no
// kubeconfig is named: the first file in KUBECONFIG that holds it, else
// the file kubectl itself writes to (KUBECONFIG's first existing file, or
// ~/.kube/config). The existing provider takes one absolute path, where a
// context target with no kubeconfig: read kubectl's whole merged set.
func DefaultKubeconfig(kubeContext string) string {
	for _, p := range clientcmd.NewDefaultClientConfigLoadingRules().GetLoadingPrecedence() {
		c, err := clientcmd.LoadFromFile(p)
		if err != nil {
			continue
		}
		if _, ok := c.Contexts[kubeContext]; ok {
			return p
		}
	}
	return clientcmd.NewDefaultPathOptions().GetDefaultFilename()
}

// adopted makes res the cluster a kind-aws file adopts by its context
// (context:, and kubeconfig: or kubectl's files): the existing provider,
// with the file's data services installed in the project's namespace, as
// kind-aws's target provider plugin installed them there. The cluster is never
// kind-compose's or kind-aws's to delete. A file that adopts a vcluster
// (vcluster:) is the existing provider on the vcluster's host
// (hostContext, and hostKubeconfig or kubectl's files) with the vcluster
// layer on it, in the file's hostNamespace, adopting the vcluster by its
// name; the project and its data services run inside it, and the vcluster
// is never deleted.
func adopted(name string, t config.Target, res *backends.Resolved, block *Block) error {
	raw, err := os.ReadFile(t.ProviderConfig) //nolint:gosec // the project's own file
	if err != nil {
		return fmt.Errorf("target %s: kind-aws config: %w", name, err)
	}
	var f kindawsconfig.File
	if err = yaml.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("target %s: kind-aws config: %w", name, err)
	}
	block.ServicesFile = t.ProviderConfig
	res.Provider.Value = existing.Name()
	if v := f.AdoptVCluster; v != nil {
		if v.Name == "" || v.HostContext == "" || v.HostNamespace == "" {
			return fmt.Errorf("target %s: kind-aws config %s: vcluster: needs name, hostContext and hostNamespace",
				name, t.ProviderConfig)
		}
		res.ProviderOptions.Value = &existing.Options{
			Kubeconfig: fileKubeconfig(t.ProviderConfig, v.HostKubeconfig, v.HostContext), Context: v.HostContext,
		}
		res.VCluster.Value = true
		res.VClusterOptions.Value = map[string]any{"namespace": v.HostNamespace}
		block.VCluster, block.Adopt = v.Name, true
		return nil
	}
	res.ProviderOptions.Value = &existing.Options{
		Kubeconfig: fileKubeconfig(t.ProviderConfig, f.AdoptKubeconfig, f.AdoptContext), Context: f.AdoptContext,
	}
	res.VCluster.Value = t.Isolation == config.IsolationVCluster
	return nil
}

// fileKubeconfig is a kind-aws file's kubeconfig: kc against the file's
// directory, or, when it names none, the kubectl file holding kubeContext.
func fileKubeconfig(file, kc, kubeContext string) string {
	switch {
	case kc == "":
		return DefaultKubeconfig(kubeContext)
	case !filepath.IsAbs(kc):
		return filepath.Join(filepath.Dir(file), kc)
	}
	return kc
}
