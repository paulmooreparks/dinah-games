package holdem

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

// The limits that bound a saved Hold 'Em table, as docs/design.md gives
// them. The engine's own limits are mirrored here, so that a change to one
// of them fails this test until the budget is looked at again.
const (
	seatsEver     = engine.MaxSeatsEver // 24
	playersAtOnce = 6
	talkLines     = engine.MaxTalkPerHand // 50
	talkBytes     = engine.MaxTalk        // 200
	nameBytes     = 40
	bioBytes      = 400
	textBytes     = 100 // a seat's provider and model
	detailBytes   = 300 // the private detail of a move made for a seat
	unitNames     = 8
	unitBytes     = 32
	capUnitBytes  = 40   // the usage cap's unit, checked by the backend
	titleRunes    = 100  // the table's title, clipped by the backend
	gameSettings  = 1024 // the game settings, checked by the backend
	fallbackMoves = 30   // checks and folds, the only moves made for a seat
	numberWidth   = 20   // the widest whole number JSON writes, with a sign
)

// maxUnits are the most usage units a table keeps, each name distinct and
// of the most bytes, every one of them a character JSON writes in six.
func maxUnits() map[string]float64 {
	units := map[string]float64{}
	for u := 0; u < unitNames; u++ {
		units[esc(unitBytes-1)+string(rune(u+1))] = -math.MaxFloat64
	}
	return units
}

// esc is a text of n characters that JSON writes in six bytes each.
func esc(n int) string { return strings.Repeat("<", n) }

func size(t *testing.T, v any) int {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return len(raw)
}

// maxMoves is the most moves a hand can have. Every bet, raise or call
// puts at least a big blind into the pot, apart from: at most six all-ins
// for less than that (short raises or short calls, one per player), the
// calls of a short raise's increment (at most five each), and the small
// blind's completion of the big blind. All the chips in play are at most
// 24 buy-ins of 100 big blinds. To those come at most 24 checks, one per
// player and round, and 6 folds.
func maxMoves() int {
	return seatsEver*MaxBuyIn + 6 + 6*5 + 1 + playersAtOnce*4 + playersAtOnce
}

// budget adds up the largest each bounded part of a saved table can be.
func budget(t *testing.T) (table, hand int, parts map[string]int) {
	allChips := seatsEver * MaxBuyIn * MaxBlind
	units := maxUnits()
	stacks := map[engine.SeatID]int{}
	for i := 1; i <= seatsEver; i++ {
		stacks[engine.SeatID(i)] = allChips
	}
	gameState := size(t, holdemGame{Stacks: stacks, Button: seatsEver, Hands: math.MaxInt64})
	seat := size(t, engine.Seat{ID: seatsEver, Kind: engine.ModelSeat, Name: esc(nameBytes), Bio: esc(bioBytes),
		Provider: esc(textBytes), Model: esc(textBytes), Joining: true, Leaving: true, Left: true, Introduced: true,
		Moves: math.MaxInt64, Faults: math.MaxInt64})
	handName := strings.Repeat("x", 64)
	var pots []holdemPot
	var shown []holdemSeatView
	ids := []engine.SeatID{19, 20, 21, 22, 23, 24}
	for i := 0; i < playersAtOnce; i++ {
		pots = append(pots, holdemPot{Amount: allChips, Winners: ids, Eligible: ids, Hand: handName})
		shown = append(shown, holdemSeatView{Seat: seatsEver, Stack: allChips, Bet: allChips, Total: allChips, Folded: true, AllIn: true,
			Cards: []string{"As", "Ks"}, HandName: handName})
	}
	summary, _ := json.Marshal(holdemSummary{Board: []string{"As", "Ks", "Qs", "Js", "Ts"}, Pots: pots, Shown: shown})
	event := func(kind string, detail any, audience engine.Audience) engine.Event {
		raw, _ := json.Marshal(detail)
		return engine.Event{Kind: kind, Seat: seatsEver, Audience: audience, Detail: raw}
	}
	intro := event("introduce", map[string]string{"name": esc(nameBytes), "bio": esc(bioBytes)}, engine.Everyone)
	say := event("say", map[string]string{"text": esc(talkBytes)}, engine.Everyone)
	fallback := event("fallback", map[string]string{"move": "check", "reason": "answered with a move that is not allowed"}, engine.Everyone)
	detail := event("fallback-detail", map[string]string{"detail": esc(detailBytes)}, engine.OnlySeats(seatsEver))
	seedNote := event("seed", map[string]string{"seed": strings.Repeat("f", 64)}, engine.Everyone)
	note := func(e engine.Event) int { return size(t, engine.Note{At: -maxMoves(), Event: e}) + 1 }
	move := size(t, engine.RecordedMove{Seat: seatsEver, Hand: seatsEver, Move: engine.Move{Kind: "raise", Amount: allChips}, Fallback: true}) + 1
	var seed engine.Seed
	for i := range seed {
		seed[i] = 255
	}

	parts = map[string]int{
		"seats":     seatsEver * (seat + 1),
		"standings": seatsEver * (size(t, engine.Standing{Seat: seatsEver, Score: allChips, Dealt: true}) + 1),
		"game":      gameState,
		"usage":     (2 + seatsEver + 2) * (size(t, units) + numberWidth + 4),
		"recent":    3 * (size(t, engine.HandSummary{Number: math.MaxInt64, Summary: summary}) + 1),
		"lobby":     playersAtOnce * (size(t, intro) + size(t, say) + 2),
		"talkDue":   playersAtOnce * (numberWidth + 1),
		"settings": size(t, engine.Settings{Pace: math.MaxInt64, TurnLimit: math.MaxInt64, UsageCapUnit: esc(capUnitBytes),
			UsageCap: -math.MaxFloat64, TalkBetweenHands: true, HandLimit: engine.MaxHandLimit}),
		"winners":         seatsEver * (numberWidth + 1),
		"meta":            6*titleRunes + gameSettings + 200,
		"hand: seed":      size(t, seed),
		"hand: game":      gameState,
		"hand: seats":     playersAtOnce * (numberWidth + 1),
		"hand: moves":     maxMoves() * move,
		"hand: talk":      talkLines * note(say),
		"hand: fallback":  fallbackMoves * (note(fallback) + note(detail)),
		"hand: lobby":     playersAtOnce * (note(intro) + note(say)),
		"hand: seed note": note(seedNote),
		"overhead":        4096, // the field names, brackets and the small fields
	}
	for _, v := range parts {
		table += v
	}
	// A finished hand's document is the hand, its summary and its usage.
	for k, v := range parts {
		if strings.HasPrefix(k, "hand: ") {
			hand += v
		}
	}
	hand += size(t, summary) + size(t, units) + 4096
	return table, hand, parts
}

// TestASavedTableIsBoundedWellUnderTheDocumentLimit adds up each part of a
// saved table at its largest, and requires the sum, and that of a finished
// hand's document, to be under Dinah's 1 MiB limit.
func TestASavedTableIsBoundedWellUnderTheDocumentLimit(t *testing.T) {
	table, hand, parts := budget(t)
	for _, k := range []string{"seats", "standings", "winners", "game", "usage", "recent", "lobby", "talkDue", "settings", "meta",
		"hand: seed", "hand: game", "hand: seats", "hand: moves", "hand: talk", "hand: fallback", "hand: lobby", "hand: seed note", "overhead"} {
		t.Logf("%-16s %7d bytes", k, parts[k])
	}
	t.Logf("a table is at most %d bytes and a finished hand %d, against a limit of %d; a hand has at most %d moves", table, hand, 1<<20, maxMoves())
	if table >= 1<<20 || hand >= 1<<20 {
		t.Fatalf("the bound of %d bytes for a table, or %d for a hand, is not under 1 MiB", table, hand)
	}
}

// TestTheFullestTableFitsItsBudget builds a table with every bounded part
// filled to its largest, the hand in progress being a raising war between
// the two biggest stacks played by the rules at the largest blinds, saves
// it, and checks that it fits the budget.
func TestTheFullestTableFitsItsBudget(t *testing.T) {
	table, _, _ := budget(t)
	rules := Rules{SmallBlind: MaxBlind, BigBlind: MaxBlind, StartingStack: MaxBuyIn * MaxBlind}
	allChips := seatsEver * rules.StartingStack

	var seats []engine.Seat
	for i := 1; i <= seatsEver; i++ {
		seats = append(seats, engine.Seat{ID: engine.SeatID(i), Kind: engine.ModelSeat, Name: esc(nameBytes), Bio: esc(bioBytes),
			Provider: esc(textBytes), Model: esc(textBytes), Left: i <= seatsEver-playersAtOnce, Introduced: true,
			Moves: math.MaxInt64, Faults: math.MaxInt64})
	}
	active := []engine.SeatID{19, 20, 21, 22, 23, 24}
	big := (allChips - 4*rules.BigBlind) / 2
	stacks := map[engine.SeatID]int{19: big, 20: big, 21: rules.BigBlind, 22: rules.BigBlind, 23: rules.BigBlind, 24: rules.BigBlind}
	for i := 1; i <= seatsEver-playersAtOnce; i++ {
		stacks[engine.SeatID(i)] = 0
	}
	game, _ := json.Marshal(holdemGame{Stacks: stacks, Button: 18, Hands: math.MaxInt32})

	var seed engine.Seed
	hand, _, err := rules.Deal(game, active, seed)
	if err != nil {
		t.Fatal(err)
	}
	rec := engine.HandRecord{Number: math.MaxInt32, Seed: seed, GameBefore: game, Seats: active}
	event := func(kind string, seat engine.SeatID, detail any, audience engine.Audience) engine.Event {
		raw, _ := json.Marshal(detail)
		return engine.Event{Kind: kind, Seat: seat, Audience: audience, Detail: raw}
	}
	var lobby []engine.Event
	for _, s := range active {
		intro := event("introduce", s, map[string]string{"name": esc(nameBytes), "bio": esc(bioBytes)}, engine.Everyone)
		say := event("say", s, map[string]string{"text": esc(talkBytes)}, engine.Everyone)
		lobby = append(lobby, intro, say)
		rec.Notes = append(rec.Notes, engine.Note{At: -1, Event: intro}, engine.Note{At: -1, Event: say})
	}
	for len(hand.Turns()) > 0 {
		turn := hand.Turns()[0]
		var m engine.Move
		for _, o := range turn.Options {
			if (turn.Seat == 19 || turn.Seat == 20) && o.Ranged() && o.Min < o.Max {
				m = engine.Move{Kind: o.Kind, Amount: o.Min}
			}
		}
		if m.Kind == "" {
			m = hand.Fallback(turn)
		}
		if _, err := hand.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
		rec.Moves = append(rec.Moves, engine.RecordedMove{Seat: turn.Seat, Hand: turn.Hand, Move: m})
		if m.Kind == "fold" || len(hand.Turns()) == 0 {
			if len(hand.Turns()) == 0 {
				rec.Moves = rec.Moves[:len(rec.Moves)-1] // leave the hand in progress
			}
			if m.Kind != "fold" {
				break
			}
		}
	}
	for i := 0; i < talkLines; i++ {
		rec.Notes = append(rec.Notes, engine.Note{At: i % len(rec.Moves), Event: event("say", 19, map[string]string{"text": esc(talkBytes)}, engine.Everyone)})
	}
	for i := 0; i < fallbackMoves; i++ {
		at := i % len(rec.Moves)
		rec.Notes = append(rec.Notes,
			engine.Note{At: at, Event: event("fallback", 21, map[string]string{"move": "check", "reason": "answered with a move that is not allowed"}, engine.Everyone)},
			engine.Note{At: at, Event: event("fallback-detail", 21, map[string]string{"detail": esc(detailBytes)}, engine.OnlySeats(21))})
	}

	units := maxUnits()
	usageSeats := map[string]any{}
	for i := 1; i <= seatsEver; i++ {
		usageSeats[fmt.Sprint(i)] = units
	}
	handName := strings.Repeat("x", 64)
	var pots []holdemPot
	var shown []holdemSeatView
	for i := 0; i < playersAtOnce; i++ {
		pots = append(pots, holdemPot{Amount: allChips, Winners: active, Eligible: active, Hand: handName})
		shown = append(shown, holdemSeatView{Seat: 24, Stack: allChips, Bet: allChips, Total: allChips, Folded: true, AllIn: true, Cards: []string{"As", "Ks"}, HandName: handName})
	}
	summary, _ := json.Marshal(holdemSummary{Board: []string{"As", "Ks", "Qs", "Js", "Ts"}, Pots: pots, Shown: shown})
	standings := make([]engine.Standing, seatsEver)
	for i := range standings {
		standings[i] = engine.Standing{Seat: engine.SeatID(i + 1), Score: allChips, Dealt: true}
	}
	meta, _ := json.Marshal(map[string]any{"title": esc(titleRunes), "created": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		"game": json.RawMessage(`{"smallBlind":` + fmt.Sprint(MaxBlind) + `,"bigBlind":` + fmt.Sprint(MaxBlind) + `,"startingStack":` + fmt.Sprint(rules.StartingStack) + strings.Repeat(" ", 0) + `}`)})
	doc, _ := json.Marshal(map[string]any{
		"settings": engine.Settings{Pace: math.MaxInt64, TurnLimit: math.MaxInt64, UsageCapUnit: esc(capUnitBytes), UsageCap: -math.MaxFloat64, TalkBetweenHands: true},
		"seats":    seats, "status": "playing", "game": json.RawMessage(game), "standings": standings,
		"hands": math.MaxInt32, "played": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		"recent": []engine.HandSummary{{Number: math.MaxInt64, Summary: summary}, {Number: math.MaxInt64, Summary: summary}, {Number: math.MaxInt64, Summary: summary}},
		"meta":   json.RawMessage(meta), "lobby": lobby, "talkDue": active, "current": rec,
		"usage": map[string]any{"game": units, "seats": usageSeats, "hands": map[string]any{"2147483647": units, "2147483646": units}},
	})

	data := enginetest.NewMemData()
	data.Save(bg, engine.TableKey("full"), doc)
	tb, err := engine.OpenTable(bg, data, "full", rules, enginetest.SeedSource(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := tb.Pause(bg, true); err != nil { // one real save
		t.Fatal(err)
	}
	saved, _ := data.Load(bg, engine.TableKey("full"))
	t.Logf("the fullest table, with a hand of %d moves, saves as %d bytes, against a budget of %d", len(rec.Moves), len(saved), table)
	if len(saved) > table {
		t.Fatalf("the fullest table is %d bytes, over its budget of %d", len(saved), table)
	}
}
