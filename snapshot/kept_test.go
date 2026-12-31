// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/files/wholefile"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

func aKept() reconcile.Kept {
	half := 0.5
	return reconcile.Kept{
		Facts: facts.Saved{Asked: map[string]int{"feed/whip": 1},
			Acts:  []facts.Act{cable(true), {Link: &facts.LinkAct{Link: "a/nv0", Loss: &half}}},
			Plugs: []facts.Plug{{Link: "a/nv0", In: "b/nv1", Moves: 1}}, Gone: map[string]facts.Reading{"s": {}, "t": nil}},
		Waiting: []reconcile.Waiting{{ID: 3, At: time.Date(2030, 1, 1, 0, 0, 0, 5, time.UTC), Act: bus(true)}},
		Runs:    map[string]string{"a": "seed", "away": "seed"}, NewRuns: []string{"a", "away"},
		Failed:  map[string][]string{"a": {"new-life"}, "away": {"new-life"}},
		Counted: map[string]map[string]uint64{"a": {"failures": 1}, "away": {"failures": 1}}, Doubts: []string{"late"},
		Before: []string{"missed"}, Half: true, Ended: true}
}

func TestKeptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	read := func(of Of) (*reconcile.Kept, error) {
		k, err := ReadKept(path)
		if k == nil {
			return nil, err
		}
		return k.For(of, demo())
	}
	if k, err := read(ours); k != nil || err != nil {
		t.Errorf("without a file it gives %v, %v", k, err)
	}
	first := aKept()
	first.Doubts = nil
	for _, want := range []reconcile.Kept{first, aKept()} {
		if err := WriteKept(path, Kept{Of: ours, Kept: want}); err != nil {
			t.Fatal(err)
		}
		if k, err := read(ours); err != nil || !reflect.DeepEqual(*k, want) {
			t.Errorf("it reads as %+v, %v\nwant %+v", k, err, want)
		}
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v, %v", fi, err)
	}
	if err := WriteKept(filepath.Join(path, "none"), Kept{Of: ours, Kept: first}); err == nil {
		t.Error("it is written where there is no directory")
	}

	other, renamed, accounts := ours, ours, ours
	other.Site, renamed.Name, accounts.Accounts = "z", "z", "z"
	plugged, waits, plain := aKept(), aKept(), aKept()
	plugged.Facts.Acts, plugged.Waiting = nil, nil
	waits.Facts.Acts, waits.Facts.Plugs = nil, nil
	plain.Facts.Acts, plain.Facts.Plugs, plain.Waiting = nil, nil, nil
	later := aKept()
	later.Facts.Acts = append(later.Facts.Acts, facts.Act{Loop: &facts.LoopAct{Loop: "cool", State: "frozen"}})
	acts := aKept()
	acts.Facts.Plugs, acts.Waiting = nil, nil
	for _, c := range []struct {
		name string
		kept reconcile.Kept
		of   Of
		err  error
	}{
		{"with acts, another file", acts, other, ErrKeptOther},
		{"with acts, another name", acts, renamed, ErrKeptOther},
		{"with a moved plug, another file", plugged, other, ErrKeptOther},
		{"with an act that waits, another file", waits, other, ErrKeptOther},
		{"with a state that is none", later, ours, ErrKeptVersion},
		{"other accounts", acts, accounts, nil},
		{"as it began, another file", plain, other, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := WriteKept(path, Kept{Of: ours, Kept: c.kept}); err != nil {
				t.Fatal(err)
			}
			k, err := read(c.of)
			if !errors.Is(err, c.err) {
				t.Fatalf("it gives %v, want %v", err, c.err)
			}
			if c.of == other && err == nil && (len(k.Facts.Gone)+len(k.Facts.Asked) > 0 || len(k.Runs) != 1 ||
				k.Runs["a"] != "seed" ||
				!slices.Equal(k.NewRuns, []string{"a"}) || len(k.Failed) != 1 || k.Failed["a"] == nil || len(k.Counted) != 1 ||
				k.Counted["a"] == nil ||
				!reflect.DeepEqual(k.Doubts, c.kept.Doubts)) {
				t.Errorf("of the other site it gives %+v", k)
			}
		})
	}
}

// What only followed from the plant keeps no changed site from going on, and goes on where the site still has it. A site without
// a plant has nothing that would ever undo it.
func TestWhatFollowedFromThePlant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	k := aKept()
	k.Facts.Plugs, k.Waiting, k.Facts.Outdated = nil, nil, []string{"a", "away"}
	dark := func(name string) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: name}, Plant: true} }
	lost := facts.Act{Loop: &facts.LoopAct{Loop: "cool", State: facts.LoopLost}, Plant: true}
	k.Facts.Acts = []facts.Act{dark("whip"), dark("gone"), lost}
	other := ours
	other.Site = "z"
	planted, plant := demo(), json.RawMessage(`{"a":1}`)
	planted.Plant = &site.Plant{}
	for _, c := range []struct {
		name string
		s    *site.Site
		want []facts.Act
	}{{"with a plant", planted, []facts.Act{dark("whip"), lost}}, {"without", demo(), nil}} {
		if err := WriteKept(path, Kept{Of: ours, Plant: plant, Kept: k}); err != nil {
			t.Fatal(err)
		}
		read, err := ReadKept(path)
		if err != nil || string(read.Plant) != string(plant) {
			t.Fatalf("it reads as %s, %v", read.Plant, err)
		}
		is, err := read.For(other, c.s)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := is.Facts.Acts; len(got) != len(c.want) || len(got) > 0 && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s it goes on with %+v", c.name, got)
		}
		if _, err := facts.New(c.s).Restore(is.Facts, nil); err != nil {
			t.Errorf("%s the site does not take it: %v", c.name, err)
		}
	}
	k.Facts.Acts = []facts.Act{lost}
	if err := WriteKept(path, Kept{Of: ours, Kept: k}); err != nil {
		t.Fatal(err)
	}
	read, err := ReadKept(path)
	if err != nil {
		t.Fatal(err)
	}
	read.Facts.Outdated = nil
	if is, err := read.For(ours, demo()); err != nil || len(is.Facts.Acts) > 0 {
		t.Errorf("the same site whose plant is gone goes on with %+v, %v", is, err)
	}
}

// No file that is not whole passes for one, nor for none.
func TestKeptFileDamaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kept")
	if err := WriteKept(path, Kept{Of: ours, Kept: aKept()}); err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	is := func(what string, b []byte, want error) {
		t.Helper()
		os.WriteFile(path, b, 0o600)
		if _, err := ReadKept(path); !errors.Is(err, want) {
			t.Errorf("%s it gives %v, want %v", what, err, want)
		}
	}
	for n := range whole {
		is(fmt.Sprintf("cut to %d bytes", n), whole[:n], ErrKept)
	}
	changed := []byte(string(whole))
	changed[len(changed)/2] ^= 1
	is("with a bit changed", changed, ErrKept)
	is("as a snapshot", []byte(strings.Replace(string(whole), "Kept", "Snapshot", 1)), ErrKept)

	for what, change := range map[string]func(*reconcile.Kept){
		"with a doubt that is none":         func(k *reconcile.Kept) { k.Doubts = []string{"why"} },
		"with a doubt before that was none": func(k *reconcile.Kept) { k.Before = []string{"why"} },
	} {
		k := aKept()
		change(&k)
		if err := WriteKept(path, Kept{Of: ours, Kept: k}); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadKept(path); !errors.Is(err, ErrKeptVersion) {
			t.Errorf("%s it gives %v, want %v", what, err, ErrKeptVersion)
		}
	}

	left := filepath.Join(filepath.Dir(path), wholefile.Temp(filepath.Base(path)))
	os.WriteFile(left, append(whole, whole...), 0o600)
	is("beside what a kill left", whole, nil)
	if err := WriteKept(path, Kept{Of: ours, Kept: aKept()}); err != nil {
		t.Errorf("over what a kill left it gives %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(whole) {
		t.Errorf("over what a kill left it wrote %q, %v", b, err)
	}
	if _, err := os.Stat(left); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("what a kill left is still there: %v", err)
	}
	os.Remove(path)
	os.Mkdir(path, 0o700)
	if k, err := ReadKept(path); k != nil || err == nil {
		t.Errorf("one that cannot be read gives %v, %v", k, err)
	}
}

const writes = "PARLIAMENT_TEST_WRITES"

// A writer that is killed at any moment leaves a whole file, no older than the last that it knew to be written.
func TestKeptOverKills(t *testing.T) {
	if os.Getenv(writes) != "" {
		k := aKept()
		for i := 0; ; i++ {
			k.Runs["a"] = strconv.Itoa(i)
			if err := WriteKept("kept", Kept{Of: ours, Kept: k}); err != nil {
				t.Fatal(err)
			}
			fmt.Println("at", i)
		}
	}
	path := filepath.Join(t.TempDir(), "kept")
	for round := range 40 {
		cmd := exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestKeptOverKills$")
		cmd.Env = append(os.Environ(), writes+"=1")
		cmd.Dir = filepath.Dir(path)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		last := -1
		for lines := bufio.NewScanner(out); lines.Scan(); {
			if n, _ := fmt.Sscanf(lines.Text(), "at %d", &last); n == 1 && last == round {
				cmd.Process.Kill() // somewhere in the writes after this one
			}
		}
		cmd.Wait()
		k, err := ReadKept(path)
		if err != nil {
			t.Fatalf("after a kill it gives %v", err)
		}
		if is, _ := strconv.Atoi(k.Runs["a"]); is < last || last < round {
			t.Errorf("after a kill it is of write %d, and %d was done", is, last)
		}
	}
}
