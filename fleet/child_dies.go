// SPDX-License-Identifier: BSD-3-Clause

//go:build linux || freebsd

package fleet

import "syscall"

// childAttr keeps a terminal's signals from the nodes, which are stopped in order, and has them die with a parent that is
// killed. A program that has rights of its own, as by setcap, does not.
func childAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
