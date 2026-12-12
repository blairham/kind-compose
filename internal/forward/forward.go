// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package forward publishes a project's ports from a remote cluster on this
// machine, the way docker publishes a container's: a small background
// process, started by `up` and stopped by `down`, that keeps working after
// `up -d` returns.
//
// The daemon binds every host port itself, so "port is already allocated"
// and random ports are settled the moment `up` publishes, before any pod is
// ready. Each accepted connection is relayed to a client-go port-forward to
// a ready pod of the service; that forward is rebuilt, with a fresh context,
// whenever its pod goes away (a recreate, a restart, a scale-down), so the
// host port outlives any one pod.
package forward

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
	streamhttp "k8s.io/streaming/pkg/httpstream"
)

// DaemonCommand is the hidden command that runs the daemon.
const DaemonCommand = "port-forward-daemon"

// Port is one published port.
type Port struct {
	Service   string `json:"service"`   // compose name, for ps and port
	Selector  string `json:"selector"`  // label selector for its pods
	HostIP    string `json:"hostIP"`    // "" binds every address
	Published string `json:"published"` // host port; "" picks a free one
	Target    uint32 `json:"target"`
}

// Spec is what the daemon forwards, and how it reaches the cluster.
type Spec struct {
	Kubeconfig string `json:"kubeconfig"`
	Context    string `json:"context"`
	Namespace  string `json:"namespace"`
	Ports      []Port `json:"ports"`
}

// Hash identifies a spec: an unchanged one keeps its running daemon.
func (s Spec) Hash() string {
	b, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Binding is a port as published on this machine.
type Binding struct {
	Service  string `json:"service"`
	HostIP   string `json:"hostIP"`
	HostPort string `json:"hostPort"`
	Target   uint32 `json:"target"`
}

// Record is what a running daemon reports.
type Record struct {
	Hash     string    `json:"hash"`
	Bindings []Binding `json:"bindings"`
	PID      int       `json:"pid"`
}

func specPath(dir string) string   { return filepath.Join(dir, "forward-spec.json") }
func recordPath(dir string) string { return filepath.Join(dir, "forward.json") }
func pidPath(dir string) string    { return filepath.Join(dir, "forward.pid") }

// LogPath is where the daemon writes what goes wrong.
func LogPath(dir string) string { return filepath.Join(dir, "forward.log") }

// Running returns the record of a live daemon for dir.
func Running(ctx context.Context, dir string) (*Record, bool) {
	b, err := os.ReadFile(recordPath(dir)) //nolint:gosec // our own state folder
	if err != nil {
		return nil, false
	}
	var r Record
	if json.Unmarshal(b, &r) != nil || !ours(ctx, r.PID, dir) {
		return nil, false
	}
	return &r, true
}

// Start makes the daemon for dir forward spec: an unchanged spec keeps the
// running daemon, anything else replaces it. It returns once every port is
// bound, or with the daemon's own error.
func Start(ctx context.Context, dir string, spec Spec) error {
	if r, ok := Running(ctx, dir); ok && r.Hash == spec.Hash() {
		return nil
	}
	if err := Stop(ctx, dir); err != nil {
		return err
	}
	if len(spec.Ports) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	if werr := os.WriteFile(specPath(dir), b, 0o600); werr != nil {
		return werr
	}
	pid, exited, err := spawn(ctx, dir)
	if err != nil {
		return err
	}
	return waitBound(ctx, dir, pid, spec.Hash(), exited)
}

// spawn starts the daemon in its own session, so it outlives the terminal
// that ran up, with its output in the log.
func spawn(ctx context.Context, dir string) (int, <-chan error, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, nil, err
	}
	logf, err := os.OpenFile(LogPath(dir), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, nil, err
	}
	// WithoutCancel: the daemon must outlive this command.
	cmd := exec.CommandContext(
		context.WithoutCancel(ctx),
		exe,
		DaemonCommand,
		"-state",
		dir,
	) //nolint:gosec // this binary, re-run
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	startErr := cmd.Start()
	if cerr := logf.Close(); startErr == nil {
		startErr = cerr
	}
	if startErr != nil {
		return 0, nil, startErr
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return cmd.Process.Pid, exited, nil
}

// waitBound waits until the daemon reports every port bound, or fails.
func waitBound(ctx context.Context, dir string, pid int, hash string, exited <-chan error) error {
	deadline := time.After(30 * time.Second)
	for {
		if r, ok := Running(ctx, dir); ok && r.PID == pid && r.Hash == hash {
			return nil
		}
		select {
		case <-exited:
			return fmt.Errorf("publishing ports failed: %s", tail(LogPath(dir)))
		case <-deadline:
			if err := Stop(ctx, dir); err != nil {
				return fmt.Errorf("publishing ports timed out (%s), and stopping it failed: %w", tail(LogPath(dir)), err)
			}
			return fmt.Errorf("publishing ports timed out: %s", tail(LogPath(dir)))
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Stop ends the daemon for dir, if one runs, and forgets its record.
func Stop(ctx context.Context, dir string) error {
	b, err := os.ReadFile(pidPath(dir)) //nolint:gosec // our own state folder
	if err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && ours(ctx, pid, dir) {
			if kerr := kill(ctx, pid, dir); kerr != nil {
				return kerr
			}
		}
	}
	return forget(dir)
}

// kill ends the daemon: SIGTERM, then SIGKILL if it has not gone in 5s.
func kill(ctx context.Context, pid int, dir string) error {
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	for i := 0; i < 50 && ours(ctx, pid, dir); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !ours(ctx, pid, dir) {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// forget removes the daemon's files.
func forget(dir string) error {
	for _, p := range []string{pidPath(dir), recordPath(dir), specPath(dir)} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// ours reports whether pid is alive and is this state folder's daemon, so a
// stale pid file never gets an unrelated process killed.
func ours(ctx context.Context, pid int, dir string) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // a pid
	if err != nil {
		return false
	}
	cmd := string(out)
	return strings.Contains(cmd, DaemonCommand) && strings.Contains(cmd, dir)
}

func tail(path string) string {
	b, err := os.ReadFile(path) //nolint:gosec // our own log
	if err != nil {
		return "see " + path
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return strings.Join(lines, "; ") + " (log: " + path + ")"
}

// RestConfig reaches a cluster through an explicit context, never the
// current one. kubeconfig "" uses kubectl's own files.
func RestConfig(kubeconfig, kubeContext string) (*rest.Config, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if kubeconfig != "" {
		rules.ExplicitPath = kubeconfig
	}
	cc := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		rules,
		&clientcmd.ConfigOverrides{CurrentContext: kubeContext},
	)
	raw, err := cc.RawConfig()
	if err != nil {
		return nil, err
	}
	if _, ok := raw.Contexts[kubeContext]; !ok {
		return nil, fmt.Errorf("no context %q in your kubeconfig", kubeContext)
	}
	return cc.ClientConfig()
}

// Run is the daemon: it binds every port, writes the record, and serves
// until ctx ends.
func Run(ctx context.Context, dir string) error {
	if err := os.WriteFile(pidPath(dir), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	b, err := os.ReadFile(specPath(dir)) //nolint:gosec // our own state folder
	if err != nil {
		return err
	}
	var spec Spec
	if uerr := json.Unmarshal(b, &spec); uerr != nil {
		return uerr
	}
	cfg, err := RestConfig(spec.Kubeconfig, spec.Context)
	if err != nil {
		return err
	}
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	rec := Record{PID: os.Getpid(), Hash: spec.Hash()}
	var fwds []*forwarder
	for _, p := range spec.Ports {
		var lc net.ListenConfig
		ln, lerr := lc.Listen(ctx, "tcp", net.JoinHostPort(p.HostIP, p.Published))
		if lerr != nil {
			return fmt.Errorf("binding %s for %s: %w", net.JoinHostPort(p.HostIP, p.Published), p.Service, lerr)
		}
		_, port, serr := net.SplitHostPort(ln.Addr().String())
		if serr != nil {
			return serr
		}
		rec.Bindings = append(rec.Bindings, Binding{Service: p.Service, Target: p.Target, HostIP: p.HostIP, HostPort: port})
		fwds = append(fwds, &forwarder{cfg: cfg, cs: cs, ns: spec.Namespace, port: p, ln: ln})
	}
	out, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp := recordPath(dir) + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, recordPath(dir)); err != nil {
		return err
	}
	var wg sync.WaitGroup
	for _, f := range fwds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.serve(ctx)
		}()
	}
	<-ctx.Done()
	for _, f := range fwds {
		_ = f.ln.Close() //nolint:errcheck // shutting down
	}
	wg.Wait()
	return nil
}

// forwarder serves one host port.
type forwarder struct {
	cfg    *rest.Config
	cs     *kubernetes.Clientset
	ln     net.Listener
	cancel context.CancelFunc // the current pod forward
	done   chan struct{}
	ns     string
	pod    string
	uid    string // the pod's UID: a recreated pod keeps its name
	port   Port
	local  int
	mu     sync.Mutex
}

func (f *forwarder) serve(ctx context.Context) {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			f.mu.Lock()
			if f.cancel != nil {
				f.cancel()
			}
			f.mu.Unlock()
			return
		}
		go f.relay(ctx, conn)
	}
}

// relay copies one connection to the current pod forward, rebuilding it once
// if it has gone stale.
func (f *forwarder) relay(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }() //nolint:errcheck // done with it
	var up net.Conn
	for attempt := 0; attempt < 2 && up == nil; attempt++ {
		local, err := f.ensure(ctx, attempt > 0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %s:%d: %v\n", time.Now().Format(time.RFC3339), f.port.Service, f.port.Target, err)
			return
		}
		d := net.Dialer{Timeout: 5 * time.Second}
		up, err = d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(local)))
		if err != nil {
			up = nil
		}
	}
	if up == nil {
		return
	}
	defer func() { _ = up.Close() }() //nolint:errcheck // done with it
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, conn); done <- struct{}{} }() //nolint:errcheck // either side closing ends it
	go func() { _, _ = io.Copy(conn, up); done <- struct{}{} }() //nolint:errcheck // either side closing ends it
	<-done
}

// ensure returns the local port of a live forward to a ready pod, starting
// one when there is none, the old one ended, or its pod is gone.
func (f *forwarder) ensure(ctx context.Context, rebuild bool) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !rebuild && f.done != nil && f.alive(ctx) {
		return f.local, nil
	}
	if f.cancel != nil {
		f.cancel()
	}
	pod, uid, err := f.readyPod(ctx)
	if err != nil {
		return 0, err
	}
	fctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	ready := make(chan struct{})
	done := make(chan struct{})
	pf, err := portforward.NewOnAddressesForStreamingWithContext(fctx, f.dialer(pod), []string{"127.0.0.1"},
		[]string{fmt.Sprintf("0:%d", f.port.Target)}, ready, io.Discard, os.Stderr)
	if err != nil {
		cancel()
		return 0, err
	}
	var ferr error
	go func() { ferr = pf.ForwardPorts(); close(done) }()
	select {
	case <-ready:
	case <-done:
		cancel()
		return 0, fmt.Errorf("forwarding to pod %s: %w", pod, ferr)
	case <-time.After(15 * time.Second):
		cancel()
		return 0, fmt.Errorf("forwarding to pod %s timed out", pod)
	}
	ports, err := pf.GetPorts()
	if err != nil || len(ports) == 0 {
		cancel()
		return 0, fmt.Errorf("forwarding to pod %s: no local port", pod)
	}
	f.cancel, f.done, f.pod, f.uid, f.local = cancel, done, pod, uid, int(ports[0].Local)
	return f.local, nil
}

// alive: the forward has not ended and its pod — the same pod, by UID, not
// a recreated one of the same name — is still running.
func (f *forwarder) alive(ctx context.Context) bool {
	select {
	case <-f.done:
		return false
	default:
	}
	p, err := f.cs.CoreV1().Pods(f.ns).Get(ctx, f.pod, metav1.GetOptions{})
	return err == nil && string(p.UID) == f.uid && p.DeletionTimestamp == nil && p.Status.Phase == corev1.PodRunning
}

func (f *forwarder) readyPod(ctx context.Context) (name, uid string, err error) {
	pods, err := f.cs.CoreV1().Pods(f.ns).List(ctx, metav1.ListOptions{LabelSelector: f.port.Selector})
	if err != nil {
		return "", "", err
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.DeletionTimestamp == nil && p.Status.Phase == corev1.PodRunning {
			return p.Name, string(p.UID), nil
		}
	}
	return "", "", fmt.Errorf("no running pod for %s yet", f.port.Service)
}

// dialer prefers port-forward over WebSocket and falls back to SPDY for API
// servers that predate it, as kubectl does.
func (f *forwarder) dialer(pod string) streamhttp.Dialer {
	u := f.cs.CoreV1().RESTClient().Post().Resource("pods").Namespace(f.ns).Name(pod).SubResource("portforward").URL()
	transport, upgrader, err := spdy.RoundTripperFor(f.cfg)
	var spdyDialer streamhttp.Dialer
	if err == nil {
		spdyDialer = spdy.NewDialerForStreaming(upgrader, &http.Client{Transport: transport}, http.MethodPost, u)
	}
	ws, werr := portforward.NewSPDYOverWebsocketDialerForStreaming(u, f.cfg)
	switch {
	case werr != nil:
		return spdyDialer
	case spdyDialer == nil:
		return ws
	default:
		return portforward.NewFallbackDialerForStreaming(ws, spdyDialer, func(err error) bool {
			return streamhttp.IsUpgradeFailure(err) || streamhttp.IsHTTPSProxyError(err)
		})
	}
}
