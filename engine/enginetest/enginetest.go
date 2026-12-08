// Package enginetest holds stand-ins for testing games on the engine's
// table: a data port in memory, model seats that never start a provider,
// and a driver that plays a table as its window would.
package enginetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/paulmooreparks/dinah-games/engine"
)

// MemData is a data port that keeps saved tables in memory. While FailSaves
// is set, every save fails.
type MemData struct {
	mu        sync.Mutex
	m         map[string][]byte
	Saves     int
	FailSaves bool
	// Max, when above zero, is the largest document the port takes.
	Max int
	// Fail, when set, is asked before every save and delete, and the
	// operation fails with its error when it returns one.
	Fail func(op, key string) error
}

// NewMemData returns an empty data port.
func NewMemData() *MemData { return &MemData{m: map[string][]byte{}} }

// ErrSaveFailed is the error of a save made while FailSaves is set.
var ErrSaveFailed = errors.New("the save failed")

func (d *MemData) Load(_ context.Context, key string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.m[key]
	if !ok {
		return nil, engine.ErrNoTable
	}
	return slices.Clone(v), nil
}

func (d *MemData) Save(ctx context.Context, key string, data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.FailSaves {
		return ErrSaveFailed
	}
	if d.Fail != nil {
		if err := d.Fail("save", key); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.Max > 0 && len(data) > d.Max {
		return fmt.Errorf("the document %s is %d bytes, over the limit of %d", key, len(data), d.Max)
	}
	d.m[key] = slices.Clone(data)
	d.Saves++
	return nil
}

// SetFailSaves turns failing saves on or off.
func (d *MemData) SetFailSaves(on bool) {
	d.mu.Lock()
	d.FailSaves = on
	d.mu.Unlock()
}

// Current returns the record of the hand in progress in a saved table, or
// nil when no hand is in progress.
func (d *MemData) Current(t testing.TB, id string) *engine.HandRecord {
	t.Helper()
	raw, err := d.Load(context.Background(), engine.TableKey(id))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Current *engine.HandRecord `json:"current"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s.Current
}

// StandIn plays a model seat. It picks a legal move from the turn's
// options, says a line now and then, and reports Usage tokens for every
// answer. A passive stand-in mostly checks, calls, passes or plays and bets
// or bids the least it may; an aggressive one picks any option and any
// amount. When Script is set it answers instead.
type StandIn struct {
	rnd        *rand.Rand
	Aggressive bool
	Usage      float64
	Script     func(ctx context.Context, d engine.Decision, call int) (engine.Answer, error)
	Calls      int               // every call, introductions and talk included
	Talks      int               // calls for talk between hands
	Seen       []engine.Decision // the move decisions asked
}

// StandIns is a player port with one stand-in per seat.
type StandIns struct {
	mu    sync.Mutex
	seats map[engine.SeatID]*StandIn
}

func NewStandIns() *StandIns { return &StandIns{seats: map[engine.SeatID]*StandIn{}} }

// Add gives a seat a stand-in whose choices follow from seed.
func (p *StandIns) Add(seat engine.SeatID, seed uint64, aggressive bool) *StandIn {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := &StandIn{rnd: rand.New(rand.NewPCG(seed, seed+1)), Aggressive: aggressive, Usage: 100}
	p.seats[seat] = s
	return s
}

// Seat returns a seat's stand-in.
func (p *StandIns) Seat(seat engine.SeatID) *StandIn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seats[seat]
}

// Seats returns every seat with a stand-in.
func (p *StandIns) Seats() map[engine.SeatID]*StandIn {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[engine.SeatID]*StandIn{}
	for k, v := range p.seats {
		out[k] = v
	}
	return out
}

func (p *StandIns) Decide(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
	p.mu.Lock()
	s := p.seats[seat.ID]
	if s == nil {
		p.mu.Unlock()
		return engine.Answer{}, errors.New("no stand-in for the seat")
	}
	s.Calls++
	call := s.Calls
	usage := map[string]float64{"tokens": s.Usage}
	switch d.Purpose {
	case engine.AskIntroduce:
		// Introductions and talk between hands never reach Script or Seen,
		// which are about moves.
		p.mu.Unlock()
		return engine.Answer{Name: fmt.Sprintf("Stand-in %d", seat.ID), Bio: "I play by the numbers.", Usage: usage}, nil
	case engine.AskTalk:
		s.Talks++
		p.mu.Unlock()
		return engine.Answer{Say: fmt.Sprintf("good hand, seat %d", seat.ID), Usage: usage}, nil
	}
	s.Seen = append(s.Seen, d)
	script := s.Script
	p.mu.Unlock()
	if script != nil {
		return script(ctx, d, call)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return s.pick(d, call), nil
}

func (s *StandIn) pick(d engine.Decision, call int) engine.Answer {
	opts := d.Turn.Options
	o := opts[s.rnd.IntN(len(opts))]
	if !s.Aggressive {
		r := s.rnd.IntN(10)
		for _, x := range opts {
			calm := x.Kind == "check" || x.Kind == "call" || x.Kind == "play" || x.Kind == "pass"
			if (r < 7 && calm) || (r == 7 && x.Ranged()) {
				o = x
				break
			}
		}
	}
	m := engine.Move{Kind: o.Kind, Value: o.Value}
	if o.Ranged() {
		m.Amount = o.Min
		if s.Aggressive {
			m.Amount = o.Min + s.rnd.IntN(o.Max-o.Min+1)
		}
	}
	a := engine.Answer{Move: m, Usage: map[string]float64{"tokens": s.Usage}}
	if s.rnd.IntN(4) == 0 {
		a.Say = fmt.Sprintf("line %d", call)
	}
	return a
}

// PlayersFunc is a player port made from a function.
type PlayersFunc func(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error)

func (f PlayersFunc) Decide(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
	return f(ctx, seat, d)
}

// SeedSource is a fixed source of seeds, so that a test deals the same
// cards every time.
func SeedSource(n uint64) *rand.ChaCha8 {
	var k [32]byte
	k[0] = byte(n)
	return rand.NewChaCha8(k)
}

// Drive calls Advance until the table stops, calling each after every
// step; each may return true to stop early. A person's turn fails the test
// unless person answers it.
func Drive(t testing.TB, tb *engine.Table, players engine.Players, each func(engine.Step) bool, person func(engine.Step)) {
	t.Helper()
	for guard := 0; guard < 200000; guard++ {
		st, err := tb.Advance(context.Background(), players)
		if err != nil {
			t.Fatal(err)
		}
		if each != nil && each(st) {
			return
		}
		switch st.Kind {
		case engine.StepStopped:
			return
		case engine.StepWaiting:
			if person == nil {
				t.Fatal("the table waits for a person in a test with none")
			}
			person(st)
		}
	}
	t.Fatal("the table never stopped")
}

// Deal calls Advance until a hand is dealt, after any introductions and
// talk between hands, and fails the test if the table stops first.
func Deal(t testing.TB, tb *engine.Table, players engine.Players) engine.Step {
	t.Helper()
	for guard := 0; guard < 100; guard++ {
		st, err := tb.Advance(context.Background(), players)
		if err != nil {
			t.Fatal(err)
		}
		switch st.Kind {
		case engine.StepDealt:
			return st
		case engine.StepStopped:
			t.Fatalf("the table stopped before dealing: %+v", st)
		}
	}
	t.Fatal("no hand was dealt")
	return engine.Step{}
}

// Delete removes a document.
func (d *MemData) Delete(_ context.Context, key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Fail != nil {
		if err := d.Fail("delete", key); err != nil {
			return err
		}
	}
	delete(d.m, key)
	return nil
}

// Count returns how many documents the port holds.
func (d *MemData) Count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.m)
}

// History loads every finished hand a table still keeps, oldest first.
func History(t testing.TB, tb *engine.Table) []engine.HandRecord {
	t.Helper()
	var out []engine.HandRecord
	for n := 1; n <= tb.Finished(); n++ {
		rec, err := tb.HandRecord(context.Background(), n)
		if errors.Is(err, engine.ErrPruned) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
	return out
}

// Names returns the names of the documents the port holds.
func (d *MemData) Names() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, 0, len(d.m))
	for k := range d.m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// FallbackNotesBound is the most the notes of n moves made for seats can
// take in a hand's record, for a game's size budget. public is the largest
// public fallback note the game can have, seat the widest seat number, and
// noteSize gives a note's size as stored. Each move has its public note and
// either its private detail or a marker that the detail was dropped, and
// the details kept add up to no more than engine.MaxFallbackDetail.
func FallbackNotesBound(n int, public engine.Event, seat engine.SeatID, noteSize func(engine.Event) int) int {
	marker := noteSize(engine.Event{Kind: "fallback-detail-dropped", Seat: seat, Audience: engine.OnlySeats(seat)})
	empty := json.RawMessage(`{"detail":""}`)
	kept := noteSize(engine.Event{Kind: "fallback-detail", Seat: seat, Audience: engine.OnlySeats(seat), Detail: empty}) - len(empty)
	return n*(noteSize(public)+max(marker, kept)) + engine.MaxFallbackDetail
}
