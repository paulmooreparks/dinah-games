package games

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// memData is the data port for the tests: saved tables in memory.
type memData struct {
	mu    sync.Mutex
	m     map[string][]byte
	saves int
}

func newMemData() *memData { return &memData{m: map[string][]byte{}} }

func (d *memData) Load(_ context.Context, key string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.m[key]
	if !ok {
		return nil, ErrNoTable
	}
	return slices.Clone(v), nil
}

func (d *memData) Save(_ context.Context, key string, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.m[key] = slices.Clone(data)
	d.saves++
	return nil
}

// standIn plays a model seat for the tests. It never starts a provider: it
// picks a legal move, says a line now and then, and reports a fixed usage
// for every answer. A passive stand-in mostly checks or calls and raises by
// the least it may; an aggressive one picks any option and any amount.
type standIn struct {
	rnd        *rand.Rand
	aggressive bool
	calls      int
	usage      float64
	script     func(ctx context.Context, d Decision, call int) (Answer, error)
	seen       []Decision
}

// standIns is the player port for the tests, one stand-in per seat.
type standIns struct {
	mu    sync.Mutex
	seats map[SeatID]*standIn
}

func newStandIns() *standIns { return &standIns{seats: map[SeatID]*standIn{}} }

func (p *standIns) add(seat SeatID, seed uint64, aggressive bool) *standIn {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &standIn{rnd: rand.New(rand.NewPCG(seed, seed+1)), aggressive: aggressive, usage: 100}
	p.seats[seat] = s
	return s
}

func (p *standIns) Decide(ctx context.Context, seat Seat, d Decision) (Answer, error) {
	p.mu.Lock()
	s := p.seats[seat.ID]
	if s == nil {
		p.mu.Unlock()
		return Answer{}, errors.New("no stand-in for the seat")
	}
	s.calls++
	call := s.calls
	s.seen = append(s.seen, d)
	script := s.script
	p.mu.Unlock()
	if script != nil {
		return script(ctx, d, call)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return s.pick(d, call), nil
}

func (s *standIn) pick(d Decision, call int) Answer {
	opts := d.Turn.Options
	o := opts[s.rnd.IntN(len(opts))]
	if !s.aggressive {
		r := s.rnd.IntN(10)
		for _, x := range opts {
			if (r < 7 && (x.Kind == "check" || x.Kind == "call" || x.Kind == "play" || x.Kind == "pass")) ||
				(r == 7 && x.Ranged()) {
				o = x
				break
			}
		}
	}
	m := Move{Kind: o.Kind, Value: o.Value}
	if o.Ranged() {
		m.Amount = o.Min
		if s.aggressive {
			m.Amount = o.Min + s.rnd.IntN(o.Max-o.Min+1)
		}
	}
	a := Answer{Move: m, Usage: map[string]float64{"tokens": s.usage}}
	if s.rnd.IntN(4) == 0 {
		a.Say = fmt.Sprintf("line %d", call)
	}
	return a
}

func seedSource(n uint64) *rand.ChaCha8 {
	var k [32]byte
	k[0] = byte(n)
	return rand.NewChaCha8(k)
}

var bg = context.Background()

func holdemTable(t *testing.T, n int, settings Settings, aggressive bool) (*Table, *standIns, *memData) {
	t.Helper()
	data := newMemData()
	tb, err := NewTable(bg, data, "t1", Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}, settings, seedSource(1))
	if err != nil {
		t.Fatal(err)
	}
	players := newStandIns()
	for i := 0; i < n; i++ {
		id, err := tb.AddSeat(bg, SeatSpec{Kind: ModelSeat, Name: fmt.Sprintf("P%d", i+1), Provider: "stand-in"})
		if err != nil {
			t.Fatal(err)
		}
		players.add(id, uint64(i+10), aggressive)
	}
	return tb, players, data
}

// drive calls Advance until the table stops, after calling each after
// every step; each may return true to stop early. A person's turn fails
// the test unless person answers it.
func drive(t *testing.T, tb *Table, players Players, each func(Step) bool, person func(Step)) {
	t.Helper()
	for guard := 0; guard < 200000; guard++ {
		st, err := tb.Advance(bg, players)
		if err != nil {
			t.Fatal(err)
		}
		if each != nil && each(st) {
			return
		}
		switch st.Kind {
		case StepStopped:
			return
		case StepWaiting:
			if person == nil {
				t.Fatal("the table waits for a person in a test with none")
			}
			person(st)
		}
	}
	t.Fatal("the table never stopped")
}

func TestATableOfModelSeatsPlaysUntilOneHasEveryChip(t *testing.T) {
	tb, players, _ := holdemTable(t, 4, Settings{}, true)
	if err := tb.Play(bg); err != nil {
		t.Fatal(err)
	}
	drive(t, tb, players, nil, nil)
	if tb.Status() != Finished {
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
	// Each seat's usage is the sum of its answers, the game's is the sum
	// of the seats', and so is the sum of the hands'.
	u := tb.Usage()
	game := 0.0
	for id, in := range players.seats {
		if got := u.Seats[id]["tokens"]; got != float64(in.calls)*in.usage {
			t.Fatalf("seat %d used %v for %d calls", id, got, in.calls)
		}
		game += u.Seats[id]["tokens"]
	}
	hands := 0.0
	for _, r := range tb.History() {
		hands += r.Usage["tokens"]
	}
	if u.Game["tokens"] != game || hands != game {
		t.Fatalf("the game used %v, the seats %v, the hands %v", u.Game["tokens"], game, hands)
	}
}

// TestEveryActionSavesTheTableBeforeReturning reopens the table from the
// data port after every action and checks that it is the same table.
func TestEveryActionSavesTheTableBeforeReturning(t *testing.T) {
	tb, players, data := holdemTable(t, 3, Settings{}, false)
	same := func(what string) {
		t.Helper()
		re, err := OpenTable(bg, data, "t1", Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}, seedSource(99))
		if err != nil {
			t.Fatal(err)
		}
		w := Viewer{Watcher: true}
		if a, b := string(tb.View(w)), string(re.View(w)); a != b {
			t.Fatalf("after %s the saved table differs:\nlive  %s\nsaved %s", what, a, b)
		}
	}
	same("adding seats")
	if err := tb.Play(bg); err != nil {
		t.Fatal(err)
	}
	same("play")
	drive(t, tb, players, func(st Step) bool {
		same(string(st.Kind))
		if len(tb.History()) == 2 {
			if err := tb.Pause(bg, true); err != nil {
				t.Fatal(err)
			}
			same("pause")
		}
		return false
	}, nil)
}

func TestAnIllegalAnswerIsRetriedOnceWithTheReasonAndThenFallsBack(t *testing.T) {
	tb, players, _ := holdemTable(t, 2, Settings{}, false)
	bad := players.seats[1]
	bad.script = func(_ context.Context, d Decision, call int) (Answer, error) {
		return Answer{Move: Move{Kind: "dance"}, Say: "watch this", Usage: map[string]float64{"tokens": 1}}, nil
	}
	tb.Play(bg)
	drive(t, tb, players, func(st Step) bool { return st.Kind == StepHandOver }, nil)
	if len(bad.seen) < 2 || bad.seen[0].Retry != "" || !strings.Contains(bad.seen[1].Retry, "dance") {
		t.Fatalf("the retry did not give the reason: %+v", bad.seen)
	}
	found := false
	for _, e := range tb.History()[0].Entries {
		if e.Kind == "fallback" && e.Seat == 1 && e.Audience.Everyone {
			found = true
		}
		if e.Kind == "say" && e.Seat == 1 {
			t.Fatal("talk beside a move the table had to make for the seat was kept")
		}
	}
	if !found {
		t.Fatal("the fallback is not in the log for everyone to see")
	}
	if tb.Seat(1).Faults == 0 {
		t.Fatal("the fault was not counted")
	}
}

func TestAModelThatIgnoresItsClockDoesNotHoldTheTable(t *testing.T) {
	tb, players, _ := holdemTable(t, 2, Settings{TurnLimit: 50 * time.Millisecond}, false)
	never := make(chan struct{})
	defer close(never)
	players.seats[1].script = func(context.Context, Decision, int) (Answer, error) {
		<-never // ignores its context, as a stuck provider might
		return Answer{}, nil
	}
	tb.Play(bg)
	start := time.Now()
	drive(t, tb, players, func(st Step) bool { return st.Kind == StepHandOver }, nil)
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
	rules := Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	playThreeHands := func(interruptAt int) []HandRecord {
		tb, players, data := holdemTable(t, 3, Settings{}, false)
		seeds := seedSource(1)
		tb.seeds = seeds
		tb.Play(bg)
		steps := 0
		for len(tb.History()) < 3 {
			steps++
			if steps == interruptAt {
				ctx, cancel := context.WithCancel(bg)
				thinking := make(chan struct{})
				var once sync.Once
				blocker := playersFunc(func(ctx context.Context, seat Seat, d Decision) (Answer, error) {
					once.Do(func() { close(thinking) })
					<-ctx.Done()
					return Answer{Usage: map[string]float64{"tokens": 5}}, ctx.Err()
				})
				go func() { <-thinking; cancel() }()
				st, err := tb.Advance(ctx, blocker)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("the cancelled step returned %+v, %v", st, err)
				}
				// The window opens again: a new table from what was saved.
				re, err := OpenTable(bg, data, "t1", rules, seeds)
				if err != nil {
					t.Fatal(err)
				}
				if re.current == nil {
					t.Fatal("the hand in progress was not saved")
				}
				tb = re
				continue
			}
			if _, err := tb.Advance(bg, players); err != nil {
				t.Fatal(err)
			}
		}
		return tb.History()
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

type playersFunc func(ctx context.Context, seat Seat, d Decision) (Answer, error)

func (f playersFunc) Decide(ctx context.Context, seat Seat, d Decision) (Answer, error) {
	return f(ctx, seat, d)
}

func TestAPersonSeatHasNoClockAndCannotMakeAnIllegalMove(t *testing.T) {
	data := newMemData()
	tb, _ := NewTable(bg, data, "t2", Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}, Settings{TurnLimit: 20 * time.Millisecond}, seedSource(2))
	me, _ := tb.AddSeat(bg, SeatSpec{Kind: PersonSeat, Name: "Person"})
	bot, _ := tb.AddSeat(bg, SeatSpec{Kind: ModelSeat, Name: "Bot"})
	if _, err := tb.AddSeat(bg, SeatSpec{Kind: PersonSeat, Name: "Another"}); err == nil {
		t.Fatal("a second person sat down")
	}
	players := newStandIns()
	players.add(bot, 3, false)
	tb.Play(bg)
	waits := 0
	drive(t, tb, players, func(st Step) bool { return st.Kind == StepHandOver }, func(st Step) {
		if st.Seat != me {
			t.Fatalf("the table waits for seat %d", st.Seat)
		}
		waits++
		time.Sleep(30 * time.Millisecond) // longer than a model's clock
		again, err := tb.Advance(bg, players)
		if err != nil || again.Kind != StepWaiting {
			t.Fatalf("the table stopped waiting for the person: %+v %v", again, err)
		}
		if err := tb.Move(bg, bot, Move{Kind: "fold"}, ""); !errors.Is(err, ErrNotYourTurn) {
			t.Fatalf("another seat moved in the person's turn: %v", err)
		}
		if err := tb.Move(bg, me, Move{Kind: "raise", Amount: 1}, ""); err == nil {
			t.Fatal("an illegal move was accepted")
		}
		if !strings.Contains(string(tb.View(Viewer{Seat: me})), `"turn"`) {
			t.Fatal("the person's view does not show the turn")
		}
		turn := tb.current.hand.Turns()[0]
		m := Move{Kind: "fold"}
		if slices.ContainsFunc(turn.Options, func(o Option) bool { return o.Kind == "check" }) {
			m = Move{Kind: "check"}
		}
		if err := tb.Move(bg, me, m, "your move"); err != nil {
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
	tb, _, _ := holdemTable(t, 2, Settings{}, false)
	tb.Play(bg)
	if _, err := tb.Advance(bg, nil); err != nil { // the deal asks no one
		t.Fatal(err)
	}
	thinking, release := make(chan struct{}), make(chan struct{})
	slow := playersFunc(func(ctx context.Context, seat Seat, d Decision) (Answer, error) {
		close(thinking)
		<-release
		return Answer{Move: Move{Kind: "fold"}}, nil
	})
	done := make(chan error, 1)
	go func() { _, err := tb.Advance(bg, slow); done <- err }()
	<-thinking
	if _, err := tb.Advance(bg, slow); !errors.Is(err, ErrBusy) {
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
	tb, players, _ := holdemTable(t, 3, Settings{}, false)
	tb.Play(bg)
	drive(t, tb, players, func(st Step) bool {
		cur := tb.current
		if cur == nil {
			return st.Kind == StepHandOver
		}
		h := cur.hand.(*holdem)
		seed := hex.EncodeToString(cur.record.Seed[:])
		for _, v := range []SeatID{1, 2, 3} {
			view := string(tb.View(Viewer{Seat: v}))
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
	seed := hex.EncodeToString(tb.History()[0].Seed[:])
	if !strings.Contains(string(tb.View(Viewer{Seat: 1})), seed) {
		t.Fatal("the seed is not shown once the hand is over")
	}
}

func TestAWatcherSeesEveryHandOnlyWhenNoPersonIsSeated(t *testing.T) {
	data := newMemData()
	tb, _ := NewTable(bg, data, "t3", Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}, Settings{}, seedSource(4))
	tb.AddSeat(bg, SeatSpec{Kind: PersonSeat, Name: "Person"})
	tb.AddSeat(bg, SeatSpec{Kind: ModelSeat, Name: "Bot"})
	tb.Play(bg)
	if _, err := tb.Advance(bg, nil); err != nil {
		t.Fatal(err)
	}
	h := tb.current.hand.(*holdem)
	holes := func() []string {
		var out []string
		for _, p := range h.players {
			for _, c := range p.hole {
				out = append(out, `"`+c.String()+`"`)
			}
		}
		return out
	}
	watch := string(tb.View(Viewer{Watcher: true}))
	for _, c := range holes() {
		if strings.Contains(watch, c) {
			t.Fatalf("a watcher of a table with a person sees %s", c)
		}
	}
	tb.Leave(bg, 1, true) // leaves when the hand ends
	tb.Move(bg, tb.current.hand.Turns()[0].Seat, Move{Kind: "fold"}, "")
	if _, err := tb.Advance(bg, nil); err != nil { // ends the hand
		t.Fatal(err)
	}
	watch = string(tb.View(Viewer{Watcher: true}))
	for _, c := range holes() {
		if !strings.Contains(watch, c) {
			t.Fatalf("with the person gone, the watcher cannot see %s", c)
		}
	}
	steps, err := tb.Replay(1, Viewer{Watcher: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range holes() {
		if strings.Contains(string(steps[0].Hand), c) {
			t.Fatalf("the replay of a hand a person played shows the watcher %s", c)
		}
	}
}

// TestReplayShowsEachViewerWhatItSawAtTheTime records every seat's view
// after each step and compares it with the replay of the same hand.
func TestReplayShowsEachViewerWhatItSawAtTheTime(t *testing.T) {
	tb, players, _ := holdemTable(t, 3, Settings{}, false)
	tb.Play(bg)
	live := map[SeatID][]string{}
	drive(t, tb, players, func(st Step) bool {
		if tb.current != nil {
			for _, v := range []SeatID{1, 2, 3} {
				hv := string(tb.current.hand.View(Viewer{Seat: v}))
				if l := live[v]; len(l) == 0 || l[len(l)-1] != hv {
					live[v] = append(live[v], hv)
				}
			}
		}
		return st.Kind == StepHandOver
	}, nil)
	for _, v := range []SeatID{1, 2, 3} {
		steps, err := tb.Replay(1, Viewer{Seat: v})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range steps {
			if len(got) == 0 || got[len(got)-1] != string(s.Hand) {
				got = append(got, string(s.Hand))
			}
			for _, e := range s.Entries {
				if !e.Audience.Sees(Viewer{Seat: v}) {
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
		settings Settings
		pause    bool
		paused   bool
	}{
		{"pause asked mid-hand", Settings{}, true, true},
		{"usage cap reached", Settings{UsageCapUnit: "tokens", UsageCap: 100}, false, true},
		{"no usage cap by default", Settings{}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tb, players, _ := holdemTable(t, 3, c.settings, false)
			tb.Play(bg)
			asked := false
			drive(t, tb, players, func(st Step) bool {
				if st.Kind == StepMoved && !asked {
					asked = true
					if c.pause {
						tb.Pause(bg, true)
					}
					if tb.Status() != Playing {
						t.Fatal("the table stopped before the hand ended")
					}
				}
				if len(tb.History()) == 3 {
					tb.End(bg, true)
				}
				return false
			}, nil)
			hands := len(tb.History())
			if c.paused && (tb.Status() != Paused || hands != 1) {
				t.Fatalf("status %s after %d hands", tb.Status(), hands)
			}
			if !c.paused && hands != 3 {
				t.Fatalf("the table stopped after %d hands with status %s", hands, tb.Status())
			}
			if c.settings.UsageCap > 0 && !strings.Contains(string(tb.View(Viewer{Seat: 1})), `"usageCap"`) {
				t.Fatal("the cap is not shown at the table")
			}
		})
	}
	t.Run("pause between hands is at once", func(t *testing.T) {
		tb, _, _ := holdemTable(t, 3, Settings{}, false)
		tb.Play(bg)
		tb.Pause(bg, true)
		if tb.Status() != Paused {
			t.Fatalf("the table is %s", tb.Status())
		}
	})
}

func TestEndGameAndLeavingTakeEffectWhenTheHandEnds(t *testing.T) {
	tb, players, _ := holdemTable(t, 3, Settings{}, false)
	tb.Play(bg)
	drive(t, tb, players, func(st Step) bool {
		if st.Kind != StepMoved || len(tb.current.record.Moves) != 1 {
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
	hist := tb.History()
	if tb.Status() != Finished || len(hist) != 3 {
		t.Fatalf("status %s after %d hands", tb.Status(), len(hist))
	}
	if !slices.Contains(hist[1].Seats, 3) || slices.Contains(hist[2].Seats, 3) {
		t.Fatalf("seat 3 left at the wrong time: %v then %v", hist[1].Seats, hist[2].Seats)
	}
	if !slices.Contains(hist[2].Seats, 2) {
		t.Fatal("seat 2 left although its leaving was taken back")
	}
	if !slices.ContainsFunc(tb.Standings(), func(s Standing) bool { return s.Seat == 3 }) || !tb.Seat(3).Left {
		t.Fatal("the seat that left is not in the standings, or not marked as left")
	}
}

func TestAPlayerJoiningMidHandSitsDownWhenItEnds(t *testing.T) {
	tb, players, _ := holdemTable(t, 2, Settings{}, false)
	tb.Play(bg)
	var joined SeatID
	drive(t, tb, players, func(st Step) bool {
		if joined == 0 && st.Kind == StepMoved {
			id, err := tb.AddSeat(bg, SeatSpec{Kind: ModelSeat, Name: "Late"})
			if err != nil {
				t.Fatal(err)
			}
			players.add(id, 99, false)
			joined = id
		}
		return len(tb.History()) == 2
	}, nil)
	hist := tb.History()
	if slices.Contains(hist[0].Seats, joined) || !slices.Contains(hist[1].Seats, joined) {
		t.Fatalf("the late player sat down at the wrong time: %v then %v", hist[0].Seats, hist[1].Seats)
	}
}

func TestTalkIsLoggedBesideTheMoveAndReachesTheOtherSeats(t *testing.T) {
	tb, players, _ := holdemTable(t, 2, Settings{}, false)
	players.seats[1].script = func(_ context.Context, d Decision, call int) (Answer, error) {
		m := Move{Kind: "fold"}
		if slices.ContainsFunc(d.Turn.Options, func(o Option) bool { return o.Kind == "call" }) {
			m = Move{Kind: "call"}
		}
		return Answer{Move: m, Say: "I never bluff."}, nil
	}
	tb.Play(bg)
	drive(t, tb, players, func(st Step) bool { return st.Kind == StepHandOver }, nil)
	said := false
	for _, e := range tb.History()[0].Entries {
		if e.Kind == "say" && e.Seat == 1 && e.Audience.Everyone && strings.Contains(string(e.Detail), "I never bluff.") {
			said = true
		}
	}
	if !said {
		t.Fatal("the line of talk is not in the log")
	}
	heard := false
	for _, d := range players.seats[2].seen {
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

// TestATrickGameWithPartnersBiddingAndADummyNeedsNoTableChange plays the
// test trick game at the table and checks plan G3: the declarer decides
// for the dummy's hand, the dummy is never asked to play, the dummy's cards
// are hidden until the opening lead, and an entry tagged for a partnership
// reaches only that partnership.
func TestATrickGameWithPartnersBiddingAndADummyNeedsNoTableChange(t *testing.T) {
	data := newMemData()
	tb, _ := NewTable(bg, data, "t4", trickGame{cardsEach: 5}, Settings{}, seedSource(9))
	players := newStandIns()
	for i := 0; i < 4; i++ {
		id, _ := tb.AddSeat(bg, SeatSpec{Kind: ModelSeat, Name: fmt.Sprintf("T%d", i+1)})
		players.add(id, uint64(i+30), false)
	}
	if got := tb.Partnerships(); fmt.Sprint(got) != "[[1 3] [2 4]]" {
		t.Fatalf("partnerships %v", got)
	}
	tb.Play(bg)
	drive(t, tb, players, func(st Step) bool {
		if len(tb.History()) == 6 {
			tb.End(bg, true)
		}
		cur := tb.current
		if cur == nil {
			return false
		}
		h := cur.hand.(*trickHand)
		if h.declarer == NoSeat || h.leadMade {
			return false
		}
		d := h.dummy()
		for _, v := range []SeatID{1, 2, 3, 4} {
			if v == d {
				continue
			}
			view := string(tb.View(Viewer{Seat: v}))
			for _, c := range h.hands[d] {
				if strings.Contains(view, `"`+c.String()+`"`) {
					t.Fatalf("seat %d sees the dummy's %s before the opening lead", v, c)
				}
			}
		}
		return false
	}, nil)
	dummyPlays := 0
	partner := map[SeatID]SeatID{1: 3, 3: 1, 2: 4, 4: 2}
	for _, rec := range tb.History() {
		var declarer SeatID
		for _, e := range rec.Entries {
			if e.Kind == "contract" {
				declarer = e.Seat
			}
			if e.Kind == "partners-note" {
				for _, v := range []SeatID{1, 2, 3, 4} {
					ours := v == declarer || v == partner[declarer]
					if e.Audience.Sees(Viewer{Seat: v}) != ours {
						t.Fatalf("the partnership's note reaches seat %d wrongly", v)
					}
				}
			}
		}
		if declarer == NoSeat {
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
		for _, d := range players.seats[dummy].seen {
			if d.Hand == rec.Number && d.Turn.Options[0].Kind == "play" {
				t.Fatal("the dummy was asked to play")
			}
		}
	}
	if dummyPlays == 0 {
		t.Fatal("no dummy card was played in six hands")
	}
}
