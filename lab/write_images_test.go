// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sineferro/parliament/platforms"
)

// TestNoLatest has each image in a lab name the release of the program that wrote it: latest is another image from day to day,
// and what else is written names files of the one.
func TestNoLatest(t *testing.T) {
	image := regexp.MustCompile(`(?m)^\s*(?:- )?image: *(.*)$`)
	for name, body := range settings {
		l, err := Read(strings.NewReader(head+body), "", "v1.2.3-0123456", platforms.Of(exampleRoost))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		written, err := l.Kustomize()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name != "provisioner" { // which compose has no way to
			compose, err := l.Compose()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			written["compose.yaml"] = compose["compose.yaml"]
		}
		found := 0
		for file, text := range written {
			for _, m := range image.FindAllSubmatch(text, -1) {
				if found++; !strings.HasSuffix(string(m[1]), ":v1.2.3") {
					t.Errorf("%s: %s has the image %s", name, file, m[1])
				}
			}
		}
		if found < 2 {
			t.Errorf("%s: only %d images were found", name, found)
		}
	}
}
