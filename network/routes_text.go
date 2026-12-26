// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"cmp"
	"fmt"
	"io"
	"math/big"
	"strings"

	"github.com/sineferro/flightpath/topology/routes"
	"github.com/sineferro/flightpath/topology/words"
)

// JSON has fixed words for programs, and the text has these in their place. docs/guides/routes-report.md lists both.

var whyText = map[routes.Why]string{
	routes.Unreachable: "unreachable: no entry for the LID",
	routes.DeadEnd:     "dead end: no cable at the port",
	routes.Astray:      "dead end: the port leads to another terminal, or to the switch itself",
	routes.Loop:        "loop",
	routes.Detour:      "longer than the shortest way",
}

var noRouteText = map[NoRoute]string{
	NoWay:    "some pairs have no way",
	TooLarge: "the fabric is too large",
	FewRanks: "fewer than two ranks",
	NotTold:  "the service levels or a row of an SL2VL table are not told",
}

func (r *Routes) cannot(why NoRoute) string {
	if why == Adaptive {
		return "cannot be told: " + r.Engine.adaptive() + " may route adaptively, and this is for fixed ways"
	}
	return "cannot be told: " + noRouteText[why]
}

// Write writes the report for people, always the same lines in the same order.
func (r *Routes) Write(w io.Writer) error {
	var out strings.Builder
	title := fmt.Sprintf("%s, %s, %s; ranks %s", words.Count(r.Adapters, "adapter port"), words.Count(r.Switches, "switch"),
		words.Count(r.Cables, "cable"), r.Order)
	rails, beside := 0, ""
	for _, of := range r.Ranks {
		if strings.HasPrefix(of.Rail, "rail ") {
			rails++
		} else {
			beside += fmt.Sprintf(" and %s with %s", words.Count(of.Ranks, "port"), of.Rail)
		}
	}
	if len(r.Ranks) > 1 {
		title += ", on " + words.Count(rails, "rail") + beside + " at once"
	}
	words.Title(&out, title)
	lines := [][2]string{{"engine", r.Engine.text()},
		{"cables missing", r.Missing.text("what is not found among the nodes")},
		{"cables not in the site", r.Extra.text("what the site does not tell")}, {"faults", r.faultText()}}
	for _, p := range r.Patterns {
		lines = append(lines, [2]string{p.Name, r.pattern(p)})
	}
	lines = append(lines, [2]string{"effective bisection bandwidth", r.bisection()},
		[2]string{"deadlock", r.deadlocks()}, [2]string{"not told", cmp.Or(strings.Join(r.NotTold, "\n"), "nothing")})
	for _, l := range lines {
		words.Line(&out, l[0], l[1])
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func (c *Compared) text(why string) string {
	if c == nil {
		return "cannot be told without a site"
	}
	out := cmp.Or(words.Some(words.Texts(c.Differ)), "nothing") + fmt.Sprintf(", of %d compared", c.Compared)
	if c.Compared == 0 {
		out = "cannot be told"
	}
	if rest := c.Cables - c.Compared; rest > 0 {
		out += fmt.Sprintf("\n%d not compared, for %s: %s", rest, why, words.Some(c.Untold))
	}
	return out
}

func (e Engine) text() string {
	switch {
	case e.Ran == "" && e.Asked != "":
		return "not told; asked for was " + e.Asked
	case e.Ran == "":
		return "not told"
	case e.Asked == "":
		return e.Ran + "; which was asked for is not told"
	case e.asAsked():
		return e.Ran + ", as asked"
	}
	return e.Ran + ", and not as asked: " + e.Asked
}

func (r *Routes) faultText() string {
	var out []string
	for _, f := range r.Faults {
		out = append(out, fmt.Sprintf("%s: %s, one from %s to %s, at %s", cmp.Or(whyText[f.Why], string(f.Why)),
			words.Count(f.Pairs, "pair"), f.From, f.To, f.At))
	}
	return cmp.Or(strings.Join(out, "\n"), "none")
}

// part is a share for people, with the fraction where it is no whole one.
func part(r *big.Rat) string {
	if r.IsInt() {
		return r.RatString()
	}
	return r.FloatString(3) + " (" + r.RatString() + ")"
}

func keeps(kept, worst *big.Rat) string {
	if worst.Cmp(kept) == 0 {
		return part(kept)
	}
	return part(kept) + ", by the worst flow " + part(worst)
}

func (r *Routes) pattern(p Pattern) string {
	if p.None != "" {
		return r.cannot(p.None)
	}
	out := "keeps " + keeps(p.Kept, p.Worst)
	if p.InStep != nil {
		out += ", in step " + p.InStep.FloatString(3)
	}
	out += " (" + p.Detail + ")"
	if p.OfIdeal != nil {
		out += "\nat most " + part(p.OfIdeal) + " of what ideal routing would keep"
	}
	one := big.NewRat(1, 1)
	if f := p.Fullest; f != nil && (p.Kept.Cmp(one) < 0 || p.Worst.Cmp(one) < 0) {
		alike := ""
		if f.Alike > 0 {
			alike = fmt.Sprintf(", and %d like it", f.Alike)
		}
		out += fmt.Sprintf("\nfullest %s%s: %s with %s Gb/s each, from %s to %s", f.Cable, alike, words.Count(int(f.Flows),
			"flow"),
			words.Rate(f.Share), words.Some(f.From), words.Some(f.To))
	}
	var alone []string
	for _, k := range p.Rails {
		if k.Kept == nil {
			alone = append(alone, k.Rail+" nothing")
			continue
		}
		alone = append(alone, k.Rail+" "+keeps(k.Kept, k.Worst))
	}
	return out + apart(alone)
}

func apart(alone []string) string {
	if alone == nil {
		return ""
	}
	return "\neach alone: " + strings.Join(alone, "; ")
}

func (r *Routes) bisection() string {
	b := r.Bisection
	if b.None != "" {
		return r.cannot(b.None)
	}
	var alone []string
	for _, k := range b.Rails {
		alone = append(alone, k.Rail+" "+k.Kept.FloatString(3))
	}
	return fmt.Sprintf("%s of what the adapters could send, %s at the least, over %d random halves", b.Mean.FloatString(3),
		b.Least.FloatString(3), b.Halves) + apart(alone)
}

func (r *Routes) deadlocks() string {
	d := r.Deadlock
	if d.None != "" {
		return r.cannot(d.None)
	} else if d.Cycle == nil {
		return "none"
	}
	out := "can be: a cycle of " + words.Count(len(d.Cycle), "cable")
	if d.Replies {
		out += ", only with replies"
	}
	if d.Drawn {
		out += ", for some of the levels that dfsssp draws"
	}
	for _, l := range d.Cycle {
		out += fmt.Sprintf("\n%s on VL%d", l.Cable, l.VL)
	}
	if d.NoTable != nil {
		out += "\nit may be none if OpenSM sets SL2VL tables, which are not told of " + words.Some(d.NoTable)
	}
	return out
}
