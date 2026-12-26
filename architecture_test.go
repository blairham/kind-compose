// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package kindcompose_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/blairham/kind-compose"

// imports are the in-module packages each non-test file of dir imports.
func imports(t *testing.T, dir string) map[string][]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, perr := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if perr != nil {
			t.Fatal(perr)
		}
		for _, imp := range af.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == module || strings.HasPrefix(p, module+"/") {
				out[f] = append(out[f], p)
			}
		}
	}
	return out
}

// TestTheCLIUsesOnlyTheEngineAPI holds the command line to what another
// program can use: the kindcompose package and the public pkg/ packages,
// never internal/. A command that needs something the API lacks adds it to
// the API.
func TestTheCLIUsesOnlyTheEngineAPI(t *testing.T) {
	for _, dir := range []string{"command", "cmd/kind-compose"} {
		found := imports(t, dir)
		if len(found) == 0 {
			t.Errorf("%s imports nothing from %s: the check is looking at the wrong files", dir, module)
		}
		for f, ps := range found {
			for _, p := range ps {
				if strings.Contains(p+"/", "/internal/") {
					t.Errorf("%s imports %s; the CLI may use only %s and its pkg/ packages", f, p, module)
				}
			}
		}
	}
}

// TestTheEngineAPIImportsNoCommand keeps the dependency one way: the API
// never reaches into the command line.
func TestTheEngineAPIImportsNoCommand(t *testing.T) {
	if _, err := os.Stat("kindcompose.go"); err != nil {
		t.Fatalf("run from the module root: %v", err)
	}
	for f, ps := range imports(t, ".") {
		for _, p := range ps {
			if p == module+"/command" || strings.HasPrefix(p, module+"/cmd/") {
				t.Errorf("%s imports %s", f, p)
			}
		}
	}
}
