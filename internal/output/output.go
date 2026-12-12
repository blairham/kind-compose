// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package output writes what commands print.
package output

import (
	"fmt"
	"io"
)

// Printer writes to W and keeps the first error, so a command can print
// freely and report a failed write (a closed pipe, a full disk) once, at the
// end, instead of checking every line.
type Printer struct {
	W   io.Writer
	Err error
}

// Printf writes unless an earlier write failed.
func (p *Printer) Printf(format string, a ...any) {
	if p.Err == nil {
		_, p.Err = fmt.Fprintf(p.W, format, a...)
	}
}

// Println writes a line unless an earlier write failed.
func (p *Printer) Println(a ...any) {
	if p.Err == nil {
		_, p.Err = fmt.Fprintln(p.W, a...)
	}
}

// Progress writes one line of progress, usually to standard error. It is
// best effort by design: when standard error itself cannot be written there
// is nowhere left to report that, and the command's result still stands.
func Progress(w io.Writer, format string, a ...any) {
	if _, err := fmt.Fprintf(w, format+"\n", a...); err != nil {
		return
	}
}
