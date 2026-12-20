// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Package vcluster holds what a target provider needs to know about the
// vclusters kind-compose runs projects in.
package vcluster

import (
	"crypto/sha256"
	"encoding/hex"
)

// HostName is the name vcluster gives a namespaced object it syncs to its
// host namespace: <name>-x-<namespace>-x-<vcluster>, or, over 63
// characters, its first 52, a dash and the first 10 hex digits of the full
// name's SHA-256 (vcluster's translate.SafeConcatName, measured on 0.38.1).
// A ServiceAccount in a vcluster's namespace runs its pods as this one on
// the host.
func HostName(name, namespace, vcluster string) string {
	full := name + "-x-" + namespace + "-x-" + vcluster
	if len(full) <= 63 {
		return full
	}
	sum := sha256.Sum256([]byte(full))
	return full[:52] + "-" + hex.EncodeToString(sum[:])[:10]
}
