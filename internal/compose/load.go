// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package compose loads docker-compose files with compose-go, the reference
// implementation docker compose itself uses, so interpolation, .env files,
// profiles, extends and overrides behave exactly as they do there.
package compose

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

// Options select what is loaded.
type Options struct {
	Files      []string
	WorkingDir string
	Name       string
	Profiles   []string
	EnvFiles   []string
	// Outputs are a target provider's values (its ConfigureResponse.outputs),
	// interpolated below .env and the shell, which override them.
	Outputs map[string]string
	// OutputPrefix is the provider's prefix: a ${...} that starts with it
	// but names no output is an error, not compose's empty string.
	OutputPrefix string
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
	var missing []string
	if len(o.Outputs) > 0 || o.OutputPrefix != "" {
		opts = append(opts,
			// After the shell and .env: Merge keeps what they set.
			func(po *cli.ProjectOptions) error {
				po.Environment.Merge(o.Outputs)
				return nil
			},
			cli.WithLoadOptions(func(lo *loader.Options) {
				// Also applied while the files are read, with no interpolation.
				if lo.Interpolate == nil {
					return
				}
				lookup := lo.Interpolate.LookupValue
				lo.Interpolate.LookupValue = func(key string) (string, bool) {
					v, ok := lookup(key)
					if !ok && o.OutputPrefix != "" && strings.HasPrefix(key, o.OutputPrefix) && !slices.Contains(missing, key) {
						missing = append(missing, key)
					}
					return v, ok
				}
			}),
		)
	}
	po, err := cli.NewProjectOptions(o.Files, opts...)
	if err != nil {
		return nil, err
	}
	p, err := po.LoadProject(ctx)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return nil, unknownOutputs(missing, o.Outputs)
	}
	return p, nil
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

// unknownOutputs is the error for names with a provider's prefix that it
// does not offer, each with the closest name it does.
func unknownOutputs(missing []string, outputs map[string]string) error {
	slices.Sort(missing)
	var errs []error
	for _, m := range missing {
		best, dist := "", -1
		for name := range outputs {
			if d := editDistance(m, name); dist < 0 || d < dist || (d == dist && name < best) {
				best, dist = name, d
			}
		}
		if best == "" {
			errs = append(errs, fmt.Errorf("${%s}: the provider offers no outputs", m))
			continue
		}
		errs = append(errs, fmt.Errorf("${%s} is not an output of the provider; did you mean ${%s}?", m, best))
	}
	return errors.Join(errs...)
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			sub := prev[j-1]
			if a[i-1] != b[j-1] {
				sub++
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, sub)
		}
		prev = cur
	}
	return prev[len(b)]
}
