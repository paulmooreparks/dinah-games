package holdem

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
)

// MaxBuyIn is the largest starting stack, in big blinds. Every raise or
// call puts at least a big blind into the pot, save a few all-ins, so it
// bounds the moves in a hand, and with them the size of a saved table.
const MaxBuyIn = 100

// MaxBlind is the largest big blind. With MaxBuyIn and the 24 seats a
// table may have in all, every amount in play stays below 2.4 billion,
// far inside the whole numbers a JavaScript double holds exactly (2^53),
// which is how a window reads them.
const MaxBlind = 1_000_000

// Check checks the rules' blinds and starting stack against the limits.
func (r Rules) Check() error { return checkSettings(r.SmallBlind, r.BigBlind, r.StartingStack) }

// checkSettings checks the blinds and the starting stack before any
// arithmetic is done with them.
func checkSettings(smallBlind, bigBlind, startingStack int) error {
	if smallBlind < 1 || bigBlind < smallBlind || bigBlind > MaxBlind {
		return fmt.Errorf("the blinds must be whole numbers from 1 to %d, the small blind at most the big blind", MaxBlind)
	}
	if startingStack < 1 || startingStack > MaxBuyIn*bigBlind {
		return fmt.Errorf("the starting stack must be from 1 to %d big blinds", MaxBuyIn)
	}
	return nil
}

// Rules is No-Limit Texas Hold 'Em for two to six seats.
type Rules struct {
	SmallBlind    int
	BigBlind      int
	StartingStack int // the chips a seat sits down with
}

// holdemGame is the state Hold 'Em carries from one hand to the next:
// every seat's chips, those who have left included, and the button.
type holdemGame struct {
	Stacks map[engine.SeatID]int `json:"stacks"`
	Button engine.SeatID         `json:"button"`
	Hands  int                   `json:"hands"`
}

func (Rules) Name() string                                   { return "No-Limit Texas Hold 'Em" }
func (Rules) SeatRange() (int, int)                          { return 2, 6 }
func (Rules) Partnerships([]engine.SeatID) [][]engine.SeatID { return nil }

func (Rules) Prompt() string {
	return "The game is No-Limit Texas Hold 'Em. Each player is dealt two cards face down, and five shared cards are dealt face up: three on the flop, one on the turn and one on the river, with a round of betting before the flop and after each. Before the flop the two seats after the button post the small and big blinds; heads up, the button posts the small blind. A bet or raise is given as the total you put in on this round, and a raise must be at least as large as the last full bet or raise, up to all your chips. An all-in for less than a full raise does not let players who have already acted raise again, unless the all-ins since they last acted add up to a full raise. The best five-card hand from your two cards and the five shared cards wins the pot, and a player all in can win only as much from each opponent as they put in themselves. Talk at the table is part of the game and may be false."
}

// Deal starts a hand. A seat new to the game sits down with the starting
// stack, and a seat with no chips is not dealt in.
func (r Rules) Deal(game json.RawMessage, seats []engine.SeatID, seed engine.Seed) (engine.Hand, []engine.Event, error) {
	if err := checkSettings(r.SmallBlind, r.BigBlind, r.StartingStack); err != nil {
		return nil, nil, err
	}
	state := holdemGame{Stacks: map[engine.SeatID]int{}}
	if len(game) > 0 {
		if err := json.Unmarshal(game, &state); err != nil {
			return nil, nil, fmt.Errorf("reading the game: %w", err)
		}
		if state.Stacks == nil {
			state.Stacks = map[engine.SeatID]int{}
		}
	}
	if err := r.checkChips(state, seats); err != nil {
		return nil, nil, err
	}
	var players []seatChips
	for _, s := range seats {
		c, known := state.Stacks[s]
		if !known {
			c = r.StartingStack
			state.Stacks[s] = c
		}
		if c > 0 {
			players = append(players, seatChips{Seat: s, Chips: c})
		}
	}
	slices.SortFunc(players, func(a, b seatChips) int { return int(a.Seat - b.Seat) })
	if len(players) < 2 {
		return nil, nil, fmt.Errorf("%w: fewer than two players have chips", engine.ErrGameOver)
	}
	// The button moves to the first seat in the hand after the last button.
	button := players[0].Seat
	for _, p := range players {
		if p.Seat > state.Button {
			button = p.Seat
			break
		}
	}
	h, err := newHoldem(players, button, r.SmallBlind, r.BigBlind, cards.NewDeck(seed), state)
	if err != nil {
		return nil, nil, err
	}
	return h, slices.Clone(h.log), nil
}

// checkChips checks a carried game before dealing from it, since it comes
// from a saved document. A table seats at most engine.MaxSeatsEver players
// in all, numbered from 1, and each brings one starting stack, so the
// chips carried, together with a starting stack for each seat new to the
// game, are at most that many starting stacks. The sum is accumulated with
// a check at every step, so no corrupt document can overflow it.
func (r Rules) checkChips(state holdemGame, seats []engine.SeatID) error {
	allowance := engine.MaxSeatsEver * r.StartingStack
	ids := map[engine.SeatID]bool{}
	total := 0
	add := func(c int) error {
		if c < 0 || c > allowance-total {
			return fmt.Errorf("reading the game: the chips come to more than %d starting stacks", engine.MaxSeatsEver)
		}
		total += c
		return nil
	}
	for s, c := range state.Stacks {
		if s < 1 || s > engine.MaxSeatsEver {
			return fmt.Errorf("reading the game: there is no seat %d", s)
		}
		ids[s] = true
		if err := add(c); err != nil {
			return err
		}
	}
	for _, s := range seats {
		if s < 1 || s > engine.MaxSeatsEver {
			return fmt.Errorf("there is no seat %d", s)
		}
		if !ids[s] {
			ids[s] = true
			if err := add(r.StartingStack); err != nil {
				return err
			}
		}
	}
	if len(ids) > engine.MaxSeatsEver {
		return fmt.Errorf("reading the game: more than %d seats", engine.MaxSeatsEver)
	}
	return nil
}

type seatChips struct {
	Seat  engine.SeatID
	Chips int
}

type holdemPlayer struct {
	seat   engine.SeatID
	stack  int
	hole   []cards.Card
	folded bool
	allIn  bool
	street int // put in on this street
	total  int // put in on the whole hand
	acted  bool
	// facedAt is the bet the player had matched or made when it last
	// acted on this street. The player may raise again only when the bet
	// has grown by at least a full raise since then.
	facedAt int
}

func (p *holdemPlayer) canAct() bool { return !p.folded && !p.allIn }

var holdemStreets = []string{"preflop", "flop", "turn", "river", "showdown"}

type holdemPot struct {
	Amount   int             `json:"amount"`
	Winners  []engine.SeatID `json:"winners"`
	Eligible []engine.SeatID `json:"eligible"`
	Hand     string          `json:"hand,omitempty"`
}

// holdemHand is one hand, from the blinds to the pots. Heads up, the button posts the small blind and acts
// first before the flop and last after it. With three or more, the blinds
// are the two seats after the button, and the seat after the big blind
// acts first before the flop. A big blind short of the blind still leaves
// the full blind to call. A raise must be at least the last full raise, the
// big blind at first. An all-in raise smaller than that does not reopen the
// betting for a player who has already acted, unless the all-ins since it
// last acted add up to a full raise, as the rule "Re-Opening the Bet" of
// the Poker Tournament Directors Association has it
// (https://www.pokertda.com/view-poker-tda-rules/). Pots are split by
// what each player put in, and an odd chip goes to the first winner after
// the button.
type holdemHand struct {
	deck       *cards.Deck
	players    []*holdemPlayer
	log        []engine.Event
	toAct      int // index into players, or -1
	board      []cards.Card
	button     engine.SeatID
	sbSeat     engine.SeatID
	bbSeat     engine.SeatID
	sb, bb     int
	street     int // 0 preflop to 3 river, and 4 when the hand is over
	currentBet int
	lastRaise  int
	showdown   bool
	results    []holdemPot
	game       holdemGame
}

// newHoldem deals a hand. game is the state carried from the last hand,
// which the hand updates when it ends, even when it ends here because every
// player is all in from the blinds.
func newHoldem(seats []seatChips, button engine.SeatID, sb, bb int, deck *cards.Deck, game holdemGame) (*holdemHand, error) {
	h := &holdemHand{deck: deck, toAct: -1, button: button, sb: sb, bb: bb, game: game}
	sorted := slices.Clone(seats)
	slices.SortFunc(sorted, func(a, b seatChips) int { return int(a.Seat - b.Seat) })
	for _, s := range sorted {
		if s.Chips > 0 {
			h.players = append(h.players, &holdemPlayer{seat: s.Seat, stack: s.Chips})
		}
	}
	if len(h.players) < 2 {
		return nil, errors.New("a hand needs two players with chips")
	}
	bi := h.index(button)
	if bi < 0 {
		return nil, errors.New("the button is not a player in the hand")
	}
	if sb < 1 || bb < sb {
		return nil, errors.New("the blinds are wrong")
	}
	headsUp := len(h.players) == 2
	sbi := h.next(bi)
	if headsUp {
		sbi = bi
	}
	bbi := h.next(sbi)
	h.sbSeat, h.bbSeat = h.players[sbi].seat, h.players[bbi].seat
	// Two cards each, one at a time, starting after the button.
	for round := 0; round < 2; round++ {
		for k := 1; k <= len(h.players); k++ {
			c, err := deck.Deal()
			if err != nil {
				return nil, err
			}
			p := h.players[(bi+k)%len(h.players)]
			p.hole = append(p.hole, c)
		}
	}
	h.emit("button", button, engine.Everyone, holdemDetail{})
	for _, p := range h.players {
		h.emit("hole", p.seat, engine.OnlySeats(p.seat), holdemDetail{Cards: cards.Strings(p.hole)})
	}
	h.put(sbi, sb, "small-blind")
	h.put(bbi, bb, "big-blind")
	h.currentBet, h.lastRaise = bb, bb
	h.toAct = h.next(bbi)
	if headsUp {
		h.toAct = sbi
	}
	if !h.needs(h.players[h.toAct]) {
		h.toAct = h.nextNeeding(h.toAct)
	}
	if h.toAct < 0 {
		if err := h.endStreet(); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// holdemDetail is an event's detail.
type holdemDetail struct {
	Street string     `json:"street,omitempty"`
	Amount int        `json:"amount,omitempty"`
	To     int        `json:"to,omitempty"`
	Cards  []string   `json:"cards,omitempty"`
	Hand   string     `json:"hand,omitempty"`
	Pot    *holdemPot `json:"pot,omitempty"`
}

func (h *holdemHand) emit(kind string, seat engine.SeatID, a engine.Audience, d holdemDetail) {
	if h.street < len(holdemStreets) && d.Street == "" {
		d.Street = holdemStreets[h.street]
	}
	raw, err := json.Marshal(d)
	if err != nil {
		panic(err) // a plain struct of strings and numbers always marshals
	}
	h.log = append(h.log, engine.Event{Kind: kind, Seat: seat, Audience: a, Detail: raw})
}

func (h *holdemHand) index(seat engine.SeatID) int {
	return slices.IndexFunc(h.players, func(p *holdemPlayer) bool { return p.seat == seat })
}

func (h *holdemHand) player(seat engine.SeatID) *holdemPlayer {
	if i := h.index(seat); i >= 0 {
		return h.players[i]
	}
	return nil
}

func (h *holdemHand) next(i int) int { return (i + 1) % len(h.players) }
func (h *holdemHand) over() bool     { return h.street == 4 }

func (h *holdemHand) pot() int {
	n := 0
	for _, p := range h.players {
		n += p.total
	}
	return n
}

func (h *holdemHand) put(i, amount int, kind string) {
	p := h.players[i]
	n := min(amount, p.stack)
	p.stack -= n
	p.street += n
	p.total += n
	if p.stack == 0 {
		p.allIn = true
	}
	h.emit(kind, p.seat, engine.Everyone, holdemDetail{Amount: n, To: p.street})
}

func (h *holdemHand) needs(p *holdemPlayer) bool {
	return p.canAct() && (!p.acted || p.street < h.currentBet)
}

// nextNeeding returns the next player after index i who has to act, or -1.
func (h *holdemHand) nextNeeding(i int) int {
	for k := 1; k <= len(h.players); k++ {
		j := (i + k) % len(h.players)
		if h.needs(h.players[j]) {
			return j
		}
	}
	return -1
}

func (h *holdemHand) toActSeat() (engine.SeatID, bool) {
	if h.toAct < 0 {
		return engine.NoSeat, false
	}
	return h.players[h.toAct].seat, true
}

type holdemLegal struct {
	fold, check  bool
	hasCall      bool
	call         int // the chips a call puts in, all of a short stack
	canRaise     bool
	minTo, maxTo int // a bet or raise is to a total for the street
}

func (h *holdemHand) legal() holdemLegal {
	if h.toAct < 0 {
		return holdemLegal{}
	}
	p := h.players[h.toAct]
	toCall := max(0, h.currentBet-p.street)
	l := holdemLegal{fold: toCall > 0, check: toCall == 0}
	if toCall > 0 {
		l.hasCall, l.call = true, min(toCall, p.stack)
	}
	// A raise needs chips beyond the call, the right to raise, and someone
	// left who could answer it. A player that has acted on this street has
	// the right again only when the bet has grown by a full raise since.
	others := slices.ContainsFunc(h.players, func(o *holdemPlayer) bool { return o != p && o.canAct() })
	reopened := !p.acted || h.currentBet-p.facedAt >= h.lastRaise
	if reopened && p.stack > toCall && others {
		l.canRaise = true
		l.maxTo = p.street + p.stack
		l.minTo = h.currentBet + h.lastRaise
		if h.currentBet == 0 {
			l.minTo = h.bb
		}
		if l.maxTo < l.minTo {
			l.minTo = l.maxTo
		}
	}
	return l
}

func (h *holdemHand) options() []engine.Option {
	l := h.legal()
	var out []engine.Option
	if l.fold {
		out = append(out, engine.Option{Kind: "fold"})
	}
	if l.check {
		out = append(out, engine.Option{Kind: "check"})
	}
	if l.hasCall {
		out = append(out, engine.Option{Kind: "call", Value: strconv.Itoa(l.call)})
	}
	if l.canRaise {
		kind := "raise"
		if h.currentBet == 0 {
			kind = "bet"
		}
		out = append(out, engine.Option{Kind: kind, Min: l.minTo, Max: l.maxTo})
	}
	return out
}

// act plays a move for the seat to act. A move the rules do not allow is
// refused with the reason and changes nothing.
func (h *holdemHand) act(m engine.Move) error {
	if h.toAct < 0 {
		return errors.New("nobody is to act")
	}
	l := h.legal()
	p := h.players[h.toAct]
	switch m.Kind {
	case "fold":
		if !l.fold {
			return errors.New("there is nothing to call, so check rather than fold")
		}
		p.folded = true
		h.emit("fold", p.seat, engine.Everyone, holdemDetail{To: p.street})
	case "check":
		if !l.check {
			return errors.New("there is a bet to call, so check is not allowed")
		}
		h.emit("check", p.seat, engine.Everyone, holdemDetail{To: p.street})
	case "call":
		if !l.hasCall {
			return errors.New("there is nothing to call")
		}
		if m.Value != "" && m.Value != strconv.Itoa(l.call) {
			return fmt.Errorf("a call is %d", l.call)
		}
		h.put(h.toAct, l.call, "call")
	case "bet", "raise":
		if !l.canRaise {
			return errors.New("a bet or raise is not allowed now")
		}
		if want := map[bool]string{true: "bet", false: "raise"}[h.currentBet == 0]; m.Kind != want {
			return fmt.Errorf("%s rather than %s", want, m.Kind)
		}
		to := m.Amount
		if to < l.minTo || to > l.maxTo {
			return fmt.Errorf("a %s must be to between %d and %d", m.Kind, l.minTo, l.maxTo)
		}
		// A full raise sets the size of the next one. A short all-in leaves
		// it, and each player that has acted answers it, raising again only
		// if the all-ins since it last acted add up to a full raise.
		if size := to - h.currentBet; size >= h.lastRaise {
			h.lastRaise = size
		}
		h.put(h.toAct, to-p.street, m.Kind)
		h.currentBet = to
	default:
		return errors.New("a move is fold, check, call, bet or raise")
	}
	p.acted, p.facedAt = true, h.currentBet
	live := 0
	for _, o := range h.players {
		if !o.folded {
			live++
		}
	}
	if live == 1 {
		return h.finish()
	}
	h.toAct = h.nextNeeding(h.toAct)
	if h.toAct < 0 {
		return h.endStreet()
	}
	return nil
}

func (h *holdemHand) deal() (cards.Card, error) { return h.deck.Deal() }

// endStreet ends a round of betting: the next street is dealt, the board is
// run out when nobody is left to bet, or the hand ends.
func (h *holdemHand) endStreet() error {
	for {
		if h.street == 3 {
			return h.finish()
		}
		h.street++
		for _, p := range h.players {
			p.street, p.acted, p.facedAt = 0, false, 0
		}
		h.currentBet, h.lastRaise = 0, h.bb
		if _, err := h.deal(); err != nil { // the burn card
			return err
		}
		n := 1
		if h.street == 1 {
			n = 3
		}
		var dealt []cards.Card
		for k := 0; k < n; k++ {
			c, err := h.deal()
			if err != nil {
				return err
			}
			dealt = append(dealt, c)
		}
		h.board = append(h.board, dealt...)
		h.emit(holdemStreets[h.street], engine.NoSeat, engine.Everyone, holdemDetail{Cards: cards.Strings(dealt)})
		canAct := 0
		for _, p := range h.players {
			if p.canAct() {
				canAct++
			}
		}
		if canAct < 2 {
			continue
		}
		// After the flop the first to act is the first seat after the button.
		h.toAct = h.nextNeeding(h.index(h.button))
		if h.toAct >= 0 {
			return nil
		}
	}
}

func (h *holdemHand) finish() error {
	h.toAct = -1
	var contenders []*holdemPlayer
	for _, p := range h.players {
		if !p.folded {
			contenders = append(contenders, p)
		}
	}
	if len(contenders) == 1 {
		w := contenders[0]
		pot := holdemPot{Amount: h.pot(), Winners: []engine.SeatID{w.seat}, Eligible: []engine.SeatID{w.seat}}
		w.stack += pot.Amount
		h.results = []holdemPot{pot}
		h.street = 4
		h.emit("pot", w.seat, engine.Everyone, holdemDetail{Pot: &pot, Street: "showdown"})
		h.close()
		return nil
	}
	h.showdown = true
	for len(h.board) < 5 {
		c, err := h.deal()
		if err != nil {
			return err
		}
		h.board = append(h.board, c)
	}
	values := map[engine.SeatID]HandValue{}
	for _, p := range contenders {
		values[p.seat] = BestHand(append(slices.Clone(p.hole), h.board...))
	}
	h.street = 4
	for _, p := range contenders {
		h.emit("show", p.seat, engine.Everyone, holdemDetail{Cards: cards.Strings(p.hole), Hand: values[p.seat].Describe()})
	}
	// One pot for each level of contribution, merged with the level below
	// when the same players may win it.
	var levels []int
	for _, p := range h.players {
		if p.total > 0 && !slices.Contains(levels, p.total) {
			levels = append(levels, p.total)
		}
	}
	slices.Sort(levels)
	type pot struct {
		amount   int
		eligible []*holdemPlayer
	}
	var pots []pot
	prev := 0
	for _, level := range levels {
		amount := 0
		for _, p := range h.players {
			amount += min(p.total, level) - min(p.total, prev)
		}
		var eligible []*holdemPlayer
		for _, p := range contenders {
			if p.total >= level {
				eligible = append(eligible, p)
			}
		}
		if len(eligible) == 0 {
			eligible = contenders
			if len(pots) > 0 {
				eligible = pots[len(pots)-1].eligible
			}
		}
		if len(pots) > 0 && slices.Equal(pots[len(pots)-1].eligible, eligible) {
			pots[len(pots)-1].amount += amount
		} else {
			pots = append(pots, pot{amount, eligible})
		}
		prev = level
	}
	bi := h.index(h.button)
	for _, pt := range pots {
		var best HandValue
		for i, p := range pt.eligible {
			if i == 0 || values[p.seat].Compare(best) > 0 {
				best = values[p.seat]
			}
		}
		// Winners in order from the seat after the button, for the odd chip.
		var winners []*holdemPlayer
		for k := 1; k <= len(h.players); k++ {
			p := h.players[(bi+k)%len(h.players)]
			if slices.Contains(pt.eligible, p) && values[p.seat].Compare(best) == 0 {
				winners = append(winners, p)
			}
		}
		share := pt.amount / len(winners)
		odd := pt.amount - share*len(winners)
		r := holdemPot{Amount: pt.amount, Hand: best.Describe()}
		for k, w := range winners {
			w.stack += share
			if k < odd {
				w.stack++
			}
			r.Winners = append(r.Winners, w.seat)
		}
		for _, p := range pt.eligible {
			r.Eligible = append(r.Eligible, p.seat)
		}
		h.results = append(h.results, r)
		h.emit("pot", engine.NoSeat, engine.Everyone, holdemDetail{Pot: &r})
	}
	h.close()
	return nil
}

// close writes the hand's stacks into the game carried to the next hand.
func (h *holdemHand) close() {
	if h.game.Stacks == nil {
		h.game.Stacks = map[engine.SeatID]int{}
	}
	for _, p := range h.players {
		h.game.Stacks[p.seat] = p.stack
	}
	h.game.Button = h.button
	h.game.Hands++
}

func (h *holdemHand) Turns() []engine.Turn {
	s, ok := h.toActSeat()
	if !ok {
		return nil
	}
	return []engine.Turn{{Seat: s, Hand: s, Options: h.options()}}
}

func (h *holdemHand) Apply(t engine.Turn, m engine.Move) ([]engine.Event, error) {
	s, ok := h.toActSeat()
	if !ok || t.Seat != s || t.Hand != s {
		return nil, engine.ErrNotYourTurn
	}
	current := engine.Turn{Seat: s, Hand: s, Options: h.options()}
	if err := current.Allows(m); err != nil {
		return nil, err
	}
	n := len(h.log)
	if err := h.act(m); err != nil {
		return nil, err
	}
	return slices.Clone(h.log[n:]), nil
}

// Canonical stores a call as just a call, since the hand knows what it
// calls.
func (h *holdemHand) Canonical(_ engine.Turn, m engine.Move) engine.Move {
	if m.Kind == "call" {
		return engine.Move{Kind: "call"}
	}
	return m
}

func (h *holdemHand) Fallback(engine.Turn) engine.Move {
	if h.legal().check {
		return engine.Move{Kind: "check"}
	}
	return engine.Move{Kind: "fold"}
}

// holdemSeatView is one seat as a viewer sees it.
type holdemSeatView struct {
	Seat     engine.SeatID `json:"seat"`
	Stack    int           `json:"stack"`
	Bet      int           `json:"bet"`
	Total    int           `json:"total"`
	Folded   bool          `json:"folded,omitempty"`
	AllIn    bool          `json:"allIn,omitempty"`
	Cards    []string      `json:"cards,omitempty"`
	HandName string        `json:"handName,omitempty"`
}

type holdemView struct {
	Street     string           `json:"street"`
	Button     engine.SeatID    `json:"button"`
	SmallBlind engine.SeatID    `json:"smallBlind"`
	BigBlind   engine.SeatID    `json:"bigBlind"`
	Blinds     [2]int           `json:"blinds"`
	Board      []string         `json:"board"`
	Pot        int              `json:"pot"`
	CurrentBet int              `json:"currentBet"`
	ToAct      engine.SeatID    `json:"toAct,omitempty"`
	Seats      []holdemSeatView `json:"seats"`
	Pots       []holdemPot      `json:"pots,omitempty"`
	Showdown   bool             `json:"showdown,omitempty"`
}

// View shows a seat its own cards, a watcher every seat's cards, and
// everyone the cards of the players still in at a showdown.
func (h *holdemHand) View(v engine.Viewer) json.RawMessage {
	out := holdemView{
		Street: holdemStreets[h.street], Button: h.button, SmallBlind: h.sbSeat, BigBlind: h.bbSeat,
		Blinds: [2]int{h.sb, h.bb}, Board: cards.Strings(h.board), Pot: h.pot(), CurrentBet: h.currentBet,
		Pots: h.results, Showdown: h.showdown,
	}
	if s, ok := h.toActSeat(); ok {
		out.ToAct = s
	}
	for _, p := range h.players {
		sv := holdemSeatView{Seat: p.seat, Stack: p.stack, Bet: p.street, Total: p.total, Folded: p.folded, AllIn: p.allIn}
		shown := h.over() && h.showdown && !p.folded
		if v.Watcher || (v.Seat != engine.NoSeat && v.Seat == p.seat) || shown {
			sv.Cards = cards.Strings(p.hole)
			if len(h.board) >= 3 {
				sv.HandName = BestHand(append(slices.Clone(p.hole), h.board...)).Describe()
			}
		}
		out.Seats = append(out.Seats, sv)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		panic(err) // a plain struct of strings and numbers always marshals
	}
	return raw
}

type holdemSummary struct {
	Board []string         `json:"board"`
	Pots  []holdemPot      `json:"pots"`
	Shown []holdemSeatView `json:"shown,omitempty"`
}

func (h *holdemHand) Result() (engine.Result, bool) {
	if !h.over() {
		return engine.Result{}, false
	}
	game, err := json.Marshal(h.game)
	if err != nil {
		panic(err) // a map of numbers always marshals
	}
	sum := holdemSummary{Board: cards.Strings(h.board), Pots: h.results}
	if h.showdown {
		for _, p := range h.players {
			if !p.folded {
				sum.Shown = append(sum.Shown, holdemSeatView{Seat: p.seat, Stack: p.stack, Cards: cards.Strings(p.hole),
					HandName: BestHand(append(slices.Clone(p.hole), h.board...)).Describe()})
			}
		}
	}
	summary, err := json.Marshal(sum)
	if err != nil {
		panic(err)
	}
	res := engine.Result{Game: game, Summary: summary}
	var seats []engine.SeatID
	for s := range h.game.Stacks {
		seats = append(seats, s)
	}
	slices.Sort(seats)
	for _, s := range seats {
		dealt := h.player(s) != nil
		res.Standings = append(res.Standings, engine.Standing{Seat: s, Score: h.game.Stacks[s], Dealt: dealt})
		if dealt && h.game.Stacks[s] > 0 {
			res.InPlay = append(res.InPlay, s)
		}
	}
	res.Over = len(res.InPlay) < 2
	if res.Over {
		// The player left with chips has won.
		res.Winners = slices.Clone(res.InPlay)
	}
	return res, true
}
