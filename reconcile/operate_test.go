// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

func to(act, body string, enclosures ...string) Operator {
	return Operator{Enclosures: enclosures, Act: act, Body: json.RawMessage(body)}
}

// give has nodes do an act now, and gives what became of it.
func (r *rig) give(o Operator) map[string]Outcome {
	r.Helper()
	_, all, err := r.k.Operate(r.Context(), time.Time{}, o)
	if err != nil {
		r.Fatalf("Operate = %v", err)
	}
	return all
}

const (
	press = `{"computer":"host"}`
	card0 = `{"component":"nv0"}`
)

// seated is demo with parts that can be taken out of the trays.
func seated(_ *rig, _ *site.Site, a, b *fake.Config) { a.Seats, b.Seats = true, true }

func TestWhatTheSiteHolds(t *testing.T) {
	k := func() *Keeper {
		s := demo()
		s.Kinds["shelf"] = site.Kind{Share: "out.load", ReleasesPerst: site.States{{fake.HostPower: "on"}}}
		s.Kinds["inner"] = site.Kind{Perst: "slot.perst"}
		s.Enclosures["inner"] = site.Enclosure{Kind: "inner", In: "shelf", Need: 1}
		s.Enclosures["untold"] = site.Enclosure{Kind: "inner", In: "a", Need: 1} // as a does not show it
		s.Enclosures["alone"] = site.Enclosure{Kind: "inner", Need: 1}
		tray := s.Kinds["tray"]
		tray.Flows = []string{"flow0"}
		tray.Ports = map[string]int{"nv0": 2, "spare": 2, "host.cable.eth0": 1}
		s.Kinds["tray"] = tray
		return New(s, facts.New(s), &direct{clk: clock.NewDriven(epoch)}, events.New(1), nil, Pace{})
	}()
	for _, c := range []struct{ enclosure, act, body, call string }{
		{"a", "machine-ac-loss", `{"feed":"feed-a"}`, "facts/enclosure"},
		{"a", "machine-ac-restore", `{"feed":"feed-a"}`, "facts/enclosure"},
		{"a", "machine-ac-cycle", press, "facts/enclosure"},
		{"a", "machine-link", `{"component":"nv0","width":0}`, "facts/path"},
		{"a", "machine-link", `{"component":"spare","width":2}`, "facts/link"},
		{"a", "machine-links", `{"links":[{"component":"gpu0","width":2},{"component":"nv0","width":0}]}`, "facts/path"},
		{"a", "machine-links", `{"links":[{"computer":"host","port":"eth0","up":false}]}`, "facts/link"},
		{"a", "machine-cable", `{"computer":"host","port":"eth0","out":true}`, "facts/link"},
		{"a", "machine-condition", `{"component":"leak0","health":"ok"}`, "facts/leak"},
		{"a", "machine-condition", `{"component":"flow0","health":"ok"}`, "facts/loop"},
		{"shelf", "machine-input", `{"signal":"out.load","value":"1"}`, "operator/machine-hold"},
		{"a", "clock-advance", `{"by":"1m"}`, "clock/scale"},
		{"a", "clock-scale", `{"scale":2}`, "clock/scale"},
		{"a", "schedule-add", `{"after":"1m","act":"machine-button","body":{}}`, "schedule/add"},
		{"a", "schedule-clear", `{"all":true}`, "schedule/clear"},
		{"a", "snapshot-take", `{"name":"x"}`, "snapshot"},
		{"a", "restore", `{}`, "restore"},

		{"a", "machine-ac-loss", `{"feed":"feed-b"}`, ""},
		{"shelf", "machine-ac-loss", `{"feed":"feed-a"}`, ""},
		{"shelf", "machine-ac-cycle", press, ""},
		{"a", "machine-link", `{"component":"gpu0","width":0}`, ""},
		{"shelf", "machine-link", `{"component":"nv0","width":0}`, ""},
		{"a", "machine-cable", `{"computer":"host","port":"eth1","out":true}`, ""},
		{"a", "machine-condition", `{"component":"nv0","health":"critical"}`, ""},
		{"shelf", "machine-input", `{"signal":"other","value":"1"}`, ""},
		{"a", "machine-input", `{"signal":"out.load","value":"1"}`, ""},
		{"shelf", "machine-hold", `{"signal":"out.load","value":"1"}`, ""},
		{"inner", "machine-choose", `{"component":"slot","choice":"mode","slot":"active","value":"x"}`, ""},
		{"inner", "machine-hold", `{"component":"slot","choice":"perst","slot":"active","value":"asserted"}`, ""},
		{"untold", "machine-choose", `{"component":"slot","choice":"perst","slot":"active","value":"asserted"}`, ""},
		{"alone", "machine-choose", `{"component":"slot","choice":"perst","slot":"active","value":"asserted"}`, ""},
		{"a", "machine-remove", card0, ""},
		{"a", "machine-button", press, ""},
		{"a", "controller-reset", `{"controller":"bmc"}`, ""},
		{"a", "new-act", `{"component":"nv0"}`, ""},
		{"a", "machine-link", `{"component":7}`, ""},
	} {
		if err := k.takes(to(c.act, c.body, c.enclosure)); c.call == "" {
			if err != nil {
				t.Errorf("%s %s of %s = %v", c.act, c.body, c.enclosure, err)
			}
		} else if held := new(HeldError); !errors.As(err, &held) || held.Calls[c.enclosure] != c.call {
			t.Errorf("%s %s of %s = %+v, want %s", c.act, c.body, c.enclosure, err, c.call)
		}
	}
	// Where one of several enclosures refuses, none is told.
	err := k.takes(to("machine-link", `{"component":"nv0","width":0}`, "shelf", "a"))
	if held := new(HeldError); !errors.As(err, &held) {
		t.Errorf("of two = %v", err)
	} else {
		want(t, "calls", held.Calls, map[string]string{"a": "facts/path"})
	}
	// What the one that it sits in holds is changed at that one, by no one call.
	const reset = `{"component":"slot","choice":"perst","slot":"active","value":"asserted"}`
	held := func(body string) map[string]string {
		by := new(HeldByAnotherError)
		if err := k.takes(to("machine-choose", body, "inner", "alone")); !errors.As(err, &by) && err != nil {
			t.Errorf("%s = %v", body, err)
		}
		return by.By
	}
	want(t, "who holds it before that one was read", held(reset), map[string]string(nil))
	changes, _ := k.model.Read("shelf", facts.Reading{fake.HostPower: "on"})
	k.settle(changes, instant{at: epoch}, 0)
	for _, body := range []string{reset, strings.Replace(reset, "asserted", "released", 1),
		strings.Replace(reset, "active", "pending", 1)} {
		want(t, "who holds it: "+body, held(body), map[string]string{"inner": "shelf"})
	}
	// These the node refuses.
	for _, body := range []string{`{"component":"slot","choice":"perst","slot":"active"}`,
		`{"component":"slot","choice":"perst","value":"asserted"}`, strings.Replace(reset, "asserted", "other", 1),
		strings.Replace(reset, "active", "other", 1), strings.Replace(reset, "{", `{"more":1,`, 1),
		strings.Replace(reset, `"asserted"`, "1", 1)} {
		want(t, "who holds it: "+body, held(body), map[string]string(nil))
	}
}

// What another enclosure is in a slot is changed at that one.
func TestWhoHoldsASlot(t *testing.T) {
	run(t, slotted, func(r *rig) {
		const card = `{"component":"card","serial":"X-1"}`
		held := func(enclosure, act, body string) map[string]string {
			by := new(HeldByAnotherError)
			if err := r.k.takes(Operator{[]string{enclosure}, act, json.RawMessage(body)}); !errors.As(err, &by) && err != nil {
				t.Errorf("%s = %v", body, err)
			}
			return by.By
		}
		for _, body := range []string{card, `{"component":"card"}`, `{"component":"card","serial":""}`,
			`{"component":"card","serial":"X-1","identity":{"mac.P1":"02:00:5E:00:20:02"}}`,
			`{"component":"card","resources":{"/redfish/v1/Slot":{"serial":"X-1"}}}`, `{"component":"card","more":1}`} {
			r.want("who holds it: "+body, held("a", "machine-replace", body), map[string]string{"a": "b"})
		}
		none := map[string]string(nil)
		r.want("another part", held("a", "machine-replace", `{"component":"nv0","serial":"X-1"}`), none)
		r.want("the card itself", held("b", "machine-replace", `{"component":"board","serial":"X-1"}`), none)
		r.want("taking it out", held("a", "machine-remove", `{"component":"card"}`), none)
		r.want("no part", held("a", "machine-replace", `{"serial":"X-1"}`), none)
		r.b.Set("q:board.serial", nodeapi.Value{Validity: "unpowered"})
		r.passes(3)
		r.want("one that shows no number", held("a", "machine-replace", card), none)
	})
}

func TestWrongOperator(t *testing.T) {
	run(t, nil, func(r *rig) {
		for _, c := range []struct {
			o    Operator
			want error
		}{
			{to("machine-button", press, "a", "c"), ErrUnknown},
			{to("machine-button", press), ErrOperator},
			{to("machine-button", press, "a", "a"), ErrOperator},
			{to("", press, "a"), ErrOperator},
			{to("machine-button", `[]`, "a"), ErrOperator},
			{to("machine-button", `null`, "a"), ErrOperator},
		} {
			if _, _, err := r.k.Operate(r.Context(), time.Time{}, c.o); !errors.Is(err, c.want) {
				r.Errorf("%+v = %v, want %v", c.o, err, c.want)
			}
		}
		r.k.Hold()
		r.k.Release(map[string]string{})
		if _, _, err := r.k.Operate(r.Context(), time.Time{}, to("machine-button", press, "a")); !errors.Is(err, ErrHalf) {
			r.Errorf("in a half restored site = %v", err)
		}
		r.want("acts for nodes", len(r.timing.asked), 0)
	})
}

// A button that somebody pressed stays pressed, and what follows from it is the site's as from any tool.
func TestOperateAtOneInstant(t *testing.T) {
	const lead = every / 2
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) { r.timing.lead = lead }, func(r *rig) {
		at := r.clk.Now().Add(lead)
		got := r.give(to("machine-button", press, "a", "b"))
		r.want("what became of it", got, map[string]Outcome{"a": {Done: true, At: at}, "b": {Done: true, At: at}})
		synctest.Wait() // what follows from it is told after it
		if first := r.timing.asked[0]; !first.at.Equal(at) || len(first.acts) != 2 {
			r.Errorf("asked for %+v, want both at %v", first, at)
		}
		r.passes(10)
		r.want("told", r.told(), []string{"operator a machine-button=", "operator b machine-button="})
		r.holds("a", r.a, "standby off 0 ok")
		s := r.k.State()
		r.want("doubts and differences", []any{len(s.Doubts), s.Enclosures["a"].Differs}, []any{0, []Difference(nil)})
	})
}

func TestOperateGivesTheAnswer(t *testing.T) {
	run(t, nil, func(r *rig) {
		stall := to(fake.Stall, `{"phase":"apply"}`, "a", "b")
		r.want("the answers", r.give(stall), map[string]Outcome{
			"a": {Done: true, At: r.clk.Now(), Answer: json.RawMessage(`{"id":1}`)},
			"b": {Done: true, At: r.clk.Now(), Answer: json.RawMessage(`{"id":1}`)}})
		r.want("acts for an instant", len(r.timing.asked), 0)
		w, _, err := r.k.Operate(r.Context(), r.clk.Now().Add(every), stall)
		if err != nil || w.ID == 0 {
			r.Fatalf("for an instant = %+v, %v", w, err)
		}
		r.passes(3)
		r.want("acts for an instant when one is asked for", len(r.timing.asked), 1)

		r.timing.setLead(every)
		near, all, err := r.k.Operate(r.Context(), r.clk.Now().Add(every/2), stall)
		r.want("for one that is nearer than the lead", []any{all["a"].Done, all["a"].Answer, near.ID, err},
			[]any{true, json.RawMessage(nil), w.ID + 1, nil})
	})
}

// One that is answered is done as it is given, and not a lead later as those are that all nodes do at one instant.
func TestAnAnsweredActIsOfTheInstantThatItWasDoneAt(t *testing.T) {
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) { r.timing.lead = every / 2 }, func(r *rig) {
		r.k.Leave("shelf")
		r.events()
		now := r.clk.Now()
		w, all, err := r.k.Operate(r.Context(), time.Time{}, to(fake.Stall, `{"phase":"apply"}`, "a", "shelf"))
		r.want("the instants", []any{w.At, all["a"].At, all["shelf"].At, err}, []any{now, now, now, nil})
	})
}

// What came of it is told at each enclosure, and is no doubt of the run.
func TestOperateInVain(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.k.Leave("shelf")
		r.events()
		now := r.clk.Now()
		r.want("a body that is refused", r.give(to("machine-button", `{"computer":"x"}`, "a", "shelf")), map[string]Outcome{
			"a": {At: now, Status: 400, Reason: "invalid"}, "shelf": {At: now, Reason: NotJoined}})
		r.b.Silence()
		r.want("no answer", r.give(to("machine-button", press, "b")), map[string]Outcome{"b": {At: now, Reason: NoAnswer}})
		r.b.Answer()
		r.passes(5)
		r.want("told", r.told(), []string{"operator a machine-button=invalid", "operator shelf machine-button=not-joined",
			"operator b machine-button=no-answer"})
		r.want("doubts", len(r.k.State().Doubts), 0)
	})
}

// An act that a node does not have is a mistake of whoever asks for it, now or later, and none of the nodes does it.
func TestOperateWithoutTheAct(t *testing.T) {
	run(t, func(r *rig, _ *site.Site, a, _ *fake.Config) { a.Seats = true }, func(r *rig) {
		r.k.Leave("shelf")
		r.events()
		for _, at := range []time.Time{{}, r.clk.Now().Add(every)} {
			for _, c := range []struct {
				o    Operator
				lack []string
			}{{to("new-act", `{}`, "b", "shelf", "a"), []string{"a", "b"}},
				{to("machine-remove", `{"component":"nv0"}`, "a", "b"), []string{"b"}}} {
				_, all, err := r.k.Operate(r.Context(), at, c.o)
				no := new(LackError)
				if !errors.As(err, &no) || !slices.Equal(no.Enclosures, c.lack) || all != nil {
					r.Errorf("%s at %v = %v, %v, want that %v lack it", c.o.Act, at, all, err, c.lack)
				}
			}
		}
		r.passes(3)
		r.want("told", r.told(), []string(nil))
	})
}

func TestOperateWaits(t *testing.T) {
	run(t, nil, func(r *rig) {
		k := r.keeps()
		at, o := r.clk.Now().Add(4*every), to("machine-button", press, "a")
		w, all, err := r.k.Operate(r.Context(), at, o)
		if err != nil || all != nil {
			r.Fatalf("Operate = %v, %v", all, err)
		}
		gone, _, _ := r.k.Operate(r.Context(), at, to("machine-button", press, "b"))
		if err := r.k.Cancel(gone.ID); err != nil {
			r.Error(err)
		}
		waits := []Waiting{{ID: w.ID, At: at, Operator: &o}}
		r.want("waiting", r.k.State().Waiting, waits)
		r.want("kept", k.kept().Waiting, waits)
		r.want("in a snapshot", r.saves().Waiting, []Left{{ID: w.ID, In: duration.Of(4 * every), Operator: &o}})
		r.passes(3)
		r.want("before its instant", r.told(), []string(nil))
		r.passes(3)
		r.want("after it", r.told(), []string{"operator a machine-button="})
		r.holds("b", r.b, "main on 0 ok")
		r.want("waiting after it", r.k.State().Waiting, []Waiting{})
	})
}

// saves is what a snapshot has of the keeper.
func (r *rig) saves() Saved {
	r.Helper()
	shot, err := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
	if err != nil {
		r.Fatal(err)
	}
	return shot.Saved
}

// A part that somebody took out or seated badly stays so: its link is set as the site has it, and that is all that is the site's.
func TestAPartStaysAsItWasPut(t *testing.T) {
	run(t, seated, func(r *rig) {
		r.give(to("machine-misseat", card0, "a"))
		r.passes(60)
		r.want("told of one that sits badly", r.told(), []string{"operator a machine-misseat="})
		r.holds("a", r.a, "main on 1 ok")
		r.want("differences of it", r.k.State().Enclosures["a"].Differs, []Difference(nil))

		r.give(to("machine-remove", card0, "a"))
		r.passes(60)
		r.want("told of one that is out", r.told(), []string{"operator a machine-remove="})
		r.want("differences of that", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		r.k.mu.Lock()
		n := r.k.nodes["a"]
		r.want("reads since one that left nothing to do", n.reads-n.calm, uint64(0))
		r.k.mu.Unlock()

		r.act(cable(true)) // which the node cannot be told meanwhile
		r.passes(60)
		r.want("told with the cable out", r.told(), []string(nil))
		r.want("differences with it out", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		r.want("the last state", r.k.State().Doubts, []string(nil))

		r.give(to("machine-reseat", card0, "a")) // which sets the link to its own width
		r.passes(3)
		r.holds("a", r.a, "main on 0 ok")
		r.act(cable(false))
		r.passes(3)
		r.holds("a", r.a, well)
		r.want("doubts at the end", r.k.State().Doubts, []string(nil))
	})
}

// A node that refuses for a part that was taken out just now is asked again once that is back.
func TestAPartTakenOutJustNow(t *testing.T) {
	run(t, seated, func(r *rig) {
		r.do(r.a, "machine-remove", map[string]any{"component": "nv0"})
		r.act(cable(true))
		r.passes(3)
		r.want("told", r.told(), []string(nil))
		r.do(r.a, "machine-reseat", map[string]any{"component": "nv0"})
		r.passes(3)
		r.holds("a", r.a, "main on 0 ok")
		r.want("doubts", r.k.State().Doubts, []string(nil))
	})
}

// Somebody else's width is put right on a part that sits badly too, where the width that shows does not change by it.
func TestAWidthIsSetRightBehindABadSeat(t *testing.T) {
	run(t, seated, func(r *rig) {
		r.give(to("machine-misseat", card0, "a"))
		r.passes(2)
		r.events()
		for range 2 {
			r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 1})
			r.passes(3)
			m, _ := r.a.Machine(r.Context())
			r.want("what it is set to", m.State["nv0.link-set"], nodeapi.Value{Text: "2"})
			r.want("told", r.told(), []string{"reasserted a nv0.link-width=2"})
		}
	})
}

func TestReadOfANode(t *testing.T) {
	run(t, nil, func(r *rig) {
		got, out, err := r.k.Read(r.Context(), "a", "updates", "after=7", false)
		r.want("a read", []any{string(got), out, err}, []any{`{"query":"after=7","read":"updates"}`, Outcome{Done: true}, nil})
		_, out, err = r.k.Read(r.Context(), "a", "none", "", false)
		r.want("a read that is not there", []any{out, err}, []any{Outcome{Reason: NoAct}, nil})
		for _, id := range []string{"snapshot", "snapshot-taken"} {
			held := new(HeldError)
			if _, _, err := r.k.Read(r.Context(), "a", id, "", false); !errors.As(err, &held) || held.Calls["a"] != "snapshot" {
				r.Errorf("%s = %v", id, err)
			}
		}
		if _, _, err := r.k.Read(r.Context(), "c", "updates", "", false); !errors.Is(err, ErrUnknown) {
			r.Errorf("of no enclosure = %v", err)
		}
		r.k.Leave("a")
		_, out, err = r.k.Read(r.Context(), "a", "updates", "", false)
		r.want("a read of none", []any{out, err}, []any{Outcome{Reason: NotJoined}, nil})
	})
}

// A node is not asked again and again for what a part that is out cannot take.
func TestAPartThatIsOutIsNotTold(t *testing.T) {
	run(t, seated, func(r *rig) {
		o := &odd{Node: r.a}
		r.join("a", o, 2)
		r.do(r.a, "machine-remove", map[string]any{"component": "nv0"})
		r.passes(2)
		r.events()
		r.act(cable(true))
		r.passes(5)
		r.want("acts for the node", o.acts, 0)
		r.do(r.a, "machine-reseat", map[string]any{"component": "nv0"})
		r.passes(3)
		for _, e := range r.events() {
			if strings.Contains(e, ".link-set") || strings.Contains(e, ".absent") {
				r.Errorf("%s is told of", e)
			}
		}
	})
}

// A part that is taken out as the node is about to be put right is no refusal.
func TestAPartTakenOutBeforeItIsPutRight(t *testing.T) {
	run(t, seated, func(r *rig) {
		o := &odd{Node: r.a, do: func(a nodeapi.Act) (error, bool) {
			if a.Name == nodeapi.MachineLinks {
				r.do(r.a, "machine-remove", map[string]any{"component": "nv0"})
			}
			return nil, false
		}}
		r.join("a", o, 2)
		r.passes(2)
		r.events()
		r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 1})
		r.passes(3)
		r.want("told", r.told(), []string(nil))
		r.want("acts for the node", o.acts, 1)
		r.want("doubts", r.k.State().Doubts, []string(nil))
	})
}

// A fact that is changed after an act on nodes is not changed before it, though the lead became shorter.
func TestAFactAfterAnOperator(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.timing.setLead(time.Second)
		at := r.give(to("machine-button", press, "b"))["b"].At
		r.timing.setLead(0)
		w, err := r.k.Act(r.Context(), time.Time{}, cable(true))
		if err != nil || w.At.Before(at) {
			r.Errorf("the fact changed at %v, before the act at %v: %v", w.At, at, err)
		}
	})
}

// An act on nodes that waits goes by site time, is there again after a restore, and is told of where nobody is left to do it.
func TestOperateLater(t *testing.T) {
	o := to("machine-button", press, "a")
	later := func(r *rig, in time.Duration) {
		r.Helper()
		if _, _, err := r.k.Operate(r.Context(), r.timing.Now().Add(in), o); err != nil {
			r.Fatal(err)
		}
	}
	run(t, nil, func(r *rig) {
		r.setScale(100)
		later(r, 50*every)
		synctest.Wait()
		r.clk.Advance(every/2 - time.Nanosecond)
		synctest.Wait()
		r.want("before its instant", r.told(), []string(nil))
		r.clk.Advance(time.Nanosecond)
		synctest.Wait()
		r.want("at its instant", r.told(), []string{"operator a machine-button="})
	})
	run(t, nil, func(r *rig) {
		k := r.keeps()
		later(r, 10*every)
		saved := r.saves()
		r.k.Cancel(saved.Waiting[0].ID)
		r.k.Hold()
		r.k.Restore(saved, nil, r.log.Last(), nil)
		r.want("waiting after a restore", r.k.State().Waiting[0].Operator, &o)
		r.next(demo(), k.kept(), func(r *rig) {
			told := r.told()
			last := told[len(told)-1]
			if !strings.HasPrefix(last, "dropped  =") || !strings.Contains(last, `"act":"operator-machine-button"`) {
				r.Errorf("told %q", told)
			}
			r.want("doubts", slices.Contains(r.k.State().Doubts, "dropped"), true)
		})
	})
}

// Whether a BMC is out shows in the status and in nothing else, by the part that it is, also after a restore and a new run.
func TestABMCThatIsOut(t *testing.T) {
	for part, kind := range map[string]string{nodeapi.BMC: "", "nv0": "nv0"} {
		named := func(_ *rig, s *site.Site, a, b *fake.Config) {
			seated(nil, nil, a, b)
			tray := s.Kinds["tray"]
			tray.BMC = kind
			s.Kinds["tray"] = tray
		}
		run(t, named, func(r *rig) {
			body := `{"component":"` + part + `"}`
			is := func(when string, a bool) {
				r.Helper()
				r.passes(2)
				all := r.k.State().Enclosures
				if all["a"].BMCOut != a || all["b"].BMCOut || all["a"].State != Joined || all["a"].Differs != nil {
					r.Errorf("%s a is %+v and b is %+v", when, all["a"], all["b"])
				}
			}
			is("in", false)
			r.give(to("machine-remove", body, "a"))
			is("out", true)
			told := r.events()
			if slices.ContainsFunc(told, func(e string) bool { return strings.Contains(e, ".absent") }) ||
				!slices.Contains(told, "operator a machine-remove=") {
				r.Errorf("told %q", told)
			}
			shot, err := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
			if err != nil {
				r.Fatal(err)
			}
			held, err := r.a.Snapshot(r.Context())
			if err != nil {
				r.Fatal(err)
			}
			r.give(to("machine-reseat", body, "a"))
			is("back in", false)
			r.want("told of that", r.told(), []string{"operator a machine-reseat="})

			r.k.Hold()
			if err := r.a.Restore(r.Context(), held); err != nil {
				r.Fatal(err)
			}
			r.restore(shot.Saved)
			is("restored", true)
			r.a.DropChanges()
			is("read whole", true)
			r.a.Restart()
			is("in the next run", false)
		})
	}
}

// A kind that goes by whether its BMC is out has the events of that, as of any other key that it names.
func TestABMCThatTheSiteGoesBy(t *testing.T) {
	key := absentKey(nodeapi.BMC)
	run(t, func(_ *rig, s *site.Site, a, b *fake.Config) {
		seated(nil, nil, a, b)
		tray := s.Kinds["tray"]
		tray.Load = key
		s.Kinds["tray"] = tray
	}, func(r *rig) {
		r.give(to("machine-remove", `{"component":"bmc"}`, "a"))
		r.passes(2)
		if told := r.events(); !slices.Contains(told, "change a "+key+"=") {
			r.Errorf("told %q", told)
		}
	})
}
