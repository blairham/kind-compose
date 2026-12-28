// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"sigs.k8s.io/yaml"
)

// The source plugin kind and the fragments it rendered (fragments:,
// presets:, patches:, requires.sources and kind-compose.local.yml) were
// removed; stack fragments (use:) replace them. A file that still has any of
// them is refused, naming what to change, never decoded with the key
// ignored: a project that ran a fragment's services would otherwise lose
// them without a word.

// ErrRemoved is the error a removed key or file is refused with.
var ErrRemoved = errors.New("was removed with the source plugin kind")

// StackFragmentsDocs is where use: is documented.
const StackFragmentsDocs = "https://github.com/blairham/kind-compose/blob/main/docs/reference/kind-compose-yml.md#stack-fragments-use"

// LocalFileName is the file that held one engineer's fragment inputs,
// features and preset, beside kind-compose.yml. It is refused.
const LocalFileName = "kind-compose.local.yml"

// removedKeys are the removed top-level keys, in the order they are
// reported, with what replaces each.
var removedKeys = []struct{ key, instead string }{
	{"fragments", "move each instance to use: (stack fragments)"},
	{"presets", "give a stack fragment its inputs with with: on its use: entry"},
	{"patches", "give a stack fragment its inputs with with: on its use: entry"},
}

func removed(what, instead string) error {
	return fmt.Errorf("%s %w: %s; see %s", what, ErrRemoved, instead, StackFragmentsDocs)
}

// checkRemoved refuses kind-compose.yml's bytes when they hold a removed
// key. It reads them leniently and runs before the strict decode, which
// would report the key only as unknown. A file that does not decode even
// leniently is left for the strict decode to report.
func checkRemoved(b []byte) error {
	var head map[string]json.RawMessage
	if err := yaml.Unmarshal(b, &head); err != nil {
		return nil //nolint:nilerr // the strict decode reports it, with its position
	}
	for _, k := range removedKeys {
		if _, ok := head[k.key]; ok {
			return removed(k.key+":", k.instead)
		}
	}
	var req struct {
		Sources json.RawMessage `json:"sources"`
	}
	if r, ok := head["requires"]; ok && json.Unmarshal(r, &req) == nil && req.Sources != nil {
		return removed("requires.sources:",
			"kind-compose runs no source plugin; stack fragments (use:) resolve through stack-fragments' "+
				"resolver plugin, whose range is requires.fragmentResolver")
	}
	return nil
}

// checkLocalFile refuses a kind-compose.local.yml in dir, the project's
// directory.
func checkLocalFile(dir string) error {
	path := filepath.Join(dir, LocalFileName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return removed(LocalFileName, "kind-compose no longer reads "+path+
		": delete it, and give a stack fragment its inputs with with: on its use: entry")
}
