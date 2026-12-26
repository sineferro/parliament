// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxLine = 200     // bytes kept of a line that a node prints
	maxLog  = 1 << 20 // bytes of a log, of which there is one before it

	outputGrace = time.Second // for what a node that ended left to read, as something else may hold the other end. The wall's
)

type process struct {
	cmd       *exec.Cmd
	log       *logFile
	announced chan struct{} // closed when it has printed its addresses
	done      chan struct{} // closed when it has ended

	up     bool // it started
	ended  bool // its end was asked for
	exited bool
	code   int
}

// spawn starts the process of an enclosure that has none running.
func (f *Fleet) spawn(name string) (*process, error) {
	p := &process{announced: make(chan struct{}), done: make(chan struct{})}
	run, err := f.begin(name, p)
	if err != nil {
		return nil, err
	}
	go func() {
		p.cmd.Wait() //nolint:errcheck // ProcessState says it
		f.finish(name, run, p)
	}()
	return p, nil
}

// begin gives the incarnation it started. It holds the lock throughout, so that a stop finds the process or keeps it from
// starting.
func (f *Fleet) begin(name string, p *process) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.nodes[name]
	if f.stopping {
		return 0, ErrStopped
	}
	if n.proc != nil && !n.proc.exited {
		return 0, ErrNotExited
	}
	// A node that was killed leaves its socket, which tyto removes only where it can lock the directory, and that is locked here.
	// The record of a run before would pass for one of a run that writes none.
	for _, left := range []string{".sock", ".json"} {
		if err := os.Remove(f.path(name, left)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, &StartError{Enclosure: name, Err: err}
		}
	}
	enclosure := f.cfg.Site.Enclosures[name]
	kind := f.cfg.Site.Kinds[enclosure.Kind]
	args := []string{"serve", "--roost", f.cfg.Roost, "--platform", kind.Platform, "--accounts", f.cfg.Accounts,
		"--addr", n.redfish, "--ipmi-addr", n.ipmi, "--admin-addr", n.Operator, "--deployment-id", f.cfg.Name + "/" + name,
		"--inventory", f.path(name, ".json"), "--end-with-stdin"}
	if kind.Bundle != "" {
		args = append(args, "--bundle", kind.Bundle)
	}
	if enclosure.VM != "" {
		args = append(args, "--vm", enclosure.VM)
	}
	p.cmd = exec.Command(f.cfg.Tyto, args...) //nolint:gosec // running the program it is given is the point
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TYTO_") {
			p.cmd.Env = append(p.cmd.Env, e)
		}
	}
	p.cmd.Env = append(p.cmd.Env, "TYTO_ADMIN_TOKEN="+n.Token)
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // the nodes are stopped in order, and not by a terminal's signals
	p.cmd.WaitDelay = outputGrace
	log, err := openLog(LogFile(f.cfg.Dir, name))
	if err != nil {
		return 0, &StartError{Enclosure: name, Err: err}
	}
	// Nothing is written to it. The system closes it with this process, however that ends, and the node then ends too.
	if _, err := p.cmd.StdinPipe(); err != nil {
		log.close()
		return 0, &StartError{Enclosure: name, Err: err}
	}
	p.log = log
	p.cmd.Stderr = log
	announce := sync.OnceFunc(func() { close(p.announced) })
	p.cmd.Stdout = &lines{each: func(s string) {
		// The operator's line follows the Redfish one, and the node's record, which has them all, is written before both.
		if strings.HasPrefix(s, "admin ") {
			announce()
		}
	}}
	if err := p.cmd.Start(); err != nil {
		log.close()
		return 0, &StartError{Enclosure: name, Err: fmt.Errorf("%w: %w", ErrProgram, err)}
	}
	n.proc = p
	n.Incarnation++
	return n.Incarnation, nil
}

// finish notes that a process has ended, and reports it if nobody asked for that.
func (f *Fleet) finish(name string, run int, p *process) {
	p.log.close()
	f.mu.Lock()
	p.exited, p.code = true, p.cmd.ProcessState.ExitCode()
	if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		p.code = 128 + int(ws.Signal())
	}
	report := p.up && !p.ended
	f.mu.Unlock()
	close(p.done)
	if report {
		select {
		case f.exits <- Exit{Enclosure: name, Incarnation: run, Code: p.code}:
		case <-f.stopped:
		}
	}
}

// lines calls each with every line written to it, cut to maxLine bytes.
type lines struct {
	line []byte
	each func(string)
}

func (l *lines) Write(b []byte) (int, error) {
	n := len(b)
	for len(b) > 0 {
		part, rest, whole := bytes.Cut(b, []byte("\n"))
		l.line = append(l.line, part[:min(len(part), maxLine-len(l.line))]...)
		if whole {
			l.each(string(l.line))
			l.line = l.line[:0]
		}
		b = rest
	}
	return n, nil
}

// logFile is a node's stderr, on disk and its last line at hand. A write to it never fails: an error would end the copying, and
// then the node at its next line.
type logFile struct {
	path string

	mu    sync.Mutex
	file  *os.File
	size  int64
	lines lines
	final string
}

func openLog(path string) (*logFile, error) {
	l := &logFile{path: path}
	l.lines.each = func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			l.final = s
		}
	}
	return l, l.open()
}

func (l *logFile) open() error {
	file, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	fi, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	l.file, l.size = file, fi.Size()
	return nil
}

func (l *logFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines.Write(b) //nolint:errcheck // it never fails
	if l.size+int64(len(b)) > maxLog {
		l.file.Close()
		l.file = nil
		if os.Rename(l.path, l.path+".1") != nil {
			os.Truncate(l.path, 0) //nolint:errcheck // what is lost is the old, and where it stays the next line tries again
		}
	}
	if l.file == nil {
		l.open() //nolint:errcheck // without a file the node runs on with no log, until a later line can open one
	}
	if n, err := l.file.Write(b); err == nil {
		l.size += int64(n)
	}
	return len(b), nil
}

func (l *logFile) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.file.Close()
}

// last is the last line that is not blank, whole or not.
func (l *logFile) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := strings.TrimSpace(string(l.lines.line)); s != "" {
		return strings.ToValidUTF8(s, "")
	}
	return strings.ToValidUTF8(l.final, "")
}
