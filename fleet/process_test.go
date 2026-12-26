// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func FuzzLines(f *testing.F) {
	f.Add("redfish 127.0.0.1:1\nadmin /run/a.sock\n", 25)
	f.Add("\n\nno end", 1)
	f.Add(strings.Repeat("x", maxLine+1)+"\ny\n", maxLine)
	f.Fuzz(func(t *testing.T, text string, at int) {
		if at < 0 || at > len(text) {
			t.Skip()
		}
		var got []string
		l := lines{each: func(s string) { got = append(got, s) }}
		l.Write([]byte(text[:at]))
		l.Write([]byte(text[at:]))
		want := strings.Split(text, "\n")
		for i, s := range want {
			want[i] = s[:min(len(s), maxLine)]
		}
		if got = append(got, string(l.line)); !slices.Equal(got, want) {
			t.Errorf("%q cut at %d gave %q, want %q", text, at, got, want)
		}
	})
}

// A log that is full begins anew also where what it had cannot be put aside.
func TestALogThatCannotBePutAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.log")
	if err := os.MkdirAll(filepath.Join(path+".1", "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	for _, text := range []string{strings.Repeat("x", maxLog), "one\n", "two\n"} {
		l.Write([]byte(text))
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("it has %d bytes, %v", len(b), err)
	}
}

// A log that could not be begun again after it was full goes on once it can.
func TestALogThatWasLost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.log")
	l, err := openLog(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	l.file.Close()
	l.file, l.size = nil, 0
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"one\n", "two\n"} {
		l.Write([]byte(line))
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("it has %q, %v", b, err)
	}
}
