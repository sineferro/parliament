// SPDX-License-Identifier: BSD-3-Clause

package nodeapi

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/parliament/internal/realnode"
)

// schema is the part of a JSON schema that the contract is held to.
type schema struct {
	Ref        string            `json:"$ref"`
	Properties map[string]schema `json:"properties"`
	Required   []string          `json:"required"`
	Items      *schema           `json:"items"`
	OneOf      []schema          `json:"oneOf"`
}

type content struct {
	Content map[string]struct {
		Schema schema `json:"schema"`
	} `json:"content"`
}

type contractDocument struct {
	Paths map[string]map[string]struct {
		OperationID string `json:"operationId"`
		Parameters  []struct {
			Name string `json:"name"`
		} `json:"parameters"`
		RequestBody content            `json:"requestBody"`
		Responses   map[string]content `json:"responses"`
	} `json:"paths"`
	Components struct {
		Schemas map[string]schema `json:"schemas"`
	} `json:"components"`
}

func (d contractDocument) resolve(s schema) schema {
	if s.Ref == "" {
		return s
	}
	return d.Components.Schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")]
}

// holds fails for each member of a wire type that the schema lacks, and each needed one that it does not promise. Of
// alternatives, the first that needs a member of the type is the one meant.
func (d contractDocument) holds(t *testing.T, at string, s schema, typ reflect.Type) {
	s = d.resolve(s)
	if i := slices.IndexFunc(s.OneOf, func(o schema) bool {
		o = d.resolve(o)
		return len(o.Required) > 0 && slices.ContainsFunc(reflect.VisibleFields(typ), func(f reflect.StructField) bool {
			return f.Tag.Get("json") == o.Required[0]
		})
	}); i >= 0 {
		s = d.resolve(s.OneOf[i])
	}
	switch {
	case typ == reflect.TypeFor[time.Time]() || typ == reflect.TypeFor[json.RawMessage]():
	case typ.Kind() == reflect.Slice:
		if s.Items == nil {
			t.Errorf("%s is no list", at)
			return
		}
		d.holds(t, at+"[]", *s.Items, typ.Elem())
	case typ.Kind() == reflect.Struct:
		for f := range typ.Fields() {
			name, member := f.Tag.Get("json"), f.Type
			p, ok := s.Properties[name]
			if !ok {
				t.Errorf("%s has no %s", at, name)
				continue
			}
			if member.Kind() == reflect.Pointer {
				member = member.Elem()
				if !slices.Contains(s.Required, name) {
					t.Errorf("%s may lack %s", at, name)
				}
			}
			d.holds(t, at+"."+name, p, member)
		}
	}
}

// serveNode is serveBoth for who needs the operator address alone.
func serveNode(t *testing.T, platform ...string) string {
	t.Helper()
	admin, _ := serveBoth(t, platform...)
	return admin
}

// serveBoth starts a node of the binary and the roost that the environment names, and gives the addresses of its operator API and
// of its Redfish.
func serveBoth(t *testing.T, platform ...string) (admin, redfish string) {
	t.Helper()
	return serveWith(t, nil, platform...)
}

// serveWith is serveBoth with more variables of the environment.
func serveWith(t *testing.T, environ []string, platform ...string) (admin, redfish string) {
	t.Helper()
	binary, roost := realnode.Need(t)
	accounts := filepath.Join(t.TempDir(), "accounts")
	if err := os.WriteFile(accounts, []byte("admin:0123456789abcdef:Administrator\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background()) // t.Context ends before the clean-up
	cmd := exec.CommandContext(ctx, binary, append([]string{"serve", "--roost", roost, "--platform"}, platform...)...)
	cmd.Args = append(cmd.Args, "--accounts", accounts, "--addr", "127.0.0.1:0", "--admin-addr", "127.0.0.1:0")
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "TYTO_") }),
		"TYTO_ADMIN_TOKEN="+testToken)
	cmd.Env = append(cmd.Env, environ...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	hangs := time.AfterFunc(waiting, cancel) // of its start, and then of its end
	t.Cleanup(func() {
		defer cancel()
		hangs.Reset(waiting)
		defer hangs.Stop()
		cmd.Process.Signal(syscall.SIGTERM)
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	for lines := bufio.NewScanner(out); lines.Scan(); {
		switch what, address, _ := strings.Cut(lines.Text(), " "); what {
		case "redfish":
			redfish = address
		case "admin":
			hangs.Stop()
			return address, redfish
		}
	}
	t.Fatal("the node did not start")
	return "", ""
}

func TestContract(t *testing.T) {
	address := serveNode(t, "levels", "--bundle", "b1")
	c := dialTo(t, address)
	ctx, cancel := context.WithTimeout(t.Context(), waiting)
	defer cancel()

	var raw json.RawMessage
	if err := c.call(ctx, getDocument, "", nil, &raw); err != nil {
		t.Fatal(err)
	}
	var doc contractDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for id, use := range map[string]struct {
		op      operation
		in, out any
	}{
		"status":            {getStatus, nil, statusWire{}},
		"clock":             {getClock, nil, clockWire{}},
		"machine":           {getMachine, nil, machineWire{}},
		"machine-changes":   {getMachineChanges, nil, changesWire{}},
		"controller-clocks": {getControllerClocks, nil, []controllerClockWire{}},
		"schedule":          {getSchedule, nil, scheduleWire{}},
		"schedule-add":      {addSchedule, addWire{}, addedWire{}},
		"schedule-clear":    {clearSchedule, clearWire{}, nil},
		"snapshot":          {getSnapshot, nil, json.RawMessage{}},
		"snapshot-taken":    {getTaken, nil, json.RawMessage{}},
		"restore":           {restoreSnapshot, nil, nil},
	} {
		got, ok := doc.Paths[use.op.path][strings.ToLower(use.op.method)]
		if !ok || got.OperationID != id {
			t.Errorf("%s %s is %q, want %s", use.op.method, use.op.path, got.OperationID, id)
			continue
		}
		if use.in != nil {
			doc.holds(t, id+" takes", got.RequestBody.Content["application/json"].Schema, reflect.TypeOf(use.in))
		}
		if use.out != nil {
			doc.holds(t, id+" gives", got.Responses["200"].Content["application/json"].Schema, reflect.TypeOf(use.out))
		}
		if use.op.method == "POST" {
			doc.holds(t, id+" refuses", got.Responses["409"].Content["application/json"].Schema, reflect.TypeFor[reasonWire]())
		}
	}
	// Wrong passes over what a node does not say, so a member of another name would hide all that goes wrong there.
	for _, name := range wrong {
		if _, there := doc.Components.Schemas["RunValidity"].Properties[name]; !there {
			t.Errorf("the validity of a node has no %s", name)
		}
	}
	if p := doc.Paths[getMachineChanges.path]["get"].Parameters; len(p) != 1 || p[0].Name != "after" {
		t.Errorf("machine-changes takes %+v", p)
	}
	if t.Failed() {
		return
	}

	if s, err := c.Status(ctx); err != nil || s.Seed == "" || s.Roost == "" || !json.Valid(s.Validity) {
		t.Errorf("Status: %+v, %v", s, err)
	}
	now, err := c.Clock(ctx)
	if err != nil || now.Now.IsZero() || now.Scale != 1 {
		t.Errorf("Clock: %+v, %v", now, err)
	}
	if clocks, err := c.ControllerClocks(ctx); err != nil || len(clocks) == 0 || clocks[0].Controller == "" ||
		clocks[0].Now.Sub(now.Now).Abs() > time.Hour {
		t.Errorf("ControllerClocks: %+v, %v", clocks, err)
	}
	before, err := c.Machine(ctx)
	if err != nil || before.State["node.power"].Text != "main" {
		t.Errorf("Machine: %+v, %v", before, err)
	}
	if err := c.Do(ctx, Act{Name: "machine-ac-loss", Body: map[string]string{"feed": "feed-a"}}); err != nil {
		t.Errorf("Do: %v", err)
	}
	changes, err := c.Changes(ctx, before.Seq)
	if err != nil || !changes.Whole || changes.Life != before.Life || !slices.ContainsFunc(changes.Changes, func(v Change) bool {
		return v.Key == "node.power" && v.Value.Text == "ac-off" && v.Seq > before.Seq && v.Seq <= changes.Seq
	}) {
		t.Errorf("Changes: %+v, %v", changes, err)
	}

	due := now.Now.Add(time.Hour).UTC()
	entry, err := c.Schedule(ctx, due, Act{Name: "machine-ac-restore", Body: map[string]string{"feed": "feed-a"}})
	if err != nil || !entry.Due.Equal(due) {
		t.Errorf("Schedule: %+v, %v", entry, err)
	}
	entries, err := c.Entries(ctx)
	if err != nil || len(entries) != 1 || entries[0].ID != entry.ID || entries[0].Act != entry.Act ||
		entries[0].State != Pending || !entries[0].Due.Equal(due) {
		t.Errorf("Entries: %+v, %v", entries, err)
	}
	if err := c.Cancel(ctx, entry.ID); err != nil {
		t.Errorf("Cancel: %v", err)
	}
	if r, ok := c.Cancel(ctx, entry.ID).(*Refusal); !ok || *r != (Refusal{Status: 409, Reason: "not-pending"}) {
		t.Errorf("Cancel twice: %+v", r)
	}

	stranger, err := Dial(address, func() string { return "another-token-than-that" })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stranger.Clock(ctx); err != ErrToken {
		t.Errorf("with another token: %v", err)
	}
}
