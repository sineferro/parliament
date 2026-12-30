// SPDX-License-Identifier: BSD-3-Clause

package events

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
)

func seqs(evs []Event) []uint64 {
	var out []uint64
	for _, e := range evs {
		out = append(out, e.Seq)
	}
	return out
}

func TestAfter(t *testing.T) {
	l := New(4)
	for range 5 {
		l.Append(Event{Seq: 99}, Event{Seq: 99})
	}
	for _, c := range []struct {
		name  string
		seq   uint64
		limit int
		want  []uint64
		next  uint64
		whole bool
	}{
		{"from the start, after a drop", 0, 9, []uint64{7, 8, 9, 10}, 10, false},
		{"one short of what is kept", 5, 9, []uint64{7, 8, 9, 10}, 10, false},
		{"the edge of what is kept", 6, 9, []uint64{7, 8, 9, 10}, 10, true},
		{"a page", 7, 2, []uint64{8, 9}, 9, true},
		{"a page across a drop", 2, 1, []uint64{7}, 7, false},
		{"the last page", 9, 2, []uint64{10}, 10, true},
		{"the last number", 10, 9, nil, 10, true},
		{"past the last", 11, 9, nil, 10, false},
		{"no room", 8, 0, nil, 8, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			is := l.After(c.seq, c.limit)
			got, next, whole := is.Events, is.Next, is.Whole
			if !slices.Equal(seqs(got), c.want) || next != c.next || whole != c.whole {
				t.Errorf("After(%d, %d) = %v, %d, %v; want %v, %d, %v",
					c.seq, c.limit, seqs(got), next, whole, c.want, c.next, c.whole)
			}
		})
	}
}

func TestCopies(t *testing.T) {
	l := New(4)
	in := []Event{{Seq: 99, Kind: Fact}}
	l.Append(in...)
	if in[0].Seq != 99 {
		t.Errorf("Append wrote Seq %d into the caller's event", in[0].Seq)
	}
	got := l.After(0, 1).Events
	if len(got) != 1 {
		t.Fatalf("After(0, 1) gave %d events", len(got))
	}
	got[0].Kind = Lost
	if again := l.After(0, 1).Events; again[0].Kind != Fact {
		t.Errorf("the list holds %q after a reader changed what it was given", again[0].Kind)
	}
}

func TestConcurrent(t *testing.T) {
	const writers, calls, size = 8, 50, 3
	const total = writers * calls * size
	l := New(total)
	var wg sync.WaitGroup
	defer wg.Wait()
	for w := range writers {
		wg.Go(func() {
			for c := range calls {
				var batch []Event
				for i := range size {
					batch = append(batch, Event{Key: strconv.Itoa(w*calls + c), Value: strconv.Itoa(i)})
				}
				l.Append(batch...)
			}
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute) // only so that a lost wake-up fails
	defer cancel()
	var all []Event
	for seq := uint64(0); len(all) < total; {
		is := l.Follow(ctx, seq, 7)
		if ctx.Err() != nil {
			t.Fatalf("nothing came after %d", seq)
		}
		page, next, whole := is.Events, is.Next, is.Whole
		if !whole {
			t.Fatalf("After(%d) is not whole with nothing dropped", seq)
		}
		all, seq = append(all, page...), next
	}
	calledBy := map[string]bool{}
	for i, e := range all {
		if e.Seq != uint64(i+1) {
			t.Fatalf("event %d has Seq %d", i, e.Seq)
		}
		if e.Value != strconv.Itoa(i%size) || e.Key != all[i-i%size].Key {
			t.Fatalf("event %d is number %s of call %s: the call's events are apart", i, e.Value, e.Key)
		}
		calledBy[e.Key] = true
	}
	if len(calledBy) != writers*calls {
		t.Errorf("read %d calls, want %d", len(calledBy), writers*calls)
	}
}

func TestFollow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New(4)
		l.Append(Event{})
		done := make(chan []uint64, 2)
		for range cap(done) {
			go func() { done <- seqs(l.Follow(t.Context(), 1, 9).Events) }()
		}
		asleep := func(after string) {
			t.Helper()
			synctest.Wait()
			if len(done) > 0 {
				t.Fatalf("Follow(1) returned %v after %s", <-done, after)
			}
		}
		asleep("nothing")
		l.Append()
		asleep("an empty append")
		l.Append(Event{})
		synctest.Wait()
		if len(done) != cap(done) {
			t.Fatalf("%d of %d waiters returned when event 2 was appended", len(done), cap(done))
		}
		for range cap(done) {
			if got := <-done; !slices.Equal(got, []uint64{2}) {
				t.Errorf("Follow(1) = %v with event 2 there", got)
			}
		}
	})
}

func TestFollowEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New(4)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan int, 1)
		go func() { done <- len(l.Follow(ctx, 0, 9).Events) }()
		synctest.Wait()
		if len(done) > 0 {
			t.Fatal("it did not wait")
		}
		cancel()
		if n := <-done; n != 0 {
			t.Errorf("it gives %d events, and there are none", n)
		}
	})
}

func TestJSON(t *testing.T) {
	at := time.Date(2026, 11, 21, 12, 0, 1, 500_000_000, time.UTC)
	for _, c := range []struct {
		name string
		in   Event
		want string
	}{
		{"every member", Event{
			Seq: 7, At: at, Within: duration.Of(2 * time.Millisecond), Kind: Change, Enclosure: "tray-1",
			Source: Source{Incarnation: 2, Life: 3, Seq: 41}, Key: "host.power", Value: "on",
			To: "sw-1/p1", Loss: 0.25, Delay: duration.Of(time.Second), Error: "it broke", ActID: 5,
		}, `{"seq":7,"at":"2026-11-21T12:00:01.5Z","within":"2ms","kind":"change","enclosure":"tray-1",` +
			`"source":{"incarnation":2,"life":3,"seq":41},"key":"host.power","value":"on",` +
			`"to":"sw-1/p1","loss":0.25,"delay":"1s","error":"it broke","actId":5}`},
		{"the site's own", Event{Seq: 8, At: at, Kind: Fact, Key: "feed/whip-1", Value: "off"},
			`{"seq":8,"at":"2026-11-21T12:00:01.5Z","within":"0s","kind":"fact","key":"feed/whip-1","value":"off"}`},
		{"no key or value", Event{Seq: 9, At: at, Kind: Lost, Enclosure: "tray-1", Source: Source{Incarnation: 1}},
			`{"seq":9,"at":"2026-11-21T12:00:01.5Z","within":"0s","kind":"lost","enclosure":"tray-1",` +
				`"source":{"incarnation":1,"life":0,"seq":0}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := json.Marshal(c.in)
			if err != nil || string(got) != c.want {
				t.Errorf("Marshal = %s, %v\nwant      %s", got, err, c.want)
			}
			var back Event
			if err := json.Unmarshal(got, &back); err != nil || back != c.in {
				t.Errorf("read again it is %+v, %v", back, err)
			}
		})
	}
}

// An instant is known no better than to the millisecond, and is never told as better known than it is.
func TestWithinIsRoundedUp(t *testing.T) {
	l := New(1)
	l.Append(Event{Within: duration.Of(1500 * time.Microsecond)})
	if evs := l.After(0, 1).Events; evs[0].Within != duration.Of(2*time.Millisecond) {
		t.Errorf("within %v", evs[0].Within)
	}
}

// A run that nobody asked about for long is no better for what the log dropped, and a restore hides nothing.
func TestDoubts(t *testing.T) {
	l := New(1)
	is := func(what string, now, before []string) {
		t.Helper()
		if n, b := l.Doubts(); !slices.Equal(n, now) || !slices.Equal(b, before) {
			t.Errorf("%s: %q and before %q, want %q and %q", what, n, b, now, before)
		}
	}
	l.Append(Event{Kind: Gap}, Event{Kind: Reasserted})
	is("what is put right", nil, nil)
	l.Append(Event{Kind: Missed}, Event{Kind: Late}, Event{Kind: Fact})
	is("two", []string{"late", "missed"}, nil)
	l.Restore(time.Time{}, []string{"foreign-scale", "refused"}, l.Last())
	is("a restore", []string{"foreign-scale", "refused"}, []string{"late", "missed"})
	if evs := l.After(0, 1).Events; evs[0].Kind != Restored || evs[0].Value != "foreign-scale refused" {
		t.Errorf("it is told as %+v", evs[0])
	}
	begun := l.Last()
	l.Append(Event{Kind: Late}, Event{Kind: Gap})
	l.Restore(time.Time{}, nil, begun)
	is("a restore of a good one in which one was late", []string{"late"}, []string{"foreign-scale", "late", "missed", "refused"})
	for word, want := range map[string]bool{"late": true, "": false, Restored: false} {
		if IsDoubt(word) != want {
			t.Errorf("IsDoubt(%q) is not %v", word, want)
		}
	}
}

// Whoever accepts a site ends the doubts of what it is that were known by then, no later one, and none of how the run went.
func TestAccept(t *testing.T) {
	l := New(9)
	raised := 0
	l.OnDoubt(func() { raised++ })
	l.Resume(time.Time{}, []string{"dropped", "late", "cut-short"}, []string{"refused"})
	l.Append(Event{Kind: Fact})
	since := l.Append(Event{Kind: Missed})
	l.Append(Event{Kind: NewRun})
	for range 2 { // the second has nothing to end
		l.Accept(time.Time{}, since)
	}
	now, before := l.Doubts()
	if !slices.Equal(now, []string{"missed", "new-run"}) || raised != 2 ||
		!slices.Equal(before, []string{"cut-short", "dropped", "late", "refused"}) {
		t.Errorf("the doubts are %q, those before %q, and it was told of %d", now, before, raised)
	}
	evs := l.After(0, 9).Events
	if len(evs) != 5 || evs[0].Kind != Resumed || evs[0].Value != "dropped cut-short" || evs[4].Kind != Accepted ||
		evs[4].Value != "cut-short dropped" {
		t.Errorf("the events are %+v", evs)
	}
}
