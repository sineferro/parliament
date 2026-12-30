// SPDX-License-Identifier: BSD-3-Clause

package nodeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/bounded"
)

var (
	// ErrAddress is an operator address in neither of the forms that Dial takes.
	ErrAddress = errors.New("nodeapi: an operator address is host:port or unix:/path")
	// ErrNoAct is an act that the node's API does not have. Nothing was asked of the node's machine.
	ErrNoAct = errors.New("nodeapi: the node has no such act")
	// ErrTooOld is a node whose tyto lacks one of these calls, or the seed or More in Changes.
	ErrTooOld = errors.New("nodeapi: the node's tyto is too old, and v0.16.1 is needed: it has no " + MachineLinks + ", no " +
		SnapshotTake + ", no " + MachineIdentity + ", no " + RestoreCheck +
		", or no seed or 'more' with the changes of its machine")
	// ErrBody is an act whose body or instant has no JSON form. Nothing was sent.
	ErrBody = errors.New("nodeapi: the act cannot be written as JSON")
)

const (
	defaultLimit = 10 * time.Second
	// MaxAnswer is the most bytes of an answer, and so of a node's snapshot.
	MaxAnswer = 16 << 20
	// keptOpen is how many connections to a node stay open between requests: no fewer than the acts that are sent to it side by
	// side, as opening one anew takes a part of the time that an act has to come in.
	keptOpen = 16
)

// operation is where the API takes a request.
type operation struct{ method, path string }

var (
	getStatus           = operation{http.MethodGet, "/admin/v1/status"}
	getClock            = operation{http.MethodGet, "/admin/v1/clock"}
	getMachine          = operation{http.MethodGet, "/admin/v1/machine"}
	getMachineChanges   = operation{http.MethodGet, "/admin/v1/machine/changes"}
	getControllerClocks = operation{http.MethodGet, "/admin/v1/controller/clocks"}
	getSchedule         = operation{http.MethodGet, "/admin/v1/schedule"}
	addSchedule         = operation{http.MethodPost, "/admin/v1/schedule/add"}
	clearSchedule       = operation{http.MethodPost, "/admin/v1/schedule/clear"}
	getSnapshot         = operation{http.MethodGet, "/admin/v1/snapshot"}
	getTaken            = operation{http.MethodGet, "/admin/v1/snapshot/taken"}
	restoreSnapshot     = operation{http.MethodPost, "/admin/v1/restore"}
	checkRestore        = operation{http.MethodPost, "/admin/v1/restore/check"}
	getDocument         = operation{http.MethodGet, "/admin/v1/openapi.json"}
)

// Client is a Node over HTTP. A call whose context has no deadline gets one of ten seconds.
type Client struct {
	// Reader is the token of ReadAsReader, "" for none, asked for as Dial's is, with the context of the call. It is set before
	// the first request, or stays nil.
	Reader func(context.Context) string

	host      string
	token     func() string
	transport http.RoundTripper
	clock     clock.Clock

	reading chan struct{}    // held while known is read or written, so that a caller can give up its wait
	known   map[string]known // by operation id, nil until the node's document is read
}

var _ Node = (*Client)(nil)

// Dial is a client of the node whose operator API is at address, host:port or unix:/path. It does not connect yet. The token may
// be another by the next request: it is asked for at each, from many goroutines.
func Dial(address string, token func() string) (*Client, error) {
	host, transport, err := Transport(address)
	if err != nil {
		return nil, err
	}
	return &Client{host: host, token: token, transport: transport, clock: clock.Real(), reading: make(chan struct{}, 1)}, nil
}

// Close ends the connections that no request uses.
func (c *Client) Close() { (&http.Client{Transport: c.transport}).CloseIdleConnections() }

// Transport reaches the operator API at address, in either form that Dial takes, whatever a request names. The host is for the
// requests' URLs.
func Transport(address string) (host string, t *http.Transport, err error) {
	network, target, host := "tcp", address, address
	if path, ok := strings.CutPrefix(address, "unix:"); ok {
		if !strings.HasPrefix(path, "/") {
			return "", nil, ErrAddress
		}
		network, target, host = "unix", path, "localhost"
	} else if h, port, err := net.SplitHostPort(address); err != nil || h == "" {
		return "", nil, ErrAddress
	} else if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", nil, ErrAddress
	}
	return host, &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, target)
		},
		IdleConnTimeout:     90 * time.Second,
		MaxIdleConnsPerHost: keptOpen,
	}, nil
}

// In the wire types a pointer is a member that an answer must have. One that an old tyto lacks is
// for the caller to see. A list may be null, which is an empty one.
type (
	statusWire struct {
		Seed     string           `json:"seed"`
		Validity *json.RawMessage `json:"runValidity"`
		Roost    string           `json:"roostDigest"`
		Captures []captureWire    `json:"captures"`
	}
	captureWire struct {
		Name   *string `json:"name"`
		Digest *string `json:"digest"`
	}
	clockWire struct {
		Now   *time.Time `json:"now"`
		Scale *float64   `json:"scale"`
	}
	machineWire struct {
		Now   *time.Time  `json:"now"`
		Life  *int        `json:"life"`
		Seq   *uint64     `json:"seq"`
		State []valueWire `json:"state"`
	}
	valueWire struct {
		Key      *string `json:"key"`
		Value    string  `json:"value"`
		Validity string  `json:"validity"`
	}
	changesWire struct {
		Now     *time.Time   `json:"now"`
		Life    *int         `json:"life"`
		Seq     *uint64      `json:"seq"`
		Whole   *bool        `json:"whole"`
		More    *bool        `json:"more" lacking:"old"`
		Seed    string       `json:"seed"`
		Changes []changeWire `json:"changes"`
	}
	changeWire struct {
		Seq      *uint64    `json:"seq"`
		At       *time.Time `json:"at"`
		Key      *string    `json:"key"`
		Value    string     `json:"value"`
		Validity string     `json:"validity"`
		Gone     bool       `json:"gone"`
	}
	controllerClockWire struct {
		Controller *string   `json:"controller"`
		Now        time.Time `json:"now"`
		Reason     string    `json:"reason"`
	}
	scheduleWire struct {
		Entries []entryWire `json:"entries"`
	}
	entryWire struct {
		ID     *int       `json:"id"`
		Act    *string    `json:"act"`
		Due    *time.Time `json:"due"`
		State  *string    `json:"state"`
		At     time.Time  `json:"at"`
		Status int        `json:"status"`
		Reason string     `json:"reason"`
	}
	addWire struct {
		At   time.Time       `json:"at"`
		Act  string          `json:"act"`
		Body json.RawMessage `json:"body"`
	}
	addedWire struct {
		ID  *int       `json:"id"`
		Due *time.Time `json:"due"`
	}
	clearWire struct {
		ID int `json:"id"`
	}
	reasonWire struct {
		Reason string `json:"reason"`
	}
	documentWire struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
)

// Suits is ErrTooOld for a node that lacks a call that every site needs. It reads the node's document anew, as the next run of a
// node may be of another tyto.
func (c *Client) Suits(ctx context.Context) error {
	return c.within(ctx, func(ctx context.Context) error {
		all, err := c.operations(ctx, true)
		for _, id := range []string{MachineLinks, SnapshotTake, MachineIdentity, RestoreCheck} {
			if op, ok := all[id]; err == nil && (!ok || op.method == http.MethodGet) {
				err = ErrTooOld
			}
		}
		return err
	})
}

// Status is what the node says of itself.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var w statusWire
	if err := c.call(ctx, getStatus, "", nil, &w); err != nil {
		return Status{}, err
	}
	if !isObject(*w.Validity) {
		return Status{}, errNotAPI
	}
	s := Status{Seed: w.Seed, Validity: *w.Validity, Roost: w.Roost}
	for _, c := range w.Captures {
		if s.Captures == nil {
			s.Captures = map[string]string{}
		}
		s.Captures[*c.Name] = *c.Digest
	}
	return s, nil
}

// Clock is the node's clock.
func (c *Client) Clock(ctx context.Context) (Clock, error) {
	var w clockWire
	if err := c.call(ctx, getClock, "", nil, &w); err != nil {
		return Clock{}, err
	}
	return Clock{Now: *w.Now, Scale: *w.Scale}, nil
}

// Machine is everything that the node's machine holds.
func (c *Client) Machine(ctx context.Context) (Machine, error) {
	var w machineWire
	if err := c.call(ctx, getMachine, "", nil, &w); err != nil {
		return Machine{}, err
	}
	m := Machine{Now: *w.Now, Life: *w.Life, Seq: *w.Seq, State: make(map[string]Value, len(w.State))}
	for _, v := range w.State {
		m.State[*v.Key] = Value{Text: v.Value, Validity: v.Validity}
	}
	return m, nil
}

// Changes is what changed in the machine after the change numbered after.
func (c *Client) Changes(ctx context.Context, after uint64) (Changes, error) {
	var w changesWire
	if err := c.call(ctx, getMachineChanges, "after="+strconv.FormatUint(after, 10), nil, &w); err != nil {
		return Changes{}, err
	}
	if w.Seed == "" || w.More == nil { // a new run would go unnoticed, or that there is more to read
		return Changes{}, ErrTooOld
	}
	out := Changes{Now: *w.Now, Life: *w.Life, Seq: *w.Seq, Whole: *w.Whole, More: *w.More, Seed: w.Seed}
	for _, v := range w.Changes {
		out.Changes = append(out.Changes, Change{
			Seq: *v.Seq, At: *v.At, Key: *v.Key, Value: Value{Text: v.Value, Validity: v.Validity}, Gone: v.Gone,
		})
	}
	return out, nil
}

// ControllerClocks is the date that each controller shows, or why it shows none. A node that has none to give refuses, or gives
// an empty list.
func (c *Client) ControllerClocks(ctx context.Context) ([]ControllerClock, error) {
	var w []controllerClockWire
	if err := c.call(ctx, getControllerClocks, "", nil, &w); err != nil {
		return nil, err
	}
	return clocksOf(w)
}

// ControllerClocksAsReader is ControllerClocks as ReadAsReader reads them.
func (c *Client) ControllerClocksAsReader(ctx context.Context) ([]ControllerClock, error) {
	token, err := c.readToken(ctx)
	if err != nil {
		return nil, err
	}
	var w []controllerClockWire
	if err := c.within(ctx, func(ctx context.Context) error {
		return c.askAsReader(ctx, token, getControllerClocks, "", nil, &w)
	}); err != nil {
		return nil, err
	}
	return clocksOf(w)
}

func clocksOf(w []controllerClockWire) (out []ControllerClock, err error) {
	for _, v := range w {
		switch {
		case v.Reason != "":
			v.Now = time.Time{}
		case v.Now.IsZero():
			return nil, errNotAPI
		}
		out = append(out, ControllerClock{Controller: *v.Controller, Now: v.Now, Reason: v.Reason})
	}
	return out, nil
}

// Do has the node do an act now. One that the node's API does not have is ErrNoAct.
func (c *Client) Do(ctx context.Context, a Act) error {
	_, err := c.do(ctx, a, false)
	return err
}

// DoAnswered is Do for an act that Answers, and gives the answer as the node wrote it.
func (c *Client) DoAnswered(ctx context.Context, a Act) (json.RawMessage, error) {
	return c.do(ctx, a, true)
}

func (c *Client) do(ctx context.Context, a Act, answered bool) (answer json.RawMessage, err error) {
	body, err := bodyOf(a)
	if err != nil {
		return nil, err
	}
	var out any
	if answered {
		out = &answer
	}
	err = c.within(ctx, func(ctx context.Context) error {
		op, err := c.operation(ctx, a.Name)
		if err != nil {
			return err
		}
		if op.method == http.MethodGet {
			return ErrNoAct
		}
		return c.send(ctx, op.operation, "", body, out)
	})
	return answer, err
}

// Answers says whether an act is answered with more than that it was done.
func (c *Client) Answers(ctx context.Context, act string) (answers bool, err error) {
	err = c.within(ctx, func(ctx context.Context) error {
		op, err := c.operation(ctx, act)
		if err == nil && op.method == http.MethodGet {
			err = ErrNoAct
		}
		answers = err == nil && op.answers
		return err
	})
	return answers, err
}

// Read is the answer to a read by its operation id, as the node wrote it. One that the node's API does not have is ErrNoAct.
func (c *Client) Read(ctx context.Context, id, query string) (json.RawMessage, error) {
	return c.read(ctx, id, func(ctx context.Context, op operation, out any) error {
		return c.send(ctx, op, query, nil, out)
	})
}

// ReadAsReader is Read by the token of Reader. A node that does not take that is ErrToken.
func (c *Client) ReadAsReader(ctx context.Context, id, query string) (json.RawMessage, error) {
	token, err := c.readToken(ctx)
	if err != nil {
		return nil, err
	}
	return c.read(ctx, id, func(ctx context.Context, op operation, out any) error {
		return c.askAsReader(ctx, token, op, query, nil, out)
	})
}

// QuestionAsReader asks by the token of Reader, as ReadAsReader does.
func (c *Client) QuestionAsReader(ctx context.Context, body json.RawMessage) (answer json.RawMessage, err error) {
	token, err := c.readToken(ctx)
	if err != nil {
		return nil, err
	}
	err = c.within(ctx, func(ctx context.Context) error {
		op, err := c.operation(ctx, Question)
		if err != nil {
			return err
		}
		return c.askAsReader(ctx, token, op.operation, "", body, &answer)
	})
	return answer, err
}

func (c *Client) readToken(ctx context.Context) (string, error) {
	if c.Reader != nil {
		if token := c.Reader(ctx); token != "" {
			return token, nil
		}
	}
	return "", ErrNoReadToken
}

func (c *Client) askAsReader(ctx context.Context, token string, op operation, query string, body []byte, out any) error {
	status, got, err := c.ask(ctx, token, op, query, body)
	switch {
	case err != nil:
		return err
	case status == http.StatusForbidden:
		return refusal(status, got)
	}
	return answer(status, got, out)
}

func (c *Client) read(ctx context.Context, id string, send func(context.Context, operation, any) error) (
	answer json.RawMessage, err error) {
	err = c.within(ctx, func(ctx context.Context) error {
		op, err := c.operation(ctx, id)
		if err != nil {
			return err
		}
		if op.method != http.MethodGet {
			return ErrNoAct
		}
		return send(ctx, op.operation, &answer)
	})
	return answer, err
}

// Schedule has the node do a at an instant of its clock. The entry has its id, act and due, and no state: one that was due
// already may be done.
func (c *Client) Schedule(ctx context.Context, at time.Time, a Act) (Entry, error) {
	body, err := bodyOf(a)
	if err != nil {
		return Entry{}, err
	}
	var w addedWire
	if err := c.call(ctx, addSchedule, "", addWire{At: at, Act: a.Name, Body: body}, &w); err != nil {
		return Entry{}, err
	}
	return Entry{ID: *w.ID, Act: a.Name, Due: *w.Due}, nil
}

// Entries is the node's schedule, with the entries done of late.
func (c *Client) Entries(ctx context.Context) ([]Entry, error) {
	var w scheduleWire
	if err := c.call(ctx, getSchedule, "", nil, &w); err != nil {
		return nil, err
	}
	var out []Entry
	for _, v := range w.Entries {
		out = append(out, Entry{
			ID: *v.ID, Act: *v.Act, Due: *v.Due, State: *v.State, At: v.At, Status: v.Status, Reason: word(v.Reason),
		})
	}
	return out, nil
}

// Cancel takes a pending entry off the node's schedule.
func (c *Client) Cancel(ctx context.Context, id int) error {
	return c.call(ctx, clearSchedule, "", clearWire{ID: id}, nil)
}

// Snapshot is the state of the node's machine and controllers.
func (c *Client) Snapshot(ctx context.Context) (json.RawMessage, error) {
	return c.snapshot(ctx, getSnapshot, "")
}

// Taken is the snapshot that the node took last, by its name.
func (c *Client) Taken(ctx context.Context, name string) (json.RawMessage, error) {
	return c.snapshot(ctx, getTaken, url.Values{"name": {name}}.Encode())
}

// snapshot looks at no more than that it is an object: what is in it is the node's own. Anything else would be found out only as
// it is to be restored.
func (c *Client) snapshot(ctx context.Context, op operation, query string) (json.RawMessage, error) {
	var out json.RawMessage
	if err := c.call(ctx, op, query, nil, &out); err != nil {
		return nil, err
	}
	if !isObject(out) {
		return nil, errNotAPI
	}
	return out, nil
}

func isObject(value json.RawMessage) bool { return value[0] == '{' }

// Restorable says whether the node would take a snapshot.
func (c *Client) Restorable(ctx context.Context, snapshot json.RawMessage) error {
	return c.within(ctx, func(ctx context.Context) error { return c.send(ctx, checkRestore, "", snapshot, nil) })
}

// Restore makes a snapshot the node's state.
func (c *Client) Restore(ctx context.Context, snapshot json.RawMessage) error {
	return c.within(ctx, func(ctx context.Context) error { return c.send(ctx, restoreSnapshot, "", snapshot, nil) })
}

// bodyOf is an act's body as the API takes it, which is always an object.
func bodyOf(a Act) (json.RawMessage, error) {
	body, err := json.Marshal(a.Body)
	if err != nil {
		return nil, ErrBody
	}
	if string(body) == "null" {
		return json.RawMessage("{}"), nil
	}
	return body, nil
}

// known is an operation of the node's document.
type known struct {
	operation
	answers bool // with a body where it was done
}

// operation is where the node takes the operation of an id.
func (c *Client) operation(ctx context.Context, id string) (known, error) {
	all, err := c.operations(ctx, false)
	op, ok := all[id]
	if err == nil && !ok {
		err = ErrNoAct
	}
	return op, err
}

// operations is what the node's document has, by operation id, as it was last read, or read anew.
func (c *Client) operations(ctx context.Context, anew bool) (map[string]known, error) {
	select {
	case c.reading <- struct{}{}:
		defer func() { <-c.reading }()
	case <-ctx.Done():
		return nil, errLate
	}
	if c.known != nil && !anew {
		return c.known, nil
	}
	var w documentWire
	if err := c.send(ctx, getDocument, "", nil, &w); err != nil {
		return nil, err
	}
	all := operationsOf(w)
	if len(all) == 0 {
		return nil, errNotAPI
	}
	c.known = all
	return all, nil
}

// operationsOf is every operation of a document. A path also has members that are none.
func operationsOf(w documentWire) map[string]known {
	all := map[string]known{}
	for path, item := range w.Paths {
		for method, raw := range item {
			var op struct {
				ID        string                     `json:"operationId"`
				Responses map[string]json.RawMessage `json:"responses"`
			}
			if json.Unmarshal(raw, &op) != nil || op.ID == "" {
				continue
			}
			_, answers := op.Responses["200"]
			all[op.ID] = known{operation{strings.ToUpper(method), path}, answers}
		}
	}
	return all
}

func (c *Client) call(ctx context.Context, op operation, query string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return ErrBody
		}
	}
	return c.within(ctx, func(ctx context.Context) error { return c.send(ctx, op, query, body, out) })
}

// within runs f with a deadline. Only the caller's own context tells a cancelled call from one that ran out of time.
func (c *Client) within(caller context.Context, f func(context.Context) error) error {
	ctx := caller
	if _, ok := caller.Deadline(); !ok {
		limited, cancel := clock.WithTimeout(caller, c.clock, defaultLimit)
		defer cancel()
		ctx = limited
	}
	err := f(ctx)
	if errors.Is(err, ErrNoAnswer) && errors.Is(caller.Err(), context.Canceled) {
		return context.Canceled
	}
	return err
}

func (c *Client) send(ctx context.Context, op operation, query string, body []byte, out any) error {
	status, got, err := c.ask(ctx, c.token(), op, query, body)
	if err != nil {
		return err
	}
	return answer(status, got, out)
}

// ask gives the status and the body of what the node answers to a token.
func (c *Client) ask(ctx context.Context, token string, op operation, query string, body []byte) (int, []byte, error) {
	u := url.URL{Scheme: "http", Host: c.host, Path: op.path, RawQuery: query}
	req, err := http.NewRequestWithContext(ctx, op.method, u.String(), bytes.NewReader(body))
	if err != nil { // the method is of the node's document
		return 0, nil, errNotAPI
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// The transport and no http.Client: a redirect is no answer of this API.
	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return 0, nil, unanswered(ctx, err)
	}
	defer resp.Body.Close()
	got, err := bounded.Read(resp.Body, MaxAnswer)
	if errors.Is(err, bounded.ErrTooLong) {
		return 0, nil, ErrTooBig
	} else if err != nil {
		return 0, nil, unanswered(ctx, err)
	}
	return resp.StatusCode, got, nil
}

// unanswered is why a request got no answer, without the text of err, which may have the node's own words.
func unanswered(ctx context.Context, err error) error {
	var on *net.OpError
	switch {
	case ctx.Err() != nil:
		return errLate
	case errors.As(err, &on) && on.Op == "dial":
		return fmt.Errorf("%w: %w", errUnreachable, on.Err) // the words of this computer, or of its resolver
	}
	return ErrNoAnswer
}

// answer reads what a node answered into out, nil for an answer that nobody reads.
func answer(status int, body []byte, out any) error {
	switch {
	case status >= 200 && status < 300:
		if out != nil && (json.Unmarshal(body, out) != nil || !complete(reflect.ValueOf(out).Elem())) {
			return errNotAPI
		}
		return nil
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return ErrToken
	case status >= 400:
		if no := refusal(status, body); no.Reason != "" || status < 500 {
			return no
		}
	}
	return errNotAPI
}

func refusal(status int, body []byte) *Refusal {
	var w reasonWire
	_ = json.Unmarshal(body, &w)
	return &Refusal{Status: status, Reason: word(w.Reason)}
}

var reasonWord = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// word is a reason that the API could give, and "" for any other text.
func word(reason string) string {
	if reasonWord.MatchString(reason) {
		return reason
	}
	return ""
}

// complete says whether a decoded wire value has every member that it must have.
func complete(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer:
		return !v.IsNil()
	case reflect.Slice:
		if v.Type() == reflect.TypeFor[json.RawMessage]() {
			return true
		}
		for i := range v.Len() {
			if !complete(v.Index(i)) {
				return false
			}
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return true
		}
		for i := range v.NumField() {
			if v.Type().Field(i).Tag.Get("lacking") == "" && !complete(v.Field(i)) {
				return false
			}
		}
	}
	return true
}
