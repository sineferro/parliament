// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/reconcile"
)

// readSite goes by keys that can have a secret: a setting of the BIOS and the address of an image.
const readSite = `apiVersion: parliament/v0
kind: Site
clock: {scale: 1, start: 2030-01-01T00:00:00Z}
places: {r1: {kind: rack}}
kinds:
  stage: {platform: stage, powered: {host.staged.AdminPassword: MARKED-wanted}}
  media: {platform: media, bundle: b1, powered: {host.media.Slot1: MARKED-wanted}}
enclosures:
  m-1: {kind: media, at: r1/1}
  s-1: {kind: stage, at: r1/2}
`

// passwordRoost is a copy of tyto's test roost in which the BIOS of platform stage has a password.
func passwordRoost(t *testing.T, roost string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "roost")
	if err := os.CopyFS(dir, os.DirFS(roost)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "machines/stage.yaml")
	was, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const before = "Quiet: true}"
	if strings.Count(string(was), before) != 1 {
		t.Fatal("the roost's machine stage is another")
	}
	text := strings.Replace(string(was), before, `Quiet: true, AdminPassword: ""}`, 1)
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// told is an answer as it is written, and its status.
func (o *operated) told(token, method, path, body string) (int, string) {
	o.Helper()
	req, err := http.NewRequestWithContext(o.ctx, method, o.base+path, strings.NewReader(body))
	if err != nil {
		o.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		o.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		o.Fatal(err)
	}
	return res.StatusCode, string(b)
}

// reads is the ids of the GET calls of a document, by whether they are for a token that may only read.
func (o *operated) reads(document string) (readers, admins []string) {
	o.Helper()
	var d struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal([]byte(document), &d); err != nil {
		o.Fatal(err)
	}
	for _, item := range d.Paths {
		var op struct {
			OperationID string `json:"operationId"`
			Readers     bool   `json:"x-read-only-token"`
		}
		if item["get"] == nil {
			continue
		}
		if err := json.Unmarshal(item["get"], &op); err != nil {
			o.Fatal(err)
		}
		if op.Readers {
			readers = append(readers, op.OperationID)
		} else {
			admins = append(admins, op.OperationID)
		}
	}
	return readers, admins
}

// Real nodes with a password, an image's address and a seed in them, two that parliament started and one that is attached. A
// reader is told none by any call that it may make, and the admin is told each.
func TestReadersOfRealNodes(t *testing.T) {
	_, roost := realnode.Need(t)
	const reader, other, nodeReader = "a-reader-of-the-site", "another-reader-of-it", "a-reader-of-the-node"
	const password, image = "MARKED-password", "MARKED-image"
	t.Setenv(realnode.Roost, passwordRoost(t, roost))
	t.Setenv("TYTO_ADMIN_READ_TOKEN", nodeReader) // for the attached node, as nothing of it reaches those that are started
	run := runDir(t)
	beside := func(name, text string) string {
		file := filepath.Join(filepath.Dir(run), name)
		if err := os.WriteFile(file+".new", []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file+".new", file); err != nil {
			t.Fatal(err)
		}
		return file
	}
	operator, _ := standing(t, run, "x", "stage")
	text := readSite + `  x-1: {kind: stage, at: r1/3, attach: "` + operator + `"}` + "\n"
	tokens := beside("tokens", "x-1: {token: "+attachedToken+", readToken: "+nodeReader+"}\n")
	readers := beside("readers", reader+"\n"+other+"\n")
	o, _ := launch(t, run, text, "--attach-tokens", tokens, "--read-token-file", readers)

	b, err := os.ReadFile(filepath.Join(run, "inventory"))
	if err != nil {
		t.Fatal(err)
	}
	var inventory []struct {
		Name string
		BMCs []struct{ Redfish, User, Password string }
	}
	if err := json.Unmarshal(b, &inventory); err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // a node signs its own
	defer transport.CloseIdleConnections()
	write := func(enclosure, method, path, body string) {
		t.Helper()
		for _, e := range inventory {
			if e.Name != enclosure {
				continue
			}
			req, err := http.NewRequestWithContext(t.Context(), method, "https://"+e.BMCs[0].Redfish+path,
				strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.SetBasicAuth(e.BMCs[0].User, e.BMCs[0].Password)
			req.Header.Set("Content-Type", "application/json")
			res, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			if res.Body.Close(); res.StatusCode/100 != 2 {
				t.Fatalf("%s %s answered %d", method, path, res.StatusCode)
			}
		}
	}
	const settings, slot = "/redfish/v1/Systems/1/Bios/Settings", "/redfish/v1/Managers/1/VirtualMedia/Slot1"
	write("s-1", "PATCH", settings, `{"Attributes": {"AdminPassword": "`+password+`"}}`)
	write("m-1", "POST", slot+"/Actions/VirtualMedia.InsertMedia",
		`{"Image": "http://192.0.2.9/`+image+`.iso", "TransferProtocolType": "HTTP"}`)
	o.until(event{Kind: "change", Enclosure: "s-1", Key: "host.staged.AdminPassword", Value: `"` + password + `"`,
		Source: source{1}},
		event{Kind: "change", Enclosure: "m-1", Key: "host.media.Slot1", Value: "http://192.0.2.9/" + image + ".iso",
			Source: source{1}})

	secrets := []string{password, image, "MARKED-wanted", attachedToken, nodeReader, o.token, inventory[0].BMCs[0].Password}
	var status struct {
		Enclosures map[string]struct{ State, Seed string }
	}
	o.call("GET", "/v0/status", "", &status)
	for _, name := range []string{"m-1", "s-1", "x-1"} {
		if e := status.Enclosures[name]; e.State != "joined" || e.Seed == "" {
			t.Fatalf("%s is %+v", name, e)
		}
		secrets = append(secrets, status.Enclosures[name].Seed)
	}
	all := ""
	for _, path := range []string{"status", "changes", "operator/machine?enclosure=s-1", "operator/machine?enclosure=m-1"} {
		_, got := o.told(o.token, "GET", "/v0/"+path, "")
		all += path + got
	}
	for secret, times := range map[string]int{password: 2, image: 2, status.Enclosures["x-1"].Seed: 1} {
		if n := strings.Count(all, secret); n < times {
			t.Errorf("the admin is told %s %d times, so this shows nothing", secret, n)
		}
	}

	quiet := func(method, path, body string, want int) {
		t.Helper()
		code, got := o.told(reader, method, path, body)
		if want != 0 && code != want {
			t.Errorf("%s answered a reader %d %.300s, want %d", path, code, got, want)
		}
		for _, secret := range secrets {
			if strings.Contains(got, secret) {
				t.Errorf("%s answered a reader %d with a secret of %d characters", path, code, len(secret))
			}
		}
	}
	_, document := o.told(reader, "GET", "/v0/openapi.json", "")
	may, not := o.reads(document)
	if len(may) == 0 || !slices.Contains(not, "schedule") {
		t.Fatalf("a reader may read %q, and not %q", may, not)
	}
	// Alarms by what may be told, and by a password. A node of its own token tells them too.
	for name, when := range map[string]string{"on": `{"key": "host.power", "is": "on"}`,
		"by-a-password": `{"key": "host.staged.AdminPassword", "is": "\"` + password + `\""}`} {
		var got outcomes
		o.call("POST", "/v0/operator/alarms-set", `{"enclosures": ["s-1", "x-1"], "body": {"name": "`+name+`", "when": `+when+
			`, "health": {"of": "host", "is": "warning"}}}`, &got)
		if !got.Enclosures["s-1"].Done || !got.Enclosures["x-1"].Done {
			t.Fatalf("alarms-set of %s gives %+v", name, got)
		}
	}
	for token, tells := range map[string]bool{o.token: true, reader: false} {
		code, got := o.told(token, "GET", "/v0/alarms", "")
		if code != 200 || !strings.Contains(got, `"unread":[]`) || strings.Count(got, `"name":"on"`) != 2 ||
			strings.Contains(got, password) != tells {
			t.Errorf("the alarms are %d %s, and with the password should be %v", code, got, tells)
		}
	}
	for _, path := range []string{"openapi.json", "status", "site", "clock", "controller/clocks", "alarms", "enclosures",
		"changes"} {
		quiet("GET", "/v0/"+path, "", 200)
	}
	quiet("GET", "/v0/schedule", "", 403)
	quiet("POST", "/v0/graphql", `{"query": "{enclosures {name bmcs {redfish user} kind} kinds {name}}"}`, 200)
	quiet("POST", "/v0/operator/machine-button", `{"enclosures": ["s-1"], "body": {"computer": "host"}}`, 403)

	at := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", strings.TrimPrefix(operator, "unix:"))
	}}
	defer at.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), "GET", "http://node/admin/v1/openapi.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+attachedToken)
	res, err := at.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err = io.ReadAll(res.Body)
	if res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	may, not = o.reads(string(b))
	if len(may) < 5 || len(not) < 2 {
		t.Fatalf("a reader of a node may read %q, and not %q", may, not)
	}
	const question = `{"enclosures": ["m-1", "s-1", "x-1"], "body": {"query": "{machine {state {key value validity} ` +
		`computers {state {value redfish {state {value}} ipmi {state {value}}}} redfish {state {value}} ` +
		`components {state {value}} signals {state {value}} numbers {value state {value}}}}"}}`
	if code, got := o.told(o.token, "POST", "/v0/operator/graphql", question); code != 200 ||
		!strings.Contains(got, password) || !strings.Contains(got, image) {
		t.Errorf("the admin's question to the nodes answered %d %.300s, so this shows nothing", code, got)
	}
	quiet("POST", "/v0/operator/graphql", question, 200)
	if _, got := o.told(reader, "POST", "/v0/operator/graphql", question); strings.Count(got, `"done":true`) != 3 ||
		!strings.Contains(got, `"withheld"`) || !strings.Contains(got, `"host.power"`) {
		t.Errorf("a reader's question to the nodes answered %.300s", got)
	}
	for _, enclosure := range []string{"m-1", "s-1", "x-1"} {
		for _, id := range may {
			quiet("GET", "/v0/operator/"+id+"?enclosure="+enclosure, "", 0)
		}
		quiet("GET", "/v0/operator/machine?enclosure="+enclosure, "", 200)
		quiet("GET", "/v0/operator/status?enclosure="+enclosure, "", 200)
		for _, id := range not {
			want := 403
			if strings.HasPrefix(id, "snapshot") {
				want = 409
			}
			quiet("GET", "/v0/operator/"+id+"?enclosure="+enclosure, "", want)
		}
	}

	withheld := map[statekey.KeyClass]bool{}
	asTheNodes := func() {
		t.Helper()
		for _, enclosure := range []string{"m-1", "s-1"} {
			const machine = "/v0/operator/machine?enclosure="
			type values struct {
				State []struct{ Key, Value, Validity string }
			}
			var has, gets values
			o.call("GET", machine+enclosure, "", &has)
			if _, got := o.told(reader, "GET", machine+enclosure, ""); json.Unmarshal([]byte(got), &gets) != nil ||
				len(gets.State) != len(has.State) || len(has.State) == 0 {
				t.Fatalf("a reader gets %d keys of %s, and the admin %d", len(gets.State), enclosure, len(has.State))
			}
			for i, v := range gets.State {
				is := v.Validity == "withheld"
				if is != (reconcile.Secretive(v.Key) && has.State[i].Validity == "") || v.Key != has.State[i].Key {
					t.Errorf("the node of %s withholds %s: %v, and parliament's rule is another", enclosure, v.Key, is)
				}
				if is {
					withheld[statekey.Key(v.Key).Class()] = true
				}
			}
		}
	}
	asTheNodes()
	o.call("POST", "/v0/operator/machine-reset-button", `{"enclosures": ["s-1"], "body": {"computer": "host"}}`, nil)
	o.until(event{Kind: "change", Enclosure: "s-1", Key: "host.staged.AdminPassword", Source: source{1}}) // it is a setting then
	asTheNodes()
	if len(withheld) != 5 {
		t.Errorf("the nodes withheld something of %d classes of keys, want a setting, a staged one, an image and two of alarms",
			len(withheld))
	}

	beside("readers", other+"\n")
	for token, want := range map[string]int{reader: 401, other: 200, o.token: 200} {
		if code, _ := o.told(token, "GET", "/v0/clock", ""); code != want {
			t.Errorf("once a line was taken out a token answered %d, want %d", code, want)
		}
	}
	for _, name := range []string{"m-1", "s-1"} {
		b, err := os.ReadFile(filepath.Join(run, name+".log"))
		if err != nil || strings.Contains(string(b), nodeReader) {
			t.Errorf("the log of %s: %v", name, err)
		}
	}
}
