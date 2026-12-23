// SPDX-FileCopyrightText: 2026 Blair Hamilton
// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/hashicorp/cli"
)

// takeConfig removes the general -c/-config option from args, in any of its
// spellings (-c x, -c=x, -config x, -config=x, --config x, --config=x;
// like Meta.Parse, not -cx), and returns its value and the rest. It stops at "--", and,
// with stopAtPositional, at the first positional argument, so a command line
// passed through to a plugin keeps its own -c. The registry's commands and
// plugin exec are not parsed by Meta.Parse, so they read -c this way (#99).
func takeConfig(args []string, stopAtPositional bool) (path string, rest []string, err error) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || (stopAtPositional && !strings.HasPrefix(a, "-")) {
			return path, append(rest, args[i:]...), nil
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		switch {
		case !strings.HasPrefix(a, "-"):
			rest = append(rest, a)
			continue
		case name == "c" || name == "config":
		default:
			rest = append(rest, a)
			continue
		}
		if !hasValue {
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("%s needs a path", a)
			}
			i++
			value = args[i]
		}
		path = value
	}
	return path, rest, nil
}

// configCommand runs a command the registry defines after taking -c from
// its arguments into *path, where the registry host's closures read it.
type configCommand struct {
	cli.Command
	path *string
	ui   cli.Ui
}

// Run implements cli.Command.
func (c configCommand) Run(args []string) int {
	path, rest, err := takeConfig(args, false)
	if err != nil {
		c.ui.Error("Error parsing flags: " + err.Error())
		return 1
	}
	*c.path = path
	return c.Command.Run(rest)
}

// Help implements cli.Command: the registry's help, plus -c.
func (c configCommand) Help() string {
	return strings.TrimRight(c.Command.Help(), "\n") + `

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.`
}
