package games

import (
	"bytes"
	"strings"
	"testing"
)

func TestCardsParseAndPrint(t *testing.T) {
	for _, s := range []string{"As", "Td", "2c", "Kh"} {
		c, err := ParseCard(s)
		if err != nil {
			t.Fatalf("ParseCard(%q): %v", s, err)
		}
		if c.String() != s {
			t.Fatalf("ParseCard(%q) printed as %q", s, c.String())
		}
	}
	for _, bad := range []string{"", "A", "1s", "Ax", "Asd"} {
		if _, err := ParseCard(bad); err == nil {
			t.Fatalf("ParseCard(%q) was accepted", bad)
		}
	}
}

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

func TestTheShuffleIsDeterministicFromTheSeed(t *testing.T) {
	var a, b Seed
	b[0] = 1
	d1, d2, d3 := NewDeck(a), NewDeck(a), NewDeck(b)
	if d1.Count() != 52 {
		t.Fatalf("a deck has %d cards", d1.Count())
	}
	o1, o2, o3 := deckString(d1), deckString(d2), deckString(d3)
	if o1 != o2 {
		t.Fatal("the same seed shuffled two ways")
	}
	if o1 == o3 {
		t.Fatal("two seeds shuffled the same way")
	}
	seen := map[string]bool{}
	for _, c := range strings.Fields(o1) {
		if seen[c] {
			t.Fatalf("%s dealt twice", c)
		}
		seen[c] = true
	}
	if len(seen) != 52 {
		t.Fatalf("the deck has %d distinct cards", len(seen))
	}
}

// TestTheShuffleNeverChanges pins the order the zero seed gives. Replay
// depends on a saved seed dealing the same cards forever, so a change to
// the shuffle must fail here rather than silently change old hands.
func TestTheShuffleNeverChanges(t *testing.T) {
	var zero Seed
	got := deckString(NewDeck(zero))
	if got != pinnedZeroSeedOrder {
		t.Fatalf("the zero seed's order changed:\n got %s\nwant %s", got, pinnedZeroSeedOrder)
	}
}

func deckString(d *Deck) string {
	parts := make([]string, 0, d.Count())
	for _, c := range d.Remaining() {
		parts = append(parts, c.String())
	}
	return strings.Join(parts, " ")
}

// pinnedZeroSeedOrder was checked against a separate implementation of the
// same recipe (SHA-256 of the seed and a big-endian block counter, rejection
// sampling, Fisher-Yates from the last card down) written in Python.
const pinnedZeroSeedOrder = "Jc Ac 9s 9c Kh 4h As 2d 9h 4c Tc 2c Kc 8h Ts Js 9d 6h 5c 5h Qh 6s 8s 5d Ad 2h 3h 6d 7s Ks Kd Qs Td 4d 3c Jh 4s Jd Ah 3s Th 2s 3d 8d 8c 7h Qc 7c 7d 6c 5s Qd"
