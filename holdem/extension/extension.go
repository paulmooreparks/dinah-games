// Package extension is the Dinah extension that plays No-Limit Texas Hold
// 'Em: its manifest and its game settings, on the shared backend.
package extension

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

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
		// One object and nothing after it.
		if _, err := d.Token(); err != io.EOF {
			return nil, fmt.Errorf("reading the game settings: there is more after the settings")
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
	r := holdem.Rules{SmallBlind: s.SmallBlind, BigBlind: s.BigBlind, StartingStack: s.StartingStack}
	if err := r.Check(); err != nil {
		return nil, err
	}
	if s.StartingStack < s.BigBlind {
		return nil, fmt.Errorf("the starting stack must be at least the big blind")
	}
	return r, nil
}

// Game is Hold 'Em for the shared backend.
var Game = backend.Game{Rules: Rules}

// DraftPermissions are the permissions each action needs; see
// backend.DraftPermissions.
var DraftPermissions = backend.DraftPermissions

// Identity is the Hold 'Em extension's own part of its manifest.
var Identity = backend.Identity{
	ID: ID, Version: Version,
	Title:       "Texas Hold 'Em",
	Description: "No-Limit Texas Hold 'Em, played by the AI models you have configured, with a seat for you if you want one.",
	Binary:      "dinah-holdem",
	GameName:    "Hold 'Em",
	TablesTitle: "Hold 'Em", TableTitle: "Hold 'Em Table",
	Glyph:      "diamond",
	GameSchema: `{"type":"object","additionalProperties":false,"properties":{"smallBlind":{"type":"integer","minimum":1,"maximum":1000000},"bigBlind":{"type":"integer","minimum":1,"maximum":1000000},"startingStack":{"type":"integer","minimum":1,"maximum":100000000}}}`,
	MinSeats:   2, MaxSeats: 6,
}

// Manifest is the extension's manifest, a draft until the SDK release that
// accepts its permissions.
func Manifest() sdk.Manifest { return backend.Manifest(Identity) }
