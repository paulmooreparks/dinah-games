// Package engine is the game-neutral engine shared by the Dinah Games
// extensions. The design is docs/design.md in this repository. The table
// never reads a card, a bid or a chip count. It asks a game's Rules to deal
// a Hand, asks the Hand whom to wait for and what each of them may do, and
// asks it what each viewer may see. The package uses no operating-system
// service, and it reaches models and storage only through the Players and
// Data ports.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// SeatID identifies a seat at a table. Seats are numbered from 1.
type SeatID int

// NoSeat is the seat of a viewer who is not sitting at the table.
const NoSeat SeatID = 0

// Seed is the secret from which one hand's shuffle is made. The table
// draws it from a cryptographic source, keeps it with the hand's record so
// that the hand replays exactly, and shows it to nobody until the hand is
// over, since it reveals the whole deck.
type Seed [32]byte

// NewSeed reads a seed from r. The table passes crypto/rand.Reader.
func NewSeed(r io.Reader) (Seed, error) {
	var s Seed
	if _, err := io.ReadFull(r, s[:]); err != nil {
		return Seed{}, fmt.Errorf("reading a seed: %w", err)
	}
	return s, nil
}

// Rules is one game. The table calls it and nothing else about the game.
type Rules interface {
	Name() string
	SeatRange() (min, max int)
	// Partnerships groups the seats that play together. It is nil when
	// every seat plays alone.
	Partnerships(seats []SeatID) [][]SeatID
	// Deal starts a hand for the given seats. game is the Game value of the
	// last hand's Result, or nil for a game's first hand; the table stores
	// it and passes it back without reading it. A seat that has left is
	// missing from seats, and the rules decide what becomes of its chips or
	// score. The events returned are those of the deal itself. Deal returns
	// ErrGameOver or ErrNeedPlayers, wrapped or not, when the seats given
	// cannot play a hand.
	Deal(game json.RawMessage, seats []SeatID, seed Seed) (Hand, []Event, error)
	// Prompt is the game's rules in words, for a model seat's system prompt.
	Prompt() string
}

// Hand is one deal, from the shuffle to the result.
type Hand interface {
	// Turns returns the decisions the table waits for. It is empty when the
	// hand is over.
	Turns() []Turn
	// Apply plays a move for a turn. A move the turn does not allow is
	// refused with the reason and changes nothing.
	Apply(t Turn, m Move) ([]Event, error)
	// View returns what the viewer may see, and nothing more.
	View(v Viewer) json.RawMessage
	// Fallback returns the move made for a seat that runs out of time or
	// of answers.
	Fallback(t Turn) Move
	// Result returns the hand's result once it is over.
	Result() (Result, bool)
}

// Turn is one decision the table waits for.
type Turn struct {
	Seat    SeatID   `json:"seat"`    // the seat that decides
	Hand    SeatID   `json:"hand"`    // the seat whose hand is played from; usually Seat
	Options []Option `json:"options"` // the only legal moves
}

// Option is one kind of legal move. When Max is above zero the option
// takes an amount from Min to Max, both included. When Value is set, the
// option is that card or bid, and a move must name it; options of one kind
// are told apart by their values. When Amount is set on an option that
// takes no range, it is the fixed amount the option moves, such as a
// call's, which a move need not give.
type Option struct {
	Kind   string `json:"kind"`
	Value  string `json:"value,omitempty"`
	Amount int    `json:"amount,omitempty"`
	Min    int    `json:"min,omitempty"`
	Max    int    `json:"max,omitempty"`
}

// Ranged reports whether the option takes an amount.
func (o Option) Ranged() bool { return o.Max > 0 }

// Move is a seat's answer to a turn. Value chooses among options of one
// kind that have values, and Amount is the amount of a ranged option.
type Move struct {
	Kind   string `json:"kind"`
	Value  string `json:"value,omitempty"`
	Amount int    `json:"amount,omitempty"`
}

// Allows checks a move against the turn's options and gives the reason
// when it is not one of them.
func (t Turn) Allows(m Move) error {
	_, err := t.Match(m)
	return err
}

// Match returns the one option a move matches, or the reason it matches
// none. A move matches an option of its kind when its value is the
// option's value, its amount is within a ranged option's range, and any
// amount it gives an option without a range is that option's fixed amount.
// A move must name the value of an option that has one: a card play or a
// bid that names no card or bid matches nothing, even when only one card
// or bid is allowed, since nothing says which was meant. Allows and
// Canonical both use Match, so a stored move is the option that was
// allowed.
func (t Turn) Match(m Move) (Option, error) {
	kindSeen := false
	var found []Option
	var rangeErr error
	for _, o := range t.Options {
		if o.Kind != m.Kind {
			continue
		}
		kindSeen = true
		if m.Value != o.Value {
			continue
		}
		if o.Ranged() {
			if m.Amount < o.Min || m.Amount > o.Max {
				rangeErr = fmt.Errorf("%s must be between %d and %d", m.Kind, o.Min, o.Max)
				continue
			}
		} else if m.Amount != 0 && m.Amount != o.Amount {
			continue
		}
		found = append(found, o)
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		return Option{}, fmt.Errorf("%s fits more than one of the moves allowed; say which", m.Kind)
	case rangeErr != nil:
		return Option{}, rangeErr
	case kindSeen && m.Value == "":
		return Option{}, fmt.Errorf("%s must say which one, giving the value of one of the %s moves allowed", m.Kind, m.Kind)
	case kindSeen:
		return Option{}, fmt.Errorf("%s %s is not allowed now", m.Kind, m.Value)
	}
	return Option{}, fmt.Errorf("%s is not allowed now", m.Kind)
}

// Canonical returns a move in the form that is stored, built from the one
// option it matches and nothing else: the option's kind, its own value,
// and the move's amount only when the option is ranged. An option's fixed
// amount is not stored, since its value, not its amount, tells it apart
// from other options of its kind. A move that matches no option is
// returned as it is.
func (t Turn) Canonical(m Move) Move {
	o, err := t.Match(m)
	if err != nil {
		return m
	}
	c := Move{Kind: o.Kind, Value: o.Value}
	if o.Ranged() {
		c.Amount = m.Amount
	}
	return c
}

// ErrNotYourTurn refuses a move for a seat the hand is not waiting for.
var ErrNotYourTurn = errors.New("that seat is not to act")

// ErrGameOver is returned by Rules.Deal when the game cannot go on with
// the seats it is given, such as a Hold 'Em game with one player left. The
// table then finishes the game.
var ErrGameOver = errors.New("the game is over")

// ErrNeedPlayers is returned by Rules.Deal when the game needs more
// players before the next hand, such as a Bridge table a player has left.
// The table then pauses until someone sits down.
var ErrNeedPlayers = errors.New("the game needs more players")

// Viewer is someone looking at the table.
type Viewer struct {
	Seat SeatID // the viewer's seat, or NoSeat
	// Watcher is set by the table only for a watcher of a table with no
	// person seated, who may see every hand.
	Watcher bool
}

// Audience says who may see an event: everyone, or only the seats listed,
// which may be one seat or a partnership. A watcher who may see every hand
// sees every event.
type Audience struct {
	Everyone bool     `json:"everyone,omitempty"`
	Seats    []SeatID `json:"seats,omitempty"`
}

// Sees reports whether the viewer may see an event with this audience.
func (a Audience) Sees(v Viewer) bool {
	return a.Everyone || v.Watcher || (v.Seat != NoSeat && slices.Contains(a.Seats, v.Seat))
}

// Everyone is the audience of a public event.
var Everyone = Audience{Everyone: true}

// OnlySeats is the audience of an event only the seats given may see.
func OnlySeats(seats ...SeatID) Audience { return Audience{Seats: seats} }

// Event is one entry in a hand's log, tagged with who may see it. Detail
// is the game's own record of the entry.
type Event struct {
	Kind     string          `json:"kind"`
	Seat     SeatID          `json:"seat,omitempty"`
	Audience Audience        `json:"audience"`
	Detail   json.RawMessage `json:"detail,omitempty"`
}

// Result is a finished hand.
type Result struct {
	// Game is the state the rules carry to the next hand. The table saves
	// it and passes it to the next Deal unread.
	Game json.RawMessage
	// InPlay lists the seats that can be dealt another hand.
	InPlay []SeatID
	// Over is set when the game has ended under its own rules.
	Over bool
	// Winners, when the game is over, are the seats that won it under its
	// own rules. The table uses them as they are.
	Winners []SeatID
	// Standings lists every seat the game has had, those who left included.
	Standings []Standing
	// Summary is what everyone may see of the hand's end.
	Summary json.RawMessage
}

// GamePartnerships is implemented by rules whose partnerships depend on
// the game so far, such as Spades, where a player who joins takes a vacant
// place in a partnership. The table prefers it to Rules.Partnerships.
type GamePartnerships interface {
	PartnershipsOf(game json.RawMessage, seats []SeatID) [][]SeatID
}

// Standing is a seat's place in the game: its chips or score, and whether
// it was dealt the hand just played.
type Standing struct {
	Seat  SeatID `json:"seat"`
	Score int    `json:"score"`
	Dealt bool   `json:"dealt"`
}
