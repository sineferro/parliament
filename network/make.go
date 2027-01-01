// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"

	"github.com/sineferro/flightpath/topology/cabling"

	"github.com/sineferro/parliament/internal/plain"
	"github.com/sineferro/parliament/site"
)

// What cannot be made of what is asked. The error says what to change.
var (
	ErrMake = errors.New("no such site")
	ErrAsk  = cabling.ErrAsk // likewise of the network
)

// The most ports of a switch, and the most rails and ports of a host.
const (
	MaxRadix = cabling.MaxRadix
	MaxRails = cabling.MaxAdapters
	MaxPorts = MaxRails * site.MaxPlanes
)

// Ask is a network in a few parameters. Its Hosts are the site's trays.
type Ask = cabling.Ask

// ReadRatio reads a blocking factor as 2:1.
func ReadRatio(text string) (*big.Rat, bool) { return cabling.ReadRatio(text) }

// New is a site in a few parameters.
type New struct {
	Racks, Trays           int    // the trays are of each rack, or 0 for as many as the file of the network has hosts for
	Tray, Switch, Shelf    string // the platform of each, with its bundle after a slash. Without a shelf a feed powers a rack
	TrayPorts, SwitchPorts string // the names of their ports in order, as "card{1..4}"
	Technology             string
	Lanes                  int       // of a cable, 0 for what the platforms have, or where nobody says that 1 of Ethernet or 4
	Name                   string    // of the network, for that of Ask too
	Ask                    Ask       // the network, where there is no file of one
	From                   io.Reader // the file of a network that is there already, or nil
	Comment                string    // what the site's file says of itself first

	Platforms func(*site.Site) error // as for site.ReadWith. The file leaves to it what it knows. Without it the file says all
}

// defaultLanes is what most cables of a technology have.
func defaultLanes(technology string) int {
	if family, err := cabling.Family(technology); err == nil && family == cabling.Ethernet {
		return 1
	}
	return 4
}

// shelves is how many a rack has, each on a feed of its own, and any one is enough.
const shelves = 2

func cannot(format string, a ...any) error {
	return fmt.Errorf("network: %w: "+format, append([]any{ErrMake}, a...)...)
}

// Make writes the file of a site, which has every cable of its network itself.
func Make(n New) ([]byte, error) {
	d, err := n.design()
	if err != nil {
		return nil, err
	}
	trayPorts, err := portNames(n.TrayPorts, len(d.Adapters), "a tray's")
	if err != nil {
		return nil, err
	}
	radix := 0
	for _, s := range d.Switches {
		radix = max(radix, s.Ports)
	}
	switchPorts, err := portNames(n.SwitchPorts, radix, "a switch's")
	if err != nil {
		return nil, err
	}
	if d.Lanes == 0 && n.Platforms == nil {
		d.Lanes = defaultLanes(d.Technology)
	}
	w := maker{New: n, d: d, trayPorts: trayPorts, switchPorts: switchPorts, tray: map[string]string{}}
	w.write()
	// So that whatever is made can be served: names, sizes and technology are held to the rules of every site file.
	s, err := site.ReadWith(bytes.NewReader(w.out.Bytes()), n.Platforms)
	if err == nil {
		err = cmp.Or(Check(s), s.Fits())
	}
	if err != nil {
		return nil, cannot("it would be refused: %w", err)
	}
	for _, l := range s.Links {
		for _, e := range []site.End{l.A, l.B} {
			if d.Lanes > 0 && e.Width != d.Lanes {
				return nil, cannot("a cable of the network has %d lanes, and %s has %d", d.Lanes, text(e), e.Width)
			}
		}
	}
	return w.out.Bytes(), nil
}

func (n *New) design() (*cabling.Design, error) {
	if n.Racks < 1 || n.Trays < 0 || n.Trays == 0 && n.From == nil {
		return nil, cannot("%d racks with %d trays each", n.Racks, n.Trays)
	}
	if max(n.Racks, n.Trays) > site.MaxEnclosures {
		return nil, cannot("%d racks with %d trays each, which are more than %d", n.Racks, n.Trays, site.MaxEnclosures)
	}
	if n.From == nil {
		n.Ask.Hosts, n.Ask.Name = n.Racks*n.Trays, n.Name
		d, err := cabling.Make(n.Ask)
		if err != nil {
			return nil, fmt.Errorf("network: %w", err)
		}
		d.Technology, d.Lanes = n.Technology, n.Lanes
		return d, nil
	}
	d, err := cabling.Read(n.From)
	if err != nil {
		return nil, err
	}
	if hosts := len(d.Hosts); hosts == 0 || hosts%n.Racks != 0 || n.Trays > 0 && n.Trays*n.Racks != hosts {
		trays := "as many"
		if n.Trays > 0 {
			trays = fmt.Sprint(n.Trays)
		}
		return nil, cannot("the network has %d hosts, which are not %d racks with %s trays each", hosts, n.Racks, trays)
	}
	n.Trays = len(d.Hosts) / n.Racks
	return d, nil
}

// TrayPortNames are the names that TrayPorts stands for.
func (n *New) TrayPortNames() ([]string, error) { return expand(n.TrayPorts, "a tray's") }

func expand(text, whose string) ([]string, error) {
	if !strings.ContainsAny(text, "{}") {
		return []string{text}, nil
	}
	all, err := site.Expand(text, site.MaxLinks)
	if err != nil {
		return nil, cannot("%s ports: %w", whose, err)
	}
	return all, nil
}

// portNames has so many of the names that a text with a range stands for.
func portNames(text string, want int, whose string) ([]string, error) {
	all, err := expand(text, whose)
	if err != nil {
		return nil, err
	}
	if len(all) < want {
		return nil, cannot("%s ports are %d by %q, and the network needs %d", whose, len(all), text, want)
	}
	return all[:want], nil
}

// maker writes a site.
type maker struct {
	New
	d                      *cabling.Design
	trayPorts, switchPorts []string
	tray                   map[string]string // the enclosure of each host
	out                    bytes.Buffer
}

func (w *maker) line(format string, a ...any) { fmt.Fprintf(&w.out, format+"\n", a...) }

func (w *maker) write() {
	for line := range strings.SplitSeq(w.Comment, "\n") {
		w.line("%s", strings.TrimSpace("# "+line))
	}
	w.line("apiVersion: parliament/v0\nkind: Site\nnetworks:\n  %s: {%s}", plain.YAML(w.Name), w.network())
	w.line("places:\n  hall: {kind: hall}")
	w.line("kinds:")
	w.kind("tray", w.Tray, w.trayPorts, w.hostPorts())
	kinds := w.switches()
	if w.Shelf != "" {
		w.kind("shelf", w.Shelf, nil, nil)
	}
	w.line("feeds:\n  hall-feed: {at: hall}")
	w.racks()
	w.enclosures(kinds)
	w.line("links:")
	var rows [][]string
	for _, c := range w.d.Cables {
		rows = append(rows, []string{w.end(c.A), w.end(c.B)})
	}
	for _, r := range cabling.Rows(rows) {
		w.line("  - {a: %q, b: %q}", r[0], r[1])
	}
}

func (w *maker) network() string {
	out := "technology: " + plain.YAML(w.d.Technology)
	add := func(is bool, key, value string) {
		if is {
			out += ", " + key + ": " + value
		}
	}
	quoted := func(r *big.Rat) string {
		if r == nil {
			return ""
		}
		return fmt.Sprintf("%q", cabling.Ratio(r))
	}
	part := func(r *big.Rat) string {
		if r == nil {
			return ""
		}
		return fmt.Sprintf("%q", r.RatString())
	}
	t := w.d.Tolerance
	add(w.d.Shape != "", "shape", w.d.Shape)
	add(w.d.Blocking != nil, "blocking", quoted(w.d.Blocking))
	add(w.d.Throughput != nil, "throughput", part(w.d.Throughput))
	add(w.d.Rails > 0, "rails", fmt.Sprint(w.d.Rails))
	all := strings.Join(slices.DeleteFunc([]string{"blocking: " + quoted(t.Blocking), "throughput: " + part(t.Throughput),
		fmt.Sprint("cables: ", t.Cables)}, func(s string) bool { return strings.HasSuffix(s, ": ") || s == "cables: 0" }), ", ")
	add(all != "", "tolerance", "{"+all+"}")
	add(w.d.AcceptedBy != "", "deviationAcceptedBy", fmt.Sprintf("%q", w.d.AcceptedBy))
	return out
}

// kind writes a platform with its ports, and what each row of these is in the network.
func (w *maker) kind(name, platform string, ports []string, network [][2]string) {
	platform, bundle, _ := strings.Cut(platform, "/")
	w.line("  %s:\n    platform: %s", name, plain.YAML(platform))
	if bundle != "" {
		w.line("    bundle: %s", plain.YAML(bundle))
	}
	if ports == nil {
		return
	}
	var rows [][]string
	for _, p := range ports {
		rows = append(rows, []string{p})
	}
	var all []string
	form := "[%s]"
	left := w.Platforms != nil && !slices.ContainsFunc(ports, site.IsCard) // no platform says how wide a card is
	if !left {
		form = "{%s}"
	}
	for _, r := range cabling.Rows(rows) {
		if left {
			all = append(all, fmt.Sprintf("%q", r[0]))
		} else {
			all = append(all, fmt.Sprintf("%q: %d", r[0], cmp.Or(w.d.Lanes, defaultLanes(w.d.Technology))))
		}
	}
	w.line("    ports: "+form+"\n    network:", strings.Join(all, ", "))
	for _, r := range network {
		w.line("      %q: {of: %s%s}", r[0], plain.YAML(w.Name), r[1])
	}
}

func (w *maker) planes() int {
	most := 1
	for _, s := range w.d.Switches {
		most = max(most, s.Plane)
	}
	return most
}

func (w *maker) hostPorts() (out [][2]string) {
	var rows [][]string
	for i, l := range w.d.Adapters {
		rail := ""
		if l.Rail > 0 {
			rail = fmt.Sprint(l.Rail)
		}
		rows = append(rows, []string{w.trayPorts[i], rail, fmt.Sprint(l.Plane)})
	}
	for _, r := range cabling.Rows(rows) {
		text := ""
		if r[1] != "" {
			text += fmt.Sprintf(", rail: %q", r[1])
		}
		if w.planes() > 1 {
			text += fmt.Sprintf(", plane: %q", r[2])
		}
		out = append(out, [2]string{r[0], text})
	}
	return out
}

// switches writes a kind for all switches that use their ports alike, named as they are, and has the kind of each.
func (w *maker) switches() map[string]string {
	type use struct{ plane, hosts, ports int }
	uses, of := map[string]use{}, map[string]string{}
	for _, s := range w.d.Switches {
		is, word := use{s.Plane, s.Hosts, s.Ports}, "switch"
		for part := range strings.SplitSeq(s.Name, "-") {
			if strings.Trim(part, "abcdefghijklmnopqrstuvwxyz") == "" {
				word = part
			}
		}
		if w.planes() > 1 {
			word = fmt.Sprintf("p%d-%s", s.Plane, word)
		}
		name := word
		for i := 2; ; i++ {
			if has, taken := uses[name]; name != "tray" && name != "shelf" && (!taken || has == is) {
				break
			}
			name = fmt.Sprintf("%s-%d", word, i)
		}
		of[s.Name] = name
		if _, there := uses[name]; there {
			continue
		}
		uses[name] = is
		var network [][2]string
		for _, part := range []struct {
			ports []string
			joins string
		}{{w.switchPorts[:s.Hosts], "hosts"}, {w.switchPorts[s.Hosts:s.Ports], "switches"}} {
			var rows [][]string
			for _, p := range part.ports {
				rows = append(rows, []string{p})
			}
			for _, r := range cabling.Rows(rows) {
				text := ", joins: " + part.joins
				if w.planes() > 1 {
					text += fmt.Sprint(", plane: ", s.Plane)
				}
				network = append(network, [2]string{r[0], text})
			}
		}
		w.kind(name, w.Switch, w.switchPorts[:s.Ports], network)
	}
	return of
}

// racks writes the racks with what powers them.
func (w *maker) racks() {
	w.line("repeat:\n  - for: {rack: [\"r{1..%d}\"]}\n    places:\n      \"{rack}\": {kind: rack, in: hall}", w.Racks)
	if w.Shelf == "" {
		w.line("    feeds:\n      \"{rack}-feed\": {at: \"{rack}\"}")
		return
	}
	w.line("    feeds:\n      \"{rack}-feed-{1..%d}\": {at: \"{rack}\"}", shelves)
	w.line("    buses:\n      \"{rack}-busbar\": {at: \"{rack}\", from: [\"{rack}-shelf-{1..%d}\"], need: 1}", shelves)
	w.line("    enclosures:")
	for i := range shelves {
		w.line("      \"{rack}-shelf-%d\": {kind: shelf, at: \"{rack}/%d\", feeds: {from: [\"{rack}-feed-%d\"]}}", i+1, i+1, i+1)
	}
}

func (w *maker) enclosures(kinds map[string]string) {
	first, power := 1, "feed"
	if w.Shelf != "" {
		first, power = shelves+1, "busbar"
	}
	w.line("enclosures:")
	for r := range w.Racks {
		var rows [][]string
		for t := range w.Trays {
			h := w.d.Hosts[r*w.Trays+t]
			w.tray[h.Name] = fmt.Sprintf("r%d-tray-%d", r+1, t+1)
			rows = append(rows, []string{w.tray[h.Name], fmt.Sprintf("r%d/%d", r+1, first+t), h.Group})
		}
		for _, row := range cabling.Rows(rows) {
			group := ""
			if row[2] != "" {
				group = fmt.Sprintf(", group: %q", row[2])
			}
			w.line("  %q: {kind: tray, at: %q, feeds: {from: [r%d-%s]}%s}", row[0], row[1], r+1, power, group)
		}
	}
	var rows [][]string
	flush := func(level int) {
		for _, row := range cabling.Rows(rows) {
			group := ""
			if row[2] != "" {
				group = fmt.Sprintf(", group: %q", row[2])
			}
			w.line("  %q: {kind: %s, at: hall, feeds: {from: [hall-feed]}, level: %d%s}", row[0], row[1], level, group)
		}
		rows = nil
	}
	for i, s := range w.d.Switches {
		rows = append(rows, []string{s.Name, kinds[s.Name], s.Group})
		if i+1 == len(w.d.Switches) || w.d.Switches[i+1].Level != s.Level || kinds[w.d.Switches[i+1].Name] != kinds[s.Name] {
			flush(s.Level)
		}
	}
}

func (w *maker) end(e cabling.End) string {
	if tray := w.tray[e.Name]; tray != "" {
		return tray + "/" + w.trayPorts[e.Port-1]
	}
	return e.Name + "/" + w.switchPorts[e.Port-1]
}
