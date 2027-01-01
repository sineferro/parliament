// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/libhootl/encoding/numbered"
	"github.com/sineferro/libhootl/files/yamlfile"
	"github.com/sineferro/roost/format/naming"
	"github.com/sineferro/roost/platform/statekey"
)

// What a site file may hold at most. No range in it is longer than MaxLinks.
const (
	maxBytes      = 4 << 20
	MaxEnclosures = 4096               // that one program runs: a whole site, or a part of one
	MaxOfParts    = 32 * MaxEnclosures // of a site in parts
	MaxLinks      = 1 << 17
)

// maxNames is how many texts the ranges of a file may stand for in all. A source is one again for each enclosure that takes from
// it.
const maxNames = 1 << 20

// Why a file is refused. The error says where, too, and what is wrong there.
var (
	ErrForm   = errors.New("not as a site file is written")
	ErrRoost  = errors.New("only the roost of the platform has what is left out")
	ErrLayout = errors.New("not as the roost has it laid out")
)

const (
	apiVersion = "parliament/v0"
	siteKind   = "Site"
)

// The scales of a site, beside 0, at which it stands. Above 60 the time that a request takes becomes seconds of site time, and
// acts of one instant spread too far.
const (
	MinScale = 0.001
	MaxScale = 60
)

type file struct {
	APIVersion string                 `yaml:"apiVersion"`
	Kind       string                 `yaml:"kind"`
	Clock      fileClock              `yaml:"clock"`
	Kinds      map[string]fileKind    `yaml:"kinds"`
	Networks   map[string]fileNetwork `yaml:"networks"`
	Repeat     []fileRepeat           `yaml:"repeat"`
	Plant      string                 `yaml:"plant"`
	fileParts  `yaml:",inline"`
}

// fileParts is what a repeat may hold too.
type fileParts struct {
	Places     map[string]filePlace     `yaml:"places"`
	Feeds      map[string]fileFeed      `yaml:"feeds"`
	Buses      map[string]fileBus       `yaml:"buses"`
	Loops      map[string]fileLoop      `yaml:"loops"`
	Enclosures map[string]fileEnclosure `yaml:"enclosures"`
	Links      []fileLink               `yaml:"links"`
}

type fileClock struct {
	Start time.Time `yaml:"start"`
	Scale *float64  `yaml:"scale"`
}

type filePlace struct {
	Kind   string `yaml:"kind"`
	In     string `yaml:"in"`
	Layout string `yaml:"layout"`
	At     string `yaml:"at"`
}

type fileKind struct {
	Platform      string              `yaml:"platform"`
	Bundle        string              `yaml:"bundle"`
	Feed          fileNames           `yaml:"feed"`
	Powered       fileStates          `yaml:"powered"`
	Load          string              `yaml:"load"`
	Delivers      fileStates          `yaml:"delivers"`
	Share         string              `yaml:"share"`
	ReleasesPerst fileStates          `yaml:"releasesPerst"`
	Perst         string              `yaml:"perst"`
	Identity      string              `yaml:"identity"`
	Leaks         []string            `yaml:"leaks"`
	Flows         []string            `yaml:"flows"`
	Ports         filePorts           `yaml:"ports"`
	Network       map[string]filePort `yaml:"network"`
	Passes        *bool               `yaml:"passes"`
}

// fileNames is a name, or a list of them.
type fileNames []string

// UnmarshalYAML reads either form.
func (n *fileNames) UnmarshalYAML(node *yaml.Node) error {
	var one string
	if node.Kind == yaml.ScalarNode && node.Decode(&one) == nil {
		if one != "" {
			*n = fileNames{one}
		}
		return nil
	}
	if node.Decode((*[]string)(n)) != nil {
		return errors.New("a feed is a name, or a list of them")
	}
	return nil
}

// fileFrom is a list of sources, or a map with that of each feed of a machine. One of the two is nil.
type fileFrom struct {
	all []string
	by  map[string]string
}

// UnmarshalYAML reads either form.
func (f *fileFrom) UnmarshalYAML(node *yaml.Node) error {
	if node.Decode(&f.all) == nil {
		return nil
	}
	f.all = nil
	if node.Decode(&f.by) != nil {
		return errors.New("the sources are a list, or a map with the source of each feed")
	}
	return nil
}

// IsZero is for a writer that leaves out what is not there.
func (f fileFrom) IsZero() bool { return f.all == nil && f.by == nil }

// MarshalYAML writes the form that it has.
func (f fileFrom) MarshalYAML() (any, error) {
	if f.by != nil {
		return f.by, nil
	}
	return f.all, nil
}

// fileStates is a map of machine keys to their texts, or a list of these, of which one is enough.
type fileStates States

var errStates = errors.New("it is machine keys and their texts, or a list of these")

// UnmarshalYAML reads either form.
func (s *fileStates) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.SequenceNode {
		if node.Decode((*States)(s)) != nil {
			return errStates
		}
		if len(*s) == 0 {
			*s = fileStates{nil} // which is refused as the state that it is, and where it is
		}
		return nil
	}
	var one map[string]string
	if node.Decode(&one) != nil {
		return errStates
	}
	if len(one) > 0 {
		*s = fileStates{one}
	} else if one != nil {
		*s = fileStates{} // which is not what is left out, as States.MarshalJSON has it
	}
	return nil
}

// filePorts is a map of ports, each with its width or with a map, or a list of ports. A width is nil where it is not told.
type filePorts []filePortWidth

type filePortWidth struct {
	names   string
	Width   *int       `yaml:"width"`
	Powered fileStates `yaml:"powered"`
	at, why string     // what is wrong with it, and where in it, for the reader that knows where that is
}

var errPorts = errors.New("the ports are a list of names, or each name with its width, a whole number, or with width and powered")

// UnmarshalYAML reads either form.
func (p *filePorts) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.SequenceNode {
		var names []string
		if node.Decode(&names) != nil {
			return errPorts
		}
		for _, name := range names {
			*p = append(*p, filePortWidth{names: name})
		}
		return nil
	}
	var rows map[string]yaml.Node
	if node.Decode(&rows) != nil {
		return errPorts
	}
	for name, row := range sorted(rows) {
		port := filePortWidth{names: name}
		port.read(&row)
		*p = append(*p, port)
	}
	return nil
}

func (p *filePortWidth) read(row *yaml.Node) {
	var width int
	if row.Decode(&width) == nil {
		p.Width = &width
		return
	}
	var keys map[string]yaml.Node
	if row.Decode(&keys) != nil || len(keys) == 0 {
		p.why = "it is a width, a whole number, or a map with width and powered"
		return
	}
	for key, value := range sorted(keys) {
		switch {
		case key == "width" && value.Decode(&p.Width) != nil:
			p.at, p.why = ".width", "it is a whole number"
		case key == "powered" && value.Decode(&p.Powered) != nil:
			p.at, p.why = ".powered", errStates.Error()
		case key != "width" && key != "powered":
			p.at, p.why = "."+key, "the valid keys are powered, width"
		}
	}
}

type filePort struct {
	Of         string `yaml:"of"`
	Technology string `yaml:"technology"`
	Joins      Joins  `yaml:"joins"`
	Rail       string `yaml:"rail"`
	Plane      string `yaml:"plane"`
	Number     string `yaml:"number"`
	Device     string `yaml:"device"`
}

type fileNetwork struct {
	Technology string `yaml:"technology"`
	Shape      Shape  `yaml:"shape"`
	Blocking   string `yaml:"blocking"`
	Throughput string `yaml:"throughput"`
	Rails      *int   `yaml:"rails"`

	Tolerance  fileTolerance `yaml:"tolerance"`
	AcceptedBy string        `yaml:"deviationAcceptedBy"`
}

type fileTolerance struct {
	Blocking   string `yaml:"blocking"`
	Throughput string `yaml:"throughput"`
	Cables     int    `yaml:"cables"`
}

type fileFeed struct {
	At       string  `yaml:"at"`
	Capacity float64 `yaml:"capacity"`
}

type fileBus struct {
	At       string   `yaml:"at"`
	From     []string `yaml:"from"`
	Need     *int     `yaml:"need"`
	Capacity float64  `yaml:"capacity"`
}

type fileLoop struct {
	At     string   `yaml:"at"`
	From   []string `yaml:"from"`
	Need   *int     `yaml:"need"`
	Serves []string `yaml:"serves"`
}

// fileEnclosure is written too, by WriteOut.
type fileEnclosure struct {
	Kind   string     `yaml:"kind"`
	At     string     `yaml:"at,omitempty"`
	In     string     `yaml:"in,omitempty"`
	Part   string     `yaml:"part,omitempty"`
	Feeds  fileSource `yaml:"feeds,flow,omitempty"`
	Level  *int       `yaml:"level,omitempty"`
	Group  string     `yaml:"group,omitempty"`
	Attach string     `yaml:"attach,omitempty"`
	BMC    fileBMC    `yaml:"bmc,flow,omitempty"`
	VM     string     `yaml:"vm,omitempty"`
}

type fileBMC struct {
	Redfish string `yaml:"redfish,omitempty"`
	IPMI    string `yaml:"ipmi,omitempty"`
}

type fileSource struct {
	From fileFrom `yaml:"from,flow,omitempty"`
	Need *int     `yaml:"need,omitempty"`
}

type fileLink struct {
	A     string `yaml:"a"`
	B     string `yaml:"b"`
	Path  string `yaml:"path"`
	Width *int   `yaml:"width"`
}

// Read reads a site file that leaves nothing to a roost. What the file breaks is ErrForm, and one that does leave something
// is ErrRoost; any other error is r's.
func Read(r io.Reader) (*Site, error) { return ReadWith(r, nil) }

// ReadWith is Read for a file that may leave what a platform says to its roost. platforms gets the site with its places, kinds
// and enclosures: buses have no sources yet, and there are no loops and links. It puts what is left out into the kinds, where a
// port has a width of 0 until then, and refuses what a platform cannot have. It gives the site its Halls and Racks too, but for
// a place at a spot that its hall does not have, which is refused here.
func ReadWith(r io.Reader, platforms func(*Site) error) (*Site, error) {
	var f file
	if err := yamlfile.Read(r, maxBytes, yamlfile.Head{Version: apiVersion, Kind: siteKind}, ErrForm, &f); err != nil {
		return nil, err
	}
	return f.site(platforms)
}

// broken says where the file breaks a rule, and what is wrong there.
func broken(where string, rule error, format string, args ...any) error {
	return fmt.Errorf("%s: %w: %s", where, rule, fmt.Sprintf(format, args...))
}

func (f *file) site(platforms func(*Site) error) (*Site, error) {
	scale := 1.0
	if f.Clock.Scale != nil {
		scale = *f.Clock.Scale
	}
	if !(scale >= MinScale && scale <= MaxScale) {
		return nil, broken("clock.scale", ErrForm, "%v is not within %v to %v", scale, MinScale, MaxScale)
	}
	from, err := f.writeOut()
	if err != nil {
		return nil, err
	}
	b := builder{
		Site: Site{
			Start:      f.Clock.Start.UTC(),
			Scale:      scale,
			Places:     map[string]Place{},
			Kinds:      map[string]Kind{},
			Feeds:      map[string]Feed{},
			Buses:      map[string]Bus{},
			Loops:      map[string]Loop{},
			Enclosures: map[string]Enclosure{},
		},
		from:     from,
		sections: map[string]string{},
		wheres:   map[string]string{},
		left:     maxNames,
	}
	// Buses and enclosures name each other, so the buses' sources are read last.
	complete := func(*file) error { return b.complete(platforms) }
	steps := []func(*file) error{b.places, b.networks, b.kinds, b.feeds, b.buses, b.enclosures, complete, b.spots, b.feedsOf,
		b.busSources, b.loops, b.links, b.plant}
	for _, step := range steps {
		if err := step(f); err != nil {
			return nil, err
		}
	}
	return &b.Site, nil
}

type builder struct {
	Site
	from     map[string]string // where in the file each part of a repeat is, by where it would be written out
	sections map[string]string // the section that has each name
	wheres   map[string]string // where in the file each part with a name is
	left     int               // of maxNames
}

// names takes n more of maxNames.
func (b *builder) names(where string, n int) error {
	if b.left -= n; b.left < 0 {
		return broken(where, ErrForm, "the ranges of the file come to more than %d names", maxNames)
	}
	return nil
}

// where is where the file has what a message is about, given where it would be with every repeat written out.
func (b *builder) where(at string) string { return cmp.Or(b.from[at], at) }

func (b *builder) places(f *file) error {
	in := map[string][]string{}
	for key, row := range sorted(f.Places) {
		where := b.where("places." + key)
		texts := []string{key, row.In}
		if row.At != "" {
			texts = append(texts, row.At)
		}
		cols, err := b.align(where, texts...)
		if err != nil {
			return err
		}
		if err := checkName(where+".kind", row.Kind); err != nil {
			return err
		}
		if row.Layout != "" && !naming.Valid(row.Layout) {
			return broken(where+".layout", ErrForm, "%q is no name of a layout", row.Layout)
		}
		for i, name := range cols[0] {
			if err := b.take(where, name, "places"); err != nil {
				return err
			}
			p := Place{Kind: row.Kind, In: cols[1][i], Layout: row.Layout}
			if row.At != "" {
				if p.Row, p.Number, err = stand(where, cols[2][i]); err != nil {
					return err
				}
			}
			if b.Places[name] = p; p.In != "" {
				in[name] = []string{p.In}
			}
		}
	}
	for name, parents := range sorted(in) {
		if err := b.known(b.wheres[name]+".in", parents[0], "places"); err != nil {
			return err
		}
	}
	if c := circle(in); c != nil {
		return broken(b.wheres[c[0]]+".in", ErrForm, "a circle: %s", strings.Join(c, " in "))
	}
	return b.laidOut()
}

func (b *builder) kinds(f *file) error {
	for name, row := range sorted(f.Kinds) {
		where := "kinds." + name
		if err := checkName(where, name); err != nil {
			return err
		}
		if row.Platform == "" {
			return broken(where+".platform", ErrForm, "it is missing")
		}
		if err := checkStates(where+".powered", row.Powered); err != nil {
			return err
		}
		if err := checkStates(where+".delivers", row.Delivers); err != nil {
			return err
		}
		if err := checkSomeStates(where+".releasesPerst", row.ReleasesPerst); err != nil {
			return err
		}
		if k := (Kind{Perst: row.Perst}); row.Perst != "" && k.PerstKey().Class() != statekey.SlotKey {
			return broken(where+".perst", ErrForm, "%q is not a part and a choice of it, as slot.perst", row.Perst)
		}
		if row.Identity != "" && !statekey.IsName(row.Identity) {
			return broken(where+".identity", ErrForm, "%q is no name of a component", row.Identity)
		}
		leaks, err := b.list(where+".leaks", row.Leaks, checkPart)
		if err != nil {
			return err
		}
		flows, err := b.list(where+".flows", row.Flows, func(where, name string) error {
			if slices.Contains(leaks, name) {
				return broken(where, ErrForm, "%q is in leaks already", name)
			}
			return checkPart(where, name)
		})
		if err != nil {
			return err
		}
		var ports map[string]int
		var ready map[string]States
		if len(row.Ports) > 0 {
			ports = map[string]int{}
		}
		told := slices.ContainsFunc(row.Ports, func(p filePortWidth) bool { return p.Width != nil })
		for _, p := range row.Ports {
			where := where + ".ports." + p.names
			if p.why != "" {
				return broken(where+p.at, ErrForm, "%s", p.why)
			}
			if p.Width != nil && *p.Width < 1 {
				return broken(where, ErrForm, "a width of %d", *p.Width)
			}
			if err := checkSomeStates(where+".powered", p.Powered); err != nil {
				return err
			}
			cols, err := b.align(where, p.names)
			if err != nil {
				return err
			}
			for _, port := range cols[0] {
				if err := checkPart(where, port); err != nil {
					return err
				}
				if _, twice := ports[port]; twice {
					return broken(where, ErrForm, "%q is there twice", port)
				}
				switch {
				case p.Width != nil:
					ports[port] = *p.Width
				case IsCard(port):
					ports[port] = 1
				case told:
					return broken(where, ErrForm, "it has no width, and others have")
				default:
					ports[port] = 0
				}
				if len(p.Powered) > 0 {
					if ready == nil {
						ready = map[string]States{}
					}
					ready[port] = States(p.Powered)
				}
			}
		}
		network, err := b.network(where, row, ports)
		if err != nil {
			return err
		}
		feeds, err := b.list(where+".feed", row.Feed, checkPart)
		if err != nil {
			return err
		}
		k := Kind{Left: Left{Feed: len(feeds) == 0, Widths: ports != nil && !told}, Platform: row.Platform,
			Bundle: row.Bundle, Powered: States(row.Powered), Load: row.Load, Delivers: States(row.Delivers),
			Share: row.Share, ReleasesPerst: States(row.ReleasesPerst), Perst: row.Perst, Identity: row.Identity,
			Leaks: leaks, Flows: flows, Ports: ports, Ready: ready, Network: network, Passes: row.Passes}
		k.SetExternal(feeds)
		b.Kinds[name] = k
	}
	return nil
}

// IsCard says whether a port is a network card of a computer, as host.cable.Eth0. No platform says how many lanes a card has, and
// its node is told of its cable alone, so one that has no width has 1.
func IsCard(port string) bool { return statekey.Key(port).Class() == statekey.CableKey }

// complete has platforms put in what the kinds leave out. Every width is there after it.
func (b *builder) complete(platforms func(*Site) error) error {
	if platforms != nil {
		if err := platforms(&b.Site); err != nil {
			return err
		}
	}
	var left []string
	for name, k := range sorted(b.Kinds) {
		if slices.Contains(slices.Collect(maps.Values(k.Ports)), 0) {
			left = append(left, "kinds."+name+".ports")
		}
	}
	if left != nil {
		return broken(strings.Join(left, ", "), ErrRoost, "how wide each port is")
	}
	return nil
}

func (b *builder) feeds(f *file) error {
	for key, row := range sorted(f.Feeds) {
		where := b.where("feeds." + key)
		cols, err := b.align(where, key, row.At)
		if err != nil {
			return err
		}
		if err := checkCapacity(where, row.Capacity); err != nil {
			return err
		}
		for i, name := range cols[0] {
			at, err := b.position(where, cols[1][i])
			if err != nil {
				return err
			}
			if err := b.take(where, name, "feeds"); err != nil {
				return err
			}
			b.Feeds[name] = Feed{At: at, Capacity: row.Capacity}
		}
	}
	return nil
}

func (b *builder) buses(f *file) error {
	for name, row := range sorted(f.Buses) {
		where := b.where("buses." + name)
		at, err := b.position(where, row.At)
		if err != nil {
			return err
		}
		if err := checkCapacity(where, row.Capacity); err != nil {
			return err
		}
		if err := b.take(where, name, "buses"); err != nil {
			return err
		}
		b.Buses[name] = Bus{At: at, Capacity: row.Capacity}
	}
	return nil
}

func (b *builder) enclosures(f *file) error {
	units, addresses, settings := map[Position]string{}, map[string]string{}, map[string]string{}
	bmcs := map[string]string{}
	for key, row := range sorted(f.Enclosures) {
		where := b.where("enclosures." + key)
		cols, err := b.align(where, key, row.At, row.Attach, row.VM, row.Group, row.BMC.Redfish, row.BMC.IPMI, row.In,
			row.Part)
		if err != nil {
			return err
		}
		if len(b.Enclosures)+len(cols[0]) > MaxOfParts {
			return broken(where, ErrForm, "more than %d enclosures", MaxOfParts)
		}
		if _, ok := b.Kinds[row.Kind]; !ok {
			return broken(where+".kind", ErrForm, "%q is not in kinds", row.Kind)
		}
		switch {
		case row.In != "" && row.At != "":
			return broken(where+".at", ErrForm, "it is where %s is", row.In)
		case row.Part != "" && row.In == "":
			return broken(where+".part", ErrForm, "it is for one that is in another")
		case row.Part != "" && b.Kinds[row.Kind].Identity == "":
			return broken(where+".part", ErrForm, "kinds.%s has no identity", row.Kind)
		case row.VM != "" && row.Attach != "":
			return broken(where+".vm", ErrForm, "a node that is attached runs already")
		case row.VM != "" && b.Scale != 1:
			return broken(where+".vm", ErrForm, "a virtual machine's clock needs a clock.scale of 1, not %v", b.Scale)
		case row.BMC != (fileBMC{}) && row.Attach == "":
			return broken(where+".bmc", ErrForm, "it is for a node that is attached: any other gets its addresses here")
		case row.BMC.IPMI != "" && row.BMC.Redfish == "":
			return broken(where+".bmc.redfish", ErrForm, "it is missing")
		}
		if err := b.placed(where, row); err != nil {
			return err
		}
		from, by, err := b.sources(where+".feeds", row.Feeds)
		if err != nil {
			return err
		}
		if err := b.names(where+".feeds.from", len(from)*len(cols[0])); err != nil {
			return err
		}
		// One without a source has AC always, whatever it needs.
		need, err := needed(where+".feeds", row.Feeds.Need, max(1, len(from)))
		if err != nil {
			return err
		}
		for i, name := range cols[0] {
			var at Position
			if row.In == "" {
				if at, err = b.position(where, cols[1][i]); err != nil {
					return err
				}
			}
			if err := b.take(where, name, "enclosures"); err != nil {
				return err
			}
			if other, ok := units[at]; ok {
				return broken(where+".at", ErrForm, "%s has %s", other, cols[1][i])
			}
			if at.Unit != 0 || at.Slot != "" {
				units[at] = name
			}
			attach := cols[2][i]
			if other, ok := addresses[attach]; ok {
				return broken(where+".attach", ErrForm, "%s has %q", other, attach)
			}
			if attach != "" {
				if !strings.HasPrefix(attach, "unix:/") && !isAddress(attach) {
					return broken(where+".attach", ErrForm, "%q is neither host:port nor unix:/path", attach)
				}
				addresses[attach] = name
			}
			bmc := BMC{Redfish: cols[5][i], IPMI: cols[6][i]}
			// One is of TCP and the other of UDP, so a BMC may have both at one port.
			for key, address := range sorted(map[string]string{"redfish": bmc.Redfish, "ipmi": bmc.IPMI}) {
				if address == "" {
					continue
				}
				if !isAddress(address) {
					return broken(where+".bmc."+key, ErrForm, "%q is not host:port", address)
				}
				if other, ok := bmcs[key+" "+address]; ok {
					return broken(where+".bmc."+key, ErrForm, "%s has %q", other, address)
				}
				bmcs[key+" "+address] = name
			}
			vm := cols[3][i]
			if vm != "" {
				file := filepath.Clean(vm) // which may be written in more than one way
				if other, ok := settings[file]; ok {
					return broken(where+".vm", ErrForm, "%s has %q, and two cannot share a directory", other, vm)
				}
				settings[file] = name
			}
			b.Enclosures[name] = Enclosure{Kind: row.Kind, In: cols[7][i], Part: cols[8][i], At: at, From: slices.Clone(from),
				Need: need, By: maps.Clone(by), Attach: attach, BMC: bmc, VM: vm, Level: told(row.Level), Group: cols[4][i]}
		}
	}
	return b.within(f)
}

// sources is the sources that an enclosure names, and the one of each feed of its machine where it says them apart.
func (b *builder) sources(where string, row fileSource) (from []string, by map[string]string, err error) {
	is := b.oneOf("feeds", "buses")
	if row.From.by == nil {
		from, err = b.list(where+".from", row.From.all, is)
		return from, nil, err
	}
	if row.Need != nil {
		return nil, nil, broken(where+".need", ErrForm, "a machine runs on any one of its feeds, so it is of a list of sources")
	}
	if len(row.From.by) == 0 {
		return nil, nil, broken(where+".from", ErrForm, "it names no feed")
	}
	by = map[string]string{}
	for feed, text := range sorted(row.From.by) {
		where := where + ".from." + feed
		if err := checkPart(where, feed); err != nil {
			return nil, nil, err
		}
		names, err := b.list(where, []string{text}, is)
		if err != nil {
			return nil, nil, err
		}
		if len(names) != 1 {
			return nil, nil, broken(where, ErrForm, "a feed of a machine has one source, not %d", len(names))
		}
		if by[feed] = names[0]; !slices.Contains(from, names[0]) {
			from = append(from, names[0])
		}
	}
	return from, by, nil
}

// feedsOf holds what enclosures name to the feeds that their machines have, as far as those are told.
func (b *builder) feedsOf(*file) error {
	for name, e := range sorted(b.Enclosures) {
		kind := b.Kinds[e.Kind]
		has, where := kind.External(), b.wheres[name]+".feeds.from"
		if e.By == nil && len(has) > 1 && len(e.From) > 1 {
			as := make([]string, len(has))
			for i, feed := range has {
				as[i] = feed + ": " + e.From[i%len(e.From)]
			}
			return broken(where, ErrForm, "its machine has the feeds %s: say what feeds each, as {%s}", strings.Join(has, ", "),
				strings.Join(as, ", "))
		}
		if e.By == nil || len(has) == 0 {
			continue
		}
		for feed := range sorted(e.By) {
			if !slices.Contains(has, feed) {
				return broken(where, ErrForm, "%q is no feed of its machine, which has %s", feed, strings.Join(has, ", "))
			}
		}
		for _, feed := range has {
			if e.By[feed] == "" {
				return broken(where, ErrForm, "nothing feeds %s", feed)
			}
		}
	}
	return nil
}

// within gives each enclosure that sits in another the position of that one, and sees that no two are one part of it.
func (b *builder) within(f *file) error {
	parts := map[End]string{}
	for key, row := range sorted(f.Enclosures) {
		if row.In == "" {
			continue
		}
		where := b.where("enclosures."+key) + ".in"
		cols, err := b.align(where, key, row.In)
		if err != nil {
			return err
		}
		for i, name := range cols[0] {
			in := cols[1][i]
			if err := b.known(where, in, "enclosures"); err != nil {
				return err
			}
			outer := b.Enclosures[in]
			if outer.In != "" {
				return broken(where, ErrForm, "%s is in %s itself", in, outer.In)
			}
			e := b.Enclosures[name]
			if e.Part != "" {
				at := b.where("enclosures."+key) + ".part"
				if !statekey.IsName(e.Part) {
					return broken(at, ErrForm, "%q is no name of a component", e.Part)
				}
				slot := End{Enclosure: in, Component: e.Part}
				if other, is := parts[slot]; is {
					return broken(at, ErrForm, "%s is %s of %s already", other, e.Part, in)
				}
				parts[slot] = name
			}
			e.At = outer.At
			b.Enclosures[name] = e
		}
	}
	return nil
}

func (b *builder) busSources(f *file) error {
	sources := map[string][]string{}
	for name, e := range b.Enclosures {
		sources[name] = e.From
	}
	for name, row := range sorted(f.Buses) {
		where := b.where("buses." + name)
		from, err := b.list(where+".from", row.From, b.oneOf("enclosures"))
		if err != nil {
			return err
		}
		need, err := needed(where, row.Need, len(from))
		if err != nil {
			return err
		}
		bus := b.Buses[name]
		bus.From, bus.Need = from, need
		b.Buses[name], sources[name] = bus, from
	}
	if c := circle(sources); c != nil {
		return broken(b.wheres[c[0]], ErrForm, "a circle: %s", strings.Join(c, " from "))
	}
	return nil
}

func (b *builder) links(f *file) error {
	used := map[End]bool{}
	for i, row := range f.Links {
		where := b.where(fmt.Sprintf("links[%d]", i))
		cols, err := b.align(where, row.A, row.B, row.Path)
		if err != nil {
			return err
		}
		if len(b.Links)+len(cols[0]) > MaxLinks {
			return broken(where, ErrForm, "more than %d links", MaxLinks)
		}
		for i, path := range cols[2] {
			if path != "" && b.sections[path] != "links" {
				if err := b.take(where+".path", path, "links"); err != nil {
					return err
				}
			}
			var ends [2]End
			for side, text := range []string{cols[0][i], cols[1][i]} {
				where := where + []string{".a", ".b"}[side]
				end, err := b.end(where, text)
				if err != nil {
					return err
				}
				if used[end] {
					return broken(where, ErrForm, "%q has a link already", text)
				}
				used[end], ends[side] = true, end
			}
			link := Link{Path: path}
			if w := row.Width; w != nil {
				if narrower := min(ends[0].Width, ends[1].Width); *w < 1 || *w > narrower {
					return broken(where+".width", ErrForm, "%d, and the narrower end has %d", *w, narrower)
				}
				link.Width, ends[0].Width, ends[1].Width = *w, *w, *w
			}
			link.A, link.B = ends[0], ends[1]
			b.Links = append(b.Links, link)
		}
	}
	return nil
}

func (b *builder) end(where, text string) (End, error) {
	name, port, _ := strings.Cut(text, "/")
	if err := b.known(where, name, "enclosures"); err != nil {
		return End{}, err
	}
	kind := b.Enclosures[name].Kind
	width, is := b.Kinds[kind].Ports[port]
	if !is {
		return End{}, broken(where, ErrForm, "%q is not in kinds.%s.ports", port, kind)
	}
	return End{Enclosure: name, Component: port, Width: width}, nil
}

func (b *builder) position(where, text string) (Position, error) {
	where += ".at"
	place, spot, ok := strings.Cut(text, "/")
	if err := b.known(where, place, "places"); err != nil {
		return Position{}, err
	}
	if !ok {
		return Position{Place: place}, nil
	}
	n, isNumber := number(spot)
	switch {
	case !b.Places[place].laidOut():
		if !isNumber || n == 0 {
			return Position{}, broken(where, ErrForm, "%q is not a unit, and %s has no layout with slots", spot, place)
		}
		return Position{Place: place, Unit: n}, nil
	case !naming.Valid(spot) || spot[0] >= '0' && spot[0] <= '9':
		return Position{}, broken(where, ErrForm, "%q is no name of a slot, and %s has a layout with units of its own", spot,
			place)
	}
	return Position{Place: place, Slot: spot}, nil
}

// take gives a name to a section. One name is never two things, as acts and events give a name alone.
func (b *builder) take(where, name, section string) error {
	if err := checkName(where, name); err != nil {
		return err
	}
	if has, ok := b.sections[name]; ok {
		return broken(where, ErrForm, "%q is in %s already", name, has)
	}
	b.sections[name], b.wheres[name] = section, where
	return nil
}

func (b *builder) known(where, name string, sections ...string) error {
	if !slices.Contains(sections, b.sections[name]) {
		return broken(where, ErrForm, "%q is not in %s", name, strings.Join(sections, " or "))
	}
	return nil
}

func (b *builder) oneOf(sections ...string) func(where, name string) error {
	return func(where, name string) error { return b.known(where, name, sections...) }
}

// isAddress is whether a text is host:port, where the host may be a name.
func isAddress(text string) bool {
	host, port, err := net.SplitHostPort(text)
	n, is := number(port)
	return err == nil && host != "" && !strings.ContainsFunc(host, func(r rune) bool { return r <= ' ' || r > '~' }) &&
		is && n > 0 && n < 1<<16
}

var nameForm = regexp.MustCompile(`^[a-z0-9]+(-+[a-z0-9]+)*$`)

// IsName is whether a text has the form of the names that people give in a site and beside it.
func IsName(text string) bool { return nameForm.MatchString(text) }

func checkName(where, name string) error {
	if !IsName(name) {
		return broken(where, ErrForm, "%q is not lower-case letters, digits and inner hyphens", name)
	}
	return nil
}

// checkPart checks a node's own name for a part of it, which is in the node's form and not in this file's.
func checkPart(where, name string) error {
	if name == "" {
		return broken(where, ErrForm, "an empty name")
	}
	return nil
}

// checkSomeStates is checkStates for a key that is not there to say nothing.
func checkSomeStates(where string, states fileStates) error {
	if states != nil && len(states) == 0 {
		states = fileStates{nil}
	}
	return checkStates(where, states)
}

func checkStates(where string, states fileStates) error {
	for _, one := range states {
		if len(one) == 0 {
			return broken(where, ErrForm, "a state without a machine key")
		}
		for key, text := range sorted(one) {
			if key == "" || text == "" {
				return broken(where, ErrForm, "%q: %q is not a machine key and its text", key, text)
			}
		}
	}
	return nil
}

func checkCapacity(where string, watts float64) error {
	if !(watts >= 0) || math.IsInf(watts, 0) {
		return broken(where+".capacity", ErrForm, "%v is not a number of watts", watts)
	}
	return nil
}

func needed(where string, need *int, most int) (int, error) {
	n := 1
	if need != nil {
		n = *need
	}
	if n < 1 || n > most {
		return 0, broken(where+".need", ErrForm, "it needs %d of %d", n, most)
	}
	return n, nil
}

// list is every name that texts stand for, each checked and there once.
func (b *builder) list(where string, texts []string, check func(where, name string) error) ([]string, error) {
	var names []string
	seen := map[string]bool{}
	for _, text := range texts {
		cols, err := b.align(where, text)
		if err != nil {
			return nil, err
		}
		for _, name := range cols[0] {
			if err := check(where, name); err != nil {
				return nil, err
			}
			if seen[name] {
				return nil, broken(where, ErrForm, "%q is there twice", name)
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	return names, nil
}

// align is alignTexts for what the site keeps of the file.
func (b *builder) align(where string, texts ...string) ([][]string, error) {
	cols, err := alignTexts(where, texts...)
	if err != nil {
		return nil, err
	}
	return cols, b.names(where, len(cols)*len(cols[0]))
}

// alignTexts expands texts that pair up by order. One without a range is repeated beside those that have one.
func alignTexts(where string, texts ...string) ([][]string, error) {
	cols, n := make([][]string, len(texts)), 0
	for i, text := range texts {
		if !numbered.Ranged(text) {
			continue
		}
		col, err := Expand(text, MaxLinks)
		if err != nil {
			return nil, broken(where, ErrForm, "%v", err)
		}
		if n != 0 && len(col) != n {
			return nil, broken(where, ErrForm, "%d and %d do not pair up", n, len(col))
		}
		cols[i], n = col, len(col)
	}
	for i, text := range texts {
		if cols[i] == nil {
			if i == 0 && n > 1 { // it is a name or a port, of which there is one
				of := slices.IndexFunc(cols, func(col []string) bool { return col != nil })
				return nil, broken(where, ErrForm, "%q has a range, and %q has none", texts[of], text)
			}
			cols[i] = slices.Repeat([]string{text}, max(1, n))
		}
	}
	return cols, nil
}

// Expand is the names that a text with one range stands for, in its order and at most most of them.
func Expand(text string, most int) ([]string, error) {
	names, err := numbered.Expand(text, most)
	if errors.Is(err, numbered.ErrMany) {
		return nil, fmt.Errorf("%q is more than %d", text, most)
	}
	if err != nil {
		return nil, fmt.Errorf("%q %w", text, err)
	}
	return names, nil
}

// number reads a number written in the one way that a name made from it has.
func number(text string) (int, bool) {
	n, err := strconv.Atoi(text)
	return n, err == nil && n >= 0 && strconv.Itoa(n) == text
}

// circle is a way from a name back to itself, the name at both ends, or nil.
func circle(next map[string][]string) []string {
	done := map[string]bool{}
	var trail []string
	var walk func(string) bool
	walk = func(name string) bool {
		if done[name] {
			return false
		}
		if i := slices.Index(trail, name); i >= 0 {
			trail = append(trail[i:], name)
			return true
		}
		trail = append(trail, name)
		if slices.ContainsFunc(next[name], walk) {
			return true
		}
		trail = trail[:len(trail)-1]
		done[name] = true
		return false
	}
	for name := range sorted(next) {
		if walk(name) {
			return trail
		}
	}
	return nil
}

// sorted goes by key, so that a file with two faults is always refused for the same one.
func sorted[V any](m map[string]V) func(yield func(string, V) bool) {
	return func(yield func(string, V) bool) {
		for _, key := range slices.Sorted(maps.Keys(m)) {
			if !yield(key, m[key]) {
				return
			}
		}
	}
}
