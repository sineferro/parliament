// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/loopback"
	"github.com/sineferro/parliament/reconcile"
)

// These stand in for the programs: they say what flightpath waits for. ibsim ends at the next cable that is pulled once the file
// ends is there.
const (
	ibsimText = `#!/bin/sh
printf 'sim> '
while read -r line; do
	case $line in
	Attached) [ ! -e DIR/pid ] || printf 'Client 1: pid %s connected\n' "$(cat DIR/pid)" ;;
	Dump*)
		id=${line#*H-0}
		printf '%s01\t[1]\t"S"[1]\t lid 1 lmc 0 smlid 1  4x 100G Active/LinkUp\n' "${id%00\"}" ;;
	X*) rm -f DIR/pid ;;
	Unlink*) [ ! -e DIR/ends ] || exit 3 ;;
	esac
	printf 'sim> '
done
`
	opensmText = "#!/bin/sh\ntrap '' HUP\necho $$ > DIR/pid\necho SUBNET UP\nkill -STOP $$\n"
)

// A network with limits asks for ibsim's own sockets once it runs, which none of the stand-ins has. Down it tells already that
// its limits came to flightpath.
func TestInfinibandWithLimits(t *testing.T) {
	l := newLab(t, `networks: {ib: {infiniband: {ibsim: "true", opensm: "true", umad2sim: /dev/null,
  data: {listen: "`+loopback.Own()+`:0", ports: [host-2/hca0], limits: [30MB/s, leaf-1/p1=10MB/s]}}}}`)
	if _, err := l.Period(l.Context(), "ib"); err != ErrDown {
		t.Error("the period of one that is down is", err)
	}
}

func TestInfiniband(t *testing.T) {
	programs := t.TempDir()
	for name, text := range map[string]string{"ibsim": ibsimText, "opensm": opensmText, "token": "a-token"} {
		text = strings.ReplaceAll(text, "DIR", programs)
		if err := os.WriteFile(filepath.Join(programs, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// No other program listens at it. The port is free until the network starts, and another could get it.
	own := loopback.Own()
	l := newLab(t, strings.ReplaceAll(strings.ReplaceAll(`networks:
  lan: {ethernet: {sockets: ["host-%n/eth0=DIR/%n"]}}
  ib:
    infiniband: {manager: host-1/hca0, ibsim: BIN/ibsim, opensm: BIN/opensm, umad2sim: /dev/null,
      ufm: {listen: "OWN:0", tokenFile: BIN/token}}`,
		"BIN", programs), "OWN", own))
	l.Start()
	l.until(0, events.Network, "lan", Up)
	l.until(0, events.Network, "ib", Up)
	if _, err := l.Period(l.Context(), "ib"); err != ErrNoLimit {
		t.Error("the period of one without limits is", err)
	}
	s := l.Status()["ib"]
	if at := s.InfiniBand; s.Kind != Infiniband || !strings.HasPrefix(at.UFM, own+":") ||
		at.Environment["LD_PRELOAD"] != os.DevNull {
		t.Errorf("it is %+v", s)
	}
	l.must(l.on("ib", "manager-crash", "", true))
	l.refused(l.on("ib", "manager-hang", "", true), reconcile.NoManager)
	l.refused(l.on("ib", "partition-lost", "0x0123", true), reconcile.NoPartition)
	l.must(l.on("ib", "manager-crash", "", false))

	// ibsim dies, and the other network and the site do not.
	if err := os.WriteFile(filepath.Join(programs, "ends"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l.set(func(c *reconcile.Cables) { c.Links[3].Up = false })
	l.until(0, events.NetworkFailed, "ib", "")
	all := l.Status()
	if ib := all["ib"]; ib.Phase != Failed || ib.Reason != "ended" || ib.Error == "" || all["lan"].Phase != Up {
		t.Errorf("there are %+v", all)
	}
	os.Remove(filepath.Join(programs, "ends"))
	since := l.log.Last()
	l.must(l.time.BlockUntil(2, patience))
	l.time.Advance(defaultRestart)
	l.until(since, events.Network, "ib", Up)
}
