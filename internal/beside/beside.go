// SPDX-License-Identifier: BSD-3-Clause

// Package beside is for a simulator of a part of the site that may run as a program beside parliament: where that is, how it is
// held on to, and the words for why it is not known how it is. It knows nothing of what is simulated.
package beside

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/libhootl/files/secret"
)

// Settings is where a simulator serves its API, as a file of the site has it.
type Settings struct {
	Address   string `yaml:"address"`   // unix:/path, https://host:port, or of loopback http://host:port
	TokenFile string `yaml:"tokenFile"` // of the token that its API takes
	CA        string `yaml:"ca"`        // the file of the CA of its certificate, "" for those of the system
}

const maxCA = 1 << 20

// Arriving is how long of the base clock a simulator has to be there, for a site that cannot begin without it.
const Arriving = 30 * time.Second

// What is wrong with Settings.
var (
	errAddress = errors.New("it is unix:/path, https://host:port, or http://host:port of loopback, as nothing else hides a token")
	errCA      = errors.New("it has no certificate, as PEM")
	errPlain   = errors.New("it is for an address that is https")
)

// SettingError is a key of Settings that is wrong.
type SettingError struct {
	Key string
	Err error
}

func (e *SettingError) Error() string { return e.Key + ": " + e.Err.Error() }
func (e *SettingError) Unwrap() error { return e.Err }

// Check looks at all but the files.
func (s Settings) Check() error {
	u, err := url.Parse(s.Address)
	switch {
	case err != nil:
		return &SettingError{"address", errAddress}
	case u.Scheme == "unix" && filepath.IsAbs(u.Path), u.Scheme == "https" && u.Port() != "",
		u.Scheme == "http" && u.Port() != "" && isLoopback(u.Hostname()):
	default:
		return &SettingError{"address", errAddress}
	}
	if _, err := client.Dial(client.Config{Address: s.Address}); err != nil {
		return &SettingError{"address", errAddress}
	}
	if s.TokenFile == "" {
		return &SettingError{"tokenFile", errors.New("it is missing")}
	}
	if s.CA != "" && u.Scheme != "https" {
		return &SettingError{"ca", errPlain}
	}
	return nil
}

func isLoopback(host string) bool {
	at, err := netip.ParseAddr(host)
	return host == "localhost" || err == nil && at.Zone() == "" && at.IsLoopback()
}

// Access is what Settings say, with what their files have now.
type Access struct {
	Address string
	Token   func() string
	TLS     *tls.Config // nil for none
}

// Read reads the files, whose relative paths are of dir. With insecure it takes a token that others can read, and else gives
// secret.ErrOpen.
func (s Settings) Read(dir string, insecure bool) (Access, error) {
	if err := s.Check(); err != nil {
		return Access{}, err
	}
	in := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return filepath.Join(dir, path)
	}
	token, err := secret.Files{TakeOpen: insecure}.Token(in(s.TokenFile))
	if err != nil {
		return Access{}, &SettingError{"tokenFile", err}
	}
	a := Access{Address: s.Address, Token: func() string { return token }}
	if s.CA != "" {
		pem, err := bounded.File(in(s.CA), maxCA)
		if err != nil {
			return Access{}, &SettingError{"ca", err}
		}
		a.TLS = &tls.Config{RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS12}
		if !a.TLS.RootCAs.AppendCertsFromPEM(pem) {
			return Access{}, &SettingError{"ca", errCA}
		}
	}
	return a, nil
}

// Place is Settings with what their files go by.
type Place struct {
	Settings
	Dir      string // that relative paths are of
	Insecure bool   // takes a token that others can read
}

// Access reads the files, as they may be others by now.
func (p Place) Access() (Access, error) { return p.Read(p.Dir, p.Insecure) }

// The words for why it is not known how a simulator is.
const (
	NoAnswer  = "no-answer"   // it is not there, hangs, or what answers is no API of its kind
	OutOfStep = "out-of-step" // it was told something by another, or began anew
	Free      = "free"        // it has no parent, and so takes no facts
	OtherSite = "other-site"  // it has things that this site has not
	Refused   = "refused"     // it refuses the token, or what it was told
	Split     = "split"       // it runs one part of its networks, and does not tell the others of cables and power

	// Of a part of the site alone.
	OtherFiles  = "other-files"  // it runs with another site file or name, or is cut otherwise
	OtherParent = "other-parent" // another site has it, and was heard just now
)

// Words is all of them for a simulator, and OfPart for a part of the site.
var (
	Words  = []string{Free, NoAnswer, OtherSite, OutOfStep, Refused, Split}
	OfPart = []string{Free, NoAnswer, OtherFiles, OtherParent, OutOfStep, Refused}
)

// ErrRestarted is what a session of Keep ends with where the simulator began anew, and so was told nothing yet.
var ErrRestarted = errors.New("beside: it is another run than before")

// Why is the word for an error.
func Why(err error) string {
	no, refused := errors.AsType[*client.Refusal](err)
	switch {
	case errors.Is(err, ErrRestarted), refused && no.Reason == driven.OutOfStep:
		return OutOfStep
	case refused && no.Reason == driven.Free:
		return Free
	case refused && slices.Contains([]string{OtherSite, OtherFiles, OtherParent, Split}, no.Reason):
		return no.Reason
	case refused, errors.Is(err, secret.ErrOpen), errors.Is(err, secret.ErrToken):
		return Refused
	}
	return NoAnswer
}

// Steps numbers what a parent sends, one thing at a time. It requires that the calls do not overlap.
type Steps struct{ last uint64 }

// Send sends something by the next number. After a refusal as out of step the next number is the one that is expected.
func (s *Steps) Send(send func(number uint64) error) error {
	err := send(s.last + 1)
	if no, is := errors.AsType[*client.Refusal](err); is && no.Reason == driven.OutOfStep && no.Expected > 0 {
		s.last = no.Expected - 1
	} else if err == nil {
		s.last++
	}
	return err
}

// Begin is Send for what says all anew, so that it does not matter what was sent before.
func (s *Steps) Begin(send func(number uint64) error) error {
	err := s.Send(send)
	if no, is := errors.AsType[*client.Refusal](err); is && no.Reason == driven.OutOfStep {
		return s.Send(send)
	}
	return err
}

// Turn is held by one at a time, who may call the simulator meanwhile. So who waits for it can give up.
type Turn chan struct{}

// NewTurn is one that nobody holds.
func NewTurn() Turn { return make(Turn, 1) }

// Take waits for the turn until ctx ends, whose error it gives then.
func (t Turn) Take(ctx context.Context) error {
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Give ends the turn.
func (t Turn) Give() { <-t }

// again is the pause between two sessions.
const again = time.Second

// Keep has one session after another until ctx ends, with a pause between them. A session tells the simulator all anew, and ends
// with why it is not known any more how that is, which lost is told.
func Keep(ctx context.Context, base clock.Clock, session func(context.Context) error, lost func(error)) {
	for ctx.Err() == nil {
		err := session(ctx)
		if ctx.Err() != nil {
			return
		}
		lost(err)
		if clock.Wait(ctx, base, again) != nil {
			return
		}
	}
}

// Together runs the parts of a session until the first ends, and gives its error once all have.
func Together(ctx context.Context, parts ...func(context.Context) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	for _, part := range parts {
		wg.Go(func() {
			err := part(ctx)
			if err == nil {
				err = fmt.Errorf("beside: a part of the session ended: %w", client.ErrNoAnswer)
			}
			cancel(err)
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}
