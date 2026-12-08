package holdem

import (
	"testing"

	"github.com/paulmooreparks/dinah-games/cards"
)

func value(t *testing.T, s string) HandValue {
	t.Helper()
	cs, err := cards.ParseCards(s)
	if err != nil {
		t.Fatal(err)
	}
	return BestHand(cs)
}

func TestTheEvaluatorOrdersEveryCategory(t *testing.T) {
	hands := []string{
		"2c 7d 9h Js Kd", // high card
		"2c 2d 9h Js Kd", // pair
		"2c 2d 9h 9s Kd", // two pair
		"2c 2d 2h Js Kd", // three of a kind
		"Ac 2d 3h 4s 5d", // the wheel
		"6c 7d 8h 9s Td", // straight
		"2c 7c 9c Jc Kc", // flush
		"2c 2d 2h Ks Kd", // full house
		"2c 2d 2h 2s Kd", // four of a kind
		"9h Th Jh Qh Kh", // straight flush
	}
	for i := 1; i < len(hands); i++ {
		if value(t, hands[i]).Compare(value(t, hands[i-1])) <= 0 {
			t.Fatalf("%s should beat %s", hands[i], hands[i-1])
		}
	}
	for cards, want := range map[string]string{
		"Ac 2d 3h 4s 5d": "a straight, five high",
		"2c 2d 2h Ks Kd": "a full house, twos full of kings",
		"Ah Kh Qh Jh Th": "a royal flush",
		"6c 6d 9h Js Kd": "a pair of sixes",
	} {
		if got := value(t, cards).Describe(); got != want {
			t.Fatalf("%s is described as %q, want %q", cards, got, want)
		}
	}
}

func TestKickersDecideAndSevenCardsPickTheBestFive(t *testing.T) {
	if value(t, "Ac Ad Kh 7s 2d").Compare(value(t, "As Ah Qh 7c 2c")) <= 0 {
		t.Fatal("the king kicker should win")
	}
	if value(t, "Ac Ad Kh 7s 2d").Compare(value(t, "As Ah Kd 7c 2c")) != 0 {
		t.Fatal("the same ranks should tie")
	}
	if c := value(t, "Ah 2h 3d 9h Kh Qc 5h").Category; c != 5 {
		t.Fatalf("a flush among seven cards is category %d", c)
	}
	if c := value(t, "Ah 2c 3d 4h 5s Kc Kd").Category; c != 4 {
		t.Fatalf("the wheel should beat a pair of kings, got category %d", c)
	}
}
