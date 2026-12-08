package engine

import (
	"bytes"
	"fmt"
	"testing"
)

func TestNewSeedReadsAllOfItsBytes(t *testing.T) {
	src := bytes.Repeat([]byte{7}, 32)
	s, err := NewSeed(bytes.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(s[:], src) {
		t.Fatal("the seed is not the bytes read")
	}
	if _, err := NewSeed(bytes.NewReader(src[:31])); err == nil {
		t.Fatal("a short source made a seed")
	}
}

func TestATurnAllowsOnlyItsOptions(t *testing.T) {
	turn := Turn{Seat: 1, Hand: 1, Options: []Option{{Kind: "fold"}, {Kind: "call", Amount: 20}, {Kind: "raise", Min: 40, Max: 1000}}}
	for _, ok := range []Move{{Kind: "fold"}, {Kind: "call"}, {Kind: "call", Amount: 20}, {Kind: "raise", Amount: 40}, {Kind: "raise", Amount: 1000}} {
		if err := turn.Allows(ok); err != nil {
			t.Fatalf("%+v refused: %v", ok, err)
		}
	}
	for _, bad := range []Move{{Kind: "check"}, {Kind: "call", Amount: 10}, {Kind: "call", Value: "20"}, {Kind: "raise", Amount: 39}, {Kind: "raise", Amount: 1001}, {Kind: "fold", Value: "x"}} {
		if err := turn.Allows(bad); err == nil {
			t.Fatalf("%+v allowed", bad)
		}
	}
}

// TestUsageKeepsAtMostEightUnitsOtherIncluded counts nine units and finds
// the ninth in "other", with eight keys in all.
func TestUsageKeepsAtMostEightUnitsOtherIncluded(t *testing.T) {
	b := newUsageBook()
	for i := 0; i < 9; i++ {
		b.add(1, 1, map[string]float64{fmt.Sprintf("unit-%d", i): 1})
	}
	if len(b.Game) != maxUnits || b.Game[unitOther] != 2 {
		t.Fatalf("%d keys, %v in other: %v", len(b.Game), b.Game[unitOther], b.Game)
	}
	b.add(2, 1, map[string]float64{"unit-0": 1, "another": 5})
	if len(b.Game) != maxUnits || b.Game[unitOther] != 7 || len(b.Seats[2]) != 2 {
		t.Fatalf("a known unit and a new one: %v and %v", b.Game, b.Seats[2])
	}
}

func TestAMoveIsStoredInItsCanonicalForm(t *testing.T) {
	turn := Turn{Seat: 1, Hand: 1, Options: []Option{{Kind: "fold"}, {Kind: "call", Amount: 20}, {Kind: "raise", Min: 40, Max: 100}, {Kind: "play", Value: "As"}}}
	for in, want := range map[Move]Move{
		{Kind: "call", Amount: 20}:               {Kind: "call"},
		{Kind: "call"}:                           {Kind: "call"},
		{Kind: "raise", Amount: 60}:              {Kind: "raise", Amount: 60},
		{Kind: "raise", Value: "x", Amount: 60}:  {Kind: "raise", Value: "x", Amount: 60}, // matches no option
		{Kind: "play", Value: "As"}:              {Kind: "play", Value: "As"},
		{Kind: "play"}:                           {Kind: "play"}, // names no card, so it matches no option
		{Kind: "fold", Value: "", Amount: 0}:     {Kind: "fold"},
		{Kind: "dance", Value: "x", Amount: 999}: {Kind: "dance", Value: "x", Amount: 999},
	} {
		if got := turn.Canonical(in); got != want {
			t.Fatalf("%+v is stored as %+v, want %+v", in, got, want)
		}
	}
}

// TestOneMatcherDecidesWhatIsAllowedAndStored covers two options of one
// kind told apart by their values, each with a fixed amount, where a move
// must name the value and any amount it gives must be the option's; and a
// ranged option with a value of its own, which a move must also name.
func TestOneMatcherDecidesWhatIsAllowedAndStored(t *testing.T) {
	turn := Turn{Seat: 1, Hand: 1, Options: []Option{{Kind: "pay", Value: "low", Amount: 10}, {Kind: "pay", Value: "high", Amount: 20}, {Kind: "raise", Value: "hearts", Min: 2, Max: 9}}}
	for in, want := range map[Move]Move{
		{Kind: "pay", Value: "high"}:                {Kind: "pay", Value: "high"},
		{Kind: "pay", Value: "low", Amount: 10}:     {Kind: "pay", Value: "low"},
		{Kind: "raise", Value: "hearts", Amount: 5}: {Kind: "raise", Value: "hearts", Amount: 5},
		{Kind: "raise", Value: "hearts", Amount: 9}: {Kind: "raise", Value: "hearts", Amount: 9},
	} {
		o, err := turn.Match(in)
		if err != nil {
			t.Fatalf("%+v refused: %v", in, err)
		}
		if got := turn.Canonical(in); got != want {
			t.Fatalf("%+v is stored as %+v, want %+v (it matched %+v)", in, got, want, o)
		}
	}
	// A move without the value matches nothing, even when its amount fits
	// only one option.
	for _, bad := range []Move{{Kind: "pay"}, {Kind: "pay", Amount: 20}, {Kind: "pay", Value: "low", Amount: 20}, {Kind: "pay", Value: "20"}, {Kind: "raise", Value: "spades", Amount: 5}, {Kind: "raise", Amount: 5}, {Kind: "raise", Value: "hearts", Amount: 10}} {
		if err := turn.Allows(bad); err == nil {
			t.Fatalf("%+v was allowed", bad)
		}
	}
}

// TestAMoveMustNameTheValueEvenWhenOnlyOneIsAllowed refuses a card play
// that names no card and a bid that names no bid, when the turn allows only
// one card or one bid. Nothing infers the value from there being one.
func TestAMoveMustNameTheValueEvenWhenOnlyOneIsAllowed(t *testing.T) {
	for _, turn := range []Turn{
		{Seat: 1, Hand: 1, Options: []Option{{Kind: "play", Value: "As"}}},
		{Seat: 1, Hand: 1, Options: []Option{{Kind: "pass"}, {Kind: "bid", Value: "7NT"}}},
	} {
		kind := turn.Options[len(turn.Options)-1].Kind
		if err := turn.Allows(Move{Kind: kind}); err == nil {
			t.Fatalf("a %s with no value was allowed by %+v", kind, turn.Options)
		}
		if got := turn.Canonical(Move{Kind: kind}); got != (Move{Kind: kind}) {
			t.Fatalf("a %s with no value is stored as %+v", kind, got)
		}
		if err := turn.Allows(Move{Kind: kind, Value: turn.Options[len(turn.Options)-1].Value}); err != nil {
			t.Fatalf("the %s that names its value was refused: %v", kind, err)
		}
	}
}
