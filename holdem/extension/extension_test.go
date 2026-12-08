package extension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/engine"
)

// standInDinah answers the host services a game's backend calls, as Dinah
// would, without starting any provider. Its private documents follow
// Dinah's rules: a name of letters, digits, dots, hyphens and underscores,
// and at most 1 MiB of JSON.
type standInDinah struct {
	mu    sync.Mutex
	limit int // documents kept at most, as Dinah's 1,000
	// fail, when set, is asked before each write and delete. It says
	// whether the operation fails, and whether it takes effect first, as
	// when a reply is lost after the host has done the work.
	fail func(op, name string) (fails, done bool)
	// before, when set, is called before each host call is served, outside
	// the host's own lock, so a test can hold a caller at that point.
	before func(tool, op, name string)
	// asked, when set, is called for each model call.
	asked  func()
	docs   map[string][]byte
	asks   []map[string]any
	server *httptest.Server
}

var documentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

const documentLimit = 1 << 20

func newStandInDinah(t *testing.T) *standInDinah {
	d := &standInDinah{docs: map[string][]byte{}, limit: backend.MaxDocuments}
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
	if d.before != nil {
		var in struct{ Op, Name string }
		json.Unmarshal(raw, &in)
		d.before(tool, in.Op, in.Name)
	}
	if tool == "host.ask" && d.asked != nil {
		d.asked()
	}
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
		if d.fail != nil && (in.Op == "write" || in.Op == "delete") {
			if fails, done := d.fail(in.Op, in.Name); fails {
				if done {
					d.applyLocked(in.Op, in.Name, in.Document)
				}
				return nil, fmt.Errorf("the %s of %s failed", in.Op, in.Name)
			}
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
			if _, ok := d.docs[in.Name]; !ok && len(d.docs) >= d.limit {
				return nil, fmt.Errorf("an extension keeps at most %d documents", d.limit)
			}
			d.docs[in.Name] = slices.Clone(in.Document)
			return map[string]any{"found": true}, nil
		case "delete":
			delete(d.docs, in.Name)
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
		if _, ok := Permissions[a.Name]; !ok {
			t.Fatalf("action %s has no draft permissions", a.Name)
		}
	}
	if !slices.Equal(names, backend.ActionNames) {
		t.Fatalf("the manifest's actions %v differ from the backend's %v", names, backend.ActionNames)
	}
	if len(Permissions) != len(names) {
		t.Fatal("a draft permission belongs to no action")
	}
}

// TestEachActionDeclaresItsEffect holds the manifest to the effect levels
// agreed for the actions an agent may call: an action that can ask a model
// spends the person's usage, so it is network, and Dinah asks the person
// before an agent runs it.
func TestEachActionDeclaresItsEffect(t *testing.T) {
	want := map[string]string{
		"models": "read", "tables": "read", "open": "read",
		"advance": "network", "new-table": "network", "play": "network",
		"pause": "local", "end": "local", "leave": "local", "add-player": "local", "move": "local",
	}
	m := Manifest()
	if len(m.Actions) != len(want) {
		t.Fatalf("%d actions, %d effect levels agreed", len(m.Actions), len(want))
	}
	for _, a := range m.Actions {
		if a.Effect != want[a.Name] {
			t.Fatalf("%s declares %q, want %q", a.Name, a.Effect, want[a.Name])
		}
		// A read action is pure unless it needs models.ask, which the SDK
		// counts as effectful: listing the models needs it.
		if pure := a.Effect == "read" && !sdk.Effectful(a.Permissions); pure != (a.Replay == "pure") {
			t.Fatalf("%s is %s with replay %s", a.Name, a.Effect, a.Replay)
		}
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
		for _, o := range turn["options"].([]any) {
			if o.(map[string]any)["kind"] == "check" {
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

// TestALongGameKeepsEachHandInADocument plays a long game at the largest
// table with every seat talking. The table's own document stays small,
// since each finished hand is a document of its own.
func TestALongGameKeepsEachHandInADocument(t *testing.T) {
	if testing.Short() {
		t.Skip("a long game")
	}
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	seats := strings.TrimSuffix(strings.Repeat(`{"kind": "model", "provider": "prov", "model": "small"},`, 6), ",")
	created := do(t, b, dinah, "new-table", `{"title": "Long", "settings": {"talkBetweenHands": true}, "game": {"startingStack": 2000}, "seats": [`+seats+`]}`)
	id := created["table"].(string)
	hands := 0.0
	for guard := 0; guard < 100000 && hands < 60; guard++ {
		out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
		step := out["step"].(map[string]any)
		if step["kind"] == "hand-over" {
			hands = step["hand"].(float64)
		}
		if step["kind"] == "stopped" {
			t.Fatalf("the game stopped after %v hands", hands)
		}
	}
	table := len(dinah.docs["table-"+id])
	largest := 0
	for n := 1; n <= 60; n++ {
		doc, ok := dinah.docs[engine.HandKey(id, n)]
		if !ok {
			t.Fatalf("hand %d has no document", n)
		}
		largest = max(largest, len(doc))
	}
	t.Logf("after 60 hands the table is %d bytes and its largest hand %d bytes", table, largest)
	if table > 100<<10 || largest > 100<<10 {
		t.Fatalf("the table is %d bytes and a hand %d", table, largest)
	}
}

// TestPruningDropsTheLeastRecentlyPlayedTablesOldestHandsFirst gives the
// store a small document limit and plays two tables. When the store is
// full, the oldest hands of the table played least recently go first, no
// table's own document is dropped, and a dropped hand reads as pruned.
func TestPruningDropsTheLeastRecentlyPlayedTablesOldestHandsFirst(t *testing.T) {
	dinah := newStandInDinah(t)
	dinah.limit = 30
	b := backend.New(Game, seeds())
	b.MaxDocuments = 30
	clock := time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC)
	b.SetClock(func() time.Time { clock = clock.Add(time.Second); return clock })
	seats := `[{"kind": "model", "provider": "prov", "model": "small"}, {"kind": "model", "provider": "prov", "model": "small"}]`
	play := func(id string, hands float64) {
		t.Helper()
		for done := 0.0; done < hands; {
			out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
			if step := out["step"].(map[string]any); step["kind"] == "hand-over" {
				done++
			}
		}
	}
	a := do(t, b, dinah, "new-table", `{"title": "A", "seats": `+seats+`}`)["table"].(string)
	play(a, 10)
	c := do(t, b, dinah, "new-table", `{"title": "B", "seats": `+seats+`}`)["table"].(string)
	play(c, 25)
	if n := len(dinah.docs); n > 30 {
		t.Fatalf("the store holds %d documents", n)
	}
	for _, doc := range []string{"table-" + a, "table-" + c} {
		if _, ok := dinah.docs[doc]; !ok {
			t.Fatalf("%s was dropped", doc)
		}
	}
	if _, ok := dinah.docs[engine.HandKey(a, 1)]; ok {
		t.Fatal("table A, played least recently, kept its oldest hand")
	}
	if _, ok := dinah.docs[engine.HandKey(c, 25)]; !ok {
		t.Fatal("table B lost its newest hand")
	}
	// A hand that was dropped reads as pruned, and a kept one still reads.
	fresh := backend.New(Game, seeds())
	if _, err := fresh.Hand(bg, dinah.host(), a, 1); !errors.Is(err, engine.ErrPruned) {
		t.Fatalf("reading a dropped hand gave %v", err)
	}
	if rec, err := fresh.Hand(bg, dinah.host(), c, 25); err != nil || rec.Number != 25 {
		t.Fatalf("reading a kept hand gave %+v, %v", rec.Number, err)
	}
}

func (d *standInDinah) applyLocked(op, name string, doc json.RawMessage) {
	switch op {
	case "write":
		if _, ok := d.docs[name]; ok || len(d.docs) < d.limit {
			d.docs[name] = slices.Clone(doc)
		}
	case "delete":
		delete(d.docs, name)
	}
}

func TestGameSettingsAreHeldToPortableLimits(t *testing.T) {
	for settings, ok := range map[string]bool{
		`{"smallBlind": 1000000, "bigBlind": 1000000, "startingStack": 100000000}`: true,
		`{"smallBlind": 1, "bigBlind": 1, "startingStack": 1}`:                     true,
		`{"smallBlind": 1000000, "bigBlind": 1000001, "startingStack": 100000000}`: false,
		`{"smallBlind": 10, "bigBlind": 1000000, "startingStack": 100000001}`:      false,
		`{"smallBlind": 30, "bigBlind": 20, "startingStack": 1000}`:                false,
		`{"smallBlind": -1, "bigBlind": 20, "startingStack": 1000}`:                false,
		// The review's values, which overflowed 100 times the big blind.
		`{"smallBlind": 10, "bigBlind": 1000000000000000000, "startingStack": 7000000000000000000}`: false,
	} {
		if _, err := Rules(json.RawMessage(settings)); (err == nil) != ok {
			t.Fatalf("%s: accepted %v, want %v (%v)", settings, err == nil, ok, err)
		}
	}
	var schema struct {
		Properties struct {
			Game struct {
				Properties map[string]struct {
					Maximum int64 `json:"maximum"`
				} `json:"properties"`
			} `json:"game"`
		} `json:"properties"`
	}
	for _, a := range Manifest().Actions {
		if a.Name == "new-table" {
			json.Unmarshal(a.InputSchema, &schema)
		}
	}
	p := schema.Properties.Game.Properties
	if p["smallBlind"].Maximum != 1000000 || p["bigBlind"].Maximum != 1000000 || p["startingStack"].Maximum != 100000000 {
		t.Fatalf("the manifest's maxima are %+v", p)
	}
}

// TestTheHandLimitIsATableSetting opens Hold 'Em tables with no hand limit
// by default, with a limit set, and with one over the maximum.
func TestTheHandLimitIsATableSetting(t *testing.T) {
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	plain := do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)
	if strings.Contains(fmt.Sprint(plain["view"]), "handLimit") {
		t.Fatalf("Hold 'Em has a hand limit by default: %v", plain["view"])
	}
	limited := do(t, b, dinah, "new-table", `{"title": "T", "settings": {"handLimit": 2}, "seats": `+twoModels+`}`)
	id := limited["table"].(string)
	for guard := 0; guard < 500; guard++ {
		out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
		if out["step"].(map[string]any)["status"] == "finished" {
			view := out["view"].(map[string]any)
			if view["hand"].(float64) != 2 || view["winners"] == nil {
				t.Fatalf("the game ended at hand %v with winners %v", view["hand"], view["winners"])
			}
			break
		}
	}
	if _, err := b.Do(bg, dinah.host(), "new-table", json.RawMessage(`{"title": "T", "settings": {"handLimit": 1001}, "seats": `+twoModels+`}`)); err == nil {
		t.Fatal("a hand limit over the maximum was accepted")
	}
}

// TestTheManifestDeclaresItsPermissions checks that the manifest asks for
// models.ask and data.private, and gives each action exactly the ones it
// needs, so that Dinah lets each action call only its own host services.
func TestTheManifestDeclaresItsPermissions(t *testing.T) {
	m := Manifest()
	if !slices.Equal(m.Permissions, []string{"models.ask", "data.private"}) {
		t.Fatalf("the manifest asks for %v", m.Permissions)
	}
	want := map[string][]string{
		"models": {"models.ask"}, "advance": {"models.ask", "data.private"},
		"tables": {"data.private"}, "new-table": {"data.private"}, "open": {"data.private"}, "play": {"data.private"},
		"move": {"data.private"}, "pause": {"data.private"}, "end": {"data.private"}, "add-player": {"data.private"}, "leave": {"data.private"},
	}
	for _, a := range m.Actions {
		if !slices.Equal(a.Permissions, want[a.Name]) {
			t.Fatalf("%s asks for %v, want %v", a.Name, a.Permissions, want[a.Name])
		}
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
}
