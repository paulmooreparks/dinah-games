package extension

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/backend/backendtest"
)

// TestSpadesTakesAnEmptySettingsObjectHoweverItIsSpaced opens tables
// through the backend with the empty settings object written in several
// ways, and refuses settings Spades does not take.
func TestSpadesTakesAnEmptySettingsObjectHoweverItIsSpaced(t *testing.T) {
	dinah := backendtest.New(t, backend.MaxDocuments)
	b := backend.New(Game, seeds())
	seat := `{"kind": "model", "provider": "prov", "model": "small"}`
	seats := `[` + strings.Repeat(seat+",", 3) + seat + `]`
	open := func(game string) error {
		input := `{"title": "T", "seats": ` + seats + `}`
		if game != "" {
			input = `{"title": "T", "game": ` + game + `, "seats": ` + seats + `}`
		}
		_, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(input))
		return err
	}
	for _, game := range []string{"", "{}", "{ }", "{\n}", "{\r\n\t }", "null"} {
		if err := open(game); err != nil {
			t.Fatalf("%q was refused: %v", game, err)
		}
	}
	for _, game := range []string{`{"target": 300}`, `{"smallBlind": 10}`, `[]`, `5`, `"x"`, `true`} {
		if err := open(game); err == nil {
			t.Fatalf("%q was accepted", game)
		}
	}
	if _, err := Rules(json.RawMessage("{} []")); err == nil {
		t.Fatal("settings with more after them were accepted")
	}
}
