// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

const (
	adminsOwn = "the-token-of-the-admin"
	one, two  = "the-first-of-the-readers", "the-second-of-the-readers"
)

func many(n int) (text string, all []string) {
	for i := range n {
		all = append(all, fmt.Sprintf("a-token-of-a-reader-%02d", i))
	}
	return strings.Join(all, "\n"), all
}

func TestReadTokensIn(t *testing.T) {
	most, all := many(maxReadTokens)
	for _, c := range []struct {
		name, text string
		want       []string
		wrong      string
	}{
		{"none", "", nil, ""},
		{"several", one + "\n" + two + "\n", []string{one, two}, ""},
		{"without a last end of line, and with spaces", " " + one + "\t\r\n\n" + two, []string{one, two}, ""},
		{"with comments", "# of the wall\n" + one + "\n  # " + two + "\n", []string{one}, ""},
		{"as many as there may be", most, all, ""},
		{"one more", "\n" + most + "\n" + one, nil, "line 66 is one token more than 64"},
		{"a short one", "#\nshort-by-one-ch", nil, "line 2: a token has at least 16 characters, and no space"},
		{"a comment behind one", one + " # of the wall", nil, "line 1: a token has at least 16 characters, and no space"},
		{"the admin's", one + "\n" + adminsOwn, nil, "line 2 is the token that may do everything"},
		{"one twice", one + "\n" + two + "\n" + one, nil, "line 3 has a token that an earlier line has"},
		{"no text", one + "\x00", nil, "line 1: a token has at least 16 characters, and no space"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := readTokensIn([]byte(c.text), adminsOwn)
			said := ""
			if err != nil {
				said = err.Error()
			}
			if !slices.Equal(got, c.want) || said != c.wrong {
				t.Errorf("%q, %q; want %q, %q", got, said, c.want, c.wrong)
			}
		})
	}
}

var fixed = regexp.MustCompile(`^line [0-9]+(: a token has at least 16 characters, and no space| is the token that may do ` +
	`everything| has a token that an earlier line has| is one token more than 64)$`)

func FuzzReadTokens(f *testing.F) {
	most, _ := many(maxReadTokens + 1)
	for _, text := range []string{"", one + "\n#\n" + two, one + "\r\n" + one, adminsOwn, most, "\x00\xff", "short"} {
		f.Add([]byte(text))
	}
	f.Fuzz(func(t *testing.T, file []byte) {
		all, err := readTokensIn(file, adminsOwn)
		if err != nil {
			if !fixed.MatchString(err.Error()) {
				t.Errorf("the error is %q, which may quote the file", err)
			}
			if all != nil {
				t.Errorf("with an error it gives %q", all)
			}
			return
		}
		seen := map[string]bool{adminsOwn: true}
		for _, token := range all {
			if seen[token] || checkToken(token) != nil || token[0] == '#' || !bytes.Contains(file, []byte(token)) {
				t.Errorf("it gives %q", token)
			}
			seen[token] = true
		}
		if len(all) > maxReadTokens {
			t.Errorf("it gives %d", len(all))
		}
	})
}

func TestReadTokensOfAFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte(text), mode)
		return path
	}
	open, large := write("open", one, 0o644), write("large", one+strings.Repeat("\n", maxReadFile), 0o600)
	for _, c := range []struct {
		path     string
		insecure bool
		want     []string
		err      error
	}{
		{write("closed", one, 0o600), false, []string{one}, nil},
		{open, false, nil, ErrOpen}, {open, true, []string{one}, nil},
		{large, false, nil, ErrReadTokens}, {dir, false, nil, ErrReadTokens},
		{filepath.Join(dir, "none"), false, nil, fs.ErrNotExist},
		{write("wrong", "short", 0o600), false, nil, ErrReadTokens},
	} {
		if got, err := readTokens(c.path, c.insecure, adminsOwn); !slices.Equal(got, c.want) || !errors.Is(err, c.err) {
			t.Errorf("%s gave %q, %v; want %q, %v", filepath.Base(c.path), got, err, c.want, c.err)
		}
	}
}

func TestWhatIsReadAgain(t *testing.T) {
	var log bytes.Buffer
	var next string
	var wrong error
	k := &reread[string]{what: "they", log: slog.New(slog.NewTextHandler(&log, nil)),
		read: func() (string, error) { return next, wrong }}
	is := func(want string, told int) {
		t.Helper()
		if got := k.now(); got != want || strings.Count(log.String(), "they stay as they were") != told {
			t.Errorf("it is %q, want %q and told %d times:\n%s", got, want, told, log.String())
		}
	}
	next = "a"
	is("a", 0)
	next, wrong = "", errors.New("first")
	var all sync.WaitGroup // as requests do
	for range 8 {
		all.Go(func() { k.now() })
	}
	all.Wait()
	is("a", 1)
	wrong = errors.New("second")
	is("a", 2)
	next, wrong = "", nil
	is("", 2)
	wrong = errors.New("second")
	is("", 3)
}

// One request has one read of the file, whatever number of nodes it is of, and the next has its own.
func TestTheAttachedReadersOfARequest(t *testing.T) {
	var reads atomic.Int32
	s := &running{attachedReaders: &reread[map[string]string]{read: func() (map[string]string, error) {
		return map[string]string{"a": fmt.Sprint(reads.Add(1))}, nil
	}}}
	for n := range int32(3) {
		ctx := s.forReader(t.Context())
		if reads.Load() != n {
			t.Error("a request that asks no node reads the file")
		}
		var all sync.WaitGroup
		for range 20 {
			all.Go(func() {
				if got := s.readersIn(ctx)["a"]; got != fmt.Sprint(n+1) {
					t.Errorf("request %d has %q", n+1, got)
				}
			})
		}
		all.Wait()
	}
	if s.readersIn(t.Context()); reads.Load() != 4 {
		t.Errorf("the file was read %d times, want 4", reads.Load())
	}
}

// replace is how a file changes in one step.
func replace(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.WriteFile(path+".new", []byte(text), 0o600), os.Rename(path+".new", path)); err != nil {
		t.Fatal(err)
	}
}

// A reader's read goes to an attached node by the token that the file has for it then, and never by the admin's.
func TestAReaderReadsAnAttachedNode(t *testing.T) {
	const itsOwn, nodeReader, later = "a-token-of-the-node", "a-node-token-to-read", "a-later-token-to-read"
	n := serveNode(t, fake.Config{Seed: "a-seed"})
	cfg := attaching(t, n)
	var mu sync.Mutex
	right := nodeReader
	guarded := filepath.Join(shortDir(t), "guarded")
	l, err := net.Listen("unix", guarded)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		reads := token == right
		mu.Unlock()
		switch {
		case reads && strings.HasSuffix(r.URL.Path, "/schedule"):
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"reason":"read-only"}`))
		case reads || token == itsOwn:
			n.ServeHTTP(w, r)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	cfg.Fleet.Site.Enclosures["a"] = site.Enclosure{Kind: "k", Attach: "unix:" + guarded, BMC: site.BMC{Redfish: "h:1"}}
	cfg.ReadTokenFile = filepath.Join(shortDir(t), "readers")
	replace(t, cfg.ReadTokenFile, one+"\n"+two+"\n")
	var logged buffer
	cfg.Log = slog.New(slog.NewTextHandler(&logged, nil))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	err = Run(ctx, cfg, func(r Ready) {
		defer stop()
		reader := func(token string) Ready {
			file := filepath.Join(shortDir(t), "token")
			replace(t, file, token)
			return Ready{API: r.API, TokenFile: file}
		}
		first, second := reader(one), reader(two)
		asked := func(of Ready, method, path string, code int, has string) {
			t.Helper()
			got, b, err := request(t.Context(), of, method, path, "{}")
			if err != nil || got != code || !strings.Contains(string(b), has) {
				t.Errorf("%s %s answered %d %s, %v; want %d with %s", method, path, got, b, err, code, has)
			}
		}
		const read = "operator/status?enclosure=a"
		asked(r, "GET", read, 200, "a-seed")
		asked(first, "GET", read, 409, "no-read-token")
		asked(first, "GET", "controller/clocks", 200, "no-read-token")

		replace(t, cfg.AttachTokens, "a: {token: "+itsOwn+", readToken: "+nodeReader+"}")
		asked(first, "GET", read, 200, "{")
		asked(first, "GET", "operator/schedule?enclosure=a", 403, "read-only") // which the admin's is not
		mu.Lock()
		right = later
		mu.Unlock()
		asked(first, "GET", read, 502, "read-token-refused")
		replace(t, cfg.AttachTokens, "a: {token: "+itsOwn+", readToken: "+later+"}")
		asked(first, "GET", read, 200, "{")
		replace(t, cfg.AttachTokens, "a: [")
		asked(first, "GET", read, 200, "{") // by the last that was good

		asked(first, "POST", "clock/scale", 403, "read-only")
		replace(t, cfg.ReadTokenFile, "# "+one+"\n"+two+"\n")
		asked(first, "GET", "status", 401, "")
		asked(second, "GET", "status", 200, "demo")
		replace(t, cfg.ReadTokenFile, "short\n")
		asked(second, "GET", "status", 200, "demo")
		asked(first, "GET", "status", 401, "")
		os.Remove(cfg.ReadTokenFile)
		asked(second, "GET", "status", 200, "demo")
		replace(t, cfg.ReadTokenFile, "")
		asked(second, "GET", "status", 401, "")
		asked(r, "GET", "status", 200, "demo")
	})
	if err != nil {
		t.Error(err)
	}
	text := logged.String()
	for _, secret := range []string{one, two, itsOwn, nodeReader, later, "short"} {
		if strings.Contains(text, secret) {
			t.Errorf("it logged %q:\n%s", secret, text)
		}
	}
	if n := strings.Count(text, "the tokens that may only read stay as they were"); n != 2 {
		t.Errorf("it told %d times of the file:\n%s", n, text)
	}
}

func TestReadTokensThatAreWrongAtTheStart(t *testing.T) {
	cfg := attaching(t, serveNode(t, fake.Config{}))
	cfg.ReadTokenFile = filepath.Join(shortDir(t), "readers")
	token := filepath.Join(shortDir(t), "token")
	cfg.TokenFile = token
	replace(t, token, adminsOwn)
	replace(t, cfg.ReadTokenFile, adminsOwn)
	err := Run(t.Context(), cfg, func(Ready) { t.Error("it came up") })
	if !errors.Is(err, ErrReadTokens) || strings.Contains(err.Error(), adminsOwn) {
		t.Errorf("it gave %v", err)
	}
}
