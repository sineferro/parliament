// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/bodies"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/reconcile"
)

// alarmed is a node whose read of its alarms gives them.
type alarmed struct {
	*fake.Node
	readers *atomic.Int32 // the reads for one who may only read
}

func (n alarmed) Read(ctx context.Context, id, query string) (json.RawMessage, error) {
	if id != "alarms" {
		return n.Node.Read(ctx, id, query)
	}
	if _, err := n.Node.Read(ctx, "status", ""); err != nil { // what Refuse has it refuse with
		return nil, err
	}
	all, err := n.Alarms(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(all)
}

func (n alarmed) ReadAsReader(ctx context.Context, id, query string) (json.RawMessage, error) {
	n.readers.Add(1)
	return n.Read(ctx, id, query)
}

func newAlarmed(t *testing.T) (*rig, *atomic.Int32) {
	t.Helper()
	readers := new(atomic.Int32)
	r := newRig(t, withReaders(readerToken), func(r *rig) {
		r.nodes["a"] = fake.New(r.siteClock, fake.Config{Feed: "feed-a", Links: ports,
			Alarms: []bodies.SetAlarm{{Name: "hot", AlarmRule: bodies.AlarmRule{
				When:   bodies.AlarmCause{Past: "gpu1.temp0.upper-critical"},
				Health: &bodies.AlarmHealth{Of: "board", Is: "critical"}}},
				{Name: "each", AlarmRule: bodies.AlarmRule{
					When:   bodies.AlarmCause{Past: "gpu{i}.temp0.upper-critical"},
					Health: &bodies.AlarmHealth{Of: "gpu{i}", Is: "warning"}}}},
			Limits: map[string]bodies.AlarmLimit{"gpu1.temp0.upper-critical": {}}})
	})
	for _, name := range []string{"a", "b"} {
		r.cfg.Keeper.Leave(name)
		if err := r.cfg.Keeper.Join(r.ctx, reconcile.Newcomer{Enclosure: name, API: alarmed{r.nodes[name], readers},
			Incarnation: 2}); err != nil {
			t.Fatal(err)
		}
	}
	return r, readers
}

// The site shows the alarms that stand at each machine, and those that an operator set and cleared through it.
func TestAlarms(t *testing.T) {
	t.Parallel()
	r, readers := newAlarmed(t)
	const path = "/v0/alarms"
	if got := r.get(path); !reflect.DeepEqual(got, jsonOf(t, `{"alarms": [], "unread": []}`)) {
		t.Fatalf("at first they are %v", got)
	}
	r.nodes["a"].Set("l:gpu1.temp0.upper-critical", nodeapi.Value{Text: "95"})
	for _, name := range []string{"hot", "each"} {
		r.nodes["a"].Set(statekey.Alarm(name, "l:gpu1.temp0.upper-critical").String(), nodeapi.Value{Text: "95"})
	}
	names := func(token string) string {
		t.Helper()
		status, text := r.as(token, "GET", path, "")
		var is alarms
		if err := json.Unmarshal([]byte(text), &is); err != nil || status != 200 {
			t.Fatalf("it answered %d %s, %v", status, text, err)
		}
		var all []string
		for _, a := range is.Alarms {
			one := strings.Join([]string{a.Enclosure, a.Name, a.Of, a.Key}, " ")
			if a.Health != nil {
				one += " has " + a.Health.Of + " " + a.Health.Is
			}
			all = append(all, one)
		}
		for _, u := range is.Unread {
			all = append(all, u.Enclosure+" "+u.Reason)
		}
		return strings.Join(all, ", ")
	}
	// The health may be of another part than the key is of, and a limit alone leaves it. One alarm for many parts names the one.
	const limit = "a gpu1.temp0.upper-critical sensor l:gpu1.temp0.upper-critical"
	const hot = "a hot platform l:gpu1.temp0.upper-critical has board critical"
	const each = "a each platform l:gpu1.temp0.upper-critical has gpu1 warning"
	if got := names(testToken); got != each+", "+limit+", "+hot || readers.Load() != 0 {
		t.Errorf("with a limit passed they are %q, with %d reads for a reader", got, readers.Load())
	}
	if got := names(readerToken); !strings.Contains(got, limit) || readers.Load() != 2 {
		t.Errorf("a reader sees %q, by %d reads for a reader", got, readers.Load())
	}

	do := func(act, body string) {
		t.Helper()
		status, text := r.as(testToken, "POST", "/v0/operator/"+act, `{"enclosures": ["b"], "body": `+body+`}`)
		if status != 200 || !strings.Contains(text, `"done":true`) {
			t.Fatalf("%s answered %d %s", act, status, text)
		}
	}
	has := func() bool {
		all, err := r.nodes["b"].Alarms(r.ctx)
		return err == nil && len(all) == 1 && all[0].Name == "mine"
	}
	do("alarms-set", `{"name": "mine", "when": {"past": "gpu1.temp0.upper-critical"},
		"health": {"of": "gpu1", "is": "warning"}}`)
	if !has() {
		t.Error("the alarm that was set is not at the node")
	}
	do("alarms-clear", `{"name": "mine"}`)
	if has() {
		t.Error("the alarm that was cleared is at the node")
	}

	r.nodes["a"].Refuse(nodeapi.ErrNoReadToken)
	r.cfg.Keeper.Leave("b")
	if got := names(readerToken); got != "a no-read-token, b not-joined" {
		t.Errorf("with one that takes no reader and one gone it is %q", got)
	}
}
