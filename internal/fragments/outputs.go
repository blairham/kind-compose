// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package fragments

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// OutputPrefix starts every fragment output's variable name: a ${...} that
// starts with it but names no output fails the project's load.
const OutputPrefix = "FRAGMENT_"

var outputKey = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*)\.([A-Za-z0-9][A-Za-z0-9_-]*)$`)

// Variables are a render's outputs (<instance>.<output>) as the compose
// variables the project reads: FRAGMENT_<INSTANCE>_<OUTPUT>, upper case,
// '-' as '_'. A malformed key, or two keys that name one variable, is the
// plugin's error.
func Variables(outputs map[string]string) (map[string]string, error) {
	vars := make(map[string]string, len(outputs))
	from := make(map[string]string, len(outputs))
	for _, k := range slices.Sorted(maps.Keys(outputs)) {
		m := outputKey.FindStringSubmatch(k)
		if m == nil {
			return nil, fmt.Errorf("source plugin: output %q is not <instance>.<output>", k)
		}
		name := OutputPrefix + strings.ToUpper(strings.ReplaceAll(m[1]+"_"+m[2], "-", "_"))
		if other, dup := from[name]; dup {
			return nil, fmt.Errorf("source plugin: outputs %q and %q are both ${%s}", other, k, name)
		}
		from[name] = k
		vars[name] = outputs[k]
	}
	return vars, nil
}
