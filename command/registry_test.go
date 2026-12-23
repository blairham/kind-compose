// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/blairham/plugin-registry/address"
	"github.com/blairham/plugin-registry/artifact"
	"github.com/blairham/plugin-registry/devconfig"
	"github.com/blairham/plugin-registry/host"
	"github.com/blairham/plugin-registry/publish"
	"github.com/blairham/plugin-registry/signature"
	"github.com/blairham/plugin-registry/source"
	"github.com/blairham/plugin-registry/version"

	"github.com/blairham/kind-compose/internal/config"
)

// fakeProvider is the provider the tests publish: it prints its arguments
// and exits 3, so plugin exec's output and exit code are both its own.
const fakeProvider = "#!/bin/sh\necho \"fake-provider $*\"\nexit 3\n"

// registryProject is a project whose kind-compose.yml requires the provider
// "fake", published dev-signed to a local OCI layout that mirrors
// ghcr.io/blairham, with this machine's dev file trusting the key. Nothing
// touches the network or the real home directory.
type registryProject struct {
	dir  string // the project: kind-compose.yml, and kind-compose.lock once resolved
	data string // XDG_DATA_HOME: the plugins land in data/kind-compose/plugins/registry
	// layout is the OCI layout mirroring ghcr.io/blairham, and signer signs
	// what is published there with the trusted dev key.
	signer signature.Signer
	layout string
}

func newRegistryProject(t *testing.T) registryProject {
	t.Helper()
	p := registryProject{dir: t.TempDir(), data: t.TempDir()}
	layout := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", p.data)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("CI", "") // CI freezes the lock; these tests write one

	priv, pub, err := signature.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	kp, err := signature.LoadKeypair(priv)
	if err != nil {
		t.Fatal(err)
	}
	pubPath := filepath.Join(t.TempDir(), "dev-key.pub.pem")
	if err = os.WriteFile(pubPath, pub, 0o600); err != nil {
		t.Fatal(err)
	}
	devPath, err := devconfig.Path(config.Host)
	if err != nil {
		t.Fatal(err)
	}
	f, err := devconfig.Load(devPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Trust(config.RegistryNamespace, pubPath); err != nil {
		t.Fatal(err)
	}
	if err = f.Save(devPath); err != nil {
		t.Fatal(err)
	}

	a, err := address.Parse("blairham/kind-compose/provider/fake", address.Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	dst, err := source.Open(t.Context(), source.LayoutScheme+layout, a.Repository(), source.Options{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := version.Parse("0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	plat := artifact.Platform{OS: host.Platform().OS, Architecture: host.Platform().Architecture}
	_, err = publish.Publish(t.Context(), publish.Options{
		Target:   dst,
		Signer:   signature.KeySigner{Keypair: kp},
		Address:  a,
		Version:  v,
		Protocol: providerProtocol,
		Binaries: []artifact.Binary{{Platform: plat, Data: []byte(fakeProvider)}},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := "requires:\n  providers:\n    kind-compose/provider/fake: \"~> 0.1\"\n" +
		"mirrors:\n  ghcr.io/blairham: " + source.LayoutScheme + layout + "\n"
	if err = os.WriteFile(filepath.Join(p.dir, "kind-compose.yml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(p.dir)
	p.layout, p.signer = layout, signature.KeySigner{Keypair: kp}
	return p
}

func registryCLI(t *testing.T, want int, args ...string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := RunCustom(args, strings.NewReader(""), &out, &errOut); code != want {
		t.Fatalf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, want, out.String(), errOut.String())
	}
	return out.String(), errOut.String()
}

func TestInitPinsTheRequiredProvider(t *testing.T) {
	p := newRegistryProject(t)
	initOut, _ := registryCLI(t, 0, "init")
	if !strings.Contains(initOut, "ghcr.io/blairham/kind-compose/provider/fake") ||
		!strings.Contains(initOut, "Wrote "+filepath.Join(p.dir, lockFile)) {
		t.Fatalf("init did not pin the provider beside kind-compose.yml:\n%s", initOut)
	}
	lock, err := os.ReadFile(filepath.Join(p.dir, lockFile))
	if err != nil {
		t.Fatalf("no lock beside kind-compose.yml: %v", err)
	}
	if !strings.Contains(string(lock), "kind-compose/provider/fake") {
		t.Fatalf("the lock does not name the provider:\n%s", lock)
	}
	// It runs from a path that names it, in kind-compose's own plugin directory.
	out, _ := registryCLI(t, 0, "providers", "path", "kind-compose/provider/fake")
	want := filepath.Join(p.data, "kind-compose", "plugins", "registry",
		"blairham", "provider", "fake", "0.1.0", "fake-provider")
	if strings.TrimSpace(out) != want {
		t.Fatalf("providers path = %q, want %q", strings.TrimSpace(out), want)
	}
}

func TestPluginExecRunsTheLockedProvider(t *testing.T) {
	newRegistryProject(t)
	out, _ := registryCLI(t, 3, "plugin", "exec", "fake", "--", "s3", "sync", "-x")
	if strings.TrimSpace(out) != "fake-provider s3 sync -x" {
		t.Fatalf("plugin exec ran %q, want the provider with its arguments", out)
	}
	// It pinned the provider on first use, as any run does.
	if _, err := os.Stat(lockFile); err != nil {
		t.Fatalf("plugin exec wrote no lock: %v", err)
	}
}

func TestPluginExecRefusesAnUnrequiredProvider(t *testing.T) {
	newRegistryProject(t)
	_, errOut := registryCLI(t, 1, "plugin", "exec", "other")
	if !strings.Contains(errOut, "kind-compose/provider/other") {
		t.Fatalf("the refusal does not name the provider: %s", errOut)
	}
}

func TestFrozenInitRefusesAnUnlockedProvider(t *testing.T) {
	newRegistryProject(t)
	t.Setenv("CI", "true")
	_, errOut := registryCLI(t, 1, "init")
	if !strings.Contains(errOut, "kind-compose/provider/fake") {
		t.Fatalf("a frozen init did not refuse the unpinned provider: %s", errOut)
	}
	if _, err := os.Stat(lockFile); err == nil {
		t.Fatal("a frozen init wrote a lock")
	}
}

// publishSource publishes a source plugin at kind-compose/source/fragments.
func (p registryProject) publishSource(t *testing.T, v string) {
	t.Helper()
	p.publishSourceBinary(t, v, []byte("source "+v))
}

// publishSourceBinary publishes bin as kind-compose/source/fragments at v.
func (p registryProject) publishSourceBinary(t *testing.T, v string, bin []byte) {
	t.Helper()
	a, err := address.Parse("blairham/kind-compose/source/fragments", address.Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	dst, err := source.Open(t.Context(), source.LayoutScheme+p.layout, a.Repository(), source.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ver, err := version.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	plat := artifact.Platform{OS: host.Platform().OS, Architecture: host.Platform().Architecture}
	if _, err = publish.Publish(t.Context(), publish.Options{
		Target: dst, Signer: p.signer, Address: a, Version: ver, Protocol: sourceProtocol,
		Binaries: []artifact.Binary{{Platform: plat, Data: bin}},
	}); err != nil {
		t.Fatal(err)
	}
}

// publishFragment publishes blairham/kind-compose/fragment/<name> at v,
// needing the source plugin at needs.
func (p registryProject) publishFragment(t *testing.T, name, v, needs string) {
	t.Helper()
	a, err := address.Parse("blairham/kind-compose/fragment/"+name, address.Defaults{})
	if err != nil {
		t.Fatal(err)
	}
	dst, err := source.Open(t.Context(), source.LayoutScheme+p.layout, a.Repository(), source.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ver, err := version.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = publish.Fragment(t.Context(), publish.FragmentOptions{
		Target: dst, Signer: p.signer, Address: a, Version: ver, Files: []byte(name + " " + v),
		Requires: artifact.FragmentRequires{Plugins: map[string]string{"kind-compose/source/fragments": needs}},
	}); err != nil {
		t.Fatal(err)
	}
}

// useFragments rewrites kind-compose.yml to require the provider and the
// source plugin, and to use kafka at ^2.
func (p registryProject) useFragments(t *testing.T) {
	t.Helper()
	cfg := "requires:\n  providers:\n    kind-compose/provider/fake: \"~> 0.1\"\n" +
		"  sources:\n    kind-compose/source/fragments: \"^0.1\"\n" +
		"mirrors:\n  ghcr.io/blairham: " + source.LayoutScheme + p.layout + "\n" +
		"fragments:\n  events:\n    from: kind-compose/fragment/kafka\n    version: \"^2\"\n"
	if err := os.WriteFile(filepath.Join(p.dir, "kind-compose.yml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInitPinsTheProjectsFragments(t *testing.T) {
	p := newRegistryProject(t)
	p.publishSource(t, "0.1.0")
	p.publishFragment(t, "kafka", "2.0.0", "^0.1")
	p.useFragments(t)

	out, _ := registryCLI(t, 0, "init")
	for _, want := range []string{"kind-compose/source/fragments", "ghcr.io/blairham/kind-compose/fragment/kafka"} {
		if !strings.Contains(out, want) {
			t.Fatalf("init did not pin %s:\n%s", want, out)
		}
	}
	lock, err := os.ReadFile(filepath.Join(p.dir, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(lock), "fragments:") || !strings.Contains(string(lock), "project#events") {
		t.Fatalf("the lock does not pin the fragment for its instance:\n%s", lock)
	}
	t.Setenv("CI", "true")
	if out, _ = registryCLI(t, 0, "init"); strings.Contains(out, "Wrote") {
		t.Fatalf("a frozen init with a full lock wrote it:\n%s", out)
	}

	t.Setenv("CI", "")
	p.publishFragment(t, "kafka", "2.1.0", "^0.1")
	if out, _ = registryCLI(t, 0, "update", "kind-compose/fragment/kafka"); !strings.Contains(out, "2.0.0 -> 2.1.0") {
		t.Fatalf("update did not move the fragment:\n%s", out)
	}
}

func TestInitNamesTheSourceAFragmentNeeds(t *testing.T) {
	p := newRegistryProject(t)
	p.publishSource(t, "0.1.0")
	p.publishFragment(t, "kafka", "2.0.0", "^0.2") // the project pins 0.1.0
	p.useFragments(t)
	_, errOut := registryCLI(t, 1, "init")
	if !strings.Contains(errOut, "kind-compose/source/fragments") || !strings.Contains(errOut, "^0.2") {
		t.Fatalf("init did not name the source plugin the fragment needs:\n%s", errOut)
	}
}

// A trust entry's fragmentIdentity reaches the registry host, which matches it
// instead of identity for a fragment.
func TestRegistryHostFragmentIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dir := t.TempDir()
	const yml = `trust:
  - namespace: acme
    issuer: https://token.actions.githubusercontent.com
    identity: ^https://github\.com/acme/[^/]+/\.github/workflows/publish-plugin\.yml@refs/tags/v
    fragmentIdentity: ^https://github\.com/acme/[^/]+/\.github/workflows/publish-fragment\.yml@refs/tags/
`
	path := filepath.Join(dir, "kind-compose.yml")
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Meta{}.registryHost(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Trust) != 1 || !strings.Contains(h.Trust[0].FragmentIdentity, "publish-fragment") ||
		!strings.Contains(h.Trust[0].Identity, "publish-plugin") {
		t.Fatalf("trust = %+v", h.Trust)
	}
}

// The registry's commands and plugin exec read the kind-compose.yml -c
// names, and put the lock beside it, from a directory with no
// kind-compose.yml of its own (#99). Before, they searched from the working
// directory whatever -c said.
func TestRegistryCommandsHonorConfig(t *testing.T) {
	for _, args := range [][]string{
		{"init", "-c", "%s"},
		{"init", "-config=%s"},
		{"init", "--config", "%s"},
		{"-c", "%s", "init"}, // before the command, as docker compose takes it
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			p := newRegistryProject(t)
			t.Chdir(t.TempDir())
			cfg := filepath.Join(p.dir, "kind-compose.yml")
			for i, a := range args {
				args[i] = strings.Replace(a, "%s", cfg, 1)
			}
			out, _ := registryCLI(t, 0, args...)
			if !strings.Contains(out, "Wrote "+filepath.Join(p.dir, lockFile)) {
				t.Fatalf("init did not write the lock beside %s:\n%s", cfg, out)
			}
			if _, err := os.Stat(lockFile); err == nil {
				t.Fatal("init wrote a lock in the working directory")
			}
			// Another registry command reads the same file.
			out, _ = registryCLI(t, 0, "providers", "path", "-c", cfg, "kind-compose/provider/fake")
			if !strings.HasSuffix(strings.TrimSpace(out), "fake-provider") {
				t.Fatalf("providers path = %q", out)
			}
		})
	}
}

func TestPluginExecHonorsConfig(t *testing.T) {
	p := newRegistryProject(t)
	t.Chdir(t.TempDir())
	cfg := filepath.Join(p.dir, "kind-compose.yml")
	// A -c after the provider's name is the provider's own.
	out, _ := registryCLI(t, 3, "plugin", "exec", "-c", cfg, "fake", "--", "-c", "x")
	if strings.TrimSpace(out) != "fake-provider -c x" {
		t.Fatalf("plugin exec ran %q, want the provider with its own -c", out)
	}
	if _, err := os.Stat(filepath.Join(p.dir, lockFile)); err != nil {
		t.Fatalf("no lock beside %s: %v", cfg, err)
	}
}

func TestTakeConfig(t *testing.T) {
	for _, c := range []struct {
		path       string
		args       []string
		rest       []string
		positional bool
	}{
		{args: []string{"-c", "a.yml", "-locked"}, path: "a.yml", rest: []string{"-locked"}},
		{args: []string{"-ca.yml"}, path: "", rest: []string{"-ca.yml"}},
		{args: []string{"-c=a.yml", "x"}, path: "a.yml", rest: []string{"x"}},
		{args: []string{"--config=a.yml"}, path: "a.yml", rest: []string{}},
		{args: []string{"x", "-config", "a.yml"}, path: "a.yml", rest: []string{"x"}},
		{args: []string{"-check"}, path: "", rest: []string{"-check"}},
		{args: []string{"--", "-c", "a.yml"}, path: "", rest: []string{"--", "-c", "a.yml"}},
		{args: []string{"fake", "-c", "a.yml"}, positional: true, path: "", rest: []string{"fake", "-c", "a.yml"}},
	} {
		path, rest, err := takeConfig(c.args, c.positional)
		if err != nil || path != c.path || !slices.Equal(rest, c.rest) {
			t.Errorf("takeConfig(%q) = %q, %q, %v; want %q, %q", c.args, path, rest, err, c.path, c.rest)
		}
	}
	if _, _, err := takeConfig([]string{"-c"}, false); err == nil {
		t.Error("takeConfig(-c) with no path: no error")
	}
}
