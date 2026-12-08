package holdem

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/enginetest"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// fakeModels answers for every model seat as a cautious player would,
// reading only the request it is given, and keeps every request.
type fakeModels struct {
	mu       sync.Mutex
	requests map[engine.SeatID][]modelseat.Request
}

func (f *fakeModels) Ask(_ context.Context, r modelseat.Request) (modelseat.Response, error) {
	var seat engine.SeatID
	fmt.Sscanf(r.Model, "model-%d", &seat)
	f.mu.Lock()
	f.requests[seat] = append(f.requests[seat], r)
	f.mu.Unlock()
	cost := modelseat.Cost{Unit: "tokens", In: len(r.Input) / 4, Out: 20}
	switch {
	case strings.Contains(r.Input, "introduce yourself"):
		return modelseat.Response{Text: fmt.Sprintf(`{"name": "Model %d", "bio": "Seat %d bluffs on Tuesdays."}`, seat, seat), Cost: cost}, nil
	case strings.Contains(r.Input, "- check\n"):
		return modelseat.Response{Text: "```json\n{\"action\": \"check\"}\n```", Cost: cost}, nil
	case strings.Contains(r.Input, "- call "):
		return modelseat.Response{Text: fmt.Sprintf(`I will call. {"action": "call", "say": "Seat %d calls."}`, seat), Cost: cost}, nil
	}
	return modelseat.Response{Text: `{"action": "fold"}`, Cost: cost}, nil
}

// TestAModelIsToldItsOwnCardsAndNoOneElses plays hands with model seats
// through modelseat and checks every request a model received: it holds
// the seat's own cards, the bios and the talk, and no other seat's cards.
func TestAModelIsToldItsOwnCardsAndNoOneElses(t *testing.T) {
	data := enginetest.NewMemData()
	tb, err := engine.NewTable(bg, data, "t1", testRules, engine.Settings{}, enginetest.SeedSource(6))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		tb.AddSeat(bg, engine.SeatSpec{Kind: engine.ModelSeat, Provider: "prov", Model: fmt.Sprintf("model-%d", i), Name: fmt.Sprintf("model-%d", i)})
	}
	models := &fakeModels{requests: map[engine.SeatID][]modelseat.Request{}}
	players := modelseat.Player{Asker: models, Rules: testRules}
	tb.Play(bg)
	// The requests made during each hand, checked against that hand's cards.
	asked := map[engine.SeatID]int{}
	check := func(rec engine.HandRecord) {
		holes := map[engine.SeatID][]string{}
		for _, e := range rec.Entries {
			if e.Kind == "hole" {
				var dt holdemDetail
				json.Unmarshal(e.Detail, &dt)
				holes[e.Seat] = dt.Cards
			}
		}
		models.mu.Lock()
		defer models.mu.Unlock()
		for seat, reqs := range models.requests {
			for _, r := range reqs[asked[seat]:] {
				// The last hands are over, and the cards they list were shown
				// at a showdown, so a card there may be dealt again this hand.
				r.Input, _, _ = strings.Cut(r.Input, "\nThe last hands:\n")
				if !strings.Contains(r.Input, "Your cards: "+strings.Join(holes[seat], " ")) {
					t.Fatalf("seat %d was not told its own cards:\n%s", seat, r.Input)
				}
				for owner, cards := range holes {
					if owner == seat {
						continue
					}
					for _, c := range cards {
						if strings.Contains(r.Input, c) || strings.Contains(r.System, c) {
							for _, ln := range strings.Split(r.System+"\n"+r.Input, "\n") {
								if strings.Contains(ln, c) {
									t.Logf("line: %s", ln)
								}
							}
							t.Fatalf("seat %d's request holds seat %d's %s", seat, owner, c)
						}
					}
				}
			}
			asked[seat] = len(reqs)
		}
	}
	introduced := false
	enginetest.Drive(t, tb, players, func(st engine.Step) bool {
		if st.Kind == engine.StepDealt && !introduced {
			// Requests before the first deal were the introductions.
			introduced = true
			models.mu.Lock()
			for seat, reqs := range models.requests {
				asked[seat] = len(reqs)
			}
			models.mu.Unlock()
		}
		if st.Kind == engine.StepHandOver {
			h := enginetest.History(t, tb)
			check(h[len(h)-1])
		}
		return tb.Finished() == 4
	}, nil)

	if s := tb.Seat(2); s.Name != "Model 2" || s.Bio != "Seat 2 bluffs on Tuesdays." {
		t.Fatalf("seat 2 plays as %+v", s)
	}
	heardBio, heardTalk := false, false
	for _, r := range models.requests[1] {
		heardBio = heardBio || strings.Contains(r.Input, "Seat 3 bluffs on Tuesdays.")
		heardTalk = heardTalk || strings.Contains(r.Input, "calls.\"")
	}
	if !heardBio || !heardTalk {
		t.Fatalf("seat 1 never heard the other seats: bio %v, talk %v", heardBio, heardTalk)
	}
	if u := tb.Usage().Game["tokens"]; u <= 0 {
		t.Fatalf("no usage was counted: %v", u)
	}
}

func TestPokerWordsAreReadAsMoves(t *testing.T) {
	raiseTurn := engine.Turn{Options: []engine.Option{{Kind: "fold"}, {Kind: "call", Value: "20"}, {Kind: "raise", Min: 40, Max: 1000}}}
	betTurn := engine.Turn{Options: []engine.Option{{Kind: "check"}, {Kind: "bet", Min: 20, Max: 500}}}
	for _, c := range []struct {
		fields map[string]any
		turn   engine.Turn
		want   engine.Move
	}{
		{map[string]any{"action": "raise", "amount": 120.0}, raiseTurn, engine.Move{Kind: "raise", Amount: 120}},
		{map[string]any{"action": "bet", "amount": "$120"}, raiseTurn, engine.Move{Kind: "raise", Amount: 120}},
		{map[string]any{"action": "raise to", "amount": 60.0}, betTurn, engine.Move{Kind: "bet", Amount: 60}},
		{map[string]any{"action": "all-in"}, raiseTurn, engine.Move{Kind: "raise", Amount: 1000}},
		{map[string]any{"move": "Call"}, raiseTurn, engine.Move{Kind: "call"}},
	} {
		got, ok := testRules.Interpret(c.fields, c.turn)
		if !ok || got != c.want {
			t.Fatalf("%v read as %+v, want %+v", c.fields, got, c.want)
		}
	}
}
