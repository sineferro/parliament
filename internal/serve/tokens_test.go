// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/files/reread"
	"github.com/sineferro/libhootl/files/secret"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

const (
	adminsOwn = "the-token-of-the-admin"
	one, two  = "the-first-of-the-readers", "the-second-of-the-readers"
)

// One request has one read of the file, whatever number of nodes it is of, and the next has its own.
func TestTheAttachedReadersOfARequest(t *testing.T) {
	t.Parallel()
	var reads atomic.Int32
	kept, err := reread.New(func() (map[string]string, error) {
		return map[string]string{"a": fmt.Sprint(reads.Add(1) - 1)}, nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &running{attachedReaders: kept}
	for n := range int32(3) {
		ctx := s.forReader(t.Context())
		if reads.Load() != n+1 {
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
	if s.readersIn(t.Context()); reads.Load() != 5 {
		t.Errorf("the file was read %d times, want 5", reads.Load())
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
	t.Parallel()
	const itsOwn, nodeReader, later = "a-token-of-the-node", "a-node-token-to-read", "a-later-token-to-read"
	n := serveNode(t, fake.Config{Seed: "a-seed"})
	cfg := attaching(t, n)
	var mu sync.Mutex
	right := nodeReader
	guarded := filepath.Join(isolate.SocketDir(t), "guarded")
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
	cfg.ReadTokenFile = filepath.Join(isolate.SocketDir(t), "readers")
	replace(t, cfg.ReadTokenFile, one+"\n"+two+"\n")
	var logged await.Output
	cfg.Log = slog.New(slog.NewTextHandler(&logged, nil))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	err = Run(ctx, cfg, func(r Ready) {
		defer stop()
		reader := func(token string) Ready {
			file := filepath.Join(isolate.SocketDir(t), "token")
			replace(t, file, token)
			return Ready{Ready: endpoint.Ready{API: r.API, TokenFile: file}}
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
	for _, token := range []string{one, two, itsOwn, nodeReader, later, "short"} {
		if strings.Contains(text, token) {
			t.Errorf("it logged %q:\n%s", token, text)
		}
	}
	if n := strings.Count(text, "the tokens that may only read stay as they were"); n != 2 {
		t.Errorf("it told %d times of the file:\n%s", n, text)
	}
}

func TestReadTokensThatAreWrongAtTheStart(t *testing.T) {
	t.Parallel()
	cfg := attaching(t, serveNode(t, fake.Config{}))
	cfg.ReadTokenFile = filepath.Join(isolate.SocketDir(t), "readers")
	token := filepath.Join(isolate.SocketDir(t), "token")
	cfg.TokenFile = token
	replace(t, token, adminsOwn)
	replace(t, cfg.ReadTokenFile, adminsOwn)
	err := Run(t.Context(), cfg, func(Ready) { t.Error("it came up") })
	if !errors.Is(err, secret.ErrTokens) || program.CodeOf(err) != program.Usage || strings.Contains(err.Error(), adminsOwn) {
		t.Errorf("it gave %v", err)
	}
}
