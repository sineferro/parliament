// SPDX-License-Identifier: BSD-3-Clause

package each

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestIn(t *testing.T) {
	got := In(map[string]int{"a": 1, "b": 2}, 1, func(name string, v int) string { return name + strconv.Itoa(v) })
	if want := map[string]string{"a": "a1", "b": "b2"}; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestOf(t *testing.T) {
	odd := errors.New("odd")
	for _, c := range []struct {
		most int
		took time.Duration
	}{{5, time.Second}, {2, 3 * time.Second}} {
		synctest.Test(t, func(t *testing.T) {
			from := time.Now()
			var mu sync.Mutex
			now, peak := 0, 0
			errs := Of([]int{0, 1, 2, 3, 4}, c.most, func(n int) error {
				mu.Lock()
				now++
				peak = max(peak, now)
				mu.Unlock()
				time.Sleep(time.Second)
				mu.Lock()
				now--
				mu.Unlock()
				if n%2 == 1 {
					return odd
				}
				return nil
			})
			if !slices.Equal(errs, []error{nil, odd, nil, odd, nil}) {
				t.Errorf("the errors are %v", errs)
			}
			if took := time.Since(from); took != c.took || peak != c.most {
				t.Errorf("%d at once took %v, want %d and %v", peak, took, c.most, c.took)
			}
		})
	}
}
