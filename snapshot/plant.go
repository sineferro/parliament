// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import "encoding/json"

// Plant is what works out the power and the heat of the site.
type Plant interface {
	// Save gives its state at this instant.
	Save() json.RawMessage
	// Suits says whether a state is one that it can have.
	Suits(state json.RawMessage) bool
	// Become gives it a state that Suits. undo has it as before.
	Become(state json.RawMessage) (undo func())
}

// bare is a site without one.
type bare struct{}

func (bare) Save() json.RawMessage                { return nil }
func (bare) Suits(state json.RawMessage) bool     { return len(state) == 0 }
func (bare) Become(json.RawMessage) (undo func()) { return func() {} }
