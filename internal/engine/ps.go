// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/blairham/kind-compose/internal/output"
	"github.com/blairham/kind-compose/internal/render"
	"github.com/blairham/kind-compose/internal/target"
)

// Container states and health, in docker's words.
const (
	stateRunning    = "running"
	stateRestarting = "restarting"
	stateCreated    = "created"
	stateExited     = "exited"
	healthHealthy   = "healthy"
	healthUnhealthy = "unhealthy"
	healthStarting  = "starting"
	statusCreated   = "Created"
)

// PsOptions are `ps`' flags.
type PsOptions struct {
	Format   string
	Services []string
	Status   []string
	All      bool
	Quiet    bool
	ListOnly bool
}

// Container is one row of `ps`.
type Container struct {
	Name     string `json:"Name"`
	Image    string `json:"Image"`
	Command  string `json:"Command"`
	Service  string `json:"Service"`
	Created  string `json:"CreatedAt"`
	State    string `json:"State"`
	Status   string `json:"Status"`
	Health   string `json:"Health"`
	Ports    string `json:"Ports"`
	ExitCode int32  `json:"ExitCode"`
}

// Ps is `kind-compose ps`.
func (e *Engine) Ps(ctx context.Context, o PsOptions) error {
	sel, err := e.selectServices(o.Services)
	if err != nil {
		return err
	}
	rows, err := e.psRows(ctx, sel, o)
	if err != nil {
		return err
	}
	return e.printPs(rows, o)
}

// psRows describes the selected containers, filtered by -all and -status. A
// project that is down has none: compose prints an empty table for it.
func (e *Engine) psRows(ctx context.Context, sel map[string]bool, o PsOptions) ([]Container, error) {
	_, cs, err := e.connect(ctx)
	if errors.Is(err, target.ErrNotRunning) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pods, err := e.projectPods(ctx, cs, sel, true)
	if err != nil {
		return nil, err
	}
	bindings, err := e.Target.Bindings(ctx)
	if err != nil {
		return nil, err
	}
	var rows []Container
	for i := range pods {
		c := e.container(&pods[i], bindings)
		if !o.All && c.State != stateRunning && c.State != stateRestarting && c.State != stateCreated {
			continue
		}
		if len(o.Status) > 0 && !contains(o.Status, c.State) {
			continue
		}
		rows = append(rows, c)
	}
	return rows, nil
}

func (e *Engine) printPs(rows []Container, o PsOptions) error {
	out := &output.Printer{W: e.Out}
	switch {
	case o.ListOnly:
		seen := map[string]bool{}
		for _, r := range rows {
			if !seen[r.Service] {
				seen[r.Service] = true
				out.Println(r.Service)
			}
		}
		return out.Err
	case o.Quiet:
		for _, r := range rows {
			out.Println(r.Name)
		}
		return out.Err
	case o.Format == "json":
		for _, r := range rows {
			b, err := json.Marshal(r)
			if err != nil {
				return err
			}
			out.Println(string(b))
		}
		return out.Err
	}
	tw := tabwriter.NewWriter(e.Out, 0, 0, 3, ' ', 0)
	table := &output.Printer{W: tw}
	table.Println("NAME\tIMAGE\tCOMMAND\tSERVICE\tCREATED\tSTATUS\tPORTS")
	for _, r := range rows {
		table.Printf("%s\t%s\t%q\t%s\t%s\t%s\t%s\n", r.Name, r.Image, r.Command, r.Service, r.Created, r.Status, r.Ports)
	}
	if table.Err != nil {
		return table.Err
	}
	return tw.Flush()
}

func contains(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}
	return false
}

func (e *Engine) serviceName(dns string) string {
	for _, n := range e.Project.ServiceNames() {
		if dnsName(n) == dns {
			return n
		}
	}
	return dns
}

func (e *Engine) container(p *corev1.Pod, bindings []target.Binding) Container {
	c := Container{Name: containerName(p), Service: e.serviceName(p.Labels[render.LabelService])}
	if len(p.Spec.Containers) > 0 {
		k := p.Spec.Containers[0]
		c.Image = k.Image
		c.Command = truncate(strings.Join(append(append([]string{}, k.Command...), k.Args...), " "), 20)
	}
	c.Created = ago(p.CreationTimestamp.Time)
	c.State, c.Status, c.Health, c.ExitCode = podStatus(p)
	c.Ports = portsColumn(p, c.Service, bindings)
	return c
}

// portsColumn lists published ports as docker does (host:port->port/proto),
// then the ports the container only exposes (port/proto).
func portsColumn(p *corev1.Pod, service string, bindings []target.Binding) string {
	var ports []string
	published := map[int32]bool{}
	for _, b := range bindings {
		if b.Service != service {
			continue
		}
		ip := b.HostIP
		if ip == "" {
			ip = anyAddress
		}
		ports = append(ports, fmt.Sprintf("%s:%s->%d/%s", ip, b.HostPort, b.Target, b.Protocol))
		published[int32(b.Target)] = true
	}
	if len(p.Spec.Containers) > 0 {
		for _, cp := range p.Spec.Containers[0].Ports {
			if !published[cp.ContainerPort] {
				ports = append(ports, fmt.Sprintf("%d/%s", cp.ContainerPort, strings.ToLower(string(cp.Protocol))))
			}
		}
	}
	sort.Strings(ports)
	return strings.Join(ports, ", ")
}

// podStatus renders a pod's state the way docker describes a container's.
func podStatus(p *corev1.Pod) (state, status, health string, exit int32) {
	if p.DeletionTimestamp != nil {
		return "removing", "Removing", "", 0
	}
	if len(p.Status.ContainerStatuses) == 0 {
		return stateCreated, statusCreated, "", 0
	}
	cst := &p.Status.ContainerStatuses[0]
	hasProbe := len(p.Spec.Containers) > 0 && p.Spec.Containers[0].ReadinessProbe != nil
	switch {
	case cst.State.Running != nil:
		status, health = runningStatus(cst, hasProbe)
		return stateRunning, status, health, 0
	case cst.State.Terminated != nil:
		t := cst.State.Terminated
		return stateExited, fmt.Sprintf(
			"Exited (%d) %s ago",
			t.ExitCode,
			duration(time.Since(t.FinishedAt.Time)),
		), "", t.ExitCode
	case cst.State.Waiting != nil:
		return waitingStatus(cst)
	default:
		return stateCreated, statusCreated, "", 0
	}
}

// runningStatus is "Up 5 minutes", with the health docker would show when the
// service has a healthcheck.
func runningStatus(cst *corev1.ContainerStatus, hasProbe bool) (status, health string) {
	up := time.Since(cst.State.Running.StartedAt.Time)
	status = "Up " + duration(up)
	if !hasProbe {
		return status, ""
	}
	switch {
	case cst.Ready:
		health = healthHealthy
	case up < time.Minute:
		health = healthStarting
	default:
		health = healthUnhealthy
	}
	label := health
	if health == healthStarting {
		label = "health: starting"
	}
	return status + " (" + label + ")", health
}

// waitingStatus describes a container that is not running yet, or is
// between restarts.
func waitingStatus(cst *corev1.ContainerStatus) (state, status, health string, exit int32) {
	w := cst.State.Waiting
	switch w.Reason {
	case "CrashLoopBackOff":
		code, when := int32(0), ""
		if t := cst.LastTerminationState.Terminated; t != nil {
			code = t.ExitCode
			when = " " + duration(time.Since(t.FinishedAt.Time)) + " ago"
		}
		return stateRestarting, fmt.Sprintf("Restarting (%d)%s", code, when), "", code
	case "ContainerCreating", "PodInitializing":
		return stateCreated, statusCreated, "", 0
	default:
		return stateCreated, w.Reason, "", 0
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func ago(t time.Time) string { return duration(time.Since(t)) + " ago" }

// duration formats like docker: "5 seconds", "About a minute", "3 hours".
func duration(d time.Duration) string {
	switch s := int(d.Seconds()); {
	case s < 1:
		return "Less than a second"
	case s == 1:
		return "1 second"
	case s < 60:
		return fmt.Sprintf("%d seconds", s)
	case d.Minutes() < 2:
		return "About a minute"
	case d.Minutes() < 60:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d.Hours() < 2:
		return "About an hour"
	case d.Hours() < 48:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}
