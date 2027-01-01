// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/site"
)

func checkCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "check SITE", Short: "Read a site file and print the size of the site",
		Long: `Read a site file and print the size of the site. With --roost its kinds are held to the
platforms that they name, as serve and run do before they start a node: every feed, port, width and machine key that a platform
cannot have is an error. So is a rack, a slot or a manifold that the layouts of the roost do not have. Of a site with layouts it
prints how many slots are taken, how many enclosures use the air of each contained aisle, and what each loop feeds. The plant that
a site names is held to it by --roost too, and where its numbers are from is printed, with each that it left out,
and what its rooms, loops and feeds are like at rest. With --tyto
it warns on stderr where that program reads another format of a roost, and mentions another release of roost. With --simulators
the file that serve and run take by that name is held to the site too. The files that vm names are not looked for, as they may be
on another computer.`,
		Args: cobra.ExactArgs(1)}
	roost := roostFlag(cmd)
	simulators := cmd.Flags().String("simulators", "", "the file of the networks and of the simulators beside the site, as "+
		"serve takes it")
	var insecure bool
	insecureFiles(cmd, &insecure)
	tyto := cmd.Flags().String("tyto", "", "the tyto program that is to serve from --roost (default none)")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if *tyto != "" && *roost == "" {
			return exitcode.Usagef("--tyto is for --roost")
		}
		s, err := readSite(args[0], *roost)
		if err != nil {
			return err
		}
		if *tyto != "" {
			log := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil))
			if _, err := compareRoosts(cmd.Context(), log, *tyto); err != nil {
				return exitcode.Usagef("--tyto: %w", err)
			}
		}
		cut, beside := false, false
		if *simulators != "" {
			c, err := readSimulators(*simulators, args[0], s, insecure)
			if err != nil {
				return err
			}
			cut, beside = c.Parts != nil, c.Updraft != nil
		}
		if err := s.Fits(); err != nil && !cut {
			return exitcode.Usage.Of(fmt.Errorf("%s: %w", args[0], err))
		}
		var heat string
		if s.Plant != "" && *roost != "" {
			p, err := readPlant(s, args[0], *roost, beside)
			if err != nil {
				return err
			}
			if heat, err = planted(p); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%d enclosures, %d links\n%s%s", len(s.Enclosures), len(s.Links), layouts(s),
			heat)
		return err
	}
	return cmd
}

// planted says what the plant of a site works out, and what its numbers are worth.
func planted(p *plant.Plan) (string, error) {
	var b strings.Builder
	outside, inside := p.Devices()
	fmt.Fprintf(&b, "plant: %d enclosures say what they draw and give off, and updraft works out %d\n", outside, inside)
	if p.Replaced() {
		b.WriteString("plant: its file says what stands where, and what the site says counts\n")
	}
	for _, feed := range p.Loose() {
		fmt.Fprintf(&b, "plant: warning: the plant has no feed %s, so it has power whatever happens in the plant\n", feed)
	}
	for _, pairs := range p.Paired() {
		fmt.Fprintf(&b, "plant: %s\n", pairs)
	}
	for _, loop := range p.Uncooled() {
		fmt.Fprintf(&b, "plant: warning: %s\n", loop)
	}
	for _, fan := range p.Unmoving() {
		fmt.Fprintf(&b, "plant: warning: %s stands in no stream of air, so it draws power and moves nothing\n", fan)
	}
	from, invented := p.Sources()
	var parts []string
	for _, word := range slices.Sorted(maps.Keys(from)) {
		parts = append(parts, fmt.Sprintf("%d %s", from[word], word))
	}
	fmt.Fprintf(&b, "plant: where its numbers are from: %s\n", strings.Join(parts, ", "))
	if len(invented) > 0 {
		fmt.Fprintf(&b, "plant: %d numbers were left out, and so are invented:\n", len(invented))
	}
	for _, f := range invented {
		fmt.Fprintf(&b, "  %s: %v\n", f.Place, f.Is)
	}
	is, rests, err := p.Begins()
	if err != nil {
		return "", err
	}
	if rests {
		fmt.Fprintf(&b, "plant: at rest, without those that say themselves what they do:\n")
	} else {
		fmt.Fprintf(&b, "plant: it comes to no rest, and begins with:\n")
	}
	for _, name := range slices.Sorted(maps.Keys(is.Rooms)) {
		fmt.Fprintf(&b, "  room %s: %.1f C\n", name, is.Rooms[name].Temperature)
		if is.Rooms[name].OutOfRange {
			fmt.Fprintf(&b, "  room %s is out of the range of the equations, so nothing here of it is an answer\n", name)
		}
		for _, aisle := range slices.Sorted(maps.Keys(is.Rooms[name].Aisles)) {
			fmt.Fprintf(&b, "  aisle %s/%s: %.1f C\n", name, aisle, is.Rooms[name].Aisles[aisle].Temperature)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(is.Loops)) {
		l := is.Loops[name]
		fmt.Fprintf(&b, "  loop %s: %.1f l/min, gives %.1f C and gets %.1f C back\n", name, l.Flow, l.Supply, l.Return)
		if l.ChillerWatts != nil {
			fmt.Fprintf(&b, "  chillers of %s: %d, which draw %.0f W\n", name, len(l.Chillers), *l.ChillerWatts)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(is.Feeds)) {
		if is.Feeds[name].PDU != "" && is.Feeds[name].Breaker == nil {
			continue // an outlet, whose watts are those of what is in it
		}
		fmt.Fprintf(&b, "  feed %s: %.0f W", name, is.Feeds[name].Watts)
		if breaker := is.Feeds[name].Breaker; breaker != nil {
			fmt.Fprintf(&b, ", %.0f %% of its breaker", 100*breaker.Load)
			switch {
			case breaker.OpensLate != nil:
				b.WriteString(", and it will open")
			case breaker.OpensEarly != nil:
				b.WriteString(", and it will open by the early reading of its curve")
			}
		}
		b.WriteString("\n")
	}
	for _, name := range slices.Sorted(maps.Keys(is.Devices)) {
		if is.Devices[name].OutOfRange {
			fmt.Fprintf(&b, "  %s is out of the range of the equations\n", name)
		}
	}
	b.WriteString("plant: what it says of a room is good for directions, and not for times\n")
	return b.String(), nil
}

// layouts says what a site makes of the halls and racks of its roost, "" where it has none of them.
func layouts(s *site.Site) string {
	if len(s.Halls)+len(s.Racks) == 0 {
		return ""
	}
	taken := map[string]int{} // slots, by place
	type side struct{ hall, aisle string }
	from, into := map[side]int{}, map[side]int{}
	for name, e := range s.Enclosures {
		if e.In != "" || e.At.Slot == "" {
			continue
		}
		taken[e.At.Place]++
		if in, out, is := s.Air(name); is {
			hall := s.Places[e.At.Place].In
			from[side{hall, in}]++
			into[side{hall, out}]++
		}
	}
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(s.Halls)) {
		hall, racks, slots, full := s.Halls[name], 0, 0, 0
		for place, rack := range s.Racks {
			if s.Places[place].In == name {
				racks, slots, full = racks+1, slots+len(rack.Spots), full+taken[place]
			}
		}
		fmt.Fprintf(&b, "%s: %d of %d racks, %d of their %d slots taken\n", name, racks, len(hall.Stands), full, slots)
		for _, a := range hall.Aisles {
			at := side{name, a.Name}
			fmt.Fprintf(&b, "%s: aisle %s is %s: %d breathe from it, %d blow into it\n", name, a.Name, a.Contains, from[at],
				into[at])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Racks)) {
		if s.Places[name].Layout != "" {
			fmt.Fprintf(&b, "%s: %d of %d slots taken\n", name, taken[name], len(s.Racks[name].Spots))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Loops)) {
		l := s.Loops[name]
		by := "from outside"
		if len(l.From) > 0 {
			by = "from " + strings.Join(l.From, ", ")
		}
		fmt.Fprintf(&b, "%s: %s to %d enclosures and %d doors\n", name, by, len(l.Serves), len(l.Doors))
	}
	return b.String()
}
