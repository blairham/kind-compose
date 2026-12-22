// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package docker drives the docker CLI: builds, image lookups, image export
// and the small containers kind-compose runs beside a kind cluster. The CLI
// rather than the API because builds go through buildx exactly as
// `docker compose build` does, with the user's contexts and credentials.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
)

// Binary is the docker CLI; overridable for tests.
var Binary = "docker"

// Output runs docker and returns stdout. A failure carries docker's stderr.
func Output(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, Binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("docker %s: %s", args[0], msg)
	}
	return out, nil
}

// Run runs docker with its output streamed to w.
func Run(ctx context.Context, w io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, Binary, args...)
	cmd.Stdout, cmd.Stderr = w, w
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker %s: %w", args[0], err)
	}
	return nil
}

// ImageID returns the local image's ID, or "" when docker does not have it.
func ImageID(ctx context.Context, ref string) string {
	out, err := Output(ctx, "image", "inspect", "--format", "{{.Id}}", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Healthcheck returns the HEALTHCHECK baked into a local image, or nil.
func Healthcheck(ctx context.Context, ref string) *types.HealthCheckConfig {
	out, err := Output(ctx, "image", "inspect", "--format", "{{json .Config.Healthcheck}}", ref)
	if err != nil {
		return nil
	}
	var hc struct {
		Test          []string
		Interval      time.Duration
		Timeout       time.Duration
		StartPeriod   time.Duration
		StartInterval time.Duration
		Retries       uint64
	}
	if json.Unmarshal(out, &hc) != nil || len(hc.Test) == 0 {
		return nil
	}
	dur := func(d time.Duration) *types.Duration {
		if d == 0 {
			return nil
		}
		v := types.Duration(d)
		return &v
	}
	cfg := &types.HealthCheckConfig{
		Test:          types.HealthCheckTest(hc.Test),
		Interval:      dur(hc.Interval),
		Timeout:       dur(hc.Timeout),
		StartPeriod:   dur(hc.StartPeriod),
		StartInterval: dur(hc.StartInterval),
	}
	if hc.Retries > 0 {
		cfg.Retries = &hc.Retries
	}
	return cfg
}

// ServerArch is the docker engine's architecture in Go's spelling (arm64,
// amd64): the platform a kind node runs.
func ServerArch(ctx context.Context) string {
	out, err := Output(ctx, "version", "--format", "{{.Server.Arch}}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Build builds one compose service's image, as `docker compose build` would.
//
// platform ("linux/amd64"), when set, is the cluster's: a build: section's
// own single platform wins over it, and "" leaves docker's default.
func Build(
	ctx context.Context,
	w io.Writer,
	image string,
	b *types.BuildConfig,
	secrets types.Secrets,
	noCache, pull bool,
	platform string,
) error {
	if len(b.Platforms) == 0 && platform != "" {
		bc := *b
		bc.Platforms = types.StringList{platform}
		b = &bc
	}
	sargs, err := secretArgs(b, secrets, os.LookupEnv)
	if err != nil {
		return fmt.Errorf("building %s: %w", image, err)
	}
	args := buildArgs(image, b, noCache, pull)
	// The context stays last: docker build takes it as its one positional.
	args = append(args[:len(args)-1], append(sargs, args[len(args)-1])...)
	cmd := exec.CommandContext(ctx, Binary, args...)
	cmd.Stdout, cmd.Stderr = w, w
	cmd.Env = append(os.Environ(), "DOCKER_BUILDKIT=1")
	if b.DockerfileInline != "" {
		cmd.Stdin = strings.NewReader(b.DockerfileInline)
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building %s: %w", image, err)
	}
	return nil
}

// buildArgs is the `docker build` command line for one service.
func buildArgs(image string, b *types.BuildConfig, noCache, pull bool) []string {
	args := []string{"build", "--tag", image}
	for _, t := range b.Tags {
		args = append(args, "--tag", t)
	}
	args = append(args, buildFileArgs(b)...)
	args = append(args, buildValueArgs(b)...)
	args = append(args, buildSwitchArgs(b, noCache, pull)...)
	return append(args, b.Context)
}

// secretArgs are the --secret options for a build section's secrets, resolved
// against the project's top-level secrets as `docker compose build` resolves
// them: the id a Dockerfile's RUN --mount=type=secret names is the reference's
// target, else its source. Only where the value lives goes on the command line
// (env= or src=), never the value, so it stays out of ps and the logs.
//
// A secret docker would mount empty is an error instead: a build that needs
// one and gets nothing fails later, at a step that does not say why.
func secretArgs(
	b *types.BuildConfig, defs types.Secrets, lookup func(string) (string, bool),
) ([]string, error) {
	var args []string
	for _, ref := range b.Secrets {
		def, ok := defs[ref.Source]
		if !ok {
			return nil, fmt.Errorf("build secret %q: no top-level secrets entry of that name", ref.Source)
		}
		id := ref.Source
		if ref.Target != "" {
			id = ref.Target
		}
		switch {
		case def.Environment != "":
			if _, set := lookup(def.Environment); !set {
				return nil, fmt.Errorf("build secret %q: $%s is not set", ref.Source, def.Environment)
			}
			args = append(args, "--secret", "id="+id+",env="+def.Environment)
		case def.File != "":
			args = append(args, "--secret", "id="+id+",src="+def.File)
		default:
			return nil, fmt.Errorf(
				"build secret %q: only environment: and file: sources can be passed to a build", ref.Source,
			)
		}
	}
	return args, nil
}

// buildFileArgs choose the Dockerfile and stage.
func buildFileArgs(b *types.BuildConfig) []string {
	var args []string
	switch {
	case b.DockerfileInline != "":
		args = append(args, "--file", "-")
	case b.Dockerfile != "":
		// compose resolves dockerfile against the build context; docker
		// build's --file resolves against the working directory.
		df := b.Dockerfile
		if !filepath.IsAbs(df) && !strings.Contains(b.Context, "://") {
			df = filepath.Join(b.Context, df)
		}
		args = append(args, "--file", df)
	}
	if b.Target != "" {
		args = append(args, "--target", b.Target)
	}
	return args
}

// buildValueArgs are the repeated key=value options, in a stable order.
func buildValueArgs(b *types.BuildConfig) []string {
	var args []string
	for _, k := range sortedKeys(b.Args) {
		if v := b.Args[k]; v != nil {
			args = append(args, "--build-arg", k+"="+*v)
		} else {
			args = append(args, "--build-arg", k)
		}
	}
	for _, k := range sortedKeys(b.Labels) {
		args = append(args, "--label", k+"="+b.Labels[k])
	}
	for _, k := range sortedKeys(b.AdditionalContexts) {
		args = append(args, "--build-context", k+"="+b.AdditionalContexts[k])
	}
	for _, c := range b.CacheFrom {
		args = append(args, "--cache-from", c)
	}
	for _, c := range b.CacheTo {
		args = append(args, "--cache-to", c)
	}
	for _, host := range sortedKeys(b.ExtraHosts) {
		for _, ip := range b.ExtraHosts[host] {
			args = append(args, "--add-host", host+":"+ip)
		}
	}
	return args
}

// buildSwitchArgs are the single-valued options and flags.
func buildSwitchArgs(b *types.BuildConfig, noCache, pull bool) []string {
	var args []string
	if b.Network != "" {
		args = append(args, "--network", b.Network)
	}
	if b.ShmSize > 0 {
		args = append(args, "--shm-size", fmt.Sprint(int64(b.ShmSize)))
	}
	if len(b.Platforms) == 1 {
		args = append(args, "--platform", b.Platforms[0])
	}
	if b.NoCache || noCache {
		args = append(args, "--no-cache")
	}
	if b.Pull || pull {
		args = append(args, "--pull")
	}
	for _, s := range b.SSH {
		if s.Path != "" {
			args = append(args, "--ssh", s.ID+"="+s.Path)
		} else {
			args = append(args, "--ssh", s.ID)
		}
	}
	return args
}

// Save streams `docker save` of one image for one platform. Saving a single
// platform matters: importing a multi-platform archive into a kind node fails
// with "content digest not found" when docker uses the containerd image
// store, because only one platform's layers are present locally.
func Save(ctx context.Context, ref, arch string) (io.ReadCloser, func() error, error) {
	try := func(args ...string) (io.ReadCloser, func() error, error) {
		cmd := exec.CommandContext(ctx, Binary, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, nil, err
		}
		wait := func() error {
			if err := cmd.Wait(); err != nil {
				return fmt.Errorf("docker save %s: %s", ref, strings.TrimSpace(stderr.String()))
			}
			return nil
		}
		return out, wait, nil
	}
	if arch != "" {
		// Older engines have no --platform; probe before streaming.
		if help, err := Output(ctx, "save", "--help"); err == nil && bytes.Contains(help, []byte("--platform")) {
			return try("save", "--platform", "linux/"+arch, ref)
		}
	}
	return try("save", ref)
}

// Container describes a container found by label.
type Container struct {
	ID     string
	Name   string
	State  string
	Labels map[string]string
	// StartedAt is when the container last started, by the docker
	// engine's clock (which a kind node's kubelet shares).
	StartedAt time.Time
}

// StateRunning is a running container's State.
const StateRunning = "running"

// ErrNotFound is returned when a container does not exist.
var ErrNotFound = errors.New("not found")

// Inspect returns a container's state.
func Inspect(ctx context.Context, name string) (*Container, error) {
	out, err := Output(ctx, "container", "inspect", "--format", "{{json .}}", name)
	if err != nil {
		if strings.Contains(err.Error(), "No such") || strings.Contains(err.Error(), "no such") {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var raw struct {
		ID    string `json:"Id"`
		Name  string
		State struct {
			Status    string
			StartedAt time.Time
		}
		Config struct{ Labels map[string]string }
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	return &Container{
		ID:        raw.ID,
		Name:      strings.TrimPrefix(raw.Name, "/"),
		State:     raw.State.Status,
		Labels:    raw.Config.Labels,
		StartedAt: raw.State.StartedAt,
	}, nil
}

// BindSources returns the host paths bind-mounted into a container.
func BindSources(ctx context.Context, name string) ([]string, error) {
	out, err := Output(ctx, "container", "inspect", "--format", "{{json .Mounts}}", name)
	if err != nil {
		return nil, err
	}
	var mounts []struct{ Type, Source string }
	if err := json.Unmarshal(out, &mounts); err != nil {
		return nil, err
	}
	var paths []string
	for _, m := range mounts {
		if m.Type == "bind" {
			paths = append(paths, m.Source)
		}
	}
	return paths, nil
}

// ImagePlatform is a local image's os/arch ("linux/amd64"), or "".
func ImagePlatform(ctx context.Context, ref string) string {
	out, err := Output(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Tag gives a local image another name.
func Tag(ctx context.Context, src, dst string) error {
	_, err := Output(ctx, "tag", src, dst)
	return err
}

// Push pushes an image, streaming docker's progress to w and returning
// docker's own message when it fails.
func Push(ctx context.Context, w io.Writer, ref string) error {
	cmd := exec.CommandContext(ctx, Binary, "push", ref)
	var stderr bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = io.MultiWriter(w, &stderr)
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// PortBinding is one published port of a container.
type PortBinding struct {
	ContainerPort string // e.g. "30001/tcp"
	HostIP        string
	HostPort      string
}

// Ports returns a container's published ports.
func Ports(ctx context.Context, name string) ([]PortBinding, error) {
	out, err := Output(ctx, "container", "inspect", "--format", "{{json .NetworkSettings.Ports}}", name)
	if err != nil {
		return nil, err
	}
	var m map[string][]struct{ HostIP, HostPort string }
	if err := json.Unmarshal(out, &m); err != nil {
		return nil, err
	}
	var res []PortBinding
	for cp, bs := range m {
		for _, b := range bs {
			res = append(res, PortBinding{ContainerPort: cp, HostIP: b.HostIP, HostPort: b.HostPort})
		}
	}
	return res, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
