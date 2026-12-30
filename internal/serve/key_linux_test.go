// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/files/secret"

	"github.com/sineferro/parliament/internal/realnode"
)

// TestKeyOfALab has the script that starts a lab's site give it a key that it takes, whoever owns the one that is mounted and
// whatever its mode is. A closed one of root's is given as it is mounted, where Kubernetes puts a renewed one in its place. Any
// other goes as a closed copy, with the certificate that it is of.
func TestKeyOfALab(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile("../../images/bin/lab-serve")
	if err != nil {
		t.Fatal(err)
	}
	stat, err := exec.LookPath("stat")
	if err != nil {
		t.Fatal(err)
	}
	ours := uint32(os.Getuid()) //nolint:gosec // it is one
	for _, owner := range []uint32{ours, 0} {
		for _, mode := range []fs.FileMode{0o400, 0o600, 0o440, 0o640, 0o460, 0o444, 0o644, 0o604} {
			dir, copies := t.TempDir(), t.TempDir()
			mounted, copied := filepath.Join(dir, "tls.key"), filepath.Join(copies, "tls.key")
			for path, text := range map[string]string{
				filepath.Join(dir, "env"): "NAME=lab\nKVM=\nPOWERED=\n", filepath.Join(dir, "accounts"): "",
				filepath.Join(dir, "token"): "", filepath.Join(dir, "tls.crt"): "the certificate", mounted: "the key",
				// as a file of root's cannot be made here
				filepath.Join(copies, "stat"): fmt.Sprintf("#!/bin/sh\n%s \"$@\" | sed 's/^%d /%d /'\n", stat, ours, owner),
				filepath.Join(copies, "ip"):   "#!/bin/sh\necho '2: eth0 inet 127.0.0.1/24 brd'\n",
				filepath.Join(copies, "parliament"): "#!/bin/sh\nwhile [ $# -gt 0 ]; do\n" +
					"case $1 in --cert | --key) echo \"$2\";; esac\nshift\ndone\n",
			} {
				if err := realnode.Program(path, text); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(mounted, mode); err != nil {
				t.Fatal(err)
			}
			text := strings.NewReplacer("/etc/lab/", dir+"/", "/run/secrets/", dir+"/", "/data/run/", dir+"/",
				"/tmp/", copies+"/").Replace(string(script))
			cmd := exec.Command("sh", "-c", text)
			cmd.Env = append(os.Environ(), "PATH="+copies+":"+os.Getenv("PATH"))
			said, err := cmd.CombinedOutput()
			cert, key, _ := strings.Cut(strings.TrimSpace(string(said)), "\n")
			what := fmt.Sprintf("a key of %d with the mode %o", owner, mode)
			if err != nil || filepath.Dir(cert) != filepath.Dir(key) {
				t.Errorf("%s: %v, it gave %s", what, err, said)
				continue
			}
			if owner == 0 && (mode&0o077 == 0 || mode&0o077 == 0o040) {
				if key != mounted {
					t.Errorf("%s is given as %s", what, key)
				}
				continue
			}
			if key != copied {
				t.Errorf("%s is given as %s", what, key)
			}
			if b, err := (secret.Files{}).Read(copied, 1<<10); err != nil || !bytes.Equal(b, []byte("the key")) {
				t.Errorf("%s: the site has %q, %v", what, b, err)
			}
			if b, err := os.ReadFile(cert); err != nil || string(b) != "the certificate" {
				t.Errorf("%s: its certificate is %q, %v", what, b, err)
			}
		}
	}
}
