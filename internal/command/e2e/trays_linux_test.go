// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bougou/go-ipmi/pkg/client"
	"github.com/bougou/go-ipmi/pkg/command/chassis"
	"github.com/bougou/go-ipmi/pkg/command/transport"
	"github.com/bougou/go-ipmi/pkg/types"
	"go.yaml.in/yaml/v3"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/internal/serve"
	"github.com/sineferro/parliament/lab"
)

const (
	system    = "/redfish/v1/Systems/1"
	manager   = "/redfish/v1/Managers/1"
	media     = manager + "/VirtualMedia/1"
	updating  = "/redfish/v1/UpdateService"
	inventory = updating + "/FirmwareInventory/"
)

// labRoost is the roost of a lab's image, made of the two that images/Dockerfile puts together, which tyto itself checks.
func labRoost(t *testing.T, tyto, roost string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "roost")
	for _, from := range []string{roost, "images/roost"} {
		if err := os.CopyFS(dir, os.DirFS(from)); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.CommandContext(t.Context(), tyto, "roost", "check", dir).CombinedOutput(); err != nil {
		t.Fatalf("tyto refuses the roost of the image: %v\n%s", err, out)
	}
	return dir
}

// trays is a lab's site and who speaks to its BMCs.
type trays struct {
	*operated
	web           *http.Client
	redfish, ipmi map[string]string
}

// trusting is a client for BMCs, each of which signs its own certificate.
func trusting() *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
}

// ask gives what a BMC answers to Redfish, and where it says that something else is.
func (b *trays) ask(method, tray, path string, body any) (status int, answer map[string]any, location string) {
	b.Helper()
	text, plain := body.(string)
	if !plain && body != nil {
		j, _ := json.Marshal(body)
		text = string(j)
	}
	req, _ := http.NewRequestWithContext(b.ctx, method, "https://"+b.redfish[tray]+path, strings.NewReader(text))
	req.SetBasicAuth("admin", "0123456789abcdef")
	if !plain {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := b.web.Do(req)
	if err != nil {
		b.Fatal(err)
	}
	defer res.Body.Close()
	json.NewDecoder(res.Body).Decode(&answer)
	return res.StatusCode, answer, res.Header.Get("Location")
}

// tell is ask for what has to be done.
func (b *trays) tell(method, tray, path string, body any) (answer map[string]any, location string) {
	b.Helper()
	status, answer, location := b.ask(method, tray, path, body)
	if status >= 300 {
		b.Fatalf("%s %s at %s answered %d %v", method, path, tray, status, answer)
	}
	return answer, location
}

func (b *trays) version(tray, part string) any {
	b.Helper()
	answer, _ := b.tell("GET", tray, inventory+part, nil)
	return answer["Version"]
}

func (b *trays) reset(tray, of, how string) {
	b.Helper()
	kind := map[string]string{system: "ComputerSystem", manager: "Manager"}[of]
	b.tell("POST", tray, of+"/Actions/"+kind+".Reset", map[string]string{"ResetType": how})
}

// act has a tray's node do something by parliament, and gives what it answered.
func (b *trays) act(act, tray string, body any) string {
	b.Helper()
	var got outcomes
	text, _ := json.Marshal(map[string]any{"enclosures": []string{tray}, "body": body})
	if status := b.call("POST", "/v0/operator/"+act, string(text), &got); status != 200 || !got.Enclosures[tray].Done {
		b.Fatalf("%s answered %d %+v", act, status, got)
	}
	return string(got.Enclosures[tray].Answer)
}

type updateRun struct {
	State, By, Phase string
	Stalled          bool
}

// updated waits until the newest of so many updates of a tray is as it is to be.
func (b *trays) updated(tray string, n int, is func(updateRun) bool) {
	b.Helper()
	for {
		var updates struct{ Runs []updateRun }
		b.call("GET", "/v0/operator/updates?enclosure="+tray, "", &updates)
		if len(updates.Runs) == n && is(updates.Runs[n-1]) {
			return
		}
		if b.ctx.Err() != nil {
			b.Fatalf("the updates of %s are %+v", tray, updates.Runs)
		}
	}
}

func written(r updateRun) bool { return r.Phase == "activate" && !r.Stalled }

func (b *trays) console(ctx context.Context, tray string) (*client.Client, error) {
	host, port, _ := net.SplitHostPort(b.ipmi[tray])
	n, _ := strconv.Atoi(port)
	c, err := client.NewClient(host, n, "admin", "0123456789abcdef")
	if err != nil {
		b.Fatal(err)
	}
	return c, c.WithCipherSuiteID(17).Connect20(ctx)
}

// traysOf starts the site that a lab file makes, on the roost of the image, and one tray more, which has the newer firmware.
func traysOf(t *testing.T, n int) (b *trays, stop func()) {
	t.Helper()
	last := "r1-tray-0" + strconv.Itoa(n+1) + ": {kind: "
	return traysIn(t, "trays: "+strconv.Itoa(n+1)+"\n", strings.NewReplacer(
		"\nfeeds:\n", "\n  newer: {platform: tray, bundle: b2, feed: feed-a}\nfeeds:\n", last+"tray", last+"newer"))
}

// traysIn starts the site that a lab file makes, but for what is replaced in it, on the roost of the image.
func traysIn(t *testing.T, file string, but *strings.Replacer) (b *trays, stop func()) {
	t.Helper()
	tyto, roost := realnode.Need(t)
	l, err := lab.Read(strings.NewReader("apiVersion: parliament/v0\nkind: Lab\n"+file), "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	files, err := l.Kustomize()
	if err != nil {
		t.Fatal(err)
	}
	o, ends := launch(t, runDir(t), but.Replace(string(files["config/site.yaml"])), "--roost", labRoost(t, tyto, roost))
	return bmcsOf(o), func() {
		t.Helper()
		if err := ends(); err != nil {
			t.Errorf("it ended with %v", err)
		}
	}
}

// bmcsOf is a site and the BMCs that it has now.
func bmcsOf(o *operated) *trays {
	b := &trays{operated: o, web: trusting(), redfish: map[string]string{}, ipmi: map[string]string{}}
	var inventory struct {
		Enclosures []struct {
			Name string
			BMCs []struct{ Redfish, IPMI string }
		}
	}
	o.call("GET", "/v0/enclosures", "", &inventory)
	for _, r := range inventory.Enclosures {
		b.redfish[r.Name], b.ipmi[r.Name] = r.BMCs[0].Redfish, r.BMCs[0].IPMI
	}
	return b
}

// A lab writes slots in tyto's words and to tyto's limits, and tyto alone knows a platform's parts: what it refuses has to reach
// who starts the lab.
func TestALabsSlotsAtTyto(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	roost = labRoost(t, tyto, roost)
	const (
		right = "--vm: the program in qemu is not found" // which it looks for once the slots are right
		wrong = ": slots gives slots of the guest by number, 1 to 8"
		one   = "card: e1000e\nslots: {1: {vfio-user: /cards, part: cpld, control: true, functions: {count: 127}}}\n"
		most  = "slots: {1: {vfio-user: /c1, functions: {count: 120}}, 2: {vfio-user: /c2}, 3: {vfio-user: /c3}, " +
			"4: {vfio-user: /c4}, 5: {vfio-user: /c5}, 6: {vfio-user: /c6}, 7: {vfio-user: /c7}, 8: {vfio-user: /c8}}\n"
	)
	for name, c := range map[string]struct {
		file, old, instead string // of what the lab writes for the machine
		says               string
	}{
		"no such part": {"slots: {1: {vfio-user: /cards, part: card9}}\n", "", "",
			`slot 1 names "card9", which is no part of the machine`},
		"every key":               {one, "", "", right},
		"one more of a slot":      {one, "count: 127", "count: 128", wrong},
		"as many as there may be": {most, "", "", right},
		"one more of all":         {most, "count: 120", "count: 121", wrong},
		"a slot above the last":   {most, "\n  8: ", "\n  9: ", wrong},
	} {
		run := runDir(t)
		dir := filepath.Dir(run)
		l, err := lab.Read(strings.NewReader("apiVersion: parliament/v0\nkind: Lab\ntrays: 1\nmachines: 1\n"+c.file), "", "", nil)
		if err != nil {
			t.Fatal(name, err)
		}
		files, err := l.Kustomize()
		if err != nil {
			t.Fatal(name, err)
		}
		const machine = "vm-r1-tray-01.yaml"
		vm := string(files["config/"+machine])
		if strings.Count(vm, c.old) != 1 && c.old != "" {
			t.Fatalf("%s: %q is not in\n%s", name, c.old, vm)
		}
		for file, text := range map[string]string{"site.yaml": string(files["config/site.yaml"]),
			machine: strings.Replace(vm, c.old, c.instead, 1)} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var stderr bytes.Buffer
		code := runMain(t, &stderr, "serve", filepath.Join(dir, "site.yaml"), "--tyto", tyto, "--roost", roost,
			"--accounts", accountsBeside(run), "--dir", run)
		if code != int(serve.NotUp) || !strings.Contains(stderr.String(), "r1-tray-01 did not start: ") ||
			!strings.Contains(stderr.String(), c.says) {
			t.Errorf("%s: exit %d; it said:\n%s", name, code, &stderr)
		}
	}
}

// An installer that inspects a tray by Redfish needs its processors and its memory, and gives up without them.
func TestInspectionOfALabsTrays(t *testing.T) {
	t.Parallel()
	b, stop := traysOf(t, 1)
	defer stop()
	const tray = "r1-tray-01"
	var all struct {
		Processors struct {
			ID string `json:"@odata.id"`
		}
		ProcessorSummary struct{ Count int }
		MemorySummary    struct{ TotalSystemMemoryGiB float64 }
		Members          []struct {
			ID string `json:"@odata.id"`
		}
		TotalCores     int
		InstructionSet string
	}
	read := func(path string) {
		t.Helper()
		answer, _ := b.tell("GET", tray, path, nil)
		if err := json.Unmarshal(asJSON(answer), &all); err != nil {
			t.Fatal(err)
		}
	}
	read(system)
	if all.ProcessorSummary.Count != 1 || all.MemorySummary.TotalSystemMemoryGiB != 2 {
		t.Errorf("the system shows %+v and %+v", all.ProcessorSummary, all.MemorySummary)
	}
	read(all.Processors.ID)
	if len(all.Members) != 1 {
		t.Fatalf("there are %d processors", len(all.Members))
	}
	read(all.Members[0].ID)
	if all.TotalCores != 2 || all.InstructionSet != "x86-64" {
		t.Errorf("the processor shows %+v", all)
	}
}

// A tool raises each part of a tray and lowers it, by fetch and by push, and each runs what it was given after its own restart.
func TestFirmwareOfALabsTrays(t *testing.T) {
	t.Parallel()
	b, stop := traysOf(t, 2)
	defer stop()
	b.call("POST", "/v0/clock/scale", `{"scale": 10}`, nil)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.URL.Path[1:]+"\n")
	}))
	defer files.Close()
	const one, two, three = "r1-tray-01", "r1-tray-02", "r1-tray-03"
	shown := map[string][]string{"BIOS": {system, "BiosVersion"}, "BMC": {manager, "FirmwareVersion"}, "CPLD": nil}
	for part, places := range shown {
		if was, newer := b.version(one, part), b.version(three, part); was != "1.0" || newer != "1.1" {
			t.Errorf("the %s of the older tray is %v, and of the newer one %v", part, was, newer)
		}
		if places == nil {
			continue
		}
		if answer, _ := b.tell("GET", three, places[0], nil); answer[places[1]] != "1.1" {
			t.Errorf("%s of the newer tray is %v", places[1], answer[places[1]])
		}
	}
	fetch := func(tray, image string) (task string) {
		t.Helper()
		_, task = b.tell("POST", tray, updating+"/Actions/UpdateService.SimpleUpdate",
			map[string]string{"ImageURI": files.URL + "/" + image})
		return task
	}
	push := func(tray, image string) {
		t.Helper()
		b.tell("POST", tray, updating+"/update", image+"\n")
	}
	power := func(tray, is string) {
		t.Helper()
		b.until(event{Kind: "change", Enclosure: tray, Key: "host.power", Value: is, Source: source{1}})
	}

	b.reset(one, system, "On")
	power(one, "on")
	b.reset(two, system, "On")
	power(two, "on")
	restart := map[string]func(){
		"BIOS": func() { b.reset(one, system, "ForceRestart") },
		"BMC":  func() { b.reset(one, manager, "ForceRestart") },
		"CPLD": func() {
			b.call("POST", "/v0/facts/enclosure", `{"enclosure": "`+one+`", "out": true}`, nil)
			b.until(event{Kind: "change", Enclosure: one, Key: "node.power", Value: "ac-off", Source: source{1}})
			if other, _ := b.tell("GET", two, system, nil); other["PowerState"] != "On" {
				t.Errorf("with one tray out the other's PowerState is %v", other["PowerState"])
			}
			b.call("POST", "/v0/facts/enclosure", `{"enclosure": "`+one+`", "out": false}`, nil)
		},
	}
	updates := 0
	for _, part := range []string{"BIOS", "BMC", "CPLD"} {
		for _, to := range []string{"1.1", "1.0"} {
			image, was := "tray-"+strings.ToLower(part)+"-"+to, b.version(one, part)
			if to == "1.1" {
				fetch(one, image)
			} else {
				push(one, image)
			}
			updates++
			b.updated(one, updates, written)
			if part == "CPLD" && to == "1.1" { // no restart of the host is enough for it
				b.reset(one, system, "ForceRestart")
				b.booted(one)
			}
			if now := b.version(one, part); now != was {
				t.Errorf("the %s is %v before it started again", part, now)
			}
			restart[part]()
			b.answers(one)
			b.updated(one, updates, func(r updateRun) bool { return r.State == "completed" })
			if now := b.version(one, part); now != to {
				t.Errorf("the %s is %v after %s", part, now, image)
			}
		}
	}

	// An image that nobody knows ends in its task, one that somebody has refused at once, and one that hangs goes on.
	task := fetch(two, "some-other-image")
	b.updated(two, 1, func(r updateRun) bool { return r.State == "refused" })
	if is, _ := b.tell("GET", two, task, nil); is["TaskState"] != "Exception" ||
		!strings.Contains(string(asJSON(is["Messages"])), "ImageVerificationFailed") {
		t.Errorf("the task of an unknown image is %v", is)
	}
	b.act("update-refuse", two, map[string]string{"form": "bad-image"})
	if status, _, _ := b.ask("POST", two, updating+"/update", "tray-bios-1.1\n"); status != 400 {
		t.Errorf("an update that is refused was answered %d", status)
	}
	stall := b.act("update-stall", two, map[string]string{"phase": "apply"})
	push(two, "tray-bios-1.1")
	b.updated(two, 3, func(r updateRun) bool { return r.Stalled && r.Phase == "apply" })
	b.act("update-stall-clear", two, json.RawMessage(stall))
	b.updated(two, 3, written)
	b.reset(two, system, "ForceOff") // a tool may do this in place of a restart
	power(two, "off")
	b.reset(two, system, "On")
	b.updated(two, 3, func(r updateRun) bool { return r.State == "completed" })
	if now := b.version(two, "BIOS"); now != "1.1" {
		t.Errorf("after the stall the BIOS is %v", now)
	}
}

func asJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// answers waits until a BMC is up again.
func (b *trays) answers(tray string) {
	b.Helper()
	for b.ctx.Err() == nil {
		res, err := b.web.Get("https://" + b.redfish[tray] + "/redfish/v1")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				return
			}
		}
	}
	b.Fatalf("%s does not answer", tray)
}

// What a tool boots a tray from, by Redfish and by IPMI, its power, and its console.
func TestBootAndConsoleOfALabsTrays(t *testing.T) {
	t.Parallel()
	b, stop := traysOf(t, 1)
	defer stop()
	const tray, iso = "r1-tray-01", "http://media.example.net/os.iso"
	b.tell("POST", tray, media+"/Actions/VirtualMedia.InsertMedia", map[string]string{"Image": iso})
	if slot, _ := b.tell("GET", tray, media, nil); slot["Inserted"] != true || slot["Image"] != iso {
		t.Errorf("the slot has %v", slot)
	}
	b.tell("POST", tray, media+"/Actions/VirtualMedia.EjectMedia", map[string]string{})
	if slot, _ := b.tell("GET", tray, media, nil); slot["Inserted"] != false {
		t.Errorf("the slot that was emptied has %v", slot)
	}
	boot := func() map[string]any {
		t.Helper()
		answer, _ := b.tell("GET", tray, system, nil)
		return answer["Boot"].(map[string]any)
	}
	for _, target := range []string{"Pxe", "UefiHttp", "Cd", "Hdd"} {
		b.tell("PATCH", tray, system, map[string]any{"Boot": map[string]string{"BootSourceOverrideEnabled": "Once",
			"BootSourceOverrideTarget": target}})
		if is := boot(); is["BootSourceOverrideEnabled"] != "Once" || is["BootSourceOverrideTarget"] != target {
			t.Errorf("after %s the override is %v", target, is)
		}
	}

	c, err := b.console(b.ctx, tray)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(b.ctx)
	// ipmitool asks for this before its commands, and is silent about no other refusal of it than this one.
	_, err = c.RawCommand(b.ctx, types.NetFnGroupExtensionRequest, 0x3e, []byte{0, 2}, "HPM.x capabilities")
	if refused, is := types.IsResponseError(err); !is || refused.CompletionCode() != 0xc1 {
		t.Errorf("a command that is not served was answered %v", err)
	}
	if err := c.SetBootDevice(b.ctx, types.BootDeviceSelectorForcePXE, types.BIOSBootTypeEFI, false); err != nil {
		t.Error(err)
	}
	if is := boot(); is["BootSourceOverrideEnabled"] != "Once" || is["BootSourceOverrideTarget"] != "Pxe" {
		t.Errorf("after the boot device of IPMI the override is %v", is)
	}
	lit := func(want bool) {
		t.Helper()
		if is, err := c.GetChassisStatus(b.ctx); err != nil || is.PowerIsOn != want {
			t.Errorf("the chassis is %+v, %v", is, err)
		}
	}
	lit(false)
	if _, err := c.ChassisControl(b.ctx, chassis.ChassisControlPowerUp); err != nil {
		t.Fatal(err)
	}
	b.until(event{Kind: "change", Enclosure: tray, Key: "host.power", Value: "on", Source: source{1}})
	lit(true)
	b.booted(tray)
	if is := boot(); is["BootSourceOverrideEnabled"] != "Disabled" {
		t.Errorf("after a boot the override is %v", is)
	}

	// The console carries what the host writes, and to the host what is typed.
	typed, keys := io.Pipe()
	shown, shows := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- c.SOLActivate(b.ctx, typed, shows, &client.SOLActivateOptions{
			OnActivated: func(uint8, io.Reader, io.Writer, *transport.ActivatePayloadResponse) {
				b.act("machine-console-write", tray, map[string]string{"computer": "host", "text": "login: "})
			},
			OnDeactivated: func(uint8, io.Reader, io.Writer, *transport.ActivatePayloadResponse) {},
		})
		shows.Close()
	}()
	prompt := make([]byte, len("login: "))
	if _, err := io.ReadFull(shown, prompt); err != nil || string(prompt) != "login: " {
		t.Fatalf("the console shows %q, %v, %v", prompt, err, <-ended)
	}
	go io.Copy(io.Discard, shown)
	io.WriteString(keys, "root\r")
	for heard := ""; !strings.Contains(heard, "root"); {
		if b.ctx.Err() != nil {
			t.Fatalf("the host heard %q", heard)
		}
		heard = b.act("machine-console", tray, map[string]string{"computer": "host"})
	}
	keys.Close()
	if err := <-ended; err != nil {
		t.Errorf("the console ended with %v", err)
	}
	if _, err := c.ChassisControl(b.ctx, chassis.ChassisControlPowerDown); err != nil {
		t.Fatal(err)
	}
	b.until(event{Kind: "change", Enclosure: tray, Key: "host.power", Value: "off", Source: source{1}})
	lit(false)
}

// booted waits until the host's operating system runs.
func (b *trays) booted(tray string) {
	b.Helper()
	for b.ctx.Err() == nil {
		answer, _ := b.tell("GET", tray, system, nil)
		if answer["BootProgress"].(map[string]any)["LastState"] == "OSRunning" {
			return
		}
	}
	b.Fatalf("%s does not boot", tray)
}

// A service that hangs takes what is asked and does not answer before it is let, while the other of the same BMC goes on.
func TestHangsOfALabsTrays(t *testing.T) {
	t.Parallel()
	b, stop := traysOf(t, 1)
	defer stop()
	const tray = "r1-tray-01"
	set := func(surface, state string) {
		b.act("surface-set", tray, map[string]string{"controller": "bmc", "surface": surface, "state": state})
	}
	speaks := func(ctx context.Context) error {
		c, err := b.console(ctx, tray)
		if err == nil {
			c.Close(ctx)
		}
		return err
	}
	b.call("POST", "/v0/clock/scale", `{"scale": 10}`, nil)

	set("redfish", "stuck")
	var let atomic.Bool
	taken, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		ctx := httptrace.WithClientTrace(b.ctx, &httptrace.ClientTrace{ConnectDone: func(string, string, error) { close(taken) }})
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.redfish[tray]+system, nil)
		res, err := b.web.Do(req)
		if err == nil {
			res.Body.Close()
			if !let.Load() {
				err = errors.New("the stuck service answered")
			}
		}
		ended <- err
	}()
	<-taken
	if err := speaks(b.ctx); err != nil {
		t.Errorf("with Redfish stuck IPMI says %v", err)
	}
	let.Store(true)
	set("redfish", "up")
	if err := <-ended; err != nil {
		t.Error(err)
	}
	b.answers(tray)

	set("ipmi", "stuck")
	b.answers(tray)
	short, cancel := context.WithTimeout(b.ctx, time.Second) // silence has no event
	defer cancel()
	if speaks(short) == nil {
		t.Error("the stuck IPMI service took a login")
	}
	set("ipmi", "up")
	for speaks(b.ctx) != nil {
		if b.ctx.Err() != nil {
			t.Fatal("IPMI is not back")
		}
	}
}

// A rack that gets its power back has its switch running again by itself, and its trays off until somebody turns them on.
func TestPowerComesBackToALab(t *testing.T) {
	t.Parallel()
	const tray, sw = "r1-tray-01", "switch-r1"
	b, stop := traysIn(t, "trays: 1\nmachines: 1\nethernet: true\n", strings.NewReplacer(", vm: vm-"+tray+".yaml", ""))
	defer stop()
	b.call("POST", "/v0/clock/scale", `{"scale": 10}`, nil)
	change := func(of, key, value string) event {
		return event{Kind: "change", Enclosure: of, Key: key, Value: value, Source: source{1}}
	}
	shows := func(of, power string) {
		t.Helper()
		b.answers(of)
		if is, _ := b.tell("GET", of, system, nil); is["PowerState"] != power {
			t.Errorf("%s shows %v, want %s", of, is["PowerState"], power)
		}
	}
	b.reset(tray, system, "On")
	b.until(change(tray, "host.power", "on"))
	b.reset(sw, system, "ForceOff") // which it does not remember over a loss of power
	b.until(change(sw, "host.power", "off"))
	shows(sw, "Off")
	b.call("POST", "/v0/facts/feed", `{"feed": "r1-feed", "on": false}`, nil)
	b.until(change(tray, "node.power", "ac-off"), change(sw, "node.power", "ac-off"))
	b.call("POST", "/v0/facts/feed", `{"feed": "r1-feed", "on": true}`, nil)
	b.until(change(tray, "node.power", "standby"), change(sw, "host.power", "on"))
	shows(sw, "On")
	shows(tray, "Off")
}

// What the guide says that an image is has the digest that the platform knows it by.
func TestImagesOfALabsTrays(t *testing.T) {
	t.Parallel()
	text, err := os.ReadFile("images/roost/platforms/tray/images.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var known struct {
		Images []struct {
			SHA256 string
			Sets   map[string]string
		}
	}
	if err := yaml.Unmarshal(text, &known); err != nil {
		t.Fatal(err)
	}
	guide, err := os.ReadFile("docs/guides/lab-trays.md")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{"bios": "bios.fw", "bmc": "bmc.image", "cpld": "cpld.fw"}
	if len(known.Images) != 2*len(keys) {
		t.Errorf("there are %d images", len(known.Images))
	}
	for part, key := range keys {
		for _, level := range []string{"1.0", "1.1"} {
			name := "tray-" + part + "-" + level
			sum := sha256.Sum256([]byte(name + "\n"))
			if !slices.ContainsFunc(known.Images, func(i struct {
				SHA256 string
				Sets   map[string]string
			}) bool {
				return i.SHA256 == hex.EncodeToString(sum[:]) && len(i.Sets) == 1 && i.Sets[key] == level
			}) {
				t.Errorf("no image is %s", name)
			}
			if !bytes.Contains(guide, []byte("`"+name+"`")) {
				t.Errorf("the guide does not name %s", name)
			}
		}
	}
}
