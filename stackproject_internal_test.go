// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/stack-spec/backends"
	"github.com/blairham/stack-spec/stack"

	"github.com/blairham/kind-compose/internal/stackrun"
)

// stackProject is a project on a backend whose engine is not kind-compose.
func stackProject(t *testing.T) *Project {
	t.Helper()
	res := &backends.Resolved{
		Provider: backends.Value[string]{Value: "docker"},
		Engine:   backends.Value[string]{Value: "docker-compose"},
	}
	s := &stack.Stack{Name: "shop", Services: map[string]stack.Service{"web": {}, "db": {}}}
	env, err := stackrun.Open(nil, res, s, stackrun.Options{Dir: t.TempDir(), StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return &Project{s: env}
}

// Every operation but up, down and ps is refused for a stack, naming its
// engine, before anything is asked of a cluster.
func TestAStackRefusesTheComposeOperations(t *testing.T) {
	p := stackProject(t)
	ctx := t.Context()
	for name, op := range map[string]func() error{
		"start":      func() error { return p.Start(ctx, nil) },
		"stop":       func() error { return p.Stop(ctx, nil, nil) },
		"restart":    func() error { return p.Restart(ctx, nil, nil) },
		"kill":       func() error { return p.Kill(ctx, nil) },
		"rm":         func() error { return p.Rm(ctx, nil, false) },
		"logs":       func() error { return p.Logs(ctx, LogsOptions{}) },
		"exec":       func() error { return p.Exec(ctx, ExecOptions{}) },
		"run":        func() error { return p.Run(ctx, RunOptions{}) },
		"port":       func() error { return p.Port(ctx, "web", 80, "tcp") },
		"images":     func() error { return p.Images(ctx, nil) },
		"build":      func() error { return p.Build(ctx, nil, false, false) },
		"pull":       func() error { return p.Pull(ctx, nil, false) },
		"push":       func() error { return p.Push(ctx, nil) },
		"config":     func() error { return p.Config("yaml", false, false) },
		"convert":    func() error { return p.Convert(ctx) },
		"kubeconfig": func() error { return p.Kubeconfig(ctx) },
		"kubeconfig --export": func() error {
			return p.ExportKubeconfig(ctx, filepath.Join(t.TempDir(), "config"))
		},
		"describe":   func() error { _, err := p.Describe(ctx); return err },
		"up --scale": func() error { return p.SetScale("web", 2) },
	} {
		var re *stackrun.RefusedError
		if err := op(); !errors.As(err, &re) || re.Command != name || re.Engine != "docker-compose" {
			t.Errorf("%s: %v, want a RefusedError naming docker-compose", name, err)
		}
	}
	if p.Name() != "shop" || p.Engine() != "docker-compose" || p.TargetName() != "docker" ||
		strings.Join(p.Services(), ",") != "db,web" {
		t.Errorf("name %q, engine %q, target %q, services %v", p.Name(), p.Engine(), p.TargetName(), p.Services())
	}
}

// up, down and ps refuse the options a stack engine cannot honor.
func TestAStackRefusesComposeOptions(t *testing.T) {
	p := stackProject(t)
	ctx := t.Context()
	for name, op := range map[string]func() error{
		"up services":            func() error { return p.Up(ctx, UpOptions{Services: []string{"web"}}) },
		"up --build":             func() error { return p.Up(ctx, UpOptions{Build: true}) },
		"up --export-kubeconfig": func() error { return p.Up(ctx, UpOptions{ExportKubeconfig: true}) },
		"down --rmi":             func() error { return p.Down(ctx, DownOptions{RemoveImages: "local"}) },
		"ps --format":            func() error { return p.Ps(ctx, PsOptions{Format: "json"}) },
		"ps --services":          func() error { return p.Ps(ctx, PsOptions{ListOnly: true}) },
	} {
		if err := op(); err == nil || !strings.Contains(err.Error(), "docker-compose") {
			t.Errorf("%s: %v, want a refusal naming docker-compose", name, err)
		}
	}
	if err := stackUpOptions("x", UpOptions{Detach: true, Wait: true, CreateCluster: "never"}); err != nil {
		t.Errorf("up -d --wait --create-cluster refused: %v", err)
	}
}
