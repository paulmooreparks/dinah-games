package games

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Seat returns a copy of a seat, or the zero Seat when there is none.
func (t *Table) Seat(id SeatID) Seat {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s := t.seat(id); s != nil {
		return *s
	}
	return Seat{}
}

// Partnerships returns the rules' partnerships for the seated players.
func (t *Table) Partnerships() [][]SeatID {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rules.Partnerships(t.activeSeats())
}

func (t *Table) Status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *Table) Standings() []Standing {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.standings)
}

func (t *Table) History() []HandRecord {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.history)
}

func (t *Table) Usage() TableUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.usageLocked()
}

func (t *Table) usageLocked() TableUsage {
	u := TableUsage{Seats: map[SeatID]map[string]float64{}, Game: map[string]float64{}}
	for _, s := range t.seats {
		m := map[string]float64{}
		for k, v := range s.Usage {
			m[k] = v
		}
		u.Seats[s.ID] = m
	}
	for k, v := range t.usage {
		u.Game[k] = v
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
	return out
}

// viewer gives a watcher the right to see every hand only while no person
// is seated.
func (t *Table) viewer(v Viewer) Viewer {
	if v.Watcher {
		for _, s := range t.seats {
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
	v = t.viewer(v)
	out := tableView{Game: t.rules.Name(), Status: t.status, Settings: t.settings, Standings: t.standings,
		Usage: t.usageLocked(), Pausing: t.pauseAsked, Ending: t.endAsked, Partnerships: t.rules.Partnerships(t.activeSeats())}
	for _, s := range t.seats {
		out.Seats = append(out.Seats, *s)
	}
	lh := t.current
	if lh == nil {
		lh = t.last
	}
	if lh != nil {
		out.HandNo = lh.record.Number
		out.Hand = lh.hand.View(v)
		out.Log = visible(lh.record.Entries, v)
	}
	if t.current != nil && v.Seat != NoSeat {
		if turns := t.current.hand.Turns(); len(turns) > 0 && turns[0].Seat == v.Seat {
			out.Turn = &turns[0]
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
	if number < 1 || number > len(t.history) {
		t.mu.Unlock()
		return nil, fmt.Errorf("there is no hand %d", number)
	}
	rec := t.history[number-1]
	t.mu.Unlock()
	if v.Watcher && rec.PersonSeated {
		v = Viewer{Seat: v.Seat}
	}
	var steps []ReplayStep
	_, err := rebuild(t.rules, &rec, func(h Hand, entries int) {
		steps = append(steps, ReplayStep{Hand: h.View(v), Entries: visible(rec.Entries[:entries], v)})
	})
	return steps, err
}

// rebuild deals a recorded hand again and plays its moves, calling step
// after the deal and after each move.
func rebuild(rules Rules, rec *HandRecord, step func(h Hand, entries int)) (Hand, error) {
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
