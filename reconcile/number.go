// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"strings"

	"github.com/sineferro/roost/identity"
	"github.com/sineferro/roost/platform/statekey"
)

// numberDigits is how many a number that an act may state has in hex, by what it is of a part.
var numberDigits = map[statekey.NumberKind]int{
	statekey.UUIDKind:     identity.UUIDDigits,
	statekey.NodeGUIDKind: identity.GUIDDigits,
	statekey.PortGUIDKind: identity.GUIDDigits,
	statekey.MACKind:      identity.MACDigits,
}

// statesNumber says whether an act takes a text as the number of a part that a machine key holds. Any other, as the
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

// sameNumber says whether two texts are one number of a part, in whatever notation and whatever blanks are around them.
func sameNumber(key statekey.Key, a, b string) bool {
	_, kind, _ := key.Identity()
	digits := func(text string) string {
		_, number, _ := identity.In(text, numberDigits[kind])
		return identity.Digits(number)
	}
	if numberDigits[kind] > 0 && digits(a) != "" {
		return digits(a) == digits(b)
	}
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}
