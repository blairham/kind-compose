// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package render

import (
	"fmt"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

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

// FillImage is the static busybox the claim fill borrows its tools from. It
// is copied into the pod, so the fill runs in the service's own image whether
// or not that image has a shell (distroless and scratch images have none).
const FillImage = "busybox:1.37.0-musl"

// Names of what fillClaims adds to a pod.
const (
	fillToolsInit   = "kc-fill-tools"
	fillInit        = "kc-fill"
	fillToolsVolume = "kc-fill-tools"
	fillToolsDir    = "/kc-fill-tools"
	fillMountRoot   = "/kc-fill"
)

// fillScript runs in the service's image, with busybox at $0's directory: for
// each pair of arguments (the image's directory, the claim mounted beside it)
// it copies the directory in while the claim is empty, owners and modes
// included, and gives the claim the directory's own owner and mode. busybox
// is called by path for every tool, since the image may have none.
const fillScript = `set -eu
bb=` + fillToolsDir + `/busybox
while [ $# -gt 0 ]; do
  src="$1" dst="$2"; shift 2
  if [ -n "$("$bb" ls -A "$dst")" ] || [ ! -d "$src" ]; then continue; fi
  "$bb" cp -a "$src/." "$dst/"
  "$bb" chown "$("$bb" stat -c %u:%g "$src")" "$dst"
  "$bb" chmod "$("$bb" stat -c %a "$src")" "$dst"
done
`

// fillClaims fills the service's claims as Docker fills an empty named volume,
// for a target whose volumes are claims, which kind-compose cannot reach
// before a pod mounts them: two init containers, one copying busybox into an
// emptyDir and one running the service's image as root with each claim
// mounted at /kc-fill/<n>, where its own path still shows the image's files.
func fillClaims(fills []Fill, spec *corev1.PodSpec, c *corev1.Container) {
	var args []string
	mounts := []corev1.VolumeMount{{Name: fillToolsVolume, MountPath: fillToolsDir, ReadOnly: true}}
	for _, f := range fills {
		for _, m := range c.VolumeMounts {
			if m.MountPath != f.Path || m.SubPath != "" {
				continue
			}
			dst := fmt.Sprintf("%s/%d", fillMountRoot, len(args)/2)
			mounts = append(mounts, corev1.VolumeMount{Name: m.Name, MountPath: dst})
			args = append(args, f.Path, dst)
		}
	}
	if len(args) == 0 {
		return
	}
	root, no := int64(0), false
	spec.Volumes = append(spec.Volumes, corev1.Volume{
		Name: fillToolsVolume, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
	})
	spec.InitContainers = append(spec.InitContainers,
		corev1.Container{
			Name:            fillToolsInit,
			Image:           FillImage,
			ImagePullPolicy: corev1.PullIfNotPresent,
			Command:         []string{"cp", "/bin/busybox", fillToolsDir + "/busybox"},
			VolumeMounts:    []corev1.VolumeMount{{Name: fillToolsVolume, MountPath: fillToolsDir}},
		},
		corev1.Container{
			Name:            fillInit,
			Image:           c.Image,
			ImagePullPolicy: c.ImagePullPolicy,
			Command:         append([]string{fillToolsDir + "/busybox", "sh", "-c", fillScript, "sh"}, args...),
			VolumeMounts:    mounts,
			SecurityContext: &corev1.SecurityContext{RunAsUser: &root, RunAsGroup: &root, RunAsNonRoot: &no},
		},
	)
}
