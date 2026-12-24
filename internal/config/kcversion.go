// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/blairham/plugin-registry/version"
	"sigs.k8s.io/yaml"
)

// BuildVersion is the running kind-compose's version, as stamped into
// command.Version by -ldflags; the command package copies it here. It is what
// requires.kindCompose is checked against.
var BuildVersion = "dev"

// gitDescribe matches what `git describe --tags --always --dirty` appends to
// a tag for a build that is not exactly the tag: commits since it and the
// commit (-4-gd9904d7), or uncommitted changes (-dirty).
var gitDescribe = regexp.MustCompile(`(-\d+-g[0-9a-f]+)?(-dirty)?$`)

// releaseVersion returns the release a build version names, and false for a
// development build: "dev", a bare commit, or a tag with commits or changes
// on top, which may hold work no release has.
func releaseVersion(build string) (version.Version, bool) {
	s := strings.TrimPrefix(build, "v")
	if gitDescribe.FindString(s) != "" {
		return version.Version{}, false
	}
	v, err := version.Parse(s)
	if err != nil {
		return version.Version{}, false
	}
	return v, true
}

// CheckKindCompose refuses a requires.kindCompose constraint that does not
// parse, or that build (a release version) does not satisfy. A development
// build is exempt: it is built from some commit, which may already have what
// the constraint asks for, and refusing would only get in the way of working
// on kind-compose itself.
func CheckKindCompose(constraint, build string) error {
	if constraint == "" {
		return nil
	}
	c, err := version.ParseConstraint(constraint)
	if err != nil {
		return fmt.Errorf("requires.kindCompose: %w", err)
	}
	if c.String() == "latest" {
		return fmt.Errorf("requires.kindCompose: %q names no version: write a range such as \">= 0.15\"", constraint)
	}
	v, ok := releaseVersion(build)
	if !ok || c.Allows(v) {
		return nil
	}
	return fmt.Errorf("requires kind-compose %s (requires.kindCompose), but this is kind-compose %s: "+
		"install a release that satisfies it", constraint, v)
}

// checkRequiredVersion reads requires.kindCompose from kind-compose.yml's
// bytes leniently, ignoring every other key, and checks it. It runs before
// the strict decode, so a file written for a newer kind-compose, with keys
// this one does not know, is refused for its version rather than for the
// first unknown key. A file that does not decode even leniently is left for
// the strict decode to report.
func checkRequiredVersion(b []byte) error {
	var head struct {
		Requires struct {
			KindCompose string `json:"kindCompose"`
		} `json:"requires"`
	}
	if err := yaml.Unmarshal(b, &head); err != nil {
		return nil //nolint:nilerr // the strict decode reports it, with its position
	}
	return CheckKindCompose(head.Requires.KindCompose, BuildVersion)
}
