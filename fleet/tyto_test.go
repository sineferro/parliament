// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/site"
)

// TestTyto runs three nodes of a real tyto. PARLIAMENT_TYTO is the program, and PARLIAMENT_ROOST the roost of its own tests,
// whose platform host shows a serial number.
func TestTyto(t *testing.T) {
	tyto, roost := realnode.Need(t)
	dir := isolate.SocketDir(t)
	accounts := filepath.Join(dir, "accounts")
	os.WriteFile(accounts, []byte("root:synthetic-Pass1:Administrator\n"), 0o600)
	s := &site.Site{Kinds: map[string]site.Kind{"tray": {Platform: "host", Bundle: "b1"}},
		Enclosures: map[string]site.Enclosure{}}
	for _, name := range []string{"a", "b", "c"} {
		s.Enclosures[name] = site.Enclosure{Kind: "tray"}
	}
	cfg := Config{Site: s, Name: "s", Tyto: tyto, Roost: roost, Accounts: accounts, Dir: filepath.Join(dir, "run"), Parallel: 3,
		Clock: clock.Real()}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var last []*process
	err := Run(ctx, cfg, func(f *Fleet) error {
		serials, macs := map[string]string{}, map[string]bool{}
		for name := range s.Enclosures {
			serial := serialNumber(t, f, name)
			if other, ok := serials[serial]; ok || serial == "" {
				t.Errorf("%s has the serial number %q, as %q has", name, serial, other)
			}
			serials[serial] = name
			for _, m := range f.nodes[name].bmc.MACs {
				var card struct{ MACAddress string }
				if ask(t, f, name, m.Path, &card); m.MAC == "" || m.MAC != card.MACAddress || macs[m.MAC] {
					t.Errorf("%s has %+v; its Redfish shows %q, and another has it: %v", name, m, card.MACAddress, macs[m.MAC])
				}
				macs[m.MAC] = true
			}
		}
		if len(macs) < len(s.Enclosures) {
			t.Errorf("all have the addresses %v", macs)
		}
		before := serialNumber(t, f, "b")
		syscall.Kill(f.nodes["b"].proc.cmd.Process.Pid, syscall.SIGKILL)
		if got := nextExit(t, f); got != (Exit{Enclosure: "b", Incarnation: 1, Code: 128 + 9}) {
			t.Errorf("reported %+v, want b killed", got)
		}
		if err := f.Restart(ctx, "b"); err != nil {
			return err
		}
		if got := serialNumber(t, f, "b"); got != before {
			t.Errorf("b has the serial number %q after its restart, had %q", got, before)
		}
		for _, n := range f.nodes {
			last = append(last, n.proc)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range last {
		if !p.exited || p.code != 0 {
			t.Errorf("a node was left with exited %v, code %d", p.exited, p.code)
		}
	}
}

// serialNumber is what the node's own Redfish answers at the address and to the login that the fleet recorded.
func serialNumber(t *testing.T, f *Fleet, name string) string {
	t.Helper()
	var system struct{ SerialNumber string }
	ask(t, f, name, "/redfish/v1/Systems/1", &system)
	return system.SerialNumber
}

func ask(t *testing.T, f *Fleet, name, path string, into any) {
	t.Helper()
	b := f.nodes[name].bmc
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+b.Redfish+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(b.User, b.Password)
	c := http.Client{Timeout: failsafe, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(into); err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%s answered %d (%v)", name, res.StatusCode, err)
	}
}
