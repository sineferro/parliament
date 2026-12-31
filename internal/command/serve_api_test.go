// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
)

// tokens has a file hold these, in one step.
func tokens(t *testing.T, path string, mode os.FileMode, all ...string) {
	t.Helper()
	if err := os.WriteFile(path+".new", []byte(strings.Join(all, "\n")+"\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
}

func TestServeRefusesAnAPI(t *testing.T) {
	open := filepath.Join(t.TempDir(), "open")
	tokens(t, open, 0o644, "a-token-that-all-can-read")
	for _, c := range []struct {
		flag, value string
		code        exitcode.Code
		says        string
	}{
		{"--listen", "0.0.0.0:0", exitcode.Usage, "give a certificate"},
		{"--token-file", open, exitcode.Refused, "open to its group or others: chmod 600, or give --insecure-files"},
		{"--read-token-file", open, exitcode.Refused, "open to its group or others: chmod 600, or give --insecure-files"},
	} {
		run := func(more ...string) (code exitcode.Code, came bool, said string) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var stderr strings.Builder
			up := writer(func([]byte) { came = true; cancel() })
			code = Run(ctx, siteOfNone(t, append(more, c.flag, c.value)...), up, &stderr)
			return code, came, stderr.String()
		}
		if code, came, said := run(); code != c.code || came || !strings.Contains(said, c.says) {
			t.Errorf("%s %s: %d, %q", c.flag, c.value, code, said)
		}
		if code, came, said := run("--insecure-files"); c.code == exitcode.Refused && (code != 0 || !came) {
			t.Errorf("%s %s with --insecure-files: %d, %q", c.flag, c.value, code, said)
		}
	}
}

func TestServeKeepsAndFollowsItsTokens(t *testing.T) {
	ca := authority(t)
	server := issue(t, ca, x509.Certificate{})
	roots := x509.NewCertPool()
	roots.AddCert(ca.Certificate)
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}}
	const reader, nextReader, nextAdmin = "a-token-that-may-only-read", "another-that-may-only-read", "the-next-token-of-the-api"
	for _, c := range []struct {
		name, scheme string
		more         []string
	}{
		{"plain text on this computer", "http", nil},
		{"a certificate at every address", "https",
			[]string{"--listen", "0.0.0.0:0", "--cert", server.cert, "--key", server.key}},
	} {
		t.Run(c.name, func(t *testing.T) {
			readers := filepath.Join(t.TempDir(), "readers")
			tokens(t, readers, 0o600, reader)
			args := siteOfNone(t, append(c.more, "--read-token-file", readers)...)
			var api, file string
			var stop func()
			begin := func() {
				api, file, _, stop = serving(t, args)
				_, port, err := net.SplitHostPort(strings.TrimPrefix(api, c.scheme+"://"))
				if err != nil {
					t.Fatalf("it is ready at %s", api)
				}
				api = c.scheme + "://127.0.0.1:" + port + "/v0/clock"
			}
			expect := func(when string, want map[string]int) {
				t.Helper()
				for token, status := range want {
					req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, api, nil)
					req.Header.Set("Authorization", "Bearer "+token)
					res, err := client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					if res.Body.Close(); res.StatusCode != status {
						t.Errorf("%s: %q gets %d, want %d", when, token, res.StatusCode, status)
					}
				}
			}
			begin()
			text, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			made := strings.TrimSpace(string(text))
			expect("at first", map[string]int{made: http.StatusOK, reader: http.StatusOK, nextReader: http.StatusUnauthorized})
			tokens(t, readers, 0o600, nextReader)
			expect("with other readers", map[string]int{reader: http.StatusUnauthorized, nextReader: http.StatusOK})
			stop()
			begin()
			expect("in the next run", map[string]int{made: http.StatusOK, nextReader: http.StatusOK})
			tokens(t, file, 0o600, nextAdmin)
			expect("with another token", map[string]int{made: http.StatusUnauthorized, nextAdmin: http.StatusOK})
		})
	}
}
