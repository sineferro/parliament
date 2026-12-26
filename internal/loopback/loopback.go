// SPDX-License-Identifier: BSD-3-Clause

// Package loopback has an address for the servers of a test that let go of their port and take it again. It is for tests.
package loopback

import (
	"fmt"
	"os"
	"runtime"
)

// Own is the host of an address of loopback that the tests of no other package have, where the system has more than one. At
// 127.0.0.1 a test that runs beside this one could get the port between.
func Own() string {
	if runtime.GOOS != "linux" {
		return "127.0.0.1"
	}
	pid := os.Getpid()
	return fmt.Sprintf("127.%d.%d.%d", 1+pid>>16, pid>>8&0xff, pid&0xff)
}
