// Package extension is the Dinah extension that plays partnership Spades:
// its manifest identity and its game settings, on the shared backend.
package extension

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/spades"
)

const (
	ID      = "com.parkscomputing.dinah-spades"
	Version = "0.1.0"
)

// Rules makes the rules for a table. Spades is played by Pagat's standard
// rules, so a table takes no game settings; its hand limit, 100 by
// default, is a table setting.
func Rules(raw json.RawMessage) (engine.Rules, error) {
	if t := bytes.TrimSpace(raw); len(t) > 0 && string(t) != "null" {
		// An object with no members, however it is spaced, and nothing after it.
		var members map[string]json.RawMessage
		d := json.NewDecoder(bytes.NewReader(t))
		if err := d.Decode(&members); err != nil || members == nil || len(members) > 0 {
			return nil, fmt.Errorf("Spades takes no game settings")
		}
		if _, err := d.Token(); err != io.EOF {
			return nil, fmt.Errorf("Spades takes no game settings")
		}
	}
	return spades.Rules{}, nil
}

// Game is Spades for the shared backend.
var Game = backend.Game{Rules: Rules}

// Identity is the Spades extension's own part of its manifest.
var Identity = backend.Identity{
	ID: ID, Version: Version,
	Title:       "Spades",
	Description: "Partnership Spades, played by the AI models you have configured, with a seat for you if you want one.",
	Binary:      "dinah-spades",
	GameName:    "Spades",
	TablesTitle: "Spades", TableTitle: "Spades Table",
	Glyph:      "diamond",
	GameSchema: `{"type":"object","additionalProperties":false,"properties":{}}`,
	MinSeats:   4, MaxSeats: 4,
}

// Manifest is the extension's manifest, a draft until the SDK release that
// accepts its permissions.
func Manifest() sdk.Manifest { return backend.Manifest(Identity) }
