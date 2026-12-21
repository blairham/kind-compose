// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import "github.com/compose-spec/compose-go/v2/types"

// Fill is a named volume Docker fills from the service's image while it is
// empty, "copy-up": the image's directory at Path, with its owners and modes,
// is copied into the volume before the container starts. It is how an image
// that runs as a non-root user (cp-kafka, uid 1000) can write a fresh volume
// at its own data directory. A target that can do the same does it
// (target.LoadRequest.Fills).
type Fill struct {
	Volume string // the resolved name, as Output.NamedVolumes has it
	Path   string // the mount path in the container
}

// fills are the volumes Docker would fill for s: its named volumes, except
// those mounted with nocopy or a subpath (Docker copies neither), and
// external ones, which kind-compose never writes.
func fills(p *types.Project, s *types.ServiceConfig) []Fill {
	var out []Fill
	for _, v := range s.Volumes {
		if v.Type != types.VolumeTypeVolume || v.Source == "" {
			continue
		}
		if v.Volume != nil && (v.Volume.NoCopy || v.Volume.Subpath != "") {
			continue
		}
		name := v.Source
		cfg, declared := p.Volumes[v.Source]
		if declared && bool(cfg.External) {
			continue
		}
		if declared && cfg.Name != "" {
			name = cfg.Name
		}
		out = append(out, Fill{Volume: name, Path: v.Target})
	}
	return out
}
