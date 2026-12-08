package cards

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Card is a playing card: a rank from 2 to 14, the ace high, and a suit.
// It is written as two characters, such as "As" or "Td".
type Card struct {
	Rank int
	Suit byte
}

const (
	cardRanks = "23456789TJQKA"
	cardSuits = "shdc"
)

func (c Card) String() string { return string(cardRanks[c.Rank-2]) + string(c.Suit) }

// MarshalText writes a card in its two-character form.
func (c Card) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// ParseCard reads a card such as "As".
func ParseCard(s string) (Card, error) {
	if len(s) != 2 || strings.IndexByte(cardRanks, s[0]) < 0 || strings.IndexByte(cardSuits, s[1]) < 0 {
		return Card{}, fmt.Errorf("not a card: %q", s)
	}
	return Card{Rank: strings.IndexByte(cardRanks, s[0]) + 2, Suit: s[1]}, nil
}

// ParseCards reads cards separated by spaces.
func ParseCards(s string) ([]Card, error) {
	var out []Card
	for _, f := range strings.Fields(s) {
		c, err := ParseCard(f)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Strings writes cards in their two-character form.
func Strings(cs []Card) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.String()
	}
	return out
}

// RankName gives a rank in words, for describing hands.
func RankName(rank int, plural bool) string {
	names := map[int]string{14: "ace", 13: "king", 12: "queen", 11: "jack", 10: "ten", 9: "nine", 8: "eight", 7: "seven", 6: "six", 5: "five", 4: "four", 3: "three", 2: "two"}
	n := names[rank]
	if !plural {
		return n
	}
	if n == "six" {
		return "sixes"
	}
	return n + "s"
}

// Standard returns the 52 cards in a fixed order, spades first, each suit
// from the two to the ace.
func Standard() []Card {
	out := make([]Card, 0, 52)
	for i := 0; i < len(cardSuits); i++ {
		for r := 2; r <= 14; r++ {
			out = append(out, Card{Rank: r, Suit: cardSuits[i]})
		}
	}
	return out
}

// Deck is a deck dealt from the top.
type Deck struct{ cards []Card }

// NewDeck shuffles the standard deck from a seed. The same seed always
// gives the same order. The shuffle is Fisher-Yates, and its numbers come
// from SHA-256 of the seed and a counter, so the order depends only on
// SHA-256 and on this code, and never on a library's random generator,
// whose output a later Go release is free to change.
func NewDeck(seed [32]byte) *Deck {
	cards := Standard()
	src := &seedStream{seed: seed}
	for i := len(cards) - 1; i > 0; i-- {
		j := src.below(uint64(i + 1))
		cards[i], cards[j] = cards[j], cards[i]
	}
	return &Deck{cards: cards}
}

// DeckOf is a deck in the order given, top first.
func DeckOf(order []Card) *Deck { return &Deck{cards: append([]Card(nil), order...)} }

// Count returns the cards left.
func (d *Deck) Count() int { return len(d.cards) }

// Remaining returns the cards left, top first.
func (d *Deck) Remaining() []Card { return d.cards }

// ErrDeckEmpty is returned when a deck has no card to deal.
var ErrDeckEmpty = errors.New("the deck is empty")

// Deal takes the top card.
func (d *Deck) Deal() (Card, error) {
	if len(d.cards) == 0 {
		return Card{}, ErrDeckEmpty
	}
	c := d.cards[0]
	d.cards = d.cards[1:]
	return c, nil
}

// seedStream gives 64-bit numbers from SHA-256 of the seed and a block
// counter, four numbers to a block.
type seedStream struct {
	seed    [32]byte
	counter uint64
	block   [sha256.Size]byte
	used    int
}

func (s *seedStream) next() uint64 {
	if s.counter == 0 || s.used == len(s.block) {
		var in [32 + 8]byte
		copy(in[:], s.seed[:])
		binary.BigEndian.PutUint64(in[32:], s.counter)
		s.block = sha256.Sum256(in[:])
		s.counter++
		s.used = 0
	}
	v := binary.BigEndian.Uint64(s.block[s.used:])
	s.used += 8
	return v
}

// below returns a number from 0 to n-1 with every value equally likely,
// by rejecting the few draws that would favour the smallest values.
func (s *seedStream) below(n uint64) int {
	threshold := -n % n // (2^64 - n) mod n
	for {
		if v := s.next(); v >= threshold {
			return int(v % n)
		}
	}
}
