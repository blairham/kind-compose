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

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNoFileFallsBackToComposeAndLocalKind(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "docker-compose.yml", "services: {}\n")
	f, err := config.Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if f.Path != "" || len(f.Compose) != 1 || filepath.Base(f.Compose[0]) != "docker-compose.yml" {
		t.Fatalf("got %+v", f)
	}
	name, tgt, err := f.Select("")
	if err != nil || name != config.DefaultTarget || tgt.Kind == nil {
		t.Fatalf("Select = %q %+v %v", name, tgt, err)
	}
}

func TestComposeYamlWinsLikeDockerCompose(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "docker-compose.yml", "services: {}\n")
	write(t, dir, "compose.yaml", "services: {}\n")
	f, err := config.Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(f.Compose[0]) != "compose.yaml" {
		t.Fatalf("compose = %v, want compose.yaml first", f.Compose)
	}
}

func TestFoundFromASubdirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "kind-compose.yml", "compose: [a.yml, b.yml]\nname: app\n")
	sub := filepath.Join(dir, "src", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := config.Load("", sub)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "app" || len(f.Compose) != 2 || f.Compose[1] != filepath.Join(dir, "b.yml") {
		t.Fatalf("got %+v", f)
	}
}

func TestTargets(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "compose.yaml", "services: {}\n")
	cases := []struct {
		body, pick, want, err string
	}{
		{"targets: {dev: {kind: {}}}", "", "dev", ""},
		{"targets: {a: {kind: {}}, b: {kind: {}}}", "", "", "several targets"},
		{"default: b\ntargets: {a: {kind: {}}, b: {kind: {}}}", "", "b", ""},
		{"targets: {a: {kind: {}}, local: {kind: {}}}", "", "local", ""},
		{"targets: {a: {kind: {}}}", "nope", "", `no target named "nope"`},
		{"targets: {a: {}}", "", "", "set kind: {} or context:"},
		{"targets: {a: {kind: {}, context: x}}", "", "", "not both"},
		{"default: x\ntargets: {a: {kind: {}}}", "", "", `default target "x"`},
		{"tagrets: {a: {kind: {}}}", "", "", "unknown field"},
	}
	for _, c := range cases {
		write(t, dir, "kind-compose.yml", c.body)
		f, err := config.Load("", dir)
		var got string
		if err == nil {
			got, _, err = f.Select(c.pick)
		}
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%q: err = %v, want %q", c.body, err, c.err)
		case c.err == "" && (err != nil || got != c.want):
			t.Errorf("%q: got %q, %v; want %q", c.body, got, err, c.want)
		}
	}
}

func FuzzLoad(f *testing.F) {
	f.Add("compose: docker-compose.yml\ntargets: {local: {kind: {}}}\n")
	f.Add("compose: [a.yml]\ndefault: x\ntargets: {x: {context: c, namespace: n}}\n")
	f.Add("compose: 3\n")
	f.Fuzz(func(t *testing.T, body string) {
		dir := t.TempDir()
		write(t, dir, "compose.yaml", "services: {}\n")
		write(t, dir, "kind-compose.yml", body)
		cfg, err := config.Load("", dir)
		if err != nil {
			return
		}
		// Whatever loads must be usable: a target to pick, or a clear error.
		if _, _, err := cfg.Select(""); err != nil && !strings.Contains(err.Error(), "target") {
			t.Fatalf("Select: %v", err)
		}
	})
}

func TestKindTargetOptions(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "compose.yaml", "services: {}\n")
	cases := []struct {
		body, err, create string
		shared            bool
	}{
		{body: "targets: {local: {kind: {}}}", create: config.CreateIfMissing},
		{body: "targets: {local: {kind: {name: k8s, shared: true}}}", create: config.CreateIfMissing, shared: true},
		{
			body:   "targets: {local: {kind: {name: k8s, shared: true, create: never}}}",
			create: config.CreateNever,
			shared: true,
		},
		{body: "targets: {local: {kind: {shared: true}}}", err: "needs a name"},
		{body: "targets: {local: {kind: {create: always}}}", err: `not "always"`},
		{
			body:   "targets: {local: {kind: {name: k8s, shared: true, isolation: vcluster}}}",
			create: config.CreateIfMissing, shared: true,
		},
		{body: "targets: {local: {kind: {isolation: vcluster}}}", err: "needs a shared cluster"},
		{body: "targets: {local: {kind: {name: k8s, shared: true, isolation: vm}}}", err: `not "vm"`},
	}
	for _, c := range cases {
		write(t, dir, "kind-compose.yml", c.body)
		f, err := config.Load("", dir)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: err = %v, want %q", c.body, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.body, err)
			continue
		}
		k := f.Targets["local"].Kind
		if k.Create != c.create || k.Shared != c.shared {
			t.Errorf("%q: create=%q shared=%v, want %q %v", c.body, k.Create, k.Shared, c.create, c.shared)
		}
	}
}

func TestContextTargetOptions(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "compose.yaml", "services: {}\n")
	write(t, dir, "kind-compose.yml", "targets: {dev: {context: eks-dev, registry: 123.dkr.ecr.us-east-1.amazonaws.com/}}")
	f, err := config.Load("", dir)
	if err != nil {
		t.Fatal(err)
	}
	tg := f.Targets["dev"]
	if tg.VolumeSize != config.DefaultVolumeSize || tg.Registry != "123.dkr.ecr.us-east-1.amazonaws.com" {
		t.Fatalf("got %+v", tg)
	}
	write(t, dir, "kind-compose.yml", "targets: {dev: {context: eks-dev, volumeSize: lots}}")
	if _, err := config.Load("", dir); err == nil || !strings.Contains(err.Error(), "volumeSize") {
		t.Fatalf("err = %v, want a volumeSize error", err)
	}
}

func TestPublishValidation(t *testing.T) {
	cases := map[string]string{
		"targets: {k: {kind: {}, publish: {type: loadBalancer}}}":                  "is for context: targets",
		"targets: {r: {context: c, publish: {type: nodePort}}}":                    "publish.type",
		"targets: {r: {context: c, publish: {name: game}}}":                        "need type: loadBalancer",
		"targets: {r: {context: c, publish: {type: loadBalancer, name: Game_LB}}}": "publish.name",
		"targets: {r: {context: c, publish: {type: loadBalancer, name: game}}}":    "",
		"targets: {r: {context: c, publish: {type: forward}}}":                     "",
	}
	for yml, want := range cases {
		dir := t.TempDir()
		write(t, dir, "compose.yaml", "services: {web: {image: nginx}}\n")
		write(t, dir, "kind-compose.yml", "compose: compose.yaml\n"+yml+"\n")
		_, err := config.Load("", dir)
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", yml, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: got %v, want an error containing %q", yml, err, want)
		}
	}
}

func TestManifestsAreRelativeToTheFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "rbac.yaml", "")
	write(t, dir, "kind-compose.yml", "manifests: rbac.yaml\n")
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := config.Load("", sub)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Manifests) != 1 || f.Manifests[0] != filepath.Join(dir, "rbac.yaml") {
		t.Fatalf("manifests = %v", f.Manifests)
	}
	write(t, dir, "kind-compose.yml", "manifests: [rbac.yaml, missing/]\n")
	if _, err := config.Load("", dir); err == nil || !strings.Contains(err.Error(), "manifests:") {
		t.Fatalf("a missing manifest: err = %v", err)
	}
}
