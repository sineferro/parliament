// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/flightpath/program"
)

// issued is a certificate and its key, in two files too.
type issued struct {
	*x509.Certificate
	private   *ecdsa.PrivateKey
	cert, key string
}

// issue makes one that by signed, or itself where that is nil. It lasts an hour where the template does not say.
func issue(t *testing.T, by *issued, template x509.Certificate) *issued {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	made := &issued{private: private}
	template.SerialNumber = big.NewInt(1)
	template.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	if template.NotAfter.IsZero() {
		template.NotAfter = time.Now().Add(time.Hour)
	}
	if by == nil {
		by = &issued{Certificate: &template, private: private}
	}
	signed, err := x509.CreateCertificate(rand.Reader, &template, by.Certificate, private.Public(), by.private)
	if err != nil {
		t.Fatal(err)
	}
	if made.Certificate, err = x509.ParseCertificate(signed); err != nil {
		t.Fatal(err)
	}
	secret, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	made.cert, made.key = pemFile(t, "CERTIFICATE", signed), pemFile(t, "PRIVATE KEY", secret)
	return made
}

func pemFile(t *testing.T, kind string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func authority(t *testing.T) *issued {
	t.Helper()
	return issue(t, nil, x509.Certificate{IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign})
}

// put has files hold what others do.
func put(t *testing.T, from ...string) {
	t.Helper()
	for i := 0; i < len(from); i += 2 {
		b, err := os.ReadFile(from[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(from[i+1], b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

type writer func([]byte)

func (w writer) Write(b []byte) (int, error) { w(b); return len(b), nil }

// siteOfNone is the command line of a site without a node, which is ready at once.
func siteOfNone(t *testing.T, more ...string) []string {
	t.Helper()
	dir := t.TempDir()
	file, accounts := filepath.Join(dir, "none.yaml"), filepath.Join(dir, "accounts")
	os.WriteFile(file, []byte("apiVersion: parliament/v0\nkind: Site\n"), 0o600)
	os.WriteFile(accounts, []byte("{}"), 0o600)
	return append([]string{"serve", file, "--tyto", "/none", "--roost", "examples/rack/roost", "--accounts", accounts,
		"--dir", filepath.Join(dir, "run")}, more...)
}

// spoken is what a program says on its standard error, which a test may wait for while it runs.
type spoken struct {
	mu   sync.Mutex
	all  strings.Builder
	more chan struct{} // has room for one
}

func (s *spoken) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.all.Write(b)
	select {
	case s.more <- struct{}{}:
	default:
	}
	return n, err
}

func (s *spoken) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all.String()
}

func (s *spoken) await(t *testing.T, text string) {
	t.Helper()
	for over := time.After(time.Minute); !strings.Contains(s.String(), text); {
		select {
		case <-s.more:
		case <-over:
			t.Fatalf("it never said %q, but %q", text, s)
		}
	}
}

// secured is a site that serves with TLS at every address.
type secured struct {
	*testing.T
	port, token string
	ca          *issued
	stderr      *spoken
}

func serveSecured(t *testing.T, ca *issued, more ...string) (s *secured, stop func() (stderr string)) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	first, ended := make(chan []byte, 1), make(chan program.Code, 1)
	stderr := &spoken{more: make(chan struct{}, 1)}
	args := siteOfNone(t, append([]string{"--listen", "0.0.0.0:0"}, more...)...)
	go func() { ended <- Run(ctx, args, writer(func(b []byte) { first <- bytes.Clone(b) }), stderr) }()
	stop = func() string { cancel(); ended <- <-ended; return stderr.String() }
	t.Cleanup(func() { stop() })
	var ready struct{ API, TokenFile string }
	select {
	case b := <-first:
		if err := json.Unmarshal(b, &ready); err != nil {
			t.Fatal(err)
		}
	case code := <-ended:
		ended <- code
		t.Fatalf("it ended with %d, %s", code, stderr)
	}
	address, ok := strings.CutPrefix(ready.API, "https://")
	_, port, err := net.SplitHostPort(address)
	if !ok || err != nil {
		t.Fatalf("it is ready at %s", ready.API)
	}
	token, err := os.ReadFile(ready.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	return &secured{t, port, strings.TrimSpace(string(token)), ca, stderr}, stop
}

// ask gives the status of an answer to a client with a certificate, or nil for none, and the server's own certificate.
func (s *secured) ask(scheme, token string, with *issued) (int, *x509.Certificate, error) {
	s.Helper()
	config := &tls.Config{RootCAs: x509.NewCertPool()}
	config.RootCAs.AddCert(s.ca.Certificate)
	if with != nil {
		// In Certificates it would not be sent where the server names another CA.
		config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return &tls.Certificate{Certificate: [][]byte{with.Raw}, PrivateKey: with.private}, nil
		}
	}
	req, err := http.NewRequestWithContext(s.Context(), "GET", scheme+"://127.0.0.1:"+s.port+"/v0/clock", nil)
	if err != nil {
		s.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: config}}
	res, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	res.Body.Close()
	if res.TLS == nil {
		return res.StatusCode, nil, nil
	}
	return res.StatusCode, res.TLS.PeerCertificates[0], nil
}

func TestServeWithTLS(t *testing.T) {
	ca := authority(t)
	server := issue(t, ca, x509.Certificate{ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	client := x509.Certificate{ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	known, stranger := issue(t, ca, client), issue(t, authority(t), client)
	for _, c := range []struct {
		name    string
		more    []string
		answers map[*issued]bool // nil for a client without a certificate
	}{
		{"any client", nil, map[*issued]bool{nil: true}},
		{"known clients", []string{"--client-ca", ca.cert}, map[*issued]bool{nil: false, stranger: false, known: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := serveSecured(t, ca, append([]string{"--cert", server.cert, "--key", server.key}, c.more...)...)
			for with, answers := range c.answers {
				for token, want := range map[string]int{s.token: http.StatusOK, "": http.StatusUnauthorized} {
					got, _, err := s.ask("https", token, with)
					if answers && (got != want || err != nil) || !answers && err == nil {
						t.Errorf("a client with %+v and the token %q: %d, %v", with, token, got, err)
					}
				}
			}
			if got, _, err := s.ask("http", s.token, nil); got != http.StatusBadRequest {
				t.Errorf("without TLS: %d, %v", got, err)
			}
		})
	}
}

func TestRenewedCertificate(t *testing.T) {
	ca, other := authority(t), authority(t)
	first, second, third := issue(t, ca, x509.Certificate{}), issue(t, ca, x509.Certificate{}), issue(t, ca, x509.Certificate{})
	old := issue(t, ca, x509.Certificate{NotAfter: time.Now().Add(-time.Hour)})
	dir := t.TempDir()
	cert, key, clients := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), filepath.Join(dir, "ca.crt")
	put(t, first.cert, cert, first.key, key, ca.cert, clients)
	s, stop := serveSecured(t, ca, "--cert", cert, "--key", key, "--client-ca", clients)
	client := first
	serves := func(when string, want *issued) {
		t.Helper()
		if got, is, err := s.ask("https", s.token, client); err != nil || got != http.StatusOK || !is.Equal(want.Certificate) {
			t.Errorf("%s: %d, %v, or not the certificate that it should be", when, got, err)
		}
	}
	serves("at the start", first)
	put(t, second.cert, cert, second.key, key)
	serves("renewed", second)
	put(t, third.cert, cert)
	serves("with the key of another", second)
	serves("and again", second)
	put(t, third.key, key)
	serves("made good", third)
	put(t, old.cert, cert, old.key, key)
	serves("replaced by one that has expired", third)
	put(t, third.cert, cert, third.key, key, other.cert, clients)
	if _, _, err := s.ask("https", s.token, client); err == nil {
		t.Error("a client of the CA before is taken")
	}
	s.stderr.await(t, "client=127.0.0.1") // a site that ends before it says so gives its end as the reason
	client = issue(t, other, x509.Certificate{})
	serves("with another CA of clients", third)
	said := strings.Split(strings.TrimSpace(stop()), "\n")
	if len(said) != 3 || !strings.Contains(said[0], key) || !strings.Contains(said[1], cert+" expired") ||
		!strings.Contains(said[2], "client=127.0.0.1 error=\"tls: ") {
		t.Errorf("it said %q", said)
	}
}

func TestCertificateFiles(t *testing.T) {
	good, other := issue(t, nil, x509.Certificate{}), issue(t, nil, x509.Certificate{})
	old := issue(t, nil, x509.Certificate{NotAfter: time.Now().Add(-time.Hour)})
	early := issue(t, nil, x509.Certificate{NotBefore: time.Now().Add(time.Minute)})
	open := issue(t, nil, x509.Certificate{})
	if err := os.Chmod(open.key, 0o640); err != nil {
		t.Fatal(err)
	}
	const nowhere, anywhere = "/nowhere/pem", "0.0.0.0:0"
	broken := pemFile(t, "CERTIFICATE", []byte("not one"))
	for _, c := range []struct {
		listen, cert, key, ca string
		code                  program.Code
		file, says            string
	}{
		{anywhere, good.cert, "", "", program.Usage, "", "[cert key]"},
		{anywhere, "", good.key, "", program.Usage, "", "[cert key]"},
		{"127.0.0.1:0", "", "", good.cert, program.Usage, "", "--client-ca is for --cert"},
		{"unix:" + filepath.Join(t.TempDir(), "s"), good.cert, good.key, "", program.Usage, "", "with a certificate"},
		{"localhost:0", good.cert, good.key, "", program.Usage, "", "with a certificate"},
		{anywhere, nowhere, good.key, "", program.Usage, nowhere, "no such file"},
		{anywhere, broken, good.key, "", program.Usage, broken, "a certificate in"},
		{anywhere, good.key, good.key, "", program.Usage, good.key, "no certificate"},
		{anywhere, old.cert, old.key, "", program.Usage, old.cert, "expired"},
		{anywhere, early.cert, early.key, "", program.Usage, early.cert, "is not valid before"},
		{anywhere, good.cert, nowhere, "", program.Usage, nowhere, "no such file"},
		{anywhere, good.cert, other.key, "", program.Usage, other.key, "does not match"},
		{anywhere, good.cert, open.key, "", program.Refused, open.key, "is open to its group"},
		{anywhere, good.cert, good.key, nowhere, program.Usage, nowhere, "no such file"},
		{anywhere, good.cert, good.key, old.cert, program.Usage, old.cert, "expired"},
	} {
		line := siteOfNone(t, "--listen", c.listen)
		for flag, path := range map[string]string{"--cert": c.cert, "--key": c.key, "--client-ca": c.ca} {
			if path != "" {
				line = append(line, flag, path)
			}
		}
		// One that serves after all is stopped.
		ctx, cancel := context.WithCancel(t.Context())
		var stderr strings.Builder
		code := Run(ctx, line, writer(func([]byte) { cancel() }), &stderr)
		cancel()
		if got := stderr.String(); code != c.code || !strings.Contains(got, c.file) || !strings.Contains(got, c.says) {
			t.Errorf("%+v: %d, %q", c, code, got)
		}
	}
}
