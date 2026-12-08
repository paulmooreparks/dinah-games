package spades

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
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

func deal(t *testing.T, game json.RawMessage) *hand {
	t.Helper()
	var seed engine.Seed
	h, _, err := Rules{}.Deal(game, four, seed)
	if err != nil {
		t.Fatal(err)
	}
	return h.(*hand)
}

// playing sets a hand up for play with the given cards in each position
// and the given position to lead.
func setUpPlay(t *testing.T, hands [4]string, leader int, broken bool) *hand {
	t.Helper()
	h := deal(t, nil)
	for p := range hands {
		h.hands[p] = mustCards(t, hands[p])
	}
	h.phase, h.turn, h.broken = playing, leader, broken
	h.bids = [4]int{1, 1, 1, 1}
	return h
}

func optionValues(turn engine.Turn) []string {
	var out []string
	for _, o := range turn.Options {
		out = append(out, o.Value)
	}
	slices.Sort(out)
	return out
}

func playCard(t *testing.T, h *hand, card string) {
	t.Helper()
	turn := h.Turns()[0]
	if _, err := h.Apply(turn, engine.Move{Kind: "play", Value: card}); err != nil {
		t.Fatalf("%s refused: %v", card, err)
	}
}

func TestPartnersSitOppositeAndFourAreNeeded(t *testing.T) {
	if got := fmt.Sprint(Rules{}.Partnerships([]engine.SeatID{7, 2, 9, 4})); got != "[[2 7] [4 9]]" {
		t.Fatalf("partnerships %s", got)
	}
	var seed engine.Seed
	if _, _, err := (Rules{}).Deal(nil, []engine.SeatID{1, 2, 3}, seed); !errors.Is(err, engine.ErrNeedPlayers) {
		t.Fatalf("three players gave %v", err)
	}
	won, _ := json.Marshal(game{Winner: 1})
	if _, _, err := (Rules{}).Deal(won, four, seed); !errors.Is(err, engine.ErrGameOver) {
		t.Fatalf("a won game dealt again: %v", err)
	}
}

func TestEachPlayerGetsThirteenCardsAndTheDealMovesClockwise(t *testing.T) {
	h := deal(t, nil)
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
	if h.Turns()[0].Seat != h.seat((h.dealer+1)%4) {
		t.Fatal("the bidding does not start on the dealer's left")
	}
	g, _ := json.Marshal(game{Dealer: 2, Hands: 1})
	if next := deal(t, g); next.dealer != 3 {
		t.Fatalf("after dealer position 2 the deal went to %d", next.dealer)
	}
}

func TestABidIsNilOrOneToThirteen(t *testing.T) {
	h := deal(t, nil)
	turn := h.Turns()[0]
	want := []engine.Option{{Kind: "nil"}, {Kind: "bid", Min: 1, Max: 13}}
	if !slices.Equal(turn.Options, want) {
		t.Fatalf("bid options %+v", turn.Options)
	}
	for _, bad := range []engine.Move{{Kind: "bid", Amount: 0}, {Kind: "bid", Amount: 14}, {Kind: "pass"}} {
		if err := turn.Allows(bad); err == nil {
			t.Fatalf("%+v allowed", bad)
		}
	}
	order := []engine.SeatID{}
	for i := 0; i < 4; i++ {
		turn := h.Turns()[0]
		order = append(order, turn.Seat)
		m := engine.Move{Kind: "bid", Amount: 3}
		if i == 1 {
			m = engine.Move{Kind: "nil"}
		}
		if _, err := h.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
	}
	left := (h.dealer + 1) % 4
	for i, s := range order {
		if s != h.seat((left+i)%4) {
			t.Fatalf("bidding order %v from dealer position %d", order, h.dealer)
		}
	}
	if h.phase != playing || h.Turns()[0].Seat != h.seat(left) {
		t.Fatal("the player on the dealer's left does not lead after the bidding")
	}
	if h.bids[(left+1)%4] != nilBid {
		t.Fatal("the nil was not kept")
	}
}

func TestAPlayerMustFollowSuitAndMayPlayAnythingWhenVoid(t *testing.T) {
	h := setUpPlay(t, [4]string{"Ah 2c", "Kh 3h 5s", "2d 4s", "9c Qs"}, 0, false)
	playCard(t, h, "Ah")
	if got := optionValues(h.Turns()[0]); fmt.Sprint(got) != "[3h Kh]" {
		t.Fatalf("a player holding hearts may play %v", got)
	}
	if err := h.Turns()[0].Allows(engine.Move{Kind: "play", Value: "5s"}); err == nil {
		t.Fatal("a spade was allowed by a player who can follow suit")
	}
	playCard(t, h, "3h")
	if got := optionValues(h.Turns()[0]); fmt.Sprint(got) != "[2d 4s]" {
		t.Fatalf("a void player may play %v", got)
	}
}

func TestSpadesMayNotBeLedUntilBroken(t *testing.T) {
	h := setUpPlay(t, [4]string{"As 2c 3c", "Kh 4c 5s", "2h 3s 4h", "9h 8h 7h"}, 0, false)
	if got := optionValues(h.Turns()[0]); fmt.Sprint(got) != "[2c 3c]" {
		t.Fatalf("before spades are broken the leader may play %v", got)
	}
	playCard(t, h, "2c")
	playCard(t, h, "4c")
	// Position 2 has no clubs and breaks spades on the club lead.
	playCard(t, h, "3s")
	if !h.broken {
		t.Fatal("a spade played on a club lead did not break spades")
	}
	playCard(t, h, "9h")
	if h.Turns()[0].Seat != h.seat(2) {
		t.Fatal("the spade did not win the trick")
	}
	if got := optionValues(h.Turns()[0]); !slices.Contains(got, "2h") || len(got) != 2 {
		t.Fatalf("after the break the leader may play %v", got)
	}
	// A leader with nothing but spades may lead one before they are broken.
	only := setUpPlay(t, [4]string{"As Ks", "2c 3c", "4c 5c", "6c 7c"}, 0, false)
	if got := optionValues(only.Turns()[0]); fmt.Sprint(got) != "[As Ks]" {
		t.Fatalf("a leader with only spades may play %v", got)
	}
}

func TestAVoidPlayerMayTrumpTheFirstTrick(t *testing.T) {
	h := deal(t, nil)
	for i := 0; i < 4; i++ {
		h.Apply(h.Turns()[0], engine.Move{Kind: "bid", Amount: 3})
	}
	leader := h.turn
	h.hands[leader] = mustCards(t, "2c 3d")
	h.hands[(leader+1)%4] = mustCards(t, "As 4d")
	playCard(t, h, "2c")
	if got := optionValues(h.Turns()[0]); fmt.Sprint(got) != "[4d As]" {
		t.Fatalf("a void player on the first trick may play %v", got)
	}
}

func TestTheHighestSpadeOrElseTheHighestOfTheSuitLedWins(t *testing.T) {
	for trick, want := range map[string]int{
		"2c Ac Kc 3c": 1,
		"2c Ah Kc 3d": 2,
		"2c 3s Ac 2s": 1,
		"Kh 2s Ah 4s": 3,
		"5s 2s 9s 3d": 2,
	} {
		if got := Winner(mustCards(t, trick)); got != want {
			t.Fatalf("%s won by card %d, want %d", trick, got, want)
		}
	}
}

func TestScoring(t *testing.T) {
	sc := Standard
	cases := []struct {
		name         string
		bids, tricks [2]int
		bagsBefore   int
		points, bags int
		made         bool
	}{
		{"a contract made exactly scores 10 a trick", [2]int{4, 3}, [2]int{5, 2}, 0, 70, 0, true},
		{"each overtrick is a point and a bag", [2]int{4, 3}, [2]int{6, 3}, 2, 72, 4, true},
		{"a contract missed loses 10 a trick bid", [2]int{4, 3}, [2]int{3, 3}, 5, -70, 5, false},
		{"a nil made wins 100 beside the partner's score", [2]int{nilBid, 4}, [2]int{0, 5}, 0, 100 + 41, 1, true},
		{"a nil missed loses 100, and its tricks are only bags", [2]int{nilBid, 4}, [2]int{2, 3}, 0, -100 + 2 - 40, 2, false},
		{"a nil missed does not help the partner make", [2]int{nilBid, 2}, [2]int{3, 2}, 0, -100 + 3 + 20, 3, true},
		{"two nils made", [2]int{nilBid, nilBid}, [2]int{0, 0}, 0, 200, 0, true},
		{"the tenth bag costs 100 and the rest carry", [2]int{3, 3}, [2]int{5, 4}, 8, 60 + 3 - 100, 1, true},
		{"a missed nil's bags count toward the penalty", [2]int{nilBid, 1}, [2]int{4, 1}, 7, -100 + 4 + 10 - 100, 1, true},
	}
	for _, c := range cases {
		r, bags := Score(sc, c.bids, c.tricks, c.bagsBefore)
		if r.Points != c.points || bags != c.bags || r.Made != c.made {
			t.Fatalf("%s: %+v with %d bags, want %d points, %d bags, made %v", c.name, r, bags, c.points, c.bags, c.made)
		}
	}
}

func TestTheGameEnds(t *testing.T) {
	limited := Standard
	limited.HasLossLimit, limited.LossLimit = true, -200
	for _, c := range []struct {
		name   string
		sc     Scoring
		scores [2]int
		want   int
	}{
		{"play goes on below 500", Standard, [2]int{499, 300}, -1},
		{"a side reaching 500 wins", Standard, [2]int{510, 300}, 0},
		{"both past 500, the higher wins", Standard, [2]int{520, 560}, 1},
		{"both past 500 and level, another hand is dealt", Standard, [2]int{520, 520}, -1},
		{"no score loses by default", Standard, [2]int{-900, 100}, -1},
		{"with a loss limit, a side at it loses", limited, [2]int{-200, 100}, 1},
		{"with a loss limit, a side reaching 500 still wins", limited, [2]int{510, -300}, 0},
	} {
		if got := Ended(c.sc, c.scores); got != c.want {
			t.Fatalf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

// legalUnderTheRules says independently of hand.legal whether a card may
// be played: the suit led if the player has it, and on a lead, no spade
// until spades are broken unless the player holds only spades.
func legalUnderTheRules(held []cards.Card, trick []cards.Card, broken bool, c cards.Card) bool {
	if !slices.Contains(held, c) {
		return false
	}
	if len(trick) == 0 {
		if c.Suit != 's' || broken {
			return true
		}
		return !slices.ContainsFunc(held, func(x cards.Card) bool { return x.Suit != 's' })
	}
	led := trick[0].Suit
	return c.Suit == led || !slices.ContainsFunc(held, func(x cards.Card) bool { return x.Suit == led })
}

// playHand plays one hand from a game state to its end, choosing each move
// with choose, and checks after every trick and at the end that the play
// kept the rules: only legal cards, spades broken only by a legal spade,
// the right winner leading, 13 tricks, and the score and bags exactly as
// Score computes them. It returns the hand's result.
func playHand(t *testing.T, rules Rules, g json.RawMessage, seed engine.Seed, choose func(h *hand, turn engine.Turn) engine.Move) engine.Result {
	t.Helper()
	eh, _, err := rules.Deal(g, four, seed)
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
	var trick []cards.Card
	var trickBy []int
	broken := false
	won := [4]int{}
	played := map[cards.Card]bool{}
	for len(h.Turns()) > 0 {
		turn := h.Turns()[0]
		m := choose(h, turn)
		if m.Kind == "play" {
			p := h.pos(turn.Seat)
			c, _ := cards.ParseCard(m.Value)
			if !legalUnderTheRules(held[p], trick, broken, c) || played[c] {
				t.Fatalf("%s was offered to position %d against the rules", c, p)
			}
			if c.Suit == 's' && len(trick) == 0 && !broken && slices.ContainsFunc(held[p], func(x cards.Card) bool { return x.Suit != 's' }) {
				t.Fatalf("a spade was led before spades were broken")
			}
			played[c] = true
			held[p] = slices.DeleteFunc(held[p], func(x cards.Card) bool { return x == c })
			if c.Suit == 's' {
				broken = true
			}
			trick, trickBy = append(trick, c), append(trickBy, p)
		}
		if _, err := h.Apply(turn, m); err != nil {
			t.Fatal(err)
		}
		if h.broken != broken {
			t.Fatalf("spades broken is %v, and the play says %v", h.broken, broken)
		}
		if len(trick) == 4 {
			w := trickBy[Winner(trick)]
			won[w]++
			if len(h.Turns()) > 0 && h.Turns()[0].Seat != h.seat(w) {
				t.Fatal("the trick's winner does not lead")
			}
			trick, trickBy = nil, nil
		}
	}
	if len(played) != 52 || won != h.won || won[0]+won[1]+won[2]+won[3] != 13 {
		t.Fatalf("%d cards played, tricks %v against %v", len(played), won, h.won)
	}
	res, _ := h.Result()
	sc := rules.scoring()
	for side := 0; side < 2; side++ {
		r, bags := Score(sc, [2]int{h.bids[side], h.bids[side+2]}, [2]int{won[side], won[side+2]}, before.Bags[side])
		if h.game.Scores[side] != before.Scores[side]+r.Points || h.game.Bags[side] != bags {
			t.Fatalf("side %d scored %d with %d bags, want %d with %d", side, h.game.Scores[side]-before.Scores[side], h.game.Bags[side], r.Points, bags)
		}
	}
	if res.Over != (Ended(sc, h.game.Scores) >= 0) {
		t.Fatalf("over %v at %v", res.Over, h.game.Scores)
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

// TestRandomLegalPlayKeepsTheRules plays 500 hands with every move drawn at
// random from the options, bids and nils included, carrying the scores
// from hand to hand, and checks every trick and every hand. It does not
// play games to their end, since random bids are not how anyone plays.
func TestRandomLegalPlayKeepsTheRules(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	var g json.RawMessage
	for n := 0; n < 500; n++ {
		res := playHand(t, Rules{}, g, randomSeed(rnd), func(h *hand, turn engine.Turn) engine.Move {
			o := turn.Options[rnd.IntN(len(turn.Options))]
			m := engine.Move{Kind: o.Kind, Value: o.Value}
			if o.Ranged() {
				m.Amount = o.Min + rnd.IntN(o.Max-o.Min+1)
			}
			return m
		})
		g = res.Game
		if res.Over {
			g = nil // a new game
		}
	}
}

// sureTricks is a simple bidder's count of the tricks a hand will take:
// its aces and kings, its queen of spades, and one for each spade past
// three. It never bids nil, which a simple player cannot defend; the
// random play and the scoring tests cover nils.
func sureTricks(held []cards.Card) engine.Move {
	n, spades := 0, 0
	for _, c := range held {
		if c.Suit == 's' {
			spades++
			if c.Rank == 12 {
				n++
			}
		}
		if c.Rank >= 13 {
			n++
		}
	}
	n += max(0, spades-3)
	return engine.Move{Kind: "bid", Amount: min(13, max(1, n))}
}

// simplePlay is a simple player: a nil bidder plays its lowest card, and
// anyone else its highest until its side has made its contract, then its
// lowest. Spades count as the highest cards.
func simplePlay(h *hand, turn engine.Turn) engine.Move {
	p := h.turn
	value := func(o engine.Option) int {
		c, _ := cards.ParseCard(o.Value)
		if c.Suit == 's' {
			return c.Rank + 20
		}
		return c.Rank
	}
	side := p % 2
	contract, tricks := 0, 0
	for q := side; q < 4; q += 2 {
		if h.bids[q] > 0 {
			contract += h.bids[q]
			tricks += h.won[q]
		}
	}
	high := h.bids[p] != nilBid && tricks < contract
	best := turn.Options[0]
	for _, o := range turn.Options[1:] {
		if (high && value(o) > value(best)) || (!high && value(o) < value(best)) {
			best = o
		}
	}
	return engine.Move{Kind: "play", Value: best.Value}
}

// TestWholeGamesEnd plays whole games with the simple bidder and player,
// under the standard scoring and with a loss limit of -200.
// Every game must end within 200 hands, and between them both ways a game
// ends must happen: a side reaching 500, and, with the limit, a side
// falling to it.
func TestWholeGamesEnd(t *testing.T) {
	const bound = 200
	limited := Standard
	limited.HasLossLimit, limited.LossLimit = true, -200
	rnd := rand.New(rand.NewPCG(8, 1))
	reached, fell := 0, 0
	for _, rules := range []Rules{{}, {Scoring: limited}} {
		longest := 0
		for games := 0; games < 20; games++ {
			var g json.RawMessage
			for n := 0; ; n++ {
				if n == bound {
					t.Fatalf("a game did not end in %d hands", bound)
				}
				res := playHand(t, rules, g, randomSeed(rnd), func(h *hand, turn engine.Turn) engine.Move {
					if h.phase == bidding {
						return sureTricks(h.hands[h.turn])
					}
					return simplePlay(h, turn)
				})
				if res.Over {
					longest = max(longest, n+1)
					var end game
					json.Unmarshal(res.Game, &end)
					if max(end.Scores[0], end.Scores[1]) >= Standard.Target {
						reached++
					} else {
						fell++
					}
					break
				}
				g = res.Game
			}
		}
		t.Logf("with a loss limit %v, the longest of 20 games took %d hands", rules.scoring().HasLossLimit, longest)
	}
	t.Logf("%d games won by reaching 500, %d lost by falling to -200", reached, fell)
	if reached == 0 || fell == 0 {
		t.Fatalf("both ways a game ends did not happen: %d reached 500, %d fell to -200", reached, fell)
	}
}

func TestNoSeatSeesAnotherHandItsPartnersIncluded(t *testing.T) {
	h := deal(t, nil)
	for p := 0; p < 4; p++ {
		view := string(h.View(engine.Viewer{Seat: h.seat(p)}))
		for q := 0; q < 4; q++ {
			for _, c := range h.hands[q] {
				shown := strings.Contains(view, `"`+c.String()+`"`)
				if shown != (p == q) {
					t.Fatalf("position %d's view shows %s of position %d: %v", p, c, q, shown)
				}
			}
		}
	}
	watch := string(h.View(engine.Viewer{Watcher: true}))
	for q := 0; q < 4; q++ {
		for _, c := range h.hands[q] {
			if !strings.Contains(watch, `"`+c.String()+`"`) {
				t.Fatalf("the watcher cannot see %s", c)
			}
		}
	}
	_, events, _ := (Rules{}).Deal(nil, four, engine.Seed{})
	for _, e := range events {
		if e.Kind == "hand" && len(e.Audience.Seats) != 1 {
			t.Fatalf("a dealt hand reaches %v", e.Audience)
		}
	}
}

func TestTheScoresAndBagsSurviveSavingBetweenHands(t *testing.T) {
	g, _ := json.Marshal(game{Scores: [2]int{230, -40}, Bags: [2]int{7, 2}, Dealer: 1, Hands: 6})
	var saved struct {
		Game json.RawMessage `json:"game"`
	}
	raw, _ := json.Marshal(map[string]json.RawMessage{"game": g})
	json.Unmarshal(raw, &saved)
	var seed engine.Seed
	seed[0] = 9
	a, _, _ := (Rules{}).Deal(g, four, seed)
	b, _, _ := (Rules{}).Deal(saved.Game, four, seed)
	w := engine.Viewer{Watcher: true}
	if !bytes.Equal(a.View(w), b.View(w)) {
		t.Fatal("the reloaded game dealt a different hand")
	}
	if !strings.Contains(string(a.View(w)), `"scores":[230,-40]`) {
		t.Fatalf("the scores were not carried: %s", a.View(w))
	}
}

// TestAWholeGameRunsAtTheTable plays Spades at the engine's table with
// stand-in model seats until a side wins.
func TestAWholeGameRunsAtTheTable(t *testing.T) {
	// A shorter game, through the scoring setting, with bids of three.
	short := Standard
	short.Target = 150
	rules := Rules{Scoring: short}
	data := enginetest.NewMemData()
	tb, err := engine.NewTable(context.Background(), data, "s1", rules, engine.Settings{}, enginetest.SeedSource(5))
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < 4; i++ {
		id, _ := tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("S%d", i+1)})
		in := players.Add(id, uint64(i+40), false)
		rnd := rand.New(rand.NewPCG(uint64(i), 9))
		in.Script = func(_ context.Context, d engine.Decision, _ int) (engine.Answer, error) {
			if d.Turn.Options[0].Kind == "nil" {
				return engine.Answer{Move: engine.Move{Kind: "bid", Amount: 3}}, nil
			}
			o := d.Turn.Options[rnd.IntN(len(d.Turn.Options))]
			return engine.Answer{Move: engine.Move{Kind: o.Kind, Value: o.Value}}, nil
		}
	}
	if got := fmt.Sprint(tb.Partnerships()); got != "[[1 3] [2 4]]" {
		t.Fatalf("partnerships %s", got)
	}
	tb.Play(context.Background())
	enginetest.Drive(t, tb, players, nil, nil)
	if tb.Status() != engine.Finished {
		t.Fatalf("the game is %s after %d hands", tb.Status(), tb.Finished())
	}
	score := map[engine.SeatID]int{}
	for _, s := range tb.Standings() {
		score[s.Seat] = s.Score
	}
	if score[1] != score[3] || score[2] != score[4] {
		t.Fatalf("partners have different scores: %+v", tb.Standings())
	}
	st := tb.Standings()
	if max(score[1], score[2]) < short.Target {
		t.Fatalf("the game ended with no side at %d: %+v", short.Target, st)
	}
	t.Logf("a game of %d hands ended %d to %d", tb.Finished(), st[0].Score, st[1].Score)
}

func TestACorruptSavedGameIsRefused(t *testing.T) {
	var seed engine.Seed
	for _, g := range []game{{Dealer: 4}, {Dealer: -1}, {Bags: [2]int{10, 0}}, {Bags: [2]int{0, -1}}, {Hands: -1}} {
		raw, _ := json.Marshal(g)
		if _, _, err := (Rules{}).Deal(raw, four, seed); err == nil {
			t.Fatalf("%+v was dealt from", g)
		}
	}
}

// TestEveryBidIsStoredAndReplayedAsMade bids each of nil and 1 to 13 at a
// table and checks that each is stored as made and replays the same after
// the table is opened again.
func TestEveryBidIsStoredAndReplayedAsMade(t *testing.T) {
	bids := []engine.Move{{Kind: "nil"}}
	for n := 1; n <= 13; n++ {
		bids = append(bids, engine.Move{Kind: "bid", Amount: n})
	}
	// A person seat is one per table, so the bids are made through model
	// seats whose answers are scripted.
	for start := 0; start < len(bids); start += 4 {
		data := enginetest.NewMemData()
		tb, err := engine.NewTable(context.Background(), data, "b", Rules{}, engine.Settings{}, enginetest.SeedSource(uint64(start+1)))
		if err != nil {
			t.Fatal(err)
		}
		players := enginetest.NewStandIns()
		next := start
		for i := 0; i < 4; i++ {
			id, _ := tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("S%d", i+1)})
			in := players.Add(id, uint64(i), false)
			in.Script = func(_ context.Context, d engine.Decision, _ int) (engine.Answer, error) {
				m := bids[next%len(bids)]
				next++
				return engine.Answer{Move: m}, nil
			}
		}
		tb.Play(context.Background())
		enginetest.Deal(t, tb, players)
		for i := 0; i < 4; i++ {
			if _, err := tb.Advance(context.Background(), players); err != nil {
				t.Fatal(err)
			}
		}
		rec := data.Current(t, "b")
		for i, m := range rec.Moves {
			if want := bids[(start+i)%len(bids)]; m.Move != want {
				t.Fatalf("bid %d is stored as %+v, want %+v", start+i, m.Move, want)
			}
		}
		re, err := engine.OpenTable(context.Background(), data, "b", Rules{}, enginetest.SeedSource(9))
		if err != nil {
			t.Fatal(err)
		}
		w := engine.Viewer{Watcher: true}
		if !bytes.Equal(tb.View(w), re.View(w)) {
			t.Fatal("the bids replay differently")
		}
	}
}

func TestSpadesEndsAtADefaultHandLimit(t *testing.T) {
	if got := engine.DefaultHandLimit(Rules{}); got != 100 {
		t.Fatalf("Spades's default hand limit is %d", got)
	}
}

// TestAGameNobodyCanWinEndsAtItsHandLimit plays Spades under the standard
// scoring, with no score that loses, where every seat bids 13 and so every
// side misses every contract. Nobody can reach 500, and the table still
// ends the game at its default hand limit, with the higher score winning.
func TestAGameNobodyCanWinEndsAtItsHandLimit(t *testing.T) {
	rules := Rules{}
	data := enginetest.NewMemData()
	tb, err := engine.CreateTable(context.Background(), data, "u", rules, engine.Settings{HandLimit: engine.DefaultHandLimit(rules)},
		enginetest.SeedSource(4), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	players := enginetest.NewStandIns()
	for i := 0; i < 4; i++ {
		id, _ := tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Name: fmt.Sprintf("S%d", i+1)})
		in := players.Add(id, uint64(i), false)
		rnd := rand.New(rand.NewPCG(uint64(i), 2))
		in.Script = func(_ context.Context, d engine.Decision, _ int) (engine.Answer, error) {
			if d.Turn.Options[0].Kind == "nil" {
				return engine.Answer{Move: engine.Move{Kind: "bid", Amount: 13}}, nil
			}
			o := d.Turn.Options[rnd.IntN(len(d.Turn.Options))]
			return engine.Answer{Move: engine.Move{Kind: o.Kind, Value: o.Value}}, nil
		}
	}
	tb.Play(context.Background())
	enginetest.Drive(t, tb, players, nil, nil)
	if tb.Status() != engine.Finished || tb.Finished() != 100 {
		t.Fatalf("the game is %s after %d hands", tb.Status(), tb.Finished())
	}
	var view struct {
		Standings []engine.Standing `json:"standings"`
		Winners   []engine.SeatID   `json:"winners"`
	}
	json.Unmarshal(tb.View(engine.Viewer{Watcher: true}), &view)
	st := view.Standings
	if st[0].Score >= Standard.Target || st[0].Score < st[3].Score {
		t.Fatalf("standings %+v", st)
	}
	best := st[0].Score
	var want []engine.SeatID
	for _, s := range st {
		if s.Score == best {
			want = append(want, s.Seat)
		}
	}
	if fmt.Sprint(view.Winners) != fmt.Sprint(want) {
		t.Fatalf("winners %v, want %v from %+v", view.Winners, want, st)
	}
}

// playOut plays a hand to its end with the fallback moves and returns its
// result.
func playOut(t *testing.T, rules Rules, g json.RawMessage, seats []engine.SeatID, seed engine.Seed) engine.Result {
	t.Helper()
	h, _, err := rules.Deal(g, seats, seed)
	if err != nil {
		t.Fatal(err)
	}
	for len(h.Turns()) > 0 {
		turn := h.Turns()[0]
		if _, err := h.Apply(turn, h.Fallback(turn)); err != nil {
			t.Fatal(err)
		}
	}
	res, _ := h.Result()
	return res
}

// TestAReplacementTakesTheVacantPositionAndItsPartnership has the player at
// each position leave in turn and a new one join. The newcomer takes that
// position, plays for its partnership with its score and bags, the other
// three keep their positions, the deal moves on by position, and the
// player who left stays in the standings with its side's score.
func TestAReplacementTakesTheVacantPositionAndItsPartnership(t *testing.T) {
	for p := 0; p < 4; p++ {
		res := playOut(t, Rules{}, nil, four, engine.Seed{1})
		var before game
		json.Unmarshal(res.Game, &before)
		gone := before.Seats[p]
		seats := slices.DeleteFunc(slices.Clone(four), func(s engine.SeatID) bool { return s == gone })
		seats = append(seats, 9)
		h, _, err := (Rules{}).Deal(res.Game, seats, engine.Seed{2})
		if err != nil {
			t.Fatal(err)
		}
		hd := h.(*hand)
		after := hd.game
		want := before.Seats
		want[p] = 9
		if after.Seats != want {
			t.Fatalf("position %d: the seats moved from %v to %v", p, before.Seats, after.Seats)
		}
		if after.Scores != before.Scores || after.Bags != before.Bags {
			t.Fatalf("position %d: the scores or bags changed", p)
		}
		if hd.dealer != (before.Dealer+1)%4 {
			t.Fatalf("position %d: the deal went to position %d after %d", p, hd.dealer, before.Dealer)
		}
		pairs := (Rules{}).PartnershipsOf(res.Game, seats)
		mine := pairs[p%2]
		if !slices.Contains(mine, 9) || !slices.Contains(mine, before.Seats[(p+2)%4]) {
			t.Fatalf("position %d: the newcomer is partnered as %v", p, pairs)
		}
		end := playOut(t, Rules{}, res.Game, seats, engine.Seed{2})
		var left *engine.Standing
		for i := range end.Standings {
			if end.Standings[i].Seat == gone {
				left = &end.Standings[i]
			}
		}
		if left == nil || left.Dealt || left.Score != before.Scores[p%2] {
			t.Fatalf("position %d: the player who left stands as %+v", p, left)
		}
	}
}

// TestANaturalEndingOnTheLimitHandKeepsItsResult plays a hand that a side
// wins by reaching 500 on the very hand that reaches the table's hand
// limit. The table reports Spades's own winners.
func TestANaturalEndingOnTheLimitHandKeepsItsResult(t *testing.T) {
	for n := 0; n < 50; n++ {
		g, _ := json.Marshal(game{Seats: [4]engine.SeatID{1, 2, 3, 4}, Scores: [2]int{495, 100}, Hands: 99})
		res := playOut(t, Rules{}, g, four, engine.Seed{byte(n)})
		if !res.Over {
			continue
		}
		data := enginetest.NewMemData()
		doc, _ := json.Marshal(map[string]any{
			"settings": engine.Settings{HandLimit: 100}, "status": "playing", "hands": 99, "game": json.RawMessage(g),
			"seats": []engine.Seat{{ID: 1, Kind: engine.ModelSeat, Introduced: true}, {ID: 2, Kind: engine.ModelSeat, Introduced: true},
				{ID: 3, Kind: engine.ModelSeat, Introduced: true}, {ID: 4, Kind: engine.ModelSeat, Introduced: true}},
		})
		data.Save(context.Background(), engine.TableKey("lim"), doc)
		tb, err := engine.OpenTable(context.Background(), data, "lim", Rules{}, fixedSeeds{engine.Seed{byte(n)}})
		if err != nil {
			t.Fatal(err)
		}
		fallback := enginetest.PlayersFunc(func(_ context.Context, _ engine.Seat, d engine.Decision) (engine.Answer, error) {
			return engine.Answer{}, errors.New("no model; the table plays the fallback")
		})
		enginetest.Drive(t, tb, fallback, nil, nil)
		var v struct{ Winners []engine.SeatID }
		json.Unmarshal(tb.View(engine.Viewer{Watcher: true}), &v)
		if tb.Finished() != 100 || fmt.Sprint(v.Winners) != fmt.Sprint(res.Winners) {
			t.Fatalf("the game ended at hand %d with winners %v, and Spades says %v", tb.Finished(), v.Winners, res.Winners)
		}
		return
	}
	t.Fatal("no seed ended the game on the hand")
}

// fixedSeeds gives the same seed every time.
type fixedSeeds struct{ seed engine.Seed }

func (f fixedSeeds) Read(p []byte) (int, error) { return copy(p, f.seed[:]), nil }

func TestACorruptSavedGameIsRefusedBeforeAnythingIsDone(t *testing.T) {
	var seed engine.Seed
	for name, g := range map[string]game{
		"the most hands":        {Seats: [4]engine.SeatID{1, 2, 3, 4}, Hands: MaxHands},
		"a huge score":          {Seats: [4]engine.SeatID{1, 2, 3, 4}, Hands: 3, Scores: [2]int{math.MaxInt, 0}},
		"a huge negative score": {Seats: [4]engine.SeatID{1, 2, 3, 4}, Hands: 3, Scores: [2]int{0, math.MinInt}},
		"more than hands make":  {Seats: [4]engine.SeatID{1, 2, 3, 4}, Hands: 1, Scores: [2]int{2000, 0}},
		"a seat twice":          {Seats: [4]engine.SeatID{1, 2, 2, 4}, Hands: 1},
		"a seat out of range":   {Seats: [4]engine.SeatID{1, 2, 3, 99}, Hands: 1},
		"a winner out of range": {Seats: [4]engine.SeatID{1, 2, 3, 4}, Hands: 1, Winner: 3},
		"a bad seat that left":  {Seats: [4]engine.SeatID{1, 2, 3, 4}, Hands: 1, Left: []engine.Standing{{Seat: 0}}},
	} {
		raw, _ := json.Marshal(g)
		if _, _, err := (Rules{}).Deal(raw, four, seed); err == nil || errors.Is(err, engine.ErrGameOver) {
			t.Fatalf("%s: dealt from, or ended, with %v", name, err)
		}
	}
	for name, sc := range map[string]Scoring{
		"no target":        {Target: 0, NilBonus: 100, BagLimit: 10, BagPenalty: 100},
		"a huge target":    {Target: math.MaxInt, NilBonus: 100, BagLimit: 10, BagPenalty: 100},
		"a huge penalty":   {Target: 500, NilBonus: 100, BagLimit: 10, BagPenalty: math.MaxInt},
		"a positive limit": {Target: 500, NilBonus: 100, BagLimit: 10, BagPenalty: 100, HasLossLimit: true, LossLimit: 50},
	} {
		if _, _, err := (Rules{Scoring: sc}).Deal(nil, four, seed); err == nil {
			t.Fatalf("%s: a scoring outside the limits was used", name)
		}
	}
}

// TestTheWorstHandsAGameAllowsCanBeDealtAgain plays whole hands at the
// extremes each scoring allows, saves the result as the table does, and
// deals the next hand from it: four bids of 13, all missed, which loses 260
// a side, and two nils with partners bidding 13. Under a scoring with no nil
// bonus and no bag penalty, and under the standard scoring, the next deal
// must accept the game's own saved state.
func TestTheWorstHandsAGameAllowsCanBeDealtAgain(t *testing.T) {
	bareBones := Scoring{Target: 500, BagLimit: 10}
	for _, sc := range []Scoring{bareBones, Standard} {
		rules := Rules{Scoring: sc}
		for _, bids := range [][4]engine.Move{
			{{Kind: "bid", Amount: 13}, {Kind: "bid", Amount: 13}, {Kind: "bid", Amount: 13}, {Kind: "bid", Amount: 13}},
			{{Kind: "nil"}, {Kind: "nil"}, {Kind: "bid", Amount: 13}, {Kind: "bid", Amount: 13}},
		} {
			var g json.RawMessage
			for n := 0; n < 3; n++ {
				h, _, err := rules.Deal(g, four, engine.Seed{byte(n)})
				if err != nil {
					t.Fatalf("%+v, bids %v, hand %d: the game's own state was refused: %v", sc, bids, n+1, err)
				}
				for i := 0; len(h.Turns()) > 0; i++ {
					turn := h.Turns()[0]
					m := h.Fallback(turn)
					if i < 4 {
						m = bids[i]
					}
					if _, err := h.Apply(turn, m); err != nil {
						t.Fatal(err)
					}
				}
				res, _ := h.Result()
				raw, _ := json.Marshal(map[string]json.RawMessage{"game": res.Game})
				var saved struct{ Game json.RawMessage }
				json.Unmarshal(raw, &saved)
				g = saved.Game
				if res.Over {
					break
				}
			}
		}
	}
}

// TestTheScoreBoundsCoverEveryCase checks the per-hand bounds against the
// extremes of Score itself, under the standard scoring and the widest the
// limits allow.
func TestTheScoreBoundsCoverEveryCase(t *testing.T) {
	widest := Scoring{Target: maxTarget, NilBonus: maxPenalty, BagLimit: 1, BagPenalty: maxPenalty}
	for _, sc := range []Scoring{Standard, widest, {Target: 500, BagLimit: 10}} {
		rise, fall := sc.perHand()
		hi, lo := 0, 0
		for b0 := 0; b0 <= 13; b0++ {
			for b1 := 0; b1 <= 13; b1++ {
				for t0 := 0; t0 <= 13; t0++ {
					for t1 := 0; t0+t1 <= 13; t1++ {
						for bags := 0; bags < max(1, sc.BagLimit); bags++ {
							r, _ := Score(sc, [2]int{b0, b1}, [2]int{t0, t1}, bags)
							hi, lo = max(hi, r.Points), min(lo, r.Points)
						}
					}
				}
			}
		}
		if hi > rise || -lo > fall {
			t.Fatalf("%+v: a hand moves a score from %d to %d, outside the bounds of +%d and -%d", sc, lo, hi, rise, fall)
		}
	}
}

// fakeModels answers for every model seat with a bid of three or the first
// card it may play, reading only its request, and checks each request
// against the hands as they stand: it must hold the seat's own hand and no
// card another player still holds, its partner's included. It runs on the
// engine's goroutine, so it records a failure and answers with an error,
// which the table turns into a fallback, rather than stopping the test.
type fakeModels struct {
	data     *enginetest.MemData
	requests int
	failures []string
}

var cardWord = regexp.MustCompile(`\b[2-9TJQKA][shdc]\b`)

func (f *fakeModels) fail(format string, args ...any) (modelseat.Response, error) {
	f.failures = append(f.failures, fmt.Sprintf(format, args...))
	return modelseat.Response{}, errors.New("the request failed a check")
}

func (f *fakeModels) Ask(_ context.Context, r modelseat.Request) (modelseat.Response, error) {
	f.requests++
	var seat engine.SeatID
	fmt.Sscanf(r.Model, "model-%d", &seat)
	if strings.Contains(r.Input, "introduce yourself") {
		return modelseat.Response{Text: fmt.Sprintf(`{"name": "Model %d", "bio": "I am BIO%d and I count trumps."}`, seat, seat)}, nil
	}
	raw, err := f.data.Load(context.Background(), engine.TableKey("sp"))
	if err != nil {
		return f.fail("loading the table: %v", err)
	}
	var saved struct{ Current *engine.HandRecord }
	json.Unmarshal(raw, &saved)
	hd, err := engine.Rebuild(Rules{}, saved.Current, nil)
	if err != nil {
		return f.fail("rebuilding the hand: %v", err)
	}
	h := hd.(*hand)
	me := h.pos(seat)
	if !strings.Contains(r.Input, "Your cards: "+strings.Join(cards.Strings(h.hands[me]), " ")) {
		return f.fail("seat %d was not told its own hand", seat)
	}
	// Every other player's bio reaches this one.
	for _, s := range h.game.Seats {
		if s != seat && !strings.Contains(r.Input, fmt.Sprintf("I am BIO%d and I count trumps.", s)) {
			return f.fail("seat %d was not told seat %d's bio", seat, s)
		}
	}
	words := cardWord.FindAllString(r.Input, -1)
	for p := 0; p < 4; p++ {
		if p == me {
			continue
		}
		for _, c := range h.hands[p] {
			if slices.Contains(words, c.String()) {
				return f.fail("seat %d's request holds %s, which position %d still holds (its partner is position %d)", seat, c, p, (me+2)%4)
			}
		}
	}
	if strings.Contains(r.Input, "- nil") {
		return modelseat.Response{Text: `{"move": "bid", "amount": 3}`}, nil
	}
	k := strings.Index(r.Input, "- play ")
	return modelseat.Response{Text: `{"move": "play", "value": "` + r.Input[k+7:k+9] + `"}`}, nil
}

func TestAModelSeatIsToldItsOwnHandAndNoOtherItsPartnersIncluded(t *testing.T) {
	data := enginetest.NewMemData()
	tb, err := engine.NewTable(context.Background(), data, "sp", Rules{}, engine.Settings{}, enginetest.SeedSource(12))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Provider: "prov", Model: fmt.Sprintf("model-%d", i), Name: fmt.Sprintf("model-%d", i)})
	}
	models := &fakeModels{data: data}
	tb.Play(context.Background())
	enginetest.Drive(t, tb, modelseat.Player{Asker: models, Rules: Rules{}}, func(engine.Step) bool { return tb.Finished() == 3 }, nil)
	if len(models.failures) > 0 {
		t.Fatalf("%d requests failed; the first: %s", len(models.failures), models.failures[0])
	}
	if models.requests < 3*(4+52) {
		t.Fatalf("only %d requests in three hands", models.requests)
	}
}
