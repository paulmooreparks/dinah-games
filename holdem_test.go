package games

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

var (
	fold  = Move{Kind: "fold"}
	check = Move{Kind: "check"}
	call  = Move{Kind: "call"}
)

// raise makes a bet or raise to a total for the street, as the hand's
// options call it at that moment.
func raise(h *holdem, to int) Move {
	if h.currentBet == 0 {
		return Move{Kind: "bet", Amount: to}
	}
	return Move{Kind: "raise", Amount: to}
}

func must(t *testing.T, h *holdem, m Move) {
	t.Helper()
	if err := h.act(m); err != nil {
		t.Fatalf("%v refused: %v", m, err)
	}
}

func chips(pairs ...int) []seatChips {
	out := []seatChips{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, seatChips{Seat: SeatID(pairs[i]), Chips: pairs[i+1]})
	}
	return out
}

func newHand(t *testing.T, seats []seatChips, button, sb, bb int, deck *Deck) *holdem {
	t.Helper()
	if deck == nil {
		var s Seed
		deck = NewDeck(s)
	}
	h, err := newHoldem(seats, SeatID(button), sb, bb, deck)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func toAct(t *testing.T, h *holdem) SeatID {
	t.Helper()
	s, ok := h.toActSeat()
	if !ok {
		t.Fatal("nobody is to act")
	}
	return s
}

// stacked is a deck that deals the given hole cards and board. Hole cards
// go one at a time from the seat after the button, and a card is burned
// before the flop, the turn and the river.
func stacked(t *testing.T, seats []int, button int, holes map[int]string, board string) *Deck {
	t.Helper()
	order := slices.Clone(seats)
	slices.Sort(order)
	bi := slices.Index(order, button)
	var dealt []Card
	for round := 0; round < 2; round++ {
		for k := 1; k <= len(order); k++ {
			cs, err := ParseCards(holes[order[(bi+k)%len(order)]])
			if err != nil {
				t.Fatal(err)
			}
			dealt = append(dealt, cs[round])
		}
	}
	b, err := ParseCards(board)
	if err != nil {
		t.Fatal(err)
	}
	var spare []Card
	for _, c := range standardDeck() {
		if !slices.Contains(dealt, c) && !slices.Contains(b, c) {
			spare = append(spare, c)
		}
	}
	top := slices.Clone(dealt)
	top = append(top, spare[0], b[0], b[1], b[2], spare[1], b[3], spare[2], b[4])
	top = append(top, spare[3:]...)
	return DeckOf(top)
}

func TestHeadsUpTheButtonPostsTheSmallBlindAndActsFirstOnlyBeforeTheFlop(t *testing.T) {
	h := newHand(t, chips(1, 1000, 2, 1000), 1, 10, 20, nil)
	if h.sbSeat != 1 || h.bbSeat != 2 {
		t.Fatalf("blinds on %d and %d", h.sbSeat, h.bbSeat)
	}
	if toAct(t, h) != 1 {
		t.Fatal("the button should act first before the flop")
	}
	must(t, h, call)
	if toAct(t, h) != 2 {
		t.Fatal("the big blind has the option")
	}
	must(t, h, check)
	if h.street != 1 || len(h.board) != 3 {
		t.Fatalf("street %d with %d board cards", h.street, len(h.board))
	}
	if toAct(t, h) != 2 {
		t.Fatal("after the flop the big blind acts first")
	}
}

func TestThreeHandedTheSeatAfterTheBigBlindActsFirst(t *testing.T) {
	h := newHand(t, chips(1, 1000, 3, 1000, 5, 1000), 1, 10, 20, nil)
	if h.sbSeat != 3 || h.bbSeat != 5 {
		t.Fatalf("blinds on %d and %d", h.sbSeat, h.bbSeat)
	}
	if toAct(t, h) != 1 {
		t.Fatal("the seat after the big blind should act first")
	}
	l := h.legal()
	if !l.hasCall || l.call != 20 || !l.canRaise || l.minTo != 40 || l.maxTo != 1000 || l.check {
		t.Fatalf("legal moves %+v", l)
	}
}

func TestTheOptionsAreTheOnlyLegalMoves(t *testing.T) {
	rules := Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	var s Seed
	hand, _, err := rules.Deal(nil, []SeatID{1, 3, 5}, s)
	if err != nil {
		t.Fatal(err)
	}
	turns := hand.Turns()
	if len(turns) != 1 {
		t.Fatalf("%d turns", len(turns))
	}
	turn := turns[0]
	want := []Option{{Kind: "fold"}, {Kind: "call", Value: "20"}, {Kind: "raise", Min: 40, Max: 1000}}
	if !slices.Equal(turn.Options, want) {
		t.Fatalf("options %+v, want %+v", turn.Options, want)
	}
	if turn.Seat != turn.Hand {
		t.Fatal("in Hold 'Em a seat plays its own hand")
	}
	for _, bad := range []Move{check, {Kind: "raise", Amount: 39}, {Kind: "raise", Amount: 1001}, {Kind: "bet", Amount: 60}, {Kind: "call", Value: "10"}} {
		if err := turn.Allows(bad); err == nil {
			t.Fatalf("%+v was allowed", bad)
		}
		if _, err := hand.Apply(turn, bad); err == nil {
			t.Fatalf("the hand applied %+v", bad)
		}
	}
	if err := turn.Allows(Move{Kind: "raise", Amount: 40}); err != nil {
		t.Fatal(err)
	}
	if got := hand.Fallback(turn); got != fold {
		t.Fatalf("the fallback facing a bet is %+v", got)
	}
	other := Turn{Seat: turn.Seat + 1, Hand: turn.Seat + 1, Options: turn.Options}
	if _, err := hand.Apply(other, call); err == nil {
		t.Fatal("a seat that is not to act moved")
	}
}

func TestARaiseSmallerThanTheLastRaiseIsRefused(t *testing.T) {
	h := newHand(t, chips(1, 1000, 2, 1000, 3, 1000), 1, 10, 20, nil)
	must(t, h, raise(h, 60))
	if err := h.act(raise(h, 90)); err == nil {
		t.Fatal("a raise of 30 after a raise of 40 was allowed")
	}
	if l := h.legal(); l.minTo != 100 {
		t.Fatalf("the next raise should be to at least 100, got %d", l.minTo)
	}
}

func TestAShortAllInDoesNotReopenTheBetting(t *testing.T) {
	h := newHand(t, chips(1, 1000, 2, 1000, 3, 150), 3, 10, 20, nil)
	must(t, h, call)  // 3, the button, calls 20
	must(t, h, call)  // 1 completes
	must(t, h, check) // 2 checks
	if h.street != 1 {
		t.Fatal("the flop should be dealt")
	}
	must(t, h, raise(h, 100)) // 1 bets 100
	must(t, h, call)          // 2 calls
	must(t, h, raise(h, 130)) // 3 all in for 130, 30 more, short of a full raise
	if toAct(t, h) != 1 {
		t.Fatal("seat 1 should answer the all-in")
	}
	l := h.legal()
	if l.call != 30 || l.canRaise {
		t.Fatalf("seat 1 already acted, so it may only call or fold: %+v", l)
	}
}

func TestFoldingToTheBigBlindGivesItTheBlinds(t *testing.T) {
	h := newHand(t, chips(1, 1000, 2, 1000, 3, 1000), 1, 10, 20, nil)
	must(t, h, fold)
	must(t, h, fold)
	if !h.over() || h.showdown {
		t.Fatal("the hand should end without a showdown")
	}
	if h.player(3).stack != 1010 || h.player(2).stack != 990 {
		t.Fatalf("stacks %d and %d", h.player(3).stack, h.player(2).stack)
	}
}

func TestSidePotsGoToTheBestHandEachPlayerCouldWin(t *testing.T) {
	deck := stacked(t, []int{1, 2, 3}, 3, map[int]string{1: "Ac Ad", 2: "Kc Kd", 3: "Qc Qd"}, "2h 7s 9d 4c 3h")
	h := newHand(t, chips(1, 50, 2, 500, 3, 500), 3, 10, 20, deck)
	must(t, h, raise(h, 200)) // 3, the button, acts first three-handed
	must(t, h, call)          // 1 calls all in for 50
	must(t, h, call)          // 2 calls 200
	for !h.over() {
		if h.legal().check {
			must(t, h, check)
		} else {
			must(t, h, call)
		}
	}
	if !h.showdown {
		t.Fatal("the hand should go to a showdown")
	}
	if got := h.player(1).stack; got != 150 {
		t.Fatalf("seat 1 should take the main pot of 150, has %d", got)
	}
	if got := h.player(2).stack; got != 600 {
		t.Fatalf("seat 2 should take the side pot, has %d", got)
	}
	if got := h.player(3).stack; got != 300 {
		t.Fatalf("seat 3 has %d", got)
	}
	if len(h.results) != 2 || h.results[0].Hand != "a pair of aces" {
		t.Fatalf("results %+v", h.results)
	}
}

func TestASplitPotGivesTheOddChipToTheFirstWinnerAfterTheButton(t *testing.T) {
	deck := stacked(t, []int{1, 2, 3}, 1, map[int]string{1: "2c 3d", 2: "2d 3c", 3: "Kc Kd"}, "5h 6s 7d 8c 9h")
	h := newHand(t, chips(1, 1000, 2, 1000, 3, 1000), 1, 15, 30, deck)
	must(t, h, call)         // 1 calls 30
	must(t, h, call)         // 2, the small blind, completes
	must(t, h, check)        // 3, the big blind, checks its option
	must(t, h, raise(h, 31)) // flop: 2 bets 31
	must(t, h, call)         // 3 calls
	must(t, h, call)         // 1 calls
	if err := h.act(raise(h, 20)); err == nil {
		t.Fatal("a bet smaller than the big blind was allowed")
	}
	must(t, h, raise(h, 40)) // turn: 2 bets 40
	must(t, h, fold)         // 3 folds
	must(t, h, call)         // 1 calls
	for !h.over() {
		must(t, h, check)
	}
	// The pot is 263, split 131 and 132, and seat 2 is first after the button.
	if got := h.player(1).stack; got != 1000-101+131 {
		t.Fatalf("seat 1 has %d", got)
	}
	if got := h.player(2).stack; got != 1000-101+132 {
		t.Fatalf("seat 2 has %d", got)
	}
	if got := h.player(3).stack; got != 939 {
		t.Fatalf("seat 3 has %d", got)
	}
}

func TestAllInBeforeTheFlopRunsTheBoardOut(t *testing.T) {
	h := newHand(t, chips(1, 300, 2, 300), 1, 10, 20, nil)
	must(t, h, raise(h, 300))
	must(t, h, call)
	if !h.over() || len(h.board) != 5 {
		t.Fatalf("over %v with %d board cards", h.over(), len(h.board))
	}
	if h.player(1).stack+h.player(2).stack != 600 {
		t.Fatal("chips were made or lost")
	}
}

// playRandomly plays a hand to its end with moves drawn from its options,
// calling more often than anything else, as the site's test does.
func playRandomly(t *testing.T, hand Hand, rnd *rand.Rand, each func()) []Event {
	t.Helper()
	var events []Event
	for guard := 0; guard < 500; guard++ {
		turns := hand.Turns()
		if len(turns) == 0 {
			return events
		}
		turn := turns[0]
		var choices []Move
		for _, o := range turn.Options {
			switch {
			case o.Max > 0:
				choices = append(choices, Move{Kind: o.Kind, Amount: o.Min + rnd.IntN(o.Max-o.Min+1)})
			case o.Kind == "call":
				choices = append(choices, Move{Kind: o.Kind}, Move{Kind: o.Kind})
			default:
				choices = append(choices, Move{Kind: o.Kind})
			}
		}
		ev, err := hand.Apply(turn, choices[rnd.IntN(len(choices))])
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ev...)
		if each != nil {
			each()
		}
	}
	t.Fatal("the hand did not end")
	return nil
}

func randomSeed(rnd *rand.Rand) Seed {
	var s Seed
	for i := range s {
		s[i] = byte(rnd.IntN(256))
	}
	return s
}

func TestRandomLegalPlayNeverMakesOrLosesAChip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 7))
	for game := 0; game < 2000; game++ {
		n := 2 + rnd.IntN(5)
		state := holdemGame{Stacks: map[SeatID]int{}}
		seats := []SeatID{}
		total := 0
		for s := 1; s <= n; s++ {
			c := (1 + rnd.IntN(39)) * 25
			state.Stacks[SeatID(s)] = c
			seats = append(seats, SeatID(s))
			total += c
		}
		state.Button = SeatID(rnd.IntN(n))
		raw, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		rules := Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
		hand, _, err := rules.Deal(raw, seats, randomSeed(rnd))
		if err != nil {
			t.Fatal(err)
		}
		playRandomly(t, hand, rnd, nil)
		res, over := hand.Result()
		if !over {
			t.Fatalf("game %d did not end", game)
		}
		var after holdemGame
		if err := json.Unmarshal(res.Game, &after); err != nil {
			t.Fatal(err)
		}
		sum := 0
		for _, c := range after.Stacks {
			if c < 0 {
				t.Fatalf("a negative stack in game %d", game)
			}
			sum += c
		}
		if sum != total {
			t.Fatalf("game %d has %d chips, started with %d", game, sum, total)
		}
		h := hand.(*holdem)
		potSum := 0
		for _, r := range h.results {
			potSum += r.Amount
		}
		if potSum != h.pot() {
			t.Fatalf("game %d put %d in and paid %d out", game, h.pot(), potSum)
		}
	}
}

// TestNoSeatSeesAnotherSeatsCards checks every seat's view after every move,
// and the events each seat may see, for another seat's hole cards. A
// seat's cards may be seen by others only when they are shown at a
// showdown, and never when it folded.
func TestNoSeatSeesAnotherSeatsCards(t *testing.T) {
	rnd := rand.New(rand.NewPCG(11, 3))
	rules := Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	for game := 0; game < 200; game++ {
		n := 2 + rnd.IntN(5)
		var seats []SeatID
		for s := 1; s <= n; s++ {
			seats = append(seats, SeatID(s))
		}
		hand, dealt, err := rules.Deal(nil, seats, randomSeed(rnd))
		if err != nil {
			t.Fatal(err)
		}
		h := hand.(*holdem)
		holes := map[SeatID][]string{}
		for _, p := range h.players {
			for _, c := range p.hole {
				holes[p.seat] = append(holes[p.seat], `"`+c.String()+`"`)
			}
		}
		hidden := func(viewer, owner SeatID) bool {
			if viewer == owner {
				return false
			}
			p := h.player(owner)
			return !(h.over() && h.showdown && !p.folded)
		}
		checkViews := func() {
			for _, v := range seats {
				view := string(hand.View(Viewer{Seat: v}))
				for owner, cards := range holes {
					if !hidden(v, owner) {
						continue
					}
					for _, c := range cards {
						if strings.Contains(view, c) {
							t.Fatalf("game %d: seat %d's view holds seat %d's card %s: %s", game, v, owner, c, view)
						}
					}
				}
			}
			watch := string(hand.View(Viewer{Watcher: true}))
			for _, cards := range holes {
				for _, c := range cards {
					if !strings.Contains(watch, c) {
						t.Fatalf("game %d: the watcher cannot see %s", game, c)
					}
				}
			}
		}
		checkViews()
		events := append(dealt, playRandomly(t, hand, rnd, checkViews)...)
		for _, e := range events {
			for _, v := range seats {
				if !e.Audience.Sees(Viewer{Seat: v}) {
					continue
				}
				for owner, cards := range holes {
					if owner == v || (e.Kind == "show" && e.Seat == owner) {
						continue
					}
					for _, c := range cards {
						if bytes.Contains(e.Detail, []byte(c)) {
							t.Fatalf("game %d: seat %d may see event %s holding seat %d's card %s", game, v, e.Kind, owner, c)
						}
					}
				}
			}
		}
		res, _ := hand.Result()
		for owner, cards := range holes {
			if !hidden(NoSeat, owner) {
				continue
			}
			for _, c := range cards {
				if bytes.Contains(res.Summary, []byte(c)) {
					t.Fatalf("game %d: the result shows seat %d's unshown card %s", game, owner, c)
				}
			}
		}
	}
}

// TestTheGameStateSurvivesSavingBetweenHands saves the state the rules keep
// between hands as the table would, reloads it, and checks that the next
// hand dealt from it with the same seed is the same hand.
func TestTheGameStateSurvivesSavingBetweenHands(t *testing.T) {
	rules := Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	seats := []SeatID{1, 2, 3, 4}
	rnd := rand.New(rand.NewPCG(5, 5))
	first, _, err := rules.Deal(nil, seats, randomSeed(rnd))
	if err != nil {
		t.Fatal(err)
	}
	playRandomly(t, first, rnd, nil)
	res, _ := first.Result()

	type savedTable struct {
		Game json.RawMessage `json:"game"`
	}
	saved, err := json.MarshalIndent(savedTable{Game: res.Game}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var loaded savedTable
	if err := json.Unmarshal(saved, &loaded); err != nil {
		t.Fatal(err)
	}

	seed := randomSeed(rnd)
	a, ea, err := rules.Deal(res.Game, seats, seed)
	if err != nil {
		t.Fatal(err)
	}
	b, eb, err := rules.Deal(loaded.Game, seats, seed)
	if err != nil {
		t.Fatal(err)
	}
	watcher := Viewer{Watcher: true}
	if !bytes.Equal(a.View(watcher), b.View(watcher)) {
		t.Fatalf("the reloaded state dealt a different hand:\n%s\n%s", a.View(watcher), b.View(watcher))
	}
	if fmt.Sprint(ea) != fmt.Sprint(eb) {
		t.Fatal("the reloaded state dealt different events")
	}
}

func TestTheButtonMovesAndALeaverStaysInTheStandings(t *testing.T) {
	rules := Holdem{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	var seed Seed
	first, _, err := rules.Deal(nil, []SeatID{1, 2, 3}, seed)
	if err != nil {
		t.Fatal(err)
	}
	h1 := first.(*holdem)
	for !h1.over() {
		must(t, h1, fold)
	}
	res1, _ := first.Result()
	// Seat 3 leaves between hands, taking its chips.
	second, _, err := rules.Deal(res1.Game, []SeatID{1, 2}, seed)
	if err != nil {
		t.Fatal(err)
	}
	h2 := second.(*holdem)
	if h2.button == h1.button {
		t.Fatal("the button did not move")
	}
	if h2.player(3) != nil {
		t.Fatal("a seat that left was dealt in")
	}
	for !h2.over() {
		must(t, h2, fold)
	}
	res2, _ := second.Result()
	var three *Standing
	for i := range res2.Standings {
		if res2.Standings[i].Seat == 3 {
			three = &res2.Standings[i]
		}
	}
	if three == nil {
		t.Fatalf("the seat that left is missing from the standings %+v", res2.Standings)
	}
	if three.Score != h1.player(3).stack || three.Dealt {
		t.Fatalf("the seat that left stands as %+v", *three)
	}
	if !slices.Equal(res2.InPlay, []SeatID{1, 2}) {
		t.Fatalf("in play %v", res2.InPlay)
	}
}
