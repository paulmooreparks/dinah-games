package holdem

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

// These tests play Hold 'Em at the engine's table, as a window would, with
// stand-ins for the model seats and the data port.

var (
	bg        = context.Background()
	testRules = Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	watcher   = engine.Viewer{Watcher: true}
)

func newTable(t *testing.T, n int, settings engine.Settings, aggressive bool) (*engine.Table, *enginetest.StandIns, *enginetest.MemData) {
	t.Helper()
	data := enginetest.NewMemData()
	tb, err := engine.NewTable(bg, data, "t1", testRules, settings, enginetest.SeedSource(1))
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < n; i++ {
		id, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("P%d", i+1), Provider: "stand-in"})
		if err != nil {
			t.Fatal(err)
		}
		players.Add(id, uint64(i+10), aggressive)
	}
	return tb, players, data
}

// current rebuilds the hand in progress from the saved table, or returns
// nil when no hand is in progress.
func current(t *testing.T, data *enginetest.MemData) (*holdemHand, *engine.HandRecord) {
	t.Helper()
	rec := data.Current(t, "t1")
	if rec == nil {
		return nil, nil
	}
	h, err := engine.Rebuild(testRules, rec, nil)
	if err != nil {
		t.Fatal(err)
	}
	return h.(*holdemHand), rec
}

// handView is the hand part of the table's view for a viewer.
func handView(t *testing.T, tb *engine.Table, v engine.Viewer) string {
	t.Helper()
	var out struct {
		View json.RawMessage `json:"view"`
	}
	if err := json.Unmarshal(tb.View(v), &out); err != nil {
		t.Fatal(err)
	}
	return string(out.View)
}

func untilHandOver(st engine.Step) bool { return st.Kind == engine.StepHandOver }

// withoutUsage drops every "usage" member from a view, at any depth.
func withoutUsage(t *testing.T, view string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(view), &v); err != nil {
		t.Fatal(err)
	}
	var strip func(any)
	strip = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			delete(x, "usage")
			for _, y := range x {
				strip(y)
			}
		case []any:
			for _, y := range x {
				strip(y)
			}
		}
	}
	strip(v)
	out, _ := json.Marshal(v)
	return string(out)
}

func foldOrCheck(turn engine.Turn) engine.Move {
	if slices.ContainsFunc(turn.Options, func(o engine.Option) bool { return o.Kind == "check" }) {
		return engine.Move{Kind: "check"}
	}
	return engine.Move{Kind: "fold"}
}

func TestATableOfModelSeatsPlaysUntilOneHasEveryChip(t *testing.T) {
	tb, players, _ := newTable(t, 4, engine.Settings{}, true)
	if err := tb.Play(bg); err != nil {
		t.Fatal(err)
	}
	enginetest.Drive(t, tb, players, nil, nil)
	if tb.Status() != engine.Finished {
		t.Fatalf("the table is %s", tb.Status())
	}
	total, withChips := 0, 0
	for _, s := range tb.Standings() {
		total += s.Score
		if s.Score > 0 {
			withChips++
		}
	}
	if total != 4000 || withChips != 1 {
		t.Fatalf("standings %+v", tb.Standings())
	}
	// Each seat's usage is the sum of its answers, and the game's and the
	// hands' usage are the sum of the seats'.
	u := tb.Usage()
	game := 0.0
	for id, in := range players.Seats() {
		if got := u.Seats[id]["tokens"]; got != float64(in.Calls)*in.Usage {
			t.Fatalf("seat %d used %v for %d calls", id, got, in.Calls)
		}
		game += u.Seats[id]["tokens"]
	}
	hands := 0.0
	for _, r := range enginetest.History(t, tb) {
		hands += r.Usage["tokens"]
	}
	if u.Game["tokens"] != game || hands != game {
		t.Fatalf("the game used %v, the seats %v, the hands %v", u.Game["tokens"], game, hands)
	}
}

// TestEveryActionSavesTheTableBeforeReturning reopens the table from the
// data port after every action and checks that it is the same table.
func TestEveryActionSavesTheTableBeforeReturning(t *testing.T) {
	tb, players, data := newTable(t, 3, engine.Settings{}, false)
	same := func(what string) {
		t.Helper()
		re, err := engine.OpenTable(bg, data, "t1", testRules, enginetest.SeedSource(99))
		if err != nil {
			t.Fatal(err)
		}
		if a, b := string(tb.View(watcher)), string(re.View(watcher)); a != b {
			t.Fatalf("after %s the saved table differs:\nlive  %s\nsaved %s", what, a, b)
		}
	}
	same("adding seats")
	tb.Play(bg)
	same("play")
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		same(string(st.Kind))
		if tb.Finished() == 2 {
			tb.Pause(bg, true)
			same("pause")
		}
		return false
	}, nil)
}

// TestAChangeWhoseSaveFailsDoesNotHappen fails the data port at every kind
// of step and checks that the live table still matches what was last
// saved, apart from usage, which is kept, and that play goes on afterwards.
func TestAChangeWhoseSaveFailsDoesNotHappen(t *testing.T) {
	tb, players, data := newTable(t, 3, engine.Settings{}, false)
	tb.Play(bg)
	matchesSaved := func(what string) {
		t.Helper()
		re, err := engine.OpenTable(bg, data, "t1", testRules, enginetest.SeedSource(99))
		if err != nil {
			t.Fatal(err)
		}
		if a, b := withoutUsage(t, string(tb.View(watcher))), withoutUsage(t, string(re.View(watcher))); a != b {
			t.Fatalf("after a failed %s the live table differs from the saved one:\nlive  %s\nsaved %s", what, a, b)
		}
	}
	// Every step is first tried with the save failing, then let through.
	failedSteps := 0
	for guard := 0; tb.Finished() < 3 && guard < 10000; guard++ {
		usage := tb.Usage().Game["tokens"]
		data.SetFailSaves(true)
		_, err := tb.Advance(bg, players)
		data.SetFailSaves(false)
		switch {
		case errors.Is(err, enginetest.ErrSaveFailed):
			failedSteps++
			matchesSaved("step")
			if tb.Usage().Game["tokens"] < usage {
				t.Fatal("usage was lost with the failed step")
			}
		case err != nil:
			t.Fatal(err)
		}
		if _, err := tb.Advance(bg, players); err != nil {
			t.Fatal(err)
		}
	}
	if failedSteps == 0 {
		t.Fatal("no step failed its save")
	}
	data.SetFailSaves(true)
	if err := tb.Pause(bg, true); !errors.Is(err, enginetest.ErrSaveFailed) {
		t.Fatalf("a pause whose save failed returned %v", err)
	}
	if _, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "Y"}); !errors.Is(err, enginetest.ErrSaveFailed) {
		t.Fatalf("a seat added with a failed save returned %v", err)
	}
	data.SetFailSaves(false)
	matchesSaved("pause and seat")
	if tb.Status() != engine.Playing {
		t.Fatal("a pause whose save failed took effect")
	}
	if tb.Finished() < 3 {
		t.Fatal("play did not go on after failed saves")
	}
}

func TestAnIllegalAnswerIsRetriedOnceAndOnlyTheSeatSeesWhatItSaid(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	bad := players.Seat(1)
	bad.Script = func(_ context.Context, d engine.Decision, call int) (engine.Answer, error) {
		return engine.Answer{Move: engine.Move{Kind: "dance with Ah Kd"}, Say: "watch this", Usage: map[string]float64{"tokens": 1}}, nil
	}
	tb.Play(bg)
	enginetest.Drive(t, tb, players, untilHandOver, nil)
	if len(bad.Seen) < 2 || bad.Seen[0].Retry != "" || !strings.Contains(bad.Seen[1].Retry, "dance") {
		t.Fatalf("the retry did not give the reason: %+v", bad.Seen)
	}
	public, private := false, false
	for _, e := range enginetest.History(t, tb)[0].Entries {
		switch {
		case e.Kind == "fallback" && e.Seat == 1:
			public = e.Audience.Everyone && strings.Contains(string(e.Detail), "a move that is not allowed")
			if strings.Contains(string(e.Detail), "dance") {
				t.Fatal("the model's own words reached the public log")
			}
		case e.Kind == "fallback-detail" && e.Seat == 1:
			private = !e.Audience.Sees(engine.Viewer{Seat: 2}) && e.Audience.Sees(engine.Viewer{Seat: 1}) &&
				strings.Contains(string(e.Detail), "dance")
		case e.Kind == "say" && e.Seat == 1:
			t.Fatal("talk beside a move the table had to make for the seat was kept")
		}
	}
	if !public || !private {
		t.Fatalf("public note %v, private detail %v", public, private)
	}
	if tb.Seat(1).Faults == 0 {
		t.Fatal("the fault was not counted")
	}
}

func TestAProviderErrorReachesOnlyTheSeat(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	players.Seat(1).Script = func(context.Context, engine.Decision, int) (engine.Answer, error) {
		return engine.Answer{}, errors.New("provider refused the prompt SECRET-PROMPT")
	}
	tb.Play(bg)
	enginetest.Drive(t, tb, players, untilHandOver, nil)
	for _, e := range enginetest.History(t, tb)[0].Entries {
		if e.Audience.Sees(engine.Viewer{Seat: 2}) && strings.Contains(string(e.Detail), "SECRET") {
			t.Fatalf("seat 2 can read the provider's error: %+v", e)
		}
	}
	if !strings.Contains(string(tb.View(engine.Viewer{Seat: 1})), "SECRET-PROMPT") {
		t.Fatal("the seat itself is not shown its own error")
	}
	if strings.Contains(string(tb.View(engine.Viewer{Seat: 2})), "SECRET") {
		t.Fatal("seat 2's view holds the provider's error")
	}
}

func TestAModelThatIgnoresItsClockDoesNotHoldTheTable(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{TurnLimit: 50 * time.Millisecond}, false)
	never := make(chan struct{})
	defer close(never)
	players.Seat(1).Script = func(context.Context, engine.Decision, int) (engine.Answer, error) {
		<-never // ignores its context, as a stuck provider might
		return engine.Answer{}, nil
	}
	tb.Play(bg)
	start := time.Now()
	enginetest.Drive(t, tb, players, untilHandOver, nil)
	if el := time.Since(start); el > 5*time.Second {
		t.Fatalf("the table waited %v", el)
	}
	if tb.Seat(1).Faults == 0 {
		t.Fatal("the timeout was not counted as a fault")
	}
}

// TestClosingTheWindowCancelsTheMoveAndTheTableResumesMidHand cancels an
// action while a model is thinking, as closing the window does, opens the
// table again from what was saved, and checks that the game then goes on
// exactly as it would have without the interruption.
func TestClosingTheWindowCancelsTheMoveAndTheTableResumesMidHand(t *testing.T) {
	playThreeHands := func(interruptAt int) []engine.HandRecord {
		data := enginetest.NewMemData()
		seeds := enginetest.SeedSource(1)
		tb, _ := engine.NewTable(bg, data, "t1", testRules, engine.Settings{}, seeds)
		players := enginetest.NewStandIns()
		for i := 0; i < 3; i++ {
			id, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("P%d", i+1)})
			players.Add(id, uint64(i+10), false)
		}
		tb.Play(bg)
		steps := 0
		for tb.Finished() < 3 {
			steps++
			if steps == interruptAt {
				ctx, cancel := context.WithCancel(bg)
				thinking := make(chan struct{})
				var once sync.Once
				blocker := enginetest.PlayersFunc(func(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
					once.Do(func() { close(thinking) })
					<-ctx.Done()
					return engine.Answer{}, ctx.Err()
				})
				go func() { <-thinking; cancel() }()
				if _, err := tb.Advance(ctx, blocker); !errors.Is(err, context.Canceled) {
					t.Fatalf("the cancelled step returned %v", err)
				}
				// The window opens again: a new table from what was saved.
				re, err := engine.OpenTable(bg, data, "t1", testRules, seeds)
				if err != nil {
					t.Fatal(err)
				}
				if data.Current(t, "t1") == nil {
					t.Fatal("the hand in progress was not saved")
				}
				tb = re
				continue
			}
			if _, err := tb.Advance(bg, players); err != nil {
				t.Fatal(err)
			}
		}
		return enginetest.History(t, tb)
	}
	whole := playThreeHands(0)
	stopped := playThreeHands(6)
	for i := range whole {
		a, b := whole[i], stopped[i]
		a.Usage, b.Usage = nil, nil
		if fmt.Sprint(a) != fmt.Sprint(b) {
			t.Fatalf("hand %d went differently after the interruption", i+1)
		}
	}
}

// TestUsageReportedAfterCancellationIsKept has a provider that reports its
// usage only after the action was cancelled. The usage must reach the table
// and be saved by the next step.
func TestUsageReportedAfterCancellationIsKept(t *testing.T) {
	tb, players, data := newTable(t, 2, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Deal(t, tb, players)
	before := tb.Usage().Game["tokens"]
	ctx, cancel := context.WithCancel(bg)
	thinking, reported := make(chan struct{}), make(chan struct{})
	late := enginetest.PlayersFunc(func(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
		close(thinking)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond) // the provider settles its bill after the cancellation
		defer close(reported)
		return engine.Answer{Usage: map[string]float64{"tokens": 7}}, ctx.Err()
	})
	go func() { <-thinking; cancel() }()
	if _, err := tb.Advance(ctx, late); !errors.Is(err, context.Canceled) {
		t.Fatalf("the cancelled step returned %v", err)
	}
	<-reported
	deadline := time.Now().Add(2 * time.Second)
	for tb.Usage().Game["tokens"] != before+7 {
		if time.Now().After(deadline) {
			t.Fatalf("the late usage never reached the table: %v", tb.Usage().Game)
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := tb.Advance(bg, players); err != nil {
		t.Fatal(err)
	}
	re, err := engine.OpenTable(bg, data, "t1", testRules, enginetest.SeedSource(5))
	if err != nil {
		t.Fatal(err)
	}
	if got := re.Usage().Game["tokens"]; got < before+7 {
		t.Fatalf("the next step did not save the late usage: %v", got)
	}
}

func TestAPersonSeatHasNoClockAndCannotMakeAnIllegalMove(t *testing.T) {
	data := enginetest.NewMemData()
	tb, _ := engine.NewTable(bg, data, "t1", testRules, engine.Settings{TurnLimit: 20 * time.Millisecond}, enginetest.SeedSource(2))
	me, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.PersonSeat, Name: "Person"})
	bot, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "Bot"})
	if _, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.PersonSeat, Name: "Another"}); err == nil {
		t.Fatal("a second person sat down")
	}
	players := enginetest.NewStandIns()
	players.Add(bot, 3, false)
	tb.Play(bg)
	waits := 0
	enginetest.Drive(t, tb, players, untilHandOver, func(st engine.Step) {
		if st.Seat != me {
			t.Fatalf("the table waits for seat %d", st.Seat)
		}
		waits++
		time.Sleep(30 * time.Millisecond) // longer than a model's clock
		again, err := tb.Advance(bg, players)
		if err != nil || again.Kind != engine.StepWaiting {
			t.Fatalf("the table stopped waiting for the person: %+v %v", again, err)
		}
		if err := tb.Move(bg, bot, engine.Move{Kind: "fold"}, ""); !errors.Is(err, engine.ErrNotYourTurn) {
			t.Fatalf("another seat moved in the person's turn: %v", err)
		}
		if err := tb.Move(bg, me, engine.Move{Kind: "raise", Amount: 1}, ""); err == nil {
			t.Fatal("an illegal move was accepted")
		}
		if !strings.Contains(string(tb.View(engine.Viewer{Seat: me})), `"turn"`) {
			t.Fatal("the person's view does not show the turn")
		}
		turn, ok := tb.Turn(me)
		if !ok {
			t.Fatal("the table has no turn for the person")
		}
		if err := tb.Move(bg, me, foldOrCheck(turn), "your move"); err != nil {
			t.Fatal(err)
		}
	})
	if waits == 0 {
		t.Fatal("the person was never asked")
	}
	if tb.Seat(me).Faults != 0 {
		t.Fatal("the person was faulted")
	}
}

func TestOneMoveAtATimeAndPauseIsNotHeldUpByAThinkingModel(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Deal(t, tb, players)
	thinking, release := make(chan struct{}), make(chan struct{})
	slow := enginetest.PlayersFunc(func(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
		close(thinking)
		<-release
		return engine.Answer{Move: engine.Move{Kind: "fold"}}, nil
	})
	done := make(chan error, 1)
	go func() { _, err := tb.Advance(bg, slow); done <- err }()
	<-thinking
	if _, err := tb.Advance(bg, slow); !errors.Is(err, engine.ErrBusy) {
		t.Fatalf("a second step ran beside the first: %v", err)
	}
	paused := make(chan error, 1)
	go func() { paused <- tb.Pause(bg, true) }()
	select {
	case err := <-paused:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Pause waited for the model")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestViewsHideOtherSeatsCardsAndTheSeedUntilTheHandEnds checks each
// seat's view of the table after every step.
func TestViewsHideOtherSeatsCardsAndTheSeedUntilTheHandEnds(t *testing.T) {
	tb, players, data := newTable(t, 3, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		h, rec := current(t, data)
		if h == nil {
			return untilHandOver(st)
		}
		seed := hex.EncodeToString(rec.Seed[:])
		for _, v := range []engine.SeatID{1, 2, 3} {
			view := string(tb.View(engine.Viewer{Seat: v}))
			if strings.Contains(view, seed) {
				t.Fatalf("seat %d sees the seed mid-hand", v)
			}
			for _, p := range h.players {
				if p.seat == v || (h.over() && h.showdown && !p.folded) {
					continue
				}
				for _, c := range p.hole {
					if strings.Contains(view, `"`+c.String()+`"`) {
						t.Fatalf("seat %d sees seat %d's %s", v, p.seat, c)
					}
				}
			}
		}
		return false
	}, nil)
	seed := hex.EncodeToString(enginetest.History(t, tb)[0].Seed[:])
	if !strings.Contains(string(tb.View(engine.Viewer{Seat: 1})), seed) {
		t.Fatal("the seed is not shown once the hand is over")
	}
}

func TestAWatcherSeesEveryHandOnlyWhenNoPersonIsSeated(t *testing.T) {
	data := enginetest.NewMemData()
	tb, _ := engine.NewTable(bg, data, "t1", testRules, engine.Settings{}, enginetest.SeedSource(4))
	tb.AddSeat(bg, engine.SeatSpec{Kind: engine.PersonSeat, Name: "Person"})
	bot, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "Bot"})
	players := enginetest.NewStandIns()
	players.Add(bot, 4, false)
	tb.Play(bg)
	enginetest.Deal(t, tb, players)
	h, _ := current(t, data)
	var holes []string
	for _, p := range h.players {
		for _, c := range p.hole {
			holes = append(holes, `"`+c.String()+`"`)
		}
	}
	watch := string(tb.View(watcher))
	for _, c := range holes {
		if strings.Contains(watch, c) {
			t.Fatalf("a watcher of a table with a person sees %s", c)
		}
	}
	tb.Leave(bg, 1, true) // leaves when the hand ends
	turn, ok := tb.Turn(1)
	if !ok {
		t.Fatal("the person, on the button heads up, should act first")
	}
	if err := tb.Move(bg, 1, foldOrCheck(turn), ""); err != nil {
		t.Fatal(err)
	}
	if st, err := tb.Advance(bg, nil); err != nil || st.Kind != engine.StepHandOver {
		t.Fatalf("the hand did not end: %+v %v", st, err)
	}
	watch = string(tb.View(watcher))
	for _, c := range holes {
		if !strings.Contains(watch, c) {
			t.Fatalf("with the person gone, the watcher cannot see %s", c)
		}
	}
	steps, err := tb.Replay(bg, 1, watcher)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range holes[2:] { // the model seat's cards
		if strings.Contains(string(steps[0].Hand), c) {
			t.Fatalf("the replay of a hand a person played shows the watcher %s", c)
		}
	}
}

// TestReplayShowsEachViewerWhatItSawAtTheTime records every seat's view
// after each step and compares it with the replay of the same hand.
func TestReplayShowsEachViewerWhatItSawAtTheTime(t *testing.T) {
	tb, players, _ := newTable(t, 3, engine.Settings{}, false)
	tb.Play(bg)
	live := map[engine.SeatID][]string{}
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		for _, v := range []engine.SeatID{1, 2, 3} {
			hv := handView(t, tb, engine.Viewer{Seat: v})
			if hv == "" {
				continue // no hand has been dealt yet
			}
			if l := live[v]; len(l) == 0 || l[len(l)-1] != hv {
				live[v] = append(live[v], hv)
			}
		}
		return untilHandOver(st)
	}, nil)
	for _, v := range []engine.SeatID{1, 2, 3} {
		steps, err := tb.Replay(bg, 1, engine.Viewer{Seat: v})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range steps {
			if len(got) == 0 || got[len(got)-1] != string(s.Hand) {
				got = append(got, string(s.Hand))
			}
			for _, e := range s.Entries {
				if !e.Audience.Sees(engine.Viewer{Seat: v}) {
					t.Fatalf("seat %d's replay holds an entry it could not see: %+v", v, e)
				}
			}
		}
		if !slices.Equal(got, live[v]) {
			t.Fatalf("seat %d's replay has %d views, and it saw %d", v, len(got), len(live[v]))
		}
	}
}

func TestPauseAndTheUsageCapWaitForTheHandToEnd(t *testing.T) {
	cases := []struct {
		name     string
		settings engine.Settings
		pause    bool
		paused   bool
	}{
		{"pause asked mid-hand", engine.Settings{}, true, true},
		// The three introductions cost 300, so the cap is reached in the first hand.
		{"usage cap reached", engine.Settings{UsageCapUnit: "tokens", UsageCap: 350}, false, true},
		{"no usage cap by default", engine.Settings{}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb, players, _ := newTable(t, 3, c.settings, false)
			tb.Play(bg)
			asked := false
			enginetest.Drive(t, tb, players, func(st engine.Step) bool {
				if st.Kind == engine.StepMoved && !asked {
					asked = true
					if c.pause {
						tb.Pause(bg, true)
					}
					if tb.Status() != engine.Playing {
						t.Fatal("the table stopped before the hand ended")
					}
				}
				if tb.Finished() == 3 {
					tb.End(bg, true)
				}
				return false
			}, nil)
			hands := tb.Finished()
			if c.paused && (tb.Status() != engine.Paused || hands != 1) {
				t.Fatalf("status %s after %d hands", tb.Status(), hands)
			}
			if !c.paused && hands != 3 {
				t.Fatalf("the table stopped after %d hands with status %s", hands, tb.Status())
			}
			if c.settings.UsageCap > 0 && !strings.Contains(string(tb.View(engine.Viewer{Seat: 1})), `"usageCap"`) {
				t.Fatal("the cap is not shown at the table")
			}
		})
	}
	t.Run("pause between hands is at once", func(t *testing.T) {
		tb, _, _ := newTable(t, 3, engine.Settings{}, false)
		tb.Play(bg)
		tb.Pause(bg, true)
		if tb.Status() != engine.Paused {
			t.Fatalf("the table is %s", tb.Status())
		}
	})
}

func TestEndGameAndLeavingTakeEffectWhenTheHandEnds(t *testing.T) {
	tb, players, data := newTable(t, 3, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if st.Kind != engine.StepMoved {
			return false
		}
		if _, rec := current(t, data); rec == nil || len(rec.Moves) != 1 {
			return false
		}
		switch st.Hand {
		case 2:
			tb.Leave(bg, 3, true)
			tb.Leave(bg, 2, true)
			tb.Leave(bg, 2, false) // a second press takes it back
		case 3:
			tb.End(bg, true)
		}
		return false
	}, nil)
	hist := enginetest.History(t, tb)
	if tb.Status() != engine.Finished || len(hist) != 3 {
		t.Fatalf("status %s after %d hands", tb.Status(), len(hist))
	}
	if !slices.Contains(hist[1].Seats, 3) || slices.Contains(hist[2].Seats, 3) {
		t.Fatalf("seat 3 left at the wrong time: %v then %v", hist[1].Seats, hist[2].Seats)
	}
	if !slices.Contains(hist[2].Seats, 2) {
		t.Fatal("seat 2 left although its leaving was taken back")
	}
	if !slices.ContainsFunc(tb.Standings(), func(s engine.Standing) bool { return s.Seat == 3 }) || !tb.Seat(3).Left {
		t.Fatal("the seat that left is not in the standings, or not marked as left")
	}
}

// TestATableLeftWithOnePlayerIsOver checks that a Hold 'Em
// game with one player left is finished.
func TestATableLeftWithOnePlayerIsOver(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if st.Kind == engine.StepDealt {
			tb.Leave(bg, 2, true)
		}
		return false
	}, nil)
	if tb.Status() != engine.Finished || tb.Finished() != 1 {
		t.Fatalf("status %s after %d hands", tb.Status(), tb.Finished())
	}
}

func TestAPlayerJoiningMidHandSitsDownWhenItEnds(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	tb.Play(bg)
	var joined engine.SeatID
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if joined == 0 && st.Kind == engine.StepMoved {
			id, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "Late"})
			if err != nil {
				t.Fatal(err)
			}
			players.Add(id, 99, false)
			joined = id
		}
		return tb.Finished() == 2
	}, nil)
	hist := enginetest.History(t, tb)
	if slices.Contains(hist[0].Seats, joined) || !slices.Contains(hist[1].Seats, joined) {
		t.Fatalf("the late player sat down at the wrong time: %v then %v", hist[0].Seats, hist[1].Seats)
	}
}

func TestTalkIsLoggedBesideTheMoveAndReachesTheOtherSeats(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	players.Seat(1).Script = func(_ context.Context, d engine.Decision, call int) (engine.Answer, error) {
		m := foldOrCheck(d.Turn)
		if slices.ContainsFunc(d.Turn.Options, func(o engine.Option) bool { return o.Kind == "call" }) {
			m = engine.Move{Kind: "call"}
		}
		return engine.Answer{Move: m, Say: "I never bluff."}, nil
	}
	tb.Play(bg)
	enginetest.Drive(t, tb, players, untilHandOver, nil)
	said := false
	for _, e := range enginetest.History(t, tb)[0].Entries {
		if e.Kind == "say" && e.Seat == 1 && e.Audience.Everyone && strings.Contains(string(e.Detail), "I never bluff.") {
			said = true
		}
	}
	if !said {
		t.Fatal("the line of talk is not in the log")
	}
	heard := false
	for _, d := range players.Seat(2).Seen {
		for _, e := range d.Log {
			if e.Kind == "say" && e.Seat == 1 {
				heard = true
			}
		}
	}
	if !heard {
		t.Fatal("the other seat was not told what was said")
	}
}

// TestWhatTheTableReturnsIsACopy changes everything History, Seat, Usage,
// View, Replay and a decision return, and checks the table is unchanged.
func TestWhatTheTableReturnsIsACopy(t *testing.T) {
	tb, players, _ := newTable(t, 2, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Drive(t, tb, players, untilHandOver, nil)
	before := fmt.Sprint(enginetest.History(t, tb), tb.Seat(1), tb.Usage())
	h := enginetest.History(t, tb)
	h[0].Moves[0].Move.Kind = "changed"
	h[0].Entries[0].Detail[0] = 'X'
	h[0].Entries[0].Audience.Seats = append(h[0].Entries[0].Audience.Seats, 9)
	h[0].Seats[0] = 99
	if len(h[0].GameBefore) > 0 {
		h[0].GameBefore[0] = 'X'
	}
	h[0].Summary[0] = 'X'
	h[0].Usage["tokens"] = -1
	s := tb.Seat(1)
	s.Usage["tokens"] = -1
	u := tb.Usage()
	u.Game["tokens"] = -1
	u.Seats[1]["tokens"] = -1
	steps, err := tb.Replay(bg, 1, engine.Viewer{Seat: 1})
	if err != nil {
		t.Fatal(err)
	}
	steps[0].Entries[0].Detail[0] = 'X'
	for _, d := range players.Seat(1).Seen {
		if len(d.Log) > 0 {
			d.Log[0].Detail[0] = 'X'
		}
	}
	if after := fmt.Sprint(enginetest.History(t, tb), tb.Seat(1), tb.Usage()); after != before {
		t.Fatal("changing what the table returned changed the table")
	}
	if _, err := tb.Replay(bg, 1, engine.Viewer{Seat: 1}); err != nil {
		t.Fatalf("the replay broke: %v", err)
	}
}

func TestEachModelSeatIntroducesItselfOnceBeforeItsFirstHand(t *testing.T) {
	tb, players, _ := newTable(t, 3, engine.Settings{}, false)
	tb.Play(bg)
	var introduced []engine.SeatID
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if st.Kind == engine.StepIntroduced {
			if tb.Finished() > 0 {
				t.Fatal("a seat introduced itself after play began")
			}
			introduced = append(introduced, st.Seat)
		}
		return tb.Finished() == 2
	}, nil)
	if fmt.Sprint(introduced) != "[1 2 3]" {
		t.Fatalf("introductions %v", introduced)
	}
	for _, id := range introduced {
		s := tb.Seat(id)
		if s.Name != fmt.Sprintf("Stand-in %d", id) || s.Bio == "" || !s.Introduced {
			t.Fatalf("seat %d plays as %+v", id, s)
		}
	}
	// The introductions open the first hand's log, for everyone to read,
	// and the seats' bios go into every request.
	found := 0
	for _, e := range enginetest.History(t, tb)[0].Entries {
		if e.Kind == "introduce" && e.Audience.Everyone {
			found++
		}
	}
	if found != 3 {
		t.Fatalf("%d introductions in the first hand's log", found)
	}
	d := players.Seat(1).Seen[0]
	if len(d.Seats) != 3 || d.Seats[1].Bio == "" || d.Players != 3 {
		t.Fatalf("the request lacks the seats' bios: %+v", d.Seats)
	}
}

func TestAModelThatDeclinesToIntroduceItselfIsNotAskedAgain(t *testing.T) {
	tb, _, _ := newTable(t, 2, engine.Settings{}, false)
	asked := 0
	players := enginetest.PlayersFunc(func(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
		if d.Purpose == engine.AskIntroduce {
			asked++
			return engine.Answer{}, fmt.Errorf("%w: no name", engine.ErrUnplayable)
		}
		return engine.Answer{Move: foldOrCheck(d.Turn)}, nil
	})
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(engine.Step) bool { return tb.Finished() == 2 }, nil)
	if asked != 2 || tb.Seat(1).Name != "P1" {
		t.Fatalf("asked %d times; seat 1 plays as %q", asked, tb.Seat(1).Name)
	}
}

func TestTalkBetweenHandsIsOffByDefault(t *testing.T) {
	for _, on := range []bool{false, true} {
		tb, players, _ := newTable(t, 3, engine.Settings{TalkBetweenHands: on}, false)
		tb.Play(bg)
		talked := 0
		enginetest.Drive(t, tb, players, func(st engine.Step) bool {
			if st.Kind == engine.StepTalked {
				talked++
			}
			return tb.Finished() == 3
		}, nil)
		if !on {
			if talked != 0 {
				t.Fatalf("seats talked %d times with talk off", talked)
			}
			continue
		}
		// After hands 1 and 2, each of the three seats is asked once.
		if talked != 6 {
			t.Fatalf("seats talked %d times after two hands", talked)
		}
		said := 0
		for _, e := range enginetest.History(t, tb)[1].Entries {
			if e.Kind == "say" && e.Audience.Everyone && strings.Contains(string(e.Detail), "good hand") {
				said++
			}
		}
		if said != 3 {
			t.Fatalf("hand 2's log opens with %d lines of talk", said)
		}
		heard := false
		for _, d := range players.Seat(1).Seen {
			for _, e := range d.Log {
				if e.Kind == "say" && e.Seat == 2 && strings.Contains(string(e.Detail), "good hand") {
					heard = true
				}
			}
		}
		if !heard {
			t.Fatal("the talk between hands did not reach the other seats")
		}
	}
}

// TestEveryChangeIsRefusedWhenItsSaveFails covers each call that changes a
// table, so that each refuses its change when the save fails.
func TestEveryChangeIsRefusedWhenItsSaveFails(t *testing.T) {
	data := enginetest.NewMemData()
	tb, _ := engine.NewTable(bg, data, "t1", testRules, engine.Settings{}, enginetest.SeedSource(3))
	me, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.PersonSeat, Name: "Person"})
	bot, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "Bot"})
	players := enginetest.NewStandIns()
	players.Add(bot, 3, false)
	failing := func(what string, fn func() error) {
		t.Helper()
		before := withoutUsage(t, string(tb.View(watcher)))
		data.SetFailSaves(true)
		err := fn()
		data.SetFailSaves(false)
		if !errors.Is(err, enginetest.ErrSaveFailed) {
			t.Fatalf("%s with a failing save returned %v", what, err)
		}
		if after := withoutUsage(t, string(tb.View(watcher))); after != before {
			t.Fatalf("%s changed the table although its save failed", what)
		}
	}
	failing("Play", func() error { return tb.Play(bg) })
	if err := tb.Play(bg); err != nil {
		t.Fatal(err)
	}
	enginetest.Deal(t, tb, players)
	failing("Leave", func() error { return tb.Leave(bg, bot, true) })
	failing("End", func() error { return tb.End(bg, true) })
	failing("Pause", func() error { return tb.Pause(bg, true) })
	failing("AddSeat", func() error { _, err := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: "X"}); return err })
	advanced, moved := false, false
	for !advanced || !moved {
		if turn, ok := tb.Turn(me); ok {
			failing("Move", func() error { return tb.Move(bg, me, foldOrCheck(turn), "") })
			if err := tb.Move(bg, me, foldOrCheck(turn), ""); err != nil {
				t.Fatal(err)
			}
			moved = true
			continue
		}
		// The next step moves for the model or deals or ends a hand, and
		// each of those saves.
		failing("Advance", func() error {
			_, err := tb.Advance(bg, players)
			return err
		})
		advanced = true
		if _, err := tb.Advance(bg, players); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDroppedHandsReadAsPrunedAndKeptOnesStillRead plays some hands, drops
// the oldest, and reads hands on both sides of the cut, before and after
// the table is opened again.
func TestDroppedHandsReadAsPrunedAndKeptOnesStillRead(t *testing.T) {
	tb, players, data := newTable(t, 3, engine.Settings{}, false)
	tb.Play(bg)
	enginetest.Drive(t, tb, players, func(engine.Step) bool { return tb.Finished() == 6 }, nil)
	if first, last := tb.Stored(); first != 1 || last != 6 {
		t.Fatalf("stored %d to %d", first, last)
	}
	docs := data.Count()
	if n, err := tb.DropOldest(bg, 4); err != nil || n != 4 {
		t.Fatalf("dropped %d, %v", n, err)
	}
	if data.Count() != docs-4 {
		t.Fatalf("%d documents left of %d", data.Count(), docs)
	}
	for _, table := range []*engine.Table{tb, reopen(t, data)} {
		if _, err := table.HandRecord(bg, 4); !errors.Is(err, engine.ErrPruned) {
			t.Fatalf("a dropped hand read as %v", err)
		}
		if rec, err := table.HandRecord(bg, 5); err != nil || rec.Number != 5 || len(rec.Moves) == 0 {
			t.Fatalf("a kept hand read as %d, %v", rec.Number, err)
		}
		if _, err := table.Replay(bg, 6, engine.Viewer{Seat: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// Dropping more than is kept keeps the table and the hand in progress.
	enginetest.Deal(t, tb, players)
	if n, _ := tb.DropOldest(bg, 100); n != 2 {
		t.Fatalf("dropped %d of the last two hands", n)
	}
	if first, _ := tb.Stored(); first != 0 || data.Current(t, "t1") == nil {
		t.Fatal("the hand in progress or the table went with the dropped hands")
	}
}

func reopen(t *testing.T, data engine.Data) *engine.Table {
	t.Helper()
	re, err := engine.OpenTable(bg, data, "t1", testRules, enginetest.SeedSource(9))
	if err != nil {
		t.Fatal(err)
	}
	return re
}

// TestATableTooLargeForItsStoreLeavesOutWhatIsKeptElsewhere gives the table
// a data port whose limit is below the table's full size, and checks that
// play goes on.
func TestATableTooLargeForItsStoreLeavesOutWhatIsKeptElsewhere(t *testing.T) {
	mem := enginetest.NewMemData()
	data := enginetest.LimitedData{MemData: mem}
	tb, err := engine.NewTable(bg, data, "t1", testRules, engine.Settings{}, enginetest.SeedSource(8))
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < 4; i++ {
		id, _ := tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("P%d", i+1)})
		players.Add(id, uint64(i+20), false)
	}
	tb.Play(bg)
	mem.Max = 1 << 20
	enginetest.Drive(t, tb, players, func(engine.Step) bool { return tb.Finished() == 3 }, nil)
	raw, _ := mem.Load(bg, "t1")
	mem.Max = len(raw) - 100 // the table as it stands no longer fits
	enginetest.Drive(t, tb, players, func(engine.Step) bool { return tb.Finished() == 6 }, nil)
	if rec, err := tb.HandRecord(bg, 6); err != nil || rec.Number != 6 {
		t.Fatalf("the last hand read as %v", err)
	}
}
