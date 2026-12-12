// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package forward

import (
	"context"
	"os"
	"strconv"
	"testing"
)

func TestSpecHash(t *testing.T) {
	a := Spec{Context: "c", Namespace: "n", Ports: []Port{{Service: "web", Target: 80, Published: "8080"}}}
	b := a
	b.Ports = []Port{{Service: "web", Target: 80, Published: "8081"}}
	if a.Hash() == "" ||
		a.Hash() != (Spec{Context: "c", Namespace: "n", Ports: []Port{{Service: "web", Target: 80, Published: "8080"}}}).Hash() {
		t.Fatal("an unchanged spec must hash the same")
	}
	if a.Hash() == b.Hash() {
		t.Fatal("a changed port must change the hash")
	}
}

func TestStopNeverKillsAStrangersPID(t *testing.T) {
	// A stale pid file naming some other live process (this test) must not
	// get it killed.
	dir := t.TempDir()
	if err := os.WriteFile(pidPath(dir), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if ours(context.Background(), os.Getpid(), dir) {
		t.Fatal("this test process is not a forward daemon")
	}
	if err := Stop(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pidPath(dir)); !os.IsNotExist(err) {
		t.Fatal("the stale pid file should be gone")
	}
}
