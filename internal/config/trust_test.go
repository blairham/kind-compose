// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/blairham/kind-compose/internal/config"
)

// userConfig points the user's config directory at a scratch one and writes
// body to the config file there, unless it is empty. It returns the path.
func userConfig(t *testing.T, body string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := config.UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		if err = os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

const localcloudEntry = `  - namespace: localcloud-io
    issuer: https://token.actions.githubusercontent.com
    identity: ^https://github\.com/localcloud-io/[^/]+/\.github/workflows/publish-plugin\.yml@refs/tags/
    index: ghcr.io/localcloud-io/registry-index:latest
    indexIdentity: ^https://github\.com/localcloud-io/localcloud/\.github/workflows/index\.yml@refs/heads/main$
`

func TestLoadUserMissing(t *testing.T) {
	path := userConfig(t, "")
	u, err := config.LoadUser()
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != path || len(u.Trust) != 0 {
		t.Fatalf("LoadUser = %+v, want no entries from %s", u, path)
	}
}

func TestLoadUser(t *testing.T) {
	userConfig(t, "trust:\n"+localcloudEntry)
	u, err := config.LoadUser()
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Trust) != 1 {
		t.Fatalf("trust = %+v", u.Trust)
	}
	got := u.Trust[0]
	if got.Namespace != "localcloud-io" || got.Index != "ghcr.io/localcloud-io/registry-index:latest" ||
		got.IndexIdentity != `^https://github\.com/localcloud-io/localcloud/\.github/workflows/index\.yml@refs/heads/main$` ||
		got.Identity != `^https://github\.com/localcloud-io/[^/]+/\.github/workflows/publish-plugin\.yml@refs/tags/` {
		t.Errorf("entry = %+v", got)
	}
}

func TestUserTrustRefused(t *testing.T) {
	const head = "  - namespace: acme\n    issuer: https://token.actions.githubusercontent.com\n"
	cases := []struct {
		name, body, wantErr string
	}{
		{"unknown key", "trusts: []\n", "unknown field"},
		{"incomplete", "trust:\n  - namespace: acme\n", "trust entry 1 (acme): namespace, issuer and identity"},
		{"bad namespace", "trust:\n  - namespace: Acme\n    issuer: i\n    identity: x\n", "lowercase"},
		{"bad identity", "trust:\n" + head + "    identity: \"(\"\n", "identity is not a regular expression"},
		{
			"bad index identity", "trust:\n" + head + "    identity: x\n    indexIdentity: \"[\"\n",
			"indexIdentity is not a regular expression",
		},
		{
			"another namespace's index",
			"trust:\n" + head + "    identity: x\n    index: ghcr.io/blairham/registry-index:latest\n",
			"reads acme's index from ghcr.io/acme/registry-index:latest",
		},
		{
			"another registry", "trust:\n" + head + "    identity: x\n    index: quay.io/acme/registry-index\n",
			"mirror it (mirrors:)",
		},
		{"listed twice", "trust:\n" + head + "    identity: x\n" + head + "    identity: y\n", "listed twice"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := userConfig(t, c.body)
			_, err := config.LoadUser()
			if err == nil || !strings.Contains(err.Error(), c.wantErr) || !strings.Contains(err.Error(), path) {
				t.Fatalf("LoadUser error = %v, want one naming %s and containing %q", err, path, c.wantErr)
			}
		})
	}
}

// The index may leave out the registry and the tag.
func TestIndexSpellings(t *testing.T) {
	for _, index := range []string{
		"ghcr.io/acme/registry-index:latest", "ghcr.io/acme/registry-index", "acme/registry-index", "acme/registry-index:latest",
	} {
		dir := t.TempDir()
		write(
			t,
			dir,
			"kind-compose.yml",
			"trust:\n  - namespace: acme\n    issuer: i\n    identity: x\n    index: "+index+"\n",
		)
		if _, err := config.Load("", dir); err != nil {
			t.Errorf("index %s: %v", index, err)
		}
	}
	if got := config.IndexReference("acme"); got != "ghcr.io/acme/registry-index:latest" {
		t.Errorf("IndexReference = %s", got)
	}
}
