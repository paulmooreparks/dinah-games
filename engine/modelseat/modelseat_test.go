package modelseat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/paulmooreparks/dinah-games/engine"
)

func TestAnAnswerIsReadFromItsJSONFencedOrNot(t *testing.T) {
	for answer, want := range map[string]string{
		`{"move": "call"}`: "call",
		"I'll call here.\n{\"move\": \"call\", \"say\": \"Hi.\"}": "call",
		"```json\n{\"move\": \"fold\"}\n```":                      "fold",
		`Thinking {not json} then {"action": "check"}`:            "check",
		`{"move": "play", "say": "a {brace} in a string"}`:        "play",
	} {
		f, ok := FieldsOf(answer)
		if !ok {
			t.Fatalf("no object read from %q", answer)
		}
		got := text(first(f, "move", "action"))
		if got != want {
			t.Fatalf("%q read as %q", answer, got)
		}
	}
	if _, ok := FieldsOf("I think I'll fold."); ok {
		t.Fatal("words alone were read as an answer")
	}
}

func TestSpokenLinesLoseTheirQuotesAndAreClipped(t *testing.T) {
	for in, want := range map[string]string{
		`"Kings on the flop."`: "Kings on the flop.",
		"“Don't blink.”":       "Don't blink.",
		`  ""  `:               "",
		"two\n  lines":         "two lines",
	} {
		if got := Spoken(in); got != want {
			t.Fatalf("Spoken(%q) = %q, want %q", in, got, want)
		}
	}
	if got := []rune(Spoken(strings.Repeat("a", 500))); len(got) != SayMax+1 || got[SayMax] != '…' {
		t.Fatalf("a long line was clipped to %d characters", len(got))
	}
	if n, ok := Number("$1,200"); !ok || n != 1200 {
		t.Fatalf("Number read %d, %v", n, ok)
	}
}

// fakeRules is the least a Rules needs to be for a prompt.
type fakeRules struct{}

func (fakeRules) Name() string                                   { return "a test game" }
func (fakeRules) SeatRange() (int, int)                          { return 2, 2 }
func (fakeRules) Partnerships([]engine.SeatID) [][]engine.SeatID { return nil }
func (fakeRules) Prompt() string                                 { return "The test game's rules." }
func (fakeRules) Deal(json.RawMessage, []engine.SeatID, engine.Seed) (engine.Hand, []engine.Event, error) {
	return nil, nil, errors.New("not dealt")
}

type askerFunc func(ctx context.Context, r Request) (Response, error)

func (f askerFunc) Ask(ctx context.Context, r Request) (Response, error) { return f(ctx, r) }

func decision() engine.Decision {
	return engine.Decision{
		Hand:  2,
		Turn:  engine.Turn{Seat: 1, Hand: 1, Options: []engine.Option{{Kind: "pass"}, {Kind: "bid", Min: 1, Max: 13}}},
		View:  json.RawMessage(`{"mine":["As"]}`),
		Seats: []engine.SeatInfo{{ID: 1, Name: "Ace", Bio: "I never bluff."}, {ID: 2, Name: "Deuce", Bio: "I always do."}},
		Log:   []engine.Entry{{Hand: 2, Seq: 1, Event: engine.Event{Kind: "say", Seat: 2, Audience: engine.Everyone, Detail: json.RawMessage(`{"text":"Fold now."}`)}}},
	}
}

func TestAMoveRequestHoldsTheRulesTheBiosTheTalkAndTheMoves(t *testing.T) {
	var got Request
	p := Player{Rules: fakeRules{}, Asker: askerFunc(func(_ context.Context, r Request) (Response, error) {
		got = r
		return Response{Text: `{"move": "bid", "amount": 4, "say": "\"Four.\""}`, Cost: Cost{Unit: "tokens", In: 30, Out: 5}}, nil
	})}
	d := decision()
	d.Retry = "pass 3: pass is not allowed now"
	a, err := p.Decide(context.Background(), engine.Seat{ID: 1, Name: "Ace", Provider: "prov", Model: "mod"}, d)
	if err != nil {
		t.Fatal(err)
	}
	if a.Move != (engine.Move{Kind: "bid", Amount: 4}) || a.Say != "Four." || a.Usage["tokens"] != 35 {
		t.Fatalf("answer %+v", a)
	}
	if got.Provider != "prov" || got.Model != "mod" || !got.JSON {
		t.Fatalf("request %+v", got)
	}
	for _, want := range []string{"The test game's rules.", "may be true or a bluff"} {
		if !strings.Contains(got.System, want) {
			t.Fatalf("the system prompt lacks %q", want)
		}
	}
	for _, want := range []string{"I never bluff.", "I always do.", "Fold now.", "bid, with an amount from 1 to 13", "could not be played: pass 3", `"mine":["As"]`} {
		if !strings.Contains(got.Input, want) {
			t.Fatalf("the request lacks %q:\n%s", want, got.Input)
		}
	}
}

func TestEveryAnswerReportsItsUsageFailuresIncluded(t *testing.T) {
	failing := Player{Rules: fakeRules{}, Asker: askerFunc(func(context.Context, Request) (Response, error) {
		return Response{Cost: Cost{Unit: "acu", In: 2, Out: 1}}, errors.New("the provider failed after spending")
	})}
	a, err := failing.Decide(context.Background(), engine.Seat{ID: 1}, decision())
	if err == nil || a.Usage["acu"] != 3 {
		t.Fatalf("a failed call reported %+v, %v", a.Usage, err)
	}
	words := Player{Rules: fakeRules{}, Asker: askerFunc(func(context.Context, Request) (Response, error) {
		return Response{Text: "I think I'll fold.", Cost: Cost{Unknown: true}}, nil
	})}
	a, err = words.Decide(context.Background(), engine.Seat{ID: 1}, decision())
	if !errors.Is(err, engine.ErrUnplayable) || a.Usage[UnitUnknown] != 1 {
		t.Fatalf("an answer with no move gave %+v, %v", a.Usage, err)
	}
}

func TestAnIntroductionIsReadAndClipped(t *testing.T) {
	p := Player{Rules: fakeRules{}, Asker: askerFunc(func(_ context.Context, r Request) (Response, error) {
		if !strings.Contains(r.Input, "introduce yourself") {
			t.Fatalf("the request is not for an introduction: %s", r.Input)
		}
		return Response{Text: `{"name": "` + strings.Repeat("N", 40) + `", "bio": "A  quiet\nplayer."}`}, nil
	})}
	d := engine.Decision{Purpose: engine.AskIntroduce, Players: 3}
	a, err := p.Decide(context.Background(), engine.Seat{ID: 2}, d)
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(a.Name)) != NameMax+1 || a.Bio != "A quiet player." {
		t.Fatalf("introduced as %q, %q", a.Name, a.Bio)
	}
}

func TestTalkBetweenHandsMayBeSilence(t *testing.T) {
	p := Player{Rules: fakeRules{}, Asker: askerFunc(func(context.Context, Request) (Response, error) {
		return Response{Text: "{}"}, nil
	})}
	a, err := p.Decide(context.Background(), engine.Seat{ID: 2}, engine.Decision{Purpose: engine.AskTalk})
	if err != nil || a.Say != "" {
		t.Fatalf("silence gave %+v, %v", a, err)
	}
}
