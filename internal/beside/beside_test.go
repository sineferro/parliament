// SPDX-License-Identifier: BSD-3-Clause

package beside

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/clock"
)

func TestWhy(t *testing.T) {
	no := func(reason string) error { return fmt.Errorf("x: %w", &client.Refusal{Reason: reason}) }
	for _, c := range []struct {
		err  error
		want string
	}{
		{client.ErrNoAnswer, NoAnswer}, {client.ErrNotAPI, NoAnswer}, {context.DeadlineExceeded, NoAnswer},
		{fs.ErrNotExist, NoAnswer},
		{no("out-of-step"), OutOfStep}, {ErrRestarted, OutOfStep}, {no("free"), Free},
		{no("other-site"), OtherSite}, {no("moonlight"), Refused}, {no(""), Refused},
	} {
		if got := Why(c.err); got != c.want {
			t.Errorf("%v: %s, want %s", c.err, got, c.want)
		}
	}
}

// A number is used once, and another parent's numbers are taken over only by what says all anew.
func TestSteps(t *testing.T) {
	var s Steps
	var sent []uint64
	expected := uint64(1)
	send := func(number uint64) error {
		if sent = append(sent, number); number != expected {
			return &client.Refusal{Reason: "out-of-step", Expected: expected}
		}
		expected++
		return nil
	}
	check := func(what string, err error, refused bool, want ...uint64) {
		t.Helper()
		if (err != nil) != refused || !reflect.DeepEqual(sent, want) {
			t.Errorf("%s: %v, sent as %d, want %d", what, err, sent, want)
		}
		sent = nil
	}
	check("the first", s.Send(send), false, 1)
	check("the second", s.Send(send), false, 2)
	gone := errors.New("no answer")
	check("one without an answer", s.Send(func(uint64) error { return gone }), true)
	expected = 9
	check("after another parent", s.Send(send), true, 3)
	expected = 20
	check("all anew", s.Begin(send), false, 9, 20)
	check("the next", s.Begin(send), false, 21)
}

func TestKeep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		first, from := errors.New("the first"), time.Now()
		var lost []error
		sessions := 0
		Keep(ctx, clock.Real(), func(ctx context.Context) error {
			if sessions++; sessions == 2 {
				cancel()
				return ctx.Err()
			}
			return Together(ctx, func(context.Context) error { return first }, func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			})
		}, func(err error) { lost = append(lost, err) })
		if sessions != 2 || time.Since(from) != again || !reflect.DeepEqual(lost, []error{first}) {
			t.Errorf("%d sessions in %v, which were lost by %v", sessions, time.Since(from), lost)
		}
	})
}

// What no client would speak to is found before the site starts.
func TestCheckTakesWhatCanBeAsked(t *testing.T) {
	for address, want := range map[string]bool{
		"https://h:8450": true, "https://h:8450/": true, "http://localhost:8450": true, "http://127.0.0.1:1": true,
		"unix:/s":       true,
		"https://:8450": false, "https://me:pw@h:8450": false, "https://h:8450/v0": false, "https://h:8450?x=1": false,
		"https://h": false, "http://h:8450": false, "unix:s": false,
	} {
		err := Settings{Address: address, TokenFile: "t"}.Check()
		if no, is := errors.AsType[*SettingError](err); (err == nil) != want || is && no.Key != "address" {
			t.Errorf("%s: %v", address, err)
		}
	}
}
