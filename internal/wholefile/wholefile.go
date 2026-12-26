// SPDX-License-Identifier: BSD-3-Clause

// Package wholefile writes files, for their owner alone, that are there whole or not at all, whenever the program or its computer
// ends.
package wholefile

import (
	"cmp"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// New makes a file of what write gives. One that is there is not written over: the error is an fs.ErrExist. Nothing is asked of
// write where no file can be made. A program that is killed meanwhile leaves a .parliament-* beside it.
func New(path string, write func(io.Writer) error) error {
	if _, err := os.Lstat(path); err == nil {
		return fs.ErrExist
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".parliament-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := fill(f, write); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil {
		return err
	}
	if err := syncDir(path); err != nil {
		os.Remove(path) // or it would be there though the caller was told that it is not
		return err
	}
	return nil
}

// Replace puts what write gives in place of what a file has. A path has one writer at a time.
func Replace(path string, write func(io.Writer) error) error {
	f, err := os.OpenFile(path+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := fill(f, write); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(path)
}

// fill closes the file too.
func fill(f *os.File, write func(io.Writer) error) error {
	err := write(f)
	if err == nil {
		err = f.Sync()
	}
	return cmp.Or(err, f.Close())
}

// syncDir has the name of a file outlast the computer, as the file does.
func syncDir(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return cmp.Or(dir.Sync(), dir.Close())
}
