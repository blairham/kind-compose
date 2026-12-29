// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/blairham/plugin-registry/address"
	"github.com/blairham/plugin-registry/index"
	"sigs.k8s.io/yaml"
)

// UserConfigName is the user's kind-compose config file, in kind-compose's
// directory of the user's config directory, beside the user's backends.yaml.
const UserConfigName = "config.yaml"

// Trust is one trusted namespace: plugins in Namespace must be signed by
// Identity (a regular expression) through Issuer, and the namespace's
// plugin index by IndexIdentity through the same issuer.
type Trust struct {
	Namespace string `json:"namespace"`
	Issuer    string `json:"issuer"`
	Identity  string `json:"identity"`
	// FragmentIdentity is matched instead of Identity for a fragment, which
	// may also be signed by publish-fragment.yml at its own <name>/v<version>
	// tag; empty holds fragments to Identity.
	FragmentIdentity string `json:"fragmentIdentity,omitempty"`
	// Index is the namespace's plugin index, an OCI reference. The plugin
	// registry reads it at <registry>/<namespace>/registry-index:latest
	// (IndexReference), so that is the only value it may take; empty means
	// that. A mirror of the namespace (mirrors:) moves it with the plugins.
	Index string `json:"index,omitempty"`
	// IndexIdentity is the identity the index must be signed by: empty means
	// the index workflow of the namespace's plugin-registry repository, on
	// main (the plugin registry's default).
	IndexIdentity string `json:"indexIdentity,omitempty"`
}

// UserConfig is the user's kind-compose config file: the namespaces the
// user trusts in every project.
type UserConfig struct {
	// Path is the file read, whether or not it exists.
	Path string `json:"-"`
	// Trust lists trusted namespaces. An entry replaces the built-in one
	// for its namespace; kind-compose.yml's trust: replaces both.
	Trust []Trust `json:"trust,omitempty"`
}

// UserConfigPath is where the user's config file is: kind-compose/config.yaml
// in the user's config directory.
func UserConfigPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "kind-compose", UserConfigName), nil
}

// LoadUser reads the user's config file. A missing file is an empty config;
// an unknown key or an invalid trust entry is an error naming the file.
func LoadUser() (*UserConfig, error) {
	path, err := UserConfigPath()
	if err != nil {
		// No config directory (no HOME): nothing to read.
		return &UserConfig{}, nil //nolint:nilerr // see above
	}
	u := &UserConfig{Path: path}
	b, err := os.ReadFile(path) //nolint:gosec // the user's own config file
	if errors.Is(err, os.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return nil, err
	}
	if uerr := yaml.UnmarshalStrict(b, u); uerr != nil {
		return nil, fmt.Errorf("%s: %w", path, uerr)
	}
	if terr := checkTrust(u.Trust); terr != nil {
		return nil, fmt.Errorf("%s: %w", path, terr)
	}
	return u, nil
}

// IndexReference is the OCI reference the plugin registry reads namespace's
// plugin index from: ghcr.io/<namespace>/registry-index:latest.
func IndexReference(namespace string) string {
	return address.DefaultRegistry + "/" + index.Repository(namespace) + ":" + index.Tag
}

var namespaceSegment = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var errIncompleteTrust = errors.New("namespace, issuer and identity are all required")

// checkTrust refuses an incomplete entry, a namespace that cannot be in an
// address, an identity that is not a regular expression, an index the
// plugin registry would not read, and a namespace listed twice.
func checkTrust(list []Trust) error {
	seen := map[string]bool{}
	for i, t := range list {
		where := fmt.Sprintf("trust entry %d", i+1)
		if t.Namespace != "" {
			where += " (" + t.Namespace + ")"
		}
		switch {
		case t.Namespace == "" || t.Issuer == "" || t.Identity == "":
			return fmt.Errorf("%s: %w", where, errIncompleteTrust)
		case !namespaceSegment.MatchString(t.Namespace):
			return fmt.Errorf("%s: namespace %q must be lowercase letters, digits and single hyphens", where, t.Namespace)
		case seen[t.Namespace]:
			return fmt.Errorf("%s: namespace %s is listed twice", where, t.Namespace)
		}
		seen[t.Namespace] = true
		for _, re := range []struct{ key, v string }{
			{"identity", t.Identity}, {"fragmentIdentity", t.FragmentIdentity}, {"indexIdentity", t.IndexIdentity},
		} {
			if _, err := regexp.Compile(re.v); err != nil {
				return fmt.Errorf("%s: %s is not a regular expression: %w", where, re.key, err)
			}
		}
		if t.Index != "" && !isIndexOf(t.Index, t.Namespace) {
			return fmt.Errorf("%s: index %q: the plugin registry reads %s's index from %s; "+
				"to read the namespace from another registry, mirror it (mirrors:)",
				where, t.Index, t.Namespace, IndexReference(t.Namespace))
		}
	}
	return nil
}

// isIndexOf reports whether ref names namespace's index, as IndexReference
// spells it, with the registry or the tag left out or not.
func isIndexOf(ref, namespace string) bool {
	ref = strings.TrimPrefix(ref, address.DefaultRegistry+"/")
	ref = strings.TrimSuffix(ref, ":"+index.Tag)
	return ref == index.Repository(namespace)
}
