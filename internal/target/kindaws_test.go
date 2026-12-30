// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"testing"

	"github.com/blairham/cluster-providers/addon"
	"github.com/blairham/cluster-providers/cluster"
	cpplugin "github.com/blairham/cluster-providers/plugin"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/clusters"
)

// kindAWSOptions are a kind-aws plugin's options holding o.
func kindAWSOptions(t *testing.T, o clusters.KindAWSOptions) *cpplugin.RawOptions {
	t.Helper()
	v, err := clusters.NewKindAWSOptions(o)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// fakeEKS stands in for the eks add-on plugin: its options are the
// plugin's raw ones, and each add-on it opens records them and what was
// done with it.
type fakeEKS struct {
	opened []eksOptions
	calls  []string
}

// eksOptions are the eks add-on's options as kind-compose sets them.
type eksOptions struct {
	Config       string `json:"config"`
	Namespace    string `json:"namespace"`
	ServicesOnly bool   `json:"servicesOnly"`
}

func (*fakeEKS) Name() string { return clusters.EKSAddon }
func (*fakeEKS) Options() any { return cpplugin.NewRawOptions(nil) }

func (f *fakeEKS) Open(_ context.Context, options any, _ cluster.Settings) (addon.Addon, error) {
	raw, ok := options.(*cpplugin.RawOptions)
	if !ok {
		return nil, &cluster.OptionsError{Provider: clusters.EKSAddon, Problems: []string{"not the plugin's options"}}
	}
	b, err := raw.YAML()
	if err != nil {
		return nil, err
	}
	var o eksOptions
	if err := yaml.Unmarshal(b, &o); err != nil {
		return nil, err
	}
	f.opened = append(f.opened, o)
	return &fakeEKSAddon{f: f, o: o}, nil
}

type fakeEKSAddon struct {
	f *fakeEKS
	o eksOptions
}

func (*fakeEKSAddon) Name() string { return clusters.EKSAddon }

func (a *fakeEKSAddon) Install(context.Context, cluster.Session) (*addon.Status, error) {
	a.f.calls = append(a.f.calls, "install "+a.o.Namespace)
	return &addon.Status{Installed: true, Ready: true}, nil
}

func (*fakeEKSAddon) Status(context.Context, cluster.Session) (*addon.Status, error) {
	return &addon.Status{}, nil
}

func (a *fakeEKSAddon) Uninstall(context.Context, cluster.Session) error {
	a.f.calls = append(a.f.calls, "uninstall "+a.o.Namespace)
	return nil
}

func (a *fakeEKSAddon) Outputs(context.Context) (*addon.Outputs, error) {
	return &addon.Outputs{Prefix: "KIND_AWS_", Values: map[string]string{"KIND_AWS_NAMESPACE": a.o.Namespace}}, nil
}

// withEKS registers a fake eks add-on with rt, as the plugin would be once
// launched, and returns it.
func withEKS(t *testing.T, rt *clusters.Runtime) *fakeEKS {
	t.Helper()
	f := &fakeEKS{}
	if err := rt.Addons.Register(f); err != nil {
		t.Fatal(err)
	}
	return f
}
