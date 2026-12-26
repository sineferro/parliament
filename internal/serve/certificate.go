// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// secure has l speak TLS alone. The files are read again for each connection, as whatever renews a certificate replaces them.
func secure(l net.Listener, cfg Config) (net.Listener, error) {
	last, err := readTLS(cfg)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	told := ""
	now := func(*tls.ClientHelloInfo) (*tls.Config, error) {
		mu.Lock()
		defer mu.Unlock()
		if next, err := readTLS(cfg); err == nil {
			last, told = next, ""
		} else if err.Error() != told {
			told = err.Error()
			cfg.Log.Warn("the API's certificate stays the last one that was good", "error", err)
		}
		return last, nil
	}
	return tls.NewListener(l, &tls.Config{GetConfigForClient: now, MinVersion: tls.VersionTLS12}), nil
}

// handshakes takes the lines that the API's server logs, and tells of the clients that could not agree on TLS, each once while
// nothing else comes. One that opens a connection and says nothing, as a probe of Kubernetes does, is none of them. Any other
// line, as of a panic in a call, is told as it is.
type handshakes struct {
	log  *slog.Logger
	told string // under the lock of the log.Logger that writes here
}

const maxReason = 300 // bytes, as a client's certificate may have a part in it

func (h *handshakes) Write(line []byte) (int, error) {
	text, is := strings.CutPrefix(strings.TrimSpace(string(line)), "http: TLS handshake error from ")
	client, reason, _ := strings.Cut(text, ": ")
	if !is {
		h.log.Error("the API's server says", "error", text)
		return len(line), nil
	}
	if reason == io.EOF.Error() || strings.HasSuffix(reason, syscall.ECONNRESET.Error()) {
		return len(line), nil
	}
	if host, _, err := net.SplitHostPort(client); err == nil {
		client = host
	}
	reason = strings.ToValidUTF8(reason[:min(len(reason), maxReason)], "")
	if told := client + " " + reason; told != h.told {
		h.told = told
		h.log.Warn("a client could not agree on TLS with the API", "client", client, "error", reason)
	}
	return len(line), nil
}

func readTLS(cfg Config) (*tls.Config, error) {
	now := cfg.Fleet.Clock.Now()
	chain, _, err := readCertificates(cfg.Cert, now)
	if err != nil {
		return nil, err
	}
	key, err := readSecret(cfg.Key, cfg.InsecureFiles)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return nil, fmt.Errorf("the key %s of %s: %w", cfg.Key, cfg.Cert, err)
	}
	config := &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	if cfg.ClientCA == "" {
		return config, nil
	}
	_, signers, err := readCertificates(cfg.ClientCA, now)
	if err != nil {
		return nil, err
	}
	config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, x509.NewCertPool()
	for _, signer := range signers {
		config.ClientCAs.AddCert(signer)
	}
	return config, nil
}

// readCertificates is there as Go's own readers of such a file name no file, pass over what is broken and take what has
// expired or is of later. It gives what the file has too, as it may be another by the next look.
func readCertificates(file string, now time.Time) ([]byte, []*x509.Certificate, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	var all []*x509.Certificate
	for block, rest := pem.Decode(b); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("a certificate in %s: %w", file, err)
		}
		if now.After(c.NotAfter) {
			return nil, nil, fmt.Errorf("a certificate in %s expired at %s", file, c.NotAfter.Format(time.RFC3339))
		}
		if now.Before(c.NotBefore) {
			return nil, nil, fmt.Errorf("a certificate in %s is not valid before %s", file, c.NotBefore.Format(time.RFC3339))
		}
		all = append(all, c)
	}
	if all == nil {
		return nil, nil, fmt.Errorf("there is no certificate in %s, as PEM", file)
	}
	return b, all, nil
}
