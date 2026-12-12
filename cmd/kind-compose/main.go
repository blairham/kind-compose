// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

// Command kind-compose runs docker-compose projects on Kubernetes.
package main

import (
	"os"

	"github.com/blairham/kind-compose/command"
)

func main() { os.Exit(command.Run(os.Args[1:])) }
