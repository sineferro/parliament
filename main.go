// SPDX-License-Identifier: BSD-3-Clause

// Command parliament runs many tyto nodes as one site.
package main

import (
	"os"

	"github.com/sineferro/parliament/internal/command"
)

func main() { os.Exit(command.Main()) }
