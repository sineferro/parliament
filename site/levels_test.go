// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"reflect"
	"testing"
)

func TestWithin(t *testing.T) {
	s := halls()
	s.Places["cage"] = Place{In: "hall-b-b-2"}
	s.Enclosures["in-cage"] = Enclosure{At: Position{Place: "cage"}}
	s.Enclosures["nowhere"] = Enclosure{}
	for enclosure, want := range map[string]map[Level][]string{
		"hall-a-b-1": {OfPlace: {"hall-a-b-1", "hall-a"}, OfRow: {"hall-a/b"}, OfPod: {"hall-a/p2"}},
		"in-cage":    {OfPlace: {"cage", "hall-b-b-2", "hall-b"}, OfRow: {"hall-b/b"}}, // which is no pod
		"nowhere":    {},
	} {
		if got := s.Within(enclosure); !reflect.DeepEqual(got, want) {
			t.Errorf("%s is within %v, want %v", enclosure, got, want)
		}
	}
}
