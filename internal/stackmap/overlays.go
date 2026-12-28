// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package stackmap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/blairham/stack-spec/stack"
)

// Overlay is one stack-spec overlay: a resolved stack fragment.
type Overlay struct {
	Name    string
	Content []byte
}

// ComposeFile is the compose document Overlays writes.
const ComposeFile = "compose.yml"

// Overlays merges overlays, in order, into one stack as stack-spec merges a
// stack's files, validates it, and writes its compose document under dir, in
// a directory named for the overlays' content, so one set of overlays is one
// file. It returns the document's path and the stack's service names.
func Overlays(ctx context.Context, dir string, overlays []Overlay) (string, []string, error) {
	h := sha256.New()
	for _, o := range overlays {
		h.Write(fmt.Appendf(nil, "%s\x00%d\x00", o.Name, len(o.Content)))
		h.Write(o.Content)
	}
	out := filepath.Join(dir, hex.EncodeToString(h.Sum(nil)))
	if err := os.MkdirAll(out, 0o700); err != nil {
		return "", nil, err
	}
	files := make([]string, 0, len(overlays))
	for i, o := range overlays {
		name := fmt.Sprintf("%02d.yaml", i)
		if err := os.WriteFile(filepath.Join(out, name), o.Content, 0o600); err != nil {
			return "", nil, err
		}
		files = append(files, name)
	}
	s, err := stack.Load(ctx, stack.LoadOptions{Root: os.DirFS(out), Files: files})
	if err != nil {
		return "", nil, fmt.Errorf("stack fragments: %w", err)
	}
	if err = stack.Validate(s); err != nil {
		return "", nil, fmt.Errorf("stack fragments: %w", err)
	}
	doc, err := Document(s)
	if err != nil {
		return "", nil, fmt.Errorf("stack fragments: %w", err)
	}
	path := filepath.Join(out, ComposeFile)
	if err := os.WriteFile(path, doc, 0o600); err != nil {
		return "", nil, err
	}
	return path, slices.Sorted(maps.Keys(s.Services)), nil
}
