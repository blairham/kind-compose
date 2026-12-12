// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package output_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/blairham/kind-compose/internal/output"
)

type failAfter struct {
	buf      bytes.Buffer
	n        int
	attempts int // writes attempted after the first failure
}

var errClosed = errors.New("closed")

func (f *failAfter) Write(p []byte) (int, error) {
	if f.n == 0 {
		f.attempts++
		return 0, errClosed
	}
	f.n--
	return f.buf.Write(p)
}

func TestPrinterKeepsTheFirstError(t *testing.T) {
	w := &failAfter{n: 1}
	p := &output.Printer{W: w}
	p.Println("one")
	p.Printf("%s\n", "two")
	p.Println("three")
	if !errors.Is(p.Err, errClosed) {
		t.Fatalf("Err = %v, want the failed write's error", p.Err)
	}
	if w.buf.String() != "one\n" {
		t.Fatalf("wrote %q; nothing may be written after a failure", w.buf.String())
	}
	if w.attempts != 1 {
		t.Fatalf("%d writes attempted at a failed writer, want 1: a Printer stops at the first error", w.attempts)
	}
}
