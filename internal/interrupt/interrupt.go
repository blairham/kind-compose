// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package interrupt ends kind-compose on Ctrl-C or SIGTERM the way the
// default action did, with the same exit status, after a cleanup: the plugin
// processes it started. Without it the signal killed kind-compose outright,
// its deferred closes never ran, and every provider or source plugin it had
// open was left running, reparented to init (#104). A command that answers
// the signal itself (foreground up stops its services) holds it meanwhile.
package interrupt

import (
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
)

var (
	holders atomic.Int32
	once    sync.Once
)

// Install starts ending the process on SIGINT and SIGTERM nobody holds:
// cleanup runs, then the process exits 128 plus the signal's number, the
// status a shell reports for a process the signal killed. It installs once;
// later calls do nothing.
func Install(cleanup func()) {
	once.Do(func() {
		sigs := make(chan os.Signal, 2)
		signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
		go func() {
			for s := range sigs {
				if holders.Load() > 0 {
					continue // the holder answers it
				}
				cleanup()
				code := 1
				if n, ok := s.(syscall.Signal); ok {
					code = 128 + int(n)
				}
				os.Exit(code)
			}
		}()
	})
}

// Hold leaves SIGINT and SIGTERM to the caller, which has its own
// signal.Notify for them, until the returned release is called.
func Hold() (release func()) {
	holders.Add(1)
	var done sync.Once
	return func() { done.Do(func() { holders.Add(-1) }) }
}
