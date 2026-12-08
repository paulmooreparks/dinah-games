package extension

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/backend/backendtest"
	"github.com/paulmooreparks/dinah-games/engine"
)

var bg = context.Background()

func seeds() *rand.ChaCha8 {
	var k [32]byte
	k[0] = 11
	return rand.NewChaCha8(k)
}

func do(t *testing.T, b *backend.Backend, d *backendtest.Dinah, action, input string) map[string]any {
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

// TestTheManifestSharesTheActionsAndEffectLevels holds the Bridge manifest
// to the same actions and effect levels as every game's, with exactly four
// seats a table.
func TestTheManifestSharesTheActionsAndEffectLevels(t *testing.T) {
	m := Manifest()
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"models": "read", "tables": "read", "open": "read",
		"advance": "network", "new-table": "network", "play": "network",
		"pause": "local", "end": "local", "leave": "local", "add-player": "local", "move": "local",
	}
	var names []string
	for _, a := range m.Actions {
		names = append(names, a.Name)
		pure := a.Effect == "read" && !sdk.Effectful(a.Permissions)
		if a.Effect != want[a.Name] || pure != (a.Replay == "pure") || !slices.Equal(a.Permissions, backend.Permissions[a.Name]) {
			t.Fatalf("%s declares %q with replay %q", a.Name, a.Effect, a.Replay)
		}
	}
	if !slices.Equal(names, backend.ActionNames) || len(want) != len(names) {
		t.Fatalf("the actions %v differ from the backend's %v", names, backend.ActionNames)
	}
	if !slices.Equal(m.Permissions, []string{"models.ask", "data.private"}) {
		t.Fatalf("the manifest asks for %v", m.Permissions)
	}
	if m.ID != ID || m.Backends["windows"] != "bin/dinah-bridge.exe" || m.Backends["linux"] != "bin/dinah-bridge" || m.Backends["darwin"] != "bin/dinah-bridge-darwin" {
		t.Fatalf("the manifest's identity is %s, %v", m.ID, m.Backends)
	}
	var schema struct {
		Properties struct {
			Seats struct {
				MinItems, MaxItems int
			} `json:"seats"`
		} `json:"properties"`
	}
	for _, a := range m.Actions {
		if a.Name == "new-table" {
			json.Unmarshal(a.InputSchema, &schema)
		}
	}
	if schema.Properties.Seats.MinItems != 4 || schema.Properties.Seats.MaxItems != 4 {
		t.Fatalf("a table takes %+v seats", schema.Properties.Seats)
	}
}

var (
	playable = regexp.MustCompile(`- play ([2-9TJQKA][shdc])`)
	opening  = regexp.MustCompile(`- bid 1C\n`)
)

// TestAGameRunsThroughTheHostServices opens a Bridge table through the
// backend and plays two deals with the models answering through the host:
// the dealer opens one club and the others pass. The hand limit defaults to
// 20, and a table of other than four, or with game settings, is refused.
func TestAGameRunsThroughTheHostServices(t *testing.T) {
	dinah := backendtest.New(t, backend.MaxDocuments)
	dinah.Answer = func(input string) string {
		switch {
		case strings.Contains(input, "introduce yourself"):
			return `{"name": "Bridger", "bio": "I count points."}`
		case opening.MatchString(input):
			return `{"move": "bid", "value": "1C"}`
		case strings.Contains(input, "- pass\n"):
			return `{"move": "pass"}`
		}
		if m := playable.FindStringSubmatch(input); m != nil {
			return `{"move": "play", "value": "` + m[1] + `"}`
		}
		return `{}`
	}
	b := backend.New(Game, seeds())
	seat := `{"kind": "model", "provider": "prov", "model": "small"}`
	seats := `[` + strings.Repeat(seat+",", 3) + seat + `]`
	created := do(t, b, dinah, "new-table", `{"title": "Friday", "seats": `+seats+`}`)
	id := created["table"].(string)
	if !strings.Contains(fmt.Sprint(created["view"]), "handLimit:20") {
		t.Fatalf("the hand limit is not Bridge's 20: %v", created["view"])
	}
	hands := 0.0
	for guard := 0; guard < 500 && hands < 2; guard++ {
		out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
		if step := out["step"].(map[string]any); step["kind"] == "hand-over" {
			hands = step["hand"].(float64)
		}
	}
	if hands != 2 {
		t.Fatal("two deals were not played")
	}
	doc, ok := dinah.Document(engine.HandKey(id, 2))
	if !ok || !strings.Contains(string(doc), `"contract":"1C"`) {
		t.Fatalf("the second deal has no document, or not the contract the models bid: %s", doc)
	}
	if _, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "T", "game": {"deals": 8}, "seats": `+seats+`}`)); err == nil {
		t.Fatal("game settings Bridge does not take were accepted")
	}
	if _, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "T", "seats": [`+seat+`,`+seat+`]}`)); err == nil {
		t.Fatal("a table of two was opened")
	}
}

// TestBridgeTakesAnEmptySettingsObjectHoweverItIsSpaced opens tables with
// the empty settings object written in several ways, and refuses settings
// Bridge does not take.
func TestBridgeTakesAnEmptySettingsObjectHoweverItIsSpaced(t *testing.T) {
	for _, game := range []string{"", "{}", "{ }", "{\n}", "{\r\n\t }", "null"} {
		if _, err := Rules(json.RawMessage(game)); err != nil {
			t.Fatalf("%q was refused: %v", game, err)
		}
	}
	for _, game := range []string{`{"deals": 8}`, `[]`, `5`, `"x"`, `true`, `{} []`} {
		if _, err := Rules(json.RawMessage(game)); err == nil {
			t.Fatalf("%q was accepted", game)
		}
	}
}
