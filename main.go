// SPDX-License-Identifier: BSD-3-Clause

// Command parliament runs many tyto nodes as one site.
package main

import (
	"os"

	"github.com/sineferro/parliament/internal/command"
)

var stamped string // the version, which the build gives by -X main.stamped=

func main() { os.Exit(command.Main(stamped)) }
