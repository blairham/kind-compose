// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

// What the plugins the tests publish declare, and the variable that makes
// a render re-run behind the cache. Written out here, not imported, so a
// change to any of them on the engine's side fails these tests.
const (
	providerProtocol = 1
	sourceProtocol   = 1
	renderVerifyEnv  = "KIND_COMPOSE_RENDER_VERIFY"
)
