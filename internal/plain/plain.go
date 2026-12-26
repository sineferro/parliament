// SPDX-License-Identifier: BSD-3-Clause

// Package plain is the one rule for texts of a user's that go into files which other programs read.
//
// Shell, nftables, dnsmasq and ip cut a line into words, and each quotes in another way or not at all. So what goes there is
// one word, and is refused where it is read if it is not. YAML can quote any text, and has to do so for some words too.
package plain

import (
	"regexp"
	"strconv"

	"go.yaml.in/yaml/v3"
)

var word = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]*$`)

// IsWord is whether a text is one word to every program, and the same bare as in quotes.
func IsWord(text string) bool { return word.MatchString(text) }

// NotWord says in an error what IsWord wants.
const NotWord = "letters, digits and any of . _ : / - after the first"

// bare is a text that ends nothing and begins nothing wherever YAML has it, within brackets too.
var bare = regexp.MustCompile(`^[a-zA-Z0-9]+(( |[._:/@=-]+)[a-zA-Z0-9]+)*$`)

// YAML is a text as a scalar of YAML: bare where every reader takes that for this very text, else in quotes.
func YAML(text string) string {
	if bare.MatchString(text) {
		// The library knows which words are a number, a truth or nothing, also those of older readers, such as on.
		if out, err := yaml.Marshal(text); err == nil && string(out) == text+"\n" {
			return text
		}
	}
	return strconv.Quote(text)
}
