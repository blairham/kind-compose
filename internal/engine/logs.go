// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
)

// LogsOptions are `logs`' flags.
type LogsOptions struct {
	Services    []string
	Tail        int64
	Since       time.Duration
	Index       int
	Follow      bool
	Timestamps  bool
	NoPrefix    bool
	NoColor     bool
	untilExited bool
}

var colors = []string{"36", "33", "32", "35", "34", "31", "96", "93", "92", "95", "94"}

// Logs is `kind-compose logs`.
//
// Each pod is streamed once per container start; with Follow, pods that appear
// later (a recreate, a scale-up) are picked up by polling, and a stream that
// ends while its pod is still alive (a restart) is reopened.
func (e *Engine) Logs(ctx context.Context, o LogsOptions) error {
	sel, err := e.selectServices(o.Services)
	if err != nil {
		return err
	}
	_, cs, err := e.connect(ctx)
	if err != nil {
		return e.noCluster(err)
	}
	// The first failed write (a closed pipe: `logs | head`) ends every
	// stream and is the command's result.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ls := e.newLogSession(cs, o, cancel)
	for {
		pods, perr := e.projectPods(ctx, cs, sel, false)
		if perr != nil {
			ls.wg.Wait()
			if ctx.Err() != nil {
				return ls.result()
			}
			return perr
		}
		allExited := ls.poll(ctx, pods)
		if !o.Follow {
			ls.wg.Wait()
			return ls.result()
		}
		if o.untilExited && allExited {
			ls.wg.Wait()
			time.Sleep(400 * time.Millisecond) // let the exit messages print
			return ls.result()
		}
		select {
		case <-ctx.Done():
			ls.wg.Wait()
			return ls.result()
		case <-time.After(2 * time.Second):
		}
	}
}

// logSession is one `logs` (or attached `up`) run: the shared output, the
// prefix layout, and which pods are already being streamed.
type logSession struct {
	e        *Engine
	cs       *kubernetes.Clientset
	out      *output.Printer
	cancel   context.CancelFunc
	colors   map[string]string // dns service name -> ANSI color, "" for none
	started  map[string]bool   // pod UID being streamed
	reported map[string]bool   // pod UID whose exit was announced
	o        LogsOptions
	wg       sync.WaitGroup
	mu       sync.Mutex
	width    int
}

func (e *Engine) newLogSession(cs *kubernetes.Clientset, o LogsOptions, cancel context.CancelFunc) *logSession {
	ls := &logSession{
		e: e, cs: cs, o: o, cancel: cancel,
		out:      &output.Printer{W: e.Out},
		colors:   map[string]string{},
		started:  map[string]bool{},
		reported: map[string]bool{},
	}
	useColor := !o.NoColor && os.Getenv("NO_COLOR") == "" && isTerminal(os.Stdout)
	for i, n := range e.Project.ServiceNames() {
		if useColor {
			ls.colors[dnsName(n)] = colors[i%len(colors)]
		}
		s := e.Project.Services[n]
		for r := 1; r <= render.Replicas(&s); r++ {
			ls.width = max(ls.width, len(fmt.Sprintf("%s-%d", dnsName(n), r)))
		}
	}
	return ls
}

// prefixWidth widens the log prefix to the longest name among the pods
// streamed (only number index, if set). The compose replica count sizes it
// up front, but a global service's pods are numbered by node at runtime
// (numberGlobal), so on ten or more nodes agent-10 is wider than any name
// the compose file predicts. It never narrows, so the column stays put.
func prefixWidth(width int, pods []corev1.Pod, index int) int {
	for i := range pods {
		p := &pods[i]
		if index > 0 && render.Replica(p) != fmt.Sprint(index) {
			continue
		}
		width = max(width, len(containerName(p)))
	}
	return width
}

// poll starts a stream for every new pod and announces exits; it reports
// whether every pod has exited.
func (ls *logSession) poll(ctx context.Context, pods []corev1.Pod) bool {
	ls.mu.Lock()
	ls.width = prefixWidth(ls.width, pods, ls.o.Index)
	ls.mu.Unlock()
	allExited := len(pods) > 0
	for i := range pods {
		p := pods[i]
		if ls.o.Index > 0 && render.Replica(&p) != fmt.Sprint(ls.o.Index) {
			continue
		}
		terminal := p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed
		if !terminal {
			allExited = false
		}
		uid := string(p.UID)
		if !ls.started[uid] {
			ls.started[uid] = true
			ls.wg.Add(1)
			go func() {
				defer ls.wg.Done()
				ls.e.streamPod(ctx, ls.cs, &p, ls.o, ls.write)
			}()
		}
		if ls.o.untilExited && terminal && !ls.reported[uid] {
			ls.reported[uid] = true
			go func() {
				time.Sleep(300 * time.Millisecond) // let the stream drain first
				ls.e.progress("%s exited with code %d", containerName(&p), exitCode(&p))
			}()
		}
	}
	return allExited
}

// write prints one line; false means the output is gone and streaming stops.
func (ls *logSession) write(pod *corev1.Pod, line string) bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.o.NoPrefix {
		ls.out.Println(line)
	} else {
		prefix := fmt.Sprintf("%-*s |", ls.width, containerName(pod))
		if c := ls.colors[pod.Labels[render.LabelService]]; c != "" {
			prefix = "\x1b[" + c + "m" + prefix + "\x1b[0m"
		}
		ls.out.Println(prefix, line)
	}
	if ls.out.Err != nil {
		ls.cancel()
		return false
	}
	return true
}

func (ls *logSession) result() error {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.out.Err
}

func (e *Engine) streamPod(
	ctx context.Context,
	cs *kubernetes.Clientset,
	pod *corev1.Pod,
	o LogsOptions,
	write func(*corev1.Pod, string) bool,
) {
	opts := &corev1.PodLogOptions{Follow: o.Follow, Timestamps: o.Timestamps}
	if o.Tail >= 0 {
		opts.TailLines = &o.Tail
	}
	if o.Since > 0 {
		s := int64(o.Since.Seconds())
		opts.SinceSeconds = &s
	}
	for {
		if !streamOnce(ctx, cs, pod, opts, write) || !o.Follow || ctx.Err() != nil {
			return
		}
		// The stream ends when the container stops. Reopen it while the pod
		// may run again (pending, or a restart policy that restarts it).
		if !mayRunAgain(ctx, cs, pod) {
			return
		}
		since := metav1.NewTime(time.Now())
		opts.SinceTime, opts.SinceSeconds, opts.TailLines = &since, nil, nil
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// streamOnce copies one log stream; false means stop streaming this pod
// (the output is gone, or the stream could not even be closed).
func streamOnce(
	ctx context.Context,
	cs *kubernetes.Clientset,
	pod *corev1.Pod,
	opts *corev1.PodLogOptions,
	write func(*corev1.Pod, string) bool,
) bool {
	rc, err := cs.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, opts).Stream(ctx)
	if err != nil {
		return true // not started yet; the caller retries while following
	}
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	ok := true
	for ok && sc.Scan() {
		ok = write(pod, sc.Text())
	}
	if cerr := rc.Close(); cerr != nil {
		return false
	}
	return ok
}

// mayRunAgain reports whether the same pod is still there and not finished.
func mayRunAgain(ctx context.Context, cs *kubernetes.Clientset, pod *corev1.Pod) bool {
	cur, err := cs.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil || cur.UID != pod.UID || cur.DeletionTimestamp != nil {
		return false
	}
	return cur.Status.Phase != corev1.PodSucceeded && cur.Status.Phase != corev1.PodFailed
}

func isTerminal(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
