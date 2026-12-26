// SPDX-License-Identifier: BSD-3-Clause

package duration

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", 1: "1ns", 190076: "190.076us", -1500: "-1.5us", 5 * time.Millisecond: "5ms",
		10 * time.Second: "10s", 10 * time.Minute: "10m", 20 * time.Hour: "20h",
		-1500 * time.Millisecond: "-1.5s", 90 * time.Second: "1m30s", time.Hour + 30*time.Minute: "1h30m",
		time.Hour + time.Second: "1h0m1s", 50*24*time.Hour - 1: "1199h59m59.999999999s",
	} {
		b, err := json.Marshal(Duration(d))
		if err != nil || string(b) != `"`+want+`"` {
			t.Errorf("%v is %s, %v; want %s", d, b, err, want)
		}
		var again Duration
		if err := json.Unmarshal(b, &again); err != nil || time.Duration(again) != d {
			t.Errorf("%s is read as %v, %v", b, time.Duration(again), err)
		}
	}
	for _, text := range []string{`"1.5"`, `"1 s"`, `"s"`, `"1d"`, `"2562048h"`, `""`, `1.5`, `true`, `{}`, ``} {
		d := Duration(7)
		if err := json.Unmarshal([]byte(text), &d); err == nil || d != 7 {
			t.Errorf("%s is read as %v, %v", text, d, err)
		}
	}
}

func TestMeasured(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0s", 1: "1ms", 190076: "1ms", time.Millisecond: "1ms", 1000001: "2ms",
		-1: "0s", -1500 * time.Microsecond: "-1ms", 100 * time.Millisecond: "100ms", math.MinInt64: "-2562047h47m16.854s"} {
		if got := Measured(d).String(); got != want {
			t.Errorf("%v is told as %s, want %s", d, got, want)
		}
	}
}

func FuzzDuration(f *testing.F) {
	for _, text := range []string{"1h0m0s", "-1.5s", "190.076us", "2562047h47m16.854775807s", "1e3s", "10", ""} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		var d, again Duration
		if d.UnmarshalText([]byte(text)) != nil {
			return
		}
		if err := again.UnmarshalText([]byte(d.String())); err != nil || again != d {
			t.Errorf("%q is written as %s, and that read as %d, %v", text, d, again, err)
		}
	})
}
