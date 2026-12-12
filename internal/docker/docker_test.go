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
