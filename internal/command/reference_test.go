// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"testing"

	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/testing/reference"
)

func TestReferenceIsWritten(t *testing.T) {
	pages, err := program.Reference(rootCommand())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range pages {
		reference.Matches(t, name, text)
	}
}
