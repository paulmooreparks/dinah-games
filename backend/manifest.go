package backend

import (
	"encoding/json"
	"fmt"

	sdk "github.com/paulmooreparks/dinah-extension-go"
)

// Permissions are the permissions each action needs from the host:
// models.ask to list and ask models, and data.private to keep the tables.
// The extension SDK accepts them from v0.1.4.
var Permissions = map[string][]string{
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
	{"tables", "Tables", "Lists the %s tables, newest first.", `{"type":"object","additionalProperties":false}`, sdk.EffectRead},
	{"new-table", "New table", "Opens a new table with its seats and settings, and starts play.", `{"type":"object","additionalProperties":false,"required":["title","seats"],"properties":{"title":{"type":"string","maxLength":100},"settings":{"type":"object","additionalProperties":false,"properties":{"turnSeconds":{"type":"integer","minimum":0,"maximum":600},"paceMs":{"type":"integer","minimum":0,"maximum":60000},"usageCap":{"type":"number","minimum":0},"usageCapUnit":{"type":"string","maxLength":40},"talkBetweenHands":{"type":"boolean"},"handLimit":{"type":"integer","minimum":0,"maximum":1000}}},"game":%s,"seats":{"type":"array","minItems":%d,"maxItems":%d,"items":` + seat + `}}}`, sdk.EffectNetwork},
	{"open", "Open table", "Returns a table as its owner may see it.", `{"type":"object","additionalProperties":false,"required":["table"],"properties":{` + tableRef + `}}`, sdk.EffectRead},
	{"play", "Play", "Starts or resumes play at a paused table. The window then calls advance, which asks the models for their moves.", `{"type":"object","additionalProperties":false,"required":["table"],"properties":{` + tableRef + `}}`, sdk.EffectNetwork},
	{"advance", "Advance", "Makes one step of play: deals, asks one model seat for its move, introduction or talk, or ends a hand. Asking a model spends the person's provider usage.", `{"type":"object","additionalProperties":false,"required":["table"],"properties":{` + tableRef + `}}`, sdk.EffectNetwork},
	{"move", "Move", "Makes the person's move.", `{"type":"object","additionalProperties":false,"required":["table","move"],"properties":{` + tableRef + `,"move":{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"type":"string","maxLength":40},"value":{"type":"string","maxLength":40},"amount":{"type":"integer","minimum":0}}},"say":{"type":"string","maxLength":1000}}}`, sdk.EffectLocal},
	{"pause", "Pause", "Pauses the table when the hand in progress ends, or takes back a pause not yet in effect. A paused table resumes only through play.", `{"type":"object","additionalProperties":false,"required":["table","on"],"properties":{` + tableRef + `,"on":{"type":"boolean"}}}`, sdk.EffectLocal},
	{"end", "End game", "Ends the game for good when the hand in progress ends, or takes that back.", `{"type":"object","additionalProperties":false,"required":["table","on"],"properties":{` + tableRef + `,"on":{"type":"boolean"}}}`, sdk.EffectLocal},
	{"add-player", "Add a player", "Seats a player, at once between hands or when the hand in progress ends.", `{"type":"object","additionalProperties":false,"required":["table","seat"],"properties":{` + tableRef + `,"seat":` + seat + `}}`, sdk.EffectLocal},
	{"leave", "Remove after this hand", "Removes a seat when the hand in progress ends, or takes that back.", `{"type":"object","additionalProperties":false,"required":["table","seat","on"],"properties":{` + tableRef + `,"seat":{"type":"integer","minimum":1},"on":{"type":"boolean"}}}`, sdk.EffectLocal},
}

// Identity is what makes one game's extension its own. The actions, their
// schemas and their effect levels are shared by every game.
type Identity struct {
	ID, Version, Title, Description string
	Binary                          string // the backend program's name, such as dinah-holdem
	GameName                        string // the game's name in a sentence, such as Hold 'Em
	TablesTitle, TableTitle         string // the titles of the list of tables and of a table
	Glyph                           string
	GameSchema                      string // the JSON schema of the new-table action's game settings
	MinSeats, MaxSeats              int
}

// Manifest builds a game's extension manifest. Its two windows are the list
// of tables and a table.
func Manifest(id Identity) sdk.Manifest {
	m := sdk.Manifest{
		ID: id.ID, Version: id.Version, Contract: 1,
		Title:       id.Title,
		Description: id.Description,
		Publisher:   sdk.Publisher{Name: "Paul Parks"},
		Backends:    map[string]string{"windows": "bin/" + id.Binary + ".exe", "linux": "bin/" + id.Binary, "darwin": "bin/" + id.Binary + "-darwin"},
		Permissions: []string{sdk.PermissionModelsAsk, sdk.PermissionDataPrivate},
		Views: []sdk.View{
			{ID: "tables", Title: id.TablesTitle, Glyph: id.Glyph, Page: "web/tables.html"},
			{ID: "table", Title: id.TableTitle, Glyph: id.Glyph, Page: "web/table.html"},
		},
	}
	for _, a := range actions {
		// A read-only action may be replayed, unless it needs a permission
		// the SDK counts as effectful: listing models needs models.ask, the
		// permission that also asks them, so it runs once like the rest.
		replay := "once"
		if a.effect == sdk.EffectRead && !sdk.Effectful(Permissions[a.name]) {
			replay = "pure"
		}
		description, input := a.description, a.input
		switch a.name {
		case "tables":
			description = fmt.Sprintf(description, id.GameName)
		case "new-table":
			input = fmt.Sprintf(input, id.GameSchema, id.MinSeats, id.MaxSeats)
		}
		m.Actions = append(m.Actions, sdk.Action{Name: a.name, Title: a.title, Description: description,
			InputSchema: json.RawMessage(input), OutputSchema: json.RawMessage(`{"type":"object"}`), Permissions: Permissions[a.name], Replay: replay, Effect: a.effect})
	}
	return m
}
