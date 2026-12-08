// Package extension is the Dinah extension that plays No-Limit Texas Hold
// 'Em: its manifest and its game settings, on the shared backend.
package extension

import (
	"bytes"
	"encoding/json"
	"fmt"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/holdem"
)

const (
	ID      = "com.parkscomputing.dinah-holdem"
	Version = "0.1.0"
)

// Settings are a Hold 'Em table's game settings. The zero value of each
// takes its default.
type Settings struct {
	SmallBlind    int `json:"smallBlind,omitempty"`
	BigBlind      int `json:"bigBlind,omitempty"`
	StartingStack int `json:"startingStack,omitempty"`
}

// Defaults are the site's: blinds of 10 and 20, and 1,000 chips each.
var Defaults = Settings{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}

// Rules makes the rules for a table from its game settings.
func Rules(raw json.RawMessage) (engine.Rules, error) {
	s := Defaults
	if len(bytes.TrimSpace(raw)) > 0 && string(bytes.TrimSpace(raw)) != "null" {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		var in Settings
		if err := d.Decode(&in); err != nil {
			return nil, fmt.Errorf("reading the game settings: %w", err)
		}
		if in.SmallBlind != 0 {
			s.SmallBlind = in.SmallBlind
		}
		if in.BigBlind != 0 {
			s.BigBlind = in.BigBlind
		}
		if in.StartingStack != 0 {
			s.StartingStack = in.StartingStack
		}
	}
	if s.SmallBlind < 1 || s.BigBlind < s.SmallBlind || s.StartingStack < s.BigBlind || s.StartingStack > holdem.MaxBuyIn*s.BigBlind {
		return nil, fmt.Errorf("the small blind must be at least 1, the big blind at least the small one, and the starting stack from one to %d big blinds", holdem.MaxBuyIn)
	}
	return holdem.Rules{SmallBlind: s.SmallBlind, BigBlind: s.BigBlind, StartingStack: s.StartingStack}, nil
}

// Game is Hold 'Em for the shared backend.
var Game = backend.Game{Rules: Rules}

// DraftPermissions are the permissions each action needs from the host
// services that the extension SDK adds after v0.1.3: models.ask to list and
// ask models, and data.private to keep the tables. Until a released SDK
// accepts them, the manifest leaves them out, so it is a draft: Dinah
// refuses those host calls from an extension that has not declared them.
var DraftPermissions = map[string][]string{
	"models":     {"models.ask"},
	"tables":     {"data.private"},
	"new-table":  {"data.private"},
	"open":       {"data.private"},
	"play":       {"data.private"},
	"advance":    {"models.ask", "data.private"},
	"move":       {"data.private"},
	"pause":      {"data.private"},
	"end":        {"data.private"},
	"add-player": {"data.private"},
	"leave":      {"data.private"},
}

const (
	tableRef = `"table":{"type":"string","pattern":"^[0-9a-f]{24}$"}`
	seat     = `{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"enum":["person","model"]},"provider":{"type":"string","maxLength":200},"model":{"type":"string","maxLength":200},"name":{"type":"string","maxLength":100},"bio":{"type":"string","maxLength":1000}}}`
)

var actions = []struct {
	name, title, description, input, effect string
}{
	{"models", "Models", "Lists the person's configured models that can play.", `{"type":"object","additionalProperties":false}`, sdk.EffectRead},
	{"tables", "Tables", "Lists the Hold 'Em tables, newest first.", `{"type":"object","additionalProperties":false}`, sdk.EffectRead},
	{"new-table", "New table", "Opens a new table with its seats and settings, and starts play.", `{"type":"object","additionalProperties":false,"required":["title","seats"],"properties":{"title":{"type":"string","maxLength":100},"settings":{"type":"object","additionalProperties":false,"properties":{"turnSeconds":{"type":"integer","minimum":0,"maximum":600},"paceMs":{"type":"integer","minimum":0,"maximum":60000},"usageCap":{"type":"number","minimum":0},"usageCapUnit":{"type":"string","maxLength":40},"talkBetweenHands":{"type":"boolean"}}},"game":{"type":"object","additionalProperties":false,"properties":{"smallBlind":{"type":"integer","minimum":1},"bigBlind":{"type":"integer","minimum":1},"startingStack":{"type":"integer","minimum":1}}},"seats":{"type":"array","minItems":2,"maxItems":6,"items":` + seat + `}}}`, sdk.EffectNetwork},
	{"open", "Open table", "Returns a table as its owner may see it.", `{"type":"object","additionalProperties":false,"required":["table"],"properties":{` + tableRef + `}}`, sdk.EffectRead},
	{"play", "Play", "Starts or resumes play at a paused table. The window then calls advance, which asks the models for their moves.", `{"type":"object","additionalProperties":false,"required":["table"],"properties":{` + tableRef + `}}`, sdk.EffectNetwork},
	{"advance", "Advance", "Makes one step of play: deals, asks one model seat for its move, introduction or talk, or ends a hand. Asking a model spends the person's provider usage.", `{"type":"object","additionalProperties":false,"required":["table"],"properties":{` + tableRef + `}}`, sdk.EffectNetwork},
	{"move", "Move", "Makes the person's move.", `{"type":"object","additionalProperties":false,"required":["table","move"],"properties":{` + tableRef + `,"move":{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"type":"string","maxLength":40},"value":{"type":"string","maxLength":40},"amount":{"type":"integer","minimum":0}}},"say":{"type":"string","maxLength":1000}}}`, sdk.EffectLocal},
	{"pause", "Pause", "Pauses the table when the hand in progress ends, or takes back a pause not yet in effect. A paused table resumes only through play.", `{"type":"object","additionalProperties":false,"required":["table","on"],"properties":{` + tableRef + `,"on":{"type":"boolean"}}}`, sdk.EffectLocal},
	{"end", "End game", "Ends the game for good when the hand in progress ends, or takes that back.", `{"type":"object","additionalProperties":false,"required":["table","on"],"properties":{` + tableRef + `,"on":{"type":"boolean"}}}`, sdk.EffectLocal},
	{"add-player", "Add a player", "Seats a player, at once between hands or when the hand in progress ends.", `{"type":"object","additionalProperties":false,"required":["table","seat"],"properties":{` + tableRef + `,"seat":` + seat + `}}`, sdk.EffectLocal},
	{"leave", "Remove after this hand", "Removes a seat when the hand in progress ends, or takes that back.", `{"type":"object","additionalProperties":false,"required":["table","seat","on"],"properties":{` + tableRef + `,"seat":{"type":"integer","minimum":1},"on":{"type":"boolean"}}}`, sdk.EffectLocal},
}

// Manifest is the extension's manifest. It is a draft: see
// DraftPermissions. Its two windows are the list of tables and a table.
func Manifest() sdk.Manifest {
	m := sdk.Manifest{
		ID: ID, Version: Version, Contract: 1,
		Title:       "Texas Hold 'Em",
		Description: "No-Limit Texas Hold 'Em, played by the AI models you have configured, with a seat for you if you want one.",
		Publisher:   sdk.Publisher{Name: "Paul Parks"},
		Backends:    map[string]string{"windows": "bin/dinah-holdem.exe", "linux": "bin/dinah-holdem", "darwin": "bin/dinah-holdem-darwin"},
		Views: []sdk.View{
			{ID: "tables", Title: "Hold 'Em", Glyph: "diamond", Page: "web/tables.html"},
			{ID: "table", Title: "Hold 'Em Table", Glyph: "diamond", Page: "web/table.html"},
		},
	}
	for _, a := range actions {
		replay := "once"
		if a.effect == sdk.EffectRead {
			replay = "pure"
		}
		m.Actions = append(m.Actions, sdk.Action{Name: a.name, Title: a.title, Description: a.description,
			InputSchema: json.RawMessage(a.input), OutputSchema: json.RawMessage(`{"type":"object"}`), Replay: replay, Effect: a.effect})
	}
	return m
}
