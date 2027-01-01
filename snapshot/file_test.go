// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/roost/format/layoutfile"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

var ours = Of{Site: "x", Name: "demo", Accounts: "y"}

// sample has something in every member. The shelf t was never read, and s said nothing.
func sample() *Snapshot {
	n := Node{Roost: "r", Captures: map[string]string{"c": "x"}, Snapshot: json.RawMessage(`{"of":[1,"\u003ca\u003e"]}`)}
	half := 0.5
	return &Snapshot{Of: ours, Doubts: []string{"late"}, Nodes: map[string]Node{"a": n, "b": n},
		Site: reconcile.Saved{
			Facts: facts.Saved{Acts: []facts.Act{cable(true), {Link: &facts.LinkAct{Link: "a/nv0", Loss: &half}}},
				Plugs: []facts.Plug{{Link: "a/nv0", In: "b/nv1", Moves: 1}}, Gone: map[string]facts.Reading{"s": {}, "t": nil}},
			Waiting: []reconcile.Left{{ID: 3, In: duration.Of(1500 * time.Millisecond), Act: bus(true)},
				{ID: 4, In: duration.Of(2), Act: facts.Act{Plugged: &facts.PluggedAct{Links: []string{"a/nv0"}}}},
				{ID: 5, In: duration.Of(2), Operator: &reconcile.Operator{Enclosures: []string{"a"}, Act: "x",
					Body: []byte(`{"y":1}`)}}},
			Refused: map[string][]string{"a": {"k"}}}}
}

func giving(s *Snapshot) func() (*Snapshot, error) {
	return func() (*Snapshot, error) { return s, nil }
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s")
	if err := Write(path, giving(sample())); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path, ours, demo())
	if err != nil || !reflect.DeepEqual(got, sample()) {
		t.Errorf("it reads as %+v, %v", got, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v, %v", fi.Mode(), err)
	}
	nowhere := filepath.Join(dir, "none", "s")
	for what, at := range map[string]string{"over one that is there": path, "where there is no directory": nowhere} {
		if err := Write(at, func() (*Snapshot, error) {
			t.Errorf("%s: a snapshot is taken for nothing", what)
			return nil, errors.New("taken")
		}); errors.Is(err, fs.ErrExist) != (at == path) || err == nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Another program may make it while the snapshot is taken.
	late, other := filepath.Join(t.TempDir(), "s"), sample()
	other.Of.Name = "other"
	err = Write(late, func() (*Snapshot, error) { return other, Write(late, giving(sample())) })
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("over one that came meanwhile: %v", err)
	}
	if first, err := Read(late, ours, demo()); err != nil {
		t.Errorf("the one that came is %+v, %v", first, err)
	}
	if again, err := Read(path, ours, demo()); err != nil || again.Of != ours {
		t.Errorf("the one that was there is %+v, %v", again, err)
	}
	if all, _ := os.ReadDir(dir); len(all) != 1 {
		t.Errorf("it leaves %v", all)
	}
	if _, err := Read(filepath.Join(dir, "none"), ours, demo()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("one that is not there: %v", err)
	}
	if err := os.Truncate(path, most(demo())+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, ours, demo()); !reflect.DeepEqual(err, &Error{Reason: NotSnapshot}) {
		t.Errorf("one that is too large: %v", err)
	}
}

// A file that is told of as not made is not there, as where the directory cannot be read to have its name outlast the computer.
func TestWriteInADirectoryThatCannotBeRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "file")
	err := Write(path, func() (*Snapshot, error) { return &Snapshot{}, nil })
	if _, is := os.Stat(path); err == nil || !os.IsNotExist(is) {
		t.Errorf("it gives %v, and the file is there: %v", err, is)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("there are %v, %v", left, err)
	}
}

// Nothing in a file is null where a reader expects a list.
func TestDoubtsAreAList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if b, _ := json.Marshal(start(t).taken()); !strings.Contains(string(b), `"doubts":[]`) {
			t.Errorf("the snapshot is %s", b)
		}
	})
}

func written(t testing.TB, s *Snapshot) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s")
	if err := Write(path, giving(s)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A file whose digest is right is as a parliament wrote it, so what is not known in it is of another version.
func TestWrongFile(t *testing.T) {
	whole := written(t, sample())
	_, body, _ := strings.Cut(whole, "\n")
	sealed := func(body string) string { return "parliament Snapshot 1 " + digest([]byte(body)) + "\n" + body }
	of := func(change func(*Snapshot)) string {
		s := sample()
		change(s)
		return written(t, s)
	}
	wait := func(change func(*reconcile.Left)) string {
		return of(func(s *Snapshot) { change(&s.Site.Waiting[0]) })
	}
	for name, c := range map[string]struct{ text, reason string }{
		"empty":                  {"", NotSnapshot},
		"something else":         {"{}\n", NotSnapshot},
		"another version":        {strings.Replace(whole, "Snapshot 1", "Snapshot 2", 1), OtherVersion},
		"cut":                    {whole[:len(whole)-1], NotSnapshot},
		"the first line alone":   {strings.SplitN(whole, "\n", 2)[0], NotSnapshot},
		"one letter changed":     {strings.Replace(whole, "late", "latf", 1), NotSnapshot},
		"another site":           {of(func(s *Snapshot) { s.Of.Site = "z" }), OtherSite},
		"another name":           {of(func(s *Snapshot) { s.Of.Name = "z" }), OtherName},
		"other accounts":         {of(func(s *Snapshot) { s.Of.Accounts = "z" }), OtherAccounts},
		"another kind":           {strings.Replace(whole, "Snapshot", "Kept", 1), NotSnapshot},
		"a member of later":      {sealed(`{"or":1,` + body[1:]), OtherVersion},
		"no JSON":                {sealed("{"), OtherVersion},
		"a doubt that is none":   {of(func(s *Snapshot) { s.Doubts[0] = "why" }), OtherVersion},
		"a fact that is none":    {of(func(s *Snapshot) { s.Site.Facts.Acts[0].Path.Path = "z" }), OtherVersion},
		"a plug in no port":      {of(func(s *Snapshot) { s.Site.Facts.Plugs[0].In = "b/z" }), OtherVersion},
		"a plug that is not out": {of(func(s *Snapshot) { s.Site.Facts.Plugs[0].Moves = 0 }), OtherVersion},
		"an act that is none":    {wait(func(l *reconcile.Left) { l.Act = facts.Act{} }), OtherVersion},
		"an act on no enclosure": {wait(func(l *reconcile.Left) {
			l.Act, l.Operator = facts.Act{}, &reconcile.Operator{Enclosures: []string{"z"}, Act: "x", Body: []byte("{}")}
		}), OtherVersion},
		"an act on both": {wait(func(l *reconcile.Left) {
			l.Operator = &reconcile.Operator{Enclosures: []string{"a"}, Act: "x", Body: []byte("{}")}
		}), OtherVersion},
		"an act without an id":   {wait(func(l *reconcile.Left) { l.ID = 0 }), OtherVersion},
		"an act that is overdue": {wait(func(l *reconcile.Left) { l.In = duration.Of(-1) }), OtherVersion},
		"two acts of one id": {of(func(s *Snapshot) {
			s.Site.Waiting = append(s.Site.Waiting, s.Site.Waiting[0])
		}), OtherVersion},
		"a node of no enclosure":   {of(func(s *Snapshot) { s.Nodes["z"] = s.Nodes["a"] }), OtherVersion},
		"a node without a state":   {of(func(s *Snapshot) { s.Nodes["a"] = Node{Snapshot: []byte(`null`)} }), OtherVersion},
		"an enclosure left out":    {of(func(s *Snapshot) { delete(s.Nodes, "a") }), OtherVersion},
		"a node that is gone too":  {of(func(s *Snapshot) { s.Site.Facts.Gone["a"] = nil }), OtherVersion},
		"one gone that is unknown": {of(func(s *Snapshot) { s.Site.Facts.Gone["z"] = nil }), OtherVersion},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parse([]byte(c.text), ours, demo())
			if got != nil || !reflect.DeepEqual(err, &Error{Reason: c.reason}) {
				t.Errorf("it gives %+v, %v; want %s", got, err, c.reason)
			}
		})
	}
}

// The accounts say how nodes were started, so they are nothing to a site whose nodes all run already.
func TestAccountsOfAttachedNodes(t *testing.T) {
	for left, want := range map[int]error{0: nil, 1: &Error{Reason: OtherAccounts}} {
		s := demo()
		for name, e := range s.Enclosures {
			if left > 0 {
				left--
				continue
			}
			e.Attach = name
			s.Enclosures[name] = e
		}
		snap := sample()
		snap.Of.Accounts = "z"
		if _, err := parse([]byte(written(t, snap)), ours, s); !reflect.DeepEqual(err, want) {
			t.Errorf("it is %v, want %v", err, want)
		}
	}
}

// What is no regular file may never end, or never begin.
func TestReadWaitsForNobody(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, "/dev/zero", t.TempDir()} {
		no := new(Error)
		if _, err := Read(path, ours, demo()); !errors.As(err, &no) || no.Reason != NotSnapshot {
			t.Errorf("%s gives %v, want %s", path, err, NotSnapshot)
		}
	}
}

// Another roost does not make a site another, whatever the file leaves to it. What the file says itself does.
func TestARoostDoesNotMakeAnotherSite(t *testing.T) {
	const file = "testdata/saved/01/site.yaml"
	of := func(s *site.Site) string {
		of, err := OfSite(s, "n", "")
		if err != nil {
			t.Fatal(err)
		}
		return of.Site
	}
	one := of(savedSite(t, file, "ac", 18))
	if of(savedSite(t, file, "ac", 9)) != one || of(savedSite(t, file, "other", 18)) != one {
		t.Error("another roost makes it another site")
	}
	other := savedSite(t, file, "ac", 18)
	for name, k := range other.Kinds {
		k.BMC = "controller0"
		other.Kinds[name] = k
	}
	if of(other) != one {
		t.Error("a roost that names a machine's BMC makes it another site")
	}
	for name, k := range other.Kinds {
		if k.Left.Feed {
			k.SetExternal([]string{"feed-a", "feed-b"})
			other.Kinds[name] = k
		}
	}
	if of(other) != one {
		t.Error("a roost that gives a machine two feeds makes it another site")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{"ports: [nv0, nv1]", "ports: {nv0: 18, nv1: 18}"}, {"path: loom", "path: loom, width: 18"},
		{"width: 2", "width: 1"}, {"platform: tray #", "feed: ac\n    platform: tray #"},
	} {
		changed := filepath.Join(t.TempDir(), "site.yaml")
		os.WriteFile(changed, bytes.Replace(b, []byte(change[0]), []byte(change[1]), 1), 0o600)
		if of(savedSite(t, changed, "ac", 18)) == one {
			t.Errorf("with %q it is the same site", change[1])
		}
	}
}

// Another roost can take the place of a plug that was moved, where the site file does not say how wide its ports are.
func TestAPlugThatAnotherRoostDoesNotTake(t *testing.T) {
	is := demo()
	is.Kinds["tray"].Ports["nv1"] = 4
	to := "b/nv1"
	moved, waits, neither := sample(), sample(), sample()
	neither.Site.Facts.Plugs, neither.Site.Waiting = nil, nil
	waits.Site.Facts.Plugs = nil
	waits.Site.Waiting = []reconcile.Left{{ID: 1, Act: facts.Act{Link: &facts.LinkAct{Link: "a/nv0", To: &to}}}}
	for name, c := range map[string]struct {
		snap *Snapshot
		want error
		kept error
	}{"moved": {moved, &Error{Reason: OtherRoost}, ErrKeptRoost}, "to be moved": {waits, &Error{Reason: OtherRoost}, nil},
		"where it was": {neither, nil, nil}} {
		if _, err := parse([]byte(written(t, c.snap)), ours, is); !reflect.DeepEqual(err, c.want) {
			t.Errorf("%s: a snapshot gives %v, want %v", name, err, c.want)
		}
		if _, err := (&Kept{Of: ours, Kept: reconcile.Kept{Facts: c.snap.Site.Facts}}).For(ours, is); !errors.Is(err, c.kept) {
			t.Errorf("%s: what was kept gives %v, want %v", name, err, c.kept)
		}
	}
}

func TestOfSite(t *testing.T) {
	accounts := filepath.Join(t.TempDir(), "accounts")
	os.WriteFile(accounts, []byte("a"), 0o600)
	one, err := OfSite(demo(), "n", accounts)
	if again, _ := OfSite(demo(), "n", accounts); err != nil || one != again {
		t.Errorf("one site is %+v and %+v, %v", one, again, err)
	}
	s := demo()
	s.Links[0].A.Width++
	if other, _ := OfSite(s, "n", accounts); other.Site == one.Site || other.Name != "n" {
		t.Errorf("another site is %+v", other)
	}
	s = demo()
	s.Start, s.Scale = time.Unix(1, 0), 2
	s.Networks = map[string]site.Network{"fabric": {AcceptedBy: "somebody"}}
	if other, _ := OfSite(s, "n", accounts); other != one {
		t.Errorf("with what a run does not keep to, it is %+v, want %+v", other, one)
	}
	os.WriteFile(accounts, []byte("b"), 0o600)
	if other, _ := OfSite(demo(), "n", accounts); other.Accounts == one.Accounts || other.Site != one.Site {
		t.Errorf("with other accounts it is %+v", other)
	}
	if _, err := OfSite(demo(), "n", accounts+"x"); err == nil {
		t.Error("it reads accounts that are not there")
	}
}

// The digests are those of v0.1.0, whose files are still read: an empty map says nothing, and yet is not what is left out.
func TestAnEmptyMapKeepsItsDigest(t *testing.T) {
	for keys, want := range map[string]string{
		``:                        "49d134c3236b2f135b5d762a6a326dc20560a1d266bd47b48d668df7968f24ab",
		`, powered: , delivers: `: "49d134c3236b2f135b5d762a6a326dc20560a1d266bd47b48d668df7968f24ab",
		`, powered: {}`:           "ba6f0abdfc1cb363763c0766025f779dc3644bcd61ca0755a4211a9df728bb1b",
		`, delivers: {}`:          "004eec92c4638eea5aa69ca9f4f5ed74ed97b9dcecf23624a242c2e5a0b5a97c",
		`, powered: {a.power: "on"}, delivers: {}`: "d6995c9d7e2b6db9e332e4c13cb28cf5d6ce60e7d84262faeff9f6d9a60c0d7f",
	} {
		s, err := site.Read(strings.NewReader("apiVersion: parliament/v0\nkind: Site\nplaces: {r1: {kind: rack}}\n" +
			"kinds: {k: {platform: p" + keys + "}}\nenclosures: {e: {kind: k, at: r1}}\n"))
		if err != nil {
			t.Fatal(err)
		}
		if of, err := OfSite(s, "n", ""); err != nil || of.Site != want {
			t.Errorf("with %q it is the site %s, %v, want %s", keys, of.Site, err, want)
		}
	}
}

// What a roost says of slots and manifolds is no part of the digest, and what the file names is.
func TestALayoutDoesNotMakeAnotherSite(t *testing.T) {
	const file = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack, layout: a-rack}}
kinds: {k: {platform: p}}
feeds: {f: {at: r1/cdu}}
buses: {b: {at: r1/cdu, from: [t1]}}
loops: {l: {at: r1/cdu, serves: [r1/main]}}
enclosures: {"t{1..2}": {kind: k, at: "r1/tray-{1..2}"}, cdu: {kind: k, at: r1/cdu}, in: {kind: k, in: t1}}
`
	of := func(text string, up int, serves ...string) string {
		s, err := site.ReadWith(strings.NewReader(text), func(s *site.Site) error {
			s.Racks = map[string]*layoutfile.Rack{"r1": {Units: 24, Spots: []layoutfile.Spot{
				{Name: "cdu", Platform: "p", Unit: 1 + up}, {Name: "tray-1", Platform: "p", Unit: 5 + up},
				{Name: "tray-2", Platform: "p", Unit: 6 + up}},
				Manifolds: []layoutfile.Manifold{{Name: "main", FedBy: "cdu", Serves: serves}}}}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		was := s.Loops["l"]
		of, err := OfSite(s, "n", "")
		if err != nil {
			t.Fatal(err)
		}
		if is := s.Loops["l"]; !reflect.DeepEqual(is, was) || len(is.Serves) < len(serves) || is.At.Unit != 1+up {
			t.Errorf("the site itself is changed: %+v", is)
		}
		return of.Site
	}
	one := of(file, 0, "tray-1", "tray-2")
	if other := of(file, 3, "tray-1"); other != one {
		t.Error("another roost makes it another site")
	}
	for was, is := range map[string]string{`"r1/tray-{1..2}"`: `"r1/tray-{2,1}"`, "serves: [r1/main]": "serves: [in, r1/main]",
		"layout: a-rack": "layout: b-rack"} {
		if of(strings.Replace(file, was, is, 1), 0, "tray-1", "tray-2") == one {
			t.Errorf("with %s it is the same site", is)
		}
	}
}

// What it takes is a state that the site can be in, and writes back as the same.
func FuzzDecode(f *testing.F) {
	_, body, _ := strings.Cut(written(f, sample()), "\n")
	f.Add([]byte(body))
	for _, cut := range []string{`"id":3`, `"in":"1.5s"`, `"s":{}`, `"t":null`, `{"path":{"path":"cable","out":true}}`,
		`"in":"b/nv1"`, `"moves":1`, `{"plugged":{"links":["a/nv0"]}}`,
		`"n":"\"\u003c\u2028\u0001\n"`} {
		f.Add([]byte(strings.Replace(body, cut, "null", 1)))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		snap, err := decode(b, ours, demo())
		if no := new(Error); err != nil {
			if !errors.As(err, &no) {
				t.Errorf("it is refused with %v", err)
			}
			return
		}
		nodes := map[string]facts.Reading{}
		for name := range snap.Nodes {
			nodes[name] = facts.Reading{}
		}
		if _, err := facts.New(demo()).Restore(snap.Site.Facts, nodes); err != nil {
			t.Errorf("the site cannot be so: %v", err)
		}
		text, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		again, err := decode(text, ours, demo())
		if err != nil {
			t.Fatalf("it does not read what it wrote: %v", err)
		}
		if text2, _ := json.Marshal(again); string(text) != string(text2) {
			t.Errorf("it reads back as\n%s\nwas\n%s", text2, text)
		}
	})
}

// A part of another step is of another instant. A file from before there were steps has the networks as they were written then.
func TestThePartOfTheNetworks(t *testing.T) {
	snap := sample()
	snap.Step, snap.Fabric = 4, &Part{Step: 4, State: []byte("x")}
	read := func(snap any) (*Snapshot, error) {
		t.Helper()
		b, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		return decode(b, ours, demo())
	}
	if got, err := read(snap); err != nil || !reflect.DeepEqual(got.Fabric, snap.Fabric) {
		t.Errorf("it is %+v, %v", got, err)
	}
	snap.Fabric.Step = 3
	if _, err := read(snap); err == nil || err.(*Error).Reason != NotSnapshot {
		t.Errorf("a part of another step: %v", err)
	}
	snap.Step, snap.Fabric = 0, nil
	const networks = `{"lan":{"kind":"ethernet"}}`
	got, err := read(struct {
		*Snapshot
		Networks json.RawMessage `json:"networks"`
	}{snap, json.RawMessage(networks)})
	if err != nil || got.Fabric == nil || string(got.Fabric.State) != networks {
		t.Errorf("of before there were steps it is %+v, %v", got, err)
	}
}
