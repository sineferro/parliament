// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestNodesDieWithAKilledParent(t *testing.T) {
	r := newRig(t, strings.Split("a b c d e f g h i j k l m n o p", " ")...)
	b, _ := json.Marshal(r.cfg.Site)
	path := r.cfg.Dir + ".site"
	os.WriteFile(path, b, 0o600)
	cmd := exec.Command(r.cfg.Tyto)
	cmd.Env = append(os.Environ(), parentVar+"="+path)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	ps := r.peers(16)
	for _, p := range ps {
		p.order("announce")
	}
	if n, err := out.Read(make([]byte, 3)); n != 3 {
		t.Fatalf("the parent did not start its fleet: %v", err)
	}
	for _, p := range ps {
		p.order("still there")
	}
	cmd.Process.Kill()
	for _, p := range ps {
		p.gone()
	}
}
