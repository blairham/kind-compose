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
	// Outputs are values other plugins made for the project: a target
	// provider's, and its fragments'. All are interpolated below .env and the
	// shell, which override them.
	Outputs []OutputSet
}

// OutputSet is one source's outputs.
type OutputSet struct {
	// From names the source in errors: "the provider", "the fragments".
	From   string
	Values map[string]string
	// Prefix is the source's own: a ${...} that starts with it but names
	// no output is an error, not compose's empty string.
	Prefix string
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
	missing := map[int][]string{}
	if len(o.Outputs) > 0 {
		opts = append(opts,
			// After the shell and .env: Merge keeps what they set.
			func(po *cli.ProjectOptions) error {
				for _, s := range o.Outputs {
					po.Environment.Merge(s.Values)
				}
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
					if ok {
						return v, ok
					}
					for i, s := range o.Outputs {
						if s.Prefix != "" && strings.HasPrefix(key, s.Prefix) && !slices.Contains(missing[i], key) {
							missing[i] = append(missing[i], key)
						}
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
	var errs []error
	for i, s := range o.Outputs {
		if len(missing[i]) > 0 {
			errs = append(errs, unknownOutputs(missing[i], s))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return p, nil
}

// ProjectName is the name Load gives the project, read without
// interpolating: a target provider needs it before the fragments render,
// when a ${...} naming one of their outputs has no value yet.
func ProjectName(ctx context.Context, o Options) (string, error) {
	opts := []cli.ProjectOptionsFn{
		cli.WithWorkingDirectory(o.WorkingDir),
		cli.WithOsEnv,
		cli.WithEnvFiles(o.EnvFiles...),
		cli.WithDotEnv,
		cli.WithLoadOptions(func(lo *loader.Options) {
			lo.SkipInterpolation = true
			lo.SkipValidation = true
			lo.SkipConsistencyCheck = true
			lo.SkipResolveEnvironment = true
		}),
	}
	if o.Name != "" {
		opts = append(opts, cli.WithName(o.Name))
	}
	po, err := cli.NewProjectOptions(o.Files, opts...)
	if err != nil {
		return "", err
	}
	p, err := po.LoadProject(ctx)
	if err != nil {
		return "", err
	}
	return p.Name, nil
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
func unknownOutputs(missing []string, s OutputSet) error {
	slices.Sort(missing)
	var errs []error
	for _, m := range missing {
		best, dist := "", -1
		for name := range s.Values {
			if d := editDistance(m, name); dist < 0 || d < dist || (d == dist && name < best) {
				best, dist = name, d
			}
		}
		if best == "" {
			errs = append(errs, fmt.Errorf("${%s}: there are no outputs from %s", m, s.From))
			continue
		}
		errs = append(errs, fmt.Errorf("${%s} is not an output of %s; did you mean ${%s}?", m, s.From, best))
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

// LoadModel loads a compose document that kind-compose wrote itself (from a
// stack-spec stack), as the project name: no shell, no .env and no
// interpolation, since every value in it is already literal. It is
// normalized as Load normalizes a file, so both reach render the same way.
func LoadModel(ctx context.Context, name, workingDir string, doc []byte) (*types.Project, error) {
	return loader.LoadWithContext(ctx, types.ConfigDetails{
		WorkingDir:  workingDir,
		ConfigFiles: []types.ConfigFile{{Filename: "stack.compose.yaml", Content: doc}},
		Environment: types.Mapping{},
	}, func(lo *loader.Options) {
		lo.SetProjectName(name, true)
		lo.SkipInterpolation = true
		lo.ResolvePaths = true
	})
}
