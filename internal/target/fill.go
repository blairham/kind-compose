// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/distribution/reference"

	"github.com/blairham/kind-compose/internal/docker"
	"github.com/blairham/kind-compose/internal/output"
)

// fillScript fills one named volume on the node as Docker does: while the
// volume is missing or empty, the image's directory at the mount path is
// copied in, owners and modes included, and the volume takes that directory's
// own owner and mode. The image is mounted by containerd on the node, so
// nothing runs inside it and it needs no shell. Arguments: the volume's
// directory, the image as containerd names it, the mount path, and "plan" to
// report what would happen without doing it. It prints "filled" or "would
// fill" when it copies (or would), and nothing otherwise.
const fillScript = `set -eu
v="$1" ref="$2" p="$3" mode="${4:-}"
if [ -d "$v" ] && [ -n "$(ls -A "$v")" ]; then exit 0; fi
if [ "$mode" = plan ]; then echo "would fill"; exit 0; fi
ctr -n k8s.io images ls -q | grep -qxF "$ref" || crictl pull "$ref" >/dev/null
m="$(mktemp -d)"
trap 'ctr -n k8s.io images unmount --rm "$m" >/dev/null 2>&1 || true; rmdir "$m" 2>/dev/null || true' EXIT
ctr -n k8s.io images mount "$ref" "$m" >/dev/null
src="$m$p"
[ -d "$src" ] || exit 0
mkdir -p "$v"
cp -a "$src/." "$v/"
chown "$(stat -c %u:%g "$src")" "$v"
chmod "$(stat -c %a "$src")" "$v"
echo filled
`

// fillVolumes fills the request's volumes on the node, the first fill of each
// volume winning, as the first container to mount an empty volume does in
// Docker.
func (k *Kind) fillVolumes(ctx context.Context, w io.Writer, fills []Fill, dryRun bool) error {
	for _, f := range firstFills(fills) {
		ref, err := containerdRef(f.Image)
		if err != nil {
			return fmt.Errorf("filling volume %s: %w", f.Volume, err)
		}
		args := []string{
			"exec", k.node(), "sh", "-c", fillScript, "sh",
			nodeVolumes + "/" + f.Volume, ref, f.Path,
		}
		if dryRun {
			args = append(args, "plan")
		}
		out, err := exec.CommandContext(ctx, docker.Binary, args...).
			CombinedOutput()
			//nolint:gosec // our own script; the values are its arguments
		if err != nil {
			return fmt.Errorf(
				"filling volume %s from %s at %s: %w: %s",
				f.Volume,
				f.Image,
				f.Path,
				err,
				strings.TrimSpace(string(out)),
			)
		}
		if strings.Contains(string(out), "fill") {
			output.Progress(w, "Filling volume %s from %s at %s", f.Volume, f.Image, f.Path)
		}
	}
	return nil
}

// firstFills keeps the first fill of each volume.
func firstFills(fills []Fill) []Fill {
	seen := map[string]bool{}
	var out []Fill
	for _, f := range fills {
		if !seen[f.Volume] {
			seen[f.Volume] = true
			out = append(out, f)
		}
	}
	return out
}

// containerdRef is an image reference as containerd names it on the node:
// fully qualified, with docker.io's library/ and a :latest tag filled in.
func containerdRef(image string) (string, error) {
	n, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", err
	}
	return reference.TagNameOnly(n).String(), nil
}
