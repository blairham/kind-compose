// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bytes"
	"sync"
	"testing"
)

// An exec's stdout and stderr are copied concurrently; when the caller
// passes one buffer for both, the two lockedWriters keep them from racing
// (go test -race fails this without the shared lock).
func TestLockedWritersShareOneBuffer(t *testing.T) {
	var buf bytes.Buffer
	var mu sync.Mutex
	out, errw := &lockedWriter{mu: &mu, w: &buf}, &lockedWriter{mu: &mu, w: &buf}
	var wg sync.WaitGroup
	for _, w := range []*lockedWriter{out, errw} {
		wg.Go(func() {
			for range 200 {
				_, _ = w.Write([]byte("x"))
			}
		})
	}
	wg.Wait()
	if buf.Len() != 400 {
		t.Errorf("wrote %d bytes, want 400", buf.Len())
	}
}
