// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/blairham/kind-compose/pkg/plugin/sourcev1"
)

// Files in a render cache entry.
const (
	// ComposeFile is the rendered model, loaded with the project's own files.
	ComposeFile = "compose.yml"
	// ResponseFile is the whole response, provenance included.
	ResponseFile = "response.pb"
)

// ErrNondeterministic reports a source plugin that answered one request two
// ways.
var ErrNondeterministic = errors.New("the source plugin returned two answers to one request")

// Client is the source plugin's Render call.
type Client interface {
	Render(ctx context.Context, in *sourcev1.RenderRequest, opts ...grpc.CallOption) (*sourcev1.RenderResponse, error)
}

// Renderer renders through a source plugin, keeping each response in Dir
// under a hash of the plugin's digest and the request, so an unchanged
// request is answered from the cache and the plugin is not even started.
type Renderer struct {
	// Open starts the plugin; close stops it. It is called only on a miss.
	Open func(ctx context.Context) (c Client, closeFn func(), err error)
	// Dir is the render cache: one directory per request hash.
	Dir string
	// PluginDigest is the plugin binary's digest, part of every key: a new
	// plugin renders again.
	PluginDigest string
	// Verify renders even on a hit and fails if the answer differs from the
	// cached one.
	Verify bool
}

// Result is one render.
type Result struct {
	// Path is the rendered model's file, in the cache.
	Path     string
	Services []string
	Warnings []string
	// Provenance is every layer that set each value (fragments why).
	Provenance []*sourcev1.Provenance
	// Outputs are the compose variables the render made:
	// FRAGMENT_<INSTANCE>_<OUTPUT>.
	Outputs map[string]string
	Cached  bool
}

// Key is the cache key for req: the plugin's digest and the request's
// deterministic encoding, hashed.
func (r Renderer) Key(req *sourcev1.RenderRequest) (string, error) {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte(r.PluginDigest))
	h.Write([]byte{0})
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Render answers req from the cache, or calls the plugin, checks its model
// (Check) and caches it. A model that fails the check is never cached.
func (r Renderer) Render(ctx context.Context, req *sourcev1.RenderRequest) (Result, error) {
	key, err := r.Key(req)
	if err != nil {
		return Result{}, err
	}
	dir := filepath.Join(r.Dir, key)
	cached, hit, err := readEntry(dir)
	if err != nil {
		return Result{}, err
	}
	if hit && !r.Verify {
		return result(dir, cached, true)
	}
	c, closeFn, err := r.Open(ctx)
	if err != nil {
		return Result{}, err
	}
	defer closeFn()
	resp, err := c.Render(ctx, req)
	if err != nil {
		return Result{}, fmt.Errorf("source plugin: render: %w", err)
	}
	if hit {
		if !proto.Equal(resp, cached) {
			return Result{}, fmt.Errorf("%w (cache entry %s)", ErrNondeterministic, dir)
		}
		return result(dir, cached, true)
	}
	if _, err = Check(resp.GetCompose()); err != nil {
		return Result{}, err
	}
	if _, err = Variables(resp.GetOutputs()); err != nil {
		return Result{}, err
	}
	if werr := writeEntry(r.Dir, key, resp); werr != nil {
		return Result{}, werr
	}
	return result(dir, resp, false)
}

func result(dir string, resp *sourcev1.RenderResponse, cached bool) (Result, error) {
	// A cached model is checked again: the cache is a file anyone can edit.
	services, err := Check(resp.GetCompose())
	if err != nil {
		return Result{}, err
	}
	vars, err := Variables(resp.GetOutputs())
	if err != nil {
		return Result{}, err
	}
	return Result{
		Path: filepath.Join(dir, ComposeFile), Services: services, Warnings: resp.GetWarnings(),
		Provenance: resp.GetProvenance(), Outputs: vars, Cached: cached,
	}, nil
}

// readEntry reads a cache entry, reporting a miss when there is none. An
// entry whose model and response disagree is a miss, and is rewritten.
func readEntry(dir string) (*sourcev1.RenderResponse, bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, ResponseFile)) //nolint:gosec // our own cache
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	resp := &sourcev1.RenderResponse{}
	if err = proto.Unmarshal(b, resp); err != nil {
		return nil, false, nil //nolint:nilerr // a damaged entry is a miss
	}
	model, err := os.ReadFile(filepath.Join(dir, ComposeFile)) //nolint:gosec // our own cache
	if err != nil || !bytes.Equal(model, resp.GetCompose()) {
		return nil, false, nil //nolint:nilerr // a damaged entry is a miss
	}
	return resp, true, nil
}

// writeEntry writes key's entry into a scratch directory and renames it into
// place, so a reader never sees half of one.
func writeEntry(root, key string, resp *sourcev1.RenderResponse) (err error) {
	if merr := os.MkdirAll(root, 0o750); merr != nil {
		return merr
	}
	tmp, err := os.MkdirTemp(root, ".tmp-"+key[:12]+"-")
	if err != nil {
		return err
	}
	// Gone already once renamed into place; removed on any failure before.
	defer func() {
		if rerr := os.RemoveAll(tmp); rerr != nil && err == nil {
			err = rerr
		}
	}()
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(resp)
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{ComposeFile: resp.GetCompose(), ResponseFile: b} {
		if werr := os.WriteFile(filepath.Join(tmp, name), data, 0o600); werr != nil {
			return werr
		}
	}
	dst := filepath.Join(root, key)
	if rerr := os.RemoveAll(dst); rerr != nil {
		return rerr
	}
	return os.Rename(tmp, dst)
}
