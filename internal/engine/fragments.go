// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/config"
	"github.com/blairham/kind-compose/internal/fragments"
)

// withFragments renders f's fragments and returns the compose files to load:
// the rendered model first, then the project's own files, and the variables
// its outputs give the project's interpolation. A service both
// define is an error, never an override decided by file order: changing a
// fragment's service is what patches: are for.
func withFragments(
	ctx context.Context,
	r FragmentRenderer,
	f *config.File,
	cli fragments.CLI,
	files []string,
	errw io.Writer,
) ([]string, map[string]string, error) {
	if r == nil {
		return nil, nil, errors.New("kind-compose.yml uses fragments, which this command cannot render")
	}
	res, err := r.RenderFragments(ctx, f, cli)
	if err != nil {
		return nil, nil, err
	}
	for _, w := range res.Warnings {
		if _, err = fmt.Fprintln(errw, "Warning: "+w); err != nil {
			return nil, nil, err
		}
	}
	rendered := map[string]bool{}
	for _, s := range res.Services {
		rendered[s] = true
	}
	var errs []error
	for _, file := range files {
		own, err := serviceNames(file)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range own {
			if rendered[s] {
				errs = append(errs, fmt.Errorf("service %s is defined both by %s and by %s",
					s, instanceOf(s, f), file))
			}
		}
	}
	if len(errs) > 0 {
		return nil, nil, fmt.Errorf(
			"%w\n(change a fragment's service with patches: in kind-compose.yml)",
			errors.Join(errs...),
		)
	}
	return append([]string{res.Path}, files...), res.Outputs, nil
}

// serviceNames are the services: keys of one compose file, as written.
func serviceNames(file string) ([]string, error) {
	b, err := os.ReadFile(file) //nolint:gosec // the project's own compose file
	if err != nil {
		return nil, err
	}
	var m struct {
		Services map[string]any `json:"services"`
	}
	if err = yaml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return slices.Sorted(maps.Keys(m.Services)), nil
}

// instanceOf names the fragment instance a rendered service came from, by
// the instance name that prefixes it.
func instanceOf(service string, f *config.File) string {
	for _, name := range slices.Sorted(maps.Keys(f.Fragments)) {
		if service == name || strings.HasPrefix(service, name+"-") {
			return "fragment instance " + name
		}
	}
	return "the rendered fragments"
}
