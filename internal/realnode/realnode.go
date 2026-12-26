// SPDX-License-Identifier: BSD-3-Clause

// Package realnode is where the tests with real nodes find a tyto and its test roost. It is for tests.
package realnode

import (
	"errors"
	"os"
	"testing"
)

// The environment names them by these.
const (
	Tyto  = "PARLIAMENT_TYTO"
	Roost = "PARLIAMENT_ROOST"
)

// errHalf is one of the two alone, as after a slip in the name of the other: to skip then would hide that no real node ran.
var errHalf = errors.New("one of " + Tyto + " and " + Roost + " is set, and the other is not")

func find(getenv func(string) string) (tyto, roost string, err error) {
	if tyto, roost = getenv(Tyto), getenv(Roost); (tyto == "") != (roost == "") {
		err = errHalf
	}
	return tyto, roost, err
}

// Find gives the tyto and its roost, both "" where the environment has neither. The test fails where it has one of them.
func Find(t testing.TB) (tyto, roost string) {
	t.Helper()
	tyto, roost, err := find(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return tyto, roost
}

// Need is Find for a test that is skipped without them.
func Need(t testing.TB) (tyto, roost string) {
	t.Helper()
	if tyto, roost = Find(t); tyto == "" {
		t.Skip(Tyto + " and " + Roost + " name no node to run")
	}
	return tyto, roost
}
