package engine

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Players is the table's player port. It asks the model that plays a seat
// for an answer. A Dinah Games extension implements it over the host's
// model services; tests use a stand-in, and no test starts a provider. An
// implementation reports usage even when it also returns an error.
type Players interface {
	Decide(ctx context.Context, seat Seat, d Decision) (Answer, error)
}

// Data is the table's data port. It keeps each table's saved state under
// the table's key. A Dinah Games extension implements it over the host's
// data service.
type Data interface {
	// Load returns the saved state, or ErrNoTable when there is none.
	Load(ctx context.Context, key string) ([]byte, error)
	// Save replaces the saved state. The table treats a change as made only
	// when Save returns nil.
	Save(ctx context.Context, key string, data []byte) error
	// Delete removes a saved document. Deleting one that does not exist is
	// not an error.
	Delete(ctx context.Context, key string) error
}

// TableKey is the name of a table's own document. The documents are the
// only record of what is stored: the documents named by TableKey are the
// tables, and those named by HandKey are their finished hands.
func TableKey(id string) string { return "table-" + id }

// Document is one document to save: its key and its content.
type Document struct {
	Key  string
	Data []byte
}

// Batcher is implemented by a data port that can save several documents
// as one step: one check for room that counts every new document, then
// every write, with nothing else let in between. A table finishes a hand
// through it, so that the hand's document and the table that records the
// hand as finished are published together.
type Batcher interface {
	SaveAll(ctx context.Context, docs []Document) error
}

// HandKey is the name of a finished hand's document, written once when the
// hand ends.
func HandKey(id string, number int) string { return fmt.Sprintf("hand-%s-%d", id, number) }

// ParseKey reads a document name made by TableKey or HandKey. It returns
// the table's ID and, for a hand, its number; ok is false for any other
// name.
func ParseKey(name string) (id string, hand int, ok bool) {
	if rest, found := strings.CutPrefix(name, "table-"); found && rest != "" {
		return rest, 0, true
	}
	rest, found := strings.CutPrefix(name, "hand-")
	if !found {
		return "", 0, false
	}
	i := strings.LastIndexByte(rest, '-')
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest[i+1:])
	if err != nil || n < 1 {
		return "", 0, false
	}
	return rest[:i], n, true
}

// MaxSeatsEver is how many seats a table may have in all, players who have
// left included. With the rules' own limit on players at once, it bounds
// the size of a saved table.
const MaxSeatsEver = 24

// MaxTalkPerHand is how many lines of talk a hand keeps. Talk beyond it is
// not logged, which bounds the size of a saved hand.
const MaxTalkPerHand = 50

// MaxTalk is the longest line of talk kept, in bytes.
const MaxTalk = 200

// MaxFallbackDetail bounds the private detail a hand keeps about the moves
// the table made for seats, in bytes as stored. Each such detail is at
// most 300 bytes before it is escaped as JSON, but a game whose hands have
// hundreds of decisions could keep hundreds of them, so the bound is on
// the hand's total, whatever its number of decisions.
const MaxFallbackDetail = 16 << 10

// DocumentBudget is the most a game's saved table or hand may reach at its
// worst: three quarters of Dinah's 1 MiB document limit, leaving room for
// the engine to grow. Every game's size budget test holds its worst case
// under it.
const DocumentBudget = 768 << 10

// maxUnits is how many usage units a table counts, and maxUnitName the
// longest unit name, in bytes. Providers report one or two.
const (
	maxUnits    = 8
	maxUnitName = 32
)

// ErrPruned is returned for a finished hand the table no longer keeps.
var ErrPruned = errors.New("that hand is no longer kept")

// ErrNoTable is returned by Data.Load for a key with nothing saved.
var ErrNoTable = errors.New("there is no such table")

// ErrUnplayable is wrapped by a player port's error when the model answered
// but the answer holds no move that can be read. The table sends the seat
// the reason and asks once more, as it does for an illegal move.
var ErrUnplayable = errors.New("the answer could not be played")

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
	// TalkBetweenHands asks each model seat for a line of talk after every
	// hand. It costs a model call per seat per hand, so it is off by default.
	TalkBetweenHands bool `json:"talkBetweenHands,omitempty"`
	// HandLimit, when above zero, ends the game at the end of the hand
	// that reaches it, so a game whose rules do not force an end still
	// ends. DefaultHandLimit gives each game's default.
	HandLimit int `json:"handLimit,omitempty"`
}

// MaxHandLimit is the largest hand limit a table may have.
const MaxHandLimit = 1000

// HandLimiter is implemented by rules that set a default hand limit for
// their tables, such as Spades, whose standard rules do not force an end.
type HandLimiter interface {
	DefaultHandLimit() int
}

// DefaultHandLimit returns a game's default hand limit, or 0 for none.
func DefaultHandLimit(rules Rules) int {
	if l, ok := rules.(HandLimiter); ok {
		return l.DefaultHandLimit()
	}
	return 0
}

// Winners returns the seats with the highest score in the standings; when
// several are level, they share the win.
func Winners(standings []Standing) []SeatID {
	if len(standings) == 0 {
		return nil
	}
	best := standings[0].Score
	for _, s := range standings[1:] {
		best = max(best, s.Score)
	}
	var out []SeatID
	for _, s := range standings {
		if s.Score == best {
			out = append(out, s.Seat)
		}
	}
	return out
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
	Usage    map[string]float64 `json:"usage,omitempty"` // filled in when a seat is read
	// Introduced says a model seat has been asked for its name and bio, so
	// that a model that declined is not asked again.
	Introduced bool `json:"introduced,omitempty"`
	Moves      int  `json:"moves"`
	Faults     int  `json:"faults"` // moves the table made for the seat
}

func (s *Seat) active() bool { return !s.Left && !s.Joining }

// Purpose says what a model seat is asked for.
type Purpose string

const (
	AskMove      Purpose = ""          // a move, with an optional line of talk
	AskIntroduce Purpose = "introduce" // a name and a bio, before the seat's first hand
	AskTalk      Purpose = "talk"      // an optional line of talk between hands
)

// SeatInfo is what every player may know about a seat.
type SeatInfo struct {
	ID   SeatID   `json:"id"`
	Kind SeatKind `json:"kind"`
	Name string   `json:"name"`
	Bio  string   `json:"bio,omitempty"`
	Left bool     `json:"left,omitempty"`
}

// HandSummary is what everyone may see of a finished hand.
type HandSummary struct {
	Number  int             `json:"number"`
	Summary json.RawMessage `json:"summary"`
}

// Decision is what a seat is asked.
type Decision struct {
	Purpose Purpose
	Hand    int             // the hand's number at the table
	Turn    Turn            // the decision and its options, for a move
	View    json.RawMessage // the hand as the deciding seat may see it
	Log     []Entry         // the log lines the deciding seat may see
	Seats   []SeatInfo      // every seat, with its name and bio
	Recent  []HandSummary   // the last few finished hands
	Players int             // how many players are seated
	Retry   string          // the reason the last answer could not be played
}

// Answer is a seat's move, a line of talk beside it, its name and bio when
// it was asked to introduce itself, and what the answer cost in the
// provider's own units.
type Answer struct {
	Move  Move
	Say   string
	Name  string
	Bio   string
	Usage map[string]float64
}

// recentHands is how many finished hands a decision summarises.
const recentHands = 3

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
	Say      string `json:"-"` // kept once, as a note; Rebuild fills it in
	Fallback bool   `json:"fallback,omitempty"`
	// Entries is the length of the hand's log after the move, so that a
	// replay shows the log as it stood. It is not stored; Rebuild works it
	// out again.
	Entries int `json:"-"`
}

// Note is a line the table added to a hand's log, as opposed to an event of
// the rules: talk, a move the table made for a seat, an introduction, or
// the seed. At is the index of the move it comes before, -1 for before the
// deal, and the number of moves for after the last move.
type Note struct {
	At    int   `json:"at"`
	Event Event `json:"event"`
}

// HandRecord is everything needed to replay a hand exactly. It is stored
// compactly, as its seed, its moves and the table's notes; Rebuild deals
// the hand again and works out its log, Entries, from those.
type HandRecord struct {
	Number       int                `json:"number"`
	Seed         Seed               `json:"seed"`
	GameBefore   json.RawMessage    `json:"gameBefore,omitempty"`
	Seats        []SeatID           `json:"seats"`
	PersonSeated bool               `json:"personSeated,omitempty"`
	Moves        []RecordedMove     `json:"moves"`
	Notes        []Note             `json:"notes,omitempty"`
	Summary      json.RawMessage    `json:"summary,omitempty"`
	Usage        map[string]float64 `json:"usage,omitempty"` // filled in when a record is read
	DealEntries  int                `json:"-"`
	Entries      []Entry            `json:"-"`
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

// state is everything about a table that a change can alter. A change is
// made on a staged copy, which becomes the table's state only after it has
// been saved.
type state struct {
	settings   Settings
	seats      []*Seat
	status     Status
	pauseAsked bool
	endAsked   bool
	game       json.RawMessage
	standings  []Standing
	winners    []SeatID        // when the game has finished
	hands      int             // hands dealt, the one in progress included
	recent     []HandSummary   // the last few finished hands, for requests
	played     time.Time       // when a hand last ended
	meta       json.RawMessage // the owner's own record
	lobby      []Event         // talk between hands, logged with the next hand
	talkDue    []SeatID        // seats still to be asked for talk between hands
	current    *liveHand
	last       *liveHand // never changed once its hand is over
}

// usageBook is what the model seats have used. It is kept apart from the
// staged state so that usage is counted when a provider reports it, even
// when the move it came with is never played or its save fails. It is
// saved with the table at every save. Usage reported after the backend
// that asked has stopped is lost; Dinah's own usage readout still counts
// every call.
type usageBook struct {
	Game  map[string]float64            `json:"game,omitempty"`
	Seats map[SeatID]map[string]float64 `json:"seats,omitempty"`
	Hands map[int]map[string]float64    `json:"hands,omitempty"`
}

func newUsageBook() usageBook {
	return usageBook{Game: map[string]float64{}, Seats: map[SeatID]map[string]float64{}, Hands: map[int]map[string]float64{}}
}

// unitOther counts the usage of units past the first maxUnits-1.
const unitOther = "other"

// units counts the distinct units other than unitOther in the book and in
// the units about to be added.
func (b *usageBook) units(adding map[string]float64) int {
	n := 0
	for k := range b.Game {
		if k != unitOther {
			n++
		}
	}
	for k := range adding {
		if _, known := b.Game[k]; !known && k != unitOther {
			n++
		}
	}
	return n
}

func (b *usageBook) add(seat SeatID, hand int, u map[string]float64) {
	// At most maxUnits keys, unitOther among them: a unit past the first
	// maxUnits-1 is counted as unitOther.
	clean := map[string]float64{}
	for k, v := range u {
		k = clipBytes(k, maxUnitName)
		_, known := b.Game[k]
		_, seen := clean[k]
		if !known && !seen && k != unitOther && b.units(clean) >= maxUnits-1 {
			k = unitOther
		}
		clean[k] += v
	}
	u = clean
	if b.Seats[seat] == nil {
		b.Seats[seat] = map[string]float64{}
	}
	if b.Hands[hand] == nil {
		b.Hands[hand] = map[string]float64{}
	}
	for k, v := range u {
		b.Game[k] += v
		b.Seats[seat][k] += v
		b.Hands[hand][k] += v
	}
}

// Table runs a game. It knows nothing of the game's rules. It seats
// players, deals hands through the rules, asks each turn's seat for a move
// with a clock for model seats, keeps a log tagged by who may see each
// line, and pauses or ends between hands.
//
// The table's window drives play. Every call that changes the table saves
// it through the data port before the change takes effect, so a window
// that closes, and with it cancels the action in progress, finds the table
// where the last completed action left it, mid-hand if need be, when it
// opens again. A Dinah Games backend keeps each open table in memory, so
// that usage reported during a cancelled action is saved by the next one.
type Table struct {
	mu     sync.Mutex
	id     string
	now    func() time.Time
	data   Data
	rules  Rules
	seeds  io.Reader
	s      *state
	usage  usageBook
	asking bool // a model is being asked for a move
}

type savedTable struct {
	Settings   Settings        `json:"settings"`
	Seats      []*Seat         `json:"seats"`
	Status     Status          `json:"status"`
	PauseAsked bool            `json:"pauseAsked,omitempty"`
	EndAsked   bool            `json:"endAsked,omitempty"`
	Game       json.RawMessage `json:"game,omitempty"`
	Standings  []Standing      `json:"standings,omitempty"`
	Winners    []SeatID        `json:"winners,omitempty"`
	Hands      int             `json:"hands,omitempty"`
	Recent     []HandSummary   `json:"recent,omitempty"`
	Played     time.Time       `json:"played,omitempty"` // when a hand last ended
	Meta       json.RawMessage `json:"meta,omitempty"`   // the owner's own record
	Lobby      []Event         `json:"lobby,omitempty"`
	TalkDue    []SeatID        `json:"talkDue,omitempty"`
	Current    *HandRecord     `json:"current,omitempty"`
	Usage      usageBook       `json:"usage"`
}

// NewTable opens a new paused table with no seats and saves it. seeds is
// the source of each hand's seed; a backend passes crypto/rand.Reader.
func NewTable(ctx context.Context, data Data, id string, rules Rules, settings Settings, seeds io.Reader) (*Table, error) {
	return CreateTable(ctx, data, id, rules, settings, seeds, nil, nil, false)
}

// CreateTable makes a table with its seats, playing at once when play is
// set, and saves it in one write, so a failure leaves either the whole
// table or nothing. meta is the owner's own record, kept with the table.
// The seats are checked as AddSeat checks them, before anything is written.
func CreateTable(ctx context.Context, data Data, id string, rules Rules, settings Settings, seeds io.Reader, meta json.RawMessage, seats []SeatSpec, play bool) (*Table, error) {
	if settings.HandLimit < 0 || settings.HandLimit > MaxHandLimit {
		return nil, fmt.Errorf("a hand limit is from 0, for none, to %d", MaxHandLimit)
	}
	t := &Table{id: id, now: time.Now, data: data, rules: rules, seeds: seeds, usage: newUsageBook()}
	s := &state{settings: settings, status: Paused, meta: slices.Clone(meta)}
	for _, spec := range seats {
		if _, err := s.addSeat(rules, spec); err != nil {
			return nil, err
		}
	}
	if play {
		if err := s.startPlay(rules); err != nil {
			return nil, err
		}
	}
	if err := t.save(ctx, s); err != nil {
		return nil, err
	}
	t.s = s
	return t, nil
}

// TableInfo is what can be read from a saved table without its rules.
// Which finished hands a table keeps is not in it: the hand documents that
// exist are the hands kept.
type TableInfo struct {
	Meta     json.RawMessage
	Finished int  // the last finished hand, or 0
	Hands    int  // hands dealt, the one in progress included
	Playing  bool // a hand is in progress
	Played   time.Time
}

// Peek reads a saved table's owner record and the hands it keeps.
func Peek(raw []byte) (TableInfo, error) {
	var sv struct {
		Meta    json.RawMessage `json:"meta"`
		Hands   int             `json:"hands"`
		Played  time.Time       `json:"played"`
		Current json.RawMessage `json:"current"`
	}
	if err := json.Unmarshal(raw, &sv); err != nil {
		return TableInfo{}, fmt.Errorf("reading the table: %w", err)
	}
	info := TableInfo{Meta: sv.Meta, Finished: sv.Hands, Hands: sv.Hands, Played: sv.Played}
	if len(sv.Current) > 0 && string(sv.Current) != "null" {
		info.Finished--
		info.Playing = true
	}
	return info, nil
}

// Refers reports whether a table with this info may have a hand's
// document: any finished hand, and, only while that hand is in progress,
// the hand being finished, whose document is written before the table
// that records its end. A finished hand whose document is gone was pruned.
func (i TableInfo) Refers(hand int) bool {
	return (hand >= 1 && hand <= i.Finished) || (i.Playing && hand == i.Hands)
}

// OpenTable loads a saved table, replaying a hand that was in progress.
func OpenTable(ctx context.Context, data Data, id string, rules Rules, seeds io.Reader) (*Table, error) {
	raw, err := data.Load(ctx, TableKey(id))
	if err != nil {
		return nil, err
	}
	var sv savedTable
	if err := json.Unmarshal(raw, &sv); err != nil {
		return nil, fmt.Errorf("reading the table: %w", err)
	}
	s := &state{settings: sv.Settings, seats: sv.Seats, status: sv.Status, pauseAsked: sv.PauseAsked, endAsked: sv.EndAsked,
		game: sv.Game, standings: sv.Standings, winners: sv.Winners, hands: sv.Hands, recent: sv.Recent, lobby: sv.Lobby, talkDue: sv.TalkDue,
		played: sv.Played, meta: sv.Meta}
	if sv.Current != nil {
		h, err := Rebuild(rules, sv.Current, nil)
		if err != nil {
			return nil, err
		}
		s.current = &liveHand{hand: h, record: sv.Current}
	}
	// The last finished hand, for the view between hands, is read from its
	// own document when it is still kept.
	if last := s.finished(); last > 0 {
		if raw, err := data.Load(ctx, HandKey(id, last)); err == nil {
			var rec HandRecord
			if json.Unmarshal(raw, &rec) == nil {
				if h, err := Rebuild(rules, &rec, nil); err == nil {
					s.last = &liveHand{hand: h, record: &rec}
				}
			}
		}
	}
	book := newUsageBook()
	for k, v := range sv.Usage.Game {
		book.Game[k] = v
	}
	for seat, m := range sv.Usage.Seats {
		book.Seats[seat] = m
	}
	for hand, m := range sv.Usage.Hands {
		book.Hands[hand] = m
	}
	return &Table{id: id, now: time.Now, data: data, rules: rules, seeds: seeds, s: s, usage: book}, nil
}

// save writes a state and the usage through the data port. The saved
// state holds the seed of a hand in progress, so a backend keeps it where
// only the table's owner can read it. The caller holds the lock.
func (t *Table) save(ctx context.Context, s *state) error {
	raw, err := t.encode(s)
	if err != nil {
		return err
	}
	return t.data.Save(ctx, TableKey(t.id), raw)
}

// encode writes a state and the usage as the table's saved document. The
// caller holds the lock.
func (t *Table) encode(s *state) ([]byte, error) {
	sv := savedTable{Settings: s.settings, Seats: s.seats, Status: s.status, PauseAsked: s.pauseAsked, EndAsked: s.endAsked,
		Game: s.game, Standings: s.standings, Winners: s.winners, Hands: s.hands, Recent: s.recent, Lobby: s.lobby, TalkDue: s.talkDue,
		Played: s.played, Meta: s.meta, Usage: t.usage}
	if s.current != nil {
		sv.Current = s.current.record
	}
	return json.Marshal(sv)
}

// stage copies the table's state for a change. Finished records and the
// last hand are shared, since nothing changes them; everything a change
// can alter is copied, and the hand in progress is rebuilt from a copy of
// its record. The caller holds the lock.
func (t *Table) stage() (*state, error) {
	old := t.s
	s := *old
	s.seats = make([]*Seat, len(old.seats))
	for i, seat := range old.seats {
		c := *seat
		s.seats[i] = &c
	}
	s.standings = slices.Clone(old.standings)
	s.recent = slices.Clip(old.recent)
	s.lobby = slices.Clip(old.lobby)
	s.talkDue = slices.Clone(old.talkDue)
	s.game = slices.Clone(old.game)
	if old.current != nil {
		rec, err := copyRecord(old.current.record)
		if err != nil {
			return nil, err
		}
		h, err := Rebuild(t.rules, rec, nil)
		if err != nil {
			return nil, err
		}
		s.current = &liveHand{hand: h, record: rec}
	}
	return &s, nil
}

func copyRecord(r *HandRecord) (*HandRecord, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var c HandRecord
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// commit makes a change on a staged copy, saves it, and only then makes it
// the table's state. A change whose save fails is dropped. The caller
// holds the lock.
func (t *Table) commit(ctx context.Context, fn func(s *state) error) error {
	s, err := t.stage()
	if err != nil {
		return err
	}
	if err := fn(s); err != nil {
		return err
	}
	if err := t.save(ctx, s); err != nil {
		return err
	}
	t.s = s
	return nil
}

// commitWith makes a change that also writes other documents, saved before
// the table that refers to them. Through a Batcher they are saved with the
// table as one step; otherwise one at a time, the table last. Either way
// the change takes effect only when every save has succeeded. The caller
// holds the lock.
func (t *Table) commitWith(ctx context.Context, fn func(s *state) ([]Document, error)) error {
	s, err := t.stage()
	if err != nil {
		return err
	}
	docs, err := fn(s)
	if err != nil {
		return err
	}
	raw, err := t.encode(s)
	if err != nil {
		return err
	}
	docs = append(docs, Document{Key: TableKey(t.id), Data: raw})
	if b, ok := t.data.(Batcher); ok {
		err = b.SaveAll(ctx, docs)
	} else {
		for _, d := range docs {
			if err = t.data.Save(ctx, d.Key, d.Data); err != nil {
				break
			}
		}
	}
	if err != nil {
		return err
	}
	t.s = s
	return nil
}

func (t *Table) change(ctx context.Context, fn func(s *state) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.commit(ctx, fn)
}

// AddSeat seats a player, at once between hands or when the hand in
// progress ends.
func (t *Table) AddSeat(ctx context.Context, spec SeatSpec) (SeatID, error) {
	var id SeatID
	err := t.change(ctx, func(s *state) error {
		var err error
		id, err = s.addSeat(t.rules, spec)
		return err
	})
	return id, err
}

// Limits on what a seat may say about itself, in bytes, which bound a
// saved table.
const (
	seatNameMax = 40
	seatBioMax  = 400
	seatTextMax = 100
)

func (s *state) addSeat(rules Rules, spec SeatSpec) (SeatID, error) {
	if s.status == Finished {
		return NoSeat, ErrGameOver
	}
	if spec.Kind != PersonSeat && spec.Kind != ModelSeat {
		return NoSeat, errors.New("a seat is a person or a model")
	}
	if len(spec.Name) > seatNameMax || len(spec.Bio) > seatBioMax || len(spec.Provider) > seatTextMax || len(spec.Model) > seatTextMax {
		return NoSeat, errors.New("a seat's name, bio, provider or model is too long")
	}
	if len(s.seats) >= MaxSeatsEver {
		return NoSeat, fmt.Errorf("a table seats at most %d players in all", MaxSeatsEver)
	}
	_, most := rules.SeatRange()
	n := 0
	for _, seat := range s.seats {
		if !seat.Left {
			n++
			if spec.Kind == PersonSeat && seat.Kind == PersonSeat {
				return NoSeat, errors.New("a table has at most one person")
			}
		}
	}
	if n >= most {
		return NoSeat, fmt.Errorf("the table is full at %d players", most)
	}
	seat := &Seat{ID: SeatID(len(s.seats) + 1), Kind: spec.Kind, Name: spec.Name, Bio: spec.Bio,
		Provider: spec.Provider, Model: spec.Model, Joining: s.current != nil}
	s.seats = append(s.seats, seat)
	return seat.ID, nil
}

// Play starts or resumes play. The window then calls Advance.
func (t *Table) Play(ctx context.Context) error {
	return t.change(ctx, func(s *state) error { return s.startPlay(t.rules) })
}

func (s *state) startPlay(rules Rules) error {
	if s.status == Finished {
		return ErrGameOver
	}
	least, _ := rules.SeatRange()
	if n := len(s.activeSeats()); n < least && s.current == nil {
		return fmt.Errorf("%w: it needs %d and has %d", ErrNeedPlayers, least, n)
	}
	s.status, s.pauseAsked = Playing, false
	return nil
}

// Meta returns the owner's own record of the table.
func (t *Table) Meta() json.RawMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.s.meta)
}

// ID returns the table's ID.
func (t *Table) ID() string { return t.id }

// SetClock replaces the clock that marks when a hand ended, for tests.
func (t *Table) SetClock(now func() time.Time) {
	t.mu.Lock()
	t.now = now
	t.mu.Unlock()
}

// Played returns when a hand of the table last ended.
func (t *Table) Played() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.s.played
}

// Pause asks the table to pause when the hand in progress ends, or at once
// between hands; a second call with on false takes it back.
func (t *Table) Pause(ctx context.Context, on bool) error {
	return t.change(ctx, func(s *state) error {
		s.pauseAsked = on
		if on && s.current == nil && s.status == Playing {
			s.status, s.pauseAsked = Paused, false
		}
		return nil
	})
}

// End asks the table to finish the game for good when the hand in
// progress ends, or at once between hands; a second call with on false
// takes it back.
func (t *Table) End(ctx context.Context, on bool) error {
	return t.change(ctx, func(s *state) error {
		s.endAsked = on
		if on && s.current == nil {
			s.finish(nil)
		}
		return nil
	})
}

// Leave asks for a seat to leave when the hand in progress ends, or at
// once when it is not in a hand; a second call with on false takes it back.
func (t *Table) Leave(ctx context.Context, seat SeatID, on bool) error {
	return t.change(ctx, func(s *state) error {
		st := s.seat(seat)
		if st == nil || st.Left {
			return fmt.Errorf("there is no seat %d at the table", seat)
		}
		inHand := s.current != nil && slices.Contains(s.current.record.Seats, seat)
		if on && !inHand {
			st.Left, st.Joining, st.Leaving = true, false, false
			return nil
		}
		st.Leaving = on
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
	// StepIntroduced says a model seat was asked for its name and bio.
	StepIntroduced StepKind = "introduced"
	// StepTalked says a model seat was asked for a line between hands.
	StepTalked StepKind = "talked"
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
// the table stays where the last step left it; the usage the model reports
// is still counted.
func (t *Table) Advance(ctx context.Context, players Players) (Step, error) {
	t.mu.Lock()
	if t.asking {
		t.mu.Unlock()
		return Step{}, ErrBusy
	}
	cur := t.s.current
	if cur == nil {
		if seat, purpose, ok := t.dueBetweenHands(); ok {
			return t.askBetweenHands(ctx, players, seat, purpose) // unlocks
		}
		defer t.mu.Unlock()
		return t.betweenHands(ctx)
	}
	turns := cur.hand.Turns()
	if len(turns) == 0 {
		defer t.mu.Unlock()
		n := cur.record.Number
		err := t.commitWith(ctx, func(s *state) ([]Document, error) {
			// The finished hand is written once, under a key of its own,
			// with the table that records it as finished.
			rec := s.endHand(t.now())
			// The hand's usage goes into its own document. Usage that
			// arrives later still counts for the seat and the game.
			rec.Usage = copyUsageMap(t.usage.Hands[n])
			raw, err := json.Marshal(rec)
			if err != nil {
				return nil, err
			}
			return []Document{{Key: HandKey(t.id, n), Data: raw}}, nil
		})
		if err == nil {
			for h := range t.usage.Hands {
				if h <= n {
					delete(t.usage.Hands, h)
				}
			}
		}
		return Step{Kind: StepHandOver, Hand: n, Status: t.s.status}, err
	}
	// The turns are taken one at a time, in the order the rules give.
	turn := turns[0]
	handNo := cur.record.Number
	seat := t.s.seat(turn.Seat)
	if seat != nil && seat.Kind == PersonSeat {
		defer t.mu.Unlock()
		return Step{Kind: StepWaiting, Hand: handNo, Seat: turn.Seat, Status: t.s.status}, nil
	}
	if players == nil {
		t.mu.Unlock()
		return Step{}, errors.New("a model seat is to move and no player port was given")
	}
	var seatCopy Seat
	if seat != nil {
		seatCopy = *seat
	}
	dec := t.s.decision(AskMove, turn.Seat)
	dec.Hand, dec.Turn, dec.View = handNo, copyTurn(turn), cur.hand.View(Viewer{Seat: turn.Seat})
	dec.Log = visible(cur.record.Entries, Viewer{Seat: turn.Seat})
	limit := t.s.settings.TurnLimit
	t.asking = true
	t.mu.Unlock()

	onUsage := func(u map[string]float64) {
		if len(u) == 0 {
			return
		}
		t.mu.Lock()
		t.usage.add(turn.Seat, handNo, u)
		t.mu.Unlock()
	}
	out := askModel(ctx, players, seatCopy, seat != nil, dec, limit, onUsage)

	t.mu.Lock()
	defer t.mu.Unlock()
	t.asking = false
	if out.err != nil {
		return Step{}, out.err
	}
	if t.s.current == nil || t.s.current.record.Number != handNo {
		return Step{}, errors.New("the hand ended while a model was asked")
	}
	err := t.commit(ctx, func(s *state) error { return s.play(turn, out) })
	return Step{Kind: StepMoved, Hand: handNo, Seat: turn.Seat, Status: t.s.status}, err
}

// dueBetweenHands returns the model seat to ask before the next hand is
// dealt: first a seat that has not introduced itself, then a seat due a
// line of talk. Nobody is asked while the table is stopping. The caller
// holds the lock.
func (t *Table) dueBetweenHands() (SeatID, Purpose, bool) {
	s := t.s
	if s.status != Playing || s.endAsked || s.pauseAsked || t.capReached() {
		return NoSeat, "", false
	}
	for _, seat := range s.seats {
		if seat.active() && seat.Kind == ModelSeat && !seat.Introduced {
			return seat.ID, AskIntroduce, true
		}
	}
	for _, id := range s.talkDue {
		if seat := s.seat(id); seat != nil && seat.active() {
			return id, AskTalk, true
		}
	}
	if len(s.talkDue) > 0 {
		// Every seat still due has left; the next step deals.
		return NoSeat, "", false
	}
	return NoSeat, "", false
}

// askBetweenHands asks a model seat for its introduction or a line of
// talk, with the seat's clock and no retry. A seat that does not answer
// usably is not asked again for the same thing. It is called with the lock
// held and releases it.
func (t *Table) askBetweenHands(ctx context.Context, players Players, id SeatID, purpose Purpose) (Step, error) {
	if players == nil {
		t.mu.Unlock()
		return Step{}, errors.New("a model seat is to be asked and no player port was given")
	}
	seat := *t.s.seat(id)
	dec := t.s.decision(purpose, id)
	if purpose == AskTalk && t.s.last != nil {
		dec.Log = append(visible(t.s.last.record.Entries, Viewer{Seat: id}), dec.Log...)
	}
	limit := t.s.settings.TurnLimit
	if limit <= 0 {
		limit = DefaultTurnLimit
	}
	handNo := t.s.hands
	t.asking = true
	t.mu.Unlock()

	onUsage := func(u map[string]float64) {
		if len(u) == 0 {
			return
		}
		t.mu.Lock()
		t.usage.add(id, handNo+1, u)
		t.mu.Unlock()
	}
	tctx, cancel := context.WithTimeout(ctx, limit)
	a, err := decideWithin(tctx, players, seat, dec, onUsage)
	cancel()

	t.mu.Lock()
	defer t.mu.Unlock()
	t.asking = false
	if ctx.Err() != nil {
		return Step{}, ctx.Err()
	}
	kind := StepIntroduced
	if purpose == AskTalk {
		kind = StepTalked
	}
	cerr := t.commit(ctx, func(s *state) error {
		st := s.seat(id)
		if st == nil {
			return nil
		}
		if purpose == AskIntroduce {
			st.Introduced = true
			if err == nil {
				if a.Name != "" {
					st.Name = clipBytes(a.Name, seatNameMax)
				}
				if a.Bio != "" {
					st.Bio = clipBytes(a.Bio, seatBioMax)
				}
				detail, _ := json.Marshal(map[string]string{"name": st.Name, "bio": st.Bio})
				s.lobby = append(s.lobby, Event{Kind: "introduce", Seat: id, Audience: Everyone, Detail: detail})
			}
			return nil
		}
		s.talkDue = slices.DeleteFunc(s.talkDue, func(x SeatID) bool { return x == id })
		if err == nil && a.Say != "" {
			said, _ := json.Marshal(map[string]string{"text": clipBytes(a.Say, MaxTalk)})
			s.lobby = append(s.lobby, Event{Kind: "say", Seat: id, Audience: Everyone, Detail: said})
		}
		return nil
	})
	return Step{Kind: kind, Hand: handNo, Seat: id, Status: t.s.status}, cerr
}

// decision fills in what every request to a seat holds: the seats with
// their names and bios, the last few hands, and the talk between hands
// the seat may see.
func (s *state) decision(purpose Purpose, seat SeatID) Decision {
	d := Decision{Purpose: purpose, Hand: s.hands}
	for _, st := range s.seats {
		d.Seats = append(d.Seats, SeatInfo{ID: st.ID, Kind: st.Kind, Name: st.Name, Bio: st.Bio, Left: st.Left})
		if st.active() {
			d.Players++
		}
	}
	for _, h := range s.recent {
		d.Recent = append(d.Recent, HandSummary{Number: h.Number, Summary: slices.Clone(h.Summary)})
	}
	for i, e := range s.lobby {
		if e.Audience.Sees(Viewer{Seat: seat}) {
			d.Log = append(d.Log, Entry{Hand: s.hands + 1, Seq: i + 1, Event: e})
		}
	}
	d.Log = copyEntries(d.Log)
	return d
}

// betweenHands deals the next hand, or stops when play should stop. The
// caller holds the lock.
func (t *Table) betweenHands(ctx context.Context) (Step, error) {
	if t.s.status != Playing {
		return Step{Kind: StepStopped, Status: t.s.status}, nil
	}
	kind := StepDealt
	err := t.commit(ctx, func(s *state) error {
		if s.stopBetweenHands(t.capReached()) {
			s.talkDue = nil
			kind = StepStopped
			return nil
		}
		err := s.startHand(t.rules, t.seeds)
		switch {
		case errors.Is(err, ErrGameOver):
			s.finish(nil)
			kind = StepStopped
			return nil
		case errors.Is(err, ErrNeedPlayers):
			s.status, kind = Paused, StepStopped
			return nil
		}
		return err
	})
	if err != nil {
		return Step{}, err
	}
	st := Step{Kind: kind, Status: t.s.status}
	if kind == StepDealt {
		st.Hand = t.s.current.record.Number
	}
	return st, nil
}

// Move plays the person's move and saves the table. A move the turn does
// not allow is refused with the reason and changes nothing.
func (t *Table) Move(ctx context.Context, seat SeatID, m Move, say string) error {
	return t.change(ctx, func(s *state) error {
		if s.current == nil {
			return ErrNotYourTurn
		}
		st := s.seat(seat)
		if st == nil || st.Kind != PersonSeat {
			return ErrNotYourTurn
		}
		turns := s.current.hand.Turns()
		if len(turns) == 0 || turns[0].Seat != seat {
			return ErrNotYourTurn
		}
		if err := turns[0].Allows(m); err != nil {
			return err
		}
		return s.apply(turns[0], Answer{Move: m, Say: say}, "", "")
	})
}

// Turn returns the turn the table is waiting on a seat for, if any.
func (t *Table) Turn(seat SeatID) (Turn, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.s.current == nil {
		return Turn{}, false
	}
	turns := t.s.current.hand.Turns()
	if len(turns) == 0 || turns[0].Seat != seat {
		return Turn{}, false
	}
	return copyTurn(turns[0]), true
}

func copyTurn(t Turn) Turn {
	t.Options = slices.Clone(t.Options)
	return t
}

// The public reasons the table gives when it moves for a model seat. They
// are the engine's own words, so nothing a provider or a model wrote
// reaches the other seats through them.
const (
	reasonLate     = "did not answer in time"
	reasonIllegal  = "answered with a move that is not allowed"
	reasonFailed   = "could not be asked for a move"
	reasonNoPlayer = "has no player"
)

// maxDetail bounds the private detail kept about a failed answer, in bytes.
const maxDetail = 300

// askOutcome is the result of asking a model seat. When fallback is set,
// the rules' fallback is played, public is the reason everyone sees, and
// detail is what only the seat itself may see.
type askOutcome struct {
	answer   Answer
	fallback bool
	public   string
	detail   string
	err      error
}

// askModel asks a model seat for its move within the turn limit, with one
// retry carrying the reason an answer could not be played. After that, or
// when the answer is late or the port fails, the table moves for the seat.
// Usage goes to onUsage whenever the port returns, even after the move is
// no longer wanted. An error is returned only when ctx ends.
func askModel(ctx context.Context, players Players, seat Seat, exists bool, dec Decision, limit time.Duration, onUsage func(map[string]float64)) askOutcome {
	if !exists {
		return askOutcome{fallback: true, public: reasonNoPlayer, detail: "the seat does not exist"}
	}
	if limit <= 0 {
		limit = DefaultTurnLimit
	}
	tctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for try := 0; try < 2; try++ {
		a, err := decideWithin(tctx, players, seat, dec, onUsage)
		if ctx.Err() != nil {
			return askOutcome{err: ctx.Err()}
		}
		if errors.Is(err, ErrUnplayable) {
			dec.Retry = bounded(err.Error())
			continue
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return askOutcome{fallback: true, public: reasonLate, detail: "no answer within " + limit.String()}
			}
			return askOutcome{fallback: true, public: reasonFailed, detail: bounded(err.Error())}
		}
		reason := dec.Turn.Allows(a.Move)
		if reason == nil {
			return askOutcome{answer: a}
		}
		dec.Retry = bounded(fmt.Sprintf("%s: %v", describeMove(a.Move), reason))
	}
	return askOutcome{fallback: true, public: reasonIllegal, detail: dec.Retry}
}

func bounded(s string) string { return clipBytes(s, maxDetail) }

// decideWithin asks the player port and stops waiting when ctx ends,
// whether or not the port honours ctx, so a stuck provider cannot hold the
// table. The port's usage goes to onUsage whenever the port returns.
func decideWithin(ctx context.Context, players Players, seat Seat, dec Decision, onUsage func(map[string]float64)) (Answer, error) {
	type result struct {
		a   Answer
		err error
	}
	ch := make(chan result, 1)
	go func() {
		a, err := players.Decide(ctx, seat, dec)
		onUsage(a.Usage)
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

func (t *Table) capReached() bool {
	st := t.s.settings
	return st.UsageCap > 0 && t.usage.Game[st.UsageCapUnit] >= st.UsageCap
}

func (s *state) seat(id SeatID) *Seat {
	if id < 1 || int(id) > len(s.seats) {
		return nil
	}
	return s.seats[id-1]
}

func (s *state) activeSeats() []SeatID {
	var out []SeatID
	for _, seat := range s.seats {
		if seat.active() {
			out = append(out, seat.ID)
		}
	}
	return out
}

// stopBetweenHands decides, with no hand in progress, whether play stops
// for an end, a pause or the usage cap. Whether the seats left can play is
// the rules' decision, made when the next hand is dealt.
func (s *state) stopBetweenHands(capReached bool) bool {
	switch {
	case s.endAsked:
		s.finish(nil)
	case s.pauseAsked, capReached:
		s.status = Paused
	default:
		return false
	}
	s.pauseAsked = false
	return true
}

func (s *state) startHand(rules Rules, seeds io.Reader) error {
	for _, seat := range s.seats {
		seat.Joining = false
	}
	seed, err := NewSeed(seeds)
	if err != nil {
		return err
	}
	rec := &HandRecord{Number: s.hands + 1, Seed: seed, GameBefore: s.game, Seats: s.activeSeats()}
	for _, id := range rec.Seats {
		if s.seat(id).Kind == PersonSeat {
			rec.PersonSeated = true
		}
	}
	hand, events, err := rules.Deal(s.game, rec.Seats, seed)
	if err != nil {
		return err
	}
	// Talk between hands opens the new hand's log.
	for _, e := range s.lobby {
		addNote(rec, -1, e)
	}
	addEntries(rec, events...)
	rec.DealEntries = len(rec.Entries)
	s.current = &liveHand{hand: hand, record: rec}
	s.hands = rec.Number
	s.lobby, s.talkDue = nil, nil
	return nil
}

// NoteFallback records in a hand a move the table made for a seat, before
// the move itself is added: the public reason, which everyone sees, and the
// private detail, which only the seat sees. The detail is kept while the
// hand's kept detail stays within MaxFallbackDetail. Once a detail does not
// fit, it and every later one in the hand are dropped, and the seat gets a
// private fallback-detail-dropped note in its place, so the public reason
// and every other seat's view are the same either way. The table calls this
// for every move it makes for a seat; a test that builds a hand record by
// hand calls it too, so that its record keeps the same budget.
func NoteFallback(rec *HandRecord, seat SeatID, move Move, public, detail string) {
	at := len(rec.Moves)
	pub, _ := json.Marshal(map[string]string{"move": describeMove(move), "reason": public})
	addNote(rec, at, Event{Kind: "fallback", Seat: seat, Audience: Everyone, Detail: pub})
	if detail == "" {
		return
	}
	priv, _ := json.Marshal(map[string]string{"detail": detail})
	kept, dropped := fallbackDetailIn(rec)
	if dropped || kept+len(priv) > MaxFallbackDetail {
		addNote(rec, at, Event{Kind: "fallback-detail-dropped", Seat: seat, Audience: OnlySeats(seat)})
		return
	}
	addNote(rec, at, Event{Kind: "fallback-detail", Seat: seat, Audience: OnlySeats(seat), Detail: priv})
}

// fallbackDetailIn returns the bytes of private fallback detail a hand has
// kept, and whether it has dropped any.
func fallbackDetailIn(rec *HandRecord) (kept int, dropped bool) {
	for _, n := range rec.Notes {
		switch n.Event.Kind {
		case "fallback-detail":
			kept += len(n.Event.Detail)
		case "fallback-detail-dropped":
			dropped = true
		}
	}
	return kept, dropped
}

// addNote adds a line of the table's own to a hand's log, kept with the
// hand since replaying the rules does not make it.
func addNote(rec *HandRecord, at int, e Event) {
	rec.Notes = append(rec.Notes, Note{At: at, Event: e})
	addEntries(rec, e)
}

func addEntries(rec *HandRecord, events ...Event) {
	for _, e := range events {
		rec.Entries = append(rec.Entries, Entry{Hand: rec.Number, Seq: len(rec.Entries) + 1, Event: e})
	}
}

// endHand closes the hand in progress and returns its record, which the
// caller stores as a document of its own.
func (s *state) endHand(now time.Time) *HandRecord {
	cur := s.current
	res, _ := cur.hand.Result()
	rec := cur.record
	rec.Summary = res.Summary
	// The seed is shown once the hand is over, so anyone can check the deal.
	detail, _ := json.Marshal(map[string]string{"seed": hex.EncodeToString(rec.Seed[:])})
	addNote(rec, len(rec.Moves), Event{Kind: "seed", Audience: Everyone, Detail: detail})
	s.played = now
	s.game = res.Game
	s.standings = res.Standings
	s.recent = append(slices.Clip(s.recent), HandSummary{Number: rec.Number, Summary: slices.Clone(rec.Summary)})
	if n := len(s.recent); n > recentHands {
		s.recent = slices.Clone(s.recent[n-recentHands:])
	}
	s.last, s.current = cur, nil
	for _, seat := range s.seats {
		if seat.Leaving {
			seat.Left, seat.Leaving = true, false
		}
	}
	switch {
	case res.Over:
		// The game ended under its own rules, which say who won, even on
		// the hand that also reaches the limit.
		s.finish(res.Winners)
	case s.endAsked || (s.settings.HandLimit > 0 && rec.Number >= s.settings.HandLimit):
		s.finish(nil)
	}
	if s.settings.TalkBetweenHands && s.status != Finished {
		for _, seat := range s.seats {
			if seat.active() && seat.Kind == ModelSeat {
				s.talkDue = append(s.talkDue, seat.ID)
			}
		}
	}
	return rec
}

// finished is the number of the last finished hand, or 0.
func (s *state) finished() int {
	if s.current != nil {
		return s.hands - 1
	}
	return s.hands
}

// play applies a model seat's answer to the hand in progress, or the
// rules' fallback when asking failed or the hand refuses the answer. A
// fallback the hand also refuses could only come from a fault in the
// rules; the error is returned and nothing is played.
func (s *state) play(turn Turn, out askOutcome) error {
	fb := s.current.hand.Fallback(turn)
	if out.fallback {
		return s.apply(turn, Answer{Move: fb}, out.public, out.detail)
	}
	if err := s.apply(turn, out.answer, "", ""); err != nil {
		return s.apply(turn, Answer{Move: fb}, reasonIllegal, bounded(err.Error()))
	}
	return nil
}

// apply plays a move and adds its talk, any fallback notes and its events
// to the log. When public is set the move is the table's, made for the
// seat: everyone is told so in the engine's words, and detail goes to the
// seat alone. A move the hand refuses changes nothing.
func (s *state) apply(turn Turn, a Answer, public, detail string) error {
	cur := s.current
	a.Move = turn.Canonical(a.Move)
	if c, ok := cur.hand.(Canonicaler); ok {
		a.Move = c.Canonical(turn, a.Move)
	}
	events, err := cur.hand.Apply(turn, a.Move)
	if err != nil {
		return err
	}
	rec := cur.record
	seat := s.seat(turn.Seat)
	fallback := public != ""
	if fallback {
		a.Say = ""
		NoteFallback(rec, turn.Seat, a.Move, public, detail)
		if seat != nil {
			seat.Faults++
		}
	}
	if a.Say != "" && talkIn(rec) >= MaxTalkPerHand {
		a.Say = ""
	}
	if a.Say != "" {
		said, _ := json.Marshal(map[string]string{"text": clipBytes(a.Say, MaxTalk)})
		addNote(rec, len(rec.Moves), Event{Kind: "say", Seat: turn.Seat, Audience: Everyone, Detail: said})
	}
	addEntries(rec, events...)
	if seat != nil {
		seat.Moves++
	}
	rec.Moves = append(rec.Moves, RecordedMove{Seat: turn.Seat, Hand: turn.Hand, Move: a.Move, Say: a.Say, Fallback: fallback, Entries: len(rec.Entries)})
	return nil
}

// talkIn counts the lines of talk a hand has logged.
func talkIn(rec *HandRecord) int {
	n := 0
	for _, note := range rec.Notes {
		if note.Event.Kind == "say" {
			n++
		}
	}
	return n
}

// clipBytes cuts a text to at most max bytes without splitting a character.
func clipBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func copyUsageMap(m map[string]float64) map[string]float64 {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]float64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// finish ends the game for good, with the standings highest score first.
//
// The winners are those the rules give, when the game ended under its own
// rules. When the table ended it, at the hand limit or with End Game, they
// are the seats still in play with the highest score: a seat that left
// stays in the standings but can never be a winner.
func (s *state) finish(ruled []SeatID) {
	s.status = Finished
	s.standings = slices.Clone(s.standings)
	slices.SortStableFunc(s.standings, func(a, b Standing) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		return int(a.Seat - b.Seat)
	})
	if ruled != nil {
		s.winners = slices.Clone(ruled)
		return
	}
	var eligible []Standing
	for _, st := range s.standings {
		if seat := s.seat(st.Seat); seat != nil && !seat.Left {
			eligible = append(eligible, st)
		}
	}
	s.winners = Winners(eligible)
}
