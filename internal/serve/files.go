// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sineferro/parliament/internal/secret"
	"github.com/sineferro/parliament/internal/wholefile"
)

const minToken = 16 // bytes, as tyto asks of its own

// What Run refuses before it starts anything, beside what fleet does.
var (
	ErrAddress = errors.New("serve: the API is at host:port of loopback or unix:/path, or with a certificate at any host:port")
	ErrOpen    = errors.New("open to its group or others")
	ErrToken   = errors.New("serve: a token has at least 16 characters, and no space")

	ErrOtherSite = errors.New("serve: the run directory of this name is of another site file: give this one another --name")
)

// remember has a run directory be of the site file that its first run was of, by a link.
func remember(dir, file string) error {
	link := filepath.Join(dir, "site") // no enclosure's file is without a suffix
	if err := os.Symlink(file, link); !errors.Is(err, fs.ErrExist) {
		return err
	}
	of, err := os.Readlink(link)
	if err == nil && of != file {
		err = fmt.Errorf("%w: %s is of %s", ErrOtherSite, dir, of)
	}
	return err
}

// apiToken reads the operator API's token, or makes one where the file is not there.
func apiToken(file, dir string, insecure bool) (token, path string, err error) {
	if file == "" {
		file = filepath.Join(dir, "token") // no enclosure's file is without a suffix
	}
	if path, err = filepath.Abs(file); err != nil {
		return "", "", err
	}
	b, err := readSecret(path, insecure)
	if errors.Is(err, fs.ErrNotExist) {
		err = wholefile.New(path, func(w io.Writer) error {
			_, err := io.WriteString(w, rand.Text()+"\n")
			return err
		})
		if err == nil || errors.Is(err, fs.ErrExist) { // the second is of another site's run that shares the file
			b, err = readSecret(path, insecure)
		}
	}
	if err != nil {
		return "", "", err
	}
	token = strings.TrimSpace(string(b))
	if err := checkToken(token); err != nil {
		return "", "", fmt.Errorf("%w: %s", err, path)
	}
	return token, path, nil
}

func checkToken(token string) error {
	if len(token) < minToken || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return ErrToken
	}
	return nil
}

// readSecret reads a file that is closed, or with insecure any.
func readSecret(path string, insecure bool) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !insecure && !secret.Closed(fi) {
		return nil, fmt.Errorf("%s is %w: chmod 600, or give --insecure-files", path, ErrOpen)
	}
	return io.ReadAll(f)
}

// closedAccounts gives the file of the accounts for the nodes, once it is seen to be closed. With insecure that is a closed copy
// in dir, as tyto may refuse the file itself.
func closedAccounts(file, dir string, insecure bool) (string, error) {
	b, err := readSecret(file, insecure)
	if err != nil || !insecure {
		return file, err
	}
	copied := filepath.Join(dir, "accounts") // no enclosure's file is without a suffix
	return copied, wholefile.Replace(copied, func(w io.Writer) error {
		_, err := w.Write(b)
		return err
	})
}

// listen gives the address too, with the port that the system picked. One that is secured by TLS may be any but a socket.
func listen(address string, secured bool) (net.Listener, string, error) {
	path, ok := strings.CutPrefix(address, "unix:")
	if !ok {
		at, err := netip.ParseAddrPort(address)
		if err != nil || !secured && !at.Addr().IsLoopback() {
			return nil, "", ErrAddress
		}
		l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", address)
		if err != nil {
			return nil, "", err
		}
		return l, l.Addr().String(), nil
	}
	if secured || !filepath.IsAbs(path) {
		return nil, "", ErrAddress
	}
	l, err := new(net.ListenConfig).Listen(context.Background(), "unix", path)
	if errors.Is(err, syscall.EADDRINUSE) && stale(path) && os.Remove(path) == nil {
		l, err = new(net.ListenConfig).Listen(context.Background(), "unix", path)
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		if !isSocket(path) {
			return nil, "", fmt.Errorf("%s is there, and is no socket: give another path", path)
		}
		return nil, "", fmt.Errorf("another process has the socket %s: stop it, or give another path", path)
	}
	if err != nil {
		return nil, "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, "", err
	}
	return l, address, nil
}

func isSocket(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().Type() == fs.ModeSocket
}

// stale says whether path is a socket that a killed process left. A call to a file of another kind is refused too.
func stale(path string) bool {
	if !isSocket(path) {
		return false
	}
	c, err := new(net.Dialer).DialContext(context.Background(), "unix", path)
	if err == nil {
		c.Close()
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}
