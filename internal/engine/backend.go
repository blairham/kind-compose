// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"os"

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

// selectTarget builds the project's target: the backend, or the
// kind-compose.yml target --target selects. The name is the target's or the
// backend's.
func selectTarget(ctx context.Context, o Options, f *config.File, project string) (string, target.Target, error) {
	backend, err := usesBackend(o, f)
	if err != nil {
		return "", nil, err
	}
	if !backend {
		tname, tcfg, serr := f.Select(o.Target)
		if serr != nil {
			return "", nil, serr
		}
		return targetFor(project, tname, tcfg, o, f)
	}
	drivers, err := clusters.Drivers()
	if err != nil {
		return "", nil, err
	}
	reg, err := clusters.Registry(drivers)
	if err != nil {
		return "", nil, err
	}
	record, err := target.ReadBackendRecord(project)
	if err != nil {
		return "", nil, err
	}
	res, err := clusters.Resolve(ctx, reg, f.Dir, o.Backend, record)
	if err != nil {
		return "", nil, err
	}
	var eo clusters.EngineOptions
	if v, ok := res.EngineOptions.Value.(*clusters.EngineOptions); ok && v != nil {
		eo = *v
	}
	t, err := target.NewBackend(project, res, drivers, target.BackendOptions{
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
// (clusters.FromTarget). A target no provider here can run, and a provider
// target whose plugin made what the project runs on (its record is there),
// keep running through the plugin: down -v must reach the build that set
// it up.
func targetFor(project, tname string, tcfg config.Target, o Options, f *config.File) (string, target.Target, error) {
	if tcfg.Provider != "" && target.HasProviderRecord(project, tname) {
		t, err := target.New(project, tname, tcfg, o.Providers)
		return tname, t, err
	}
	tr, ok, err := clusters.FromTarget(tname, tcfg, os.UserHomeDir)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		t, terr := target.New(project, tname, tcfg, o.Providers)
		return tname, t, terr
	}
	drivers, err := clusters.Drivers()
	if err != nil {
		return "", nil, err
	}
	t, err := target.NewBackend(project, tr.Resolved, drivers, target.BackendOptions{
		Dir: f.Dir, VolumeSize: tcfg.VolumeSize, StorageClass: tcfg.StorageClass,
	})
	return tname, t, err
}
