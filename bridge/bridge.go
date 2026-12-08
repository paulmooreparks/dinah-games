// Package bridge is Chicago bridge for four players, as Pagat.com describes
// it at https://www.pagat.com/auctionwhist/bridge.html. Chicago takes its
// auction, its play and its scores for each contract from the page's Rubber
// Bridge sections, and its own rules from the page's Chicago section. Each
// rule below gives the section it comes from.
//
// The deal (Rubber Bridge, "Deal"): each player is dealt 13 cards. Partners
// sit opposite each other, and play goes clockwise. The four positions are
// called North, East, South and West, and North and South are partners.
//
// The dealer and vulnerability (Chicago): a game is four deals. North deals
// the first, with neither side vulnerable. East deals the second, with
// North and South vulnerable. South deals the third, with East and West
// vulnerable. West deals the fourth, with both sides vulnerable.
//
// The auction (Rubber Bridge, "Bidding"): the dealer calls first, and the
// turn passes clockwise. A bid is a number of tricks over six, from one to
// seven, and a denomination, which ranks no trumps, spades, hearts,
// diamonds, clubs from highest to lowest. A bid must be higher than the
// last bid. A player may pass, may double the last bid when an opponent
// made it and it has not been doubled, and may redouble when the player's
// own side made it, an opponent doubled it, and it has not been redoubled.
// A new bid cancels any double and redouble. Once anyone has bid, three
// passes in a row end the auction. When all four players pass at the start,
// the deal is passed out, and the same dealer deals again (Chicago).
//
// The play (Rubber Bridge, "Bidding" and "The Play"): the player of the
// side that won the auction who first named its denomination is the
// declarer, and the declarer's partner is the dummy. The player on the
// declarer's left leads to the first trick. Immediately after that lead the
// dummy's cards are turned face up for everyone, and the declarer plays them
// as well as their own; the dummy takes no part in the play. Each player
// must follow the suit led when able and may play any card when not. A
// trick is won by the highest trump in it, or when it has none by the
// highest card of the suit led, and its winner leads to the next.
//
// The scores for a contract (Rubber Bridge, "Scoring"), which Score gives,
// are these. A contract made scores its tricks bid: 20 each in clubs or
// diamonds, 30 each in hearts or spades, and in no trumps 40 for the first
// and 30 for each after, doubled when the contract is doubled and four times
// over when it is redoubled. Overtricks score 20 or 30 each as the tricks
// bid do (30 in no trumps), or 100 each doubled and 200 each redoubled when
// not vulnerable, and 200 and 400 when vulnerable. A doubled contract made
// scores 50 more, and a redoubled one 100. A small slam, twelve tricks bid,
// scores 500 not vulnerable and 750 vulnerable; a grand slam, all thirteen,
// scores 1000 and 1500. A contract missed gives the defenders 50 for each
// undertrick, or 100 vulnerable. Doubled, the first undertrick costs 100
// and the second and third 200 each when not vulnerable, or 200 and then
// 300 each when vulnerable, and every one after the third costs 300.
// Redoubled undertricks cost twice as much as doubled ones.
//
// Chicago's own scoring (Chicago): the trick points of contracts made count
// toward game, and a side whose trick points reach 100 makes a game and
// scores a bonus of 300 when not vulnerable and 500 when vulnerable. Part
// scores are carried forward to later deals until one side makes a game. A
// side that makes a part score in the fourth deal that does not complete a
// game scores 100 more, and there is no bonus for a part score in an
// earlier deal. Every point counts in the total, and after the fourth deal
// the side with the higher total wins.
//
// Six decisions are our own, where Pagat says nothing.
//
//  1. A passed-out deal does not count as one of the four. The same dealer
//     deals again, with the same vulnerability.
//  2. Honours are not scored. The Chicago section does not mention them.
//  3. When either side makes a game, both sides' part scores are cleared,
//     as the new line drawn under the scores in rubber bridge implies.
//     Pagat's example shows only the other side's being cleared.
//  4. When the totals are level after the fourth deal, the two sides share
//     the win, as level scores do at the engine's hand limit.
//  5. The positions are fixed for the game, in seat order from North, and a
//     player who joins takes the lowest free position, as in Spades. Pagat
//     says nothing of changing partners.
//  6. A table's default hand limit is 20 deals, and every deal counts
//     toward it, passed-out deals included, so that a table whose players
//     always pass still ends. An ordinary game never reaches it.
//
// Partners may not convey information to each other by talking, only by
// their choice of calls and cards (Pagat, "Partnership agreement and
// conventions"). The model's prompt says that partners may not describe or
// hint at their hands in table talk, and every description of a turn
// repeats it.
package bridge

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
)

// Rules is Chicago bridge for four players.
type Rules struct{}

func (Rules) Name() string          { return "Bridge" }
func (Rules) SeatRange() (int, int) { return 4, 4 }
func (Rules) DefaultHandLimit() int { return DefaultHandLimit }
func (Rules) Prompt() string        { return prompt }

// DefaultHandLimit is our own decision: 20 deals, passed-out deals
// included, so that a table whose players always pass still ends.
const DefaultHandLimit = 20

// Deals is the number of scored deals in a game of Chicago.
const Deals = 4

// MaxHands bounds the deals a saved game may have dealt, passed-out deals
// included, far above any hand limit a table may have.
const MaxHands = 1_000_000

// maxSeat is the highest seat number a table gives.
const maxSeat = engine.SeatID(engine.MaxSeatsEver)

// MaxDealPoints is the most one deal can add to a side's total: seven no
// trumps redoubled, vulnerable, and defeated by all thirteen tricks, which
// costs the declarer 7,600. A made contract scores at most 2,980 with its
// game bonus. TestTheDealBoundCoversEveryContract checks the bound against
// every contract and result Score allows.
const MaxDealPoints = 7600

const prompt = "The game is Chicago bridge for four players, as Pagat.com describes it. Partners sit opposite each other, North with South and East with West, and play goes clockwise. " +
	"A game is four deals. North deals first with neither side vulnerable; East deals second with North and South vulnerable; South deals third with East and West vulnerable; West deals fourth with both sides vulnerable. " +
	"Each player is dealt 13 cards. The dealer calls first. A bid is a number of tricks over six, from 1 to 7, and a denomination: no trumps, spades, hearts, diamonds and clubs, highest first. Each bid must be higher than the last. " +
	"You may also pass, double the last bid when an opponent made it and it is not doubled, or redouble when your side made it and an opponent doubled it. Once anyone has bid, three passes in a row end the auction. If all four pass at the start, the same dealer deals again. " +
	"The player of the side that won the auction who first named its denomination is the declarer, and the declarer's partner is the dummy. The player on the declarer's left leads first. After that lead the dummy's hand is shown to everyone, and the declarer plays it; the dummy takes no part. " +
	"You must follow the suit led if you can; if you cannot, you may play any card. A trick is won by the highest trump in it, or by the highest card of the suit led, and its winner leads next. " +
	"A contract made scores 20 a trick bid in clubs or diamonds, 30 in hearts or spades, and in no trumps 40 for the first and 30 for each after; doubling doubles this and redoubling quadruples it. " +
	"Overtricks score 20 or 30 each undoubled, and doubled 100 each, or 200 vulnerable, and twice that redoubled. Making a doubled contract scores 50 more, and a redoubled one 100. A small slam scores 500, or 750 vulnerable, and a grand slam 1000, or 1500. " +
	"A contract missed gives the defenders 50 an undertrick, or 100 vulnerable. Doubled, the first undertrick costs 100, the second and third 200 each and the rest 300 each, or vulnerable 200 and then 300 each; redoubled undertricks cost twice that. " +
	"Trick points bid and made count toward game, and part scores carry from deal to deal. A side whose trick points reach 100 makes a game and scores 300, or 500 vulnerable, and both sides' part scores are then cleared. A part score made on the fourth deal that does not complete a game scores 100 more. " +
	"After the fourth deal the side with the higher total wins. " +
	"Talk at the table is part of the game, but in Bridge partners may not describe their hands to each other in what they say, nor hint at them. " +
	"The auction is the way to share information about a hand, and the cards you play may carry it too; nothing you say may."

// Strain is a bid's denomination.
type Strain int

const (
	Clubs Strain = iota
	Diamonds
	Hearts
	Spades
	NoTrumps
)

var strainNames = [...]string{"C", "D", "H", "S", "NT"}

// trumpSuit is each strain's trump suit, or 0 for no trumps.
var trumpSuit = [...]byte{'c', 'd', 'h', 's', 0}

// BidName writes a bid as it is offered and stored, such as 1C, 4S or 3NT.
func BidName(level int, s Strain) string { return strconv.Itoa(level) + strainNames[s] }

// parseBid reads a bid written by BidName.
func parseBid(v string) (int, Strain, error) {
	if len(v) < 2 || v[0] < '1' || v[0] > '7' {
		return 0, 0, fmt.Errorf("%q is not a bid", v)
	}
	for s, name := range strainNames {
		if v[1:] == name {
			return int(v[0] - '0'), Strain(s), nil
		}
	}
	return 0, 0, fmt.Errorf("%q is not a bid", v)
}

// Contract is the final bid of an auction.
type Contract struct {
	Level   int    `json:"level"`   // tricks over six, from 1 to 7
	Strain  Strain `json:"strain"`  // the denomination
	Doubled int    `json:"doubled"` // 0, 1 when doubled, 2 when redoubled
}

func (c Contract) String() string {
	return BidName(c.Level, c.Strain) + strings.Repeat("X", c.Doubled)
}

// higher reports whether a bid is higher than the contract so far.
func (c Contract) higher(level int, s Strain) bool {
	return level > c.Level || (level == c.Level && s > c.Strain)
}

// Result is how a contract came out, scored as Pagat's Rubber Bridge
// section scores it, before Chicago's game and part-score bonuses.
type Result struct {
	Made        bool `json:"made"`
	Below       int  `json:"below"`       // the tricks bid, to the declaring side, counting toward game
	Overtricks  int  `json:"overtricks"`  // to the declaring side
	Insult      int  `json:"insult"`      // for making a doubled or redoubled contract
	Slam        int  `json:"slam"`        // the slam bonus
	Undertricks int  `json:"undertricks"` // to the defenders
}

// Score scores a contract that took the given number of tricks, out of 13,
// for a declaring side that is vulnerable or not. This is the one place the
// scores for a contract live.
func Score(c Contract, tricks int, vulnerable bool) Result {
	need := c.Level + 6
	if tricks < need {
		return Result{Undertricks: undertricks(need-tricks, c.Doubled, vulnerable)}
	}
	r := Result{Made: true, Below: trickPoints(c.Level, c.Strain) << c.Doubled}
	over := tricks - need
	switch c.Doubled {
	case 0:
		each := 30
		if c.Strain == Clubs || c.Strain == Diamonds {
			each = 20
		}
		r.Overtricks = over * each
	default:
		each := 100
		if vulnerable {
			each = 200
		}
		r.Overtricks = over * each << (c.Doubled - 1)
		r.Insult = 50 << (c.Doubled - 1)
	}
	switch c.Level {
	case 6:
		r.Slam = pick(vulnerable, 750, 500)
	case 7:
		r.Slam = pick(vulnerable, 1500, 1000)
	}
	return r
}

func pick(vulnerable bool, yes, no int) int {
	if vulnerable {
		return yes
	}
	return no
}

// trickPoints is what the tricks bid score undoubled.
func trickPoints(level int, s Strain) int {
	switch s {
	case Clubs, Diamonds:
		return 20 * level
	case Hearts, Spades:
		return 30 * level
	}
	return 40 + 30*(level-1)
}

// undertricks is what a contract missed by n tricks costs.
func undertricks(n, doubled int, vulnerable bool) int {
	if doubled == 0 {
		return n * pick(vulnerable, 100, 50)
	}
	total := 0
	for i := 1; i <= n; i++ {
		switch {
		case i == 1:
			total += pick(vulnerable, 200, 100)
		case i <= 3:
			total += pick(vulnerable, 300, 200)
		default:
			total += 300
		}
	}
	return total << (doubled - 1)
}

// Vulnerable gives each side's vulnerability, North and South first, on
// the scored deal numbered from 0 to 3.
func Vulnerable(deal int) [2]bool {
	return [...][2]bool{{false, false}, {true, false}, {false, true}, {true, true}}[deal]
}

// game is the state Chicago carries from one deal to the next. The four
// positions are fixed for the game, North, East, South and West in that
// order; North and South are side 0 and East and West side 1. A player who
// leaves frees a position, and one who joins takes the lowest free position
// and plays for its side, with the side's scores as they stand.
type game struct {
	Seats  [4]engine.SeatID  `json:"seats"`  // the seat at each position, or 0 when it is free
	Deal   int               `json:"deal"`   // scored deals so far, from 0 to 4
	Hands  int               `json:"hands"`  // deals dealt, passed-out deals included
	Below  [2]int            `json:"below"`  // part scores carried toward game
	Totals [2]int            `json:"totals"` // every point each side has scored
	Left   []engine.Standing `json:"left,omitempty"`
}

func side(p int) int { return p % 2 }

// checkGame checks a carried game, which comes from a saved document,
// before anything is done with it.
func checkGame(g game) error {
	if g.Deal < 0 || g.Deal > Deals || g.Hands < g.Deal || g.Hands >= MaxHands {
		return fmt.Errorf("reading the game: the deal or hand count is out of range")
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
	high := g.Deal * MaxDealPoints
	for s := 0; s < 2; s++ {
		if g.Totals[s] < 0 || g.Totals[s] > high {
			return fmt.Errorf("reading the game: a total of %d is more than %d deals could make", g.Totals[s], g.Deal)
		}
		if g.Below[s] < 0 || g.Below[s] >= 100 || g.Below[s] > g.Totals[s] {
			return fmt.Errorf("reading the game: a part score is out of range")
		}
	}
	for _, l := range g.Left {
		if l.Seat < 1 || l.Seat > maxSeat || l.Score < 0 || l.Score > high {
			return fmt.Errorf("reading the game: a seat that left is not valid")
		}
	}
	return nil
}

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
			return pos, fmt.Errorf("Bridge seats four players at once")
		}
		pos[free] = s
	}
	if slices.Contains(pos[:], 0) {
		return pos, fmt.Errorf("%w: Bridge needs four players and has %d", engine.ErrNeedPlayers, len(seats))
	}
	return pos, nil
}

// Deal deals the next deal of the game: the first of a new game, the next
// scored deal, or a passed-out deal again, by the same dealer.
func (r Rules) Deal(raw json.RawMessage, seats []engine.SeatID, seed engine.Seed) (engine.Hand, []engine.Event, error) {
	var g game
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &g); err != nil {
			return nil, nil, fmt.Errorf("reading the game: %w", err)
		}
	}
	if err := checkGame(g); err != nil {
		return nil, nil, err
	}
	if g.Deal == Deals {
		return nil, nil, fmt.Errorf("%w: the four deals have been played", engine.ErrGameOver)
	}
	pos, err := place(g, seats)
	if err != nil {
		return nil, nil, err
	}
	// A seat that left keeps its place in the standings, with its side's
	// total when it left.
	for p, s := range g.Seats {
		if s != 0 && pos[p] != s {
			g.Left = append(g.Left, engine.Standing{Seat: s, Score: g.Totals[side(p)]})
		}
	}
	g.Seats = pos
	return newHand(g, cards.NewDeck(seed))
}

const (
	auction = iota
	playing
	done
)

type call struct {
	Pos    int
	Kind   string // pass, double, redouble or bid
	Level  int
	Strain Strain
}

func (c call) String() string {
	if c.Kind == "bid" {
		return BidName(c.Level, c.Strain)
	}
	return c.Kind
}

type play struct {
	pos  int
	card cards.Card
}

type hand struct {
	game     game
	dealer   int
	vul      [2]bool
	hands    [4][]cards.Card
	phase    int
	turn     int // the position to call, or whose cards are played next
	calls    []call
	contract Contract
	bidder   int       // the position of the last bid, or -1
	named    [2][5]int // the first position of each side to name each strain, plus one
	passes   int       // passes in a row
	declarer int       // the declarer's position, once the auction is over
	exposed  bool      // the dummy's hand is face up
	trick    []play
	won      [2]int // tricks won by each side
	tricks   int
	log      []engine.Event
	result   summary
}

func newHand(g game, deck *cards.Deck) (*hand, []engine.Event, error) {
	h := &hand{game: g, dealer: g.Deal, vul: Vulnerable(g.Deal), bidder: -1, declarer: -1}
	// One card at a time, clockwise from the dealer's left.
	for k := 0; k < 52; k++ {
		c, err := deck.Deal()
		if err != nil {
			return nil, nil, err
		}
		p := (h.dealer + 1 + k) % 4
		h.hands[p] = append(h.hands[p], c)
	}
	for p := range h.hands {
		sortHand(h.hands[p])
	}
	h.emit("dealer", h.seat(h.dealer), engine.Everyone, map[string]any{"deal": g.Deal + 1, "vulnerable": h.vul})
	for p, cs := range h.hands {
		h.emit("hand", h.seat(p), engine.OnlySeats(h.seat(p)), map[string]any{"cards": cards.Strings(cs)})
	}
	h.turn = h.dealer
	return h, slices.Clone(h.log), nil
}

// sortHand orders a hand by suit, spades, hearts, clubs, diamonds, so that
// the colours alternate, then by rank, high first.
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

func (h *hand) dummy() int { return (h.declarer + 2) % 4 }

// decider is the position that decides for the cards at position p: the
// declarer for the dummy, and each other player for their own.
func (h *hand) decider(p int) int {
	if h.phase == playing && p == h.dummy() {
		return h.declarer
	}
	return p
}

// legalCalls gives the calls the position to call may make.
func (h *hand) legalCalls() []engine.Option {
	opts := []engine.Option{{Kind: "pass"}}
	if h.bidder >= 0 && side(h.bidder) != side(h.turn) && h.contract.Doubled == 0 {
		opts = append(opts, engine.Option{Kind: "double"})
	}
	if h.bidder >= 0 && side(h.bidder) == side(h.turn) && h.contract.Doubled == 1 {
		opts = append(opts, engine.Option{Kind: "redouble"})
	}
	for level := 1; level <= 7; level++ {
		for s := Clubs; s <= NoTrumps; s++ {
			if h.bidder < 0 || h.contract.higher(level, s) {
				opts = append(opts, engine.Option{Kind: "bid", Value: BidName(level, s)})
			}
		}
	}
	return opts
}

// legal returns the cards that may be played from the hand at p.
func (h *hand) legal(p int) []cards.Card {
	held := h.hands[p]
	if len(h.trick) > 0 {
		led := h.trick[0].card.Suit
		if slices.ContainsFunc(held, func(c cards.Card) bool { return c.Suit == led }) {
			return slices.DeleteFunc(slices.Clone(held), func(c cards.Card) bool { return c.Suit != led })
		}
	}
	return slices.Clone(held)
}

func (h *hand) Turns() []engine.Turn {
	switch h.phase {
	case auction:
		s := h.seat(h.turn)
		return []engine.Turn{{Seat: s, Hand: s, Options: h.legalCalls()}}
	case playing:
		var opts []engine.Option
		for _, c := range h.legal(h.turn) {
			opts = append(opts, engine.Option{Kind: "play", Value: c.String()})
		}
		return []engine.Turn{{Seat: h.seat(h.decider(h.turn)), Hand: h.seat(h.turn), Options: opts}}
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
	if h.phase == auction {
		if err := h.call(m); err != nil {
			return nil, err
		}
	} else if err := h.play(m); err != nil {
		return nil, err
	}
	return slices.Clone(h.log[n:]), nil
}

func (h *hand) call(m engine.Move) error {
	c := call{Pos: h.turn, Kind: m.Kind}
	switch m.Kind {
	case "pass":
		h.passes++
	case "double":
		h.contract.Doubled, h.passes = 1, 0
	case "redouble":
		h.contract.Doubled, h.passes = 2, 0
	case "bid":
		level, s, err := parseBid(m.Value)
		if err != nil {
			return err
		}
		c.Level, c.Strain = level, s
		h.contract = Contract{Level: level, Strain: s}
		h.bidder, h.passes = h.turn, 0
		if h.named[side(h.turn)][s] == 0 {
			h.named[side(h.turn)][s] = h.turn + 1
		}
	}
	h.calls = append(h.calls, c)
	h.emit("call", h.seat(h.turn), engine.Everyone, map[string]string{"call": c.String()})
	h.turn = (h.turn + 1) % 4
	switch {
	case h.bidder < 0 && h.passes == 4:
		h.passOut()
	case h.bidder >= 0 && h.passes == 3:
		h.declarer = h.named[side(h.bidder)][h.contract.Strain] - 1
		h.phase = playing
		h.turn = (h.declarer + 1) % 4
		h.emit("contract", h.seat(h.declarer), engine.Everyone, map[string]any{
			"contract": h.contract.String(), "declarer": h.seat(h.declarer), "dummy": h.seat(h.dummy())})
	}
	return nil
}

func (h *hand) play(m engine.Move) error {
	c, err := cards.ParseCard(m.Value)
	if err != nil {
		return err
	}
	p := h.turn
	h.hands[p] = slices.DeleteFunc(h.hands[p], func(x cards.Card) bool { return x == c })
	h.trick = append(h.trick, play{p, c})
	h.emit("play", h.seat(p), engine.Everyone, map[string]string{"card": c.String()})
	if !h.exposed {
		// The opening lead has been made: the dummy's hand is turned face up.
		h.exposed = true
		d := h.dummy()
		h.emit("dummy", h.seat(d), engine.Everyone, map[string]any{"cards": cards.Strings(h.hands[d])})
	}
	h.turn = (p + 1) % 4
	if len(h.trick) < 4 {
		return nil
	}
	tc := make([]cards.Card, 4)
	for i, pl := range h.trick {
		tc[i] = pl.card
	}
	w := h.trick[Winner(tc, trumpSuit[h.contract.Strain])].pos
	h.won[side(w)]++
	h.tricks++
	h.emit("trick", h.seat(w), engine.Everyone, map[string]any{"cards": cards.Strings(tc), "number": h.tricks})
	h.trick = nil
	h.turn = w
	if h.tricks == 13 {
		h.finish()
	}
	return nil
}

// Winner returns the index, in play order, of the card that wins a trick:
// the highest trump if there is one, and otherwise the highest card of the
// suit led. trump is 0 in no trumps.
func Winner(trick []cards.Card, trump byte) int {
	best := 0
	for i, c := range trick[1:] {
		b := trick[best]
		switch {
		case c.Suit == b.Suit && c.Rank > b.Rank:
			best = i + 1
		case trump != 0 && c.Suit == trump && b.Suit != trump:
			best = i + 1
		}
	}
	return best
}

// summary is what everyone may see of a deal's end.
type summary struct {
	Deal       int              `json:"deal"` // the scored deal's number, 1 to 4, or 0 when passed out
	PassedOut  bool             `json:"passedOut,omitempty"`
	Contract   string           `json:"contract,omitempty"`
	Declarer   engine.SeatID    `json:"declarer,omitempty"`
	Tricks     int              `json:"tricks"` // won by the declaring side
	Score      Result           `json:"score"`
	GameBonus  int              `json:"gameBonus,omitempty"`
	PartBonus  int              `json:"partScoreBonus,omitempty"`
	Below      [2]int           `json:"below"`
	Totals     [2]int           `json:"totals"`
	Vulnerable [2]bool          `json:"vulnerable"`
	Seats      [4]engine.SeatID `json:"seats"`
	Over       bool             `json:"over,omitempty"`
}

func (h *hand) passOut() {
	h.phase = done
	h.game.Hands = checkedAdd(h.game.Hands, 1)
	h.result = summary{PassedOut: true, Below: h.game.Below, Totals: h.game.Totals, Vulnerable: h.vul, Seats: h.game.Seats}
	h.emit("passed-out", engine.NoSeat, engine.Everyone, h.result)
}

func (h *hand) finish() {
	h.phase = done
	ds := side(h.declarer)
	sum := summary{Deal: h.game.Deal + 1, Contract: h.contract.String(), Declarer: h.seat(h.declarer), Tricks: h.won[ds], Vulnerable: h.vul, Seats: h.game.Seats}
	sum.Score = Score(h.contract, h.won[ds], h.vul[ds])
	sum.GameBonus, sum.PartBonus = h.game.record(ds, sum.Score, h.vul[ds], h.game.Deal)
	h.game.Deal++
	h.game.Hands = checkedAdd(h.game.Hands, 1)
	sum.Below, sum.Totals, sum.Over = h.game.Below, h.game.Totals, h.game.Deal == Deals
	h.result = sum
	h.emit("score", engine.NoSeat, engine.Everyone, sum)
}

// record adds a scored deal to the game under Chicago's rules, for the
// declaring side, and returns the game bonus and part-score bonus it won.
// deal is the scored deal's number from 0 to 3.
func (g *game) record(declaring int, r Result, vulnerable bool, deal int) (gameBonus, partBonus int) {
	if !r.Made {
		g.Totals[1-declaring] = checkedAdd(g.Totals[1-declaring], r.Undertricks)
		return 0, 0
	}
	points := r.Below + r.Overtricks + r.Insult + r.Slam
	g.Below[declaring] = checkedAdd(g.Below[declaring], r.Below)
	switch {
	case g.Below[declaring] >= 100:
		// A game: its bonus, and a new line under both sides' part scores.
		gameBonus = pick(vulnerable, 500, 300)
		g.Below = [2]int{}
	case deal == Deals-1:
		partBonus = 100
	}
	g.Totals[declaring] = checkedAdd(g.Totals[declaring], points+gameBonus+partBonus)
	return gameBonus, partBonus
}

// Fallback passes in the auction, and plays the lowest card it may.
func (h *hand) Fallback(t engine.Turn) engine.Move {
	if h.phase == auction {
		return engine.Move{Kind: "pass"}
	}
	legal := h.legal(h.turn)
	low := legal[0]
	for _, c := range legal[1:] {
		if c.Rank < low.Rank {
			low = c
		}
	}
	return engine.Move{Kind: "play", Value: low.String()}
}

type seatView struct {
	Seat     engine.SeatID `json:"seat"`
	Position string        `json:"position"`
	Cards    []string      `json:"cards,omitempty"`
	Held     int           `json:"held"`
}

type callView struct {
	Seat engine.SeatID `json:"seat"`
	Call string        `json:"call"`
}

type view struct {
	Deal        int                 `json:"deal"` // the scored deal being played, 1 to 4
	Dealer      engine.SeatID       `json:"dealer"`
	Vulnerable  [2]bool             `json:"vulnerable"`
	Phase       string              `json:"phase"`
	Turn        engine.SeatID       `json:"turn,omitempty"`        // the seat that decides
	PlayingFrom engine.SeatID       `json:"playingFrom,omitempty"` // the hand played from, when it is the dummy's
	Seats       []seatView          `json:"seats"`
	Calls       []callView          `json:"calls"`
	Contract    string              `json:"contract,omitempty"`
	Declarer    engine.SeatID       `json:"declarer,omitempty"`
	Dummy       engine.SeatID       `json:"dummy,omitempty"`
	Trick       []string            `json:"trick"`
	TrickBy     []engine.SeatID     `json:"trickBy"`
	Tricks      [2]int              `json:"tricks"`
	Below       [2]int              `json:"below"`
	Totals      [2]int              `json:"totals"`
	Sides       [2][2]engine.SeatID `json:"sides"`
	PassedOut   bool                `json:"passedOut,omitempty"`
}

var positionNames = [...]string{"North", "East", "South", "West"}

// View shows a seat its own cards, and once the opening lead is made the
// dummy's, which everyone sees then. Before the opening lead no seat sees
// any hand but its own, its partner's and the dummy's included. A watcher
// sees every hand.
func (h *hand) View(v engine.Viewer) json.RawMessage {
	out := view{Deal: h.game.Deal + 1, Dealer: h.seat(h.dealer), Vulnerable: h.vul,
		Phase: [...]string{"auction", "play", "over"}[h.phase], Calls: []callView{}, Trick: []string{}, TrickBy: []engine.SeatID{},
		Tricks: h.won, Below: h.game.Below, Totals: h.game.Totals, PassedOut: h.result.PassedOut,
		Sides: [2][2]engine.SeatID{{h.seat(0), h.seat(2)}, {h.seat(1), h.seat(3)}}}
	if h.phase != done {
		out.Turn = h.seat(h.decider(h.turn))
		if h.decider(h.turn) != h.turn {
			out.PlayingFrom = h.seat(h.turn)
		}
	}
	if h.declarer >= 0 {
		out.Contract, out.Declarer, out.Dummy = h.contract.String(), h.seat(h.declarer), h.seat(h.dummy())
	}
	for p := 0; p < 4; p++ {
		sv := seatView{Seat: h.seat(p), Position: positionNames[p], Held: len(h.hands[p])}
		if v.Watcher || v.Seat == h.seat(p) || (h.exposed && p == h.dummy()) {
			sv.Cards = cards.Strings(h.hands[p])
		}
		out.Seats = append(out.Seats, sv)
	}
	for _, c := range h.calls {
		out.Calls = append(out.Calls, callView{h.seat(c.Pos), c.String()})
	}
	for _, pl := range h.trick {
		out.Trick = append(out.Trick, pl.card.String())
		out.TrickBy = append(out.TrickBy, h.seat(pl.pos))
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
	res := engine.Result{Game: g, Summary: sum, Over: h.game.Deal == Deals, InPlay: slices.Clone(h.game.Seats[:])}
	for p, s := range h.game.Seats {
		res.Standings = append(res.Standings, engine.Standing{Seat: s, Score: h.game.Totals[side(p)], Dealt: true})
	}
	res.Standings = append(res.Standings, h.game.Left...)
	if res.Over {
		// The side with the higher total wins; level totals share the win.
		t := h.game.Totals
		for s := 0; s < 2; s++ {
			if t[s] >= t[1-s] {
				res.Winners = append(res.Winners, h.game.Seats[s], h.game.Seats[s+2])
			}
		}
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
		panic("bridge: a score or count overflowed")
	}
	return c
}
