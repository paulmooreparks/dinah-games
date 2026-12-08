package games

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// Players is the table's player port. It asks the model that plays a seat
// for an answer. The extension's backend implements it over the host's
// model services; tests use a stand-in, and no test starts a provider. An
// implementation reports usage even when it also returns an error.
type Players interface {
	Decide(ctx context.Context, seat Seat, d Decision) (Answer, error)
}

// Data is the table's data port. It keeps each table's saved state under
// the table's key. The extension's backend implements it over the host's
// data service.
type Data interface {
	// Load returns the saved state, or ErrNoTable when there is none.
	Load(ctx context.Context, key string) ([]byte, error)
	Save(ctx context.Context, key string, data []byte) error
}

// ErrNoTable is returned by Data.Load for a key with nothing saved.
var ErrNoTable = errors.New("there is no such table")

// ErrBusy refuses an action while another action on the table is asking a
// model for its move.
var ErrBusy = errors.New("the table is busy with another move")

// Status is where a table's play stands.
type Status string

const (
	Paused   Status = "paused"
	Playing  Status = "playing"
	Finished Status = "finished"
)

// SeatKind says who plays a seat.
type SeatKind string

const (
	PersonSeat SeatKind = "person"
	ModelSeat  SeatKind = "model"
)

// DefaultTurnLimit is a model seat's time for a move, the retry included,
// when the table's settings give none.
const DefaultTurnLimit = 120 * time.Second

// Settings are a table's choices. The zero value of each is its default.
type Settings struct {
	// Pace is the pause the window leaves between moves, so that a watcher
	// can follow play. The table only keeps it.
	Pace time.Duration `json:"pace,omitempty"`
	// TurnLimit is a model seat's time for a move, its retry included.
	TurnLimit time.Duration `json:"turnLimit,omitempty"`
	// UsageCap, when above zero, pauses the table at the end of the hand
	// in which the table's usage in UsageCapUnit reaches it. There is no
	// cap by default.
	UsageCapUnit string  `json:"usageCapUnit,omitempty"`
	UsageCap     float64 `json:"usageCap,omitempty"`
}

// SeatSpec describes a seat to add.
type SeatSpec struct {
	Kind     SeatKind
	Name     string
	Bio      string
	Provider string // for a model seat; the table only keeps it
	Model    string
}

// Seat is a seat at a table.
type Seat struct {
	ID       SeatID             `json:"id"`
	Kind     SeatKind           `json:"kind"`
	Name     string             `json:"name"`
	Bio      string             `json:"bio,omitempty"`
	Provider string             `json:"provider,omitempty"`
	Model    string             `json:"model,omitempty"`
	Joining  bool               `json:"joining,omitempty"` // sits down when the hand in progress ends
	Leaving  bool               `json:"leaving,omitempty"` // leaves when the hand in progress ends
	Left     bool               `json:"left,omitempty"`
	Usage    map[string]float64 `json:"usage,omitempty"`
	Moves    int                `json:"moves"`
	Faults   int                `json:"faults"` // moves the table made for the seat
}

func (s *Seat) active() bool { return !s.Left && !s.Joining }

// Decision is what a seat is asked.
type Decision struct {
	Hand  int             // the hand's number at the table
	Turn  Turn            // the decision and its options
	View  json.RawMessage // the hand as the deciding seat may see it
	Log   []Entry         // the hand's log as the deciding seat may see it
	Retry string          // the reason the last answer could not be played
}

// Answer is a seat's move, a line of talk beside it, and what the answer
// cost in the provider's own units.
type Answer struct {
	Move  Move
	Say   string
	Usage map[string]float64
}

// Entry is one line of a hand's log.
type Entry struct {
	Hand int `json:"hand"`
	Seq  int `json:"seq"`
	Event
}

// RecordedMove is a move as the table played it.
type RecordedMove struct {
	Seat     SeatID `json:"seat"`
	Hand     SeatID `json:"hand"`
	Move     Move   `json:"move"`
	Say      string `json:"say,omitempty"`
	Fallback bool   `json:"fallback,omitempty"`
	// Entries is the length of the hand's log after the move, so that a
	// replay shows the log as it stood.
	Entries int `json:"entries"`
}

// HandRecord is everything needed to replay a hand exactly.
type HandRecord struct {
	Number       int                `json:"number"`
	Seed         Seed               `json:"seed"`
	GameBefore   json.RawMessage    `json:"gameBefore,omitempty"`
	Seats        []SeatID           `json:"seats"`
	PersonSeated bool               `json:"personSeated,omitempty"`
	DealEntries  int                `json:"dealEntries"`
	Moves        []RecordedMove     `json:"moves"`
	Entries      []Entry            `json:"entries"`
	Summary      json.RawMessage    `json:"summary,omitempty"`
	Usage        map[string]float64 `json:"usage,omitempty"`
}

// TableUsage is what the model seats have used, per seat and in all.
type TableUsage struct {
	Seats map[SeatID]map[string]float64 `json:"seats"`
	Game  map[string]float64            `json:"game"`
}

type liveHand struct {
	hand   Hand
	record *HandRecord
}

// Table runs a game. It knows nothing of the game's rules. It seats
// players, deals hands through the rules, asks each turn's seat for a move
// with a clock for model seats, keeps a log tagged by who may see each
// line, and pauses or ends between hands.
//
// The table's window drives play. Each call that changes the table saves it
// through the data port before returning, so a window that closes, and
// with it cancels the action in progress, finds the table where the last
// completed action left it, mid-hand if need be, when it opens again.
type Table struct {
	mu         sync.Mutex
	key        string
	data       Data
	rules      Rules
	seeds      io.Reader
	settings   Settings
	seats      []*Seat
	status     Status
	pauseAsked bool
	endAsked   bool
	game       json.RawMessage
	standings  []Standing
	history    []HandRecord
	current    *liveHand
	last       *liveHand
	usage      map[string]float64
	asking     bool // a model is being asked for a move
}

// NewTable opens a new paused table and saves it. seeds is the source of
// each hand's seed; the backend passes crypto/rand.Reader.
func NewTable(ctx context.Context, data Data, key string, rules Rules, settings Settings, seeds io.Reader) (*Table, error) {
	t := &Table{key: key, data: data, rules: rules, seeds: seeds, settings: settings, status: Paused, usage: map[string]float64{}}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t, t.save(ctx)
}

// OpenTable loads a saved table, replaying a hand that was in progress.
func OpenTable(ctx context.Context, data Data, key string, rules Rules, seeds io.Reader) (*Table, error) {
	raw, err := data.Load(ctx, key)
	if err != nil {
		return nil, err
	}
	var s savedTable
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("reading the table: %w", err)
	}
	t := &Table{key: key, data: data, rules: rules, seeds: seeds, settings: s.Settings, seats: s.Seats, status: s.Status,
		pauseAsked: s.PauseAsked, endAsked: s.EndAsked, game: s.Game, standings: s.Standings, history: s.History, usage: s.Usage}
	if t.usage == nil {
		t.usage = map[string]float64{}
	}
	if s.Current != nil {
		h, err := rebuild(rules, s.Current, nil)
		if err != nil {
			return nil, err
		}
		if s.Current.Usage == nil {
			s.Current.Usage = map[string]float64{}
		}
		t.current = &liveHand{hand: h, record: s.Current}
	}
	if n := len(t.history); n > 0 {
		rec := t.history[n-1]
		if h, err := rebuild(rules, &rec, nil); err == nil {
			t.last = &liveHand{hand: h, record: &rec}
		}
	}
	return t, nil
}

type savedTable struct {
	Settings   Settings           `json:"settings"`
	Seats      []*Seat            `json:"seats"`
	Status     Status             `json:"status"`
	PauseAsked bool               `json:"pauseAsked,omitempty"`
	EndAsked   bool               `json:"endAsked,omitempty"`
	Game       json.RawMessage    `json:"game,omitempty"`
	Standings  []Standing         `json:"standings,omitempty"`
	Usage      map[string]float64 `json:"usage,omitempty"`
	History    []HandRecord       `json:"history"`
	Current    *HandRecord        `json:"current,omitempty"`
}

// save writes the table through the data port. The saved state holds the
// seed of a hand in progress, so the backend keeps it where only the
// table's owner can read it. The caller holds the lock.
func (t *Table) save(ctx context.Context) error {
	s := savedTable{Settings: t.settings, Seats: t.seats, Status: t.status, PauseAsked: t.pauseAsked, EndAsked: t.endAsked,
		Game: t.game, Standings: t.standings, Usage: t.usage, History: t.history}
	if t.current != nil {
		s.Current = t.current.record
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return t.data.Save(ctx, t.key, raw)
}

// change runs fn under the lock and saves the table when fn succeeds.
func (t *Table) change(ctx context.Context, fn func() error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := fn(); err != nil {
		return err
	}
	return t.save(ctx)
}

// AddSeat seats a player, at once between hands or when the hand in
// progress ends.
func (t *Table) AddSeat(ctx context.Context, spec SeatSpec) (SeatID, error) {
	var id SeatID
	err := t.change(ctx, func() error {
		if t.status == Finished {
			return errors.New("the game is over")
		}
		if spec.Kind != PersonSeat && spec.Kind != ModelSeat {
			return errors.New("a seat is a person or a model")
		}
		_, most := t.rules.SeatRange()
		n := 0
		for _, s := range t.seats {
			if !s.Left {
				n++
				if spec.Kind == PersonSeat && s.Kind == PersonSeat {
					return errors.New("a table has at most one person")
				}
			}
		}
		if n >= most {
			return fmt.Errorf("the table is full at %d players", most)
		}
		s := &Seat{ID: SeatID(len(t.seats) + 1), Kind: spec.Kind, Name: spec.Name, Bio: spec.Bio,
			Provider: spec.Provider, Model: spec.Model, Joining: t.current != nil}
		t.seats = append(t.seats, s)
		id = s.ID
		return nil
	})
	return id, err
}

// Play starts or resumes play. The window then calls Advance.
func (t *Table) Play(ctx context.Context) error {
	return t.change(ctx, func() error {
		if t.status == Finished {
			return errors.New("the game is over")
		}
		least, _ := t.rules.SeatRange()
		if n := len(t.activeSeats()); n < least && t.current == nil {
			return fmt.Errorf("the game needs %d players and has %d", least, n)
		}
		t.status, t.pauseAsked = Playing, false
		return nil
	})
}

// Pause asks the table to pause when the hand in progress ends, or at once
// between hands; a second call with on false takes it back.
func (t *Table) Pause(ctx context.Context, on bool) error {
	return t.change(ctx, func() error {
		t.pauseAsked = on
		if on && t.current == nil && t.status == Playing {
			t.status, t.pauseAsked = Paused, false
		}
		return nil
	})
}

// End asks the table to finish the game for good when the hand in
// progress ends, or at once between hands; a second call with on false
// takes it back.
func (t *Table) End(ctx context.Context, on bool) error {
	return t.change(ctx, func() error {
		t.endAsked = on
		if on && t.current == nil {
			t.status = Finished
		}
		return nil
	})
}

// Leave asks for a seat to leave when the hand in progress ends, or at
// once when it is not in a hand; a second call with on false takes it back.
func (t *Table) Leave(ctx context.Context, seat SeatID, on bool) error {
	return t.change(ctx, func() error {
		s := t.seat(seat)
		if s == nil || s.Left {
			return fmt.Errorf("there is no seat %d at the table", seat)
		}
		inHand := t.current != nil && slices.Contains(t.current.record.Seats, seat)
		if on && !inHand {
			s.Left, s.Joining, s.Leaving = true, false, false
			return nil
		}
		s.Leaving = on
		return nil
	})
}

// StepKind says what one Advance did.
type StepKind string

const (
	StepDealt    StepKind = "dealt"     // a hand was dealt
	StepMoved    StepKind = "moved"     // a model seat moved, or the table moved for it
	StepWaiting  StepKind = "waiting"   // the table waits for the person
	StepHandOver StepKind = "hand-over" // a hand ended
	StepStopped  StepKind = "stopped"   // the table is paused or finished
)

// Step is what one Advance did.
type Step struct {
	Kind   StepKind `json:"kind"`
	Hand   int      `json:"hand,omitempty"`
	Seat   SeatID   `json:"seat,omitempty"`
	Status Status   `json:"status"`
}

// Advance makes one step of play: it deals a hand, makes one model seat's
// move, or ends a hand, and saves the table. It makes no move for a person
// and reports that the table is waiting. When ctx ends while a model is
// being asked, nothing is played or saved and ctx's error is returned, so
// the table stays where the last step left it.
func (t *Table) Advance(ctx context.Context, players Players) (Step, error) {
	t.mu.Lock()
	if t.asking {
		t.mu.Unlock()
		return Step{}, ErrBusy
	}
	if t.current == nil {
		defer t.mu.Unlock()
		if t.status != Playing || t.stopBetweenHands() {
			return Step{Kind: StepStopped, Status: t.status}, t.save(ctx)
		}
		if err := t.startHand(); err != nil {
			return Step{}, err
		}
		return Step{Kind: StepDealt, Hand: t.current.record.Number, Status: t.status}, t.save(ctx)
	}
	cur := t.current
	turns := cur.hand.Turns()
	if len(turns) == 0 {
		defer t.mu.Unlock()
		n := cur.record.Number
		t.endHand()
		return Step{Kind: StepHandOver, Hand: n, Status: t.status}, t.save(ctx)
	}
	// The turns are taken one at a time, in the order the rules give.
	turn := turns[0]
	seat := t.seat(turn.Seat)
	if seat != nil && seat.Kind == PersonSeat {
		t.mu.Unlock()
		return Step{Kind: StepWaiting, Hand: cur.record.Number, Seat: turn.Seat, Status: t.status}, nil
	}
	if players == nil {
		t.mu.Unlock()
		return Step{}, errors.New("a model seat is to move and no player port was given")
	}
	t.asking = true
	var seatCopy Seat
	if seat != nil {
		seatCopy = *seat
	}
	dec := Decision{Hand: cur.record.Number, Turn: turn, View: cur.hand.View(Viewer{Seat: turn.Seat}),
		Log: visible(cur.record.Entries, Viewer{Seat: turn.Seat})}
	limit := t.settings.TurnLimit
	t.mu.Unlock()

	a, usage, fallback, reason, err := askModel(ctx, players, seatCopy, seat != nil, dec, limit, cur.hand)

	t.mu.Lock()
	defer t.mu.Unlock()
	t.asking = false
	t.addUsage(turn.Seat, cur.record, usage)
	if err != nil {
		return Step{}, err
	}
	t.play(cur, turn, a, fallback, reason)
	return Step{Kind: StepMoved, Hand: cur.record.Number, Seat: turn.Seat, Status: t.status}, t.save(ctx)
}

// Move plays the person's move and saves the table. A move the turn does
// not allow is refused with the reason and changes nothing.
func (t *Table) Move(ctx context.Context, seat SeatID, m Move, say string) error {
	return t.change(ctx, func() error {
		if t.current == nil {
			return ErrNotYourTurn
		}
		s := t.seat(seat)
		if s == nil || s.Kind != PersonSeat {
			return ErrNotYourTurn
		}
		turns := t.current.hand.Turns()
		if len(turns) == 0 || turns[0].Seat != seat {
			return ErrNotYourTurn
		}
		if err := turns[0].Allows(m); err != nil {
			return err
		}
		return t.apply(t.current, turns[0], Answer{Move: m, Say: say}, false, "")
	})
}

// askModel asks a model seat for its move within the turn limit, with one
// retry carrying the reason an answer could not be played. After that, or
// when the answer is late or the port fails, the rules' fallback is
// played. An error is returned only when ctx ends.
func askModel(ctx context.Context, players Players, seat Seat, exists bool, dec Decision, limit time.Duration, hand Hand) (Answer, map[string]float64, bool, string, error) {
	usage := map[string]float64{}
	if !exists {
		return Answer{Move: hand.Fallback(dec.Turn)}, usage, true, "the seat does not exist", nil
	}
	if limit <= 0 {
		limit = DefaultTurnLimit
	}
	tctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for try := 0; try < 2; try++ {
		a, err := decideWithin(tctx, players, seat, dec)
		for k, v := range a.Usage {
			usage[k] += v
		}
		if ctx.Err() != nil {
			return Answer{}, usage, false, "", ctx.Err()
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return Answer{Move: hand.Fallback(dec.Turn)}, usage, true, "no answer in time", nil
			}
			return Answer{Move: hand.Fallback(dec.Turn)}, usage, true, err.Error(), nil
		}
		reason := dec.Turn.Allows(a.Move)
		if reason == nil {
			return a, usage, false, "", nil
		}
		dec.Retry = fmt.Sprintf("%s: %v", describeMove(a.Move), reason)
	}
	return Answer{Move: hand.Fallback(dec.Turn)}, usage, true, dec.Retry, nil
}

// decideWithin asks the player port and stops waiting when ctx ends,
// whether or not the port honours ctx, so a stuck provider cannot hold the
// table.
func decideWithin(ctx context.Context, players Players, seat Seat, dec Decision) (Answer, error) {
	type result struct {
		a   Answer
		err error
	}
	ch := make(chan result, 1)
	go func() {
		a, err := players.Decide(ctx, seat, dec)
		ch <- result{a, err}
	}()
	select {
	case r := <-ch:
		return r.a, r.err
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}
}

func describeMove(m Move) string {
	s := m.Kind
	if m.Value != "" {
		s += " " + m.Value
	}
	if m.Amount != 0 {
		s += fmt.Sprintf(" %d", m.Amount)
	}
	return s
}

func (t *Table) seat(id SeatID) *Seat {
	if id < 1 || int(id) > len(t.seats) {
		return nil
	}
	return t.seats[id-1]
}

func (t *Table) activeSeats() []SeatID {
	var out []SeatID
	for _, s := range t.seats {
		if s.active() {
			out = append(out, s.ID)
		}
	}
	return out
}

// stopBetweenHands decides, with no hand in progress, whether play stops.
func (t *Table) stopBetweenHands() bool {
	least, _ := t.rules.SeatRange()
	switch {
	case t.endAsked:
		t.status = Finished
	case t.pauseAsked, t.capReached():
		t.status = Paused
	case len(t.activeSeats()) < least:
		// The game can go on once enough players sit down again.
		t.status = Paused
	default:
		return false
	}
	t.pauseAsked = false
	return true
}

func (t *Table) capReached() bool {
	return t.settings.UsageCap > 0 && t.usage[t.settings.UsageCapUnit] >= t.settings.UsageCap
}

func (t *Table) startHand() error {
	for _, s := range t.seats {
		s.Joining = false
	}
	seed, err := NewSeed(t.seeds)
	if err != nil {
		return err
	}
	rec := &HandRecord{Number: len(t.history) + 1, Seed: seed, GameBefore: t.game, Seats: t.activeSeats(), Usage: map[string]float64{}}
	for _, id := range rec.Seats {
		if t.seat(id).Kind == PersonSeat {
			rec.PersonSeated = true
		}
	}
	hand, events, err := t.rules.Deal(t.game, rec.Seats, seed)
	if err != nil {
		return err
	}
	addEntries(rec, events...)
	rec.DealEntries = len(rec.Entries)
	t.current = &liveHand{hand: hand, record: rec}
	return nil
}

func addEntries(rec *HandRecord, events ...Event) {
	for _, e := range events {
		rec.Entries = append(rec.Entries, Entry{Hand: rec.Number, Seq: len(rec.Entries) + 1, Event: e})
	}
}

func (t *Table) endHand() {
	cur := t.current
	res, _ := cur.hand.Result()
	rec := cur.record
	rec.Summary = res.Summary
	// The seed is shown once the hand is over, so anyone can check the deal.
	detail, _ := json.Marshal(map[string]string{"seed": hex.EncodeToString(rec.Seed[:])})
	addEntries(rec, Event{Kind: "seed", Audience: Everyone, Detail: detail})
	t.game = res.Game
	t.standings = res.Standings
	t.history = append(t.history, *rec)
	t.last, t.current = cur, nil
	for _, s := range t.seats {
		if s.Leaving {
			s.Left, s.Leaving = true, false
		}
	}
	if res.Over || t.endAsked {
		t.status = Finished
	}
}

func (t *Table) addUsage(seat SeatID, rec *HandRecord, u map[string]float64) {
	s := t.seat(seat)
	if s == nil || len(u) == 0 {
		return
	}
	if s.Usage == nil {
		s.Usage = map[string]float64{}
	}
	for k, v := range u {
		s.Usage[k] += v
		t.usage[k] += v
		rec.Usage[k] += v
	}
}

// play applies a model seat's answer to the hand, or the rules' fallback
// when the answer failed or the hand refuses it. A fallback the hand also
// refuses could only come from a fault in the rules; nothing is played
// then, and the turn is asked again.
func (t *Table) play(cur *liveHand, turn Turn, a Answer, fallback bool, reason string) {
	if fallback {
		_ = t.apply(cur, turn, a, true, reason)
		return
	}
	if err := t.apply(cur, turn, a, false, ""); err != nil {
		_ = t.apply(cur, turn, Answer{Move: cur.hand.Fallback(turn)}, true, err.Error())
	}
}

// apply plays a move and adds its talk, any fallback note and its events
// to the log. A move the hand refuses changes nothing.
func (t *Table) apply(cur *liveHand, turn Turn, a Answer, fallback bool, reason string) error {
	events, err := cur.hand.Apply(turn, a.Move)
	if err != nil {
		return err
	}
	rec := cur.record
	seat := t.seat(turn.Seat)
	if fallback {
		// A fallback is the table's move, so the seat's talk is not kept.
		a.Say = ""
		detail, _ := json.Marshal(map[string]string{"move": describeMove(a.Move), "reason": reason})
		addEntries(rec, Event{Kind: "fallback", Seat: turn.Seat, Audience: Everyone, Detail: detail})
		if seat != nil {
			seat.Faults++
		}
	}
	if a.Say != "" {
		detail, _ := json.Marshal(map[string]string{"text": a.Say})
		addEntries(rec, Event{Kind: "say", Seat: turn.Seat, Audience: Everyone, Detail: detail})
	}
	addEntries(rec, events...)
	if seat != nil {
		seat.Moves++
	}
	rec.Moves = append(rec.Moves, RecordedMove{Seat: turn.Seat, Hand: turn.Hand, Move: a.Move, Say: a.Say, Fallback: fallback, Entries: len(rec.Entries)})
	return nil
}
