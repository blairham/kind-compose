// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"io"
	"os"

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

// newRuntime is the cluster-providers runtime the project's clusters come
// from, finding plugins through o.Plugins.
func newRuntime(o Options, errw io.Writer) (*clusters.Runtime, error) {
	dir, err := target.RuntimeStateDir()
	if err != nil {
		return nil, err
	}
	return clusters.NewRuntime(clusters.RuntimeOptions{
		Plugins:  o.Plugins,
		Stderr:   errw,
		StateDir: dir,
		Env:      os.Environ(),
	})
}

// selectTarget builds the project's target: the backend, or the
// kind-compose.yml target --target selects. The name is the target's or the
// backend's.
func selectTarget(
	ctx context.Context, o Options, f *config.File, project string, errw io.Writer,
) (string, target.Target, error) {
	backend, err := usesBackend(o, f)
	if err != nil {
		return "", nil, err
	}
	rt, err := newRuntime(o, errw)
	if err != nil {
		return "", nil, err
	}
	if !backend {
		tname, tcfg, serr := f.Select(o.Target)
		if serr != nil {
			return "", nil, serr
		}
		return targetFor(ctx, rt, o, project, tname, tcfg, f)
	}
	record, err := target.ReadBackendRecord(project)
	if err != nil {
		return "", nil, err
	}
	res, _, err := clusters.Resolve(ctx, rt, f.Dir, o.Backend, record, o.SetEnv)
	if err != nil {
		return "", nil, err
	}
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
		reg, rerr := rt.Registry(ctx)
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
