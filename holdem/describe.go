package holdem

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// Describe puts a seat's situation into words for its model: its own
// cards, the board, every seat with its bio and chips, the betting and
// talk so far, and the last few hands. It is built from the seat's own
// view and the log lines the seat may see, so it holds nothing another
// seat holds.
func (Rules) Describe(d engine.Decision, me engine.Seat) string {
	var v holdemView
	_ = json.Unmarshal(d.View, &v)
	names := map[engine.SeatID]string{}
	bios := map[engine.SeatID]string{}
	for _, s := range d.Seats {
		names[s.ID], bios[s.ID] = s.Name, s.Bio
	}
	label := func(id engine.SeatID) string { return fmt.Sprintf("seat %d (%s)", id, names[id]) }

	var b strings.Builder
	fmt.Fprintf(&b, "Hand %d. Blinds %d/%d. You are seat %d, playing as %q.\n", d.Hand, v.Blinds[0], v.Blinds[1], me.ID, me.Name)
	for _, s := range v.Seats {
		if s.Seat != me.ID {
			continue
		}
		fmt.Fprintf(&b, "Your cards: %s.\n", strings.Join(s.Cards, " "))
		if len(v.Board) == 0 {
			b.WriteString("Board: none yet (preflop).\n")
		} else {
			fmt.Fprintf(&b, "Board: %s (%s).\n", strings.Join(v.Board, " "), v.Street)
		}
		if s.HandName != "" {
			fmt.Fprintf(&b, "Your best hand now: %s.\n", s.HandName)
		}
	}
	b.WriteString("\nPlayers, in seat order:\n")
	for _, s := range v.Seats {
		fmt.Fprintf(&b, "- Seat %d %q", s.Seat, names[s.Seat])
		if s.Seat == me.ID {
			b.WriteString(" (you)")
		}
		fmt.Fprintf(&b, ": stack %d, in this round %d, in the pot this hand %d", s.Stack, s.Bet, s.Total)
		var marks []string
		if s.Seat == v.Button {
			marks = append(marks, "button")
		}
		if s.Seat == v.SmallBlind {
			marks = append(marks, "small blind")
		}
		if s.Seat == v.BigBlind {
			marks = append(marks, "big blind")
		}
		if s.Folded {
			marks = append(marks, "folded")
		}
		if s.AllIn {
			marks = append(marks, "all in")
		}
		if len(marks) > 0 {
			fmt.Fprintf(&b, " [%s]", strings.Join(marks, ", "))
		}
		b.WriteString("\n")
		if bios[s.Seat] != "" {
			fmt.Fprintf(&b, "  Bio: %s\n", bios[s.Seat])
		}
	}
	fmt.Fprintf(&b, "\nPot: %d.\n", v.Pot)

	b.WriteString("\nThis hand so far:\n")
	street := ""
	for _, e := range d.Log {
		var dt holdemDetail
		_ = json.Unmarshal(e.Detail, &dt)
		var said struct{ Text, Reason, Name, Bio string }
		_ = json.Unmarshal(e.Detail, &said)
		line := ""
		switch e.Kind {
		case "small-blind":
			line = fmt.Sprintf("%s posts the small blind of %d", label(e.Seat), dt.Amount)
		case "big-blind":
			line = fmt.Sprintf("%s posts the big blind of %d", label(e.Seat), dt.Amount)
		case "fold":
			line = label(e.Seat) + " folds"
		case "check":
			line = label(e.Seat) + " checks"
		case "call":
			line = fmt.Sprintf("%s calls %d", label(e.Seat), dt.Amount)
		case "bet":
			line = fmt.Sprintf("%s bets %d", label(e.Seat), dt.To)
		case "raise":
			line = fmt.Sprintf("%s raises to %d", label(e.Seat), dt.To)
		case "say":
			line = fmt.Sprintf("%s says: %q", label(e.Seat), said.Text)
		case "fallback":
			line = fmt.Sprintf("the table moved for %s, which %s", label(e.Seat), said.Reason)
		case "introduce":
			line = fmt.Sprintf("%s introduced itself as %q", label(e.Seat), said.Name)
		case "flop", "turn", "river":
			line = fmt.Sprintf("the %s: %s", e.Kind, strings.Join(dt.Cards, " "))
		default:
			continue
		}
		if dt.Street != "" && dt.Street != street && e.Kind != "say" && e.Kind != "introduce" {
			street = dt.Street
			b.WriteString(street + ":\n")
		}
		b.WriteString("- " + line + "\n")
	}

	if len(d.Recent) > 0 {
		b.WriteString("\nThe last hands:\n")
		for _, h := range d.Recent {
			var sum holdemSummary
			_ = json.Unmarshal(h.Summary, &sum)
			var pots []string
			for _, p := range sum.Pots {
				var winners []string
				for _, w := range p.Winners {
					winners = append(winners, names[w])
				}
				s := fmt.Sprintf("%s won %d", strings.Join(winners, " and "), p.Amount)
				if p.Hand != "" {
					s += " with " + p.Hand
				}
				pots = append(pots, s)
			}
			fmt.Fprintf(&b, "- Hand %d: %s", h.Number, strings.Join(pots, "; "))
			var shown []string
			for _, s := range sum.Shown {
				shown = append(shown, names[s.Seat]+" "+strings.Join(s.Cards, " "))
			}
			if len(shown) > 0 {
				fmt.Fprintf(&b, ". Shown: %s", strings.Join(shown, ", "))
			}
			b.WriteString(".\n")
		}
	}
	b.WriteString("\nA bet or raise amount is the total you put in on this round, not the amount added.")
	return b.String()
}

// Interpret reads a model's move in poker's words: "action" or "move" is
// fold, check, call, bet, raise or all-in, and "amount" is the total for
// the round. A bet and a raise are the same move here, so either word
// takes whichever of the two the turn offers, and all-in with no amount
// is the most the seat may put in.
func (Rules) Interpret(fields map[string]any, t engine.Turn) (engine.Move, bool) {
	word := ""
	for _, k := range []string{"action", "move"} {
		if s, ok := fields[k].(string); ok && s != "" {
			word = strings.ToLower(strings.TrimSpace(s))
			break
		}
	}
	word = strings.TrimSuffix(word, " to")
	switch word {
	case "fold", "check", "call":
		return engine.Move{Kind: word}, true
	case "bet", "raise", "all-in", "allin", "all in", "shove":
	default:
		return engine.Move{}, false
	}
	for _, o := range t.Options {
		if !o.Ranged() {
			continue
		}
		m := engine.Move{Kind: o.Kind}
		if n, ok := modelseat.Number(fields["amount"]); ok {
			m.Amount = n
		} else if word != "bet" && word != "raise" {
			m.Amount = o.Max
		}
		return m, true
	}
	// No bet or raise is open; the word is kept so that the retry says so.
	return engine.Move{Kind: word}, true
}
