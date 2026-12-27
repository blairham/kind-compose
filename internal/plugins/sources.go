// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	kcplugin "github.com/blairham/kind-compose/pkg/plugin"
	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// renderVerifyEnv, when set, renders even when the cache answers, and fails
// if the source plugin's answer has changed: a check that it is deterministic.
const renderVerifyEnv = "KIND_COMPOSE_RENDER_VERIFY"

// Sources renders a project's fragments through the source plugin
// kind-compose.yml requires, with the fragments kind-compose.lock pins. It
// never pins a fragment: init and update do that.
type Sources struct {
	Host   func() (*host.Host, error)
	Stderr io.Writer
}

// sourcePlugin is the source plugin a project renders through.
type sourcePlugin struct {
	path, digest string
	env          []string
}

// plugin resolves the one source plugin f requires.
func (r *Sources) plugin(ctx context.Context, h *host.Host, f *config.File) (sourcePlugin, error) {
	if len(f.Requires.Sources) != 1 {
		return sourcePlugin{}, fmt.Errorf("fragments render through one source plugin; requires.sources names %d",
			len(f.Requires.Sources))
	}
	addr := slices.Collect(maps.Keys(f.Requires.Sources))[0]
	bin, err := h.Plugin(ctx, addr)
	if err != nil {
		return sourcePlugin{}, err
	}
	d, err := fileDigest(bin)
	if err != nil {
		return sourcePlugin{}, err
	}
	return sourcePlugin{path: bin, digest: d, env: h.PluginEnv()}, nil
}

func (r *Sources) open(ctx context.Context, p sourcePlugin) (*kcplugin.Source, error) {
	return kcplugin.OpenSource(ctx, p.path, p.env, r.Stderr)
}

// pins are every fragment kind-compose.lock pins, with their layers fetched
// when this machine lacks them.
func pins(ctx context.Context, h *host.Host) ([]fragments.Pin, error) {
	l, err := h.Lock()
	if err != nil {
		return nil, fmt.Errorf("fragments need kind-compose.lock; run kind-compose init: %w", err)
	}
	out := make([]fragments.Pin, 0, len(l.Fragments))
	for _, k := range slices.Sorted(maps.Keys(l.Fragments)) {
		got, ferr := h.Fragment(ctx, k)
		if ferr != nil {
			return nil, ferr
		}
		e := l.Fragments[k]
		out = append(out, fragments.Pin{Address: k, Version: e.Version, Digest: string(e.Digest), Layer: got.Files})
	}
	return out, nil
}

// RenderFragments implements engine.FragmentRenderer.
func (r *Sources) RenderFragments(
	ctx context.Context,
	f *config.File,
	cli fragments.CLI,
	svc fragments.Services,
) (fragments.Result, error) {
	h, err := r.Host()
	if err != nil {
		return fragments.Result{}, err
	}
	p, err := r.plugin(ctx, h, f)
	if err != nil {
		return fragments.Result{}, err
	}
	ps, err := pins(ctx, h)
	if err != nil {
		return fragments.Result{}, err
	}
	req, err := fragments.Request(f, ps, cli, svc)
	if err != nil {
		return fragments.Result{}, err
	}
	dir, err := renderCacheDir()
	if err != nil {
		return fragments.Result{}, err
	}
	return fragments.Renderer{
		Dir:          dir,
		PluginDigest: p.digest,
		Verify:       os.Getenv(renderVerifyEnv) != "",
		Open: func(ctx context.Context) (fragments.Client, func(), error) {
			s, oerr := r.open(ctx, p)
			if oerr != nil {
				return nil, nil, oerr
			}
			return s, s.Close, nil
		},
	}.Render(ctx, req)
}

// Inspect asks the source plugin about the pinned fragment at addr.
func (r *Sources) Inspect(ctx context.Context, f *config.File, addr string) (*sourcev1.InspectResponse, error) {
	h, err := r.Host()
	if err != nil {
		return nil, err
	}
	a, err := h.Parse(addr)
	if err != nil {
		return nil, err
	}
	ps, err := pins(ctx, h)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(ps, func(p fragments.Pin) bool { return p.Address == a.String() })
	if i < 0 {
		return nil, fmt.Errorf("%s is not in kind-compose.lock; run kind-compose init", a)
	}
	p, err := r.plugin(ctx, h, f)
	if err != nil {
		return nil, err
	}
	s, err := r.open(ctx, p)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	pin := ps[i]
	return s.Inspect(ctx, &sourcev1.InspectRequest{Fragment: &sourcev1.Fragment{
		Address: pin.Address, Version: pin.Version, Digest: pin.Digest, Layer: pin.Layer,
	}})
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

// fileDigest is sha256:<hex> of the file at path.
func fileDigest(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // a plugin binary the registry resolved
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
