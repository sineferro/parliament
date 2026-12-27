// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"strings"

	"github.com/sineferro/roost/identity"
	"github.com/sineferro/roost/platform/statekey"
)

// numberDigits is how many a number that a machine-replace may state has in hex, by what it is of a part.
var numberDigits = map[statekey.NumberKind]int{
	statekey.UUIDKind:     identity.UUIDDigits,
	statekey.NodeGUIDKind: identity.GUIDDigits,
	statekey.PortGUIDKind: identity.GUIDDigits,
	statekey.MACKind:      identity.MACDigits,
}

// statesNumber says whether a machine-replace takes a text as the number of a part that a machine key holds. Any other, as the
// address of a group, has it refused altogether.
func statesNumber(key statekey.Key, text string) bool {
	_, kind, _ := key.Identity()
	n, is := numberDigits[kind]
	if !is {
		return false
	}
	_, number, _ := identity.In(text, n)
	return number != "" && (kind != statekey.MACKind || strings.ContainsAny(identity.Digits(number)[1:2], "02468ace"))
}
