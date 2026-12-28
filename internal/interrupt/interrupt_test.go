// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package interrupt_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/blairham/plugin-registry/launch"
	"github.com/blairham/stack-fragments/resolver"
	"github.com/blairham/stack-fragments/resolver/resolverv1"
	goplugin "github.com/hashicorp/go-plugin"

	"github.com/blairham/kind-compose/internal/interrupt"
)

// The test binary is three programs: the tests, a host that opens the
// fragment resolver plugin as kind-compose does (INTERRUPT_TEST=host), and
// that plugin.
func TestMain(m *testing.M) {
	switch {
	case resolver.Launched():
		if err := os.WriteFile(os.Getenv("INTERRUPT_TEST_PID"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			os.Exit(3)
		}
		resolver.Serve(&fakeResolver{})
		os.Exit(0)
	case os.Getenv("INTERRUPT_TEST") == "host":
		host()
	}
	os.Exit(m.Run())
}

type fakeResolver struct {
	resolverv1.UnimplementedResolverServer
}

// host opens the plugin, installs the handler as command.Run does, says
// "ready" and blocks. Holding, it takes the signals itself until a line on
// stdin releases them.
func host() {
	interrupt.Install(sync.OnceFunc(goplugin.CleanupClients))
	var release func()
	if os.Getenv("INTERRUPT_TEST_HOLD") != "" {
		release = interrupt.Hold()
	}
	self, err := os.Executable()
	if err != nil {
		os.Exit(3)
	}
	m := launch.New(launch.Options{Host: "kind-compose", Stderr: os.Stderr})
	p, err := m.Launch(context.Background(), resolver.Spec(resolver.Address, self, nil))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	if _, err = resolver.Open(p); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	// Open until the signal: m.Close never runs, as in #104.
	fmt.Println("ready")
	if release != nil {
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			os.Exit(3)
		}
		release()
		fmt.Println("released")
	}
	select {}
}

type running struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  *bufio.Scanner
	plugin int
}

func start(t *testing.T, hold bool) *running {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "plugin.pid")
	cmd := exec.Command(self, "-test.run=^$")
	cmd.Env = append(os.Environ(), "INTERRUPT_TEST=host", "INTERRUPT_TEST_PID="+pidFile)
	if hold {
		cmd.Env = append(cmd.Env, "INTERRUPT_TEST_HOLD=1")
	}
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r := &running{cmd: cmd, stdin: stdin, lines: bufio.NewScanner(out)}
	t.Cleanup(func() {
		// Whatever the test saw, leave nothing running.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if r.plugin > 0 {
			_ = syscall.Kill(r.plugin, syscall.SIGKILL)
		}
	})
	r.expect(t, "ready")
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	if r.plugin, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
		t.Fatal(err)
	}
	if !alive(r.plugin) {
		t.Fatalf("plugin %d is not running after Open", r.plugin)
	}
	return r
}

func (r *running) expect(t *testing.T, line string) {
	t.Helper()
	if !r.lines.Scan() || r.lines.Text() != line {
		t.Fatalf("host said %q (%v), want %q", r.lines.Text(), r.lines.Err(), line)
	}
}

// exited waits for the host and returns its exit status.
func (r *running) exited(t *testing.T) int {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- r.cmd.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if err != nil && !errors.As(err, &ee) {
			t.Fatal(err)
		}
		return r.cmd.ProcessState.ExitCode()
	case <-time.After(10 * time.Second):
		t.Fatal("the host did not exit on the signal")
		return 0
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// gone polls for the plugin's end: once killed it is reaped by whoever
// inherited it, a moment later.
func gone(pid int) bool {
	for range 100 {
		if !alive(pid) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// Ctrl-C and SIGTERM end the host with the status the signal's default
// action gave, and take its plugin with it (#104).
func TestASignalKillsThePlugins(t *testing.T) {
	for _, c := range []struct {
		sig  syscall.Signal
		code int
	}{{syscall.SIGINT, 130}, {syscall.SIGTERM, 143}} {
		t.Run(c.sig.String(), func(t *testing.T) {
			r := start(t, false)
			if err := r.cmd.Process.Signal(c.sig); err != nil {
				t.Fatal(err)
			}
			if code := r.exited(t); code != c.code {
				t.Errorf("exit status %d, want %d", code, c.code)
			}
			if !gone(r.plugin) {
				t.Errorf("plugin %d is still running after the host was interrupted", r.plugin)
			}
		})
	}
}

// While held (foreground up stopping its services) a signal is the holder's;
// once released, the next one ends the host and its plugin.
func TestAHeldSignalIsTheHolders(t *testing.T) {
	r := start(t, true)
	if err := r.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if r.cmd.ProcessState != nil || !alive(r.cmd.Process.Pid) {
		t.Fatal("the host exited on a signal it held")
	}
	if _, err := io.WriteString(r.stdin, "release\n"); err != nil {
		t.Fatal(err)
	}
	r.expect(t, "released")
	if err := r.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	if code := r.exited(t); code != 130 {
		t.Errorf("exit status %d, want 130", code)
	}
	if !gone(r.plugin) {
		t.Errorf("plugin %d is still running", r.plugin)
	}
}
