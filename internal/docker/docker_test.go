// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package docker

import (
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
)

func TestBuildArgsResolveDockerfileAgainstContext(t *testing.T) {
	// compose resolves dockerfile against the build context; docker build's
	// --file resolves against the working directory. Passing it through
	// unchanged built from the wrong file (found end to end, 2026-12-11).
	got := strings.Join(
		buildArgs("app", &types.BuildConfig{Context: "/src/web", Dockerfile: "Dockerfile.dev"}, false, false),
		" ",
	)
	if !strings.Contains(got, "--file /src/web/Dockerfile.dev") || !strings.HasSuffix(got, " /src/web") {
		t.Fatalf("args = %s", got)
	}
	abs := strings.Join(
		buildArgs("app", &types.BuildConfig{Context: "/src/web", Dockerfile: "/etc/Dockerfile"}, false, false),
		" ",
	)
	if !strings.Contains(abs, "--file /etc/Dockerfile") {
		t.Fatalf("an absolute dockerfile must be kept: %s", abs)
	}
	inline := strings.Join(
		buildArgs(
			"app",
			&types.BuildConfig{Context: ".", Dockerfile: "Dockerfile", DockerfileInline: "FROM x"},
			false,
			false,
		),
		" ",
	)
	if !strings.Contains(inline, "--file -") || strings.Contains(inline, "--file Dockerfile") {
		t.Fatalf("dockerfile_inline must read standard input: %s", inline)
	}
}

func TestBuildPlatformDefersToTheService(t *testing.T) {
	// Build applies the cluster's platform only when the build: section has
	// none of its own; the args are what reach docker.
	own := &types.BuildConfig{Context: ".", Platforms: types.StringList{"linux/arm64"}}
	if got := strings.Join(buildArgs("app", own, false, false), " "); !strings.Contains(got, "--platform linux/arm64") {
		t.Fatalf("args = %s", got)
	}
}

func TestSecretArgsResolveEachSource(t *testing.T) {
	b := &types.BuildConfig{Secrets: []types.ServiceSecretConfig{
		{Source: "token"},
		{Source: "cert", Target: "ca"},
	}}
	defs := types.Secrets{
		"token": {Environment: "GH_TOKEN"},
		"cert":  {File: "/abs/ca.pem"},
	}
	lookup := func(k string) (string, bool) { return "x", k == "GH_TOKEN" }
	got, err := secretArgs(b, defs, lookup)
	if err != nil {
		t.Fatal(err)
	}
	// The target names the id when set, as docker compose does; only where
	// the value lives is passed, never the value.
	want := "--secret id=token,env=GH_TOKEN --secret id=ca,src=/abs/ca.pem"
	if s := strings.Join(got, " "); s != want {
		t.Fatalf("args = %s\nwant %s", s, want)
	}
}

func TestSecretArgsRefuseWhatWouldMountEmpty(t *testing.T) {
	unset := func(string) (string, bool) { return "", false }
	for name, tc := range map[string]struct {
		defs types.Secrets
		want string
	}{
		"undeclared":   {types.Secrets{}, "no top-level secrets entry"},
		"unset env":    {types.Secrets{"token": {Environment: "GH_TOKEN"}}, "$GH_TOKEN is not set"},
		"content only": {types.Secrets{"token": {Content: "v"}}, "only environment: and file:"},
	} {
		t.Run(name, func(t *testing.T) {
			b := &types.BuildConfig{Secrets: []types.ServiceSecretConfig{{Source: "token"}}}
			_, err := secretArgs(b, tc.defs, unset)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `"token"`) {
				t.Fatalf("err = %v, want one naming the secret and %q", err, tc.want)
			}
		})
	}
}

func TestBuildArgsAreStable(t *testing.T) {
	v := "1"
	b := &types.BuildConfig{
		Context:    ".",
		Args:       types.MappingWithEquals{"B": &v, "A": nil},
		ExtraHosts: types.HostsList{"z": {"10.0.0.2"}, "a": {"10.0.0.1"}},
	}
	got := strings.Join(buildArgs("app", b, true, false), " ")
	want := "build --tag app --build-arg A --build-arg B=1 --add-host a:10.0.0.1 --add-host z:10.0.0.2 --no-cache ."
	if got != want {
		t.Fatalf("args =\n%s\nwant\n%s", got, want)
	}
}
