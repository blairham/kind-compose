// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/blairham/stack-spec/backends"

	"github.com/blairham/kind-compose/internal/clusters"
	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/target"
)

// errTargetAndBackend refuses --target beside a backend flag: one names a
// kind-compose.yml target, the other a backend, and only one can run.
var errTargetAndBackend = errors.New(
	"--target names a kind-compose.yml target, and --backend, --cluster and --vcluster choose a backend: give one or the other",
)

// usesBackend reports whether the project runs on a backend: a backend
// flag was given, or the project has a backends.yaml and no --target.
func usesBackend(o Options, f *config.File) (bool, error) {
	if o.Backend.Given() {
		if o.Target != "" {
			return false, errTargetAndBackend
		}
		return true, nil
	}
	return o.Target == "" && clusters.ProjectFile(f.Dir), nil
}

// StateDir is kind-compose's state directory: $XDG_DATA_HOME/kind-compose,
// or KIND_COMPOSE_STATE_DIR.
func StateDir() (string, error) { return target.StateDir() }

// newRuntime is the cluster-providers runtime the project's clusters come
// from, finding plugins through o.Plugins.
func newRuntime(o Options, errw io.Writer) (*clusters.Runtime, error) {
	dir, err := target.RuntimeStateDir()
	if err != nil {
		return nil, err
	}
	return clusters.NewRuntime(clusters.RuntimeOptions{
		Plugins:  o.Plugins,
		Engines:  o.Engines,
		Stderr:   errw,
		StateDir: dir,
		Env:      os.Environ(),
	})
}

// Plan is what a project runs on, decided before its compose files are
// loaded: kind-compose.yml, the runtime, and, when the project runs on a
// backend, the backend resolved under the record of the environment named
// Name. A backend whose engine is not kind-compose runs stack.yaml, not
// the compose files (Plan.StackEngine).
type Plan struct {
	File     *config.File
	Runtime  *clusters.Runtime
	Resolved *backends.Resolved
	// Name is the environment whose record Resolved was resolved under.
	Name string
}

// Prepare loads kind-compose.yml and, when the project runs on a backend,
// resolves it, launching the plugins it needs.
//
// The record is read for name (the stack's name, for a stack engine), else
// -p, kind-compose.yml's name: or the directory's name; a compose project
// whose files name it otherwise is resolved again under its own record by
// [New], on the same runtime.
func Prepare(ctx context.Context, o Options, name string, errw io.Writer) (*Plan, error) {
	f, err := loadFile(o)
	if err != nil {
		return nil, err
	}
	backend, err := usesBackend(o, f)
	if err != nil {
		return nil, err
	}
	rt, err := newRuntime(o, errw)
	if err != nil {
		return nil, err
	}
	p := &Plan{File: f, Runtime: rt}
	if !backend {
		return p, nil
	}
	p.Name = planName(o, f, name)
	if p.Resolved, err = resolve(ctx, rt, o, f, p.Name); err != nil {
		return nil, err
	}
	return p, nil
}

// Again resolves the plan's backend under the record of the environment
// named name, if it is not the one it was resolved for: the stack's name
// is known only once stack.yaml is read.
func (p *Plan) Again(ctx context.Context, o Options, name string) error {
	if p.Resolved == nil || name == p.Name {
		return nil
	}
	res, err := resolve(ctx, p.Runtime, o, p.File, name)
	if err != nil {
		return err
	}
	p.Resolved, p.Name = res, name
	return nil
}

// StackEngine is the backend's engine when it is not kind-compose: the
// project is then stack.yaml, run by that engine. Empty for a compose
// project.
func (p *Plan) StackEngine() string {
	if p.Resolved == nil {
		return ""
	}
	if e := p.Resolved.Engine.Value; e != "" && e != clusters.Engine {
		return e
	}
	return ""
}

// planName is name, else -p, else kind-compose.yml's name:, else the
// project directory's name.
func planName(o Options, f *config.File, name string) string {
	switch {
	case name != "":
		return name
	case o.ProjectName != "":
		return o.ProjectName
	case f.Name != "":
		return f.Name
	}
	return filepath.Base(f.Dir)
}

func resolve(
	ctx context.Context,
	rt *clusters.Runtime,
	o Options,
	f *config.File,
	name string,
) (*backends.Resolved, error) {
	record, err := target.ReadBackendRecord(name)
	if err != nil {
		return nil, err
	}
	res, _, err := clusters.Resolve(ctx, rt, f.Dir, o.Backend, record, o.SetEnv)
	return res, err
}

// selectTarget builds the project's target: the backend, or the
// kind-compose.yml target --target selects. The name is the target's or the
// backend's.
func selectTarget(ctx context.Context, o Options, plan *Plan, project string) (string, target.Target, error) {
	f, rt := plan.File, plan.Runtime
	if plan.Resolved == nil {
		tname, tcfg, serr := f.Select(o.Target)
		if serr != nil {
			return "", nil, serr
		}
		return targetFor(ctx, rt, o, project, tname, tcfg, f)
	}
	if err := plan.Again(ctx, o, project); err != nil {
		return "", nil, err
	}
	if e := plan.StackEngine(); e != "" {
		return "", nil, fmt.Errorf("the backend's engine is %s: the project's compose files do not run with it", e)
	}
	res := plan.Resolved
	var eo clusters.EngineOptions
	if v, ok := res.EngineOptions.Value.(*clusters.EngineOptions); ok && v != nil {
		eo = *v
	}
	t, err := target.NewBackend(project, res, rt, target.BackendOptions{
		Dir: f.Dir, VolumeSize: eo.VolumeSize, StorageClass: eo.StorageClass,
	})
	if err != nil {
		return "", nil, err
	}
	name := res.Backend.Value
	if name == "" {
		name = res.Provider.Value
	}
	return name, t, nil
}

// targetFor runs a kind-compose.yml target as the backend it translates to
// (clusters.FromTarget), with KIND_COMPOSE_SET's and --set's overrides
// applied as to any backend. A provider target whose plugin an earlier
// release recorded is refused: only the release that set it up can tear it
// down. A target no provider here runs is refused too.
func targetFor(
	ctx context.Context, rt *clusters.Runtime, o Options, project, tname string, tcfg config.Target, f *config.File,
) (string, target.Target, error) {
	if tcfg.Provider != "" && target.HasProviderRecord(project, tname) {
		return "", nil, &target.ProviderRecordError{Target: tname, Provider: tcfg.Provider}
	}
	tr, ok, err := clusters.FromTarget(tname, tcfg, os.UserHomeDir)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, &target.PluginTargetError{Target: tname, Provider: tcfg.Provider}
	}
	if len(o.SetEnv) > 0 || len(o.Backend.Sets) > 0 {
		// The provider's options are checked against its schema: a plugin
		// (kind-aws's) is launched for them.
		reg, rerr := rt.Registry(ctx, tr.Resolved.Provider.Value)
		if rerr != nil {
			return "", nil, rerr
		}
		if oerr := backends.Override(tr.Resolved, reg, o.SetEnv, o.Backend.Sets); oerr != nil {
			return "", nil, oerr
		}
	}
	volumeSize, storageClass := tcfg.VolumeSize, tcfg.StorageClass
	if v, ok := tr.Resolved.EngineOptions.Value.(*clusters.EngineOptions); ok && v != nil {
		volumeSize, storageClass = v.VolumeSize, v.StorageClass
	}
	t, err := target.NewBackend(project, tr.Resolved, rt, target.BackendOptions{
		Dir: f.Dir, VolumeSize: volumeSize, StorageClass: storageClass,
	})
	return tname, t, err
}
