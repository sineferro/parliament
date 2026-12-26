// SPDX-License-Identifier: BSD-3-Clause

// Package each does one thing for many at once.
package each

import (
	"maps"
	"slices"
	"sync"
)

// Of runs f for each of all, no more than most at the same time, which is 1 or more, and gives their errors in the order of all.
func Of[T any](all []T, most int, f func(T) error) []error {
	errs := make([]error, len(all))
	slots := make(chan struct{}, most)
	var wg sync.WaitGroup
	for i, v := range all {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			errs[i] = f(v)
		})
	}
	wg.Wait()
	return errs
}

// In is what f gives for each of all by its name, as Of runs it.
func In[T, R any](all map[string]T, most int, f func(name string, v T) R) map[string]R {
	var mu sync.Mutex
	gave := make(map[string]R, len(all))
	Of(slices.Collect(maps.Keys(all)), most, func(name string) error {
		v := f(name, all[name])
		mu.Lock()
		defer mu.Unlock()
		gave[name] = v
		return nil
	})
	return gave
}
