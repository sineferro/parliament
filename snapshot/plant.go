// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"errors"
)

// Plant is what works out the power and the heat of the site. ErrAway is that it may run beside the site, and does not answer.
// Each call is over with its ctx.
type Plant interface {
	// Save gives its state at this instant, nil for none. The site's acts wait for it, so it is over with ctx.
	Save(ctx context.Context) ([]byte, error)
	// Suits gives why it cannot become a state, nil for that of a site without one.
	Suits(ctx context.Context, state []byte) error
	// Become gives it a state that Suits. undo has it as before. After an error, or an undo that came to nothing in time, it is
	// as before, or is made so once it answers.
	Become(ctx context.Context, state []byte) (undo func(context.Context), err error)
}

// bare is a site without one.
type bare struct{}

var errBare = errors.New("snapshot: the site has no plant")

func (bare) Save(context.Context) ([]byte, error) { return nil, nil }
func (bare) Suits(_ context.Context, state []byte) error {
	if state != nil {
		return errBare
	}
	return nil
}
func (bare) Become(context.Context, []byte) (undo func(context.Context), err error) {
	return func(context.Context) {}, nil
}
