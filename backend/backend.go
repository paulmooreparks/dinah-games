// Package backend is the backend of a Dinah Games extension, shared by
// every game. It serves the actions the game's window calls, keeps each
// open table in memory, and reaches models and storage only through the
// host services of the action it is serving.
//
// The stored documents are the only record of what is stored. The
// documents named by engine.TableKey are the tables, and those named by
// engine.HandKey are their finished hands; there is no separate index.
// Every decision about room in the store starts from the host's list of
// documents, and a hand document no table refers to is deleted there and
// then, so a write or delete that failed part way is found and put right
// at the next decision.
package backend

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	extension "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// Game is what a backend needs to know about the game it serves.
type Game struct {
	// Rules makes the game's rules from the game settings a table was
	// opened with, which are the game's own JSON. It refuses settings
	// outside the limits that bound a saved table.
	Rules func(settings json.RawMessage) (engine.Rules, error)
	// MaxTokens bounds a model seat's answer; zero takes modelseat's.
	MaxTokens int
}

// MaxDocuments is how many private documents Dinah keeps for an extension.
const MaxDocuments = 1000

// Limits on what a new table's request may carry into the table's
// document.
const (
	maxGameSettings = 1024
	maxUnitName     = 40
)

// pruneSlack is how many more documents than it must a backend frees when
// it prunes, so that it does not prune again at the very next hand.
const pruneSlack = 10

// Backend serves one game's actions.
type Backend struct {
	game  Game
	seeds io.Reader
	now   func() time.Time

	// MaxDocuments is the store's document limit; New sets MaxDocuments.
	MaxDocuments int

	mu     sync.Mutex // guards tables
	tables map[string]*openTable

	// writeMu covers every write that can create a document: the check
	// for room, any pruning, and the write itself. The backend is one
	// process, so this is enough to keep two creations from taking the
	// same free place.
	writeMu sync.Mutex
}

type openTable struct {
	table *engine.Table
	rules engine.Rules
}

// New makes a backend. seeds is the source of each hand's seed and of the
// tables' IDs; the extension passes crypto/rand.Reader.
func New(game Game, seeds io.Reader) *Backend {
	return &Backend{game: game, seeds: seeds, now: time.Now, MaxDocuments: MaxDocuments, tables: map[string]*openTable{}}
}

// SetClock replaces the backend's clock, for tests.
func (b *Backend) SetClock(now func() time.Time) { b.now = now }

// Handlers are the backend's actions for the SDK's Serve.
func (b *Backend) Handlers() map[string]extension.Handler {
	out := map[string]extension.Handler{}
	for _, name := range ActionNames {
		name := name
		out[name] = func(ctx context.Context, h *extension.Host, input json.RawMessage) (any, error) {
			return b.Do(ctx, h, name, input)
		}
	}
	return out
}

// ActionNames are the actions every game's backend serves.
var ActionNames = []string{"models", "tables", "new-table", "open", "play", "advance", "move", "pause", "end", "add-player", "leave"}

// Do runs one action with the host of that action.
func (b *Backend) Do(ctx context.Context, h Caller, action string, input json.RawMessage) (any, error) {
	ctx = withHost(ctx, h)
	switch action {
	case "models":
		var out []Model
		if err := h.Call(ctx, serviceModels, struct{}{}, &out); err != nil {
			return nil, err
		}
		return map[string]any{"models": out}, nil
	case "tables":
		return b.list(ctx)
	case "new-table":
		var in newTableInput
		if err := decode(input, &in); err != nil {
			return nil, err
		}
		return b.newTable(ctx, in)
	}
	var ref struct {
		Table string `json:"table"`
	}
	if err := json.Unmarshal(input, &ref); err != nil {
		return nil, fmt.Errorf("reading the action's input: %w", err)
	}
	ot, err := b.open(ctx, ref.Table)
	if err != nil {
		return nil, err
	}
	tb := ot.table
	var step *engine.Step
	switch action {
	case "open":
	case "play":
		if err := tb.Play(ctx); err != nil {
			return nil, err
		}
	case "advance":
		st, err := b.advance(ctx, ot)
		if err != nil {
			return nil, err
		}
		step = &st
	case "move":
		var in moveInput
		if err := decode(input, &in); err != nil {
			return nil, err
		}
		seat := personSeat(tb)
		if seat == engine.NoSeat {
			return nil, errors.New("nobody is seated as the person at this table")
		}
		if err := tb.Move(ctx, seat, engine.Move{Kind: in.Move.Kind, Value: in.Move.Value, Amount: in.Move.Amount}, modelseat.Spoken(in.Say)); err != nil {
			return nil, err
		}
	case "pause", "end":
		var in toggleInput
		if err := decode(input, &in); err != nil {
			return nil, err
		}
		if action == "pause" {
			// A pause with on false takes back a pause still waiting for
			// the hand to end. A paused table resumes only through play.
			err = tb.Pause(ctx, in.On)
		} else {
			err = tb.End(ctx, in.On)
		}
		if err != nil {
			return nil, err
		}
	case "add-player":
		var in addInput
		if err := decode(input, &in); err != nil {
			return nil, err
		}
		spec, err := in.Seat.spec()
		if err != nil {
			return nil, err
		}
		if _, err := tb.AddSeat(ctx, spec); err != nil {
			return nil, err
		}
	case "leave":
		var in leaveInput
		if err := decode(input, &in); err != nil {
			return nil, err
		}
		if err := tb.Leave(ctx, engine.SeatID(in.Seat), in.On); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("there is no action %q", action)
	}
	return tableOutput{Table: ref.Table, View: tb.View(viewerOf(tb)), Step: step}, nil
}

// advance makes one step of play. A step that ends a hand writes the
// hand's document, so it runs under writeMu with room made first; any
// other step, a model's move included, writes only the table's own
// document and runs without it.
func (b *Backend) advance(ctx context.Context, ot *openTable) (engine.Step, error) {
	players := modelseat.Player{Asker: hostAsker{}, Rules: ot.rules, MaxTokens: b.game.MaxTokens}
	if _, due := ot.table.HandOverDue(); !due {
		return ot.table.Advance(ctx, players)
	}
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if n, due := ot.table.HandOverDue(); due {
		if err := b.makeRoom(ctx, engine.HandKey(ot.table.ID(), n)); err != nil {
			return engine.Step{}, err
		}
	}
	return ot.table.Advance(ctx, players)
}

func decode(input json.RawMessage, v any) error {
	d := json.NewDecoder(strings.NewReader(string(input)))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("reading the action's input: %w", err)
	}
	return nil
}

// tableOutput is what every action on a table returns: the table as its
// owner may see it, and what one step of play did.
type tableOutput struct {
	Table string          `json:"table"`
	View  json.RawMessage `json:"view"`
	Step  *engine.Step    `json:"step,omitempty"`
}

// viewerOf is the table's owner: the person's seat when the person sits
// at the table, and otherwise a watcher, who may see every hand.
func viewerOf(tb *engine.Table) engine.Viewer {
	if s := personSeat(tb); s != engine.NoSeat {
		return engine.Viewer{Seat: s}
	}
	return engine.Viewer{Watcher: true}
}

func personSeat(tb *engine.Table) engine.SeatID {
	for _, s := range tb.Seats() {
		if s.Kind == engine.PersonSeat && !s.Left {
			return s.ID
		}
	}
	return engine.NoSeat
}

type seatInput struct {
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Name     string `json:"name,omitempty"`
	Bio      string `json:"bio,omitempty"`
}

func (s seatInput) spec() (engine.SeatSpec, error) {
	spec := engine.SeatSpec{Kind: engine.SeatKind(s.Kind), Provider: s.Provider, Model: s.Model,
		Name: modelseat.Clip(s.Name, modelseat.NameMax), Bio: modelseat.Clip(s.Bio, modelseat.BioMax)}
	switch spec.Kind {
	case engine.ModelSeat:
		if s.Provider == "" || s.Model == "" {
			return spec, errors.New("a model seat needs a provider and a model")
		}
		if spec.Name == "" {
			spec.Name = modelseat.Clip(s.Model, modelseat.NameMax)
		}
	case engine.PersonSeat:
		spec.Provider, spec.Model = "", ""
		if spec.Name == "" {
			spec.Name = "You"
		}
	default:
		return spec, errors.New("a seat is a person or a model")
	}
	return spec, nil
}

type settingsInput struct {
	TurnSeconds      int     `json:"turnSeconds,omitempty"`
	PaceMs           int     `json:"paceMs,omitempty"`
	UsageCap         float64 `json:"usageCap,omitempty"`
	UsageCapUnit     string  `json:"usageCapUnit,omitempty"`
	TalkBetweenHands bool    `json:"talkBetweenHands,omitempty"`
}

type newTableInput struct {
	Title    string          `json:"title"`
	Settings settingsInput   `json:"settings"`
	Game     json.RawMessage `json:"game,omitempty"`
	Seats    []seatInput     `json:"seats"`
}

type moveInput struct {
	Table string `json:"table"`
	Move  struct {
		Kind   string `json:"kind"`
		Value  string `json:"value,omitempty"`
		Amount int    `json:"amount,omitempty"`
	} `json:"move"`
	Say string `json:"say,omitempty"`
}

type toggleInput struct {
	Table string `json:"table"`
	On    bool   `json:"on"`
}

type addInput struct {
	Table string    `json:"table"`
	Seat  seatInput `json:"seat"`
}

type leaveInput struct {
	Table string `json:"table"`
	Seat  int    `json:"seat"`
	On    bool   `json:"on"`
}

// tableMeta is the backend's own record of a table, kept in the table's
// document.
type tableMeta struct {
	Title   string          `json:"title"`
	Created time.Time       `json:"created"`
	Game    json.RawMessage `json:"game,omitempty"`
}

func validID(id string) bool {
	if len(id) != 24 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}

// newTable checks the whole request, then makes the table with its seats,
// playing, in one write: a failure leaves a whole table or nothing.
func (b *Backend) newTable(ctx context.Context, in newTableInput) (any, error) {
	title := modelseat.Clip(in.Title, 100)
	if title == "" {
		return nil, errors.New("a table needs a title")
	}
	rules, err := b.game.Rules(in.Game)
	if err != nil {
		return nil, err
	}
	least, most := rules.SeatRange()
	if n := len(in.Seats); n < least || n > most {
		return nil, fmt.Errorf("the game takes %d to %d players, and %d were given", least, most, n)
	}
	var specs []engine.SeatSpec
	for _, s := range in.Seats {
		spec, err := s.spec()
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	// The game settings are kept with the table, so they are kept compact
	// and short.
	var game bytes.Buffer
	if len(in.Game) > 0 {
		if err := json.Compact(&game, in.Game); err != nil || game.Len() > maxGameSettings {
			return nil, errors.New("the game settings are not valid or are too long")
		}
	}
	in.Game = game.Bytes()
	if len(in.Settings.UsageCapUnit) > maxUnitName {
		return nil, errors.New("the usage cap's unit is too long")
	}
	var raw [12]byte
	if _, err := io.ReadFull(b.seeds, raw[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(raw[:])
	meta, err := json.Marshal(tableMeta{Title: title, Created: b.now().UTC(), Game: in.Game})
	if err != nil {
		return nil, err
	}
	settings := engine.Settings{
		Pace:             time.Duration(in.Settings.PaceMs) * time.Millisecond,
		TurnLimit:        time.Duration(in.Settings.TurnSeconds) * time.Second,
		UsageCap:         in.Settings.UsageCap,
		UsageCapUnit:     in.Settings.UsageCapUnit,
		TalkBetweenHands: in.Settings.TalkBetweenHands,
	}
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if err := b.makeRoom(ctx, engine.TableKey(id)); err != nil {
		return nil, err
	}
	// A new table starts playing; the window then calls advance.
	tb, err := engine.CreateTable(ctx, hostData{}, id, rules, settings, b.seeds, meta, specs, true)
	if err != nil {
		return nil, err
	}
	tb.SetClock(b.now)
	b.mu.Lock()
	b.tables[id] = &openTable{table: tb, rules: rules}
	b.mu.Unlock()
	return tableOutput{Table: id, View: tb.View(viewerOf(tb))}, nil
}

// open returns a table kept in memory, or loads it.
func (b *Backend) open(ctx context.Context, id string) (*openTable, error) {
	if !validID(id) {
		return nil, fmt.Errorf("there is no table %q", id)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if ot := b.tables[id]; ot != nil {
		return ot, nil
	}
	raw, err := hostData{}.Load(ctx, engine.TableKey(id))
	if errors.Is(err, engine.ErrNoTable) {
		return nil, fmt.Errorf("there is no table %q", id)
	}
	if err != nil {
		return nil, err
	}
	info, err := engine.Peek(raw)
	if err != nil {
		return nil, err
	}
	var meta tableMeta
	if err := json.Unmarshal(info.Meta, &meta); err != nil {
		return nil, fmt.Errorf("reading table %s: %w", id, err)
	}
	rules, err := b.game.Rules(meta.Game)
	if err != nil {
		return nil, err
	}
	tb, err := engine.OpenTable(ctx, hostData{}, id, rules, b.seeds)
	if err != nil {
		return nil, err
	}
	tb.SetClock(b.now)
	ot := &openTable{table: tb, rules: rules}
	b.tables[id] = ot
	return ot, nil
}

// names lists the documents the host keeps for the extension.
func names(ctx context.Context) ([]string, error) {
	h, err := hostOf(ctx)
	if err != nil {
		return nil, err
	}
	var listed dataResult
	if err := h.Call(ctx, serviceData, dataInput{Op: "list"}, &listed); err != nil {
		return nil, err
	}
	return listed.Names, nil
}

// info reads what a table keeps: from memory when it is open, since every
// change to an open table is saved before it takes effect, and otherwise
// from its document.
func (b *Backend) info(ctx context.Context, id string) (engine.TableInfo, error) {
	b.mu.Lock()
	ot := b.tables[id]
	b.mu.Unlock()
	if ot != nil {
		return ot.table.Info(), nil
	}
	raw, err := hostData{}.Load(ctx, engine.TableKey(id))
	if err != nil {
		return engine.TableInfo{}, err
	}
	return engine.Peek(raw)
}

// makeRoom makes sure the store can take a document of this name. Writing
// over a document that exists needs no room. When the store is full, it
// first deletes every hand document no table refers to, then drops the
// oldest finished hands of the least recently played table, then of the
// next, and so on. A table's own document and its hand in progress are
// never dropped. The caller holds writeMu.
func (b *Backend) makeRoom(ctx context.Context, name string) error {
	all, err := names(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(all, name) || len(all) < b.MaxDocuments {
		return nil
	}
	tables, count, err := b.reconcile(ctx, all)
	if err != nil {
		return err
	}
	if count < b.MaxDocuments {
		return nil
	}
	ids := make([]string, 0, len(tables))
	for id := range tables {
		ids = append(ids, id)
	}
	slices.SortStableFunc(ids, func(x, y string) int {
		if c := tables[x].Played.Compare(tables[y].Played); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	})
	need := count - b.MaxDocuments + 1
	target, freed := need+pruneSlack, 0
	for _, id := range ids {
		if freed >= target {
			break
		}
		ot, err := b.open(ctx, id)
		if err != nil {
			continue
		}
		dropped, err := ot.table.DropOldest(ctx, target-freed)
		freed += dropped
		if err != nil && freed < need {
			return err
		}
	}
	if freed < need {
		return fmt.Errorf("there is no room for another document among the %d Dinah keeps for this extension", b.MaxDocuments)
	}
	return nil
}

type tableSummary struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	Created time.Time         `json:"created"`
	Status  engine.Status     `json:"status"`
	Seats   []engine.Seat     `json:"seats"`
	Usage   engine.TableUsage `json:"usage"`
	Error   string            `json:"error,omitempty"`
}

// list lists the tables, newest first, from the documents themselves.
func (b *Backend) list(ctx context.Context) (any, error) {
	all, err := names(ctx)
	if err != nil {
		return nil, err
	}
	out := []tableSummary{}
	for _, n := range all {
		id, hand, ok := engine.ParseKey(n)
		if !ok || hand != 0 || !validID(id) {
			continue
		}
		s := tableSummary{ID: id}
		ot, err := b.open(ctx, id)
		if err != nil {
			s.Error = err.Error()
		} else {
			var meta tableMeta
			_ = json.Unmarshal(ot.table.Meta(), &meta)
			s.Title, s.Created = meta.Title, meta.Created
			s.Status, s.Seats, s.Usage = ot.table.Status(), ot.table.Seats(), ot.table.Usage()
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(x, y tableSummary) int { return y.Created.Compare(x.Created) })
	return map[string]any{"tables": out}, nil
}

// Hand reads a finished hand of a table with the host of the calling
// action. A hand the table no longer keeps gives engine.ErrPruned.
func (b *Backend) Hand(ctx context.Context, h Caller, table string, number int) (engine.HandRecord, error) {
	ctx = withHost(ctx, h)
	ot, err := b.open(ctx, table)
	if err != nil {
		return engine.HandRecord{}, err
	}
	return ot.table.HandRecord(ctx, number)
}

// Reconcile deletes every hand document no table refers to: a hand whose
// table is gone, or one dropped whose deletion failed. It is what makeRoom
// does first when the store is full.
func (b *Backend) Reconcile(ctx context.Context, h Caller) error {
	ctx = withHost(ctx, h)
	all, err := names(ctx)
	if err != nil {
		return err
	}
	_, _, err = b.reconcile(ctx, all)
	return err
}

// reconcile deletes the hand documents among all that no table refers to,
// and returns each table's info and how many documents remain. A failed
// deletion is left to the next reconciliation.
func (b *Backend) reconcile(ctx context.Context, all []string) (map[string]engine.TableInfo, int, error) {
	tables := map[string]engine.TableInfo{}
	for _, n := range all {
		if id, hand, ok := engine.ParseKey(n); ok && hand == 0 {
			info, err := b.info(ctx, id)
			if err != nil {
				return nil, 0, err
			}
			tables[id] = info
		}
	}
	count := len(all)
	for _, n := range all {
		id, hand, ok := engine.ParseKey(n)
		if !ok || hand == 0 {
			continue
		}
		if info, found := tables[id]; found && info.Keeps(hand) {
			continue
		}
		if err := (hostData{}).Delete(ctx, n); err == nil {
			count--
		}
	}
	return tables, count, nil
}
