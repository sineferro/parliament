// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/operator"
	"github.com/sineferro/tyto/nodeapi/bodies"
)

const noReason = "refused" // by a node that gives none

// alarm is one that a machine tells of now, and by which of its keys.
type alarm struct {
	Enclosure string     `json:"enclosure" doc:"The enclosure whose machine tells it."`
	Name      string     `json:"name" doc:"The alarm, by which 'operator/alarms' has the whole of it."`
	Of        string     `json:"of" doc:"Whose it is: the 'platform', a 'sensor' for a limit, or an 'operator' who set it."`
	Health    *health    `json:"health,omitempty" doc:"What it does to the health of a part, not there for one that leaves it."`
	Part      string     `json:"part,omitempty" doc:"The part or the computer that the key is of."`
	Key       string     `json:"key" doc:"The key of the machine that it stands by."`
	Value     *string    `json:"value,omitempty" doc:"What that was as it came to stand."`
	Since     *time.Time `json:"since,omitempty" doc:"When it came to stand, by the node's clock."`
}

// health is a bodies.AlarmHealth of one part.
type health struct {
	Of string `json:"of" doc:"The part, which may be another than that of the key."`
	Is string `json:"is" doc:"What its health is at best while the alarm stands."`
}

type unread struct {
	Enclosure string `json:"enclosure" doc:"The enclosure."`
	Reason    string `json:"reason" doc:"Why its alarms [cannot be read](../guides/operator.md#the-alarms-of-the-machines)."`
}

type alarms struct {
	Alarms []alarm  `json:"alarms" doc:"Those that stand, by the enclosures, one for each key that it stands by."`
	Unread []unread `json:"unread" doc:"The enclosures whose alarms are not known."`
}

// alarms reads what every machine tells of now, all enclosures at once.
func (s *server) alarms(ctx context.Context) alarms {
	names := slices.Sorted(maps.Keys(s.Plan.Enclosures))
	stand, not := make([][]alarm, len(names)), make([]string, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() { stand[i], not[i] = s.alarmsOf(ctx, name) })
	}
	wg.Wait()
	is := alarms{append([]alarm{}, slices.Concat(stand...)...), []unread{}}
	for i, name := range names {
		if not[i] != "" {
			is.Unread = append(is.Unread, unread{name, not[i]})
		}
	}
	return is
}

func (s *server) alarmsOf(ctx context.Context, enclosure string) (stand []alarm, not string) {
	answer, how, err := s.Keeper.Read(ctx, enclosure, "alarms", "", !operator.MayDoEverything(ctx))
	if err != nil {
		return nil, noAnswer
	}
	if !how.Done {
		return nil, cmp.Or(how.Reason, noReason)
	}
	var list []bodies.Alarm
	if json.Unmarshal(answer, &list) != nil {
		return nil, noAnswer
	}
	for _, a := range list {
		for _, p := range a.Parts {
			if !p.Stands {
				continue
			}
			one := alarm{Enclosure: enclosure, Name: a.Name, Of: a.Of, Part: p.Owner, Key: p.Key, Value: p.Value, Since: p.Since}
			if a.Health != nil {
				one.Health = &health{cmp.Or(p.Worsens, a.Health.Of), a.Health.Is} // the second may be a pattern of many
			}
			stand = append(stand, one)
		}
	}
	return stand, ""
}
