// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"testing"

	"github.com/sineferro/parliament/internal/command"
)

// The test binary is parliament where this is set, so that a test can start and signal the real thing.
const asMain = "PARLIAMENT_TEST_AS_MAIN"

// The tests name files as somebody at the root of the repository does.
func TestMain(m *testing.M) {
	if os.Getenv(asMain) != "" {
		os.Exit(command.Main(""))
	}
	if err := os.Chdir("../../.."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
