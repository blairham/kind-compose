// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package plugins

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/blairham/plugin-registry/host"

	"github.com/blairham/kind-compose/internal/config"
)

// The localcloud-io entry as the docs give it.
const (
	localcloudIdentity      = `^https://github\.com/localcloud-io/[^/]+/\.github/workflows/publish-plugin\.yml@refs/tags/`
	localcloudIndexIdentity = `^https://github\.com/localcloud-io/localcloud/\.github/workflows/index\.yml@refs/heads/main$`
	localcloudEntry         = `  - namespace: localcloud-io
    issuer: https://token.actions.githubusercontent.com
    identity: ` + localcloudIdentity + `
    index: ghcr.io/localcloud-io/registry-index:latest
    indexIdentity: ` + localcloudIndexIdentity + "\n"
)

// trustProject makes a scratch project in its own directory, with the
// user's config file holding user (none when empty), and returns the
// project's directory and the user's config file.
func trustProject(t *testing.T, user string) (dir, userFile string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dir = t.TempDir()
	t.Chdir(dir)
	userFile, err := config.UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		writeFile(t, userFile, user)
	}
	return dir, userFile
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func trustFor(t *testing.T, list []host.Trust, ns string) host.Trust {
	t.Helper()
	for _, tr := range list {
		if tr.Namespace == ns {
			return tr
		}
	}
	t.Fatalf("nothing trusted for %s in %+v", ns, list)
	return host.Trust{}
}

// A namespace the user trusts is trusted beside blairham, which keeps its
// built-in policies, for its plugins and for its index.
func TestTrustKeepsTheDefault(t *testing.T) {
	dir, _ := trustProject(t, "trust:\n"+localcloudEntry)
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Trust) != 2 || len(h.IndexTrust) != 2 {
		t.Fatalf("trust = %+v, index trust = %+v", h.Trust, h.IndexTrust)
	}
	if got := trustFor(t, h.Trust, "blairham"); got != host.DefaultTrust("blairham") {
		t.Errorf("blairham's plugin trust = %+v", got)
	}
	if got := trustFor(t, h.IndexTrust, "blairham"); got != host.IndexTrust("blairham") {
		t.Errorf("blairham's index trust = %+v", got)
	}
	if got := trustFor(t, h.Trust, "localcloud-io"); got.Identity != localcloudIdentity ||
		got.Issuer != host.GitHubActionsIssuer {
		t.Errorf("localcloud-io's plugin trust = %+v", got)
	}
	if got := trustFor(t, h.IndexTrust, "localcloud-io"); got.Identity != localcloudIndexIdentity {
		t.Errorf("localcloud-io's index trust = %+v", got)
	}
	// With no config at all, the built-in ones: blairham, and localcloud-io
	// with the entry its docs give.
	dir, _ = trustProject(t, "")
	if h, err = Host("", dir, "dev", nil); err != nil {
		t.Fatal(err)
	}
	if len(h.Trust) != 2 || len(h.IndexTrust) != 2 ||
		trustFor(t, h.Trust, "blairham") != host.DefaultTrust("blairham") ||
		trustFor(t, h.IndexTrust, "blairham") != host.IndexTrust("blairham") {
		t.Errorf("trust = %+v, index trust = %+v", h.Trust, h.IndexTrust)
	}
	want := host.Trust{Namespace: "localcloud-io", Issuer: host.GitHubActionsIssuer, Identity: localcloudIdentity}
	if got := trustFor(t, h.Trust, "localcloud-io"); got != want {
		t.Errorf("localcloud-io's built-in plugin trust = %+v, want %+v", got, want)
	}
	want.Identity = localcloudIndexIdentity
	if got := trustFor(t, h.IndexTrust, "localcloud-io"); got != want {
		t.Errorf("localcloud-io's built-in index trust = %+v, want %+v", got, want)
	}
}

// The built-in localcloud-io entry is the one the docs give a user to
// write.
func TestBuiltinLocalcloudEntryIsTheDocumented(t *testing.T) {
	trustProject(t, "trust:\n"+localcloudEntry)
	uc, err := config.LoadUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range BuiltinTrust() {
		if b.Namespace == LocalcloudNamespace {
			if len(uc.Trust) != 1 || uc.Trust[0] != b {
				t.Errorf("built-in %+v, documented %+v", b, uc.Trust)
			}
			return
		}
	}
	t.Error("no built-in localcloud-io entry")
}

// kind-compose.yml's entry replaces the user's for its namespace, and a
// blairham entry replaces the built-in one; an entry without an
// indexIdentity holds its index to the plugin registry's default.
func TestTrustLayers(t *testing.T) {
	dir, _ := trustProject(t, "trust:\n"+localcloudEntry)
	const project = `trust:
  - namespace: localcloud-io
    issuer: https://issuer.example
    identity: ^https://github\.com/localcloud-io/one/
  - namespace: blairham
    issuer: https://token.actions.githubusercontent.com
    identity: ^https://github\.com/blairham/nobody/
`
	writeFile(t, filepath.Join(dir, "kind-compose.yml"), project)
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := trustFor(t, h.Trust, "localcloud-io"); got.Issuer != "https://issuer.example" ||
		got.Identity != `^https://github\.com/localcloud-io/one/` {
		t.Errorf("localcloud-io's plugin trust = %+v", got)
	}
	if got := trustFor(t, h.IndexTrust, "localcloud-io"); got != (host.Trust{
		Namespace: "localcloud-io", Issuer: "https://issuer.example", Identity: host.IndexTrust("localcloud-io").Identity,
	}) {
		t.Errorf("localcloud-io's index trust = %+v", got)
	}
	if got := trustFor(t, h.Trust, "blairham"); got.Identity != `^https://github\.com/blairham/nobody/` {
		t.Errorf("blairham's plugin trust = %+v", got)
	}
}

// A plugin from a namespace nobody trusts is refused before anything is
// fetched, naming both places to trust it; trusting it admits it.
func TestUntrustedNamespaceRefused(t *testing.T) {
	dir, userFile := trustProject(t, "")
	writeFile(t, filepath.Join(dir, "backends.yaml"), "plugins:\n  acme/cluster/addon/faults: \"0.x\"\n")
	_, err := Host("", dir, "dev", nil)
	var ue *UntrustedError
	if !errors.As(err, &ue) {
		t.Fatalf("Host error = %v, want an UntrustedError", err)
	}
	for _, want := range []string{
		"ghcr.io/acme/cluster/addon/faults", `namespace "acme" is not trusted`,
		"kind-compose.yml's trust:", "trust: in " + userFile, "indexIdentity", "#trusted-namespaces",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	// The same project once the user trusts acme.
	writeFile(t, userFile, "trust:\n  - namespace: acme\n    issuer: https://token.actions.githubusercontent.com\n"+
		"    identity: ^https://github\\.com/acme/\n")
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.Requires["acme/cluster/addon/faults"]; got != "0.x" {
		t.Errorf("requires = %v", h.Requires)
	}
	// localcloud-io is trusted with no config at all.
	dir, _ = trustProject(t, "")
	writeFile(t, filepath.Join(dir, "backends.yaml"), "plugins:\n  localcloud-io/cluster/addon/localaws: \"0.x\"\n")
	if _, err = Host("", dir, "dev", nil); err != nil {
		t.Errorf("a localcloud-io plugin with the built-in trust: %v", err)
	}
}

// Each namespace's plugins and index are verified with its own identity:
// the policy for localcloud-io accepts its repositories' publish-plugin.yml
// at a tag and its index workflow on main, and nothing of blairham's, nor
// the plugin registry's default index identity.
func TestSecondNamespaceIdentity(t *testing.T) {
	dir, _ := trustProject(t, "trust:\n"+localcloudEntry)
	h, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	plugin := regexp.MustCompile(trustFor(t, h.Trust, "localcloud-io").Identity)
	idx := regexp.MustCompile(trustFor(t, h.IndexTrust, "localcloud-io").Identity)
	const gh = "https://github.com/"
	for _, c := range []struct {
		re     *regexp.Regexp
		san    string
		accept bool
	}{
		{san: gh + "localcloud-io/localcloud-aws/.github/workflows/publish-plugin.yml@refs/tags/v0.1.0", re: plugin, accept: true},
		{
			san: gh + "localcloud-io/localaws/.github/workflows/publish-plugin.yml@refs/tags/plugins/localaws/v0.1.0",
			re:  plugin, accept: true,
		},
		{san: gh + "localcloud-io/localcloud-aws/.github/workflows/release.yml@refs/tags/v0.1.0", re: plugin},
		{san: gh + "blairham/cluster-providers/.github/workflows/publish-plugin.yml@refs/tags/v0.1.0", re: plugin},
		{san: gh + "localcloud-io/localcloud/.github/workflows/index.yml@refs/heads/main", re: idx, accept: true},
		{san: gh + "localcloud-io/localcloud/.github/workflows/index.yml@refs/heads/feature", re: idx},
		{san: gh + "localcloud-io/plugin-registry/.github/workflows/index.yml@refs/heads/main", re: idx},
		{san: gh + "blairham/plugin-registry/.github/workflows/index.yml@refs/heads/main", re: idx},
	} {
		if got := c.re.MatchString(c.san); got != c.accept {
			t.Errorf("%s accepted: %v, want %v", c.san, got, c.accept)
		}
	}
}

// A plugin the runtime asks for by its short address is found among those
// required from another namespace.
func TestQualify(t *testing.T) {
	h := &host.Host{Name: config.Host, Namespace: config.RegistryNamespace, Requires: map[string]string{
		"localcloud-io/cluster/addon/localaws": "0.x",
		"cluster/addon/chaosmesh":              "0.x",
		"acme/cluster/addon/twice":             "0.x",
		"ghcr.io/other/cluster/addon/twice":    "0.x",
	}, DevOverrides: map[string]string{"cluster/addon/linked": "/bin/true"}}
	// kind-compose's families, which tell a short address from a full one.
	dir, _ := trustProject(t, "")
	full, err := Host("", dir, "dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.Families = full.Families
	for in, want := range map[string]string{
		"cluster/addon/localaws":  "localcloud-io/cluster/addon/localaws",
		"cluster/addon/chaosmesh": "cluster/addon/chaosmesh",
		"cluster/addon/none":      "cluster/addon/none",
		"cluster/addon/linked":    "cluster/addon/linked",
		"stack/engine/localaws":   "stack/engine/localaws",
	} {
		if got, err := qualify(h, in); err != nil || got != want {
			t.Errorf("qualify(%s) = %s, %v; want %s", in, got, err, want)
		}
	}
	if _, err := qualify(
		h,
		"cluster/addon/twice",
	); err == nil ||
		!strings.Contains(err.Error(), "more than one namespace") {
		t.Errorf("qualify of a plugin required from two namespaces: %v", err)
	}
}
