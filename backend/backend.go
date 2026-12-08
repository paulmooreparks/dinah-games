// Package backend is the backend of a Dinah Games extension, shared by
// every game. It serves the actions the game's window calls, keeps each
// open table in memory, and reaches models and storage only through the
// host services of the action it is serving.
package backend

import (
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
	// opened with, which are the game's own JSON.
	Rules func(settings json.RawMessage) (engine.Rules, error)
	// MaxTokens bounds a model seat's answer; zero takes modelseat's.
	MaxTokens int
}

// Backend serves one game's actions.
type Backend struct {
	game  Game
	seeds io.Reader
	now   func() time.Time

	mu     sync.Mutex
	tables map[string]*openTable
}

type openTable struct {
	table *engine.Table
	rules engine.Rules
}

// New makes a backend. seeds is the source of each hand's seed and of the
// tables' IDs; the extension passes crypto/rand.Reader.
func New(game Game, seeds io.Reader) *Backend {
	return &Backend{game: game, seeds: seeds, now: time.Now, tables: map[string]*openTable{}}
}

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
var ActionNames = []string{"models", "tables", "new-table", "open", "advance", "move", "pause", "end", "add-player", "leave"}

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
	case "advance":
		st, err := tb.Advance(ctx, modelseat.Player{Asker: hostAsker{}, Rules: ot.rules, MaxTokens: b.game.MaxTokens})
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
			// Pause takes back a pause still waiting for the hand to end,
			// and resumes a paused table.
			err = tb.Pause(ctx, in.On)
			if err == nil && !in.On && tb.Status() == engine.Paused {
				err = tb.Play(ctx)
			}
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

// indexDocument lists the tables, with what is needed to open each again.
const indexDocument = "tables"

type indexEntry struct {
	ID      string          `json:"id"`
	Title   string          `json:"title"`
	Created time.Time       `json:"created"`
	Game    json.RawMessage `json:"game,omitempty"`
}

type index struct {
	Tables []indexEntry `json:"tables"`
}

func tableDocument(id string) string { return "table-" + id }

func validID(id string) bool {
	if len(id) != 24 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil && strings.ToLower(id) == id
}

func (b *Backend) readIndex(ctx context.Context) (index, error) {
	raw, err := hostData{}.Load(ctx, indexDocument)
	if errors.Is(err, engine.ErrNoTable) {
		return index{}, nil
	}
	if err != nil {
		return index{}, err
	}
	var ix index
	if err := json.Unmarshal(raw, &ix); err != nil {
		return index{}, fmt.Errorf("reading the list of tables: %w", err)
	}
	return ix, nil
}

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
	var raw [12]byte
	if _, err := io.ReadFull(b.seeds, raw[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(raw[:])
	settings := engine.Settings{
		Pace:             time.Duration(in.Settings.PaceMs) * time.Millisecond,
		TurnLimit:        time.Duration(in.Settings.TurnSeconds) * time.Second,
		UsageCap:         in.Settings.UsageCap,
		UsageCapUnit:     in.Settings.UsageCapUnit,
		TalkBetweenHands: in.Settings.TalkBetweenHands,
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	tb, err := engine.NewTable(ctx, hostData{}, tableDocument(id), rules, settings, b.seeds)
	if err != nil {
		return nil, err
	}
	for _, spec := range specs {
		if _, err := tb.AddSeat(ctx, spec); err != nil {
			return nil, err
		}
	}
	// A new table starts playing; the window then calls advance.
	if err := tb.Play(ctx); err != nil {
		return nil, err
	}
	ix, err := b.readIndex(ctx)
	if err != nil {
		return nil, err
	}
	ix.Tables = append(ix.Tables, indexEntry{ID: id, Title: title, Created: b.now().UTC(), Game: in.Game})
	doc, err := json.Marshal(ix)
	if err != nil {
		return nil, err
	}
	if err := (hostData{}).Save(ctx, indexDocument, doc); err != nil {
		return nil, err
	}
	b.tables[id] = &openTable{table: tb, rules: rules}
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
	ix, err := b.readIndex(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(ix.Tables, func(e indexEntry) bool { return e.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("there is no table %q", id)
	}
	rules, err := b.game.Rules(ix.Tables[i].Game)
	if err != nil {
		return nil, err
	}
	tb, err := engine.OpenTable(ctx, hostData{}, tableDocument(id), rules, b.seeds)
	if err != nil {
		return nil, err
	}
	ot := &openTable{table: tb, rules: rules}
	b.tables[id] = ot
	return ot, nil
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

func (b *Backend) list(ctx context.Context) (any, error) {
	b.mu.Lock()
	ix, err := b.readIndex(ctx)
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := []tableSummary{}
	for i := len(ix.Tables) - 1; i >= 0; i-- {
		e := ix.Tables[i]
		s := tableSummary{ID: e.ID, Title: e.Title, Created: e.Created}
		ot, err := b.open(ctx, e.ID)
		if err != nil {
			s.Error = err.Error()
		} else {
			s.Status, s.Seats, s.Usage = ot.table.Status(), ot.table.Seats(), ot.table.Usage()
		}
		out = append(out, s)
	}
	return map[string]any{"tables": out}, nil
}
