package engine_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

var bg = context.Background()

func trickTable(t *testing.T, seats int) (*engine.Table, *enginetest.StandIns, *enginetest.MemData) {
	t.Helper()
	data := enginetest.NewMemData()
	tb, err := engine.NewTable(bg, data, "t4", trickGame{cardsEach: 5}, engine.Settings{}, enginetest.SeedSource(9))
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < seats; i++ {
		id, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("T%d", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		players.Add(id, uint64(i+30), false)
	}
	return tb, players, data
}

// TestATrickGameWithPartnersBiddingAndADummyNeedsNoTableChange plays the
// test trick game at the table and checks design point G3: the declarer
// decides for the dummy's hand, the dummy is never asked to play, the
// dummy's cards are hidden until the opening lead, and a log line for a
// partnership reaches only that partnership.
func TestATrickGameWithPartnersBiddingAndADummyNeedsNoTableChange(t *testing.T) {
	tb, players, data := trickTable(t, 4)
	if got := tb.Partnerships(); fmt.Sprint(got) != "[[1 3] [2 4]]" {
		t.Fatalf("partnerships %v", got)
	}
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if len(tb.History()) == 6 {
			tb.End(bg, true)
		}
		rec := data.Current(t, "t4")
		if rec == nil {
			return false
		}
		hand, err := engine.Rebuild(trickGame{cardsEach: 5}, rec, nil)
		if err != nil {
			t.Fatal(err)
		}
		h := hand.(*trickHand)
		if h.declarer == engine.NoSeat || h.leadMade {
			return false
		}
		d := h.dummy()
		for _, v := range []engine.SeatID{1, 2, 3, 4} {
			if v == d {
				continue
			}
			view := string(tb.View(engine.Viewer{Seat: v}))
			for _, c := range h.hands[d] {
				if strings.Contains(view, `"`+c.String()+`"`) {
					t.Fatalf("seat %d sees the dummy's %s before the opening lead", v, c)
				}
			}
		}
		return false
	}, nil)
	dummyPlays := 0
	partner := map[engine.SeatID]engine.SeatID{1: 3, 3: 1, 2: 4, 4: 2}
	for _, rec := range tb.History() {
		var declarer engine.SeatID
		for _, e := range rec.Entries {
			if e.Kind == "contract" {
				declarer = e.Seat
			}
			if e.Kind == "partners-note" {
				for _, v := range []engine.SeatID{1, 2, 3, 4} {
					ours := v == declarer || v == partner[declarer]
					if e.Audience.Sees(engine.Viewer{Seat: v}) != ours {
						t.Fatalf("the partnership's note reaches seat %d wrongly", v)
					}
				}
			}
		}
		if declarer == engine.NoSeat {
			continue
		}
		dummy := partner[declarer]
		for _, m := range rec.Moves {
			if m.Hand == dummy && m.Move.Kind == "play" {
				dummyPlays++
				if m.Seat != declarer {
					t.Fatalf("seat %d played the dummy's card", m.Seat)
				}
			}
		}
		for _, d := range players.Seat(dummy).Seen {
			if d.Hand == rec.Number && d.Turn.Options[0].Kind == "play" {
				t.Fatal("the dummy was asked to play")
			}
		}
	}
	if dummyPlays == 0 {
		t.Fatal("no dummy card was played in six hands")
	}
}

// TestAGameThatNeedsAPlayerPausesUntilOneSitsDown has a seat leave the
// four-seat trick game. The rules report that they need a player, so the
// table pauses, and play resumes when a player sits down.
func TestAGameThatNeedsAPlayerPausesUntilOneSitsDown(t *testing.T) {
	tb, players, _ := trickTable(t, 4)
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if st.Kind == engine.StepDealt && st.Hand == 1 {
			tb.Leave(bg, 4, true)
		}
		return false
	}, nil)
	if tb.Status() != engine.Paused || len(tb.History()) != 1 {
		t.Fatalf("status %s after %d hands", tb.Status(), len(tb.History()))
	}
	id, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "T5"})
	if err != nil {
		t.Fatal(err)
	}
	players.Add(id, 50, false)
	if err := tb.Play(bg); err != nil {
		t.Fatal(err)
	}
	st, err := tb.Advance(bg, players)
	if err != nil || st.Kind != engine.StepDealt {
		t.Fatalf("play did not resume: %+v %v", st, err)
	}
}

func TestPlayRefusesATableWithTooFewPlayers(t *testing.T) {
	tb, _, _ := trickTable(t, 3)
	if err := tb.Play(bg); !errors.Is(err, engine.ErrNeedPlayers) {
		t.Fatalf("Play with three of four players gave %v", err)
	}
}
