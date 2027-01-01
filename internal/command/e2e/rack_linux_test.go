// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/parliament/internal/realnode"
)

const rack = "examples/rack/"

// The example has platforms of its own.
func rackOptions(t *testing.T, run string) []string {
	t.Helper()
	tyto, _ := realnode.Need(t)
	return []string{"--tyto", tyto, "--roost", rack + "roost", "--accounts", accountsBeside(run)}
}

func TestRackScenarios(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"cartridge", "cold-start", "feed-loss"} {
		t.Run(name, func(t *testing.T) {
			run := runDir(t)
			runHeld(t, append([]string{rack + "rack.yaml", rack + name + ".yaml", "--dir", run}, rackOptions(t, run)...)...)
		})
	}
}

// gpus is the answer of NMX-C to who is in its domain, as bytes. flightpath tests what they say.
func gpus(ctx context.Context, address string) ([]byte, error) {
	var plain http.Protocols
	plain.SetUnencryptedHTTP2(true)
	client := http.Client{Transport: &http.Transport{Protocols: &plain, DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address+"/nmx_c.NMX_Controller/GetGpuInfoList",
		bytes.NewReader(make([]byte, 5))) // an empty message, after its length
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("Te", "trailers")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return io.ReadAll(res.Body)
}

// The ids that the BMCs of the trays show are those of the GPUs in the domain that runs inside, which is there while its switch
// has power.
func TestRackNetworks(t *testing.T) {
	t.Parallel()
	run := runDir(t)
	options := rackOptions(t, run)
	text, err := os.ReadFile(rack + "rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	o, stop := launchWith(t, run, string(text), append(options, "--simulators", rack+"simulators.yaml")...)
	o.call("POST", "/v0/clock/scale", `{"scale": 10}`, nil)
	inventory, err := os.ReadFile(filepath.Join(run, "inventory"))
	if err != nil {
		t.Fatal(err)
	}
	type enclosure struct {
		Name string
		BMCs []struct{ Redfish, User, Password string }
	}
	var enclosures []enclosure
	if err := json.Unmarshal(inventory, &enclosures); err != nil {
		t.Fatal(err)
	}
	insecure := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	defer insecure.CloseIdleConnections()
	client := http.Client{Transport: insecure}
	idOf := func(name string, gpu int) []byte {
		t.Helper()
		at := slices.IndexFunc(enclosures, func(e enclosure) bool { return e.Name == name })
		b := enclosures[at].BMCs[0]
		req, err := http.NewRequestWithContext(o.ctx, http.MethodGet,
			fmt.Sprintf("https://%s/redfish/v1/Systems/1/Processors/GPU_%d", b.Redfish, gpu), nil)
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth(b.User, b.Password)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var is struct {
			Oem struct {
				Nvidia struct{ MNNVLinkTopology struct{ IBGUID string } }
			}
		}
		err = json.NewDecoder(res.Body).Decode(&is)
		id, bad := strconv.ParseUint(is.Oem.Nvidia.MNNVLinkTopology.IBGUID, 16, 64)
		if err := errors.Join(err, bad); err != nil || id == 0 {
			t.Fatal(id, err)
		}
		return binary.AppendUvarint(nil, id) // as protobuf has a number
	}
	var ids [][]byte
	for _, e := range enclosures {
		if strings.HasPrefix(e.Name, "tray-") {
			ids = append(ids, idOf(e.Name, 0), idOf(e.Name, 1))
		}
	}
	if len(ids) != 8 {
		t.Fatalf("there are %d GPUs", len(ids))
	}
	var status struct {
		Networks map[string]struct{ NVLink struct{ NMXC string } }
	}
	o.call("GET", "/v0/status", "", &status)
	until := func(what string, is func(answer []byte, err error) bool) {
		t.Helper()
		for {
			answer, err := gpus(o.ctx, status.Networks["nvl"].NVLink.NMXC)
			if is(answer, err) {
				return
			}
			select {
			case <-time.After(50 * time.Millisecond):
			case <-o.ctx.Done():
				t.Fatalf("%s: %x, %v", what, answer, err)
			}
		}
	}
	until("the ids of all GPUs", func(answer []byte, err error) bool {
		return err == nil && !slices.ContainsFunc(ids, func(id []byte) bool { return !bytes.Contains(answer, id) })
	})

	done := func(call, body string) {
		t.Helper()
		if code := o.call("POST", "/v0/"+call, body, nil); code != 200 {
			t.Fatalf("%s answered %d", call, code)
		}
	}
	saved, first := `{"file": "`+filepath.Join(filepath.Dir(run), "saved")+`"}`, idOf("tray-1", 0)
	done("snapshot", saved)
	done("operator/machine-replace", `{"enclosures": ["tray-1"], "body": {"component": "gpu0"}}`)
	second := idOf("tray-1", 0)
	if bytes.Equal(first, second) {
		t.Fatal("another GPU has the id of the first")
	}
	swapped := func(in, out []byte) func([]byte, error) bool {
		return func(answer []byte, err error) bool {
			return err == nil && bytes.Contains(answer, in) && !bytes.Contains(answer, out)
		}
	}
	until("the id of another GPU", swapped(second, first))
	done("restore", saved)
	until("the id of the first GPU after a restore", swapped(first, second))

	if code := o.call("POST", "/v0/operator/machine-button", `{"enclosures": ["sw-1"], "body": {"computer": "host"}}`,
		nil); code != 200 {
		t.Fatalf("the button answered %d", code)
	}
	until("no NMX-C without power", func(_ []byte, err error) bool { return err != nil })
	if err := stop(); err != nil {
		t.Error(err)
	}
}
