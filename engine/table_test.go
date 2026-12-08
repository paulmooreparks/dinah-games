package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
		if tb.Finished() == 6 {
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
	for _, rec := range enginetest.History(t, tb) {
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
	if tb.Status() != engine.Paused || tb.Finished() != 1 {
		t.Fatalf("status %s after %d hands", tb.Status(), tb.Finished())
	}
	id, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "T5"})
	if err != nil {
		t.Fatal(err)
	}
	players.Add(id, 50, false)
	if err := tb.Play(bg); err != nil {
		t.Fatal(err)
	}
	enginetest.Deal(t, tb, players)
}

func TestPlayRefusesATableWithTooFewPlayers(t *testing.T) {
	tb, _, _ := trickTable(t, 3)
	if err := tb.Play(bg); !errors.Is(err, engine.ErrNeedPlayers) {
		t.Fatalf("Play with three of four players gave %v", err)
	}
}

// TestAGameEndsAtItsHandLimit plays the test trick game, which never ends
// on its own, with a hand limit of three.
func TestAGameEndsAtItsHandLimit(t *testing.T) {
	data := enginetest.NewMemData()
	tb, err := engine.CreateTable(bg, data, "lim", trickGame{cardsEach: 5}, engine.Settings{HandLimit: 3}, enginetest.SeedSource(2), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < 4; i++ {
		id, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("T%d", i+1)})
		players.Add(id, uint64(i+60), false)
	}
	tb.Play(bg)
	enginetest.Drive(t, tb, players, nil, nil)
	if tb.Status() != engine.Finished || tb.Finished() != 3 {
		t.Fatalf("the game is %s after %d hands", tb.Status(), tb.Finished())
	}
	st := tb.Standings()
	for i := 1; i < len(st); i++ {
		if st[i].Score > st[i-1].Score {
			t.Fatalf("the standings are not highest first: %+v", st)
		}
	}
	if engine.DefaultHandLimit(trickGame{}) != 0 {
		t.Fatal("a game with no default has a hand limit")
	}
	for _, bad := range []int{-1, engine.MaxHandLimit + 1} {
		if _, err := engine.CreateTable(bg, data, "bad", trickGame{cardsEach: 5}, engine.Settings{HandLimit: bad}, enginetest.SeedSource(2), nil, nil, false); err == nil {
			t.Fatalf("a hand limit of %d was accepted", bad)
		}
	}
}

func TestTheHighestScoreWinsAndLevelScoresShare(t *testing.T) {
	if got := engine.Winners([]engine.Standing{{Seat: 1, Score: 40}, {Seat: 2, Score: 90}, {Seat: 3, Score: -5}}); fmt.Sprint(got) != "[2]" {
		t.Fatalf("winners %v", got)
	}
	if got := engine.Winners([]engine.Standing{{Seat: 1, Score: 90}, {Seat: 2, Score: 90}, {Seat: 3, Score: 10}}); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("level scores give %v", got)
	}
	if got := engine.Winners(nil); got != nil {
		t.Fatalf("no standings give %v", got)
	}
}

// scoreGame is a test game whose hands end as soon as they are dealt. Its
// standings come from scores, which may include seats no longer playing,
// and it ends under its own rules at hand endAt, naming its own winners.
type scoreGame struct {
	scores  map[engine.SeatID]int
	endAt   int
	winners []engine.SeatID
}

type scoreHand struct {
	g     scoreGame
	n     int
	seats []engine.SeatID
}

func (g scoreGame) Name() string                                   { return "a score game" }
func (g scoreGame) SeatRange() (int, int)                          { return 2, 4 }
func (g scoreGame) Partnerships([]engine.SeatID) [][]engine.SeatID { return nil }
func (g scoreGame) Prompt() string                                 { return "" }
func (g scoreGame) Deal(raw json.RawMessage, seats []engine.SeatID, _ engine.Seed) (engine.Hand, []engine.Event, error) {
	n := 0
	json.Unmarshal(raw, &n)
	return &scoreHand{g: g, n: n + 1, seats: seats}, nil, nil
}
func (h *scoreHand) Turns() []engine.Turn { return nil }
func (h *scoreHand) Apply(engine.Turn, engine.Move) ([]engine.Event, error) {
	return nil, engine.ErrNotYourTurn
}
func (h *scoreHand) View(engine.Viewer) json.RawMessage { return json.RawMessage(`{}`) }
func (h *scoreHand) Fallback(engine.Turn) engine.Move   { return engine.Move{} }
func (h *scoreHand) Result() (engine.Result, bool) {
	game, _ := json.Marshal(h.n)
	res := engine.Result{Game: game, InPlay: h.seats, Over: h.n == h.g.endAt}
	for s, score := range h.g.scores {
		res.Standings = append(res.Standings, engine.Standing{Seat: s, Score: score, Dealt: slices.Contains(h.seats, s)})
	}
	if res.Over {
		res.Winners = h.g.winners
	}
	return res, true
}

func scoreTable(t *testing.T, g scoreGame, settings engine.Settings) (*engine.Table, *enginetest.StandIns) {
	t.Helper()
	tb, err := engine.CreateTable(bg, enginetest.NewMemData(), "sc", g, settings, enginetest.SeedSource(1), nil,
		[]engine.SeatSpec{{Kind: engine.ModelSeat, Name: "A"}, {Kind: engine.ModelSeat, Name: "B"}, {Kind: engine.ModelSeat, Name: "C"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 1; i <= 3; i++ {
		players.Add(engine.SeatID(i), uint64(i), false)
	}
	return tb, players
}

func winnersOf(tb *engine.Table) string {
	var v struct{ Winners []engine.SeatID }
	json.Unmarshal(tb.View(engine.Viewer{Watcher: true}), &v)
	return fmt.Sprint(v.Winners)
}

// TestASeatThatLeftIsNeverAWinner ends a game with End Game, where the
// seat with the highest score has left. The winner is the best of those
// still playing.
func TestASeatThatLeftIsNeverAWinner(t *testing.T) {
	tb, players := scoreTable(t, scoreGame{scores: map[engine.SeatID]int{1: 100, 2: 200, 3: 400}}, engine.Settings{})
	tb.Leave(bg, 3, true)
	enginetest.Deal(t, tb, players)
	tb.End(bg, true)
	tb.Advance(bg, players) // the hand ends, and with it the game
	if tb.Status() != engine.Finished || winnersOf(tb) != "[2]" {
		t.Fatalf("status %s, winners %s", tb.Status(), winnersOf(tb))
	}
}

// TestAGameThatEndsUnderItsOwnRulesKeepsItsWinners ends a game under its
// own rules on the same hand that reaches the hand limit, with winners the
// highest score would not choose. The rules' winners stand.
func TestAGameThatEndsUnderItsOwnRulesKeepsItsWinners(t *testing.T) {
	g := scoreGame{scores: map[engine.SeatID]int{1: 900, 2: 100, 3: 50}, endAt: 2, winners: []engine.SeatID{3}}
	tb, players := scoreTable(t, g, engine.Settings{HandLimit: 2})
	for i := 0; i < 12 && tb.Status() != engine.Finished; i++ {
		if _, err := tb.Advance(bg, players); err != nil {
			t.Fatal(err)
		}
	}
	if tb.Finished() != 2 || winnersOf(tb) != "[3]" {
		t.Fatalf("finished after %d hands with winners %s", tb.Finished(), winnersOf(tb))
	}
}
