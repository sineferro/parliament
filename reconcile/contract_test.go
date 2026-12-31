// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/internal/realnode"
)

// ask reads from the operator API of a real node.
func ask(t *testing.T, address, path string, into any) {
	t.Helper()
	host, transport, err := nodeapi.Transport(address)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+host+"/admin/v1/"+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+realnode.Token())
	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if b, err := io.ReadAll(res.Body); err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(b, into) != nil {
		t.Fatalf("%s answered %d %.300s, %v", path, res.StatusCode, b, err)
	}
}

// The body of the act that replaces a part is written here by hand, and that of the numbers is a type of the tyto that go.mod
// names, where the node may be of another. A member of the numbers that is not known here would hide from the site that a card
// holds one of them.
func TestTheBodiesOfNumbersAreThoseOfTheNode(t *testing.T) {
	address, _ := realnode.Serve(t, nil, "levels", "--bundle", "b1")
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage
				Required   []string
			}
		}
	}
	ask(t, address, "openapi.json", &doc)
	members := func(body any) (all []string) {
		for f := range reflect.TypeOf(body).Fields() {
			all = append(all, jsonName(f))
		}
		return slices.Sorted(slices.Values(all))
	}
	replace, numbers := doc.Components.Schemas["Replace"], doc.Components.Schemas["Numbers"]
	for _, name := range members(replaceBody{}) {
		if _, is := replace.Properties[name]; !is {
			t.Errorf("machine-replace takes no %s", name)
		}
	}
	if !slices.Equal(replace.Required, []string{"component"}) {
		t.Errorf("machine-replace needs %q", replace.Required)
	}
	if has := slices.Sorted(maps.Keys(numbers.Properties)); !slices.Equal(has, members(nodeapi.Numbers{})) ||
		len(numbers.Required) > 0 {
		t.Errorf("machine-identity takes %q, and needs %q; here it has %q", has, numbers.Required, members(nodeapi.Numbers{}))
	}
}

func jsonName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	return name
}

// A node says by what name a resource takes each number that it shows.
func TestWhereANumberIsShownIsAsTheNodeSays(t *testing.T) {
	said := map[string]string{}
	for _, platform := range []string{"counted", "relay"} { // which have a number of each name between them
		address, _ := realnode.Serve(t, nil, platform)
		var shows struct {
			Numbers []struct {
				Places []struct{ Path, Pointer, Name string }
			}
		}
		ask(t, address, "machine/presentation", &shows)
		for _, n := range shows.Numbers {
			for _, at := range n.Places {
				if last := path.Base(at.Pointer); at.Name != "" && numberAt[at.Name] != last {
					t.Errorf("%s takes the number at %s of %s as %q, and here that is at %q", platform, at.Pointer, at.Path,
						at.Name, numberAt[at.Name])
				} else if at.Name != "" {
					said[at.Name] = last
				}
			}
		}
	}
	if !maps.Equal(said, numberAt) {
		t.Errorf("the nodes show %v, and here there are %v", said, numberAt)
	}
}
