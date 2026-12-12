// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package compose loads docker-compose files with compose-go, the reference
// implementation docker compose itself uses, so interpolation, .env files,
// profiles, extends and overrides behave exactly as they do there.
package compose

import (
	"context"
	"regexp"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
)

// Options select what is loaded.
type Options struct {
	Files      []string
	WorkingDir string
	Name       string
	Profiles   []string
	EnvFiles   []string
}

// Load returns the normalized project.
func Load(ctx context.Context, o Options) (*types.Project, error) {
	opts := []cli.ProjectOptionsFn{
		cli.WithWorkingDirectory(o.WorkingDir),
		cli.WithOsEnv,
		cli.WithEnvFiles(o.EnvFiles...),
		cli.WithDotEnv,
		cli.WithProfiles(o.Profiles),
		cli.WithResolvedPaths(true),
	}
	if o.Name != "" {
		opts = append(opts, cli.WithName(o.Name))
	}
	po, err := cli.NewProjectOptions(o.Files, opts...)
	if err != nil {
		return nil, err
	}
	return po.LoadProject(ctx)
}

var invalidNameChars = regexp.MustCompile(`[^a-z0-9-]+`)

// DNSName turns a compose name (which may contain '_', '.' or capitals) into a
// valid Kubernetes object name (an RFC 1123 label).
func DNSName(s string) string {
	s = invalidNameChars.ReplaceAllString(strings.ToLower(s), "-")
	s = strings.Trim(s, "-")
	if len(s) > 63 {
		s = strings.TrimRight(s[:63], "-")
	}
	if s == "" {
		s = "x"
	}
	return s
}
