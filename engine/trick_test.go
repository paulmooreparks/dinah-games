package engine_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/paulmooreparks/dinah-games/cards"
	"github.com/paulmooreparks/dinah-games/engine"
)

// trickGame is a small trick-taking game used only by the tests, to prove
// that the table needs no change for partnerships, bidding and a dummy
// (plan G3). Four seats play as two partnerships, the first and third
// seats against the second and fourth. Each is dealt cardsEach cards. Each
// seat in turn bids a number of tricks or passes, and the highest bid
// makes its seat the declarer. The declarer's partner is the dummy: after
// the opening lead its hand is shown to everyone and the declarer plays it.
// A player must follow the suit led when it can, and the highest card of
// the suit led wins the trick. The declaring side scores its bid when it
// makes it.
type trickGame struct{ cardsEach int }

type trickState struct {
	Scores map[engine.SeatID]int `json:"scores"`
	Dealer engine.SeatID         `json:"dealer"`
}

func (g trickGame) Name() string          { return "test trick game" }
func (g trickGame) SeatRange() (int, int) { return 4, 4 }
func (g trickGame) Prompt() string        { return "A test game." }

func (g trickGame) Partnerships(seats []engine.SeatID) [][]engine.SeatID {
	s := slices.Clone(seats)
	slices.Sort(s)
	return [][]engine.SeatID{{s[0], s[2]}, {s[1], s[3]}}
}

func (g trickGame) Deal(game json.RawMessage, seats []engine.SeatID, seed engine.Seed) (engine.Hand, []engine.Event, error) {
	if len(seats) != 4 {
		return nil, nil, fmt.Errorf("%w: the trick game needs four seats", engine.ErrNeedPlayers)
	}
	st := trickState{Scores: map[engine.SeatID]int{}}
	if len(game) > 0 {
		if err := json.Unmarshal(game, &st); err != nil {
			return nil, nil, err
		}
	}
	order := slices.Clone(seats)
	slices.Sort(order)
	for _, s := range order {
		if _, ok := st.Scores[s]; !ok {
			st.Scores[s] = 0
		}
	}
	h := &trickHand{rules: g, order: order, state: st, hands: map[engine.SeatID][]cards.Card{}, partners: g.Partnerships(order), tricks: map[engine.SeatID]int{}}
	h.dealer = order[(slices.Index(order, st.Dealer)+1)%4]
	deck := cards.NewDeck(seed)
	var events []engine.Event
	for _, s := range h.seatsFrom(h.dealer) {
		for k := 0; k < g.cardsEach; k++ {
			c, err := deck.Deal()
			if err != nil {
				return nil, nil, err
			}
			h.hands[s] = append(h.hands[s], c)
		}
		events = append(events, trickEvent("deal", s, engine.OnlySeats(s), cards.Strings(h.hands[s])))
	}
	h.turn = h.next(h.dealer)
	h.log = events
	return h, events, nil
}

func trickEvent(kind string, seat engine.SeatID, a engine.Audience, detail any) engine.Event {
	raw, _ := json.Marshal(detail)
	return engine.Event{Kind: kind, Seat: seat, Audience: a, Detail: raw}
}

type trickHand struct {
	rules     trickGame
	order     []engine.SeatID
	partners  [][]engine.SeatID
	state     trickState
	dealer    engine.SeatID
	hands     map[engine.SeatID][]cards.Card
	turn      engine.SeatID // whose hand is to play or bid
	bids      []int         // -1 for a pass, in order from the seat after the dealer
	declarer  engine.SeatID
	contract  int
	trick     []cards.Card
	trickBy   []engine.SeatID
	leadMade  bool
	tricks    map[engine.SeatID]int
	done      bool
	log       []engine.Event
	gameAfter json.RawMessage
}

func (h *trickHand) next(s engine.SeatID) engine.SeatID {
	return h.order[(slices.Index(h.order, s)+1)%4]
}

func (h *trickHand) seatsFrom(s engine.SeatID) []engine.SeatID {
	out := []engine.SeatID{}
	for k := 1; k <= 4; k++ {
		out = append(out, h.order[(slices.Index(h.order, s)+k)%4])
	}
	return out
}

func (h *trickHand) partnerOf(s engine.SeatID) engine.SeatID {
	for _, p := range h.partners {
		if p[0] == s {
			return p[1]
		}
		if p[1] == s {
			return p[0]
		}
	}
	return engine.NoSeat
}

func (h *trickHand) bidding() bool        { return h.declarer == engine.NoSeat }
func (h *trickHand) dummy() engine.SeatID { return h.partnerOf(h.declarer) }

func (h *trickHand) highBid() int {
	best := 0
	for _, b := range h.bids {
		best = max(best, b)
	}
	return best
}

func (h *trickHand) Turns() []engine.Turn {
	if h.done {
		return nil
	}
	if h.bidding() {
		var opts []engine.Option
		opts = append(opts, engine.Option{Kind: "pass"})
		if hb := h.highBid(); hb < h.rules.cardsEach {
			opts = append(opts, engine.Option{Kind: "bid", Min: hb + 1, Max: h.rules.cardsEach})
		}
		return []engine.Turn{{Seat: h.turn, Hand: h.turn, Options: opts}}
	}
	decider := h.turn
	if h.turn == h.dummy() {
		decider = h.declarer
	}
	held := h.hands[h.turn]
	var opts []engine.Option
	for _, c := range held {
		if len(h.trick) > 0 && c.Suit != h.trick[0].Suit && slices.ContainsFunc(held, func(x cards.Card) bool { return x.Suit == h.trick[0].Suit }) {
			continue
		}
		opts = append(opts, engine.Option{Kind: "play", Value: c.String()})
	}
	return []engine.Turn{{Seat: decider, Hand: h.turn, Options: opts}}
}

func (h *trickHand) Apply(t engine.Turn, m engine.Move) ([]engine.Event, error) {
	turns := h.Turns()
	if len(turns) == 0 || turns[0].Seat != t.Seat || turns[0].Hand != t.Hand {
		return nil, engine.ErrNotYourTurn
	}
	if err := turns[0].Allows(m); err != nil {
		return nil, err
	}
	n := len(h.log)
	if h.bidding() {
		bid := -1
		if m.Kind == "bid" {
			bid = m.Amount
		}
		h.bids = append(h.bids, bid)
		h.log = append(h.log, trickEvent(m.Kind, h.turn, engine.Everyone, map[string]int{"bid": bid}))
		h.turn = h.next(h.turn)
		if len(h.bids) == 4 {
			h.finishBidding()
		}
		return slices.Clone(h.log[n:]), nil
	}
	c, _ := cards.ParseCard(m.Value)
	h.hands[h.turn] = slices.DeleteFunc(h.hands[h.turn], func(x cards.Card) bool { return x == c })
	h.trick = append(h.trick, c)
	h.trickBy = append(h.trickBy, h.turn)
	h.log = append(h.log, trickEvent("play", h.turn, engine.Everyone, map[string]string{"card": c.String()}))
	if !h.leadMade {
		h.leadMade = true
		d := h.dummy()
		h.log = append(h.log, trickEvent("dummy", d, engine.Everyone, cards.Strings(h.hands[d])))
	}
	h.turn = h.next(h.turn)
	if len(h.trick) == 4 {
		win := 0
		for i, x := range h.trick {
			if x.Suit == h.trick[0].Suit && x.Rank > h.trick[win].Rank {
				win = i
			}
		}
		w := h.trickBy[win]
		h.tricks[w]++
		h.log = append(h.log, trickEvent("trick", w, engine.Everyone, cards.Strings(h.trick)))
		h.trick, h.trickBy = nil, nil
		h.turn = w
		if len(h.hands[w]) == 0 {
			h.finish()
		}
	}
	return slices.Clone(h.log[n:]), nil
}

func (h *trickHand) finishBidding() {
	hb := h.highBid()
	if hb == 0 {
		// Everyone passed: the hand is thrown in and the deal moves on.
		h.log = append(h.log, trickEvent("thrown-in", engine.NoSeat, engine.Everyone, nil))
		h.finish()
		return
	}
	for i, b := range h.bids {
		if b == hb {
			h.declarer = h.seatsFrom(h.dealer)[i]
			break
		}
	}
	h.contract = hb
	// The declaring partnership notes its contract to itself, so that an
	// event tagged for a partnership is exercised.
	h.log = append(h.log, trickEvent("contract", h.declarer, engine.Everyone, map[string]int{"tricks": hb}))
	h.log = append(h.log, trickEvent("partners-note", h.declarer, engine.OnlySeats(h.declarer, h.dummy()), map[string]string{"note": "secret-plan"}))
	h.turn = h.next(h.declarer)
}

func (h *trickHand) finish() {
	h.done = true
	if h.declarer != engine.NoSeat {
		made := h.tricks[h.declarer] + h.tricks[h.dummy()]
		if made >= h.contract {
			h.state.Scores[h.declarer] += h.contract
			h.state.Scores[h.dummy()] += h.contract
		}
	}
	h.state.Dealer = h.dealer
	h.gameAfter, _ = json.Marshal(h.state)
}

type trickView struct {
	Hands    map[engine.SeatID][]string `json:"hands"`
	Turn     engine.SeatID              `json:"turn"`
	Declarer engine.SeatID              `json:"declarer,omitempty"`
	Contract int                        `json:"contract,omitempty"`
	Trick    []string                   `json:"trick"`
	Tricks   map[engine.SeatID]int      `json:"tricks"`
}

func (h *trickHand) View(v engine.Viewer) json.RawMessage {
	out := trickView{Hands: map[engine.SeatID][]string{}, Turn: h.turn, Declarer: h.declarer, Contract: h.contract, Trick: cards.Strings(h.trick), Tricks: h.tricks}
	for _, s := range h.order {
		shown := v.Watcher || v.Seat == s || (h.leadMade && s == h.dummy())
		if shown {
			out.Hands[s] = cards.Strings(h.hands[s])
		} else {
			out.Hands[s] = []string{strconv.Itoa(len(h.hands[s])) + " cards"}
		}
	}
	raw, _ := json.Marshal(out)
	return raw
}

func (h *trickHand) Fallback(t engine.Turn) engine.Move {
	return engine.Move{Kind: t.Options[0].Kind, Value: t.Options[0].Value, Amount: t.Options[0].Min}
}

func (h *trickHand) Result() (engine.Result, bool) {
	if !h.done {
		return engine.Result{}, false
	}
	res := engine.Result{Game: h.gameAfter, InPlay: slices.Clone(h.order)}
	for _, s := range h.order {
		res.Standings = append(res.Standings, engine.Standing{Seat: s, Score: h.state.Scores[s], Dealt: true})
	}
	res.Summary, _ = json.Marshal(map[string]any{"declarer": h.declarer, "contract": h.contract, "tricks": h.tricks})
	return res, true
}
