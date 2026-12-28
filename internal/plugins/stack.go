// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/plugin-registry/launch"
	"github.com/blairham/stack-fragments/resolver"
	"github.com/blairham/stack-fragments/resolver/resolverv1"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/stackmap"
)

// Overlay is one resolved stack fragment, rendered as a stack-spec overlay.
type Overlay struct {
	Name    string
	Content []byte
}

// Stack resolves kind-compose.yml's use: through the stack fragment
// resolver plugin (github.com/blairham/stack-fragments), which reads the
// file itself and keeps config.StackLockFile beside it.
type Stack struct {
	Host   func() (*host.Host, error)
	Stderr io.Writer
	// Client, when set, is the resolver in place of the plugin the host
	// resolves and launches. Tests set it.
	Client func(ctx context.Context) (resolverv1.ResolverClient, func(), error)
}

// client is the resolver: the plugin kind-compose.lock pins, launched.
func (s *Stack) client(ctx context.Context) (resolverv1.ResolverClient, func(), error) {
	if s.Client != nil {
		return s.Client(ctx)
	}
	h, err := s.Host()
	if err != nil {
		return nil, nil, err
	}
	bin, err := h.Plugin(ctx, resolver.Address)
	if err != nil {
		return nil, nil, err
	}
	return s.launch(ctx, bin, h.PluginEnv())
}

// Resolve resolves f's uses, pinning any the lock lacks, and returns their
// overlays in merge order with what the lock gained or changed.
func (s *Stack) Resolve(ctx context.Context, f *config.File) ([]Overlay, []string, error) {
	hostMsg, err := resolverHost()
	if err != nil {
		return nil, nil, err
	}
	c, closeFn, err := s.client(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer closeFn()
	resp, err := c.Resolve(ctx, &resolverv1.ResolveRequest{
		Host:      hostMsg,
		StackFile: f.Path,
		LockFile:  filepath.Join(f.Dir, config.StackLockFile),
		RepoRoot:  f.Dir,
		Mode:      resolverv1.Mode_MODE_ENSURE,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("stack fragments: %w", resolver.Err(err))
	}
	out := make([]Overlay, 0, len(resp.GetOverlays()))
	for _, o := range resp.GetOverlays() {
		out = append(out, Overlay{Name: o.GetName(), Content: o.GetContent()})
	}
	var changes []string
	for _, ch := range resp.GetChanges() {
		from, to := ch.GetFrom().GetVersion(), ch.GetTo().GetVersion()
		switch {
		case ch.GetFrom() == nil:
			changes = append(changes, fmt.Sprintf("%s: locked %s", ch.GetKey(), to))
		case ch.GetTo() == nil:
			changes = append(changes, fmt.Sprintf("%s: unlocked %s", ch.GetKey(), from))
		default:
			changes = append(changes, fmt.Sprintf("%s: %s -> %s", ch.GetKey(), from, to))
		}
	}
	return out, changes, nil
}

func (s *Stack) launch(ctx context.Context, path string, env []string) (resolverv1.ResolverClient, func(), error) {
	m := launch.New(launch.Options{Host: config.Host, Stderr: s.Stderr})
	p, err := m.Launch(ctx, resolver.Spec(resolver.Address, path, env))
	if err != nil {
		return nil, nil, err
	}
	c, err := resolver.Open(p)
	if err != nil {
		m.Close()
		return nil, nil, err
	}
	return c, m.Close, nil
}

// resolverHost is what the resolver takes from kind-compose: its cache,
// $XDG_CACHE_HOME/kind-compose/fragments, and docker's credentials file
// when there is one. Registry credentials otherwise come from the
// environment the plugin inherits (resolver.EnvRegistryUsername).
func resolverHost() (*resolverv1.Host, error) {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		var err error
		if base, err = os.UserCacheDir(); err != nil {
			return nil, errors.New("no cache directory for stack fragments: set XDG_CACHE_HOME")
		}
	}
	cache, err := filepath.Abs(filepath.Join(base, config.Host, "fragments"))
	if err != nil {
		return nil, err
	}
	return &resolverv1.Host{CacheDir: cache, DockerConfig: dockerConfig()}, nil
}

// dockerConfig is docker's config.json ($DOCKER_CONFIG, else ~/.docker), or
// empty when it does not exist.
func dockerConfig() string {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".docker")
	}
	p, err := filepath.Abs(filepath.Join(dir, "config.json"))
	if err != nil {
		return ""
	}
	if _, err := os.Stat(p); err != nil { //nolint:gosec // docker's own config file, by its documented location
		return ""
	}
	return p
}

// ResolveStack implements engine.StackResolver: Resolve, merged and mapped
// onto compose by stackmap, under $XDG_CACHE_HOME/kind-compose/stacks.
func (s *Stack) ResolveStack(ctx context.Context, f *config.File) (string, []string, []string, error) {
	overlays, changes, err := s.Resolve(ctx, f)
	if err != nil {
		return "", nil, nil, err
	}
	hm, err := resolverHost()
	if err != nil {
		return "", nil, nil, err
	}
	dir := filepath.Join(filepath.Dir(hm.GetCacheDir()), "stacks")
	in := make([]stackmap.Overlay, 0, len(overlays))
	for _, o := range overlays {
		in = append(in, stackmap.Overlay(o))
	}
	path, services, err := stackmap.Overlays(ctx, dir, in)
	if err != nil {
		return "", nil, nil, err
	}
	return path, services, changes, nil
}
