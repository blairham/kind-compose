// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package target

import (
	"reflect"
	"testing"
)

func TestContainerdRef(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                          "docker.io/library/nginx:latest",
		"confluentinc/cp-kafka:7.7.1":    "docker.io/confluentinc/cp-kafka:7.7.1",
		"ghcr.io/acme/app:1":             "ghcr.io/acme/app:1",
		"localhost:5000/app":             "localhost:5000/app:latest",
		"busybox@sha256:" + sixtyFourA(): "docker.io/library/busybox@sha256:" + sixtyFourA(),
	} {
		got, err := containerdRef(in)
		if err != nil || got != want {
			t.Errorf("containerdRef(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := containerdRef("Not A Ref"); err == nil {
		t.Error("an invalid reference was accepted")
	}
}

func sixtyFourA() string {
	b := make([]byte, 64)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}

// The first container to mount an empty volume fills it, in Docker; so does
// the first fill named for it here.
func TestFirstFillOfAVolumeWins(t *testing.T) {
	got := firstFills([]Fill{
		{Volume: "data", Image: "a", Path: "/a"},
		{Volume: "logs", Image: "a", Path: "/logs"},
		{Volume: "data", Image: "b", Path: "/b"},
	})
	want := []Fill{{Volume: "data", Image: "a", Path: "/a"}, {Volume: "logs", Image: "a", Path: "/logs"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("firstFills = %+v, want %+v", got, want)
	}
}
