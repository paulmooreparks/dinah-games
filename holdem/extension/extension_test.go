package extension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/backend/backendtest"
	"github.com/paulmooreparks/dinah-games/engine"
)

// standIn starts the shared stand-in for Dinah's host services, keeping as
// many documents as Dinah does, and answers for every model as a cautious
// Hold 'Em player that folds unless it can check or call.
func standIn(t *testing.T) *backendtest.Dinah {
	d := backendtest.New(t, backend.MaxDocuments)
	var introduced atomic.Int64
	d.Answer = func(input string) string {
		switch {
		case strings.Contains(input, "introduce yourself"):
			return fmt.Sprintf(`{"name": "Bot %d", "bio": "I count cards."}`, introduced.Add(1))
		case strings.Contains(input, "- check\n"):
			return `{"action": "check"}`
		case strings.Contains(input, "- call "):
			return `{"action": "call", "say": "I'll see that."}`
		}
		return `{"action": "fold"}`
	}
	return d
}

var bg = context.Background()

func seeds() *rand.ChaCha8 {
	var k [32]byte
	k[0] = 42
	return rand.NewChaCha8(k)
}

func do(t *testing.T, b *backend.Backend, d *backendtest.Dinah, action string, input string) map[string]any {
	t.Helper()
	out, err := b.Do(bg, d.Host(), action, json.RawMessage(input))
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
	dinah := standIn(t)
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
	asks := dinah.Asks()
	if len(asks) == 0 || asks[0]["provider"] != "prov" || asks[0]["model"] != "small" || asks[0]["json"] != true {
		t.Fatalf("the models were not asked as configured: %v", asks[:1])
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
	dinah := standIn(t)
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
		if _, err := b.Do(bg, dinah.Host(), "move", json.RawMessage(`{"table": "`+id+`", "move": {"kind": "raise", "amount": 1}}`)); err == nil {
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
	dinah := standIn(t)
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
	tableDoc, _ := dinah.Document("table-" + id)
	table := len(tableDoc)
	largest := 0
	for n := 1; n <= 60; n++ {
		doc, ok := dinah.Document(engine.HandKey(id, n))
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
	dinah := standIn(t)
	dinah.SetLimit(30)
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
	if n := dinah.Count(); n > 30 {
		t.Fatalf("the store holds %d documents", n)
	}
	for _, doc := range []string{"table-" + a, "table-" + c} {
		if _, ok := dinah.Document(doc); !ok {
			t.Fatalf("%s was dropped", doc)
		}
	}
	if _, ok := dinah.Document(engine.HandKey(a, 1)); ok {
		t.Fatal("table A, played least recently, kept its oldest hand")
	}
	if _, ok := dinah.Document(engine.HandKey(c, 25)); !ok {
		t.Fatal("table B lost its newest hand")
	}
	// A hand that was dropped reads as pruned, and a kept one still reads.
	fresh := backend.New(Game, seeds())
	if _, err := fresh.Hand(bg, dinah.Host(), a, 1); !errors.Is(err, engine.ErrPruned) {
		t.Fatalf("reading a dropped hand gave %v", err)
	}
	if rec, err := fresh.Hand(bg, dinah.Host(), c, 25); err != nil || rec.Number != 25 {
		t.Fatalf("reading a kept hand gave %+v, %v", rec.Number, err)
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
	dinah := standIn(t)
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
	if _, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "T", "settings": {"handLimit": 1001}, "seats": `+twoModels+`}`)); err == nil {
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
