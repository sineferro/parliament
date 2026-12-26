// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// document is that of parliament's API, whose tests hold the server to it. Here it holds the stand-in and what a scenario asks.
type document struct {
	mu      sync.Mutex
	paths   map[string]any
	schemas *jsonschema.Compiler
}

const documentURL = "http://test/operator-api.json"

var readDocument = sync.OnceValues(func() (*document, error) {
	b, err := os.ReadFile("../docs/reference/operator-api.json")
	if err != nil {
		return nil, err
	}
	all, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	d := &document{paths: member(all, "paths").(map[string]any), schemas: jsonschema.NewCompiler()}
	for _, s := range member(all, "components", "schemas").(map[string]any) {
		s.(map[string]any)["additionalProperties"] = false // a client lets others pass, and here they would be made up
	}
	return d, d.schemas.AddResource(documentURL, all)
})

func member(v any, keys ...string) any {
	for _, key := range keys {
		m, _ := v.(map[string]any)
		v = m[key]
	}
	return v
}

// fits checks a JSON text against the schema at a place of the document, which has one there or takes no body.
func (d *document) fits(text []byte, at ...string) error {
	pointer := ""
	for _, key := range append(at, "content", "application/json", "schema") {
		pointer += "/" + url.PathEscape(strings.NewReplacer("~", "~0", "/", "~1").Replace(key))
	}
	s, err := d.schemas.Compile(documentURL + "#" + pointer)
	if err != nil {
		return err
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(text))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

var inPath = regexp.MustCompile(`\{\w+\}`)

// holds says what the document has against a request and its answer. A request that is refused may be any.
func (d *document) holds(r *http.Request, asked []byte, status int, answered []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	method, path := strings.ToLower(r.Method), ""
	for template := range maps.Keys(d.paths) {
		if regexp.MustCompile("^" + inPath.ReplaceAllString(template, "[^/]+") + "$").MatchString(r.URL.Path) {
			path = template
		}
	}
	call := member(d.paths, path, method)
	if call == nil {
		return fmt.Errorf("it has no such call")
	}
	if status < 300 && member(call, "requestBody") != nil {
		if err := d.fits(asked, "paths", path, method, "requestBody"); err != nil {
			return fmt.Errorf("the body %s: %w", asked, err)
		}
	}
	code := strconv.Itoa(status)
	if member(call, "responses", code) == nil {
		code = "default"
	}
	switch response := member(call, "responses", code); {
	case response == nil:
		return fmt.Errorf("it has no answer %d", status)
	case member(response, "content") == nil:
		if len(answered) > 0 {
			return fmt.Errorf("the answer %d has no body", status)
		}
	default:
		if err := d.fits(answered, "paths", path, method, "responses", code); err != nil {
			return fmt.Errorf("the answer %d %.300s: %w", status, answered, err)
		}
	}
	return nil
}

// documented has every exchange with h be one that the document has.
func documented(t *testing.T, h http.HandlerFunc) http.HandlerFunc {
	d, err := readDocument()
	if err != nil {
		t.Fatal(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		asked, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(asked))
		got := httptest.NewRecorder()
		h(got, r)
		if err := d.holds(r, asked, got.Code, got.Body.Bytes()); err != nil {
			t.Errorf("%s %s is not as in the document: %v", r.Method, r.URL, err)
		}
		maps.Copy(w.Header(), got.Header())
		w.WriteHeader(got.Code)
		w.Write(got.Body.Bytes())
	}
}
