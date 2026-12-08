package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// Everything the table returns is a copy, so that no caller can change the
// table's records without its lock or a save.

func copyUsage(m map[string]float64) map[string]float64 {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

func copyEntries(es []Entry) []Entry {
	out := make([]Entry, len(es))
	for i, e := range es {
		e.Audience.Seats = slices.Clone(e.Audience.Seats)
		e.Detail = slices.Clone(e.Detail)
		out[i] = e
	}
	return out
}

// seatOut copies a seat and fills in its usage. The caller holds the lock.
func (t *Table) seatOut(s *Seat) Seat {
	c := *s
	c.Usage = copyUsage(t.usage.Seats[s.ID])
	return c
}

// Seat returns a copy of a seat, or the zero Seat when there is none.
func (t *Table) Seat(id SeatID) Seat {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := t.s.seat(id); s != nil {
		return t.seatOut(s)
	}
	return Seat{}
}

// Seats returns a copy of every seat the table has had, those who left
// included.
func (t *Table) Seats() []Seat {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Seat, 0, len(t.s.seats))
	for _, s := range t.s.seats {
		out = append(out, t.seatOut(s))
	}
	return out
}

// Partnerships returns the rules' partnerships for the seated players.
func (t *Table) Partnerships() [][]SeatID {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rules.Partnerships(t.s.activeSeats())
}

func (t *Table) Status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.s.status
}

func (t *Table) Standings() []Standing {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.s.standings)
}

// History returns a copy of every finished hand's record, with its usage.
func (t *Table) History() []HandRecord {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]HandRecord, 0, len(t.s.history))
	for i := range t.s.history {
		c, err := copyRecord(&t.s.history[i])
		if err != nil {
			panic(err) // a record holds only plain values
		}
		c.Usage = copyUsage(t.usage.Hands[c.Number])
		out = append(out, *c)
	}
	return out
}

func (t *Table) Usage() TableUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.usageOut()
}

func (t *Table) usageOut() TableUsage {
	u := TableUsage{Seats: map[SeatID]map[string]float64{}, Game: maps.Clone(t.usage.Game)}
	for _, s := range t.s.seats {
		m := copyUsage(t.usage.Seats[s.ID])
		if m == nil {
			m = map[string]float64{}
		}
		u.Seats[s.ID] = m
	}
	return u
}

func visible(entries []Entry, v Viewer) []Entry {
	var out []Entry
	for _, e := range entries {
		if e.Audience.Sees(v) {
			out = append(out, e)
		}
	}
	return copyEntries(out)
}

// viewer gives a watcher the right to see every hand only while no person
// is seated.
func (t *Table) viewer(v Viewer) Viewer {
	if v.Watcher {
		for _, s := range t.s.seats {
			if !s.Left && s.Kind == PersonSeat {
				return Viewer{Seat: v.Seat}
			}
		}
	}
	return v
}

type tableView struct {
	Game         string          `json:"game"`
	Status       Status          `json:"status"`
	Settings     Settings        `json:"settings"`
	Seats        []Seat          `json:"seats"`
	Partnerships [][]SeatID      `json:"partnerships,omitempty"`
	Standings    []Standing      `json:"standings,omitempty"`
	Usage        TableUsage      `json:"usage"`
	HandNo       int             `json:"hand,omitempty"`
	Hand         json.RawMessage `json:"view,omitempty"`
	Log          []Entry         `json:"log,omitempty"`
	Turn         *Turn           `json:"turn,omitempty"`
	Pausing      bool            `json:"pausing,omitempty"`
	Ending       bool            `json:"ending,omitempty"`
}

// View returns the table as a viewer may see it: the seats, the standings,
// the usage, the hand in progress or else the last one, the log lines the
// viewer may read, and the viewer's own turn when the table waits for it.
func (t *Table) View(v Viewer) json.RawMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.s
	v = t.viewer(v)
	out := tableView{Game: t.rules.Name(), Status: s.status, Settings: s.settings, Standings: s.standings,
		Usage: t.usageOut(), Pausing: s.pauseAsked, Ending: s.endAsked, Partnerships: t.rules.Partnerships(s.activeSeats())}
	for _, seat := range s.seats {
		out.Seats = append(out.Seats, t.seatOut(seat))
	}
	lh := s.current
	if lh == nil {
		lh = s.last
	}
	if lh != nil {
		out.HandNo = lh.record.Number
		out.Hand = lh.hand.View(v)
		out.Log = visible(lh.record.Entries, v)
	}
	if s.current != nil && v.Seat != NoSeat {
		if turns := s.current.hand.Turns(); len(turns) > 0 && turns[0].Seat == v.Seat {
			turn := copyTurn(turns[0])
			out.Turn = &turn
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		panic(err) // the view holds only plain values
	}
	return raw
}

// ReplayStep is a hand as a viewer could see it at one point.
type ReplayStep struct {
	Hand    json.RawMessage `json:"view"`
	Entries []Entry         `json:"log"`
}

// Replay rebuilds a finished hand from its seed and moves, step by step,
// showing only what the viewer could see at the time. A watcher of a hand
// at which a person sat sees it as a viewer with no seat.
func (t *Table) Replay(number int, v Viewer) ([]ReplayStep, error) {
	t.mu.Lock()
	if number < 1 || number > len(t.s.history) {
		t.mu.Unlock()
		return nil, fmt.Errorf("there is no hand %d", number)
	}
	rec, err := copyRecord(&t.s.history[number-1])
	t.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if v.Watcher && rec.PersonSeated {
		v = Viewer{Seat: v.Seat}
	}
	var steps []ReplayStep
	_, err = Rebuild(t.rules, rec, func(h Hand, entries int) {
		steps = append(steps, ReplayStep{Hand: h.View(v), Entries: visible(rec.Entries[:entries], v)})
	})
	return steps, err
}

// Rebuild deals a recorded hand again from its seed and plays its moves,
// calling step, when it is not nil, after the deal and after each move
// with the length of the log at that point.
func Rebuild(rules Rules, rec *HandRecord, step func(h Hand, entries int)) (Hand, error) {
	hand, _, err := rules.Deal(rec.GameBefore, rec.Seats, rec.Seed)
	if err != nil {
		return nil, err
	}
	if step != nil {
		step(hand, rec.DealEntries)
	}
	for i, m := range rec.Moves {
		turns := hand.Turns()
		k := slices.IndexFunc(turns, func(t Turn) bool { return t.Seat == m.Seat && t.Hand == m.Hand })
		if k < 0 {
			return nil, fmt.Errorf("hand %d, move %d: seat %d was not to act", rec.Number, i+1, m.Seat)
		}
		if _, err := hand.Apply(turns[k], m.Move); err != nil {
			return nil, fmt.Errorf("hand %d, move %d: %w", rec.Number, i+1, err)
		}
		if step != nil {
			step(hand, m.Entries)
		}
	}
	return hand, nil
}
