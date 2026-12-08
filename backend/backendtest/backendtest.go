// Package backendtest is a stand-in for Dinah's host services, for testing
// a game's extension backend without Dinah or any provider. It serves
// host.models, host.ask and host.data on a loopback address behind the
// extension SDK's own Host, and keeps private documents as Dinah does: a
// name of letters, digits, dots, hyphens and underscores, at most 1 MiB of
// JSON, and at most a set number of documents.
package backendtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sync"
	"testing"

	sdk "github.com/paulmooreparks/dinah-extension-go"
)

// Dinah is the stand-in host.
type Dinah struct {
	mu    sync.Mutex
	docs  map[string][]byte
	asks  []map[string]any
	limit int

	// Answer gives a model's answer to a request's input. It is called
	// for every host.ask, outside the host's lock.
	Answer func(input string) string

	// Before, when set, is called before each host call is served, outside
	// the host's lock, with the call's tool and, for host.data, its
	// operation and document name. A test uses it to hold a caller at that
	// point, or to look at the backend's state as each call arrives.
	Before func(tool, op, name string)

	// Fail, when set, is asked before each write and delete. It says
	// whether the operation fails, and whether it takes effect first, as
	// when the reply is lost after the host has done the work.
	Fail func(op, name string) (fails, done bool)

	server *httptest.Server
}

var documentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// DocumentLimit is the largest document the stand-in keeps, as Dinah's.
const DocumentLimit = 1 << 20

// New starts a stand-in host that keeps at most limit documents.
func New(t testing.TB, limit int) *Dinah {
	d := &Dinah{docs: map[string][]byte{}, limit: limit}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer stand-in" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		var req sdk.HostRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		result, err := d.serve(req.Tool, req.Input)
		resp := sdk.HostResponse{}
		if err != nil {
			resp.Error = err.Error()
		} else {
			resp.Result, _ = json.Marshal(result)
		}
		json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(d.server.Close)
	return d
}

// Host is the SDK host an action of the backend is given.
func (d *Dinah) Host() *sdk.Host {
	return &sdk.Host{Scope: sdk.Scope{URL: d.server.URL, Token: "stand-in"}}
}

// Document returns a stored document and whether it exists.
func (d *Dinah) Document(name string) ([]byte, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	doc, ok := d.docs[name]
	return slices.Clone(doc), ok
}

// Names returns the stored documents' names, in order.
func (d *Dinah) Names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for n := range d.docs {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Asks returns the model requests made so far.
func (d *Dinah) Asks() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.asks)
}

// Documents returns a copy of every stored document, by name.
func (d *Dinah) Documents() map[string][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string][]byte, len(d.docs))
	for n, doc := range d.docs {
		out[n] = slices.Clone(doc)
	}
	return out
}

// Count returns the number of stored documents.
func (d *Dinah) Count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.docs)
}

// Put stores a document directly, as if an earlier run had written it,
// whatever the limit.
func (d *Dinah) Put(name string, doc []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.docs[name] = slices.Clone(doc)
}

// Limit returns the most documents the stand-in keeps.
func (d *Dinah) Limit() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.limit
}

// SetLimit changes the most documents the stand-in keeps. Documents
// already stored stay, even when there are more than the new limit.
func (d *Dinah) SetLimit(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.limit = n
}

func (d *Dinah) serve(tool string, raw json.RawMessage) (any, error) {
	if d.Before != nil {
		var in struct {
			Op   string `json:"op"`
			Name string `json:"name"`
		}
		json.Unmarshal(raw, &in)
		d.Before(tool, in.Op, in.Name)
	}
	switch tool {
	case "host.models":
		return []map[string]any{{"provider": "prov", "model": "small", "name": "Small", "unit": "tokens", "local": true}}, nil
	case "host.ask":
		var in map[string]any
		json.Unmarshal(raw, &in)
		d.mu.Lock()
		d.asks = append(d.asks, in)
		d.mu.Unlock()
		input, _ := in["input"].(string)
		answer := `{}`
		if d.Answer != nil {
			answer = d.Answer(input)
		}
		return map[string]any{"text": answer, "provider": in["provider"], "model": in["model"],
			"cost": map[string]any{"unit": "tokens", "in": len(input) / 4, "out": 12}}, nil
	case "host.data":
		var in struct {
			Op       string          `json:"op"`
			Name     string          `json:"name"`
			Document json.RawMessage `json:"document"`
		}
		json.Unmarshal(raw, &in)
		d.mu.Lock()
		defer d.mu.Unlock()
		if in.Op == "list" {
			names := []string{}
			for n := range d.docs {
				names = append(names, n)
			}
			slices.Sort(names)
			return map[string]any{"names": names, "found": true}, nil
		}
		if !documentName.MatchString(in.Name) {
			return nil, fmt.Errorf("a private document's name is letters, digits, dots, hyphens and underscores")
		}
		switch in.Op {
		case "read":
			doc, ok := d.docs[in.Name]
			return map[string]any{"document": json.RawMessage(doc), "found": ok}, nil
		case "write", "delete":
			if d.Fail != nil {
				if fails, done := d.Fail(in.Op, in.Name); fails {
					if done {
						d.applyLocked(in.Op, in.Name, in.Document)
					}
					return nil, fmt.Errorf("the %s of %s failed", in.Op, in.Name)
				}
			}
			if err := d.applyLocked(in.Op, in.Name, in.Document); err != nil {
				return nil, err
			}
			return map[string]any{"found": true}, nil
		}
	}
	return nil, fmt.Errorf("unknown host tool %s", tool)
}

// applyLocked writes or deletes a document as Dinah does. The caller holds
// the lock.
func (d *Dinah) applyLocked(op, name string, doc json.RawMessage) error {
	if op == "delete" {
		delete(d.docs, name)
		return nil
	}
	if len(doc) > DocumentLimit || !json.Valid(doc) {
		return fmt.Errorf("the document %s is %d bytes, over the limit", name, len(doc))
	}
	if _, ok := d.docs[name]; !ok && len(d.docs) >= d.limit {
		return fmt.Errorf("an extension keeps at most %d documents", d.limit)
	}
	d.docs[name] = slices.Clone(doc)
	return nil
}
