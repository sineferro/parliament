// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"maps"
	"slices"
	"time"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/facts"
)

// The states of an Enclosure.
const (
	Absent  = "absent"  // no node has joined, or it left
	Joining = "joining" // it has not been read yet
	Joined  = "joined"
	Lost    = "lost"
	// TokenRefused is a node that answers, and does not take the token. It is the Value of its Lost event too.
	TokenRefused = "token-refused"
	// Unknown is one of a part of the site that nothing is heard of.
	Unknown = "unknown"
)

// State is what a keeper knows and has yet to do, and how far that is to be trusted, all of one moment.
type State struct {
	Facts      facts.State          `json:"facts" doc:"The shared facts and what follows from them."`
	Enclosures map[string]Enclosure `json:"enclosures" doc:"The nodes as they were last read, by enclosure."`
	StandIns   map[string][]string  `json:"standIns" doc:"What is [not shown or assumed](../guides/operator.md#stand-ins) of each kind."` //nolint:lll // a tag is one line

	// Waiting is in the order in which they will be done.
	Waiting []Waiting `json:"-"`

	Parts map[string]Part `json:"parts,omitempty" doc:"The parts that other programs run, by name."`

	Half         map[string]string `json:"halfRestored,omitempty" doc:"Those that a restore did not reach, each with why."`
	Doubts       []string          `json:"-"` // the log's
	Unkept       bool              `json:"-"` // the last save of Keep's failed
	Last         uint64            `json:"seq" doc:"The number of the newest event, up to which 'why' goes."`
	DoubtsBefore []string          `json:"whyBefore,omitempty" doc:"What 'why' had before that was accepted or replaced."`
}

// Enclosure is a node as it was last read, at LastRead of site time.
type Enclosure struct {
	State       string       `json:"state" doc:"The state that its node is in."`
	Incarnation int          `json:"incarnation,omitempty" doc:"How often parliament has started or joined a node for it."`
	Life        int          `json:"life" doc:"The machine's life in the run of the node."`
	Seed        string       `json:"seed,omitempty" doc:"What tells one run of the node from another. Left out for a token that may only read."` //nolint:lll // a tag is one line
	LastRead    time.Time    `json:"lastRead,omitzero" doc:"When it last told what it holds, or that nothing of it is new."`
	Share       *float64     `json:"share,omitempty" doc:"The watts that it was told it gives to its buses."`
	Differs     []Difference `json:"differs,omitempty" doc:"What is not as it should be."`
	NewRun      bool         `json:"newRun,omitempty" doc:"Whether it began a run that nobody asked for or has accepted."`
	Powered     bool         `json:"powered" doc:"Whether any of its ports is ready, without which its links are down."`
	BMCOut      bool         `json:"bmcOut,omitempty" doc:"Whether its BMC is out of it, and answers nobody."`
	Failed      []string     `json:"failed,omitempty" doc:"What went wrong in it that nobody has accepted, as the event has it."`
}

// Difference is a machine key that is not as it should be. Refused is set where the node will not be told again as things are,
// and Long where it has differed for longer than Pace's Limit, whatever the reason.
type Difference struct {
	Key     string `json:"key" doc:"The key of the machine."`
	Has     string `json:"has" doc:"What the node holds. Empty for a token that may only read where it may be a secret."`
	Wants   string `json:"wants" doc:"What it should hold. Empty in the same way."`
	Refused bool   `json:"refused" doc:"Whether the node will not be told again as things are."`
	Long    bool   `json:"long" doc:"Whether it has differed for more than 5 s of real time."`
}

// Secretive says whether the value of a machine's key may be a secret: a setting can be a password, the address of an image can
// have one in it, and an alarm that somebody set can wait for one. A site file may name such a key as one that the site goes by.
func Secretive(key string) bool {
	switch statekey.Key(key).Class() {
	case statekey.StagedKey, statekey.SettingKey, statekey.MediaKey, statekey.AlarmSetKey:
		return true
	case statekey.AlarmKey: // which has the value of the key that the alarm stands by
		return Secretive(statekey.Key(key).Name())
	}
	return false
}

// State is the keeper's state now.
func (k *Keeper) State() State {
	now := k.base.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	s := State{Facts: k.model.State(), Enclosures: map[string]Enclosure{}, Waiting: k.waiting.all(),
		StandIns: k.standIns, Half: k.half, Unkept: k.unkept, Last: k.log.Last()}
	s.Doubts, s.DoubtsBefore = k.log.Doubts()
	for name := range k.site.Enclosures {
		e := k.enclosure(name, now)
		e.Powered = k.model.Powered(name)
		s.Enclosures[name] = e
	}
	k.above.show(&s)
	return s
}

// enclosure is all of an Enclosure but for Powered. now is the base clock's. It requires k.mu.
func (k *Keeper) enclosure(name string, now time.Time) Enclosure {
	if r := k.above.of(name); r != nil {
		return r.shown()
	}
	e := Enclosure{State: Absent}
	if n := k.nodes[name]; n != nil {
		e = Enclosure{State: n.is(), Incarnation: n.incarnation, Life: n.life, Seed: n.seed, LastRead: n.lastRead}
		for _, key := range inOrder(k.wants[name]) {
			t := k.wants[name][key]
			if !n.known || n.out(t) || n.holds(key, t) {
				continue
			}
			errand := n.errand(key)
			long := !errand.apart.IsZero() && now.Sub(errand.apart) > k.pace.Limit
			if long || !n.unseen(key) {
				e.Differs = append(e.Differs, Difference{key, n.textOf(key), t.text, errand.over(), long})
			}
		}
		_, e.BMCOut = n.state[k.bmcOutKey(name)]
		k.showShare(n, &e)
		k.showAsides(n, &e)
	}
	_, e.NewRun = k.troubles.newRuns[name]
	e.Failed = slices.Sorted(maps.Keys(k.troubles.failures[name]))
	return e
}

// Graph is the shared facts now, and the number of the newest event that they have. It is one for all who ask while no fact
// changes, and nobody changes it.
func (k *Keeper) Graph() (g *facts.Graph, last uint64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	return k.model.Graph(), k.log.Last()
}

// Nodes is the nodes that were read and answer, and the state of each that did not. An enclosure without a node is in neither.
func (k *Keeper) Nodes() (nodes map[string]nodeapi.Node, not map[string]string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.joinedNodes()
}

// Failure is why the node of an enclosure gave no answer to its last read, nil where it did or where there is none.
func (k *Keeper) Failure(enclosure string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if n := k.nodes[enclosure]; n != nil {
		return n.failure
	}
	return nil
}

// joinedNodes requires k.mu.
func (k *Keeper) joinedNodes() (nodes map[string]nodeapi.Node, not map[string]string) {
	nodes, not = map[string]nodeapi.Node{}, map[string]string{}
	for name, n := range k.nodes {
		if state := n.is(); state == Joined {
			nodes[name] = n.api
		} else {
			not[name] = state
		}
	}
	for name, r := range k.above.machines() {
		if state := r.shown().State; state == Joined {
			nodes[name] = k.above.to.Node(r.in.name, name)
		} else if state != Absent {
			not[name] = state
		}
	}
	return nodes, not
}

// Half is what is wrong with each node that a restore did not reach, by enclosure, and nil for a site that is whole.
func (k *Keeper) Half() map[string]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.half
}
