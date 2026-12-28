// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/blairham/cluster-providers/cluster"
	"github.com/blairham/stack-spec/backends"

	"github.com/blairham/kind-compose/internal/clusters"
)

// fakeLayerOptions are the fake vcluster layer's options: the file's host
// namespace arrives here.
type fakeLayerOptions struct {
	Namespace string `yaml:"namespace"`
}

// fakeLayer is a vcluster layer whose one vcluster exists, made by someone
// else, until it is adopted.
type fakeLayer struct {
	calls   *[]string
	options *fakeLayerOptions
	kc      []byte
	missing bool
}

func (*fakeLayer) Name() string { return cluster.VClusterLayer() }
func (*fakeLayer) Options() any { return &fakeLayerOptions{} }

func (l *fakeLayer) Open(context.Context, any, cluster.Settings) (cluster.Provider, error) {
	return nil, errors.New("the vcluster layer opens only on a host")
}

func (l *fakeLayer) OpenOn(
	_ context.Context, host cluster.Provider, hostRef cluster.Ref, options any, _ cluster.Settings,
) (cluster.Provider, error) {
	*l.calls = append(*l.calls, "layer on "+host.Name()+" "+hostRef.Name)
	l.options, _ = options.(*fakeLayerOptions)
	return &fakeVClusters{l: l}, nil
}

type fakeVClusters struct {
	l *fakeLayer
	cluster.NoGrants
}

func (*fakeVClusters) Name() string { return cluster.VClusterLayer() }

func (p *fakeVClusters) call(s string) { *p.l.calls = append(*p.l.calls, s) }

func (p *fakeVClusters) Lookup(_ context.Context, ref cluster.Ref) (*cluster.Info, error) {
	p.call("vc lookup " + ref.Name)
	if p.l.missing {
		return nil, &cluster.NotFoundError{Provider: "vcluster", Ref: ref}
	}
	return &cluster.Info{Ref: ref, Provider: "vcluster", Owner: "someone"}, nil
}

func (p *fakeVClusters) Ensure(_ context.Context, req cluster.Request) (*cluster.Info, error) {
	if req.Adopt {
		p.call("vc adopt " + req.Ref.Name)
	} else {
		p.call("vc ensure " + req.Ref.Name)
	}
	return &cluster.Info{Ref: req.Ref, Provider: "vcluster", Owner: clusters.Owner}, nil
}

func (p *fakeVClusters) Delete(_ context.Context, ref cluster.Ref) error {
	p.call("vc delete " + ref.Name)
	return nil
}

func (p *fakeVClusters) Open(_ context.Context, ref cluster.Ref) (cluster.Session, error) {
	p.call("vc open " + ref.Name)
	return fakeClusterSession{kubeconfig: p.l.kc}, nil
}

func (*fakeVClusters) Describe(context.Context, cluster.Ref) (*cluster.Description, error) {
	return &cluster.Description{}, nil
}

// A kind-aws file that adopts a vcluster runs the project inside it: the
// layer is opened on the host's provider with the file's host namespace,
// up adopts the vcluster by its name, the project is reached through the
// vcluster's session, and down -v never deletes the vcluster or the host.
func TestBackendRunsInAnAdoptedVCluster(t *testing.T) {
	t.Setenv("KIND_COMPOSE_STATE_DIR", t.TempDir())
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"major":"1","minor":"33","gitVersion":"v1.33.0"}`))
	}))
	t.Cleanup(api.Close)
	kc := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: " + api.URL + "}\n" +
		"contexts:\n- name: vc\n  context: {cluster: c, user: u}\nusers:\n- name: u\n  user: {token: x}\ncurrent-context: vc\n"
	calls := &[]string{}
	host := &fakeDriver{calls: calls, kubeconfig: []byte(kc), exists: true, owner: "someone"}
	layer := &fakeLayer{calls: calls, kc: []byte(kc)}
	reg := cluster.NewRegistry()
	for _, d := range []cluster.Driver{host, layer} {
		if err := reg.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	block := clusters.Block{VCluster: "shop-vc", Adopt: true}
	res := &backends.Resolved{
		Provider:        backends.Value[string]{Value: "fake"},
		VCluster:        backends.Value[bool]{Value: true},
		VClusterOptions: backends.Value[any]{Value: map[string]any{"namespace": "team-shop"}},
		Blocks:          map[string]any{clusters.BlockName: &block},
	}
	b, err := NewBackend("shop", res, testRuntime(t, reg), BackendOptions{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := b.inner.(*Remote); !ok {
		t.Fatalf("inner target %T, want *Remote", b.inner)
	}
	if want := "vcluster shop-vc on fake cluster kind-compose"; b.Describe() != want {
		t.Errorf("describe %q, want %q", b.Describe(), want)
	}
	if _, err = b.Up(t.Context(), io.Discard, Requirements{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"lookup ", "layer on fake ", "vc adopt shop-vc", "vc open shop-vc"}
	if !slices.Equal(*calls, want) {
		t.Errorf("up: %q, want %q", *calls, want)
	}
	if layer.options == nil || layer.options.Namespace != "team-shop" {
		t.Errorf("the layer's options %+v, want the file's host namespace", layer.options)
	}

	// Another command finds the vcluster without adopting it again.
	b2, err := NewBackend("shop", res, testRuntime(t, reg), BackendOptions{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	*calls = nil
	if _, err = b2.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*calls, "vc adopt shop-vc") || !slices.Contains(*calls, "vc lookup shop-vc") {
		t.Errorf("connect: %q", *calls)
	}
	if err = b2.Down(t.Context(), io.Discard, DownRequest{Volumes: true}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(*calls, "vc delete shop-vc") || slices.Contains(*calls, "delete ") {
		t.Errorf("down -v deleted what the file adopted: %q", *calls)
	}

	// A vcluster that is not there is not running: nothing is made.
	layer.missing = true
	b3, err := NewBackend("shop", res, testRuntime(t, reg), BackendOptions{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b3.Connect(t.Context()); !errors.Is(err, ErrNotRunning) {
		t.Errorf("connect to a missing vcluster: %v, want ErrNotRunning", err)
	}
}
