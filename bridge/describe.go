package bridge

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// Describe puts a seat's situation into words for its model: its own hand,
// the dummy's hand once the opening lead has made it public, the auction
// with who made each call, the contract, the declarer and the
// vulnerability, the trick in play and the tricks won, the Chicago scores,
// and every player's name and bio. It is built from the seat's own view
// and the log lines the seat may see, so it holds no hand the seat may not
// see. When the seat decides for the dummy, it says so plainly.
func (r Rules) Describe(d engine.Decision, me engine.Seat) string {
	var v view
	_ = json.Unmarshal(d.View, &v)
	names := map[engine.SeatID]string{}
	for _, s := range d.Seats {
		names[s.ID] = s.Name
	}
	positions := map[engine.SeatID]string{}
	cardsOf := map[engine.SeatID][]string{}
	for _, s := range v.Seats {
		positions[s.Seat] = s.Position
		cardsOf[s.Seat] = s.Cards
	}
	label := func(id engine.SeatID) string { return fmt.Sprintf("seat %d (%s, %s)", id, names[id], positions[id]) }
	mySide := 0
	if v.Sides[1][0] == me.ID || v.Sides[1][1] == me.ID {
		mySide = 1
	}
	partner := v.Sides[mySide][0]
	if partner == me.ID {
		partner = v.Sides[mySide][1]
	}
	other := v.Sides[1-mySide]
	vulnerable := func(side int) string {
		if v.Vulnerable[side] {
			return "vulnerable"
		}
		return "not vulnerable"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Deal %d of 4 (hand %d at this table). You are seat %d, playing as %q, sitting %s, and your partner is %s. The dealer is %s.\n",
		v.Deal, d.Hand, me.ID, me.Name, positions[me.ID], label(partner), label(v.Dealer))
	fmt.Fprintf(&b, "Your side is %s, and the other side is %s.\n", vulnerable(mySide), vulnerable(1-mySide))
	fmt.Fprintf(&b, "Your cards: %s.\n", strings.Join(cardsOf[me.ID], " "))
	if v.Dummy != 0 && v.Dummy != me.ID && len(cardsOf[v.Dummy]) > 0 {
		whose := "the other side's dummy"
		if v.Dummy == partner {
			whose = "your partner, the dummy"
		}
		fmt.Fprintf(&b, "The dummy's cards, face up for everyone since the opening lead (%s, %s): %s.\n", label(v.Dummy), whose, strings.Join(cardsOf[v.Dummy], " "))
	}

	// Every player's name and bio, which the others read as they play.
	b.WriteString("\nPlayers:\n")
	modelseat.WritePlayers(&b, d, me.ID)

	b.WriteString("\nThe auction so far:\n")
	if len(v.Calls) == 0 {
		b.WriteString("- no calls yet\n")
	}
	for _, c := range v.Calls {
		who := label(c.Seat)
		switch c.Seat {
		case me.ID:
			who += " (you)"
		case partner:
			who += " (your partner)"
		}
		fmt.Fprintf(&b, "- %s: %s\n", who, callWords(c.Call))
	}
	if v.Contract != "" {
		fmt.Fprintf(&b, "\nThe contract is %s, declared by %s; %s is the dummy.\n", contractWords(v.Contract), label(v.Declarer), label(v.Dummy))
		switch v.Declarer {
		case me.ID:
			b.WriteString("You are the declarer: you play your own cards and the dummy's.\n")
		case partner:
			b.WriteString("Your partner is the declarer, and you are the dummy.\n")
		default:
			b.WriteString("You are defending.\n")
		}
		fmt.Fprintf(&b, "Tricks won this deal: your side %d, the other side %d.\n", v.Tricks[mySide], v.Tricks[1-mySide])
	}

	if len(v.Trick) > 0 {
		b.WriteString("\nThe trick so far:\n")
		for i, c := range v.Trick {
			fmt.Fprintf(&b, "- %s played %s\n", label(v.TrickBy[i]), c)
		}
	} else if v.Phase == "play" {
		if v.PlayingFrom != 0 {
			b.WriteString("\nThe dummy leads to the next trick.\n")
		} else {
			b.WriteString("\nYou lead to the next trick.\n")
		}
	}
	if v.PlayingFrom != 0 && v.Turn == me.ID {
		fmt.Fprintf(&b, "\nThis turn you are choosing a card from the dummy's hand, %s, not from your own. The cards you may play below are the dummy's.\n", label(v.PlayingFrom))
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
		b.WriteString("\nTricks played this deal:\n" + strings.Join(done, "\n") + "\n")
	}
	if len(said) > 0 {
		b.WriteString("\nWhat has been said:\n" + strings.Join(said, "\n") + "\n")
	}

	fmt.Fprintf(&b, "\nThe score: your side has %d in all, with a part score of %d toward game; the other side, %s and %s, has %d, with a part score of %d.\n",
		v.Totals[mySide], v.Below[mySide], label(other[0]), label(other[1]), v.Totals[1-mySide], v.Below[1-mySide])
	if len(d.Recent) > 0 {
		b.WriteString("\nThe last deals:\n")
		for _, h := range d.Recent {
			var s summary
			_ = json.Unmarshal(h.Summary, &s)
			if s.PassedOut {
				fmt.Fprintf(&b, "- Hand %d: passed out and dealt again.\n", h.Number)
				continue
			}
			result := "made it"
			if !s.Score.Made {
				result = "went down"
			}
			fmt.Fprintf(&b, "- Hand %d, deal %d: %s by %s, %d tricks to the declaring side, %s.\n", h.Number, s.Deal, contractWords(s.Contract), label(s.Declarer), s.Tricks, result)
		}
	}
	b.WriteString("\nBids are written as a level and a denomination: C clubs, D diamonds, H hearts, S spades, NT no trumps, so 4S is four spades. " +
		"Cards are written as a rank, 2 to 9, T, J, Q, K or A, followed by a suit in lower case: s, h, d or c. " +
		"Your partner's cards are hidden from you. In anything you say at the table, do not describe your hand or hint at it; your calls in the auction, and the cards you play, are the only way to tell your partner about it.")
	return b.String()
}

// callWords puts a call into words.
func callWords(call string) string {
	switch call {
	case "pass", "double", "redouble":
		return call
	}
	return contractWords(call)
}

// contractWords puts a bid or contract, such as 4S or 3NTX, into words.
func contractWords(c string) string {
	doubled := ""
	switch {
	case strings.HasSuffix(c, "XX"):
		c, doubled = strings.TrimSuffix(c, "XX"), ", redoubled"
	case strings.HasSuffix(c, "X"):
		c, doubled = strings.TrimSuffix(c, "X"), ", doubled"
	}
	level, s, err := parseBid(c)
	if err != nil {
		return c
	}
	denomination := [...]string{"clubs", "diamonds", "hearts", "spades", "no trumps"}[s]
	if level == 1 {
		denomination = [...]string{"club", "diamond", "heart", "spade", "no trump"}[s]
	}
	return fmt.Sprintf("%s (%d %s%s)", c, level, denomination, doubled)
}

// Interpret reads a call or a card in the forms a model is likely to write
// them, such as {"move": "bid", "value": "4s"}, {"move": "3NT"}, {"move":
// "x"} or {"move": "play", "value": "10h"}, and returns the move only when
// it is one the turn allows. Otherwise, and whenever a bid or card cannot
// be read, the shared reader reads the answer with the model's own value,
// so a move is never passed on without the value the model gave.
func (Rules) Interpret(fields map[string]any, t engine.Turn) (engine.Move, bool) {
	str := func(k string) string {
		s, _ := fields[k].(string)
		return strings.TrimSpace(s)
	}
	kind, value := strings.ToLower(str("move")), str("value")
	if value == "" {
		value = str("bid")
	}
	if value == "" {
		value = str("card")
	}
	var m engine.Move
	switch kind {
	case "x", "dbl":
		m = engine.Move{Kind: "double"}
	case "xx", "rdbl":
		m = engine.Move{Kind: "redouble"}
	case "pass", "double", "redouble":
		m = engine.Move{Kind: kind}
	case "bid":
		b := bidValue(value)
		if b == "" {
			return engine.Move{}, false
		}
		m = engine.Move{Kind: "bid", Value: b}
	case "play":
		c := cardValue(value)
		if c == "" {
			return engine.Move{}, false
		}
		m = engine.Move{Kind: "play", Value: c}
	default:
		if b := bidValue(kind); b != "" {
			m = engine.Move{Kind: "bid", Value: b}
		} else {
			return engine.Move{}, false
		}
	}
	if t.Allows(m) != nil {
		return engine.Move{}, false
	}
	return m, true
}

// bidValue writes a bid such as "4s", "4 S", "3nt" or "3n" as BidName does,
// or returns "" when it is not a bid.
func bidValue(s string) string {
	s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	if strings.HasSuffix(s, "N") {
		s += "T"
	}
	if _, _, err := parseBid(s); err != nil {
		return ""
	}
	return s
}

// cardValue writes a card such as "AS", "as" or "10h" as the cards package
// does: the rank in capitals, with T for ten, then the suit in lower case.
func cardValue(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	if strings.HasPrefix(s, "10") {
		s = "T" + s[2:]
	}
	if len(s) != 2 {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}
