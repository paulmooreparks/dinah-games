package holdem

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

// worstTableBytes is the documented bound on a saved Hold 'Em table, in
// docs/design.md.
const worstTableBytes = 512 << 10

// TestTheLargestTableTheLimitsAllowFitsItsBound builds the largest saved
// table the limits allow and saves it. Every text is at its longest and
// made of a character JSON writes in six bytes. 24 seats have sat down,
// six are at the table, and all the chips 24 buy-ins bring are in play.
// The hand in progress is a raising war between the two big stacks played
// by the rules, with the most talk and the most moves made for seats.
func TestTheLargestTableTheLimitsAllowFitsItsBound(t *testing.T) {
	text := func(n int) string { return strings.Repeat("<", n) }
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: MaxBuyIn * 20}
	allChips := engine.MaxSeatsEver * rules.StartingStack

	var seats []map[string]any
	for i := 1; i <= engine.MaxSeatsEver; i++ {
		seats = append(seats, map[string]any{"id": i, "kind": "model", "name": text(40), "bio": text(400),
			"provider": text(100), "model": text(100), "left": i <= engine.MaxSeatsEver-6, "introduced": true, "moves": 99999, "faults": 99999})
	}
	active := []engine.SeatID{19, 20, 21, 22, 23, 24}
	big := (allChips - 4*rules.BigBlind) / 2
	stacks := map[engine.SeatID]int{19: big, 20: big, 21: 20, 22: 20, 23: 20, 24: 20}
	for i := 1; i <= 18; i++ {
		stacks[engine.SeatID(i)] = 0
	}
	game, _ := json.Marshal(holdemGame{Stacks: stacks, Button: 18, Hands: 9999})

	// The hand in progress: the big stacks raise by the least they may
	// until one is all in, and the others fold.
	var seed engine.Seed
	hand, _, err := rules.Deal(game, active, seed)
	if err != nil {
		t.Fatal(err)
	}
	rec := engine.HandRecord{Number: 10000, Seed: seed, GameBefore: game, Seats: active}
	talk := func(at int, seat engine.SeatID) engine.Note {
		said, _ := json.Marshal(map[string]string{"text": text(engine.MaxTalk)})
		return engine.Note{At: at, Event: engine.Event{Kind: "say", Seat: seat, Audience: engine.Everyone, Detail: said}}
	}
	for i, s := range active {
		intro, _ := json.Marshal(map[string]string{"name": text(40), "bio": text(400)})
		rec.Notes = append(rec.Notes, engine.Note{At: -1, Event: engine.Event{Kind: "introduce", Seat: s, Audience: engine.Everyone, Detail: intro}}, talk(-1, active[i]))
	}
	fallbacks := 0
	for {
		turns := hand.Turns()
		if len(turns) == 0 {
			break
		}
		turn := turns[0]
		var m engine.Move
		for _, o := range turn.Options {
			switch {
			case (turn.Seat == 19 || turn.Seat == 20) && o.Ranged() && o.Min < o.Max:
				m = engine.Move{Kind: o.Kind, Amount: o.Min}
			case m.Kind == "" && o.Kind == "call" && (turn.Seat == 19 || turn.Seat == 20):
				m = engine.Move{Kind: "call"}
			}
		}
		if m.Kind == "" {
			m = hand.Fallback(turn)
		}
		at := len(rec.Moves)
		if m.Kind == "check" || m.Kind == "fold" {
			if fallbacks < 30 {
				fallbacks++
				pub, _ := json.Marshal(map[string]string{"move": m.Kind, "reason": "answered with a move that is not allowed"})
				priv, _ := json.Marshal(map[string]string{"detail": text(300)})
				rec.Notes = append(rec.Notes,
					engine.Note{At: at, Event: engine.Event{Kind: "fallback", Seat: turn.Seat, Audience: engine.Everyone, Detail: pub}},
					engine.Note{At: at, Event: engine.Event{Kind: "fallback-detail", Seat: turn.Seat, Audience: engine.OnlySeats(turn.Seat), Detail: priv}})
			}
		}
		if len(rec.Notes) < 2*6+engine.MaxTalkPerHand {
			rec.Notes = append(rec.Notes, talk(at, turn.Seat))
		}
		if _, err := hand.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
		rec.Moves = append(rec.Moves, engine.RecordedMove{Seat: turn.Seat, Hand: turn.Hand, Move: m})
		if len(hand.Turns()) == 0 || (turn.Seat == 19 || turn.Seat == 20) && m.Kind == "call" {
			break
		}
	}
	// Leave the hand in progress, one move short of its end.
	if len(hand.Turns()) == 0 {
		rec.Moves = rec.Moves[:len(rec.Moves)-1]
	}

	units := map[string]float64{}
	for u := 0; u < 8; u++ {
		units[fmt.Sprintf("%032d", u)] = 1e15
	}
	usageSeats := map[string]any{}
	for i := 1; i <= engine.MaxSeatsEver; i++ {
		usageSeats[fmt.Sprint(i)] = units
	}
	summary, _ := json.Marshal(map[string]any{"board": []string{"As", "Ks", "Qs", "Js", "Ts"}, "pots": make([]holdemPot, 6), "shown": make([]holdemSeatView, 6)})
	var lobby []engine.Event
	for _, s := range active {
		intro, _ := json.Marshal(map[string]string{"name": text(40), "bio": text(400)})
		said, _ := json.Marshal(map[string]string{"text": text(engine.MaxTalk)})
		lobby = append(lobby, engine.Event{Kind: "introduce", Seat: s, Audience: engine.Everyone, Detail: intro},
			engine.Event{Kind: "say", Seat: s, Audience: engine.Everyone, Detail: said})
	}
	doc, _ := json.Marshal(map[string]any{
		"settings": map[string]any{"usageCapUnit": text(40), "usageCap": 1e15},
		"seats":    seats, "status": "playing", "game": json.RawMessage(game),
		"standings": make([]engine.Standing, engine.MaxSeatsEver),
		"hands":     10000, "first": 9001,
		"recent": []engine.HandSummary{{Number: 9997, Summary: summary}, {Number: 9998, Summary: summary}, {Number: 9999, Summary: summary}},
		"meta":   map[string]any{"title": text(100), "created": "2026-12-09T00:00:00Z", "game": map[string]int{"smallBlind": 10, "bigBlind": 20, "startingStack": rules.StartingStack}},
		"lobby":  lobby, "talkDue": active, "current": rec,
		"usage": map[string]any{"game": units, "seats": usageSeats, "hands": map[string]any{"10000": units}},
	})

	data := enginetest.NewMemData()
	data.Save(bg, engine.TableKey("big"), doc)
	tb, err := engine.OpenTable(bg, data, "big", rules, enginetest.SeedSource(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := tb.Pause(bg, true); err != nil { // one real save
		t.Fatal(err)
	}
	saved, _ := data.Load(bg, engine.TableKey("big"))
	// The raising war above stops short of the most moves a hand can have.
	// Every bet, raise or call puts at least a big blind into the pot, save
	// the calls of the at most six short all-ins and those all-ins, so a
	// hand has at most allChips/bigBlind such moves, 36 more for the short
	// all-ins and their calls, and at most 24 checks and 6 folds. Each move
	// it did not reach is counted at the size of the longest it made.
	maxMoves := allChips/rules.BigBlind + 36 + 24 + 6
	longest := 0
	for _, m := range rec.Moves {
		raw, _ := json.Marshal(m)
		longest = max(longest, len(raw)+1)
	}
	worst := len(saved) + (maxMoves-len(rec.Moves))*longest
	t.Logf("%d moves in the hand of at most %d; the table saves as %d bytes, at most %d with every move, against a bound of %d",
		len(rec.Moves), maxMoves, len(saved), worst, worstTableBytes)
	if worst > worstTableBytes {
		t.Fatalf("the largest table is %d bytes, over its bound of %d", worst, worstTableBytes)
	}
}
