// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
)

// maxRepeated is how many bytes of text the repeats of a file may come to when they are written out.
const maxRepeated = 32 << 20

// fileRepeat is parts of a site that are there several times. In each, the words of For stand for other texts.
type fileRepeat struct {
	For       map[string][]string `yaml:"for"`
	fileParts `yaml:",inline"`
}

var wordForm = regexp.MustCompile(`^[a-z]+$`)

// times is the texts of each word, by its name. All have the same number of them, which is n.
func (r *fileRepeat) times(where string) (texts map[string][]string, n int, err error) {
	where += ".for"
	texts = map[string][]string{}
	for word, row := range sorted(r.For) {
		where := where + "." + word
		if !wordForm.MatchString(word) {
			return nil, 0, broken(where, ErrForm, "%q is not lower-case letters", word)
		}
		for _, text := range row {
			cols, err := alignTexts(where, text)
			if err != nil {
				return nil, 0, err
			}
			texts[word] = append(texts[word], cols[0]...)
			if len(texts[word]) > MaxEnclosures {
				return nil, 0, broken(where, ErrForm, "more than %d", MaxEnclosures)
			}
		}
		if len(texts[word]) == 0 {
			return nil, 0, broken(where, ErrForm, "there are none")
		}
		if n != 0 && len(texts[word]) != n {
			return nil, 0, broken(where, ErrForm, "%d and %d do not pair up", n, len(texts[word]))
		}
		n = len(texts[word])
	}
	if n == 0 {
		return nil, 0, broken(where, ErrForm, "it is missing")
	}
	return texts, n, nil
}

// writer writes repeats out beside a file's own parts.
type writer struct {
	to    *fileParts
	from  map[string]string // where in the file each part that it wrote comes from, by where that would be written out
	left  int               // of maxRepeated
	where string            // the repeat, and the texts of its words
	words *strings.Replacer
}

// writeOut puts what every repeat stands for beside the file's own parts. It gives the from of its writer.
func (f *file) writeOut() (map[string]string, error) {
	w := writer{to: &f.fileParts, from: map[string]string{}, left: maxRepeated}
	for i, r := range f.Repeat {
		where := fmt.Sprintf("repeat[%d]", i)
		texts, n, err := r.times(where)
		if err != nil {
			return nil, err
		}
		for i := range n {
			var pairs, said []string
			for word, all := range sorted(texts) {
				pairs = append(pairs, "{"+word+"}", all[i])
				said = append(said, word+" "+all[i])
			}
			w.where, w.words = where+" with "+strings.Join(said, ", ")+": ", strings.NewReplacer(pairs...)
			if err := w.write(r.fileParts); err != nil {
				return nil, err
			}
		}
	}
	return w.from, nil
}

func (w *writer) write(p fileParts) error {
	return cmp.Or(
		put(w, "places", &w.to.Places, p.Places, func(r filePlace) filePlace {
			r.Kind, r.In, r.Layout, r.At = w.text(r.Kind), w.text(r.In), w.text(r.Layout), w.text(r.At)
			return r
		}),
		put(w, "feeds", &w.to.Feeds, p.Feeds, func(r fileFeed) fileFeed {
			r.At = w.text(r.At)
			return r
		}),
		put(w, "buses", &w.to.Buses, p.Buses, func(r fileBus) fileBus {
			r.At, r.From = w.text(r.At), w.texts(r.From)
			return r
		}),
		put(w, "loops", &w.to.Loops, p.Loops, func(r fileLoop) fileLoop {
			r.At, r.From, r.Serves = w.text(r.At), w.texts(r.From), w.texts(r.Serves)
			return r
		}),
		put(w, "enclosures", &w.to.Enclosures, p.Enclosures, func(r fileEnclosure) fileEnclosure {
			r.Kind, r.At, r.In, r.Part = w.text(r.Kind), w.text(r.At), w.text(r.In), w.text(r.Part)
			r.Attach, r.VM = w.text(r.Attach), w.text(r.VM)
			r.Group, r.BMC.Redfish, r.BMC.IPMI = w.text(r.Group), w.text(r.BMC.Redfish), w.text(r.BMC.IPMI)
			r.Feeds.From.all = w.texts(r.Feeds.From.all)
			r.Feeds.From.by = w.textsBy(r.Feeds.From.by)
			return r
		}),
		w.links(p.Links))
}

func put[V any](w *writer, section string, to *map[string]V, rows map[string]V, written func(V) V) error {
	if *to == nil {
		*to = map[string]V{}
	}
	for key, row := range sorted(rows) {
		name := w.text(key)
		if _, ok := (*to)[name]; ok {
			return broken(w.where+section+"."+key, ErrForm, "%q is there already", name)
		}
		(*to)[name] = written(row)
		if err := w.wrote(section+"."+name, section+"."+key); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) links(rows []fileLink) error {
	for i, r := range rows {
		to := fmt.Sprintf("links[%d]", len(w.to.Links))
		w.to.Links = append(w.to.Links, fileLink{A: w.text(r.A), B: w.text(r.B), Path: w.text(r.Path), Width: r.Width})
		if err := w.wrote(to, fmt.Sprintf("links[%d]", i)); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) wrote(to, from string) error {
	from = w.where + from
	w.from[to] = from
	if w.left -= len(from); w.left < 0 {
		return broken(from, ErrForm, "the repeats come to more than %d bytes", maxRepeated)
	}
	return nil
}

func (w *writer) text(text string) string {
	text = w.words.Replace(text)
	w.left -= len(text)
	return text
}

func (w *writer) textsBy(texts map[string]string) map[string]string {
	if texts == nil {
		return nil
	}
	all := make(map[string]string, len(texts))
	for key, text := range texts {
		all[w.text(key)] = w.text(text)
	}
	return all
}

func (w *writer) texts(texts []string) []string {
	var all []string
	for _, text := range texts {
		all = append(all, w.text(text))
	}
	return all
}
