// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"encoding/json"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/api/gqlcall"
	"github.com/sineferro/libhootl/api/gqlguard"
	"github.com/sineferro/libhootl/api/operator"
	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

const forReaders = "x-read-only-token" // in the document, whether a call is for a token that may only read

const tytoReference = "https://github.com/sineferro/tyto/blob/main/docs/reference/operator-api.json"

const aboutAPI = "The operator API of a site that [parliament runs](../guides/operator.md). Every instant is site time, in " +
	"RFC 3339 and UTC, but for what a BMC's clock shows. A length of time is a text such as `20ms`, `30s` or " +
	"`1m30s`. A member of a body that is null counts as left out. An answer may have members that this document does " +
	"not, and a later release may give words beside those that it lists, as a `reason` or the `kind` of a change. A client " +
	"has to take both.\n\n" +
	"A token may be one that [may only read](../guides/operator.md#tokens-that-may-only-read). It is for the calls that have " +
	"`" + forReaders + "` true, and for the act `graphql` of `operator/{id}`. Any other is answered with 403 `read-only` " +
	"before its body is read. No answer to it has what may be a secret.\n\n" +
	"A refusal has a `reason`, in fixed words. Beside those of each call, a path that the API does not have is answered with " +
	"404 `no-route`, and a method that a path does not take with 405 `no-method`, where `Allow` has those that it does. " +
	"A fault of parliament itself is 500 `internal-error`, and `broken-answer` where the call was done and its answer " +
	"cannot be written."

// object is one of JSON, whose members are written in the order of their names.
type object = map[string]any

// reference is the OpenAPI document of the API.
func reference() object { return new(server).api().Document().(object) }

func (s *server) api() *operator.API {
	a := operator.New(operator.Config{
		Info: huma.Info{Title: "parliament operator API", Version: "v0", Description: aboutAPI},
		Token: "The token of the file that `serve` names as `tokenFile`, or one of `--read-token-file` for the calls whose " +
			"`" + forReaders + "` is true.",
		Groups: groups, Calls: s.drivenCalls(s.calls()), ReadOnly: reasonTexts[operator.ReadOnly],
		Names: names, Words: words, Mend: mend(),
		Refusal: refusal{}, Refuse: s.refuse,
		Write: func(w io.Writer, v any) error { return json.NewEncoder(w).Encode(v) },
	})
	for _, question := range a.Document().(object)["paths"].(object)[gqlcall.Path].(object) {
		for _, response := range question.(object)["responses"].(object) {
			if content, is := response.(object)["content"].(object); is {
				content[gqlguard.ContentType] = content["application/json"]
			}
		}
	}
	return a
}

// names is the types of other packages whose own name says too little here.
var names = map[reflect.Type]string{
	reflect.TypeFor[facts.State]():                    "Facts",
	reflect.TypeFor[reconcile.Enclosure]():            "Node",
	reflect.TypeFor[refusal]():                        "Reason",
	reflect.TypeFor[eventlog.Changes[events.Event]](): "Changes",
	reflect.TypeFor[shown]():                          "ControllerClock",
	reflect.TypeFor[clocks]():                         "ControllerClocks",
	reflect.TypeFor[Trust]():                          "Validity",
	reflect.TypeFor[bmc]():                            "BMC",
	reflect.TypeFor[fabrics.Status]():                 "Network",
	reflect.TypeFor[plant.Status]():                   "Plant",
	reflect.TypeFor[updraft.Status]():                 "PlantStatus",
	reflect.TypeFor[layout]():                         "Site",
	reflect.TypeFor[placed]():                         "SiteEnclosure",
	reflect.TypeFor[fabric]():                         "SiteNetwork",
}

// words is the texts that a member can be, or those that it is a list of, by its type and its name.
var words = map[string][]string{
	"FaultAct.kind":        fabrics.Faults,
	"LoopAct.state":        {facts.LoopOK, facts.LoopLost, facts.LoopIsolated},
	"LoopState.state":      {facts.LoopOK, facts.LoopLost, facts.LoopIsolated},
	"LeakAct.size":         {facts.LeakNone, facts.LeakSmall, facts.LeakLarge},
	"EnclosureState.perst": {facts.PerstAsserted, facts.PerstReleased, facts.PerstUnknown},
	"Facts.leaks":          {facts.LeakSmall, facts.LeakLarge},
	"Cause.cause": {facts.CausePath, facts.CauseMoving, facts.CausePosition, facts.CauseAC, facts.CauseGone,
		facts.CauseUnread, facts.CausePower},
	"Event.kind": slices.Sorted(maps.Keys(events.Kinds)),
	"Node.state": {reconcile.Absent, reconcile.Joining, reconcile.Joined, reconcile.Lost,
		reconcile.TokenRefused, reconcile.Unknown},
	"Part.state":             {reconcile.Joining, reconcile.Joined, reconcile.Unknown},
	"Part.why":               beside.OfPart,
	"Network.kind":           {fabrics.Ethernet, fabrics.Infiniband, fabrics.NVLink},
	"Network.reason":         fabrics.Reasons,
	"Network.phase":          {fabrics.Down, fabrics.Starting, fabrics.Up, fabrics.Failed, fabrics.Unknown},
	"Fault.kind":             fabrics.Faults,
	"Period.verdict":         fabrics.Verdicts,
	"MAC.role":               {"host", "bmc"},
	"Port.joins":             {string(site.JoinsHosts), string(site.JoinsSwitches), string(site.JoinsAny)},
	"SiteNetwork.shape":      {string(site.FatTree), string(site.RailOnly), string(site.Dragonfly)},
	"Validity.why":           whys,
	"Status.why":             whys,
	"Doubted.doubts":         whys,
	"Snapshotted.doubts":     whys,
	"Status.whyBefore":       whys,
	"Enclosure.unknown":      {"bmcs", "ipmi", "login", "macs"},
	"ControllerClock.reason": {notJoined, absent, noAnswer, noClock, reconcile.NoReadToken, reconcile.ReadTokenRefused},
	"Reason.cause": {"address-in-use", "address-not-here", "not-permitted", "cannot-listen", "cannot-run", "exited",
		"not-ready", "no-record"},
}

// alone is the members that this program always sends, and that flightpath, which serves a part of the same API by itself, does
// not have.
var alone = []string{"Status.lead", "Event.within", "Facts.buses", "Facts.loops", "Facts.leaks", "Facts.enclosures",
	"BusState.drawn", "BusState.over", "FeedState.drawn", "FeedState.over", "Node.state"}

// mend is what the packages below do not say of their types, as they know no API.
func mend() map[string]func(*huma.Schema) {
	all := map[string]func(*huma.Schema){
		"LinkAct": oneChange,
		"Event": func(s *huma.Schema) {
			text := "What happened:\n"
			for _, kind := range slices.Sorted(maps.Keys(events.Kinds)) {
				text += "\n- `" + kind + "`: " + events.Kinds[kind]
			}
			s.Properties["kind"].Description = text
		},
	}
	for of, texts := range ofThePlant {
		all[of] = func(s *huma.Schema) {
			for name, text := range texts {
				s.Properties[name].Description = text
			}
		}
	}
	for _, at := range alone {
		of, name, _ := strings.Cut(at, ".")
		before := all[of]
		all[of] = func(s *huma.Schema) {
			if before != nil {
				before(s)
			}
			s.Properties[name].Description += " It is always there but in flightpath by itself, which has none."
			s.Required = slices.DeleteFunc(s.Required, func(is string) bool { return is == name })
		}
	}
	return all
}
