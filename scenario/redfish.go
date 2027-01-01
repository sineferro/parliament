// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// request is a Redfish request to nodes, and what each is to answer: status is 0 for any 2xx.
type request struct {
	enclosures   []string
	method, path string
	body         json.RawMessage
	status       int
	at           map[string]any
}

func (a request) do(ctx context.Context, r *run) error {
	return forEach(a.enclosures, func(name string) error {
		what := name + ": " + a.method + " " + a.path + ": "
		wanted := what + "a status of 2xx"
		if a.status != 0 {
			wanted = what + "status " + strconv.Itoa(a.status)
		}
		e := r.cfg.Enclosures[name]
		header := http.Header{}
		if e.User != "" {
			header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(e.User+":"+e.Password)))
		}
		status, got, err := r.redfish(ctx, name, a.method, a.path, header, a.body)
		if err != nil {
			return &Failure{Err: err, Wanted: wanted, Had: "none", again: err != ErrCertificate}
		}
		if status != a.status && (a.status != 0 || status/100 != 2) {
			return &Failure{Err: ErrUnmet, Wanted: wanted, Had: strconv.Itoa(status), again: true}
		}
		if len(a.at) == 0 {
			return nil
		}
		var all any
		if json.Unmarshal(got, &all) != nil {
			return &Failure{Err: ErrUnmet, Wanted: what + "JSON", Had: "none", again: true}
		}
		if pointer, had := differs(all, a.at); had != nil {
			return &Failure{Err: ErrUnmet, Wanted: what + pointer + " is " + text(a.at[pointer]), Had: had.nodes, again: true}
		}
		return nil
	})
}

// noAnswer is the nodes whose BMC is dark.
type noAnswer []string

func (a noAnswer) do(ctx context.Context, r *run) error {
	return forEach(a, func(name string) error {
		status, _, err := r.redfish(ctx, name, http.MethodGet, "/redfish/v1", http.Header{}, nil)
		switch {
		case status != 0:
			return &Failure{Err: ErrUnmet, Wanted: name + ": no answer", Had: "status " + strconv.Itoa(status)}
		case err != ErrNoAnswer:
			return &Failure{Err: err, Wanted: name + ": no answer", Had: "a node that is there"}
		}
		return nil
	})
}

// answersFirst holds that a BMC whose address somebody typed is there at all, or a wrong address would pass for a dark one.
func (a noAnswer) answersFirst(ctx context.Context, r *run) error {
	typed := slices.DeleteFunc(slices.Clone(a), func(name string) bool { return !r.cfg.Enclosures[name].Typed })
	return forEach(typed, func(name string) error {
		if _, _, err := r.redfish(ctx, name, http.MethodGet, "/redfish/v1", http.Header{}, nil); err != nil {
			return &Failure{Err: err, Wanted: name + ": an answer before the first step", Had: "none"}
		}
		return nil
	})
}

// redfish gives ErrNoAnswer for a node that is dark alone. It gives ErrCertificate where the node did answer and the caller's
// client would not have it, and ErrUnclear where what came is no HTTP, or where no connection could be tried.
func (r *run) redfish(ctx context.Context, name, method, path string, header http.Header, body []byte) (int, []byte, error) {
	url := "https://" + r.cfg.Enclosures[name].Redfish + path
	status, got, err := send(ctx, r.cfg.HTTP, r.cfg.Clock, bmcTime, maxBMCAnswer, method, url, header, body)
	var untrusted *tls.CertificateVerificationError
	switch {
	case errors.As(err, &untrusted):
		err = ErrCertificate
	case dark(err):
		err = ErrNoAnswer
	case err != nil && err != ErrTooBig:
		err = ErrUnclear
	}
	return status, got, err
}

// dark says whether a request failed as one does to a BMC without power. A reset shows as EPIPE to who still writes. On one
// network with the BMC its address is a host that cannot be reached, or is down. That a network cannot be reached is the caller's
// own fault.
func dark(err error) bool {
	var timed net.Error
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.EHOSTDOWN) ||
		errors.As(err, &timed) && timed.Timeout()
}

// difference is what is at a pointer in place of what was wanted, as may be said of parliament's answer and of a node's.
type difference struct{ parliaments, nodes string }

// differs is the first pointer, in order, at which doc has not the value wanted.
func differs(doc any, at map[string]any) (string, *difference) {
	for _, pointer := range slices.Sorted(maps.Keys(at)) {
		value, ok := find(doc, pointer)
		if !ok {
			return pointer, &difference{"no such member", "no such member"}
		}
		if value != at[pointer] {
			return pointer, &difference{text(value), "another value"}
		}
	}
	return "", nil
}

var unescape = strings.NewReplacer("~1", "/", "~0", "~")

func find(doc any, pointer string) (any, bool) {
	for part := range strings.SplitSeq(pointer[1:], "/") {
		switch v := doc.(type) {
		case map[string]any:
			member, ok := v[unescape.Replace(part)]
			if !ok {
				return nil, false
			}
			doc = member
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(v) || strconv.Itoa(i) != part {
				return nil, false
			}
			doc = v[i]
		default:
			return nil, false
		}
	}
	return doc, true
}

func text(value any) string {
	switch value.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	}
	b, _ := json.Marshal(value)
	return string(b)
}

// stay follows no redirect, which would take a login and a body to where it says.
func stay(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
