// SPDX-License-Identifier: BSD-3-Clause

package nodetest

import (
	"context"
	"maps"
	"testing"

	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/nodeapi"
)

// CardPlatform is the platform of tyto's test roost whose Card shows its serial number, its part number, and a MAC address and a
// GUID of its port CardPort.
const (
	CardPlatform = "integrity"
	Card         = "nic1"
	CardPort     = "P1"
)

// TakesReplacement runs how a node has a part replaced by one of another serial number, on a rig whose part is that of its start.
func TakesReplacement(t *testing.T, start Rig, part, port string) {
	r := &rig{t, start}
	serial, model := statekey.Serial(part).String(), statekey.PartNumber(part).String()
	mac, guid := statekey.MAC(part, port).String(), statekey.GUID(part, port).String()
	numbers := func() map[string]string {
		t.Helper()
		all, m := map[string]string{}, need(r, r.Node.Machine)
		for _, key := range []string{serial, model, mac, guid} {
			if all[key] = m.State[key].Text; all[key] == "" {
				r.Fatalf("it shows no %s", key)
			}
		}
		return all
	}
	replace := func(serial string, identity map[string]string) nodeapi.Act {
		body := map[string]any{"component": part, "serial": serial}
		if identity != nil {
			body["identity"] = identity
		}
		return nodeapi.Act{Name: "machine-replace", Body: body}
	}
	was := numbers()
	r.do(replace("NEW-1", map[string]string{"mac." + port: was[mac]}))
	is := numbers()
	all := need(r, func(ctx context.Context) (nodeapi.Changes, error) { return r.Node.Changes(ctx, 0) })
	if n := len(all.Changes); n == 0 || all.Changes[n-1].Seq >= all.Seq {
		r.Errorf("it lists every change that it counts by now, up to %d", all.Seq)
	}
	if is[serial] != "NEW-1" || is[model] != was[model] || is[mac] != was[mac] || is[guid] == was[guid] {
		r.Errorf("with its MAC address stated %v became %v", was, is)
	}
	r.do(replace("NEW-2", nil))
	if is = numbers(); is[serial] != "NEW-2" || is[model] != was[model] || is[mac] == was[mac] || is[guid] == was[guid] {
		r.Errorf("with nothing stated %v became %v", was, is)
	}
	r.do(replace("NEW-5", map[string]string{"part-number": "MODEL-2"}), replace("NEW-6", nil))
	if is = numbers(); is[serial] != "NEW-6" || is[model] != "MODEL-2" {
		r.Errorf("with a part number stated, and then another part with none, %v became %v", was, is)
	}
	r.do(replace(was[serial], nil))
	if is = numbers(); !maps.Equal(is, was) {
		r.Errorf("with the serial number of the start %v became %v", was, is)
	}
	r.do(nodeapi.Act{Name: "machine-remove", Body: map[string]string{"component": part}}, replace("NEW-3", nil))
	if _, out := need(r, r.Node.Machine).State[statekey.Faulted(part, statekey.FaultAbsent).String()]; out {
		r.Error("a part that was out is still out once it is replaced")
	}
	for what, identity := range map[string]map[string]string{
		"a part number of blanks":   {"part-number": " "},
		"its serial number twice":   {"serial": "NEW-4"},
		"a number that it has not":  {"mac.none": was[mac]},
		"a text that is no address": {"mac." + port: "N/A"},
		"the address of a group":    {"mac." + port: "FF:FF:FF:FF:FF:FF"},
	} {
		r.refused(what, r.Node.Do(r.Context(), replace("NEW-4", identity)), 400, "invalid")
	}
	other := nodeapi.Act{Name: "machine-replace", Body: map[string]string{"component": "none", "serial": "NEW-4"}}
	r.refused("no such part", r.Node.Do(r.Context(), other), 400, "invalid")
	r.holds(map[string]string{serial: "NEW-3"})
}
