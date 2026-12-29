// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package stackmap maps a stack-spec stack onto a compose project: the one
// place that knows what each part of the neutral model means in compose. It
// writes a compose document, which the engine loads through the same
// compose-go loader as a compose file, so a stack and a compose file reach
// render as the same kind of project.
//
// What compose cannot honor is refused by Check, before anything runs, and
// never dropped: a kubernetes block (stack-spec's engine check), a build or
// host port (capabilities kind-compose's engine does not offer on a
// session), a bind mount, and a secret mounted as a file.
package stackmap

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/blairham/stack-spec/stack"
	"sigs.k8s.io/yaml"
)

// StackBlock is the stack-level compose block: what kind-compose reads from
// `compose:` beside services.
type StackBlock struct {
	// Project names the compose project, in place of the environment's
	// name. It is also the namespace.
	Project string `yaml:"project"`
}

// ServiceBlock is a service's compose block: the compose settings that have
// no spelling in the neutral model. Each is compose's own key, with
// compose's meaning.
type ServiceBlock struct {
	// Labels are the container's labels.
	Labels map[string]string `yaml:"labels"`
	// Restart is compose's restart policy: no, always, on-failure or
	// unless-stopped. Empty means unless-stopped, except for a service
	// another waits on to complete, which is no.
	Restart string `yaml:"restart"`
	// User is the user the container runs as (uid[:gid]).
	User string `yaml:"user"`
	// WorkingDir is the container's working directory.
	WorkingDir string `yaml:"workingDir"`
	// Hostname is the container's hostname.
	Hostname string `yaml:"hostname"`
	// StopGracePeriod is how long a stop waits, as a Go duration ("30s").
	StopGracePeriod string `yaml:"stopGracePeriod"`
	// ServiceAccount is the pod's ServiceAccount (x-kind-compose's).
	ServiceAccount string `yaml:"serviceAccount"`
}

var restarts = []string{"no", "always", "on-failure", "unless-stopped"}

// RefusalError is one thing kind-compose cannot honor in a stack, found by
// Check.
type RefusalError struct {
	Service  string
	Message  string
	Location stack.Location
}

func (p *RefusalError) Error() string {
	where := "the stack"
	if p.Service != "" {
		where = fmt.Sprintf("service %q", p.Service)
	}
	msg := fmt.Sprintf("engine %q cannot honor %s: %s", Engine, where, p.Message)
	if loc := p.Location.String(); loc != "" {
		msg = loc + ": " + msg
	}
	return msg
}

// Engine is the engine's name in messages.
const Engine = "kind-compose"

// Check is every problem kind-compose's own mapping finds in s that
// stack-spec's capability check does not: blocks that do not decode, and
// model features compose cannot express on a session. It changes nothing.
func Check(s *stack.Stack) []error {
	var problems []error
	if b, ok := s.Blocks[stack.Compose]; ok {
		var sb StackBlock
		if err := b.Decode(&sb); err != nil {
			problems = append(problems, &RefusalError{Message: err.Error(), Location: b.Location()})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Services)) {
		problems = append(problems, checkService(name, s.Services[name])...)
	}
	return problems
}

// checkService is Check for one service.
func checkService(name string, svc stack.Service) []error {
	var problems []error
	if _, err := serviceBlock(svc); err != nil {
		problems = append(
			problems,
			&RefusalError{Service: name, Message: err.Error(), Location: svc.Blocks[stack.Compose].Location()},
		)
	}
	for _, v := range svc.Volumes {
		if v.Type == stack.VolumeBind {
			problems = append(problems, &RefusalError{Service: name, Message: fmt.Sprintf(
				"bind mount of %s: a session's nodes do not share this machine's files", v.Source,
			)})
		}
	}
	if r := svc.Readiness; r != nil {
		for _, port := range []string{httpPort(r), tcpPort(r)} {
			if _, ok := probePort(port, svc.Ports); port != "" && !ok {
				problems = append(problems, &RefusalError{Service: name, Message: fmt.Sprintf(
					"readiness port %q is neither a number nor one of the service's port names", port,
				)})
			}
		}
	}
	for _, env := range slices.Sorted(maps.Keys(svc.Secrets)) {
		if svc.Secrets[env].File != "" {
			problems = append(problems, &RefusalError{Service: name, Message: fmt.Sprintf(
				"secret %s is mounted as a file; kind-compose reads secrets into the environment only", env,
			)})
		}
	}
	return problems
}

func serviceBlock(svc stack.Service) (ServiceBlock, error) {
	var sb ServiceBlock
	b, ok := svc.Blocks[stack.Compose]
	if !ok {
		return sb, nil
	}
	if err := b.Decode(&sb); err != nil {
		return sb, err
	}
	if sb.Restart != "" && !slices.Contains(restarts, sb.Restart) {
		return sb, fmt.Errorf("compose.restart %q is not one of %s", sb.Restart, strings.Join(restarts, ", "))
	}
	if sb.StopGracePeriod != "" {
		if _, err := time.ParseDuration(sb.StopGracePeriod); err != nil {
			return sb, fmt.Errorf("compose.stopGracePeriod: %w", err)
		}
	}
	return sb, nil
}

// ProjectName is the compose project s runs as for an environment named
// env: the stack's compose.project, else env.
func ProjectName(s *stack.Stack, env string) (string, error) {
	if b, ok := s.Blocks[stack.Compose]; ok {
		var sb StackBlock
		if err := b.Decode(&sb); err != nil {
			return "", err
		}
		if sb.Project != "" {
			return sb.Project, nil
		}
	}
	return env, nil
}

// Document is the compose document s maps to, as YAML. Check must have
// passed. Every string in it is literal: the loader does not interpolate.
func Document(s *stack.Stack) ([]byte, error) {
	if errs := Check(s); len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	completes := map[string]bool{} // services another waits on to complete
	for _, svc := range s.Services {
		for dep, d := range svc.DependsOn {
			if d.Condition == stack.Completed {
				completes[dep] = true
			}
		}
	}
	services := map[string]any{}
	volumes := map[string]any{}
	for name, svc := range s.Services {
		out, err := service(name, svc, completes[name], volumes)
		if err != nil {
			return nil, err
		}
		services[name] = out
	}
	doc := map[string]any{"services": services}
	if len(volumes) > 0 {
		doc["volumes"] = volumes
	}
	return yaml.Marshal(doc)
}

func service(name string, svc stack.Service, completes bool, volumes map[string]any) (map[string]any, error) {
	sb, err := serviceBlock(svc)
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", name, err)
	}
	out := map[string]any{"image": svc.Image}
	// A shell-string command runs under /bin/sh -c, as the model says;
	// compose would split it into words instead.
	if argv := svc.Entrypoint.Argv(); len(argv) > 0 {
		out["entrypoint"] = argv
	}
	if argv := svc.Command.Argv(); len(argv) > 0 {
		out["command"] = argv
	}
	if len(svc.Environment) > 0 {
		out["environment"] = svc.Environment
	}
	if expose := exposed(svc.Ports); len(expose) > 0 {
		out["expose"] = expose
	}
	if vols := serviceVolumes(svc.Volumes, volumes); len(vols) > 0 {
		out["volumes"] = vols
	}
	if deps := dependsOn(svc.DependsOn); len(deps) > 0 {
		out["depends_on"] = deps
	}
	if svc.Replicas != nil {
		out["scale"] = *svc.Replicas
	}
	if res := resources(svc.Resources); res != nil {
		out["deploy"] = map[string]any{"resources": res}
	}
	composeKeys(out, sb, completes)
	ext, hc := readiness(svc.Readiness, svc.Ports)
	if hc != nil {
		out["healthcheck"] = hc
	}
	if sb.ServiceAccount != "" {
		ext["serviceAccount"] = sb.ServiceAccount
	}
	if env := secretEnv(svc.Secrets); len(env) > 0 {
		ext["secretEnv"] = env
	}
	if len(ext) > 0 {
		out["x-kind-compose"] = ext
	}
	return out, nil
}

// composeKeys sets what the service's compose block says, and the restart
// policy: unless-stopped, or no for a service another waits on to
// complete, unless the block says otherwise.
func composeKeys(out map[string]any, sb ServiceBlock, completes bool) {
	restart := sb.Restart
	if restart == "" {
		restart = "unless-stopped"
		if completes {
			restart = "no"
		}
	}
	out["restart"] = restart
	for key, v := range map[string]string{
		"user": sb.User, "working_dir": sb.WorkingDir, "hostname": sb.Hostname, "stop_grace_period": sb.StopGracePeriod,
	} {
		if v != "" {
			out[key] = v
		}
	}
	if len(sb.Labels) > 0 {
		out["labels"] = sb.Labels
	}
}

// exposed are the service's container ports, as compose's expose: reachable
// by the service's name inside the project, published on no host port.
func exposed(ports []stack.Port) []string {
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		e := strconv.Itoa(p.Container)
		if p.Protocol == stack.UDP {
			e += "/udp"
		}
		out = append(out, e)
	}
	return out
}

func serviceVolumes(vs []stack.Volume, volumes map[string]any) []any {
	out := make([]any, 0, len(vs))
	for _, v := range vs {
		switch v.Type {
		case stack.VolumeTemp:
			m := map[string]any{"type": "tmpfs", "target": v.Target}
			if v.Size != "" {
				m["tmpfs"] = map[string]any{"size": memory(v.Size)}
			}
			out = append(out, m)
		default: // named or anonymous; Check refused bind mounts
			m := map[string]any{"type": "volume", "target": v.Target, "read_only": v.ReadOnly}
			if v.Source != "" {
				volumes[v.Source] = map[string]any{}
				m["source"] = v.Source
			}
			out = append(out, m)
		}
	}
	return out
}

func dependsOn(deps map[string]stack.Dependency) map[string]any {
	out := make(map[string]any, len(deps))
	for name, d := range deps {
		cond := "service_started"
		switch d.Condition {
		case stack.Ready:
			cond = "service_healthy"
		case stack.Completed:
			cond = "service_completed_successfully"
		}
		out[name] = map[string]any{"condition": cond}
	}
	return out
}

func resources(r *stack.Resources) map[string]any {
	if r == nil {
		return nil
	}
	part := func(cpu, mem string) map[string]any {
		m := map[string]any{}
		if cpu != "" {
			m["cpus"] = cpus(cpu)
		}
		if mem != "" {
			m["memory"] = memory(mem)
		}
		return m
	}
	out := map[string]any{}
	if l := part(r.CPULimit, r.MemoryLimit); len(l) > 0 {
		out["limits"] = l
	}
	if q := part(r.CPURequest, r.MemoryRequest); len(q) > 0 {
		out["reservations"] = q
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cpus is a Kubernetes CPU quantity (500m, 2) as compose's cpus ("0.5").
func cpus(q string) string {
	if m, ok := strings.CutSuffix(q, "m"); ok {
		if n, err := strconv.Atoi(m); err == nil {
			return strconv.FormatFloat(float64(n)/1000, 'f', -1, 64)
		}
	}
	return q
}

// memory is a Kubernetes memory quantity (256Mi, 1Gi) as compose's bytes
// string (256m, 1g): compose's units are binary.
func memory(q string) string {
	for k8s, c := range map[string]string{"Ki": "k", "Mi": "m", "Gi": "g", "Ti": "t"} {
		if n, ok := strings.CutSuffix(q, k8s); ok {
			return n + c
		}
	}
	return q
}

// readiness maps the model's probe: HTTP and TCP onto x-kind-compose's
// native probes, exec onto a compose healthcheck.
func readiness(r *stack.Readiness, ports []stack.Port) (map[string]any, map[string]any) {
	ext := map[string]any{}
	if r == nil {
		return ext, nil
	}
	switch {
	case r.HTTP != nil:
		port, _ := probePort(r.HTTP.Port, ports) // Check refused one that is neither
		ext["readinessHTTP"] = map[string]any{"path": r.HTTP.Path, "port": port}
		return ext, nil
	case r.TCP != nil:
		port, _ := probePort(r.TCP.Port, ports)
		ext["readinessTCP"] = map[string]any{"port": port}
		return ext, nil
	case len(r.Exec) > 0:
		hc := map[string]any{"test": append([]string{"CMD"}, r.Exec...)}
		for key, d := range map[string]time.Duration{"interval": r.Interval, "timeout": r.Timeout, "start_period": r.StartPeriod} {
			if d > 0 {
				hc[key] = d.String()
			}
		}
		if r.Retries > 0 {
			hc["retries"] = r.Retries
		}
		return ext, hc
	}
	return ext, nil
}

// secretEnv maps environment secrets onto x-kind-compose's secretEnv: a
// key of a Secret in the environment's namespace. A reference with no Key
// reads the key named like the variable.
func secretEnv(secrets map[string]stack.SecretRef) map[string]any {
	out := make(map[string]any, len(secrets))
	for env, ref := range secrets {
		key := ref.Key
		if key == "" {
			key = env
		}
		out[env] = map[string]any{"secret": ref.Ref, "key": key}
	}
	return out
}

func httpPort(r *stack.Readiness) string {
	if r.HTTP == nil {
		return ""
	}
	return r.HTTP.Port
}

func tcpPort(r *stack.Readiness) string {
	if r.TCP == nil {
		return ""
	}
	return r.TCP.Port
}

// probePort is a probe's port, a number or the name of one of the
// service's ports, as the number kind-compose's probes take.
func probePort(port string, ports []stack.Port) (int, bool) {
	if n, err := strconv.Atoi(port); err == nil {
		return n, true
	}
	for _, p := range ports {
		if p.Name != "" && p.Name == port {
			return p.Container, true
		}
	}
	return 0, false
}
