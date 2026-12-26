// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/sineferro/flightpath/program"
)

var update = flag.Bool("update", false, "write the reference")

func TestReferenceIsWritten(t *testing.T) {
	pages, err := program.Reference(rootCommand())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range pages {
		file := filepath.Join("docs/reference", name)
		if *update {
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if is, err := os.ReadFile(file); err != nil || string(is) != text {
			t.Errorf("%s is not what the code makes: run make reference (%v)", file, err)
		}
	}
}
