package engine

import (
	"bytes"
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
