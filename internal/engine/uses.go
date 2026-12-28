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

	"sigs.k8s.io/yaml"

	"github.com/blairham/kind-compose/internal/config"
)

// StackResolver resolves kind-compose.yml's use: (stack fragments) into a
// compose document: the path of the document and its services, and what
// the stack-fragments lock gained or changed.
type StackResolver interface {
	ResolveStack(ctx context.Context, f *config.File) (path string, services, changes []string, err error)
}

// withUses resolves f's stack fragments and returns the compose files to
// load: their document first, then the project's own files. A service both
// define is an error, never an override decided by file order.
func withUses(ctx context.Context, r StackResolver, f *config.File, files []string, errw io.Writer) ([]string, error) {
	if r == nil {
		return nil, errors.New("kind-compose.yml uses stack fragments (use:), which this command cannot resolve")
	}
	path, services, changes, err := r.ResolveStack(ctx, f)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		if _, err = fmt.Fprintln(errw, config.StackLockFile+": "+c); err != nil {
			return nil, err
		}
	}
	resolved := map[string]bool{}
	for _, s := range services {
		resolved[s] = true
	}
	var errs []error
	for _, file := range files {
		own, err := serviceNames(file)
		if err != nil {
			return nil, err
		}
		for _, s := range own {
			if resolved[s] {
				errs = append(errs, fmt.Errorf("service %s is defined both by a stack fragment (use:) and by %s", s, file))
			}
		}
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w\n(set a fragment's inputs with with: in use:)", errors.Join(errs...))
	}
	return append([]string{path}, files...), nil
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
