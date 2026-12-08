package holdem

import (
	"slices"
	"sort"

	"github.com/paulmooreparks/dinah-games/cards"
)

// HandValue is a five-card poker hand's value: its category, from 0 for a
// high card to 8 for a straight flush, and the ranks that order hands
// within the category, highest first.
type HandValue struct {
	Category int
	Ranks    []int
}

// HandCategories are the categories' names, by number.
var HandCategories = []string{"high card", "one pair", "two pair", "three of a kind", "straight", "flush", "full house", "four of a kind", "straight flush"}

// Compare returns a positive number when v beats o, a negative one when o
// beats v, and zero for a tie.
func (v HandValue) Compare(o HandValue) int {
	if v.Category != o.Category {
		return v.Category - o.Category
	}
	for i := 0; i < len(v.Ranks) && i < len(o.Ranks); i++ {
		if v.Ranks[i] != o.Ranks[i] {
			return v.Ranks[i] - o.Ranks[i]
		}
	}
	return 0
}

// Describe gives the hand in words, such as "a full house, kings full of
// fives" or "a straight, nine high".
func (v HandValue) Describe() string {
	r := v.Ranks
	switch v.Category {
	case 8:
		if r[0] == 14 {
			return "a royal flush"
		}
		return "a straight flush, " + cards.RankName(r[0], false) + " high"
	case 7:
		return "four " + cards.RankName(r[0], true)
	case 6:
		return "a full house, " + cards.RankName(r[0], true) + " full of " + cards.RankName(r[1], true)
	case 5:
		return "a flush, " + cards.RankName(r[0], false) + " high"
	case 4:
		return "a straight, " + cards.RankName(r[0], false) + " high"
	case 3:
		return "three " + cards.RankName(r[0], true)
	case 2:
		return "two pair, " + cards.RankName(r[0], true) + " and " + cards.RankName(r[1], true)
	case 1:
		return "a pair of " + cards.RankName(r[0], true)
	default:
		return cards.RankName(r[0], false) + " high"
	}
}

// BestHand returns the best five-card hand among five to seven cards. It
// panics with fewer than five, which only a fault in a caller could pass.
func BestHand(cs []cards.Card) HandValue {
	n := len(cs)
	if n < 5 {
		panic("games: a poker hand needs five cards")
	}
	var best HandValue
	found := false
	pick := make([]cards.Card, 5)
	for a := 0; a < n; a++ {
		for b := a + 1; b < n; b++ {
			for c := b + 1; c < n; c++ {
				for d := c + 1; d < n; d++ {
					for e := d + 1; e < n; e++ {
						pick[0], pick[1], pick[2], pick[3], pick[4] = cs[a], cs[b], cs[c], cs[d], cs[e]
						v := fiveCardValue(pick)
						if !found || v.Compare(best) > 0 {
							best, found = v, true
						}
					}
				}
			}
		}
	}
	return best
}

func fiveCardValue(five []cards.Card) HandValue {
	ranks := make([]int, 5)
	flush := true
	for i, c := range five {
		ranks[i] = c.Rank
		if c.Suit != five[0].Suit {
			flush = false
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(ranks)))
	distinct := slices.Compact(slices.Clone(ranks))
	straightHigh := 0
	if len(distinct) == 5 {
		if ranks[0]-ranks[4] == 4 {
			straightHigh = ranks[0]
		} else if slices.Equal(ranks, []int{14, 5, 4, 3, 2}) {
			straightHigh = 5
		}
	}
	if straightHigh > 0 && flush {
		return HandValue{Category: 8, Ranks: []int{straightHigh}}
	}
	// Ranks grouped by how many there are of each, most first, then highest.
	counts := map[int]int{}
	for _, r := range ranks {
		counts[r]++
	}
	order := slices.Clone(distinct)
	sort.SliceStable(order, func(i, j int) bool {
		if counts[order[i]] != counts[order[j]] {
			return counts[order[i]] > counts[order[j]]
		}
		return order[i] > order[j]
	})
	shape := ""
	for _, r := range order {
		shape += string(rune('0' + counts[r]))
	}
	switch {
	case shape == "41":
		return HandValue{Category: 7, Ranks: order}
	case shape == "32":
		return HandValue{Category: 6, Ranks: order}
	case flush:
		return HandValue{Category: 5, Ranks: ranks}
	case straightHigh > 0:
		return HandValue{Category: 4, Ranks: []int{straightHigh}}
	case shape == "311":
		return HandValue{Category: 3, Ranks: order}
	case shape == "221":
		return HandValue{Category: 2, Ranks: order}
	case shape == "2111":
		return HandValue{Category: 1, Ranks: order}
	}
	return HandValue{Category: 0, Ranks: ranks}
}
