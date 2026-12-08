package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

// TestAHandKeepsFallbackDetailUpToItsBudgetThenOnlyReasons records many
// moves made for seats in one hand, each with the most detail a fallback
// can have, and some with a short detail after the budget is spent. The
// hand keeps whole details while they fit, then for every later one only
// the public reason and a private marker, even when a later detail is short
// enough to fit.
func TestAHandKeepsFallbackDetailUpToItsBudgetThenOnlyReasons(t *testing.T) {
	rec := &engine.HandRecord{Number: 1}
	long := strings.Repeat("<", 300) // the most detail a fallback has, six bytes a character once escaped
	for i := 0; i < 40; i++ {
		detail := long
		if i%5 == 4 {
			detail = "short"
		}
		seat := engine.SeatID(i%4 + 1)
		engine.NoteFallback(rec, seat, engine.Move{Kind: "play", Value: "As"}, "did not answer in time", detail)
		rec.Moves = append(rec.Moves, engine.RecordedMove{Seat: seat, Hand: seat, Move: engine.Move{Kind: "play", Value: "As"}, Fallback: true})
	}
	kept, keptBytes, dropped, public := 0, 0, 0, 0
	for _, n := range rec.Notes {
		e := n.Event
		switch e.Kind {
		case "fallback":
			public++
			if !e.Audience.Everyone || string(e.Detail) != `{"move":"play As","reason":"did not answer in time"}` {
				t.Fatalf("a public reason changed: %s", e.Detail)
			}
		case "fallback-detail":
			if dropped > 0 {
				t.Fatalf("a detail was kept after one was dropped, at move %d", n.At)
			}
			kept++
			keptBytes += len(e.Detail)
		case "fallback-detail-dropped":
			dropped++
			if len(e.Audience.Seats) != 1 || e.Audience.Seats[0] != e.Seat || e.Audience.Everyone || len(e.Detail) != 0 {
				t.Fatalf("a marker reaches %+v with %s", e.Audience, e.Detail)
			}
		}
	}
	t.Logf("%d details kept in %d bytes, %d dropped", kept, keptBytes, dropped)
	if public != 40 || kept+dropped != 40 || dropped == 0 || kept == 0 {
		t.Fatalf("%d public reasons, %d details kept and %d dropped", public, kept, dropped)
	}
	if keptBytes > engine.MaxFallbackDetail || keptBytes+len(`{"detail":"`)+6*300+len(`"}`) <= engine.MaxFallbackDetail {
		t.Fatalf("%d bytes kept: over the budget of %d, or another whole detail would have fitted", keptBytes, engine.MaxFallbackDetail)
	}
}

// TestATableKeepsFallbackDetailWithinItsBudget plays a hand of the trick
// game at the table with every model failing at every card with a message
// longer than the engine keeps. Every card is played for its seat with the
// public reason, the
// details are kept until the budget is spent, and every marker after that
// reaches only its own seat.
func TestATableKeepsFallbackDetailWithinItsBudget(t *testing.T) {
	tb, players, _ := trickTable(t, 4)
	for _, in := range players.Seats() {
		in.Script = func(_ context.Context, d engine.Decision, _ int) (engine.Answer, error) {
			// Each seat bids, so that the hand is played, and fails at
			// every card.
			for _, o := range d.Turn.Options {
				if o.Kind == "bid" {
					return engine.Answer{Move: engine.Move{Kind: "bid", Amount: o.Min}}, nil
				}
			}
			return engine.Answer{}, errors.New(strings.Repeat("<", 1000))
		}
	}
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(engine.Step) bool { return tb.Finished() == 1 }, nil)
	rec := enginetest.History(t, tb)[0]
	public, kept, keptBytes, dropped := 0, 0, 0, 0
	for _, e := range rec.Entries {
		switch e.Kind {
		case "fallback":
			public++
			if !e.Audience.Everyone || !strings.Contains(string(e.Detail), "could not be asked for a move") {
				t.Fatalf("a public reason is %s", e.Detail)
			}
		case "fallback-detail":
			kept++
			keptBytes += len(e.Detail)
			if dropped > 0 {
				t.Fatal("a detail was kept after one was dropped")
			}
		case "fallback-detail-dropped":
			dropped++
			for _, v := range []engine.SeatID{1, 2, 3, 4} {
				if e.Audience.Sees(engine.Viewer{Seat: v}) != (v == e.Seat) {
					t.Fatalf("seat %d's marker reaches seat %d wrongly", e.Seat, v)
				}
			}
		}
	}
	t.Logf("%d moves made for seats: %d details kept in %d bytes, %d dropped", public, kept, keptBytes, dropped)
	if public != len(rec.Moves)-4 || kept+dropped != public || kept == 0 || dropped == 0 || keptBytes > engine.MaxFallbackDetail {
		t.Fatalf("%d moves, %d public reasons, %d details kept in %d bytes, %d dropped", len(rec.Moves), public, kept, keptBytes, dropped)
	}
}
