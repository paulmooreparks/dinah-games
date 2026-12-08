package extension

import (
	"encoding/json"
	"testing"

	"github.com/paulmooreparks/dinah-games/holdem"
)

// TestHoldemSettingsAreParsedAsJSON reads the game settings as JSON, so
// that an empty object is accepted however it is spaced, and refuses
// anything but one object of known settings.
func TestHoldemSettingsAreParsedAsJSON(t *testing.T) {
	for _, game := range []string{"", "{}", "{ }", "{\n}", "{\r\n\t }", "null", "{\n \"bigBlind\": 40\n}"} {
		r, err := Rules(json.RawMessage(game))
		if err != nil {
			t.Fatalf("%q was refused: %v", game, err)
		}
		if game != "{\n \"bigBlind\": 40\n}" && r != (holdem.Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}) {
			t.Fatalf("%q gave %+v", game, r)
		}
	}
	for _, game := range []string{`{"unknown": 1}`, `[]`, `5`, `"x"`, `{} []`, `{"bigBlind": 40} {"bigBlind": 99}`} {
		if _, err := Rules(json.RawMessage(game)); err == nil {
			t.Fatalf("%q was accepted", game)
		}
	}
}
