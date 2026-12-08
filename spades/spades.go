// Package spades is partnership Spades for four players, as Pagat.com
// describes the standard game (https://www.pagat.com/auctionwhist/spades.html).
//
// Partners sit opposite each other, and the deal and play go clockwise.
// Each player is dealt 13 cards, and bids in turn from the dealer's left
// either a number of tricks from 1 to 13 or nil, which is a bid to win no
// tricks. A side's contract is the sum of its partners' bids. Spades are
// always trumps. A player must follow suit when able and may play any card
// when not. Spades may not be led until a spade has been played to another
// suit's lead, unless the leader holds nothing but spades. Scoring is in
// Score, the one place a table setting could later change it, and the game
// is played to 500 with no score that loses it.
//
// Two cases Pagat does not settle are our own decisions. When both sides
// end a deal at 500 or more with equal scores, another hand is dealt. A
// player who cannot follow suit may play a spade on the first trick, as on
// any other, since Pagat's only first-trick rule is that a spade may not be
// led to it.
package spades

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
)

// Scoring holds the numbers of the scoring, so that house rules can later
// be offered as table settings. Standard is Pagat's standard game.
type Scoring struct {
	Target     int // a side that reaches it wins
	NilBonus   int // won for a nil made, lost for a nil missed
	BagLimit   int // bags that cost a penalty
	BagPenalty int // the penalty for each BagLimit bags
	// LossLimit, when HasLossLimit is set, ends the game when a side's score
	// is at or below it, and that side loses.
	HasLossLimit bool
	LossLimit    int
}

// Standard is the scoring of Pagat's standard game: 500 to win, 100 for a
// nil, and 100 off for every 10 bags, with no score that loses the game.
var Standard = Scoring{Target: 500, NilBonus: 100, BagLimit: 10, BagPenalty: 100}

// Rules is Spades for four players.
type Rules struct {
	Scoring Scoring
}

func (Rules) Name() string { return "Spades" }

// DefaultHandLimit is 100 hands. Pagat's standard game has no score that
// loses it, so a side that keeps missing its contracts could keep a game
// going for ever; a table ends it at the hand limit, which an ordinary game
// never reaches.
func (Rules) DefaultHandLimit() int { return 100 }
func (Rules) SeatRange() (int, int) { return 4, 4 }

// Partnerships pairs the players who sit opposite each other: in seat
// order, the first and third, and the second and fourth.
func (Rules) Partnerships(seats []engine.SeatID) [][]engine.SeatID {
	if len(seats) != 4 {
		return nil
	}
	s := slices.Clone(seats)
	slices.Sort(s)
	return [][]engine.SeatID{{s[0], s[2]}, {s[1], s[3]}}
}

func (r Rules) scoring() Scoring {
	if r.Scoring == (Scoring{}) {
		return Standard
	}
	return r.Scoring
}

// Limits on a custom scoring, which keep every score far inside the whole
// numbers a JavaScript double holds exactly.
const (
	maxTarget  = 100_000
	maxPenalty = 10_000
)

// check checks a scoring before it is used.
func (sc Scoring) check() error {
	switch {
	case sc.Target < 1 || sc.Target > maxTarget:
		return fmt.Errorf("the target must be from 1 to %d", maxTarget)
	case sc.NilBonus < 0 || sc.NilBonus > maxPenalty, sc.BagPenalty < 0 || sc.BagPenalty > maxPenalty:
		return fmt.Errorf("the nil bonus and bag penalty must be from 0 to %d", maxPenalty)
	case sc.BagLimit < 0 || sc.BagLimit > 13*MaxHands:
		return fmt.Errorf("the bag limit is out of range")
	case sc.HasLossLimit && (sc.LossLimit >= 0 || sc.LossLimit < -maxTarget):
		return fmt.Errorf("a loss limit must be below 0 and at least %d", -maxTarget)
	}
	return nil
}

// perHand gives the most a side's score can rise and fall in one hand under
// a scoring, worked out from every case Score allows. A side wins at most
// 13 tricks, but its two bids can come to a contract of 26.
//
// The most it can rise is the largest of: a made contract of up to 13 with
// its overtricks (at most 10 a trick, so 130), a made nil beside a partner
// who makes such a contract (the nil bonus and 130), and two made nils
// (twice the nil bonus). Nothing in a hand adds more.
//
// The most it can fall is the largest of: a missed contract of 26 (260), a
// missed nil beside a partner who misses a contract of 13 (the nil bonus
// and 130), and two missed nils (twice the nil bonus); and then the bag
// penalties, which at most 13 new bags on top of those carried can cost.
// The points a missed nil's tricks earn as bags only lessen the fall.
func (sc Scoring) perHand() (rise, fall int) {
	rise = max(130, sc.NilBonus+130, 2*sc.NilBonus)
	fall = max(260, sc.NilBonus+130, 2*sc.NilBonus)
	if sc.BagLimit > 0 {
		fall += (sc.BagLimit - 1 + 13) / sc.BagLimit * sc.BagPenalty
	}
	return rise, fall
}

// PartnershipsOf gives the partnerships by position, as the game so far
// has them, once four players are placed.
func (r Rules) PartnershipsOf(raw json.RawMessage, seats []engine.SeatID) [][]engine.SeatID {
	var g game
	if len(raw) > 0 && json.Unmarshal(raw, &g) != nil {
		return nil
	}
	pos, err := place(g, seats)
	if err != nil {
		return r.Partnerships(seats)
	}
	return [][]engine.SeatID{{pos[0], pos[2]}, {pos[1], pos[3]}}
}

// place puts the seats at the four positions. In a new game they take them
// in seat order. After that, a seat already placed keeps its position, a
// seat that has left frees its own, and a new seat takes the lowest free
// position. It never moves a placed seat, so no partnership changes sides.
func place(g game, seats []engine.SeatID) ([4]engine.SeatID, error) {
	pos := g.Seats
	present := map[engine.SeatID]bool{}
	for _, s := range seats {
		present[s] = true
	}
	for p := range pos {
		if pos[p] != 0 && !present[pos[p]] {
			pos[p] = 0
		}
	}
	var newcomers []engine.SeatID
	for _, s := range seats {
		if !slices.Contains(pos[:], s) {
			newcomers = append(newcomers, s)
		}
	}
	slices.Sort(newcomers)
	for _, s := range newcomers {
		free := slices.Index(pos[:], 0)
		if free < 0 {
			return pos, fmt.Errorf("Spades seats four players at once")
		}
		pos[free] = s
	}
	if slices.Contains(pos[:], 0) {
		return pos, fmt.Errorf("%w: Spades needs four players and has %d", engine.ErrNeedPlayers, len(seats))
	}
	return pos, nil
}

// checkGame checks a carried game, which comes from a saved document,
// before anything is done with it.
func (sc Scoring) checkGame(g game) error {
	if g.Dealer < 0 || g.Dealer > 3 || g.Hands < 0 || g.Hands >= MaxHands || g.Winner < 0 || g.Winner > 2 {
		return fmt.Errorf("reading the game: the dealer, hand count or winner is out of range")
	}
	seen := map[engine.SeatID]bool{}
	for _, s := range g.Seats {
		if s < 0 || s > maxSeat || (s != 0 && seen[s]) {
			return fmt.Errorf("reading the game: the seats are not valid")
		}
		seen[s] = s != 0
	}
	if len(g.Left) > engine.MaxSeatsEver {
		return fmt.Errorf("reading the game: too many seats have left")
	}
	rise, fall := sc.perHand()
	high, low := g.Hands*rise, -g.Hands*fall
	for side := 0; side < 2; side++ {
		if g.Scores[side] > high || g.Scores[side] < low {
			return fmt.Errorf("reading the game: a score of %d is more than %d hands could make", g.Scores[side], g.Hands)
		}
		if g.Bags[side] < 0 || (sc.BagLimit > 0 && g.Bags[side] >= sc.BagLimit) {
			return fmt.Errorf("reading the game: the bags are out of range")
		}
	}
	for _, l := range g.Left {
		if l.Seat < 1 || l.Seat > maxSeat || l.Score > high || l.Score < low {
			return fmt.Errorf("reading the game: a seat that left is not valid")
		}
	}
	return nil
}

func (r Rules) Prompt() string {
	sc := r.scoring()
	p := "The game is partnership Spades for four players. Partners sit opposite each other, and play goes clockwise. " +
		"Each player is dealt 13 cards. Starting from the dealer's left, each player bids once: either the number of tricks they expect to win, from 1 to 13, or nil, a bid to win no tricks at all. " +
		"A side's contract is the sum of its two partners' bids, not counting a nil. " +
		"The player on the dealer's left leads to the first trick. You must follow the suit led if you can; if you cannot, you may play any card. " +
		"Spades are always trumps: a trick with a spade in it is won by the highest spade, and otherwise by the highest card of the suit led. The winner of a trick leads to the next. " +
		"Spades may not be led until a spade has been played on another suit's lead, unless the leader holds nothing but spades. " +
		fmt.Sprintf("A side that wins at least its contract scores 10 for each trick bid and 1 for each trick over, called a bag; a side that wins fewer loses 10 for each trick bid. Every %d bags a side collects cost it %d points. ", sc.BagLimit, sc.BagPenalty) +
		fmt.Sprintf("A nil made wins %d for the side and a nil missed loses %d; the tricks a nil bidder wins do not help the partner's bid, but count as bags. ", sc.NilBonus, sc.NilBonus) +
		fmt.Sprintf("The first side to reach %d wins, and if both reach it on the same deal the higher score wins. ", sc.Target)
	if sc.HasLossLimit {
		p += fmt.Sprintf("A side whose score falls to %d or below loses. ", sc.LossLimit)
	}
	return p + "Your partner's cards are hidden from you, as everyone's are. Talk at the table is part of the game and may be false, but partners may not describe their hands to each other."
}

// game is the state Spades carries from one hand to the next. The four
// positions are fixed for the game, the first and third in one partnership
// and the second and fourth in the other. A player who leaves frees a
// position, and one who joins takes the lowest free position and plays for
// its partnership, with the partnership's score and bags as they stand.
type game struct {
	Seats  [4]engine.SeatID  `json:"seats"` // the seat at each position, or 0 when it is free
	Scores [2]int            `json:"scores"`
	Bags   [2]int            `json:"bags"`
	Dealer int               `json:"dealer"` // the last dealer's position
	Hands  int               `json:"hands"`
	Winner int               `json:"winner"`         // the winning side plus one, or 0
	Left   []engine.Standing `json:"left,omitempty"` // seats that left, with their side's score then
}

// MaxHands bounds the hands a saved game may have played, far above the
// 1,000 a table may be limited to, so that no count can overflow.
const MaxHands = 1_000_000

// maxSeat is the highest seat number a table gives.
const maxSeat = engine.SeatID(engine.MaxSeatsEver)

// Deal deals a hand. The four seats are the game's players; with fewer, the
// game needs a player before it can go on.
func (r Rules) Deal(raw json.RawMessage, seats []engine.SeatID, seed engine.Seed) (engine.Hand, []engine.Event, error) {
	sc := r.scoring()
	if err := sc.check(); err != nil {
		return nil, nil, err
	}
	var g game
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &g); err != nil {
			return nil, nil, fmt.Errorf("reading the game: %w", err)
		}
	}
	if err := sc.checkGame(g); err != nil {
		return nil, nil, err
	}
	if g.Winner != 0 {
		return nil, nil, fmt.Errorf("%w: a side has already won", engine.ErrGameOver)
	}
	pos, err := place(g, seats)
	if err != nil {
		return nil, nil, err
	}
	// A seat that left keeps its place in the standings, with its side's
	// score when it left.
	for p, s := range g.Seats {
		if s != 0 && pos[p] != s {
			g.Left = append(g.Left, engine.Standing{Seat: s, Score: g.Scores[side(p)]})
		}
	}
	g.Seats = pos
	// The deal moves clockwise by position, whoever sits there.
	dealer := (g.Dealer + 1) % 4
	if g.Hands == 0 {
		// The first dealer is chosen at random, here from the first seed.
		dealer = int(seed[31]) % 4
	}
	return newHand(r, g, dealer, cards.NewDeck(seed))
}

const (
	bidding = iota
	playing
	done
)

// nilBid is how a nil is kept among the bids.
const nilBid = 0

type play struct {
	seat engine.SeatID
	card cards.Card
}

type hand struct {
	rules  Rules
	game   game
	dealer int
	hands  [4][]cards.Card
	bids   [4]int // -1 until bid; nilBid for nil
	phase  int
	turn   int // the position to bid or play
	trick  []play
	broken bool
	won    [4]int
	tricks int
	log    []engine.Event
	result result
}

func newHand(r Rules, g game, dealer int, deck *cards.Deck) (*hand, []engine.Event, error) {
	h := &hand{rules: r, game: g, dealer: dealer, bids: [4]int{-1, -1, -1, -1}}
	// One card at a time, clockwise from the dealer's left.
	for k := 0; k < 52; k++ {
		c, err := deck.Deal()
		if err != nil {
			return nil, nil, err
		}
		p := (dealer + 1 + k) % 4
		h.hands[p] = append(h.hands[p], c)
	}
	for p := range h.hands {
		sortHand(h.hands[p])
	}
	h.emit("dealer", h.game.Seats[dealer], engine.Everyone, nil)
	for p, cs := range h.hands {
		h.emit("hand", h.game.Seats[p], engine.OnlySeats(h.game.Seats[p]), map[string]any{"cards": cards.Strings(cs)})
	}
	h.turn = (dealer + 1) % 4
	return h, slices.Clone(h.log), nil
}

// sortHand orders a hand by suit, spades first, then by rank, high first.
func sortHand(cs []cards.Card) {
	suitOrder := map[byte]int{'s': 0, 'h': 1, 'c': 2, 'd': 3}
	slices.SortFunc(cs, func(a, b cards.Card) int {
		if a.Suit != b.Suit {
			return suitOrder[a.Suit] - suitOrder[b.Suit]
		}
		return b.Rank - a.Rank
	})
}

func (h *hand) emit(kind string, seat engine.SeatID, a engine.Audience, detail any) {
	var raw json.RawMessage
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	h.log = append(h.log, engine.Event{Kind: kind, Seat: seat, Audience: a, Detail: raw})
}

func (h *hand) seat(p int) engine.SeatID { return h.game.Seats[p] }

func (h *hand) pos(s engine.SeatID) int { return slices.Index(h.game.Seats[:], s) }

func side(p int) int { return p % 2 }

// legal returns the cards the player at p may play now.
func (h *hand) legal(p int) []cards.Card {
	held := h.hands[p]
	if len(h.trick) == 0 {
		if h.broken || !slices.ContainsFunc(held, func(c cards.Card) bool { return c.Suit != 's' }) {
			return slices.Clone(held)
		}
		return slices.DeleteFunc(slices.Clone(held), func(c cards.Card) bool { return c.Suit == 's' })
	}
	led := h.trick[0].card.Suit
	if slices.ContainsFunc(held, func(c cards.Card) bool { return c.Suit == led }) {
		return slices.DeleteFunc(slices.Clone(held), func(c cards.Card) bool { return c.Suit != led })
	}
	return slices.Clone(held)
}

func (h *hand) Turns() []engine.Turn {
	s := h.seat(h.turn)
	switch h.phase {
	case bidding:
		return []engine.Turn{{Seat: s, Hand: s, Options: []engine.Option{{Kind: "nil"}, {Kind: "bid", Min: 1, Max: 13}}}}
	case playing:
		var opts []engine.Option
		for _, c := range h.legal(h.turn) {
			opts = append(opts, engine.Option{Kind: "play", Value: c.String()})
		}
		return []engine.Turn{{Seat: s, Hand: s, Options: opts}}
	}
	return nil
}

func (h *hand) Apply(t engine.Turn, m engine.Move) ([]engine.Event, error) {
	turns := h.Turns()
	if len(turns) == 0 || t.Seat != turns[0].Seat || t.Hand != turns[0].Hand {
		return nil, engine.ErrNotYourTurn
	}
	if err := turns[0].Allows(m); err != nil {
		return nil, err
	}
	n := len(h.log)
	if h.phase == bidding {
		bid := nilBid
		if m.Kind == "bid" {
			bid = m.Amount
		}
		h.bids[h.turn] = bid
		h.emit(m.Kind, t.Seat, engine.Everyone, map[string]int{"bid": bid})
		h.turn = (h.turn + 1) % 4
		if h.turn == (h.dealer+1)%4 {
			h.phase = playing
		}
		return slices.Clone(h.log[n:]), nil
	}
	c, err := cards.ParseCard(m.Value)
	if err != nil {
		return nil, err
	}
	h.hands[h.turn] = slices.DeleteFunc(h.hands[h.turn], func(x cards.Card) bool { return x == c })
	if c.Suit == 's' && len(h.trick) > 0 && h.trick[0].card.Suit != 's' && !h.broken {
		h.broken = true
		h.emit("spades-broken", t.Seat, engine.Everyone, nil)
	}
	if c.Suit == 's' {
		// A spade led by a player with nothing else breaks spades too.
		h.broken = true
	}
	h.trick = append(h.trick, play{t.Seat, c})
	h.emit("play", t.Seat, engine.Everyone, map[string]string{"card": c.String()})
	h.turn = (h.turn + 1) % 4
	if len(h.trick) == 4 {
		w := Winner(h.trickCards())
		winner := h.trick[w].seat
		h.won[h.pos(winner)]++
		h.tricks++
		h.emit("trick", winner, engine.Everyone, map[string]any{"cards": cards.Strings(h.trickCards()), "number": h.tricks})
		h.trick = nil
		h.turn = h.pos(winner)
		if h.tricks == 13 {
			h.finish()
		}
	}
	return slices.Clone(h.log[n:]), nil
}

func (h *hand) trickCards() []cards.Card {
	out := make([]cards.Card, len(h.trick))
	for i, p := range h.trick {
		out[i] = p.card
	}
	return out
}

// Winner returns the index, in play order, of the card that wins a trick:
// the highest spade if there is one, and otherwise the highest card of the
// suit led.
func Winner(trick []cards.Card) int {
	best := 0
	for i, c := range trick[1:] {
		b := trick[best]
		switch {
		case c.Suit == b.Suit && c.Rank > b.Rank:
			best = i + 1
		case c.Suit == 's' && b.Suit != 's':
			best = i + 1
		}
	}
	return best
}

// SideResult is how one side did in a hand.
type SideResult struct {
	Contract int  `json:"contract"`          // the partners' bids, nils left out
	Tricks   int  `json:"tricks"`            // tricks won by the partners who did not bid nil
	Made     bool `json:"made"`              // the contract was made
	Points   int  `json:"points"`            // the hand's points, nils and bag penalty included
	Bags     int  `json:"bags"`              // bags won in this hand
	Penalty  bool `json:"penalty,omitempty"` // a bag penalty was taken
}

// Score scores one side's hand: the bids and tricks of its two partners,
// in that order, and the bags it carried in. It returns the side's result
// and the bags it carries out. A bid of nilBid is a nil. This is the one
// place the scoring rules live.
func Score(sc Scoring, bids, tricks [2]int, bagsBefore int) (SideResult, int) {
	var r SideResult
	for i := range bids {
		if bids[i] == nilBid {
			if tricks[i] == 0 {
				r.Points += sc.NilBonus
			} else {
				// A missed nil: its tricks do not help the partner's bid,
				// but count as bags.
				r.Points -= sc.NilBonus
				r.Bags += tricks[i]
				r.Points += tricks[i]
			}
			continue
		}
		r.Contract += bids[i]
		r.Tricks += tricks[i]
	}
	if r.Contract > 0 {
		if r.Tricks >= r.Contract {
			r.Made = true
			over := r.Tricks - r.Contract
			r.Points += 10*r.Contract + over
			r.Bags += over
		} else {
			r.Points -= 10 * r.Contract
		}
	} else {
		// Both partners bid nil; any tricks they won were counted above.
		r.Made = true
	}
	bags := bagsBefore + r.Bags
	for sc.BagLimit > 0 && bags >= sc.BagLimit {
		r.Points -= sc.BagPenalty
		bags -= sc.BagLimit
		r.Penalty = true
	}
	return r, bags
}

// Ended decides whether the game is over after a hand, and which side has
// won: 0 or 1, or -1 when play goes on.
func Ended(sc Scoring, scores [2]int) int {
	at := [2]bool{scores[0] >= sc.Target, scores[1] >= sc.Target}
	out := [2]bool{sc.HasLossLimit && scores[0] <= sc.LossLimit, sc.HasLossLimit && scores[1] <= sc.LossLimit}
	higher := func() int {
		switch {
		case scores[0] > scores[1]:
			return 0
		case scores[1] > scores[0]:
			return 1
		}
		return -1 // level: another hand is dealt
	}
	switch {
	case at[0] && at[1]:
		return higher()
	case at[0]:
		return 0
	case at[1]:
		return 1
	case out[0] && out[1]:
		return higher()
	case out[0]:
		return 1
	case out[1]:
		return 0
	}
	return -1
}

type result struct {
	Bids   [4]int           `json:"bids"`
	Tricks [4]int           `json:"tricks"`
	Sides  [2]SideResult    `json:"sides"`
	Scores [2]int           `json:"scores"`
	Bags   [2]int           `json:"bags"`
	Winner int              `json:"winner"` // the winning side, or -1
	Seats  [4]engine.SeatID `json:"seats"`
}

func (h *hand) finish() {
	h.phase = done
	sc := h.rules.scoring()
	res := result{Bids: h.bids, Tricks: h.won, Seats: h.game.Seats}
	for s := 0; s < 2; s++ {
		r, bags := Score(sc, [2]int{h.bids[s], h.bids[s+2]}, [2]int{h.won[s], h.won[s+2]}, h.game.Bags[s])
		res.Sides[s] = r
		h.game.Scores[s] = checkedAdd(h.game.Scores[s], r.Points)
		h.game.Bags[s] = bags
	}
	res.Scores, res.Bags = h.game.Scores, h.game.Bags
	res.Winner = Ended(sc, h.game.Scores)
	h.game.Dealer = h.dealer
	h.game.Hands = checkedAdd(h.game.Hands, 1)
	h.game.Winner = res.Winner + 1
	h.result = res
	h.emit("score", engine.NoSeat, engine.Everyone, res)
}

func (h *hand) Fallback(t engine.Turn) engine.Move {
	if h.phase == bidding {
		// A cautious bid: the aces and the king of spades, at least one.
		n := 0
		for _, c := range h.hands[h.turn] {
			if c.Rank == 14 || (c.Suit == 's' && c.Rank == 13) {
				n++
			}
		}
		return engine.Move{Kind: "bid", Amount: max(1, n)}
	}
	// The lowest card it may play.
	legal := h.legal(h.turn)
	low := legal[0]
	for _, c := range legal[1:] {
		if (low.Suit == 's') != (c.Suit == 's') {
			if c.Suit != 's' {
				low = c
			}
			continue
		}
		if c.Rank < low.Rank {
			low = c
		}
	}
	return engine.Move{Kind: "play", Value: low.String()}
}

type seatView struct {
	Seat   engine.SeatID `json:"seat"`
	Cards  []string      `json:"cards,omitempty"`
	Held   int           `json:"held"`
	Bid    string        `json:"bid,omitempty"`
	Tricks int           `json:"tricks"`
}

type view struct {
	Dealer   engine.SeatID       `json:"dealer"`
	Phase    string              `json:"phase"`
	Turn     engine.SeatID       `json:"turn,omitempty"`
	Seats    []seatView          `json:"seats"`
	Trick    []string            `json:"trick"`
	TrickBy  []engine.SeatID     `json:"trickBy"`
	Broken   bool                `json:"spadesBroken"`
	Contract [2]int              `json:"contracts"`
	Scores   [2]int              `json:"scores"`
	Bags     [2]int              `json:"bags"`
	Sides    [2][2]engine.SeatID `json:"sides"`
}

// View shows a seat its own cards only, its partner's included among the
// hidden, since Spades has no dummy. A watcher sees every hand.
func (h *hand) View(v engine.Viewer) json.RawMessage {
	out := view{Dealer: h.seat(h.dealer), Phase: [...]string{"bidding", "playing", "over"}[h.phase], Broken: h.broken,
		Scores: h.game.Scores, Bags: h.game.Bags, Trick: []string{}, TrickBy: []engine.SeatID{},
		Sides: [2][2]engine.SeatID{{h.seat(0), h.seat(2)}, {h.seat(1), h.seat(3)}}}
	if h.phase != done {
		out.Turn = h.seat(h.turn)
	}
	for p := 0; p < 4; p++ {
		sv := seatView{Seat: h.seat(p), Held: len(h.hands[p]), Tricks: h.won[p]}
		if v.Watcher || v.Seat == h.seat(p) {
			sv.Cards = cards.Strings(h.hands[p])
		}
		switch b := h.bids[p]; {
		case b == nilBid:
			sv.Bid = "nil"
		case b > 0:
			sv.Bid = strconv.Itoa(b)
			out.Contract[side(p)] += b
		}
		out.Seats = append(out.Seats, sv)
	}
	for _, pl := range h.trick {
		out.Trick = append(out.Trick, pl.card.String())
		out.TrickBy = append(out.TrickBy, pl.seat)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		panic(err) // a plain struct always marshals
	}
	return raw
}

func (h *hand) Result() (engine.Result, bool) {
	if h.phase != done {
		return engine.Result{}, false
	}
	g, _ := json.Marshal(h.game)
	sum, _ := json.Marshal(h.result)
	res := engine.Result{Game: g, Summary: sum, Over: h.result.Winner >= 0, InPlay: slices.Clone(h.game.Seats[:])}
	for p, s := range h.game.Seats {
		res.Standings = append(res.Standings, engine.Standing{Seat: s, Score: h.game.Scores[side(p)], Dealt: true})
	}
	res.Standings = append(res.Standings, h.game.Left...)
	if w := h.result.Winner; w >= 0 {
		// The winning side's two players, as they sit at the end.
		res.Winners = []engine.SeatID{h.game.Seats[w], h.game.Seats[w+2]}
		slices.Sort(res.Winners)
	}
	return res, true
}

// checkedAdd adds two whole numbers, and panics rather than wrap. A carried
// game is checked so that no addition here can come near overflowing; the
// check is the guarantee that a fault in that reasoning is caught.
func checkedAdd(a, b int) int {
	c := a + b
	if (b > 0 && c < a) || (b < 0 && c > a) {
		panic("spades: a score or count overflowed")
	}
	return c
}
