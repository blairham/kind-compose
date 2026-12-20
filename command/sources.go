// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/blairham/plugin-registry/host"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/fragments"
	"github.com/blairham/kind-compose/internal/target"
	kcplugin "github.com/blairham/kind-compose/pkg/plugin"
)

// renderVerifyEnv, when set, renders even when the cache answers, and fails
// if the source plugin's answer has changed: a check that it is deterministic.
const renderVerifyEnv = "KIND_COMPOSE_RENDER_VERIFY"

// registrySources renders a project's fragments through the source plugin
// kind-compose.yml requires, with the fragments kind-compose.lock pins. It
// never pins a fragment: init and update do that.
type registrySources struct {
	host   func() (*host.Host, error)
	stderr io.Writer
}

// RenderFragments implements engine.FragmentRenderer.
func (r *registrySources) RenderFragments(ctx context.Context, f *config.File) (fragments.Result, error) {
	if len(f.Requires.Sources) != 1 {
		return fragments.Result{}, fmt.Errorf("fragments: render through one source plugin; requires.sources names %d",
			len(f.Requires.Sources))
	}
	h, err := r.host()
	if err != nil {
		return fragments.Result{}, err
	}
	addr := slices.Collect(maps.Keys(f.Requires.Sources))[0]
	bin, err := h.Plugin(ctx, addr)
	if err != nil {
		return fragments.Result{}, err
	}
	pluginDigest, err := target.FileDigest(bin)
	if err != nil {
		return fragments.Result{}, err
	}
	l, err := h.Lock()
	if err != nil {
		return fragments.Result{}, fmt.Errorf("fragments need kind-compose.lock; run kind-compose init: %w", err)
	}
	pins := make([]fragments.Pin, 0, len(l.Fragments))
	for _, k := range slices.Sorted(maps.Keys(l.Fragments)) {
		got, ferr := h.Fragment(ctx, k)
		if ferr != nil {
			return fragments.Result{}, ferr
		}
		e := l.Fragments[k]
		pins = append(pins, fragments.Pin{Address: k, Version: e.Version, Digest: string(e.Digest), Layer: got.Files})
	}
	req, err := fragments.Request(f, pins)
	if err != nil {
		return fragments.Result{}, err
	}
	dir, err := renderCacheDir()
	if err != nil {
		return fragments.Result{}, err
	}
	env := h.PluginEnv()
	return fragments.Renderer{
		Dir:          dir,
		PluginDigest: pluginDigest,
		Verify:       os.Getenv(renderVerifyEnv) != "",
		Open: func(ctx context.Context) (fragments.Client, func(), error) {
			s, oerr := kcplugin.OpenSource(ctx, bin, env, r.stderr)
			if oerr != nil {
				return nil, nil, oerr
			}
			return s, s.Close, nil
		},
	}.Render(ctx, req)
}

// renderCacheDir is $XDG_CACHE_HOME/kind-compose/renders, or the platform's
// user cache directory in its place.
func renderCacheDir() (string, error) {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		var err error
		if base, err = os.UserCacheDir(); err != nil {
			return "", errors.New("no cache directory for rendered fragments: set XDG_CACHE_HOME")
		}
	}
	return filepath.Join(base, config.Host, "renders"), nil
}
