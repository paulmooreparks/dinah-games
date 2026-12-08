package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// fakeModels answers for every model seat, reading only its request, and
// checks each request against the deal as it stands. A request must hold
// the seat's own hand and every other player's bio. It must hold no card
// another player still holds, its partner's included, with one exception:
// the dummy's hand once the opening lead has made it public, which every
// seat is shown and which the declarer plays from. A request for the
// dummy's turn must say plainly that the card comes from the dummy's hand.
// It runs on the engine's goroutine, so it records a failure and answers
// with an error, which the table turns into a fallback, rather than
// stopping the test.
type fakeModels struct {
	data       *enginetest.MemData
	rnd        *rand.Rand
	requests   int
	dummyTurns int
	shownDummy int
	failures   []string
}

var (
	cardWord  = regexp.MustCompile(`\b[2-9TJQKA][shdc]\b`)
	legalPlay = regexp.MustCompile(`- play ([2-9TJQKA][shdc])`)
	legalBid  = regexp.MustCompile(`- bid ([1-7](?:NT|[CDHS]))`)
)

func (f *fakeModels) fail(format string, args ...any) (modelseat.Response, error) {
	f.failures = append(f.failures, fmt.Sprintf(format, args...))
	return modelseat.Response{}, errors.New("the request failed a check")
}

func (f *fakeModels) Ask(_ context.Context, r modelseat.Request) (modelseat.Response, error) {
	f.requests++
	var seat engine.SeatID
	fmt.Sscanf(r.Model, "model-%d", &seat)
	if strings.Contains(r.Input, "introduce yourself") {
		return modelseat.Response{Text: fmt.Sprintf(`{"name": "Model %d", "bio": "I am BIO%d and I count points."}`, seat, seat)}, nil
	}
	raw, err := f.data.Load(context.Background(), engine.TableKey("br"))
	if err != nil {
		return f.fail("loading the table: %v", err)
	}
	var saved struct{ Current *engine.HandRecord }
	json.Unmarshal(raw, &saved)
	hd, err := engine.Rebuild(Rules{}, saved.Current, nil)
	if err != nil {
		return f.fail("rebuilding the deal: %v", err)
	}
	h := hd.(*hand)
	me := h.pos(seat)
	if !strings.Contains(r.Input, "Your cards: "+strings.Join(cards.Strings(h.hands[me]), " ")+".") {
		return f.fail("seat %d was not told its own hand", seat)
	}
	for _, s := range h.game.Seats {
		if s != seat && !strings.Contains(r.Input, fmt.Sprintf("I am BIO%d and I count points.", s)) {
			return f.fail("seat %d was not told seat %d's bio", seat, s)
		}
	}
	words := cardWord.FindAllString(r.Input, -1)
	for p := 0; p < 4; p++ {
		if p == me || (h.exposed && p == h.dummy()) {
			continue
		}
		for _, c := range h.hands[p] {
			if slices.Contains(words, c.String()) {
				return f.fail("seat %d's request holds %s, which position %d still holds (the dummy is position %d, shown %v)", seat, c, p, h.dummy(), h.exposed)
			}
		}
	}
	if h.exposed && me != h.dummy() && len(h.hands[h.dummy()]) > 0 {
		f.shownDummy++
		if !strings.Contains(r.Input, "The dummy's cards, face up") || !strings.Contains(r.Input, strings.Join(cards.Strings(h.hands[h.dummy()]), " ")) {
			return f.fail("seat %d was not shown the dummy's hand after the opening lead", seat)
		}
	}
	if h.phase == playing && h.turn == h.dummy() {
		f.dummyTurns++
		if me != h.declarer || !strings.Contains(r.Input, "choosing a card from the dummy's hand") {
			return f.fail("seat %d's request for the dummy's turn does not say it plays from the dummy", seat)
		}
	}
	if h.phase == auction {
		if m := legalBid.FindStringSubmatch(r.Input); m != nil && f.rnd.IntN(3) == 0 {
			return modelseat.Response{Text: `{"move": "bid", "value": "` + strings.ToLower(m[1]) + `"}`}, nil
		}
		return modelseat.Response{Text: `{"move": "pass"}`}, nil
	}
	m := legalPlay.FindStringSubmatch(r.Input)
	if m == nil {
		return f.fail("seat %d's request offers no card", seat)
	}
	return modelseat.Response{Text: `{"move": "play", "value": "` + strings.ToUpper(m[1]) + `"}`}, nil
}

// TestNoRequestHoldsAHandItMayNotSee plays a whole Chicago game with model
// seats whose requests are checked by fakeModels. The bids are written in
// lower case and the cards in capitals, so the answers go through the
// rules' own reading of them.
func TestNoRequestHoldsAHandItMayNotSee(t *testing.T) {
	data := enginetest.NewMemData()
	tb, err := engine.CreateTable(context.Background(), data, "br", Rules{}, engine.Settings{HandLimit: DefaultHandLimit}, enginetest.SeedSource(12), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Provider: "prov", Model: fmt.Sprintf("model-%d", i), Name: fmt.Sprintf("model-%d", i)})
	}
	models := &fakeModels{data: data, rnd: rand.New(rand.NewPCG(5, 6))}
	tb.Play(context.Background())
	enginetest.Drive(t, tb, modelseat.Player{Asker: models, Rules: Rules{}}, nil, nil)
	if len(models.failures) > 0 {
		t.Fatalf("%d requests failed; the first: %s", len(models.failures), models.failures[0])
	}
	if tb.Status() != engine.Finished || tb.Finished() >= DefaultHandLimit {
		t.Fatalf("the game is %s after %d deals", tb.Status(), tb.Finished())
	}
	faults := 0
	for _, s := range tb.Seats() {
		faults += s.Faults
	}
	t.Logf("%d requests over %d deals; %d for the dummy's turn; %d after the opening lead; %d moves made for seats", models.requests, tb.Finished(), models.dummyTurns, models.shownDummy, faults)
	if models.dummyTurns < 13*Deals || models.shownDummy == 0 || faults != 0 {
		t.Fatalf("%d dummy turns and %d requests after the lead, with %d moves made for seats", models.dummyTurns, models.shownDummy, faults)
	}
}

// TestTheDescriptionSaysWhatTheSeatMaySee checks a description at three
// moments of one deal: in the auction, on the opening lead, and on the
// declarer's turn to play from the dummy.
func TestTheDescriptionSaysWhatTheSeatMaySee(t *testing.T) {
	h := deal(t, nil)
	seats := []engine.SeatInfo{}
	for i, s := range four {
		seats = append(seats, engine.SeatInfo{ID: s, Name: fmt.Sprintf("P%d", i+1), Bio: fmt.Sprintf("Bio of P%d.", i+1)})
	}
	describe := func(s engine.SeatID) string {
		turn := h.Turns()[0]
		return Rules{}.Describe(engine.Decision{Hand: 1, Turn: turn, View: h.View(engine.Viewer{Seat: s}), Seats: seats}, engine.Seat{ID: s, Name: "me"})
	}
	calls(t, h, "1S", "pass")
	text := describe(3)
	for _, want := range []string{"Deal 1 of 4", "sitting South", "your partner is seat 1 (P1, North)", "Your side is not vulnerable",
		"seat 1 (P1, North) (your partner): 1S (1 spade)", "seat 2 (P2, East): pass", "Bio of P4.", "do not describe your hand or hint at it"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the auction's description lacks %q:\n%s", want, text)
		}
	}
	// North named spades first, so North declares and South is the dummy.
	calls(t, h, "4S", "pass", "pass", "pass")
	text = describe(2)
	if !strings.Contains(text, "The contract is 4S (4 spades), declared by seat 1 (P1, North); seat 3 (P3, South) is the dummy.") ||
		!strings.Contains(text, "You lead to the next trick.") || strings.Contains(text, "face up") {
		t.Fatalf("the opening lead's description is wrong:\n%s", text)
	}
	playCard(t, h, h.Turns()[0].Options[0].Value)
	text = describe(1)
	if !strings.Contains(text, "choosing a card from the dummy's hand, seat 3 (P3, South)") || !strings.Contains(text, "You are the declarer") ||
		!strings.Contains(text, "The dummy's cards, face up for everyone") {
		t.Fatalf("the dummy's turn is not described as the declarer's choice from the dummy:\n%s", text)
	}
}

func TestAnswersAreReadInTheirCommonForms(t *testing.T) {
	h := deal(t, nil)
	calls(t, h, "1S")
	turn := h.Turns()[0]
	for in, want := range map[string]engine.Move{
		`{"move": "bid", "value": "2h"}`:   {Kind: "bid", Value: "2H"},
		`{"move": "bid", "value": "3 nt"}`: {Kind: "bid", Value: "3NT"},
		`{"move": "bid", "bid": "1n"}`:     {Kind: "bid", Value: "1NT"},
		`{"move": "4s"}`:                   {Kind: "bid", Value: "4S"},
		`{"move": "X"}`:                    {Kind: "double"},
		`{"move": "Pass"}`:                 {Kind: "pass"},
	} {
		var fields map[string]any
		json.Unmarshal([]byte(in), &fields)
		if got, ok := (Rules{}).Interpret(fields, turn); !ok || got != want {
			t.Fatalf("%s read as %+v, %v", in, got, ok)
		}
	}
	for _, in := range []string{`{"move": "bid", "value": "1C"}`, `{"move": "redouble"}`, `{"move": "8S"}`} {
		var fields map[string]any
		json.Unmarshal([]byte(in), &fields)
		if got, ok := (Rules{}).Interpret(fields, turn); ok {
			t.Fatalf("%s, which the turn does not allow, read as %+v", in, got)
		}
	}
	calls(t, h, "pass", "pass", "pass")
	lead := h.Turns()[0]
	card := lead.Options[0].Value
	upper := strings.ToUpper(card)
	var fields map[string]any
	json.Unmarshal([]byte(`{"move": "play", "value": "`+upper+`"}`), &fields)
	if got, ok := (Rules{}).Interpret(fields, lead); !ok || got.Value != card {
		t.Fatalf("%s read as %+v, %v", upper, got, ok)
	}
}

// badBids answers the reviewer's case: North opens seven spades, East
// answers with a bid of eight spades, which does not exist, South with a
// bid that is not a bid at all, and West passes.
type badBids struct{ asked map[engine.SeatID][]string }

func (b *badBids) Ask(_ context.Context, r modelseat.Request) (modelseat.Response, error) {
	var seat engine.SeatID
	fmt.Sscanf(r.Model, "model-%d", &seat)
	b.asked[seat] = append(b.asked[seat], r.Input)
	if strings.Contains(r.Input, "introduce yourself") {
		return modelseat.Response{Text: fmt.Sprintf(`{"name": "Model %d", "bio": "I bid."}`, seat)}, nil
	}
	answer := map[engine.SeatID]string{1: `{"move": "bid", "value": "7S"}`, 2: `{"move": "bid", "value": "8S"}`, 3: `{"move": "bid", "value": "garbage"}`, 4: `{"move": "pass"}`}[seat]
	return modelseat.Response{Text: answer}, nil
}

// TestABidThatCannotBeReadIsRetriedThenPassed plays the reviewer's case at
// the table. After North's seven spades only seven no trumps is a higher
// bid, and neither bad answer may become it. Each is refused, the seat is
// asked again with the reason, and when the second answer is refused too,
// the table passes for it. The contract is North's seven spades.
func TestABidThatCannotBeReadIsRetriedThenPassed(t *testing.T) {
	data := enginetest.NewMemData()
	tb, err := engine.CreateTable(context.Background(), data, "bad", Rules{}, engine.Settings{}, enginetest.SeedSource(3), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		tb.AddSeat(context.Background(), engine.SeatSpec{Kind: engine.ModelSeat, Provider: "prov", Model: fmt.Sprintf("model-%d", i), Name: fmt.Sprintf("model-%d", i)})
	}
	models := &badBids{asked: map[engine.SeatID][]string{}}
	tb.Play(context.Background())
	enginetest.Drive(t, tb, modelseat.Player{Asker: models, Rules: Rules{}}, func(engine.Step) bool {
		rec := data.Current(t, "bad")
		return rec != nil && len(rec.Moves) >= 4
	}, nil)
	rec := data.Current(t, "bad")
	want := []engine.Move{{Kind: "bid", Value: "7S"}, {Kind: "pass"}, {Kind: "pass"}, {Kind: "pass"}}
	for i, m := range want {
		if rec.Moves[i].Move != m || rec.Moves[i].Fallback != (i == 1 || i == 2) {
			t.Fatalf("call %d is %+v, fallback %v; want %+v", i+1, rec.Moves[i].Move, rec.Moves[i].Fallback, m)
		}
	}
	for _, seat := range []engine.SeatID{2, 3} {
		calls := models.asked[seat][1:] // after the introduction
		if len(calls) != 2 || !strings.Contains(calls[1], "Your last answer could not be played") {
			t.Fatalf("seat %d was asked %d times for its call, the second without the reason", seat, len(calls))
		}
	}
	hd, err := engine.Rebuild(Rules{}, rec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h := hd.(*hand); h.contract.String() != "7S" || h.declarer != 0 {
		t.Fatalf("the contract is %s by position %d", h.contract, h.declarer)
	}
}

// TestABidOrCardThatCannotBeReadIsLeftToTheSharedReader checks the rules'
// reader after an opening of seven spades: seven no trumps in lower case
// and a double are read, and a bid of eight spades, a bid that is not a
// bid, and a bid with no value are left to the shared reader. A card such
// as 10h is read as Th, and a play with no card is left alone.
func TestABidOrCardThatCannotBeReadIsLeftToTheSharedReader(t *testing.T) {
	h := deal(t, nil)
	calls(t, h, "7S")
	turn := h.Turns()[0]
	read := func(in string, turn engine.Turn) (engine.Move, bool) {
		var fields map[string]any
		json.Unmarshal([]byte(in), &fields)
		return Rules{}.Interpret(fields, turn)
	}
	for in, want := range map[string]engine.Move{
		`{"move": "bid", "value": "7nt"}`: {Kind: "bid", Value: "7NT"},
		`{"move": "7nt"}`:                 {Kind: "bid", Value: "7NT"},
		`{"move": "x"}`:                   {Kind: "double"},
	} {
		if got, ok := read(in, turn); !ok || got != want {
			t.Fatalf("%s read as %+v, %v", in, got, ok)
		}
	}
	for _, in := range []string{`{"move": "bid", "value": "8S"}`, `{"move": "bid", "value": "garbage"}`, `{"move": "bid"}`, `{"move": "8s"}`} {
		if got, ok := read(in, turn); ok {
			t.Fatalf("%s was read as %+v", in, got)
		}
	}
	play := engine.Turn{Seat: 1, Hand: 1, Options: []engine.Option{{Kind: "play", Value: "Th"}}}
	if got, ok := read(`{"move": "play", "value": "10h"}`, play); !ok || got != (engine.Move{Kind: "play", Value: "Th"}) {
		t.Fatalf("10h read as %+v, %v", got, ok)
	}
	if got, ok := read(`{"move": "play"}`, play); ok {
		t.Fatalf("a play with no card was read as %+v", got)
	}
}
