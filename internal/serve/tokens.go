// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
)

const (
	maxReadTokens = 64
	maxReadFile   = 64 << 10 // bytes of their file
)

// ErrReadTokens is a file of tokens that may only read which is none. What is wrong names a line and never quotes it.
var ErrReadTokens = errors.New("serve: the file of the tokens that may only read")

// reread is what a file says, read again at each use. While the file is wrong it stays what was read last, and that is told once.
type reread[T any] struct {
	read func() (T, error)
	log  *slog.Logger
	what string // for people

	mu   sync.Mutex
	last T
	told string
}

func (k *reread[T]) now() T {
	k.mu.Lock()
	defer k.mu.Unlock()
	if next, err := k.read(); err == nil {
		k.last, k.told = next, ""
	} else if err.Error() != k.told {
		k.told = err.Error()
		k.log.Error(k.what+" stay as they were", "error", err)
	}
	return k.last
}

// readTokens reads the tokens that may only read from their file. None may be the admin's.
func readTokens(path string, insecure bool, admin string) ([]string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxReadFile {
		return nil, fmt.Errorf("%w: %s is no regular file of at most 64 KiB", ErrReadTokens, path)
	}
	b, err := readSecret(path, insecure)
	if err != nil {
		return nil, err
	}
	tokens, err := readTokensIn(b, admin)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w", ErrReadTokens, path, err)
	}
	return tokens, nil
}

// readTokensIn gives the tokens of a file, one a line. Blank lines and those that begin with # are none.
func readTokensIn(file []byte, admin string) (tokens []string, err error) {
	n := 0
	for line := range bytes.Lines(file) {
		n++
		token := strings.TrimSpace(string(line))
		switch {
		case token == "" || token[0] == '#':
			continue
		case checkToken(token) != nil:
			return nil, fmt.Errorf("line %d: a token has at least 16 characters, and no space", n)
		case token == admin:
			return nil, fmt.Errorf("line %d is the token that may do everything", n)
		case slices.Contains(tokens, token):
			return nil, fmt.Errorf("line %d has a token that an earlier line has", n)
		case len(tokens) == maxReadTokens:
			return nil, fmt.Errorf("line %d is one token more than %d", n, maxReadTokens)
		}
		tokens = append(tokens, token)
	}
	return tokens, nil
}
