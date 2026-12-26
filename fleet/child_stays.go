// SPDX-License-Identifier: BSD-3-Clause

//go:build !linux && !freebsd

package fleet

import "syscall"

// childAttr keeps a terminal's signals from the nodes, which are stopped in order. A parent that is killed leaves them running.
func childAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
