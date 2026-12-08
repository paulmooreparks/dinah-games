package extension

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/engine"
)

// standInDinah answers the host services a game's backend calls, as Dinah
// would, without starting any provider. Its private documents follow
// Dinah's rules: a name of letters, digits, dots, hyphens and underscores,
// and at most 1 MiB of JSON.
type standInDinah struct {
	mu     sync.Mutex
	docs   map[string][]byte
	asks   []map[string]any
	server *httptest.Server
}

var documentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

const documentLimit = 1 << 20

func newStandInDinah(t *testing.T) *standInDinah {
	d := &standInDinah{docs: map[string][]byte{}}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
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

func (d *standInDinah) host() *sdk.Host {
	return &sdk.Host{Scope: sdk.Scope{URL: d.server.URL, Token: "secret"}}
}

func (d *standInDinah) serve(tool string, raw json.RawMessage) (any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch tool {
	case "host.models":
		return []map[string]any{{"provider": "prov", "model": "small", "name": "Small", "unit": "tokens", "local": true}}, nil
	case "host.ask":
		var in map[string]any
		json.Unmarshal(raw, &in)
		d.asks = append(d.asks, in)
		input, _ := in["input"].(string)
		answer := `{"action": "fold"}`
		switch {
		case strings.Contains(input, "introduce yourself"):
			answer = fmt.Sprintf(`{"name": "Bot %d", "bio": "I count cards."}`, len(d.asks))
		case strings.Contains(input, "- check\n"):
			answer = `{"action": "check"}`
		case strings.Contains(input, "- call "):
			answer = `{"action": "call", "say": "I'll see that."}`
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
		case "write":
			if len(in.Document) > documentLimit || !json.Valid(in.Document) {
				return nil, fmt.Errorf("the document %s is %d bytes, over the limit", in.Name, len(in.Document))
			}
			d.docs[in.Name] = slices.Clone(in.Document)
			return map[string]any{"found": true}, nil
		}
	}
	return nil, fmt.Errorf("unknown host tool %s", tool)
}

var bg = context.Background()

func seeds() *rand.ChaCha8 {
	var k [32]byte
	k[0] = 42
	return rand.NewChaCha8(k)
}

func do(t *testing.T, b *backend.Backend, d *standInDinah, action string, input string) map[string]any {
	t.Helper()
	out, err := b.Do(bg, d.host(), action, json.RawMessage(input))
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	raw, _ := json.Marshal(out)
	var m map[string]any
	json.Unmarshal(raw, &m)
	return m
}

func TestTheManifestValidatesAndMatchesTheBackend(t *testing.T) {
	m := Manifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range m.Actions {
		names = append(names, a.Name)
		if _, ok := DraftPermissions[a.Name]; !ok {
			t.Fatalf("action %s has no draft permissions", a.Name)
		}
	}
	if !slices.Equal(names, backend.ActionNames) {
		t.Fatalf("the manifest's actions %v differ from the backend's %v", names, backend.ActionNames)
	}
	if len(DraftPermissions) != len(names) {
		t.Fatal("a draft permission belongs to no action")
	}
}

func TestAWholeGameRunsThroughTheHostServices(t *testing.T) {
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	models := do(t, b, dinah, "models", `{}`)
	if len(models["models"].([]any)) != 1 {
		t.Fatalf("models %v", models)
	}
	created := do(t, b, dinah, "new-table", `{"title": "Friday", "game": {"smallBlind": 5, "bigBlind": 10},
		"seats": [{"kind": "model", "provider": "prov", "model": "small"}, {"kind": "model", "provider": "prov", "model": "small"}, {"kind": "model", "provider": "prov", "model": "small"}]}`)
	id := created["table"].(string)
	if !strings.Contains(fmt.Sprint(created["view"]), "blinds:[5 10]") && !strings.Contains(fmt.Sprint(created["view"]), "Texas Hold 'Em") {
		t.Fatalf("new table %v", created)
	}
	hands := 0.0
	for guard := 0; guard < 500 && hands < 2; guard++ {
		out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
		step := out["step"].(map[string]any)
		if step["kind"] == "hand-over" {
			hands = step["hand"].(float64)
		}
	}
	if hands != 2 {
		t.Fatal("two hands were not played")
	}
	if len(dinah.asks) == 0 || dinah.asks[0]["provider"] != "prov" || dinah.asks[0]["model"] != "small" || dinah.asks[0]["json"] != true {
		t.Fatalf("the models were not asked as configured: %v", dinah.asks[:1])
	}
	list := do(t, b, dinah, "tables", `{}`)
	tables := list["tables"].([]any)
	first := tables[0].(map[string]any)
	if len(tables) != 1 || first["id"] != id || first["title"] != "Friday" || first["status"] != "playing" {
		t.Fatalf("tables %v", list)
	}
	if !strings.Contains(fmt.Sprint(first["seats"]), "Bot ") {
		t.Fatalf("the models' chosen names are not shown: %v", first["seats"])
	}
	if usage := first["usage"].(map[string]any)["game"].(map[string]any)["tokens"].(float64); usage <= 0 {
		t.Fatal("no usage was counted")
	}

	// The backend stops and starts again: the table comes back from
	// Dinah's private data and play goes on.
	again := backend.New(Game, seeds())
	opened := do(t, again, dinah, "open", `{"table": "`+id+`"}`)
	if !strings.Contains(fmt.Sprint(opened["view"]), "hand:2") {
		t.Fatalf("the reopened table is not at hand 2: %v", opened["view"])
	}
	do(t, again, dinah, "advance", `{"table": "`+id+`"}`)
}

func TestAPersonPlaysThroughTheMoveAction(t *testing.T) {
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	created := do(t, b, dinah, "new-table", `{"title": "Heads up", "seats": [{"kind": "person", "name": "Me"}, {"kind": "model", "provider": "prov", "model": "small"}]}`)
	id := created["table"].(string)
	waited := false
	for guard := 0; guard < 100 && !waited; guard++ {
		out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
		if out["step"].(map[string]any)["kind"] != "waiting" {
			continue
		}
		waited = true
		view := out["view"].(map[string]any)
		turn, ok := view["turn"].(map[string]any)
		if !ok {
			t.Fatalf("the person's view has no turn: %v", view)
		}
		if _, err := b.Do(bg, dinah.host(), "move", json.RawMessage(`{"table": "`+id+`", "move": {"kind": "raise", "amount": 1}}`)); err == nil {
			t.Fatal("an illegal move was accepted")
		}
		kind := "fold"
		for _, o := range turn["Options"].([]any) {
			if o.(map[string]any)["Kind"] == "check" {
				kind = "check"
			}
		}
		moved := do(t, b, dinah, "move", `{"table": "`+id+`", "move": {"kind": "`+kind+`"}, "say": "\"Your turn.\""}`)
		if !strings.Contains(fmt.Sprint(moved["view"]), "Your turn.") {
			t.Fatalf("the person's line is not in the log: %v", moved["view"])
		}
	}
	if !waited {
		t.Fatal("the table never waited for the person")
	}
}

// TestALongGameStaysWithinTheDocumentLimit plays more hands than a table
// keeps at the largest table, with every seat talking, and relies on the
// stand-in host refusing any document over Dinah's limit.
func TestALongGameStaysWithinTheDocumentLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("a long game")
	}
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	seats := strings.TrimSuffix(strings.Repeat(`{"kind": "model", "provider": "prov", "model": "small"},`, 6), ",")
	created := do(t, b, dinah, "new-table", `{"title": "Long", "settings": {"talkBetweenHands": true}, "game": {"startingStack": 100000}, "seats": [`+seats+`]}`)
	id := created["table"].(string)
	hands := 0.0
	for guard := 0; guard < 100000 && hands < engine.HistoryKept+10; guard++ {
		out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
		step := out["step"].(map[string]any)
		if step["kind"] == "hand-over" {
			hands = step["hand"].(float64)
		}
		if step["kind"] == "stopped" {
			t.Fatalf("the game stopped after %v hands", hands)
		}
	}
	size := len(dinah.docs["table-"+id])
	t.Logf("a six-seat table after %v hands is %d bytes", hands, size)
	if size > documentLimit*3/4 {
		t.Fatalf("the table is %d bytes, too close to the %d limit", size, documentLimit)
	}
}
