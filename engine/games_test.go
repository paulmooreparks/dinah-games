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
	turn := Turn{Seat: 1, Hand: 1, Options: []Option{{Kind: "fold"}, {Kind: "call", Value: "20"}, {Kind: "raise", Min: 40, Max: 1000}}}
	for _, ok := range []Move{{Kind: "fold"}, {Kind: "call"}, {Kind: "call", Value: "20"}, {Kind: "raise", Amount: 40}, {Kind: "raise", Amount: 1000}} {
		if err := turn.Allows(ok); err != nil {
			t.Fatalf("%+v refused: %v", ok, err)
		}
	}
	for _, bad := range []Move{{Kind: "check"}, {Kind: "call", Value: "10"}, {Kind: "raise", Amount: 39}, {Kind: "raise", Amount: 1001}, {Kind: "fold", Value: "x"}} {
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
	turn := Turn{Seat: 1, Hand: 1, Options: []Option{{Kind: "fold"}, {Kind: "call", Value: "20"}, {Kind: "raise", Min: 40, Max: 100}, {Kind: "play", Value: "As"}}}
	for in, want := range map[Move]Move{
		{Kind: "call", Value: "20", Amount: 20}:  {Kind: "call", Value: "20"},
		{Kind: "call"}:                           {Kind: "call", Value: "20"},
		{Kind: "raise", Amount: 60}:              {Kind: "raise", Amount: 60},
		{Kind: "raise", Value: "x", Amount: 60}:  {Kind: "raise", Value: "x", Amount: 60}, // matches no option
		{Kind: "play", Value: "As"}:              {Kind: "play", Value: "As"},
		{Kind: "play"}:                           {Kind: "play", Value: "As"},
		{Kind: "fold", Value: "", Amount: 0}:     {Kind: "fold"},
		{Kind: "dance", Value: "x", Amount: 999}: {Kind: "dance", Value: "x", Amount: 999},
	} {
		if got := turn.Canonical(in); got != want {
			t.Fatalf("%+v is stored as %+v, want %+v", in, got, want)
		}
	}
}

// TestOneMatcherDecidesWhatIsAllowedAndStored covers the review's case:
// two options of one kind told apart by value, where a move giving only an
// amount must be stored with the value it matched, and a ranged option with
// a value of its own.
func TestOneMatcherDecidesWhatIsAllowedAndStored(t *testing.T) {
	turn := Turn{Seat: 1, Hand: 1, Options: []Option{{Kind: "pay", Value: "10"}, {Kind: "pay", Value: "20"}, {Kind: "raise", Value: "hearts", Min: 2, Max: 9}}}
	for in, want := range map[Move]Move{
		{Kind: "pay", Amount: 20}:                   {Kind: "pay", Value: "20"},
		{Kind: "pay", Amount: 10}:                   {Kind: "pay", Value: "10"},
		{Kind: "pay", Value: "20"}:                  {Kind: "pay", Value: "20"},
		{Kind: "raise", Amount: 5}:                  {Kind: "raise", Value: "hearts", Amount: 5},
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
	for _, bad := range []Move{{Kind: "pay"}, {Kind: "pay", Amount: 15}, {Kind: "raise", Value: "spades", Amount: 5}, {Kind: "raise", Amount: 10}} {
		if err := turn.Allows(bad); err == nil {
			t.Fatalf("%+v was allowed", bad)
		}
	}
}
