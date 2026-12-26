// SPDX-License-Identifier: BSD-3-Clause

// Package duration is a length of time as JSON has it. It knows no clock.
package duration

import (
	"strings"
	"time"
	"unicode"
)

// Duration is a length of time that JSON has as a text with units, as "1m30s", in its shortest form and in ASCII.
type Duration time.Duration

// Measured is a length that was worked out from readings of clocks over a network, for whoever is told of it: up to the next
// millisecond, as no such reading is worth more. So a bound stays one, and one above 0 is not told as 0.
func Measured(d time.Duration) Duration {
	whole := d.Truncate(time.Millisecond)
	if whole < d {
		whole += time.Millisecond
	}
	return Duration(whole)
}

// String has no unit that is 0 at its end, but for 0 itself: 1h and not 1h0m0s.
func (d Duration) String() string {
	text := strings.Replace(time.Duration(d).String(), "\u00b5s", "us", 1)
	for _, none := range []string{"0s", "0m"} {
		more, is := strings.CutSuffix(text, none)
		if !is || more == "" || unicode.IsDigit(rune(more[len(more)-1])) { // as in 10s
			break
		}
		text = more
	}
	return text
}

// MarshalText gives String.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText reads what time.ParseDuration does, and changes nothing for another text.
func (d *Duration) UnmarshalText(b []byte) error {
	read, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	*d = Duration(read)
	return nil
}
