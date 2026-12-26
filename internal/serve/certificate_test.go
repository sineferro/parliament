// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// said is given each line once the writer before it has had it.
type said chan string

func (s said) Write(b []byte) (int, error) { s <- string(b); return len(b), nil }

func TestHandshakesThatFail(t *testing.T) {
	var told bytes.Buffer
	lines := make(said)
	api := httptest.NewUnstartedServer(nil)
	api.Config.ErrorLog = log.New(io.MultiWriter(&handshakes{log: slog.New(slog.NewTextHandler(&told, nil))}, lines), "", 0)
	api.StartTLS()
	defer api.Close()
	for _, c := range []struct {
		name, sends string
		resets      bool
		tells       int
	}{
		{"a probe", "", false, 0},
		{"a probe that resets", "", true, 0},
		{"HTTP", "GET / HTTP/1.1\r\n\r\n", false, 1},
		{"HTTP again", "GET / HTTP/1.1\r\n\r\n", false, 0},
	} {
		conn, err := net.Dial("tcp", api.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if c.resets {
			conn.(*net.TCPConn).SetLinger(0)
		}
		io.WriteString(conn, c.sends)
		if c.sends != "" {
			io.Copy(io.Discard, conn)
		}
		conn.Close()
		<-lines
		if got := strings.Count(told.String(), "level=WARN"); got != c.tells {
			t.Errorf("%s: it told %q", c.name, told.String())
		}
		told.Reset()
	}
	api.Config.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("synthetic") })
	go func() { _, _ = api.Client().Get(api.URL) }() //nolint:bodyclose // there is none
	<-lines
	if got := told.String(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "synthetic") {
		t.Errorf("of a panic in a call it told %q", got)
	}
}
