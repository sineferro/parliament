// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import "github.com/sineferro/roost/platform/statekey"

// statesNumber says whether an act may state a text, with what is around it, as the number of a part that a machine key holds.
// One that has any other among its numbers is refused altogether.
func statesNumber(key statekey.Key, text string) bool {
	kind := kindOf(key)
	return kind != statekey.NoNumber && kind.Fits(text, text) == nil
}

// kindOf is the kind of the number of a part that a machine key holds.
func kindOf(key statekey.Key) statekey.NumberKind {
	_, kind, _ := key.Identity()
	return kind
}
