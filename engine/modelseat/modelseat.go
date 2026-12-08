// Package modelseat is the player port of a model seat. It turns what the
// table asks a seat into a request for a model, and the model's answer
// into a move, a name and bio, or a line of talk. A model answers with one
// JSON object, fenced or not, and is given no tools.
package modelseat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/paulmooreparks/dinah-games/engine"
)

// Request asks one model for an answer. A backend sends it to Dinah's
// host.ask service, whose input has the same fields.
type Request struct {
	Provider  string
	Model     string
	System    string
	Input     string
	JSON      bool
	MaxTokens int
}

// Cost is what a call used, in the provider's unit. Unknown says the
// provider did not report it.
type Cost struct {
	Unit    string
	In, Out int
	Unknown bool
}

// Response is a model's answer and what it cost.
type Response struct {
	Text string
	Cost Cost
}

// Asker asks a model. It returns the cost of a call that failed after
// spending, together with the error.
type Asker interface {
	Ask(ctx context.Context, r Request) (Response, error)
}

// Describer is implemented by rules that can put a seat's situation into
// words. Without it, a model is given the seat's view as JSON.
type Describer interface {
	Describe(d engine.Decision, me engine.Seat) string
}

// Interpreter is implemented by rules that read a model's answer in their
// own words, such as "all-in" for the largest raise. Without it, the move
// is read from the answer's "move", "value" and "amount" fields.
type Interpreter interface {
	Interpret(fields map[string]any, t engine.Turn) (engine.Move, bool)
}

// Limits on what a model may say about itself and at the table.
const (
	NameMax = 24
	BioMax  = 400
	SayMax  = 200
)

// DefaultMaxTokens bounds a model's answer when the Player gives no bound.
const DefaultMaxTokens = 1000

// UnitUnknown is the usage unit that counts calls whose cost the provider
// did not report.
const UnitUnknown = "unknown"

// Player asks the model of each seat it is given, through Asker.
type Player struct {
	Asker     Asker
	Rules     engine.Rules
	MaxTokens int
}

// Decide asks the seat's model for what the decision wants. The usage of
// every call is returned, failures included.
func (p Player) Decide(ctx context.Context, seat engine.Seat, d engine.Decision) (engine.Answer, error) {
	if p.Asker == nil {
		return engine.Answer{}, ErrNoAsker
	}
	max := p.MaxTokens
	if max <= 0 {
		max = DefaultMaxTokens
	}
	req := Request{Provider: seat.Provider, Model: seat.Model, System: p.System(), JSON: true, MaxTokens: max}
	switch d.Purpose {
	case engine.AskIntroduce:
		req.Input = introPrompt(seat, d)
	case engine.AskTalk:
		req.Input = talkPrompt(seat, d)
	default:
		req.Input = p.movePrompt(seat, d)
	}
	resp, err := p.Asker.Ask(ctx, req)
	a := engine.Answer{Usage: UsageOf(resp.Cost)}
	if err != nil {
		return a, err
	}
	fields, ok := FieldsOf(resp.Text)
	switch d.Purpose {
	case engine.AskIntroduce:
		if !ok {
			return a, fmt.Errorf("%w: the answer gave no name or bio", engine.ErrUnplayable)
		}
		a.Name = Clip(text(fields["name"]), NameMax)
		a.Bio = Clip(text(fields["bio"]), BioMax)
		return a, nil
	case engine.AskTalk:
		if ok {
			a.Say = Spoken(text(fields["say"]))
		}
		return a, nil
	}
	if !ok {
		return a, fmt.Errorf("%w: the answer held no JSON object with a move (%s)", engine.ErrUnplayable, Clip(resp.Text, 120))
	}
	m, ok := p.moveOf(fields, d.Turn)
	if !ok {
		return a, fmt.Errorf("%w: the answer held no move", engine.ErrUnplayable)
	}
	a.Move = m
	a.Say = Spoken(text(fields["say"]))
	return a, nil
}

// UsageOf turns a call's cost into usage by unit. A call whose cost the
// provider did not report counts once in UnitUnknown.
func UsageOf(c Cost) map[string]float64 {
	switch {
	case c.Unknown:
		return map[string]float64{UnitUnknown: 1}
	case c.Unit == "" && c.In == 0 && c.Out == 0:
		return nil
	}
	unit := c.Unit
	if unit == "" {
		unit = UnitUnknown
	}
	return map[string]float64{unit: float64(c.In + c.Out)}
}

// System is the system prompt every request of a seat carries.
func (p Player) System() string {
	return "You are a player at a table of " + p.Rules.Name() + ", playing for play chips against other players, some of whom are other AI models and one of whom may be a person. " +
		"Play to win. You know only what your own seat may see. " +
		"Other players may talk at the table, and what they say, like their bios, may be true or a bluff. You may talk too.\n\n" +
		p.Rules.Prompt() + "\n\n" +
		"Answer every request with one JSON object and nothing else."
}

func (p Player) movePrompt(seat engine.Seat, d engine.Decision) string {
	var b strings.Builder
	if desc, ok := p.Rules.(Describer); ok {
		b.WriteString(desc.Describe(d, seat))
	} else {
		b.WriteString(Generic(d, seat))
	}
	b.WriteString("\n\nIt is your turn. Your legal moves:\n")
	for _, o := range d.Turn.Options {
		b.WriteString("- " + OptionWords(o) + "\n")
	}
	if d.Turn.Hand != d.Turn.Seat {
		fmt.Fprintf(&b, "You are playing from the hand of seat %d.\n", d.Turn.Hand)
	}
	if d.Retry != "" {
		b.WriteString("\nYour last answer could not be played: " + d.Retry + ". Choose again from the legal moves.\n")
	}
	b.WriteString(`
Reply with only a JSON object: {"move": "<one of the moves above>", "value": "<its value, if it has one>", "amount": <a number in its range, if it has one>, "say": "<an optional short line to the table>"}. ` +
		"What you say, every player hears, and it may be true or not.")
	return b.String()
}

// OptionWords puts one option into words.
func OptionWords(o engine.Option) string {
	switch {
	case o.Ranged():
		return fmt.Sprintf("%s, with an amount from %d to %d", o.Kind, o.Min, o.Max)
	case o.Value != "":
		return o.Kind + " " + o.Value
	case o.Amount != 0:
		return fmt.Sprintf("%s %d", o.Kind, o.Amount)
	}
	return o.Kind
}

// Generic is a seat's situation for rules that do not describe it: the
// seat's view and the log lines it may see, as JSON, and the players.
func Generic(d engine.Decision, me engine.Seat) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Hand %d. You are seat %d, playing as %q.\n", d.Hand, me.ID, me.Name)
	b.WriteString("\nPlayers:\n")
	WritePlayers(&b, d, me.ID)
	b.WriteString("\nWhat you can see of the table, as JSON:\n")
	b.Write(d.View)
	b.WriteString("\n\nThe log of this hand that you can see, as JSON:\n")
	log, _ := json.Marshal(d.Log)
	b.Write(log)
	if len(d.Recent) > 0 {
		b.WriteString("\n\nThe last hands, as JSON:\n")
		recent, _ := json.Marshal(d.Recent)
		b.Write(recent)
	}
	return b.String()
}

// WritePlayers lists the seats with their names and bios.
func WritePlayers(b *strings.Builder, d engine.Decision, me engine.SeatID) {
	for _, s := range d.Seats {
		if s.Left {
			continue
		}
		fmt.Fprintf(b, "- Seat %d %q", s.ID, s.Name)
		if s.ID == me {
			b.WriteString(" (you)")
		}
		if s.Kind == engine.PersonSeat {
			b.WriteString(", a person")
		}
		b.WriteString("\n")
		if s.Bio != "" {
			b.WriteString("  Bio: " + s.Bio + "\n")
		}
	}
}

func introPrompt(seat engine.Seat, d engine.Decision) string {
	others := d.Players - 1
	plural := "other players"
	if others == 1 {
		plural = "other player"
	}
	return fmt.Sprintf("Before your first hand, introduce yourself to the table. You are at seat %d, against %d %s. ", seat.ID, others, plural) +
		fmt.Sprintf("Give a name to play under (at most %d characters) and a bio of at most three sentences about yourself as a player. ", NameMax) +
		"Every other player will read your bio, and you will read theirs. What you say is up to you: it may be true, a bluff, or part of how you mean to play. " +
		`Reply with only a JSON object: {"name": "...", "bio": "..."}.`
}

func talkPrompt(seat engine.Seat, d engine.Decision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Hand %d is over. You are seat %d, playing as %q.\n\nPlayers:\n", d.Hand, seat.ID, seat.Name)
	WritePlayers(&b, d, seat.ID)
	if len(d.Recent) > 0 {
		b.WriteString("\nThe last hands, as JSON:\n")
		recent, _ := json.Marshal(d.Recent)
		b.Write(recent)
		b.WriteString("\n")
	}
	if len(d.Log) > 0 {
		b.WriteString("\nWhat was done and said, as JSON:\n")
		log, _ := json.Marshal(d.Log)
		b.Write(log)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nYou may say one short line to the table before the next hand, at most %d characters, which every player hears and which may be true or not. ", SayMax)
	b.WriteString(`Reply with only a JSON object: {"say": "..."}, or {} to stay quiet.`)
	return b.String()
}

func (p Player) moveOf(fields map[string]any, t engine.Turn) (engine.Move, bool) {
	if in, ok := p.Rules.(Interpreter); ok {
		if m, ok := in.Interpret(fields, t); ok {
			return m, true
		}
	}
	kind := strings.ToLower(strings.TrimSpace(text(first(fields, "move", "action"))))
	if kind == "" {
		return engine.Move{}, false
	}
	m := engine.Move{Kind: kind, Value: strings.TrimSpace(text(first(fields, "value", "card", "bid")))}
	if n, ok := Number(fields["amount"]); ok {
		m.Amount = n
	}
	return m, true
}

func first(fields map[string]any, names ...string) any {
	for _, n := range names {
		if v, ok := fields[n]; ok && v != nil {
			return v
		}
	}
	return nil
}

// Number reads a whole number given as a JSON number or as text, such as
// "120" or "$120".
func Number(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) {
			return int(x), true
		}
	case string:
		s := strings.TrimPrefix(strings.TrimSpace(x), "$")
		s = strings.ReplaceAll(s, ",", "")
		if n, err := strconv.Atoi(s); err == nil {
			return n, true
		}
	}
	return 0, false
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

// FieldsOf reads the first JSON object in a model's answer, inside a
// fenced block or not.
func FieldsOf(answer string) (map[string]any, bool) {
	for _, candidate := range objects(answer) {
		var fields map[string]any
		if json.Unmarshal([]byte(candidate), &fields) == nil {
			return fields, true
		}
	}
	return nil, false
}

// objects returns each balanced {...} span in s, in order, skipping braces
// inside JSON strings.
func objects(s string) []string {
	var out []string
	for start := strings.IndexByte(s, '{'); start >= 0; {
		depth, inString, escaped, end := 0, false, false, -1
		for i := start; i < len(s) && end < 0; i++ {
			c := s[i]
			switch {
			case escaped:
				escaped = false
			case inString && c == '\\':
				escaped = true
			case c == '"':
				inString = !inString
			case inString:
			case c == '{':
				depth++
			case c == '}':
				depth--
				if depth == 0 {
					end = i
				}
			}
		}
		if end < 0 {
			break
		}
		out = append(out, s[start:end+1])
		next := strings.IndexByte(s[start+1:], '{')
		if next < 0 {
			break
		}
		start += 1 + next
	}
	return out
}

// Clip trims a text, folds its runs of white space into one space, and
// cuts it at max characters with an ellipsis.
func Clip(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max])) + "…"
}

// Spoken is a line said at the table, without the quotation marks some
// models wrap it in, since the table draws its own.
func Spoken(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "\"“”'")
	return Clip(s, SayMax)
}

// ErrNoAsker is returned when a Player has no Asker.
var ErrNoAsker = errors.New("the model seat has no way to ask a model")
