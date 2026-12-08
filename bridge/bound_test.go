package bridge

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

// The limits that bound a saved Bridge table. The engine's are mirrored, so
// a change to one of them fails this test until the budget is looked at
// again. Bridge has its own budget, since its auction can be long: at most
// three passes, then each of the 35 bids with up to eight calls after it
// (pass, pass, double, pass, pass, redouble, pass, pass), and a last pass,
// which is 319 calls; then 52 cards.
const (
	seatsEver   = engine.MaxSeatsEver // 24
	positions   = 4
	longest     = 319
	decisions   = longest + 52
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

// longestAuction is the longest auction the rules allow, from the dealer.
func longestAuction() []string {
	out := []string{"pass", "pass", "pass"}
	for level := 1; level <= 7; level++ {
		for s := Clubs; s <= NoTrumps; s++ {
			out = append(out, BidName(level, s), "pass", "pass", "double", "pass", "pass", "redouble", "pass", "pass")
		}
	}
	return append(out, "pass")
}

// maxGame is the largest carried game the checks allow: three deals scored
// at the bound, the most deals dealt, and every seat that could have left.
func maxGame() game {
	high := 3 * MaxDealPoints
	g := game{Seats: [4]engine.SeatID{21, 22, 23, 24}, Deal: 3, Hands: MaxHands - 1, Totals: [2]int{high, high}, Below: [2]int{99, 99}}
	for s := 1; s <= seatsEver-positions; s++ {
		g.Left = append(g.Left, engine.Standing{Seat: engine.SeatID(s), Score: high})
	}
	return g
}

func event(kind string, seat engine.SeatID, detail any, audience engine.Audience) engine.Event {
	raw, _ := json.Marshal(detail)
	return engine.Event{Kind: kind, Seat: seat, Audience: audience, Detail: raw}
}

func TestTheLongestAuctionIsAllowedAndEndsTheAuction(t *testing.T) {
	h := deal(t, nil)
	auction := longestAuction()
	if len(auction) != longest {
		t.Fatalf("the longest auction has %d calls", len(auction))
	}
	calls(t, h, auction...)
	if h.phase != playing || h.contract.String() != "7NTXX" {
		t.Fatalf("the longest auction left phase %d and contract %s", h.phase, h.contract)
	}
}

// TestASavedBridgeTableIsBoundedUnderTheDocumentLimit budgets each bounded
// part of a saved Bridge table at its largest, requires the sum to be under
// Dinah's 1 MiB limit, then fills every part, saves the table and checks it
// fits the budget.
func TestASavedBridgeTableIsBoundedUnderTheDocumentLimit(t *testing.T) {
	g := maxGame()
	seat := engine.Seat{ID: seatsEver, Kind: engine.ModelSeat, Name: esc(nameBytes), Bio: esc(bioBytes), Provider: esc(textBytes),
		Model: esc(textBytes), Joining: true, Leaving: true, Left: true, Introduced: true, Moves: math.MaxInt64, Faults: math.MaxInt64}
	high := Deals * MaxDealPoints
	sum, _ := json.Marshal(summary{Deal: Deals, Contract: "7NTXX", Declarer: seatsEver, Tricks: 13,
		Score:     Result{Made: true, Below: high, Overtricks: high, Insult: high, Slam: high, Undertricks: high},
		GameBonus: high, PartBonus: high, Below: [2]int{99, 99}, Totals: [2]int{high, high}, Vulnerable: [2]bool{true, true},
		Seats: g.Seats, Over: true})
	intro := event("introduce", seatsEver, map[string]string{"name": esc(nameBytes), "bio": esc(bioBytes)}, engine.Everyone)
	say := event("say", seatsEver, map[string]string{"text": esc(talkBytes)}, engine.Everyone)
	fallback := event("fallback", seatsEver, map[string]string{"move": "play As", "reason": "answered with a move that is not allowed"}, engine.Everyone)
	detail := event("fallback-detail", seatsEver, map[string]string{"detail": esc(detailBytes)}, engine.OnlySeats(seatsEver))
	seedNote := event("seed", 0, map[string]string{"seed": strings.Repeat("f", 64)}, engine.Everyone)
	note := func(e engine.Event) int { return size(t, engine.Note{At: -decisions, Event: e}) + 1 }
	move := max(size(t, engine.RecordedMove{Seat: seatsEver, Hand: seatsEver, Move: engine.Move{Kind: "play", Value: "As"}, Fallback: true}),
		size(t, engine.RecordedMove{Seat: seatsEver, Hand: seatsEver, Move: engine.Move{Kind: "redouble"}, Fallback: true}),
		size(t, engine.RecordedMove{Seat: seatsEver, Hand: seatsEver, Move: engine.Move{Kind: "bid", Value: "7NT"}, Fallback: true})) + 1
	var seed engine.Seed
	for i := range seed {
		seed[i] = 255
	}
	gameSize := size(t, g)
	units := maxUnits()
	settings := engine.Settings{Pace: math.MaxInt64, TurnLimit: math.MaxInt64, UsageCapUnit: esc(40), UsageCap: -math.MaxFloat64, TalkBetweenHands: true, HandLimit: engine.MaxHandLimit}
	parts := map[string]int{
		"seats":          seatsEver * (size(t, seat) + 1),
		"standings":      seatsEver * (size(t, engine.Standing{Seat: seatsEver, Score: high, Dealt: true}) + 1),
		"winners":        seatsEver * (numberWidth + 1),
		"game":           gameSize,
		"usage":          (2 + seatsEver + 2) * (size(t, units) + numberWidth + 4),
		"recent":         3 * (size(t, engine.HandSummary{Number: math.MaxInt64, Summary: sum}) + 1),
		"lobby":          positions * (size(t, intro) + size(t, say) + 2),
		"talkDue":        positions * (numberWidth + 1),
		"settings":       size(t, settings),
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
	t.Logf("a Bridge table is at most %d bytes: %v", budget, parts)
	if budget >= 1<<20 {
		t.Fatalf("the Bridge budget of %d bytes is not under 1 MiB", budget)
	}

	// The fullest table: every part at its largest, and a deal in progress
	// after the longest auction, in which the table moved for a seat at
	// every decision.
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
	auction := longestAuction()
	for len(h.Turns()) > 0 && len(h.trick)+4*h.tricks < 51 {
		turn := h.Turns()[0]
		m := h.Fallback(turn)
		if at := len(rec.Moves); at < len(auction) {
			m = engine.Move{Kind: auction[at]}
			if auction[at][0] >= '1' && auction[at][0] <= '7' {
				m = engine.Move{Kind: "bid", Value: auction[at]}
			}
		}
		m = turn.Canonical(m)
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
	if len(rec.Moves) != longest+51 {
		t.Fatalf("the fullest deal has %d moves", len(rec.Moves))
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
		standings[i] = engine.Standing{Seat: engine.SeatID(i + 1), Score: high, Dealt: i >= seatsEver-positions}
	}
	usageSeats := map[string]any{}
	for i := 1; i <= seatsEver; i++ {
		usageSeats[fmt.Sprint(i)] = units
	}
	meta, _ := json.Marshal(map[string]any{"title": esc(titleRunes), "created": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), "game": map[string]any{}})
	doc, _ := json.Marshal(map[string]any{
		"settings": settings,
		"seats":    seats, "status": "playing", "game": json.RawMessage(raw), "standings": standings,
		"hands": MaxHands, "played": time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		"recent": []engine.HandSummary{{Number: math.MaxInt64, Summary: sum}, {Number: math.MaxInt64, Summary: sum}, {Number: math.MaxInt64, Summary: sum}},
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
	t.Logf("the fullest Bridge table, with %d moves made for seats, saves as %d bytes, against a budget of %d", len(rec.Moves), len(saved), budget)
	if len(saved) > budget {
		t.Fatalf("the fullest Bridge table is %d bytes, over its budget of %d", len(saved), budget)
	}
}
