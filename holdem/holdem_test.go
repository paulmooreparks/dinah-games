package holdem

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
)

var (
	fold  = engine.Move{Kind: "fold"}
	check = engine.Move{Kind: "check"}
	call  = engine.Move{Kind: "call"}
)

// raise makes a bet or raise to a total for the street, as the hand's
// options call it at that moment.
func raise(h *holdemHand, to int) engine.Move {
	if h.currentBet == 0 {
		return engine.Move{Kind: "bet", Amount: to}
	}
	return engine.Move{Kind: "raise", Amount: to}
}

func must(t *testing.T, h *holdemHand, m engine.Move) {
	t.Helper()
	if err := h.act(m); err != nil {
		t.Fatalf("%v refused: %v", m, err)
	}
}

func chips(pairs ...int) []seatChips {
	out := []seatChips{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, seatChips{Seat: engine.SeatID(pairs[i]), Chips: pairs[i+1]})
	}
	return out
}

func newHand(t *testing.T, seats []seatChips, button, sb, bb int, deck *cards.Deck) *holdemHand {
	t.Helper()
	if deck == nil {
		var s engine.Seed
		deck = cards.NewDeck(s)
	}
	h, err := newHoldem(seats, engine.SeatID(button), sb, bb, deck, holdemGame{})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func toAct(t *testing.T, h *holdemHand) engine.SeatID {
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
func stacked(t *testing.T, seats []int, button int, holes map[int]string, board string) *cards.Deck {
	t.Helper()
	order := slices.Clone(seats)
	slices.Sort(order)
	bi := slices.Index(order, button)
	var dealt []cards.Card
	for round := 0; round < 2; round++ {
		for k := 1; k <= len(order); k++ {
			cs, err := cards.ParseCards(holes[order[(bi+k)%len(order)]])
			if err != nil {
				t.Fatal(err)
			}
			dealt = append(dealt, cs[round])
		}
	}
	b, err := cards.ParseCards(board)
	if err != nil {
		t.Fatal(err)
	}
	var spare []cards.Card
	for _, c := range cards.Standard() {
		if !slices.Contains(dealt, c) && !slices.Contains(b, c) {
			spare = append(spare, c)
		}
	}
	top := slices.Clone(dealt)
	top = append(top, spare[0], b[0], b[1], b[2], spare[1], b[3], spare[2], b[4])
	top = append(top, spare[3:]...)
	return cards.DeckOf(top)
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
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	var s engine.Seed
	hand, _, err := rules.Deal(nil, []engine.SeatID{1, 3, 5}, s)
	if err != nil {
		t.Fatal(err)
	}
	turns := hand.Turns()
	if len(turns) != 1 {
		t.Fatalf("%d turns", len(turns))
	}
	turn := turns[0]
	want := []engine.Option{{Kind: "fold"}, {Kind: "call", Amount: 20}, {Kind: "raise", Min: 40, Max: 1000}}
	if !slices.Equal(turn.Options, want) {
		t.Fatalf("options %+v, want %+v", turn.Options, want)
	}
	if turn.Seat != turn.Hand {
		t.Fatal("in Hold 'Em a seat plays its own hand")
	}
	for _, bad := range []engine.Move{check, {Kind: "raise", Amount: 39}, {Kind: "raise", Amount: 1001}, {Kind: "bet", Amount: 60}, {Kind: "call", Amount: 10}, {Kind: "call", Value: "20"}} {
		if err := turn.Allows(bad); err == nil {
			t.Fatalf("%+v was allowed", bad)
		}
		if _, err := hand.Apply(turn, bad); err == nil {
			t.Fatalf("the hand applied %+v", bad)
		}
	}
	if err := turn.Allows(engine.Move{Kind: "raise", Amount: 40}); err != nil {
		t.Fatal(err)
	}
	if got := hand.Fallback(turn); got != fold {
		t.Fatalf("the fallback facing a bet is %+v", got)
	}
	other := engine.Turn{Seat: turn.Seat + 1, Hand: turn.Seat + 1, Options: turn.Options}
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
// calling more often than anything else, so that hands run to the river as well as end early.
func playRandomly(t *testing.T, hand engine.Hand, rnd *rand.Rand, each func()) []engine.Event {
	t.Helper()
	var events []engine.Event
	for guard := 0; guard < 500; guard++ {
		turns := hand.Turns()
		if len(turns) == 0 {
			return events
		}
		turn := turns[0]
		var choices []engine.Move
		for _, o := range turn.Options {
			switch {
			case o.Max > 0:
				choices = append(choices, engine.Move{Kind: o.Kind, Amount: o.Min + rnd.IntN(o.Max-o.Min+1)})
			case o.Kind == "call":
				choices = append(choices, engine.Move{Kind: o.Kind}, engine.Move{Kind: o.Kind})
			default:
				choices = append(choices, engine.Move{Kind: o.Kind})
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

func randomSeed(rnd *rand.Rand) engine.Seed {
	var s engine.Seed
	for i := range s {
		s[i] = byte(rnd.IntN(256))
	}
	return s
}

func TestRandomLegalPlayNeverMakesOrLosesAChip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 7))
	for game := 0; game < 2000; game++ {
		n := 2 + rnd.IntN(5)
		state := holdemGame{Stacks: map[engine.SeatID]int{}}
		seats := []engine.SeatID{}
		total := 0
		for s := 1; s <= n; s++ {
			c := (1 + rnd.IntN(39)) * 25
			state.Stacks[engine.SeatID(s)] = c
			seats = append(seats, engine.SeatID(s))
			total += c
		}
		state.Button = engine.SeatID(rnd.IntN(n))
		raw, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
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
		h := hand.(*holdemHand)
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
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	for game := 0; game < 200; game++ {
		n := 2 + rnd.IntN(5)
		var seats []engine.SeatID
		for s := 1; s <= n; s++ {
			seats = append(seats, engine.SeatID(s))
		}
		hand, dealt, err := rules.Deal(nil, seats, randomSeed(rnd))
		if err != nil {
			t.Fatal(err)
		}
		h := hand.(*holdemHand)
		holes := map[engine.SeatID][]string{}
		for _, p := range h.players {
			for _, c := range p.hole {
				holes[p.seat] = append(holes[p.seat], `"`+c.String()+`"`)
			}
		}
		hidden := func(viewer, owner engine.SeatID) bool {
			if viewer == owner {
				return false
			}
			p := h.player(owner)
			return !(h.over() && h.showdown && !p.folded)
		}
		checkViews := func() {
			for _, v := range seats {
				view := string(hand.View(engine.Viewer{Seat: v}))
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
			watch := string(hand.View(engine.Viewer{Watcher: true}))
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
				if !e.Audience.Sees(engine.Viewer{Seat: v}) {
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
			if !hidden(engine.NoSeat, owner) {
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
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	seats := []engine.SeatID{1, 2, 3, 4}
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
	watcher := engine.Viewer{Watcher: true}
	if !bytes.Equal(a.View(watcher), b.View(watcher)) {
		t.Fatalf("the reloaded state dealt a different hand:\n%s\n%s", a.View(watcher), b.View(watcher))
	}
	if fmt.Sprint(ea) != fmt.Sprint(eb) {
		t.Fatal("the reloaded state dealt different events")
	}
}

func TestTheButtonMovesAndALeaverStaysInTheStandings(t *testing.T) {
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	var seed engine.Seed
	first, _, err := rules.Deal(nil, []engine.SeatID{1, 2, 3}, seed)
	if err != nil {
		t.Fatal(err)
	}
	h1 := first.(*holdemHand)
	for !h1.over() {
		must(t, h1, fold)
	}
	res1, _ := first.Result()
	// Seat 3 leaves between hands, taking its chips.
	second, _, err := rules.Deal(res1.Game, []engine.SeatID{1, 2}, seed)
	if err != nil {
		t.Fatal(err)
	}
	h2 := second.(*holdemHand)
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
	var three *engine.Standing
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
	if !slices.Equal(res2.InPlay, []engine.SeatID{1, 2}) {
		t.Fatalf("in play %v", res2.InPlay)
	}
}

// TestAHandOverOnTheBlindsCarriesItsResult is the case where every player
// is all in from the blinds, so the hand is over as soon as it is dealt.
// The state carried to the next hand must be the one the hand ended with.
func TestAHandOverOnTheBlindsCarriesItsResult(t *testing.T) {
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 5}
	// Seat 3 left earlier with 100 chips, and four hands have been played.
	before, _ := json.Marshal(holdemGame{Stacks: map[engine.SeatID]int{3: 100}, Hands: 4})
	var seed engine.Seed
	hand, _, err := rules.Deal(before, []engine.SeatID{1, 2}, seed)
	if err != nil {
		t.Fatal(err)
	}
	if len(hand.Turns()) != 0 {
		t.Fatal("players all in from the blinds were asked to act")
	}
	res, over := hand.Result()
	if !over {
		t.Fatal("the hand did not end")
	}
	var g holdemGame
	if err := json.Unmarshal(res.Game, &g); err != nil {
		t.Fatal(err)
	}
	h := hand.(*holdemHand)
	if g.Hands != 5 || g.Button != h.button || g.Stacks[3] != 100 {
		t.Fatalf("the carried state forgot the hand: %+v", g)
	}
	for _, p := range h.players {
		if g.Stacks[p.seat] != p.stack {
			t.Fatalf("seat %d ended with %d and carries %d", p.seat, p.stack, g.Stacks[p.seat])
		}
	}
	if g.Stacks[1]+g.Stacks[2] != 10 {
		t.Fatalf("stacks %v", g.Stacks)
	}
}

// TestShortAllInsThatAddUpToAFullRaiseReopenTheBetting follows the Poker
// TDA rule "Re-Opening the Bet": cumulative short all-ins that total a full
// raise reopen the betting for a player who has already acted, and a single
// short all-in does not (see TestAShortAllInDoesNotReopenTheBetting).
func TestShortAllInsThatAddUpToAFullRaiseReopenTheBetting(t *testing.T) {
	// Seat 4 is the button, so seats 1 and 2 post the blinds, seat 3 acts
	// first before the flop, and seat 1 acts first after it.
	h := newHand(t, chips(1, 1000, 2, 1000, 3, 170, 4, 220), 4, 10, 20, nil)
	must(t, h, call)  // 3 calls 20
	must(t, h, call)  // 4 calls 20
	must(t, h, call)  // 1 completes
	must(t, h, check) // 2 checks
	if h.street != 1 {
		t.Fatal("the flop should be dealt")
	}
	must(t, h, raise(h, 100)) // 1 bets 100
	must(t, h, call)          // 2 calls 100
	must(t, h, raise(h, 150)) // 3 all in for 150, 50 more, short
	must(t, h, raise(h, 200)) // 4 all in for 200, 50 more, short
	if toAct(t, h) != 1 {
		t.Fatal("seat 1 should answer the all-ins")
	}
	l := h.legal()
	if !l.canRaise || l.minTo != 300 {
		t.Fatalf("two short all-ins adding to a full raise of 100 should let seat 1 raise to 300: %+v", l)
	}
}

func TestAGameWithOnePlayerLeftIsOver(t *testing.T) {
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	game, _ := json.Marshal(holdemGame{Stacks: map[engine.SeatID]int{1: 2000, 2: 0}})
	var seed engine.Seed
	for name, seats := range map[string][]engine.SeatID{"busted": {1, 2}, "left": {1}} {
		if _, _, err := rules.Deal(game, seats, seed); !errors.Is(err, engine.ErrGameOver) {
			t.Fatalf("%s: dealing to one player with chips gave %v", name, err)
		}
	}
}

// TestTwoAllInsAtTheLargestStacksKeepEveryChip plays two all-ins at the
// largest blinds and stacks the limits allow, with all the chips 24 seats
// could bring in play.
func TestTwoAllInsAtTheLargestStacksKeepEveryChip(t *testing.T) {
	rules := Rules{SmallBlind: MaxBlind, BigBlind: MaxBlind, StartingStack: MaxBuyIn * MaxBlind}
	half := engine.MaxSeatsEver * rules.StartingStack / 2
	game, _ := json.Marshal(holdemGame{Stacks: map[engine.SeatID]int{1: half, 2: half}})
	var seed engine.Seed
	hand, _, err := rules.Deal(game, []engine.SeatID{1, 2}, seed)
	if err != nil {
		t.Fatal(err)
	}
	for len(hand.Turns()) > 0 {
		turn := hand.Turns()[0]
		m := engine.Move{Kind: "call"}
		for _, o := range turn.Options {
			if o.Ranged() {
				m = engine.Move{Kind: o.Kind, Amount: o.Max}
			}
		}
		if _, err := hand.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := hand.Result()
	var after holdemGame
	json.Unmarshal(res.Game, &after)
	if after.Stacks[1]+after.Stacks[2] != 2*half || 2*half >= 1<<53 {
		t.Fatalf("stacks %v from %d each", after.Stacks, half)
	}
	h := hand.(*holdemHand)
	if h.pot() != 2*half {
		t.Fatalf("the pot is %d, want %d", h.pot(), 2*half)
	}
}

// TestASavedGameIsHeldToItsChipAllowance reads carried games that no table
// could have made: every stack legal but too many chips in all, more than
// 24 seats, and a seat out of range. A game at exactly the allowance deals.
func TestASavedGameIsHeldToItsChipAllowance(t *testing.T) {
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 1000}
	allowance := engine.MaxSeatsEver * rules.StartingStack
	var seed engine.Seed
	deal := func(stacks map[engine.SeatID]int, seats []engine.SeatID) error {
		g, _ := json.Marshal(holdemGame{Stacks: stacks})
		_, _, err := rules.Deal(g, seats, seed)
		return err
	}
	if err := deal(map[engine.SeatID]int{1: allowance / 2, 2: allowance / 2}, []engine.SeatID{1, 2}); err != nil {
		t.Fatalf("a game at the allowance was refused: %v", err)
	}
	if err := deal(map[engine.SeatID]int{1: allowance / 2, 2: allowance / 2}, []engine.SeatID{1, 2, 3}); err == nil {
		t.Fatal("a new seat's starting stack took the game past its allowance")
	}
	if err := deal(map[engine.SeatID]int{1: allowance, 2: allowance}, []engine.SeatID{1, 2}); err == nil {
		t.Fatal("two legal stacks over the allowance in all were accepted")
	}
	many := map[engine.SeatID]int{}
	for i := 1; i <= engine.MaxSeatsEver+1; i++ {
		many[engine.SeatID(i)] = 1
	}
	if err := deal(many, []engine.SeatID{1, 2}); err == nil {
		t.Fatal("a game with more than 24 seats was accepted")
	}
	if err := deal(map[engine.SeatID]int{1: 500, 99: 500}, []engine.SeatID{1, 99}); err == nil {
		t.Fatal("a seat numbered past 24 was accepted")
	}
}

// TestThePlayerLeftWithChipsWins is the review's case: a player who won
// 400 and left keeps it in the standings, the two left play for their 200,
// and the survivor is the winner the rules report.
func TestThePlayerLeftWithChipsWins(t *testing.T) {
	rules := Rules{SmallBlind: 10, BigBlind: 20, StartingStack: 200}
	game, _ := json.Marshal(holdemGame{Stacks: map[engine.SeatID]int{1: 400, 2: 100, 3: 100}})
	for n := 0; ; n++ {
		var seed engine.Seed
		seed[0] = byte(n)
		hand, _, err := rules.Deal(game, []engine.SeatID{2, 3}, seed)
		if err != nil {
			t.Fatal(err)
		}
		for len(hand.Turns()) > 0 {
			turn := hand.Turns()[0]
			m := engine.Move{Kind: "call"}
			for _, o := range turn.Options {
				if o.Ranged() {
					m = engine.Move{Kind: o.Kind, Amount: o.Max}
				}
			}
			if _, err := hand.Apply(turn, m); err != nil {
				t.Fatal(err)
			}
		}
		res, _ := hand.Result()
		if !res.Over {
			game = res.Game
			continue
		}
		if len(res.Winners) != 1 || res.Winners[0] == 1 || !slices.Contains(res.InPlay, res.Winners[0]) {
			t.Fatalf("the winners are %v of %+v", res.Winners, res.Standings)
		}
		return
	}
}
