// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updatePins = flag.Bool("update-pins", false, "rewrite testdata/pin's golden files from this build")

// pinCase is one command line run on one project of testdata/pin, or on an
// example.
type pinCase struct {
	name string   // the golden file: testdata/pin/<base of dir>/<name>.golden
	dir  string   // the project directory, relative to the repository
	args []string // after the project directory option
}

// pinCases are the compose projects whose conversion is pinned: what up
// would apply on each kind of target, and the compose model kind-compose
// reads, for compose files people already run. A change that alters any of
// them alters what an existing project gets, so it must be deliberate:
// rewrite the golden files with -update-pins and review the diff.
var pinCases = []pinCase{
	{name: "convert-kind", dir: "examples/basic", args: []string{"convert"}},
	{name: "config", dir: "examples/basic", args: []string{"config"}},

	{name: "convert-kind", dir: "testdata/pin/full", args: []string{"convert"}},
	{name: "convert-shared", dir: "testdata/pin/full", args: []string{"--target", "shared", "convert"}},
	{name: "convert-vcluster", dir: "testdata/pin/full", args: []string{"--target", "vcluster", "convert"}},
	{name: "convert-remote", dir: "testdata/pin/full", args: []string{"--target", "remote", "convert"}},
	{name: "config", dir: "testdata/pin/full", args: []string{"config"}},

	{name: "convert-kind", dir: "testdata/pin/stateful", args: []string{"convert"}},
	{name: "convert-remote", dir: "testdata/pin/stateful", args: []string{"--target", "remote", "convert"}},
	{name: "convert-remote-lb", dir: "testdata/pin/stateful", args: []string{"--target", "remote-lb", "convert"}},
	{name: "config", dir: "testdata/pin/stateful", args: []string{"config"}},

	{name: "convert-kind", dir: "testdata/pin/layered", args: []string{"convert"}},
	{name: "convert-profile", dir: "testdata/pin/layered", args: []string{"--profile", "debug", "convert"}},
	{name: "convert-one-file", dir: "testdata/pin/layered", args: []string{"-f", "compose.yaml", "convert"}},
	{name: "config", dir: "testdata/pin/layered", args: []string{"config"}},
}

// TestComposeFilesArePinned runs each pinned command line in-process, the
// way a user's shell would, and compares its exit code, output and warnings
// with the golden file. Absolute paths are written as <repo>, and a config
// hash that covers one is masked (pathFreeHashes).
func TestComposeFilesArePinned(t *testing.T) {
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	isolatePin(t)
	for _, c := range pinCases {
		t.Run(c.dir+"/"+c.name, func(t *testing.T) {
			dir := filepath.Join(repo, filepath.FromSlash(c.dir))
			args := append([]string{"--project-directory", dir}, c.args...)
			if c.args[0] == "-f" {
				// -f is relative to the working directory, as in docker compose.
				args = append([]string{"--project-directory", dir, "-f", filepath.Join(dir, c.args[1])}, c.args[2:]...)
			}
			r := run(t, args...)
			got := strings.ReplaceAll(
				fmt.Sprintf("exit: %d\n--- stdout\n%s--- stderr\n%s", r.code, pathFreeHashes(r.out, repo), r.err),
				repo, "<repo>",
			)
			golden := filepath.Join(repo, "testdata", "pin", filepath.Base(dir), c.name+".golden")
			if *updatePins {
				if werr := os.WriteFile(golden, []byte(got), 0o600); werr != nil {
					t.Fatal(werr)
				}
				return
			}
			want, rerr := os.ReadFile(golden)
			if rerr != nil {
				t.Fatalf("%v (write it with: go test ./command -run TestComposeFilesArePinned -update-pins)", rerr)
			}
			if got != string(want) {
				t.Errorf("%s changed what kind-compose makes of this project:\n%s",
					strings.Join(c.args, " "), firstDifference(string(want), got))
			}
		})
	}
}

// isolatePin keeps the pinned runs off the user's state, kubeconfig and
// docker, and fixes the environment the compose files interpolate.
func isolatePin(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("KIND_COMPOSE_STATE_DIR", filepath.Join(dir, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("KUBECONFIG", filepath.Join(dir, "no-kubeconfig"))
	// No docker: a local image's HEALTHCHECK would otherwise change the
	// output from one machine to the next.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PIN_API_KEY", "pinned")
	for _, v := range []string{"TAG", "WEB_PORT", "UNSET_VAR", "COMPOSE_PROFILES", "COMPOSE_FILE", "COMPOSE_PROJECT_NAME"} {
		t.Setenv(v, "")
		if err := os.Unsetenv(v); err != nil {
			t.Fatal(err)
		}
	}
}

// firstDifference shows the first line where want and got part, with a
// little context, rather than two whole documents.
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			from := max(0, i-3)
			return fmt.Sprintf("line %d:\n  context: %s\n  want: %q\n  got:  %q",
				i+1, strings.Join(g[from:i], "\n           "), wl, gl)
		}
	}
	return "(no line differs; a trailing newline does)"
}

// pathFreeHashes masks the config hash of every document that holds an
// absolute path under repo, such as a bind mount's hostPath: that hash
// covers the path, so it differs with where the repository is checked out.
// Every other document keeps its hash, so a change to how the hash is made,
// which recreates every pod on the next up, still fails the pin.
func pathFreeHashes(out, repo string) string {
	docs := strings.Split(out, "\n---\n")
	for i, d := range docs {
		if !strings.Contains(d, repo) {
			continue
		}
		lines := strings.Split(d, "\n")
		for j, l := range lines {
			if k, _, ok := strings.Cut(l, "kind-compose/config-hash: "); ok {
				lines[j] = k + "kind-compose/config-hash: <covers the checkout path>"
			}
		}
		docs[i] = strings.Join(lines, "\n")
	}
	return strings.Join(docs, "\n---\n")
}
