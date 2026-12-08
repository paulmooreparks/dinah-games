package backend

import (
	"context"
	"encoding/json"
	"errors"

	extension "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// The host services a game's backend calls, by name through Host.Call.
// Their inputs and results have the shapes of the extension SDK's Model,
// AskInput, AskResult, DataInput and DataResult, which the SDK adds with
// the permissions models.ask and data.private.
const (
	serviceModels = "host.models"
	serviceAsk    = "host.ask"
	serviceData   = "host.data"
)

// Model is one of the person's configured models that can play.
type Model struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Local    bool   `json:"local"`
}

type askInput struct {
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	System    string `json:"system"`
	Input     string `json:"input"`
	JSON      bool   `json:"json,omitempty"`
	MaxTokens int    `json:"maxTokens,omitempty"`
}

type cost struct {
	Unit    string `json:"unit"`
	In      int    `json:"in"`
	Out     int    `json:"out"`
	Unknown bool   `json:"unknown,omitempty"`
}

type askResult struct {
	Text     string `json:"text"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Cost     cost   `json:"cost"`
	Error    string `json:"error,omitempty"`
}

type dataInput struct {
	Op       string          `json:"op"`
	Name     string          `json:"name,omitempty"`
	Document json.RawMessage `json:"document,omitempty"`
}

type dataResult struct {
	Document json.RawMessage `json:"document,omitempty"`
	Names    []string        `json:"names,omitempty"`
	Found    bool            `json:"found"`
}

// Caller is the part of the SDK's Host a backend uses. A test gives a
// stand-in for Dinah behind a real Host.
type Caller interface {
	Call(ctx context.Context, tool string, input, output any) error
}

var _ Caller = (*extension.Host)(nil)

type hostKey struct{}

// withHost gives a context the host of the action it belongs to. A host's
// callback is valid only during its own action, so each call to a port
// finds its host in the context it was given, never in the table.
func withHost(ctx context.Context, h Caller) context.Context {
	return context.WithValue(ctx, hostKey{}, h)
}

var errNoHost = errors.New("this call has no Dinah host")

func hostOf(ctx context.Context) (Caller, error) {
	h, ok := ctx.Value(hostKey{}).(Caller)
	if !ok || h == nil {
		return nil, errNoHost
	}
	return h, nil
}

// hostData is the table's data port over host.data.
type hostData struct{}

// DocumentLimit is the largest private document Dinah keeps for an
// extension, 1 MiB.
const DocumentLimit = 1 << 20

// Limit lets a table trim its history to fit a document.
func (hostData) Limit() int { return DocumentLimit }

func (hostData) Load(ctx context.Context, key string) ([]byte, error) {
	h, err := hostOf(ctx)
	if err != nil {
		return nil, err
	}
	var out dataResult
	if err := h.Call(ctx, serviceData, dataInput{Op: "read", Name: key}, &out); err != nil {
		return nil, err
	}
	if !out.Found {
		return nil, engine.ErrNoTable
	}
	return out.Document, nil
}

func (hostData) Delete(ctx context.Context, key string) error {
	h, err := hostOf(ctx)
	if err != nil {
		return err
	}
	return h.Call(ctx, serviceData, dataInput{Op: "delete", Name: key}, nil)
}

func (hostData) Save(ctx context.Context, key string, data []byte) error {
	h, err := hostOf(ctx)
	if err != nil {
		return err
	}
	return h.Call(ctx, serviceData, dataInput{Op: "write", Name: key, Document: data}, nil)
}

// hostAsker is the model seats' way to ask a model, over host.ask.
type hostAsker struct{}

func (hostAsker) Ask(ctx context.Context, r modelseat.Request) (modelseat.Response, error) {
	h, err := hostOf(ctx)
	if err != nil {
		return modelseat.Response{}, err
	}
	var out askResult
	err = h.Call(ctx, serviceAsk, askInput{Provider: r.Provider, Model: r.Model, System: r.System, Input: r.Input, JSON: r.JSON, MaxTokens: r.MaxTokens}, &out)
	resp := modelseat.Response{Text: out.Text, Cost: modelseat.Cost{Unit: out.Cost.Unit, In: out.Cost.In, Out: out.Cost.Out, Unknown: out.Cost.Unknown}}
	if err == nil && out.Error != "" {
		err = errors.New(out.Error)
	}
	return resp, err
}
