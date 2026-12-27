// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/wholefile"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// Snapshot is the state of a site: what its nodes and its keeper held at one instant, and its networks.
type Snapshot struct {
	Of     Of              `json:"of"`
	Doubts []string        `json:"doubts"` // the events.Log's
	Site   reconcile.Saved `json:"site"`
	Nodes  map[string]Node `json:"nodes"` // by enclosure, but for those that had none

	Networks map[string]Network `json:"networks,omitempty"` // by name, those that run inside

	// Of the run that took it, and so not in the file: its instant, and the last event then, as a reconcile.Shot has them.
	At  time.Time `json:"-"`
	Seq uint64    `json:"-"`
}

// Of is what a site must have in common with that of a snapshot to become it. Site and Accounts are digests. The accounts are
// those that nodes were started with, so a site that starts none need not have them in common.
type Of struct {
	Site     string `json:"site"`
	Name     string `json:"name"` // the nodes' identities are drawn from it
	Accounts string `json:"accounts"`
}

// Node is a node: the digests of what it served from, and its own snapshot.
type Node struct {
	Roost    string            `json:"roost"`
	Captures map[string]string `json:"captures"`
	Snapshot json.RawMessage   `json:"snapshot"`
}

// OfSite is the Of of a site by its name, and by the file of its accounts, "" for none.
func OfSite(s *site.Site, name, accounts string) (Of, error) {
	// A member that says nothing is left out, so that a new one leaves the digests of the sites without it as they are.
	text, err := jsonv2.Marshal(asWritten(s), jsonv2.OmitZeroStructFields(true))
	if err != nil {
		return Of{}, err
	}
	// Go promises the same bytes to one build of a program only, and a later release has to come to the same digest.
	canonical := jsontext.Value(text)
	if err := canonical.Canonicalize(); err != nil {
		return Of{}, err
	}
	var logins []byte
	if accounts != "" {
		if logins, err = os.ReadFile(accounts); err != nil {
			return Of{}, err
		}
	}
	return Of{Site: digest(canonical), Name: name, Accounts: digest(logins)}, nil
}

// asWritten is a site without what a roost said of it, so that another roost does not make it another site, and without what the
// facts and the nodes do not go by: when it begins and how fast, and what its networks were meant to be.
func asWritten(s *site.Site) *site.Site {
	is := *s
	is.Start, is.Scale, is.Networks = time.Time{}, 0, nil
	is.Kinds, is.Links = maps.Clone(s.Kinds), slices.Clone(s.Links)
	for name, k := range is.Kinds {
		if k.Left.Feed {
			k.SetExternal(nil)
		}
		if k.Left.Widths {
			k.Ports = maps.Clone(k.Ports)
			for port := range k.Ports {
				k.Ports[port] = 0
			}
		}
		k.Left = site.Left{}
		is.Kinds[name] = k
	}
	for i := range is.Links {
		l := &is.Links[i]
		for _, end := range []*site.End{&l.A, &l.B} {
			if l.Width == 0 && s.Kinds[s.Enclosures[end.Enclosure].Kind].Left.Widths {
				end.Width = 0
			}
		}
		l.Width = 0 // both ends have it
	}
	return &is
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// format is a kind of file and its version. A file is a line, of the program, these two and the digest of the rest, and then what
// it holds as JSON. One is read over releases: docs/development.md says what may change under a version.
type format struct{ kind, version string }

var (
	snapshotFormat = format{"Snapshot", "1"}
	keptFormat     = format{"Kept", "1"}
)

const maxPerNode = 3 * nodeapi.MaxAnswer // a file has no more bytes for each enclosure, nor for the site beside them

func (f format) line() string { return "parliament " + f.kind + " " }

// Write makes a file of the snapshot that take gives, which its owner alone can read as it holds the nodes' secrets. It is there
// whole or not at all, and one that is there is not written over: the error is an fs.ErrExist. Nothing is taken where no file can
// be made.
func Write(path string, take func() (*Snapshot, error)) error {
	return wholefile.New(path, func(w io.Writer) error {
		s, err := take()
		if err != nil {
			return err
		}
		body, err := json.Marshal(s)
		if err != nil {
			return err
		}
		return snapshotFormat.seal(w, body)
	})
}

// seal writes a body after its line.
func (f format) seal(w io.Writer, body []byte) error {
	if _, err := fmt.Fprintf(w, "%s%s %s\n", f.line(), f.version, digest(body)); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

// Read gives the snapshot in a file, for a site. The error is an Error where the file or the site is not the one, and else is
// that of reading a file.
func Read(path string, of Of, s *site.Site) (*Snapshot, error) {
	// To open or to read what is no regular file may wait for somebody who never comes, and no context ends that.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, &Error{Reason: NotSnapshot}
	}
	b, err := io.ReadAll(io.LimitReader(f, most(s)+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > most(s) {
		return nil, &Error{Reason: NotSnapshot}
	}
	return parse(b, of, s)
}

// most is how many bytes the file of a site's snapshot may have.
func most(s *site.Site) int64 { return int64(len(s.Enclosures)+1) * maxPerNode }

func parse(b []byte, of Of, s *site.Site) (*Snapshot, error) {
	body, err := snapshotFormat.unseal(b)
	if err != nil {
		return nil, err
	}
	return decode(body, of, s)
}

func (f format) unseal(b []byte) ([]byte, error) {
	line, body, _ := bytes.Cut(b, []byte("\n"))
	rest, is := strings.CutPrefix(string(line), f.line())
	version, sum, _ := strings.Cut(rest, " ")
	switch {
	case !is || version == "":
		return nil, &Error{Reason: NotSnapshot}
	case version != f.version:
		return nil, &Error{Reason: OtherVersion}
	case sum != digest(body):
		return nil, &Error{Reason: NotSnapshot}
	}
	return body, nil
}

// opened reads what a file holds. It is whole, as its digest is right, so what is not known here is of a later release.
func opened(body []byte, v any) error {
	if err := jsonv2.Unmarshal(body, v, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false),
		jsonv2.RejectUnknownMembers(true)); err != nil {
		return &Error{Reason: OtherVersion}
	}
	return nil
}

func decode(body []byte, of Of, s *site.Site) (*Snapshot, error) {
	snap := new(Snapshot)
	if err := opened(body, snap); err != nil {
		return nil, err
	}
	switch {
	case snap.Of.Site != of.Site:
		return nil, &Error{Reason: OtherSite}
	case snap.Of.Name != of.Name:
		return nil, &Error{Reason: OtherName}
	case snap.Of.Accounts != of.Accounts && s.Starts():
		return nil, &Error{Reason: OtherAccounts}
	case !fits(s, snap.Site):
		return nil, &Error{Reason: OtherRoost}
	case !snap.sound(s): // as in opened
		return nil, &Error{Reason: OtherVersion}
	}
	return snap, nil
}

// fits says whether each plug that was moved, or waits to be, has a port as wide as its own. The widths that a site file has are
// in its digest, so only what another roost says of them can be the cause.
func fits(s *site.Site, saved reconcile.Saved) bool {
	width := func(port string) int {
		enclosure, component, _ := strings.Cut(port, "/")
		return s.Kinds[s.Enclosures[enclosure].Kind].Ports[component]
	}
	own := map[string]int{} // by link, that of the port that the site has its plug in
	for _, l := range s.Links {
		own[l.A.Enclosure+"/"+l.A.Component] = width(l.B.Enclosure + "/" + l.B.Component)
	}
	// What is of no link or no port is no matter of a width.
	other := func(link, port string) bool { return own[link] != 0 && width(port) != 0 && own[link] != width(port) }
	return !slices.ContainsFunc(saved.Facts.Plugs, func(p facts.Plug) bool { return other(p.Link, p.In) }) &&
		!slices.ContainsFunc(saved.Waiting, func(l reconcile.Left) bool {
			return l.Act.Link != nil && l.Act.Link.To != nil && other(l.Act.Link.Link, *l.Act.Link.To)
		})
}

// waits says whether an act could wait in a site.
func waits(m *facts.Model, s *site.Site, l reconcile.Left) bool {
	if l.Network != nil { // whether the site runs that one is for its networks to say
		return l.Act == facts.Act{} && l.Operator == nil && l.Network.Network != "" && l.Network.Kind != ""
	}
	if l.Operator == nil {
		_, err := m.Apply(l.Act)
		return err == nil
	}
	return l.Act == facts.Act{} && !slices.ContainsFunc(l.Operator.Enclosures, func(name string) bool {
		_, is := s.Enclosures[name]
		return !is
	})
}

func areDoubts(words []string) bool {
	return !slices.ContainsFunc(words, func(word string) bool { return !events.IsDoubt(word) })
}

// sound says whether a site could have been so.
func (snap *Snapshot) sound(s *site.Site) bool {
	m := facts.New(s)
	if _, err := m.Restore(snap.Site.Facts, nil); err != nil {
		return false
	}
	if !areDoubts(snap.Doubts) {
		return false
	}
	ids := map[int]bool{}
	for _, l := range snap.Site.Waiting {
		if !waits(m, s, l) || l.ID < 1 || l.In < 0 || ids[l.ID] {
			return false
		}
		ids[l.ID] = true
	}
	// Each enclosure has a node, or the last word of one.
	for name, n := range snap.Nodes {
		if _, ok := s.Enclosures[name]; !ok || !bytes.HasPrefix(n.Snapshot, []byte("{")) {
			return false
		}
	}
	return !slices.ContainsFunc(slices.Collect(maps.Keys(s.Enclosures)), func(name string) bool {
		_, node := snap.Nodes[name]
		_, gone := snap.Site.Facts.Gone[name]
		return node == gone
	})
}
