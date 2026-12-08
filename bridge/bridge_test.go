package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
)

var four = []engine.SeatID{1, 2, 3, 4}

func mustCards(t *testing.T, s string) []cards.Card {
	t.Helper()
	cs, err := cards.ParseCards(s)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func deal(t *testing.T, g json.RawMessage) *hand {
	t.Helper()
	h, _, err := Rules{}.Deal(g, four, engine.Seed{})
	if err != nil {
		t.Fatal(err)
	}
	return h.(*hand)
}

func gameAt(t *testing.T, g game) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// calls makes each call in turn, failing the test if one is refused.
func calls(t *testing.T, h *hand, cs ...string) {
	t.Helper()
	for _, c := range cs {
		m := engine.Move{Kind: c}
		if c[0] >= '1' && c[0] <= '7' {
			m = engine.Move{Kind: "bid", Value: c}
		}
		if _, err := h.Apply(h.Turns()[0], m); err != nil {
			t.Fatalf("%s refused: %v", c, err)
		}
	}
}

func kinds(turn engine.Turn) map[string]int {
	out := map[string]int{}
	for _, o := range turn.Options {
		out[o.Kind]++
	}
	return out
}

func playCard(t *testing.T, h *hand, card string) {
	t.Helper()
	if _, err := h.Apply(h.Turns()[0], engine.Move{Kind: "play", Value: card}); err != nil {
		t.Fatalf("%s refused: %v", card, err)
	}
}

func TestPartnersSitOppositeAndFourAreNeeded(t *testing.T) {
	if got := fmt.Sprint(Rules{}.Partnerships([]engine.SeatID{7, 2, 9, 4})); got != "[[2 7] [4 9]]" {
		t.Fatalf("partnerships %s", got)
	}
	if _, _, err := (Rules{}).Deal(nil, []engine.SeatID{1, 2, 3}, engine.Seed{}); !errors.Is(err, engine.ErrNeedPlayers) {
		t.Fatalf("three players gave %v", err)
	}
	over := gameAt(t, game{Seats: [4]engine.SeatID{1, 2, 3, 4}, Deal: 4, Hands: 4})
	if _, _, err := (Rules{}).Deal(over, four, engine.Seed{}); !errors.Is(err, engine.ErrGameOver) {
		t.Fatalf("a game of four deals dealt again: %v", err)
	}
}

// TestTheDealerAndVulnerabilityFollowTheDealNumber checks Chicago's four
// deals: North, East, South and West deal in turn, with neither side, North
// and South, East and West, and both sides vulnerable.
func TestTheDealerAndVulnerabilityFollowTheDealNumber(t *testing.T) {
	want := [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}}
	for d := 0; d < 4; d++ {
		h := deal(t, gameAt(t, game{Seats: [4]engine.SeatID{1, 2, 3, 4}, Deal: d, Hands: d}))
		if h.dealer != d || h.vul != want[d] {
			t.Fatalf("deal %d: dealer position %d, vulnerable %v", d+1, h.dealer, h.vul)
		}
		if h.Turns()[0].Seat != h.seat(d) {
			t.Fatalf("deal %d: the dealer does not call first", d+1)
		}
		seen := map[cards.Card]bool{}
		for p := range h.hands {
			if len(h.hands[p]) != 13 {
				t.Fatalf("position %d has %d cards", p, len(h.hands[p]))
			}
			for _, c := range h.hands[p] {
				if seen[c] {
					t.Fatalf("%s dealt twice", c)
				}
				seen[c] = true
			}
		}
	}
}

// TestTheAuctionOffersOnlyLegalCalls checks each kind of call against
// Pagat's rules: bids above the last, a double only of an opponent's bid
// not yet doubled, and a redouble only of one's own side's bid doubled.
func TestTheAuctionOffersOnlyLegalCalls(t *testing.T) {
	h := deal(t, nil)
	if k := kinds(h.Turns()[0]); k["pass"] != 1 || k["bid"] != 35 || k["double"] != 0 || k["redouble"] != 0 {
		t.Fatalf("the opening calls are %v", k)
	}
	calls(t, h, "1S") // North
	if k := kinds(h.Turns()[0]); k["double"] != 1 || k["redouble"] != 0 || k["bid"] != 31 {
		t.Fatalf("after 1S, East may make %v", k)
	}
	if err := h.Turns()[0].Allows(engine.Move{Kind: "bid", Value: "1H"}); err == nil {
		t.Fatal("a lower bid was allowed")
	}
	calls(t, h, "pass") // East
	if k := kinds(h.Turns()[0]); k["double"] != 0 || k["redouble"] != 0 {
		t.Fatalf("South may double or redouble its partner's bid: %v", k)
	}
	calls(t, h, "pass") // South
	if k := kinds(h.Turns()[0]); k["double"] != 1 {
		t.Fatalf("West may not double an opponent's bid after two passes: %v", k)
	}
	calls(t, h, "double") // West
	if k := kinds(h.Turns()[0]); k["double"] != 0 || k["redouble"] != 1 {
		t.Fatalf("after the double, North may make %v", k)
	}
	calls(t, h, "pass") // North
	if k := kinds(h.Turns()[0]); k["double"] != 0 || k["redouble"] != 0 {
		t.Fatalf("East may double its partner's double or redouble: %v", k)
	}
	calls(t, h, "pass", "redouble") // East, South
	if k := kinds(h.Turns()[0]); k["double"] != 0 || k["redouble"] != 0 {
		t.Fatalf("after the redouble, West may make %v", k)
	}
	calls(t, h, "2C") // West: a new bid cancels the double and redouble
	if h.contract != (Contract{Level: 2, Strain: Clubs}) {
		t.Fatalf("the contract is %v", h.contract)
	}
	if k := kinds(h.Turns()[0]); k["double"] != 1 {
		t.Fatalf("after a new bid, North may not double it: %v", k)
	}
}

// TestFourPassesThrowTheDealIn passes out a deal. It is not one of the four,
// and the same dealer deals again with the same vulnerability.
func TestFourPassesThrowTheDealIn(t *testing.T) {
	g := gameAt(t, game{Seats: [4]engine.SeatID{1, 2, 3, 4}, Deal: 2, Hands: 3, Totals: [2]int{150, 40}, Below: [2]int{0, 40}})
	h := deal(t, g)
	calls(t, h, "pass", "pass", "pass")
	if len(h.Turns()) == 0 || kinds(h.Turns()[0])["bid"] != 35 {
		t.Fatal("the fourth player may not bid after three passes")
	}
	calls(t, h, "pass")
	res, ok := h.Result()
	if !ok || res.Over {
		t.Fatalf("a passed-out deal gave %+v, %v", res, ok)
	}
	var next game
	json.Unmarshal(res.Game, &next)
	if next.Deal != 2 || next.Hands != 4 || next.Totals != [2]int{150, 40} || next.Below != [2]int{0, 40} {
		t.Fatalf("after a pass-out the game is %+v", next)
	}
	again := deal(t, res.Game)
	if again.dealer != h.dealer || again.vul != h.vul {
		t.Fatalf("the redeal is by position %d with %v, after %d with %v", again.dealer, again.vul, h.dealer, h.vul)
	}
}

// TestThreePassesEndTheAuctionAndTheFirstToNameTheDenominationDeclares
// ends auctions three ways and checks the contract, the declarer and the
// opening leader.
func TestThreePassesEndTheAuctionAndTheFirstToNameTheDenominationDeclares(t *testing.T) {
	for _, c := range []struct {
		calls    []string
		contract string
		declarer int
	}{
		{[]string{"1H", "pass", "4H", "pass", "pass", "pass"}, "4H", 0},
		{[]string{"1S", "pass", "2H", "pass", "4H", "pass", "pass", "pass"}, "4H", 2},
		{[]string{"pass", "1NT", "double", "pass", "pass", "pass"}, "1NTX", 1},
		{[]string{"pass", "1NT", "double", "redouble", "pass", "pass", "pass"}, "1NTXX", 1},
	} {
		h := deal(t, nil)
		calls(t, h, c.calls...)
		if h.phase != playing || h.contract.String() != c.contract || h.declarer != c.declarer {
			t.Fatalf("%v: phase %d, contract %s, declarer %d", c.calls, h.phase, h.contract, h.declarer)
		}
		lead := h.Turns()[0]
		if lead.Seat != h.seat((c.declarer+1)%4) || lead.Hand != lead.Seat {
			t.Fatalf("%v: the opening lead is %+v", c.calls, lead)
		}
	}
}

// TestTheDeclarerPlaysTheDummysCards plays the first trick of a contract.
// The dummy's cards are played on the declarer's decision; the dummy's seat
// never decides.
func TestTheDeclarerPlaysTheDummysCards(t *testing.T) {
	h := deal(t, nil)
	calls(t, h, "1NT", "pass", "pass", "pass") // North declares, South is the dummy
	lead := h.Turns()[0]
	playCard(t, h, lead.Options[0].Value) // East leads
	turn := h.Turns()[0]
	if turn.Hand != h.seat(2) || turn.Seat != h.seat(0) {
		t.Fatalf("the dummy's turn is %+v", turn)
	}
	if _, err := h.Apply(engine.Turn{Seat: h.seat(2), Hand: h.seat(2)}, engine.Move{Kind: "play", Value: turn.Options[0].Value}); !errors.Is(err, engine.ErrNotYourTurn) {
		t.Fatalf("the dummy played its own card: %v", err)
	}
	var declarerView struct {
		Turn, PlayingFrom engine.SeatID
	}
	json.Unmarshal(h.View(engine.Viewer{Seat: h.seat(0)}), &declarerView)
	if declarerView.Turn != h.seat(0) || declarerView.PlayingFrom != h.seat(2) {
		t.Fatalf("the declarer's view says %+v, not that it plays from the dummy", declarerView)
	}
	playCard(t, h, turn.Options[0].Value)
	if next := h.Turns()[0]; next.Seat != h.seat(3) || next.Hand != h.seat(3) {
		t.Fatalf("after the dummy, the turn is %+v", next)
	}
}

// TestNoHandIsSeenUntilTheOpeningLeadThenOnlyTheDummys checks every seat's
// view before and after the opening lead, and the events that reveal cards.
func TestNoHandIsSeenUntilTheOpeningLeadThenOnlyTheDummys(t *testing.T) {
	h := deal(t, nil)
	sees := func(v engine.Viewer, p int) []bool {
		view := string(h.View(v))
		var out []bool
		for _, c := range h.hands[p] {
			out = append(out, strings.Contains(view, `"`+c.String()+`"`))
		}
		return out
	}
	all := func(bs []bool, want bool) bool {
		for _, b := range bs {
			if b != want {
				return false
			}
		}
		return true
	}
	check := func(when string, exposed int) {
		for p := 0; p < 4; p++ {
			for q := 0; q < 4; q++ {
				if want := p == q || q == exposed; !all(sees(engine.Viewer{Seat: h.seat(p)}, q), want) {
					t.Fatalf("%s: position %d's view of position %d's cards should be %v", when, p, q, want)
				}
			}
			if !all(sees(engine.Viewer{Watcher: true}, p), true) {
				t.Fatalf("%s: the watcher cannot see position %d", when, p)
			}
			if !all(sees(engine.Viewer{}, p), p == exposed) {
				t.Fatalf("%s: a viewer with no seat sees position %d wrongly", when, p)
			}
		}
	}
	check("in the auction", -1)
	calls(t, h, "1S", "pass", "pass", "pass")
	check("before the opening lead", -1)
	events, _ := h.Apply(h.Turns()[0], engine.Move{Kind: "play", Value: h.Turns()[0].Options[0].Value})
	check("after the opening lead", 2)
	shown := false
	for _, e := range events {
		if e.Kind == "dummy" {
			shown = e.Audience.Everyone && e.Seat == h.seat(2)
		}
	}
	if !shown {
		t.Fatal("the opening lead did not show the dummy's hand to everyone")
	}
	_, dealt, _ := (Rules{}).Deal(nil, four, engine.Seed{})
	for _, e := range dealt {
		if e.Kind == "hand" && len(e.Audience.Seats) != 1 {
			t.Fatalf("a dealt hand reaches %v", e.Audience)
		}
		if e.Kind == "dummy" {
			t.Fatal("the dummy was shown at the deal")
		}
	}
}

func TestAPlayerMustFollowSuitAndTheTrumpOrHighestOfTheSuitLedWins(t *testing.T) {
	h := deal(t, nil)
	calls(t, h, "1H", "pass", "pass", "pass") // hearts are trumps
	h.hands = [4][]cards.Card{mustCards(t, "2h 3c"), mustCards(t, "Ac Kd"), mustCards(t, "5c 9s"), mustCards(t, "Qc 4c")}
	playCard(t, h, "Ac") // East leads
	if got := h.Turns()[0].Options; len(got) != 1 || got[0].Value != "5c" {
		t.Fatalf("the dummy, holding a club, may play %v", got)
	}
	playCard(t, h, "5c")
	if got := h.Turns()[0].Options; len(got) != 2 {
		t.Fatalf("West, holding clubs, may play %v", got)
	}
	playCard(t, h, "Qc")
	if got := h.Turns()[0].Options; len(got) != 1 || got[0].Value != "3c" {
		t.Fatalf("North may play %v", got)
	}
	for _, c := range []struct {
		trick string
		trump byte
		want  int
	}{
		{"Ac 5c Qc 2h", 'h', 3},
		{"Ac 5c Qc 3c", 'h', 0},
		{"4c Ac Ks 2h", 's', 2},
		{"4c 5c As Kh", 0, 1},
		{"Th 2h 9h Jh", 0, 3},
	} {
		if got := Winner(mustCards(t, c.trick), c.trump); got != c.want {
			t.Fatalf("%s with trump %q: card %d wins, want %d", c.trick, c.trump, got, c.want)
		}
	}
}

// TestScoring checks every scoring rule of Pagat's Rubber Bridge section,
// one case or more for each.
func TestScoring(t *testing.T) {
	c := func(level int, s Strain, doubled int) Contract { return Contract{level, s, doubled} }
	for _, x := range []struct {
		name     string
		contract Contract
		tricks   int
		vul      bool
		want     Result
	}{
		{"clubs score 20 a trick", c(3, Clubs, 0), 9, false, Result{Made: true, Below: 60}},
		{"diamonds score 20 a trick", c(5, Diamonds, 0), 11, false, Result{Made: true, Below: 100}},
		{"hearts score 30 a trick", c(2, Hearts, 0), 8, false, Result{Made: true, Below: 60}},
		{"spades score 30 a trick", c(4, Spades, 0), 10, true, Result{Made: true, Below: 120}},
		{"no trumps score 40 then 30", c(3, NoTrumps, 0), 9, false, Result{Made: true, Below: 100}},
		{"one no trump scores 40", c(1, NoTrumps, 0), 7, false, Result{Made: true, Below: 40}},
		{"doubling doubles the tricks bid", c(2, Hearts, 1), 8, false, Result{Made: true, Below: 120, Insult: 50}},
		{"redoubling quadruples them", c(1, NoTrumps, 2), 7, false, Result{Made: true, Below: 160, Insult: 100}},
		{"minor overtricks score 20", c(1, Clubs, 0), 9, true, Result{Made: true, Below: 20, Overtricks: 40}},
		{"major overtricks score 30", c(2, Spades, 0), 10, false, Result{Made: true, Below: 60, Overtricks: 60}},
		{"no-trump overtricks score 30", c(1, NoTrumps, 0), 9, false, Result{Made: true, Below: 40, Overtricks: 60}},
		{"doubled overtricks score 100 not vulnerable", c(2, Clubs, 1), 10, false, Result{Made: true, Below: 80, Overtricks: 200, Insult: 50}},
		{"doubled overtricks score 200 vulnerable", c(1, NoTrumps, 1), 8, true, Result{Made: true, Below: 80, Overtricks: 200, Insult: 50}},
		{"redoubled overtricks score 200 not vulnerable", c(1, Hearts, 2), 8, false, Result{Made: true, Below: 120, Overtricks: 200, Insult: 100}},
		{"redoubled overtricks score 400 vulnerable", c(1, Hearts, 2), 9, true, Result{Made: true, Below: 120, Overtricks: 800, Insult: 100}},
		{"a small slam scores 500 not vulnerable", c(6, Spades, 0), 12, false, Result{Made: true, Below: 180, Slam: 500}},
		{"a small slam scores 750 vulnerable", c(6, Clubs, 0), 13, true, Result{Made: true, Below: 120, Overtricks: 20, Slam: 750}},
		{"a grand slam scores 1000 not vulnerable", c(7, NoTrumps, 0), 13, false, Result{Made: true, Below: 220, Slam: 1000}},
		{"a grand slam scores 1500 vulnerable", c(7, Hearts, 1), 13, true, Result{Made: true, Below: 420, Insult: 50, Slam: 1500}},
		{"a slam made by overtricks is no slam", c(5, Spades, 0), 12, false, Result{Made: true, Below: 150, Overtricks: 30}},
		{"undertricks cost 50 each not vulnerable", c(4, Spades, 0), 7, false, Result{Undertricks: 150}},
		{"undertricks cost 100 each vulnerable", c(4, Spades, 0), 8, true, Result{Undertricks: 200}},
		{"doubled, the first undertrick costs 100", c(3, Hearts, 1), 8, false, Result{Undertricks: 100}},
		{"doubled, the second and third cost 200", c(3, Hearts, 1), 6, false, Result{Undertricks: 500}},
		{"doubled, every one after costs 300", c(4, Hearts, 1), 5, false, Result{Undertricks: 1100}},
		{"doubled vulnerable, the first costs 200", c(3, Hearts, 1), 8, true, Result{Undertricks: 200}},
		{"doubled vulnerable, the rest cost 300", c(4, Hearts, 1), 5, true, Result{Undertricks: 1400}},
		{"redoubled undertricks cost twice", c(4, Hearts, 2), 5, false, Result{Undertricks: 2200}},
		{"redoubled vulnerable undertricks cost twice", c(3, Hearts, 2), 8, true, Result{Undertricks: 400}},
		{"the worst result: 7NT redoubled vulnerable, no tricks", c(7, NoTrumps, 2), 0, true, Result{Undertricks: 7600}},
	} {
		if got := Score(x.contract, x.tricks, x.vul); got != x.want {
			t.Fatalf("%s: %s with %d tricks, vulnerable %v, scored %+v, want %+v", x.name, x.contract, x.tricks, x.vul, got, x.want)
		}
	}
}

// TestChicagosGameAndPartScoreRules checks Chicago's own scoring: the game
// bonus by vulnerability, a part score carried to make a game, both sides'
// part scores cleared by a game, and the part-score bonus on the fourth
// deal only.
func TestChicagosGameAndPartScoreRules(t *testing.T) {
	made := func(c Contract, tricks int, vul bool) Result { return Score(c, tricks, vul) }
	var g game
	// A game not vulnerable scores 300.
	if gb, pb := g.record(0, made(Contract{4, Spades, 0}, 10, false), false, 0); gb != 300 || pb != 0 || g.Totals[0] != 420 || g.Below != [2]int{} {
		t.Fatalf("4S not vulnerable: bonuses %d and %d, game %+v", gb, pb, g)
	}
	// A game vulnerable scores 500.
	g = game{}
	if gb, _ := g.record(1, made(Contract{3, NoTrumps, 0}, 9, true), true, 1); gb != 500 || g.Totals[1] != 600 {
		t.Fatalf("3NT vulnerable: bonus %d, game %+v", gb, g)
	}
	// A part score is carried, and another makes it a game; both sides'
	// part scores are then cleared.
	g = game{}
	g.record(0, made(Contract{2, Hearts, 0}, 8, false), false, 0)
	g.record(1, made(Contract{1, Clubs, 0}, 7, false), false, 1)
	if g.Below != [2]int{60, 20} {
		t.Fatalf("the part scores carried are %v", g.Below)
	}
	if gb, _ := g.record(0, made(Contract{2, Diamonds, 0}, 8, false), false, 2); gb != 300 || g.Below != [2]int{} {
		t.Fatalf("60 and then 40 made bonus %d and left part scores %v", gb, g.Below)
	}
	// A part score on the fourth deal that does not complete a game scores
	// 100, and one on an earlier deal does not.
	g = game{}
	if _, pb := g.record(0, made(Contract{2, Clubs, 0}, 8, false), false, 2); pb != 0 {
		t.Fatalf("a part score on the third deal scored a bonus of %d", pb)
	}
	if _, pb := g.record(1, made(Contract{2, Clubs, 0}, 8, true), true, 3); pb != 100 || g.Totals[1] != 140 {
		t.Fatalf("a part score on the fourth deal scored a bonus of %d, total %d", pb, g.Totals[1])
	}
	// A part score on the fourth deal that completes a game scores the game.
	g = game{Below: [2]int{70, 0}}
	if gb, pb := g.record(0, made(Contract{1, Spades, 0}, 7, true), true, 3); gb != 500 || pb != 0 {
		t.Fatalf("a part score completing a game on the fourth deal scored %d and %d", gb, pb)
	}
	// A defeated contract scores only for the defenders, and leaves the
	// part scores alone.
	g = game{Below: [2]int{40, 30}}
	g.record(0, made(Contract{4, Hearts, 1}, 8, false), false, 1)
	if g.Totals != [2]int{0, 300} || g.Below != [2]int{40, 30} {
		t.Fatalf("a defeated 4HX left %+v", g)
	}
}

// TestPagatsChicagoExample scores the worked example in Pagat's Chicago
// section deal by deal, and reaches its totals of 550 to North and South
// and 630 to East and West.
func TestPagatsChicagoExample(t *testing.T) {
	var g game
	steps := []struct {
		side             int
		contract         Contract
		tricks           int
		totals           [2]int
		gameBonus, bonus int
	}{
		{0, Contract{2, Spades, 0}, 10, [2]int{120, 0}, 0, 0},      // 60 below, 60 above
		{1, Contract{1, NoTrumps, 0}, 7, [2]int{120, 40}, 0, 0},    // 40 below
		{1, Contract{2, Hearts, 0}, 9, [2]int{120, 630}, 500, 0},   // 60 below, 30 above, a vulnerable game
		{0, Contract{1, NoTrumps, 1}, 8, [2]int{550, 630}, 0, 100}, // 80 below, 200, 50 and 100 above
	}
	for d, s := range steps {
		vul := Vulnerable(d)[s.side]
		gb, pb := g.record(s.side, Score(s.contract, s.tricks, vul), vul, d)
		if g.Totals != s.totals || gb != s.gameBonus || pb != s.bonus {
			t.Fatalf("hand %d: totals %v and bonuses %d and %d, want %v, %d and %d", d+1, g.Totals, gb, pb, s.totals, s.gameBonus, s.bonus)
		}
	}
}

// TestTheDealBoundCoversEveryContract checks MaxDealPoints against every
// contract, doubling, result and vulnerability Score allows, with the
// largest Chicago bonus added to a made contract, and checks the bound is
// reached.
func TestTheDealBoundCoversEveryContract(t *testing.T) {
	most := 0
	for level := 1; level <= 7; level++ {
		for s := Clubs; s <= NoTrumps; s++ {
			for doubled := 0; doubled <= 2; doubled++ {
				for tricks := 0; tricks <= 13; tricks++ {
					for _, vul := range []bool{false, true} {
						r := Score(Contract{level, s, doubled}, tricks, vul)
						points := r.Undertricks
						if r.Made {
							points = r.Below + r.Overtricks + r.Insult + r.Slam + 500
						}
						most = max(most, points)
					}
				}
			}
		}
	}
	if most != MaxDealPoints {
		t.Fatalf("the most a deal adds is %d, and the bound is %d", most, MaxDealPoints)
	}
}

// checkedPlay plays one deal from a game state to its end, choosing each
// call and card with choose, and checks every step against the rules
// worked out here independently of the hand: each call legal by Pagat's
// rules, the declarer the first of its side to name the denomination, the
// opening lead from the declarer's left, the dummy's cards played on the
// declarer's decision, every card from the right hand and following suit
// when able, 13 tricks, and the totals as Score and the Chicago rules give
// them.
func checkedPlay(t *testing.T, g json.RawMessage, seed engine.Seed, choose func(h *hand, turn engine.Turn) engine.Move) engine.Result {
	t.Helper()
	eh, _, err := Rules{}.Deal(g, four, seed)
	if err != nil {
		t.Fatal(err)
	}
	h := eh.(*hand)
	var before game
	if len(g) > 0 {
		json.Unmarshal(g, &before)
	}
	held := h.hands
	for p := range held {
		held[p] = slices.Clone(held[p])
	}
	last, lastBy, doubled, passes, nCalls := -1, -1, 0, 0, 0
	first := map[[2]int]int{}
	declarer := -1
	var trick []cards.Card
	var trickBy []int
	won := [2]int{}
	for len(h.Turns()) > 0 {
		turn := h.Turns()[0]
		m := choose(h, turn)
		if declarer < 0 {
			p := (h.dealer + nCalls) % 4
			if turn.Seat != h.seat(p) || turn.Hand != turn.Seat {
				t.Fatalf("call %d is asked of %+v, not position %d", nCalls+1, turn, p)
			}
			ok := false
			switch m.Kind {
			case "pass":
				ok = true
				passes++
			case "double":
				ok = lastBy >= 0 && lastBy%2 != p%2 && doubled == 0
				doubled, passes = 1, 0
			case "redouble":
				ok = lastBy >= 0 && lastBy%2 == p%2 && doubled == 1
				doubled, passes = 2, 0
			case "bid":
				level, s, _ := parseBid(m.Value)
				rank := level*5 + int(s)
				ok = rank > last
				last, lastBy, doubled, passes = rank, p, 0, 0
				if _, seen := first[[2]int{p % 2, int(s)}]; !seen {
					first[[2]int{p % 2, int(s)}] = p
				}
			}
			if !ok {
				t.Fatalf("%+v was offered to position %d against the rules", m, p)
			}
			nCalls++
			if lastBy >= 0 && passes == 3 {
				declarer = first[[2]int{lastBy % 2, last % 5}]
			}
		} else {
			p := h.turn
			if len(trick) == 0 && won == [2]int{} && p != (declarer+1)%4 {
				t.Fatalf("the opening lead is from position %d, with the declarer at %d", p, declarer)
			}
			decides := p
			if p == (declarer+2)%4 {
				decides = declarer
			}
			if turn.Seat != h.seat(decides) || turn.Hand != h.seat(p) {
				t.Fatalf("the play from position %d is decided by %+v", p, turn)
			}
			c, _ := cards.ParseCard(m.Value)
			follow := len(trick) == 0 || c.Suit == trick[0].Suit || !slices.ContainsFunc(held[p], func(x cards.Card) bool { return x.Suit == trick[0].Suit })
			if !slices.Contains(held[p], c) || !follow {
				t.Fatalf("%s was offered from position %d against the rules", c, p)
			}
			held[p] = slices.DeleteFunc(held[p], func(x cards.Card) bool { return x == c })
			trick, trickBy = append(trick, c), append(trickBy, p)
		}
		if _, err := h.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
		if declarer >= 0 && h.declarer != declarer {
			t.Fatalf("the declarer is position %d, and the auction says %d", h.declarer, declarer)
		}
		if len(trick) == 4 {
			w := trickBy[Winner(trick, trumpSuit[last%5])]
			won[w%2]++
			if len(h.Turns()) > 0 && h.turn != w {
				t.Fatal("the trick's winner does not lead")
			}
			trick, trickBy = nil, nil
		}
	}
	res, _ := h.Result()
	var after game
	json.Unmarshal(res.Game, &after)
	if declarer < 0 {
		if nCalls != 4 || after.Deal != before.Deal || after.Totals != before.Totals || after.Hands != before.Hands+1 {
			t.Fatalf("a passed-out deal of %d calls left %+v from %+v", nCalls, after, before)
		}
		return res
	}
	if won[0]+won[1] != 13 || won != h.won {
		t.Fatalf("tricks %v against %v", won, h.won)
	}
	want := before
	ds := declarer % 2
	vul := Vulnerable(before.Deal)[ds]
	want.record(ds, Score(Contract{last / 5, Strain(last % 5), doubled}, won[ds], vul), vul, before.Deal)
	if after.Totals != want.Totals || after.Below != want.Below || after.Deal != before.Deal+1 {
		t.Fatalf("the deal left %+v, and the rules give %+v", after, want)
	}
	if res.Over != (after.Deal == Deals) {
		t.Fatalf("over is %v after deal %d", res.Over, after.Deal)
	}
	return res
}

func randomSeed(rnd *rand.Rand) engine.Seed {
	var seed engine.Seed
	for i := range seed {
		seed[i] = byte(rnd.IntN(256))
	}
	return seed
}

// randomPlay passes half the time in the auction, so that auctions are of
// every length and some deals are passed out, and otherwise makes any
// legal call or play at random.
func randomPlay(rnd *rand.Rand) func(h *hand, turn engine.Turn) engine.Move {
	return func(h *hand, turn engine.Turn) engine.Move {
		if h.phase == auction && rnd.IntN(2) == 0 {
			return engine.Move{Kind: "pass"}
		}
		o := turn.Options[rnd.IntN(len(turn.Options))]
		return engine.Move{Kind: o.Kind, Value: o.Value}
	}
}

// TestRandomLegalPlayKeepsTheRules plays 1,000 deals at random, carrying
// each game to its end and starting another, and requires every kind of
// outcome to have happened: passed-out deals, doubled and redoubled
// contracts, contracts made and defeated, games, and the fourth deal's
// part-score bonus.
func TestRandomLegalPlayKeepsTheRules(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	seen := map[string]int{}
	var g json.RawMessage
	for n := 0; n < 1000; n++ {
		res := checkedPlay(t, g, randomSeed(rnd), randomPlay(rnd))
		var s summary
		json.Unmarshal(res.Summary, &s)
		switch {
		case s.PassedOut:
			seen["passed out"]++
		case s.Score.Made:
			seen["made"]++
		default:
			seen["defeated"]++
		}
		if strings.HasSuffix(s.Contract, "XX") {
			seen["redoubled"]++
		} else if strings.HasSuffix(s.Contract, "X") {
			seen["doubled"]++
		}
		if s.GameBonus > 0 {
			seen["game"]++
		}
		if s.PartBonus > 0 {
			seen["part-score bonus"]++
		}
		g = res.Game
		if res.Over {
			seen["games"]++
			g = nil
		}
	}
	t.Logf("%v", seen)
	for _, k := range []string{"passed out", "made", "defeated", "doubled", "redoubled", "game", "part-score bonus", "games"} {
		if seen[k] == 0 {
			t.Fatalf("no deal was %s in 1,000: %v", k, seen)
		}
	}
}

// TestWholeGamesEndAfterFourScoredDeals plays 200 games at random to their
// end. Each ends after its fourth scored deal, whatever was passed out, and
// its winners are the side with the higher total, or all four when the
// totals are level.
func TestWholeGamesEndAfterFourScoredDeals(t *testing.T) {
	rnd := rand.New(rand.NewPCG(8, 1))
	for games := 0; games < 200; games++ {
		var g json.RawMessage
		scored := 0
		for n := 0; ; n++ {
			if n == 200 {
				t.Fatal("a game did not end in 200 deals")
			}
			res := checkedPlay(t, g, randomSeed(rnd), randomPlay(rnd))
			var s summary
			json.Unmarshal(res.Summary, &s)
			if !s.PassedOut {
				scored++
			}
			if !res.Over {
				g = res.Game
				continue
			}
			if scored != Deals {
				t.Fatalf("a game ended after %d scored deals", scored)
			}
			var want []engine.SeatID
			for side := 0; side < 2; side++ {
				if s.Totals[side] >= s.Totals[1-side] {
					want = append(want, s.Seats[side], s.Seats[side+2])
				}
			}
			slices.Sort(want)
			if fmt.Sprint(res.Winners) != fmt.Sprint(want) {
				t.Fatalf("totals %v won by %v, want %v", s.Totals, res.Winners, want)
			}
			break
		}
	}
}

func TestALevelGameIsASharedWin(t *testing.T) {
	g := gameAt(t, game{Seats: [4]engine.SeatID{1, 2, 3, 4}, Deal: 3, Hands: 3, Totals: [2]int{500, 500}})
	h := deal(t, g)
	calls(t, h, "1C", "pass", "pass", "pass")
	for len(h.Turns()) > 0 {
		h.Apply(h.Turns()[0], h.Fallback(h.Turns()[0]))
	}
	// Force level totals after the deal, then read the result again.
	h.game.Totals = [2]int{700, 700}
	res, _ := h.Result()
	if !res.Over || fmt.Sprint(res.Winners) != "[1 2 3 4]" {
		t.Fatalf("level totals gave over %v and winners %v", res.Over, res.Winners)
	}
}

// standInTable makes a table of four stand-in model seats, each choosing
// with choose.
func standInTable(t *testing.T, id string, seeds uint64, settings engine.Settings, choose func(rnd *rand.Rand, d engine.Decision) engine.Move) (*engine.Table, *enginetest.StandIns, *enginetest.MemData) {
	t.Helper()
	data := enginetest.NewMemData()
	tb, err := engine.CreateTable(context.Background(), data, id, Rules{}, settings, enginetest.SeedSource(seeds), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < 4; i++ {
		sid, _ := tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("B%d", i+1)})
		in := players.Add(sid, uint64(i+40), false)
		rnd := rand.New(rand.NewPCG(uint64(i), seeds))
		in.Script = func(_ context.Context, d engine.Decision, _ int) (engine.Answer, error) {
			return engine.Answer{Move: choose(rnd, d)}, nil
		}
	}
	return tb, players, data
}

func randomCall(rnd *rand.Rand, d engine.Decision) engine.Move {
	if d.Turn.Options[0].Kind == "pass" && rnd.IntN(2) == 0 {
		return engine.Move{Kind: "pass"}
	}
	o := d.Turn.Options[rnd.IntN(len(d.Turn.Options))]
	return engine.Move{Kind: o.Kind, Value: o.Value}
}

// TestAWholeGameRunsAtTheTable plays Chicago at the engine's table, with
// its default hand limit, until the game ends on its own. It ends after
// four scored deals, before the limit, with the right winners. Every card
// played from a dummy was the declarer's decision, no dummy was ever asked
// to play, and every hand's dummy was hidden until its opening lead.
func TestAWholeGameRunsAtTheTable(t *testing.T) {
	settings := engine.Settings{HandLimit: engine.DefaultHandLimit(Rules{})}
	tb, players, data := standInTable(t, "b1", 5, settings, randomCall)
	tb.Play(context.Background())
	checkedLeads := 0
	enginetest.Drive(t, tb, players, func(engine.Step) bool {
		rec := data.Current(t, "b1")
		if rec == nil {
			return false
		}
		hd, err := engine.Rebuild(Rules{}, rec, nil)
		if err != nil {
			t.Fatal(err)
		}
		h := hd.(*hand)
		if h.phase != playing || h.exposed {
			return false
		}
		// The auction is over and the opening lead not yet made: no seat
		// sees the dummy.
		checkedLeads++
		d := h.dummy()
		for _, v := range four {
			if v == h.seat(d) {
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
	if tb.Status() != engine.Finished || tb.Finished() >= DefaultHandLimit {
		t.Fatalf("the game is %s after %d deals", tb.Status(), tb.Finished())
	}
	dummyPlays, scored := 0, 0
	for _, rec := range enginetest.History(t, tb) {
		var declarer, dummy engine.SeatID
		for _, e := range rec.Entries {
			if e.Kind == "contract" {
				var c struct{ Declarer, Dummy engine.SeatID }
				json.Unmarshal(e.Detail, &c)
				declarer, dummy = c.Declarer, c.Dummy
			}
		}
		if declarer == engine.NoSeat {
			continue
		}
		scored++
		for _, m := range rec.Moves {
			if m.Hand == dummy && m.Move.Kind == "play" {
				dummyPlays++
				if m.Seat != declarer {
					t.Fatalf("seat %d played the dummy's card", m.Seat)
				}
			}
			if m.Seat == dummy && m.Move.Kind == "play" {
				t.Fatalf("the dummy, seat %d, decided a play", dummy)
			}
		}
		for _, d := range players.Seat(dummy).Seen {
			if d.Hand == rec.Number && d.Turn.Options[0].Kind == "play" {
				t.Fatal("the dummy was asked to play")
			}
		}
	}
	if scored != Deals || dummyPlays != 13*Deals || checkedLeads == 0 {
		t.Fatalf("%d scored deals, %d dummy plays, %d opening leads checked", scored, dummyPlays, checkedLeads)
	}
	var view struct {
		Standings []engine.Standing `json:"standings"`
		Winners   []engine.SeatID   `json:"winners"`
	}
	json.Unmarshal(tb.View(engine.Viewer{Watcher: true}), &view)
	score := map[engine.SeatID]int{}
	for _, s := range view.Standings {
		score[s.Seat] = s.Score
	}
	if score[1] != score[3] || score[2] != score[4] {
		t.Fatalf("partners have different totals: %+v", view.Standings)
	}
	var want []engine.SeatID
	for _, s := range four {
		if score[s] == max(score[1], score[2]) {
			want = append(want, s)
		}
	}
	if fmt.Sprint(view.Winners) != fmt.Sprint(want) {
		t.Fatalf("winners %v, want %v from %+v", view.Winners, want, view.Standings)
	}
	t.Logf("a game of %d deals ended %d to %d", tb.Finished(), score[1], score[2])
}

// TestATableWhoseModelsAlwaysPassEndsAtItsLimit plays a table where every
// seat always passes. Every deal is passed out, each counts toward the
// default limit of 20, and the table ends there with level scores, which
// share the win.
func TestATableWhoseModelsAlwaysPassEndsAtItsLimit(t *testing.T) {
	settings := engine.Settings{HandLimit: engine.DefaultHandLimit(Rules{})}
	tb, players, _ := standInTable(t, "p", 6, settings, func(rnd *rand.Rand, d engine.Decision) engine.Move {
		return engine.Move{Kind: "pass"}
	})
	tb.Play(context.Background())
	enginetest.Drive(t, tb, players, nil, nil)
	if tb.Status() != engine.Finished || tb.Finished() != DefaultHandLimit {
		t.Fatalf("the game is %s after %d deals", tb.Status(), tb.Finished())
	}
	var view struct {
		Winners []engine.SeatID `json:"winners"`
	}
	json.Unmarshal(tb.View(engine.Viewer{Watcher: true}), &view)
	if fmt.Sprint(view.Winners) != "[1 2 3 4]" {
		t.Fatalf("winners %v", view.Winners)
	}
}

func TestBridgesDefaultHandLimitIsTwentyDeals(t *testing.T) {
	if got := engine.DefaultHandLimit(Rules{}); got != 20 {
		t.Fatalf("Bridge's default hand limit is %d", got)
	}
}

// TestEveryKindOfCallIsStoredAndReplayedAsMade makes bids, a double and a
// redouble at a table, and checks that each is stored as made and that the
// table replays the same after it is opened again.
func TestEveryKindOfCallIsStoredAndReplayedAsMade(t *testing.T) {
	script := []engine.Move{{Kind: "bid", Value: "1NT"}, {Kind: "double"}, {Kind: "redouble"}, {Kind: "bid", Value: "2S"},
		{Kind: "pass"}, {Kind: "bid", Value: "7NT"}, {Kind: "double"}, {Kind: "redouble"}, {Kind: "pass"}, {Kind: "pass"}, {Kind: "pass"}}
	next := 0
	tb, players, data := standInTable(t, "c", 7, engine.Settings{}, func(rnd *rand.Rand, d engine.Decision) engine.Move {
		if d.Turn.Options[0].Kind == "pass" && next < len(script) {
			next++
			return script[next-1]
		}
		o := d.Turn.Options[0]
		return engine.Move{Kind: o.Kind, Value: o.Value}
	})
	tb.Play(context.Background())
	enginetest.Deal(t, tb, players)
	for i := 0; i < len(script)+5; i++ {
		if _, err := tb.Advance(context.Background(), players); err != nil {
			t.Fatal(err)
		}
	}
	rec := data.Current(t, "c")
	for i, m := range script {
		if rec.Moves[i].Move != m {
			t.Fatalf("call %d is stored as %+v, want %+v", i+1, rec.Moves[i].Move, m)
		}
	}
	re, err := engine.OpenTable(context.Background(), data, "c", Rules{}, enginetest.SeedSource(9))
	if err != nil {
		t.Fatal(err)
	}
	w := engine.Viewer{Watcher: true}
	if string(tb.View(w)) != string(re.View(w)) {
		t.Fatal("the calls replay differently")
	}
	if !strings.Contains(string(re.View(w)), `"contract":"7NTXX"`) {
		t.Fatalf("the replayed contract is wrong: %s", re.View(w))
	}
}

// TestAReplacementTakesTheVacantPositionAndItsPartnership has the player at
// each position leave after a deal and a new one join. The newcomer takes
// that position and its side's totals, the deal and vulnerability go on by
// the deal number, and the player who left stays in the standings.
func TestAReplacementTakesTheVacantPositionAndItsPartnership(t *testing.T) {
	for p := 0; p < 4; p++ {
		rnd := rand.New(rand.NewPCG(uint64(p), 11))
		var res engine.Result
		for {
			res = checkedPlay(t, nil, randomSeed(rnd), randomPlay(rnd))
			var s summary
			json.Unmarshal(res.Summary, &s)
			if !s.PassedOut {
				break
			}
		}
		var before game
		json.Unmarshal(res.Game, &before)
		gone := before.Seats[p]
		seats := append(slices.DeleteFunc(slices.Clone(four), func(s engine.SeatID) bool { return s == gone }), 9)
		h, _, err := (Rules{}).Deal(res.Game, seats, engine.Seed{2})
		if err != nil {
			t.Fatal(err)
		}
		hd := h.(*hand)
		want := before.Seats
		want[p] = 9
		if hd.game.Seats != want || hd.game.Totals != before.Totals || hd.dealer != 1 || hd.vul != Vulnerable(1) {
			t.Fatalf("position %d: seats %v, totals %v, dealer %d", p, hd.game.Seats, hd.game.Totals, hd.dealer)
		}
		pairs := (Rules{}).PartnershipsOf(res.Game, seats)
		if mine := pairs[p%2]; !slices.Contains(mine, 9) || !slices.Contains(mine, before.Seats[(p+2)%4]) {
			t.Fatalf("position %d: the newcomer is partnered as %v", p, pairs)
		}
		for len(h.Turns()) > 0 {
			h.Apply(h.Turns()[0], h.Fallback(h.Turns()[0]))
		}
		end, _ := h.Result()
		i := slices.IndexFunc(end.Standings, func(s engine.Standing) bool { return s.Seat == gone })
		if i < 0 || end.Standings[i].Dealt || end.Standings[i].Score != before.Totals[p%2] {
			t.Fatalf("position %d: the player who left stands as %+v", p, end.Standings)
		}
	}
}

func TestACorruptSavedGameIsRefusedBeforeAnythingIsDone(t *testing.T) {
	seats := [4]engine.SeatID{1, 2, 3, 4}
	for name, g := range map[string]game{
		"the most hands":              {Seats: seats, Deal: 1, Hands: MaxHands},
		"a deal past the fourth":      {Seats: seats, Deal: 5, Hands: 5},
		"a negative deal":             {Seats: seats, Deal: -1},
		"fewer hands than deals":      {Seats: seats, Deal: 3, Hands: 2},
		"a huge total":                {Seats: seats, Deal: 1, Hands: 1, Totals: [2]int{math.MaxInt, 0}},
		"a negative total":            {Seats: seats, Deal: 1, Hands: 1, Totals: [2]int{0, -10}},
		"more than one deal makes":    {Seats: seats, Deal: 1, Hands: 1, Totals: [2]int{MaxDealPoints + 1, 0}},
		"a part score of a game":      {Seats: seats, Deal: 1, Hands: 1, Totals: [2]int{100, 0}, Below: [2]int{100, 0}},
		"a part score over the total": {Seats: seats, Deal: 1, Hands: 1, Totals: [2]int{20, 0}, Below: [2]int{40, 0}},
		"a seat twice":                {Seats: [4]engine.SeatID{1, 2, 2, 4}, Deal: 1, Hands: 1},
		"a seat out of range":         {Seats: [4]engine.SeatID{1, 2, 3, 99}, Deal: 1, Hands: 1},
		"a bad seat that left":        {Seats: seats, Deal: 1, Hands: 1, Left: []engine.Standing{{Seat: 0}}},
	} {
		if _, _, err := (Rules{}).Deal(gameAt(t, g), four, engine.Seed{}); err == nil || errors.Is(err, engine.ErrGameOver) {
			t.Fatalf("%s: dealt from, or ended, with %v", name, err)
		}
	}
}

// TestTheWorstDealsAGameAllowsCanBeDealtAgain plays four deals in a row of
// seven no trumps redoubled, played with the fallback, saves each result as
// the table does, and deals the next from it. The game's own state must
// always be accepted.
func TestTheWorstDealsAGameAllowsCanBeDealtAgain(t *testing.T) {
	var g json.RawMessage
	for n := 0; n < Deals; n++ {
		h, _, err := (Rules{}).Deal(g, four, engine.Seed{byte(n)})
		if err != nil {
			t.Fatalf("deal %d: the game's own state was refused: %v", n+1, err)
		}
		calls(t, h.(*hand), "7NT", "double", "redouble", "pass", "pass", "pass")
		for len(h.Turns()) > 0 {
			h.Apply(h.Turns()[0], h.Fallback(h.Turns()[0]))
		}
		res, _ := h.Result()
		raw, _ := json.Marshal(map[string]json.RawMessage{"game": res.Game})
		var saved struct{ Game json.RawMessage }
		json.Unmarshal(raw, &saved)
		g = saved.Game
	}
	var end game
	json.Unmarshal(g, &end)
	if end.Deal != Deals {
		t.Fatalf("the game is at deal %d", end.Deal)
	}
	extreme := gameAt(t, game{Seats: [4]engine.SeatID{1, 2, 3, 4}, Deal: 3, Hands: MaxHands - 1, Totals: [2]int{3 * MaxDealPoints, 3 * MaxDealPoints}, Below: [2]int{99, 99}})
	h, _, err := (Rules{}).Deal(extreme, four, engine.Seed{})
	if err != nil {
		t.Fatalf("the largest state a game allows was refused: %v", err)
	}
	calls(t, h.(*hand), "7NT", "double", "redouble", "pass", "pass", "pass")
	for len(h.Turns()) > 0 {
		h.Apply(h.Turns()[0], h.Fallback(h.Turns()[0]))
	}
	if _, ok := h.Result(); !ok {
		t.Fatal("the largest state did not finish its deal")
	}
}
