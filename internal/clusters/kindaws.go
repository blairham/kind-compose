// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package clusters

import (
	"fmt"
	"os"

	cpplugin "github.com/blairham/cluster-providers/plugin"
	"sigs.k8s.io/yaml"
)

// KindAWS is the kind-aws provider's name: a kind cluster shaped like EKS.
// It is a plugin, localcloud-io's (KindAWSPlugin), which the runtime asks
// for as cluster/provider/kind-aws.
const KindAWS = "kind-aws"

// KindAWSPlugin and EKSAddonPlugin are the plugins a kind-aws file runs
// through: the provider that makes the cluster, and the eks add-on that
// installs the file's data services into the project's namespace (with
// servicesOnly, so the cluster's own add-ons are the provider's alone).
const (
	KindAWSPlugin  = "localcloud-io/" + providerType + KindAWS
	EKSAddon       = "eks"
	EKSAddonPlugin = "localcloud-io/" + addonType + EKSAddon
)

// KindAWSOptions are the kind-aws provider plugin's options kind-compose
// reads and sets: the file, and what up adds to it.
type KindAWSOptions struct {
	Config      string   `json:"config,omitempty"`
	Mounts      []string `json:"mounts,omitempty"`
	ClusterOnly bool     `json:"clusterOnly,omitempty"`
}

// NewKindAWSOptions are the provider plugin's options holding o, unchecked:
// the plugin checks them when it is opened. A kind-compose.yml kind-aws
// target's options are made before the plugin is launched.
func NewKindAWSOptions(o KindAWSOptions) (*cpplugin.RawOptions, error) {
	return WithKindAWSOptions(cpplugin.NewRawOptions(nil), o)
}

// KindAWSOptionsOf reads what kind-compose needs from the kind-aws
// provider's options: a plugin's *plugin.RawOptions, or nil.
func KindAWSOptionsOf(v any) (KindAWSOptions, error) {
	var o KindAWSOptions
	raw, ok := v.(*cpplugin.RawOptions)
	if !ok || raw == nil {
		if v == nil {
			return o, nil
		}
		return o, fmt.Errorf("%s options are %T, want the plugin's", KindAWS, v)
	}
	b, err := raw.YAML()
	if err != nil || len(b) == 0 {
		return o, err
	}
	if err := yaml.Unmarshal(b, &o); err != nil {
		return KindAWSOptions{}, err
	}
	return o, nil
}

// WithKindAWSOptions is a copy of the provider's options v (a plugin's
// *plugin.RawOptions, or nil) with o's fields set over them: the config,
// clusterOnly when set, and the mounts when there are any. Every other
// option is kept, and v is not changed.
func WithKindAWSOptions(v any, o KindAWSOptions) (*cpplugin.RawOptions, error) {
	var out *cpplugin.RawOptions
	switch raw := v.(type) {
	case *cpplugin.RawOptions:
		if raw == nil {
			out = cpplugin.NewRawOptions(nil)
			break
		}
		out = cpplugin.NewRawOptions(raw.Schema())
		b, err := raw.YAML()
		if err != nil {
			return nil, err
		}
		if err := out.Set(b); err != nil {
			return nil, err
		}
	case nil:
		out = cpplugin.NewRawOptions(nil)
	default:
		return nil, fmt.Errorf("%s options are %T, want the plugin's", KindAWS, v)
	}
	b, err := yaml.Marshal(o)
	if err != nil {
		return nil, err
	}
	if err := out.Set(b); err != nil {
		return nil, err
	}
	return out, nil
}

// KindAWSFile is what kind-compose reads of a kind-aws.yml itself: the
// cluster's name, the cluster or vcluster it adopts, and whether it has
// data services. Everything else is the provider's and the eks add-on's
// to read and check.
type KindAWSFile struct {
	AdoptVCluster   *AdoptedVCluster `json:"vcluster,omitempty"`
	S3              any              `json:"s3,omitempty"`
	Name            string           `json:"name"`
	AdoptContext    string           `json:"context,omitempty"`
	AdoptKubeconfig string           `json:"kubeconfig,omitempty"`
	RDS             []any            `json:"rds,omitempty"`
	ElastiCache     []any            `json:"elasticache,omitempty"`
	MSK             []any            `json:"msk,omitempty"`
	MSKServerless   []any            `json:"mskServerless,omitempty"`
}

// AdoptedVCluster is a vcluster a kind-aws file adopts: its name, and its
// host cluster's context, kubeconfig and namespace.
type AdoptedVCluster struct {
	Name           string `json:"name"`
	HostContext    string `json:"hostContext"`
	HostKubeconfig string `json:"hostKubeconfig,omitempty"`
	HostNamespace  string `json:"hostNamespace"`
}

// ParseKindAWSFile reads raw, a kind-aws.yml, leniently: unknown keys are
// the provider's.
func ParseKindAWSFile(raw []byte) (*KindAWSFile, error) {
	var f KindAWSFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// ReadKindAWSFile reads the kind-aws.yml at path.
func ReadKindAWSFile(path string) (*KindAWSFile, []byte, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the project's own file
	if err != nil {
		return nil, nil, err
	}
	f, err := ParseKindAWSFile(raw)
	return f, raw, err
}

// Adopted reports a file that names an existing cluster (context: or
// kubeconfig:, beside which vcluster: names a vcluster on its host)
// instead of describing one to make.
func (f *KindAWSFile) Adopted() bool { return f.AdoptContext != "" || f.AdoptKubeconfig != "" }

// HasServices reports whether the file declares data services.
func (f *KindAWSFile) HasServices() bool {
	return len(f.RDS)+len(f.ElastiCache)+len(f.MSK)+len(f.MSKServerless) > 0 || f.S3 != nil
}
