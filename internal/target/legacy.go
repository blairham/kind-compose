// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/blairham/kind-compose/internal/compose"
)

// HasProviderRecord reports whether a release before 0.18 ran project's
// target name through a target provider plugin and recorded it: what that
// plugin made is torn down only by the release that set it up.
func HasProviderRecord(project, name string) bool {
	base, err := StateDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(base, compose.DNSName(project), "provider-"+compose.DNSName(name), "provider.json"))
	return err == nil
}

// ProviderRecordError is a project a target provider plugin set up, which
// this release no longer runs.
type ProviderRecordError struct {
	Target, Provider string
}

func (e *ProviderRecordError) Error() string {
	return fmt.Sprintf("target %s was set up through the %s target provider plugin, which kind-compose no longer runs: "+
		"tear it down with kind-compose 0.17 (kind-compose down -v), then run up with this release", e.Target, e.Provider)
}

// PluginTargetError is a provider: target that no built-in provider runs.
type PluginTargetError struct {
	Target, Provider string
}

func (e *PluginTargetError) Error() string {
	return fmt.Sprintf("target %s: provider %s: target provider plugins are no longer supported; "+
		"name the cluster in backends.yaml and use -backend", e.Target, e.Provider)
}
