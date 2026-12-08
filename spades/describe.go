package spades

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// Describe puts a seat's situation into words for its model: its own hand,
// the bids so far, each side's contract and tricks, the trick being played,
// whether spades are broken, and the score and bags. It is built from the
// seat's own view and the log lines the seat may see, so it holds no other
// hand, its partner's included.
func (r Rules) Describe(d engine.Decision, me engine.Seat) string {
	var v view
	_ = json.Unmarshal(d.View, &v)
	names := map[engine.SeatID]string{}
	for _, s := range d.Seats {
		names[s.ID] = s.Name
	}
	label := func(id engine.SeatID) string { return fmt.Sprintf("seat %d (%s)", id, names[id]) }
	mySide := 0
	if v.Sides[1][0] == me.ID || v.Sides[1][1] == me.ID {
		mySide = 1
	}
	partner := v.Sides[mySide][0]
	if partner == me.ID {
		partner = v.Sides[mySide][1]
	}
	other := v.Sides[1-mySide]

	var b strings.Builder
	fmt.Fprintf(&b, "Hand %d. You are seat %d, playing as %q, and your partner is %s. %s dealt.\n", d.Hand, me.ID, me.Name, label(partner), label(v.Dealer))
	for _, s := range v.Seats {
		if s.Seat == me.ID {
			fmt.Fprintf(&b, "Your cards: %s.\n", strings.Join(s.Cards, " "))
		}
	}

	// Every player's name and bio, which the others read as they play.
	b.WriteString("\nPlayers:\n")
	modelseat.WritePlayers(&b, d, me.ID)

	b.WriteString("\nBids:\n")
	for _, s := range v.Seats {
		bid := "not yet"
		switch s.Bid {
		case "":
		case "nil":
			bid = "nil, to win no tricks"
		default:
			bid = s.Bid
		}
		fmt.Fprintf(&b, "- %s", label(s.Seat))
		if s.Seat == me.ID {
			b.WriteString(" (you)")
		} else if s.Seat == partner {
			b.WriteString(" (your partner)")
		}
		fmt.Fprintf(&b, ": %s; tricks won %d; cards left %d\n", bid, s.Tricks, s.Held)
	}
	tricks := func(side [2]engine.SeatID) int {
		n := 0
		for _, s := range v.Seats {
			if s.Seat == side[0] || s.Seat == side[1] {
				n += s.Tricks
			}
		}
		return n
	}
	fmt.Fprintf(&b, "\nYour side's contract is %d and it has won %d tricks. The other side, %s and %s, has a contract of %d and has won %d.\n",
		v.Contract[mySide], tricks(v.Sides[mySide]), label(other[0]), label(other[1]), v.Contract[1-mySide], tricks(other))
	fmt.Fprintf(&b, "The score is %d to your side, with %d bags, and %d to the other side, with %d bags.\n",
		v.Scores[mySide], v.Bags[mySide], v.Scores[1-mySide], v.Bags[1-mySide])
	if v.Broken {
		b.WriteString("Spades have been broken.\n")
	} else {
		b.WriteString("Spades have not been broken, so a spade may not be led unless you hold nothing else.\n")
	}

	if len(v.Trick) > 0 {
		b.WriteString("\nThe trick so far:\n")
		for i, c := range v.Trick {
			fmt.Fprintf(&b, "- %s played %s\n", label(v.TrickBy[i]), c)
		}
	} else if v.Phase == "playing" {
		b.WriteString("\nYou lead to the next trick.\n")
	}

	var said, done []string
	for _, e := range d.Log {
		switch e.Kind {
		case "say":
			var s struct{ Text string }
			_ = json.Unmarshal(e.Detail, &s)
			said = append(said, fmt.Sprintf("- %s says: %q", label(e.Seat), s.Text))
		case "trick":
			var t struct {
				Cards  []string
				Number int
			}
			_ = json.Unmarshal(e.Detail, &t)
			done = append(done, fmt.Sprintf("- Trick %d: %s, won by %s", t.Number, strings.Join(t.Cards, " "), label(e.Seat)))
		}
	}
	if len(done) > 0 {
		b.WriteString("\nTricks played this hand:\n" + strings.Join(done, "\n") + "\n")
	}
	if len(said) > 0 {
		b.WriteString("\nWhat has been said:\n" + strings.Join(said, "\n") + "\n")
	}

	if len(d.Recent) > 0 {
		b.WriteString("\nThe last hands:\n")
		for _, h := range d.Recent {
			var res result
			_ = json.Unmarshal(h.Summary, &res)
			s := res.Sides[mySide]
			made := "made it"
			if !s.Made {
				made = "missed it"
			}
			fmt.Fprintf(&b, "- Hand %d: your side bid %d, won %d and %s, scoring %d.\n", h.Number, s.Contract, s.Tricks, made, s.Points)
		}
	}
	b.WriteString("\nA bid is the number of tricks you expect to win, from 1 to 13, or nil to win none. Your partner's cards are hidden from you, and partners may not describe their hands to each other.")
	return b.String()
}
