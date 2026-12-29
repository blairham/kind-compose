// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/stack-fragments/resolve"
	"github.com/blairham/stack-fragments/resolver/resolverv1"
	"google.golang.org/grpc"
	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/config"
)

const zookeeper = `apiVersion: stack-fragments/v1alpha1
kind: Fragment
name: zookeeper
inputs:
  tick_ms: {type: int, default: 2000}
stack:
  services:
    zookeeper:
      image: zookeeper:3.9
      environment:
        ZOO_TICK_TIME: "${input:tick_ms}"
      ports:
        - {name: client, container: 2181}
`

// inProcess is the resolver run in this process, as the plugin runs it,
// recording the request it was sent.
type inProcess struct {
	resolverv1.ResolverClient
	got *resolverv1.ResolveRequest
}

func (c *inProcess) Resolve(
	ctx context.Context, in *resolverv1.ResolveRequest, _ ...grpc.CallOption,
) (*resolverv1.ResolveResponse, error) {
	c.got = in
	res, err := resolve.Resolve(ctx, resolve.Options{}, resolve.Request{
		StackFile: in.GetStackFile(), LockFile: in.GetLockFile(), RepoRoot: in.GetRepoRoot(), Mode: resolve.Ensure,
	})
	if err != nil {
		return nil, err
	}
	out := &resolverv1.ResolveResponse{}
	for _, o := range res.Overlays {
		out.Overlays = append(out.Overlays, &resolverv1.Overlay{Name: o.Name, Content: o.Content})
	}
	return out, nil
}

func TestResolveStack(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("DOCKER_CONFIG", t.TempDir())
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("fragments/zookeeper/fragment.yaml", zookeeper)
	write("compose.yaml", "services:\n  app:\n    image: app\n")
	write("kind-compose.yml", `name: demo
targets:
  local: {kind: {}}
use:
  - source: self
    path: fragments/zookeeper
    with: {tick_ms: 3000}
`)
	f, err := config.Load(filepath.Join(dir, "kind-compose.yml"), dir)
	if err != nil {
		t.Fatal(err)
	}
	c := &inProcess{}
	s := &Stack{Client: func(context.Context) (resolverv1.ResolverClient, func(), error) {
		return c, func() {}, nil
	}}
	path, services, _, err := s.ResolveStack(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if c.got.GetStackFile() != f.Path || c.got.GetRepoRoot() != f.Dir ||
		c.got.GetLockFile() != filepath.Join(f.Dir, config.StackLockFile) ||
		c.got.GetMode() != resolverv1.Mode_MODE_ENSURE ||
		!filepath.IsAbs(c.got.GetHost().GetCacheDir()) {
		t.Errorf("request %v", c.got)
	}
	if strings.Join(services, ",") != "zookeeper" {
		t.Errorf("services %v", services)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the test's own output
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Environment map[string]string `json:"environment"`
			Image       string            `json:"image"`
		} `json:"services"`
	}
	if err = yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	zk := doc.Services["zookeeper"]
	if zk.Image != "zookeeper:3.9" || zk.Environment["ZOO_TICK_TIME"] != "3000" {
		t.Errorf("compose document:\n%s", b)
	}
}

func TestHostRequiresTheResolverOnlyForUse(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	file := filepath.Join(dir, "kind-compose.yml")
	if err := os.WriteFile(file, []byte("targets:\n  local: {kind: {}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Host(file, "", "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.Requires["blairham/stack/fragment-resolver/default"]; ok {
		t.Error("a project without use: requires the resolver")
	}
	use := "targets:\n  local: {kind: {}}\nuse:\n  - {source: self, path: x}\nrequires:\n  fragmentResolver: \"~0.1\"\n"
	if err = os.WriteFile(file, []byte(use), 0o600); err != nil {
		t.Fatal(err)
	}
	if h, err = Host(file, "", "dev", nil); err != nil {
		t.Fatal(err)
	}
	if got := h.Requires["blairham/stack/fragment-resolver/default"]; got != "~0.1" {
		t.Errorf("resolver constraint %q", got)
	}
}

// The lock sits in the project directory when one is given, not the
// working directory: --project-directory run from elsewhere (#177).
func TestHostLockFollowsTheProjectDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	project := t.TempDir()
	h, err := Host("", project, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(project, LockFile); h.LockPath != want {
		t.Errorf("lock at %s, want %s", h.LockPath, want)
	}
	// A project's kind-compose.yml is found from the project directory.
	if err = os.WriteFile(
		filepath.Join(project, "kind-compose.yml"),
		[]byte("requires:\n  providers:\n    blairham/kind-compose/provider/x: \"~0.1\"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if h, err = Host("", project, "dev", nil); err != nil {
		t.Fatal(err)
	}
	if got := h.Requires["blairham/kind-compose/provider/x"]; got != "~0.1" {
		t.Errorf("requires from the project's file: %q (all: %v)", got, h.Requires)
	}
}
