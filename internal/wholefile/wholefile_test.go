// SPDX-License-Identifier: BSD-3-Clause

package wholefile

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// A file that is told of as not made is not there, as where the directory cannot be read to have its name outlast the computer.
func TestNewInADirectoryThatCannotBeRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "file")
	err := New(path, func(w io.Writer) error { _, err := io.WriteString(w, "text"); return err })
	if _, is := os.Stat(path); err == nil || !os.IsNotExist(is) {
		t.Errorf("it gives %v, and the file is there: %v", err, is)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if left, err := fs.ReadDir(os.DirFS(dir), "."); err != nil || len(left) != 0 {
		t.Errorf("there are %v, %v", left, err)
	}
}
