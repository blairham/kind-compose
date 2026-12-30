// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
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
	// installErr is what Install returns, as the plugin's refusal would.
	installErr error
	opened     []eksOptions
	calls      []string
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
	if a.f.installErr != nil {
		return nil, a.f.installErr
	}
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

// The eks add-on refuses an adopted cluster without cert-manager for a data
// service that serves TLS (servicesOnly installs nothing cluster-wide): up
// fails with the add-on's refusal intact, still a *cluster.UnsupportedError,
// naming the namespace, the cluster and what to install.
func TestBackendSurfacesTheServicesRefusal(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "kind-aws.yml")
	if err := os.WriteFile(file, []byte("context: c\nrds:\n- endpoint: db.abc123.us-east-1.rds.amazonaws.com\n"+
		"  engine: postgres\n  version: \"16\"\n  masterUsername: app\n  masterPassword: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := backendFixture(t, clusters.Block{Cluster: "c", Namespace: "shop", ServicesFile: file})
	eks := withEKS(t, b.rt)
	refusal := &cluster.UnsupportedError{
		Provider: clusters.EKSAddon,
		Op:       "cert-manager (a data service here serves TLS, from a CA cert-manager issues) missing",
	}
	eks.installErr = refusal
	_, err := b.Up(t.Context(), io.Discard, Requirements{})
	var ue *cluster.UnsupportedError
	if !errors.As(err, &ue) || *ue != *refusal {
		t.Fatalf("up error %v, want the add-on's refusal intact", err)
	}
	for _, want := range []string{refusal.Error(), "into shop", "fake cluster c", "install what is missing", "run up again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	// Any other failure is wrapped plainly.
	eks.installErr = errors.New("boom")
	if _, err = b.Up(t.Context(), io.Discard, Requirements{}); err == nil ||
		err.Error() != "installing the kind-aws data services into shop: boom" {
		t.Errorf("another install error: %v", err)
	}
}
