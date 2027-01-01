// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	updraft "github.com/sineferro/updraft/plant"
)

// frozen is the plant that Build makes of an example, and what 600 steps came to with no machine saying anything: the hash of
// each as JSON, which has every bit, and a few numbers that help to see what differs.
type frozen struct {
	Plant  string             `json:"plant"`
	State  string             `json:"state"`
	Output string             `json:"output"`
	Feeds  map[string]float64 `json:"feeds"` // W, by name
	Rooms  map[string]float64 `json:"rooms"` // C, by name
	Loops  map[string]float64 `json:"loops"` // C, by name
}

func hashOf(t *testing.T, of any) string {
	t.Helper()
	text, err := json.Marshal(of)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(text)
	return fmt.Sprintf("%x", sum[:8])
}

func freeze(t *testing.T, siteFile, plantFile string) frozen {
	t.Helper()
	s, from := example(t, siteFile, plantFile)
	p, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	f := frozen{Plant: hashOf(t, p.of), Feeds: map[string]float64{}, Rooms: map[string]float64{}, Loops: map[string]float64{}}
	m := p.model
	state := m.Start(startsAt)
	var out updraft.Output
	for range 600 {
		if state, out, err = m.Step(state, nil, state.Step); err != nil {
			t.Fatal(err)
		}
	}
	results := state
	results.Of = "" // a digest of how the plant is wired, which is no result
	f.State, f.Output = hashOf(t, results), hashOf(t, out)
	status, err := m.Status(state, out)
	if err != nil {
		t.Fatal(err)
	}
	for name, feed := range status.Feeds {
		if !strings.Contains(name, "/") { // outlets and banks would bury the rest
			f.Feeds[name] = feed.Watts
		}
	}
	for name, r := range status.Rooms {
		f.Rooms[name] = r.Temperature
	}
	for name, l := range status.Loops {
		f.Loops[name] = l.Return
	}
	return f
}

// The examples give the same bits as when they were frozen.
func TestFrozen(t *testing.T) {
	text, err := os.ReadFile("testdata/frozen.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]json.RawMessage
	if err := json.Unmarshal(text, &want); err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string][2]string{
		"hall":     {hallSite, hallPlant},
		"chillers": {"../examples/chillers/site.yaml", "../examples/chillers/plant.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(freeze(t, files[0], files[1]))
			if err != nil {
				t.Fatal(err)
			}
			var was frozen
			if err := json.Unmarshal(want[name], &was); err != nil {
				t.Fatal(err)
			}
			if is, err := json.Marshal(was); err != nil || string(is) != string(got) {
				t.Errorf("it is\n%s\nand was\n%s", got, is)
			}
		})
	}
}
