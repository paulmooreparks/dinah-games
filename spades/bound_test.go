package spades

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

// The limits that bound a saved Spades table. The engine's are mirrored, so
// a change to one of them fails this test until the budget is looked at
// again. Spades has its own budget: a hand has only 56 decisions, but the
// table may move for a seat on every one of them.
const (
	seatsEver   = engine.MaxSeatsEver // 24
	positions   = 4
	decisions   = 4 + 52 // four bids and 52 cards
	talkLines   = engine.MaxTalkPerHand
	talkBytes   = engine.MaxTalk
	nameBytes   = 40
	bioBytes    = 400
	textBytes   = 100
	detailBytes = 300
	unitNames   = 8
	unitBytes   = 32
	titleRunes  = 100
	numberWidth = 20
)

func esc(n int) string { return strings.Repeat("<", n) }

func size(t *testing.T, v any) int {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return len(raw)
}

func maxUnits() map[string]float64 {
	units := map[string]float64{}
	for u := 0; u < unitNames; u++ {
		units[esc(unitBytes-1)+string(rune(u+1))] = -math.MaxFloat64
	}
	return units
}

// maxGame is the largest carried game the checks allow: the most hands,
// scores at their bound, and every seat that could have left.
func maxGame() game {
	_, fall := Standard.perHand()
	bound := (MaxHands - 1) * fall
	g := game{Seats: [4]engine.SeatID{21, 22, 23, 24}, Scores: [2]int{-bound, -bound}, Bags: [2]int{9, 9}, Dealer: 3, Hands: MaxHands - 1}
	for s := 1; s <= seatsEver-positions; s++ {
		g.Left = append(g.Left, engine.Standing{Seat: engine.SeatID(s), Score: -bound})
	}
	return g
}

func event(kind string, seat engine.SeatID, detail any, audience engine.Audience) engine.Event {
	raw, _ := json.Marshal(detail)
	return engine.Event{Kind: kind, Seat: seat, Audience: audience, Detail: raw}
}

// TestASavedSpadesTableIsBoundedUnderTheDocumentLimit budgets each bounded
// part of a saved Spades table at its largest, requires the sum to be under
// Dinah's 1 MiB limit, then fills every part, saves the table and checks it
// fits the budget.
func TestASavedSpadesTableIsBoundedUnderTheDocumentLimit(t *testing.T) {
	g := maxGame()
	seat := engine.Seat{ID: seatsEver, Kind: engine.ModelSeat, Name: esc(nameBytes), Bio: esc(bioBytes), Provider: esc(textBytes),
		Model: esc(textBytes), Joining: true, Leaving: true, Left: true, Introduced: true, Moves: math.MaxInt64, Faults: math.MaxInt64}
	summary, _ := json.Marshal(result{Bids: [4]int{13, 13, 13, 13}, Tricks: [4]int{13, 13, 13, 13},
		Sides:  [2]SideResult{{Contract: 26, Tricks: 26, Made: true, Points: -math.MaxInt32, Bags: 13, Penalty: true}, {Contract: 26, Tricks: 26, Made: true, Points: -math.MaxInt32, Bags: 13, Penalty: true}},
		Scores: g.Scores, Bags: g.Bags, Winner: -1, Seats: g.Seats})
	intro := event("introduce", seatsEver, map[string]string{"name": esc(nameBytes), "bio": esc(bioBytes)}, engine.Everyone)
	say := event("say", seatsEver, map[string]string{"text": esc(talkBytes)}, engine.Everyone)
	fallback := event("fallback", seatsEver, map[string]string{"move": "play As", "reason": "answered with a move that is not allowed"}, engine.Everyone)
	detail := event("fallback-detail", seatsEver, map[string]string{"detail": esc(detailBytes)}, engine.OnlySeats(seatsEver))
	seedNote := event("seed", 0, map[string]string{"seed": strings.Repeat("f", 64)}, engine.Everyone)
	note := func(e engine.Event) int { return size(t, engine.Note{At: -decisions, Event: e}) + 1 }
	move := max(size(t, engine.RecordedMove{Seat: seatsEver, Hand: seatsEver, Move: engine.Move{Kind: "play", Value: "As"}, Fallback: true}),
		size(t, engine.RecordedMove{Seat: seatsEver, Hand: seatsEver, Move: engine.Move{Kind: "bid", Amount: 13}, Fallback: true})) + 1
	var seed engine.Seed
	for i := range seed {
		seed[i] = 255
	}
	gameSize := size(t, g)
	units := maxUnits()
	parts := map[string]int{
		"seats":          seatsEver * (size(t, seat) + 1),
		"standings":      seatsEver * (size(t, engine.Standing{Seat: seatsEver, Score: -math.MaxInt32, Dealt: true}) + 1),
		"winners":        seatsEver * (numberWidth + 1),
		"game":           gameSize,
		"usage":          (2 + seatsEver + 2) * (size(t, units) + numberWidth + 4),
		"recent":         3 * (size(t, engine.HandSummary{Number: math.MaxInt64, Summary: summary}) + 1),
		"lobby":          positions * (size(t, intro) + size(t, say) + 2),
		"talkDue":        positions * (numberWidth + 1),
		"settings":       size(t, engine.Settings{Pace: math.MaxInt64, TurnLimit: math.MaxInt64, UsageCapUnit: esc(40), UsageCap: -math.MaxFloat64, TalkBetweenHands: true, HandLimit: engine.MaxHandLimit}),
		"meta":           6*titleRunes + 1024 + 200,
		"hand: seed":     size(t, seed),
		"hand: game":     gameSize,
		"hand: seats":    positions * (numberWidth + 1),
		"hand: moves":    decisions * move,
		"hand: talk":     talkLines * note(say),
		"hand: fallback": decisions * (note(fallback) + note(detail)),
		"hand: lobby":    positions * (note(intro) + note(say)),
		"seed note":      note(seedNote),
		"overhead":       4096,
	}
	budget := 0
	for _, v := range parts {
		budget += v
	}
	t.Logf("a Spades table is at most %d bytes", budget)
	if budget >= 1<<20 {
		t.Fatalf("the Spades budget of %d bytes is not under 1 MiB", budget)
	}

	// The fullest table: every part at its largest, and a hand in progress
	// in which the table moved for a seat at every decision.
	raw, _ := json.Marshal(g)
	hd, _, err := Rules{}.Deal(raw, []engine.SeatID{21, 22, 23, 24}, seed)
	if err != nil {
		t.Fatal(err)
	}
	h := hd.(*hand)
	rec := engine.HandRecord{Number: MaxHands, Seed: seed, GameBefore: raw, Seats: []engine.SeatID{21, 22, 23, 24}}
	var lobby []engine.Event
	for _, s := range rec.Seats {
		in := event("introduce", s, map[string]string{"name": esc(nameBytes), "bio": esc(bioBytes)}, engine.Everyone)
		sa := event("say", s, map[string]string{"text": esc(talkBytes)}, engine.Everyone)
		lobby = append(lobby, in, sa)
		rec.Notes = append(rec.Notes, engine.Note{At: -1, Event: in}, engine.Note{At: -1, Event: sa})
	}
	for len(h.Turns()) > 0 && len(h.trick)+4*h.tricks < 51 {
		turn := h.Turns()[0]
		m := turn.Canonical(h.Fallback(turn))
		at := len(rec.Moves)
		rec.Notes = append(rec.Notes,
			engine.Note{At: at, Event: event("fallback", turn.Seat, map[string]string{"move": "play As", "reason": "answered with a move that is not allowed"}, engine.Everyone)},
			engine.Note{At: at, Event: event("fallback-detail", turn.Seat, map[string]string{"detail": esc(detailBytes)}, engine.OnlySeats(turn.Seat))})
		if at < talkLines {
			rec.Notes = append(rec.Notes, engine.Note{At: at, Event: event("say", turn.Seat, map[string]string{"text": esc(talkBytes)}, engine.Everyone)})
		}
		if _, err := h.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
		rec.Moves = append(rec.Moves, engine.RecordedMove{Seat: turn.Seat, Hand: turn.Hand, Move: m, Fallback: true})
	}
	var seats []engine.Seat
	for i := 1; i <= seatsEver; i++ {
		s := seat
		s.ID, s.Left = engine.SeatID(i), i <= seatsEver-positions
		s.Joining, s.Leaving = false, false
		seats = append(seats, s)
	}
	standings := make([]engine.Standing, seatsEver)
	for i := range standings {
		standings[i] = engine.Standing{Seat: engine.SeatID(i + 1), Score: g.Scores[0], Dealt: i >= seatsEver-positions}
	}
	usageSeats := map[string]any{}
	for i := 1; i <= seatsEver; i++ {
		usageSeats[fmt.Sprint(i)] = units
	}
	meta, _ := json.Marshal(map[string]any{"title": esc(titleRunes), "created": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), "game": map[string]any{}})
	doc, _ := json.Marshal(map[string]any{
		"settings": engine.Settings{Pace: math.MaxInt64, TurnLimit: math.MaxInt64, UsageCapUnit: esc(40), UsageCap: -math.MaxFloat64, TalkBetweenHands: true, HandLimit: engine.MaxHandLimit},
		"seats":    seats, "status": "playing", "game": json.RawMessage(raw), "standings": standings,
		"hands": MaxHands, "played": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		"recent": []engine.HandSummary{{Number: math.MaxInt64, Summary: summary}, {Number: math.MaxInt64, Summary: summary}, {Number: math.MaxInt64, Summary: summary}},
		"meta":   json.RawMessage(meta), "lobby": lobby, "talkDue": rec.Seats, "current": rec,
		"usage": map[string]any{"game": units, "seats": usageSeats, "hands": map[string]any{"999999": units, "1000000": units}},
	})
	data := enginetest.NewMemData()
	data.Save(context.Background(), engine.TableKey("full"), doc)
	tb, err := engine.OpenTable(context.Background(), data, "full", Rules{}, enginetest.SeedSource(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := tb.Pause(context.Background(), true); err != nil { // one real save
		t.Fatal(err)
	}
	saved, _ := data.Load(context.Background(), engine.TableKey("full"))
	t.Logf("the fullest Spades table, with %d moves made for seats, saves as %d bytes, against a budget of %d", len(rec.Moves), len(saved), budget)
	if len(saved) > budget {
		t.Fatalf("the fullest Spades table is %d bytes, over its budget of %d", len(saved), budget)
	}
}
