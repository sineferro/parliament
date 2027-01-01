// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/netip"
	"os"
	"slices"

	"github.com/sineferro/tyto/inventory"
)

// BMC is how a tool reaches a BMC, as tyto's own inventory records it.
type BMC struct {
	Redfish  string `json:"redfish" doc:"Where its Redfish is, as 'host:port'."`
	IPMI     string `json:"ipmi,omitempty" doc:"Where its IPMI is, as 'host:port' over UDP."`
	User     string `json:"user" doc:"The user to log in as."`
	Password string `json:"password" doc:"The password of that user."`
	MACs     []MAC  `json:"macs" doc:"The network cards that it shows."`
}

// MAC is the address of one network card that the BMC shows. Role is "bmc" for its own and "host" for the machine's.
type MAC struct {
	Role string `json:"role" doc:"Whether the card is the machine's or the BMC's own."`
	Path string `json:"path" doc:"The path of its EthernetInterface in Redfish."`
	MAC  string `json:"mac" doc:"Its address, as Redfish writes it."`
}

// Login is one that a BMC takes.
type Login struct{ User, Password string }

// Record is an enclosure in the site's inventory. Of one that is attached it has what the user told, as its node says nothing of
// where its BMC is, and Unknown names what nobody told: "bmcs", or of the one BMC "ipmi", "login" and "macs".
type Record struct {
	Name        string `json:"name" doc:"The enclosure."`
	Place       string `json:"place" doc:"The place that it is in."`
	Unit        int    `json:"unit" doc:"The unit of that place, 0 for none."`
	Slot        string `json:"slot,omitempty" doc:"The slot of that place, where a layout says which there are."`
	BMCs        []BMC  `json:"bmcs" doc:"Its BMCs."`
	Incarnation int    `json:"incarnation" doc:"How often parliament has started or joined a node for it."`

	Attached bool     `json:"attached,omitempty" doc:"Whether somebody else started its node."`
	Unknown  []string `json:"unknown,omitempty" doc:"What nobody told of an attached one."`
}

const maxRecord = 1 << 20 // bytes of what a node writes of itself

func readRecord(path string) (BMC, error) {
	nodes, err := inventory.Read(path, maxRecord)
	if err != nil || len(nodes) != 1 {
		return BMC{}, ErrRecord
	}
	n := nodes[0]
	// A node that starts again gets the same addresses, which have to be some.
	for _, address := range []string{n.Redfish, cmp.Or(n.IPMI, n.Redfish)} {
		if _, err := netip.ParseAddrPort(address); err != nil {
			return BMC{}, ErrRecord
		}
	}
	b := BMC{Redfish: n.Redfish, IPMI: n.IPMI, User: n.User, Password: n.Password, MACs: make([]MAC, len(n.MACs))}
	for i, card := range n.MACs {
		b.MACs[i] = MAC(card)
	}
	return b, nil
}

// Inventory is the path of the site's inventory: every enclosure, where it is, and the addresses and login of its BMCs.
func (f *Fleet) Inventory() string { return f.path("inventory", "") }

// Records is what the inventory holds, by name.
func (f *Fleet) Records() []Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	records := []Record{}
	for _, name := range slices.Sorted(maps.Keys(f.nodes)) {
		n, at := f.nodes[name], f.cfg.Site.Enclosures[name].At
		r := Record{Name: name, Place: at.Place, Unit: at.Unit, Slot: at.Slot, BMCs: []BMC{}, Incarnation: n.Incarnation,
			Attached: n.attached}
		if n.bmc.Redfish != "" {
			r.BMCs = append(r.BMCs, n.bmc)
		}
		if n.attached {
			r.Unknown = n.bmc.unknown()
		}
		records = append(records, r)
	}
	return records
}

// unknown is for the BMC of an attached node.
func (b BMC) unknown() []string {
	if b.Redfish == "" {
		return []string{"bmcs"}
	}
	var not []string
	if b.IPMI == "" {
		not = append(not, "ipmi")
	}
	if b.User == "" {
		not = append(not, "login")
	}
	return append(not, "macs")
}

// Relist is for Listed, once that gives something else. It requires that Listed was set before.
func (f *Fleet) Relist() { f.keepInventory() }

// keepInventory has the inventory be what the fleet is, later where it cannot be written now. No node ends because of that.
func (f *Fleet) keepInventory() {
	f.writing.Lock()
	defer f.writing.Unlock()
	err := f.writeInventory()
	if err == nil || f.behind {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopping {
		return
	}
	f.cfg.Log.Error("the inventory is not what the nodes are, and is tried for until it is", "error", err)
	f.behind = true
	f.again.Go(func() {
		for !f.rewritten() {
		}
	})
}

// rewritten tries once more after a pause, and says whether that was the last time.
func (f *Fleet) rewritten() bool {
	pause := f.cfg.Clock.NewTimer(rewriteEvery)
	select {
	case <-pause.C():
	case <-f.stopped:
		pause.Stop()
		return true
	}
	f.writing.Lock()
	defer f.writing.Unlock()
	if f.writeInventory() != nil {
		return false
	}
	f.behind = false
	f.cfg.Log.Info("the inventory is what the nodes are again")
	return true
}

// writeInventory requires f.writing.
func (f *Fleet) writeInventory() error {
	all := f.Records
	if f.Listed != nil {
		all = f.Listed
	}
	b, err := json.MarshalIndent(all(), "", "  ") //nolint:gosec // the logins are what it is for: its file is 0600
	if err != nil {
		return err
	}
	next := f.path("inventory", ".new")
	if err := os.WriteFile(next, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(next, f.Inventory())
}
