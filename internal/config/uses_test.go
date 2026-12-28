// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		file       string
		err        string
		constraint string
		uses       bool
	}{
		{name: "none", file: "name: a\n", constraint: DefaultResolverConstraint},
		{
			name:       "use and registries",
			file:       "use:\n  - {source: reg/db, version: ^0.1}\nregistries:\n  reg: {template: \"oci://r/{name}\"}\n",
			uses:       true,
			constraint: DefaultResolverConstraint,
		},
		{
			name: "a resolver range", file: "use:\n  - {source: self, path: x}\nrequires:\n  fragmentResolver: \"~0.2\"\n",
			uses: true, constraint: "~0.2",
		},
		{name: "a bad range", file: "use:\n  - {source: self, path: x}\nrequires:\n  fragmentResolver: \"v1\"\n", err: "requires.fragmentResolver"},
		{name: "registries alone", file: "registries:\n  reg: {template: x}\n", err: "use: is empty"},
		{
			name: "both generations",
			file: "use:\n  - {source: self, path: x}\nrequires:\n  sources:\n    kind-compose/source/fragments: \"^0.1\"\n" +
				"fragments:\n  db:\n    from: a/kind-compose/fragment/postgres\n    version: ^0.1\n",
			err: "fragments: was removed with the source plugin kind",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "kind-compose.yml")
			if err := os.WriteFile(p, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := Load(p, dir)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.UsesFragments() != tc.uses || f.Requires.ResolverConstraint() != tc.constraint {
				t.Errorf("uses %t, constraint %q", f.UsesFragments(), f.Requires.ResolverConstraint())
			}
		})
	}
}
