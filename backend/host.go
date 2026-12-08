package backend

import (
	"context"
	"errors"

	extension "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/engine"
	"github.com/paulmooreparks/dinah-games/engine/modelseat"
)

// The host services a game's backend calls through Host.Call, with the
// extension SDK's own input and result types. They need the permissions
// models.ask and data.private, which the SDK accepts from v0.1.4.
const (
	serviceModels = "host.models"
	serviceAsk    = "host.ask"
	serviceData   = "host.data"
)

// Model is one of the person's configured models that can play.
type Model = extension.Model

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
// extension, 1 MiB. The games' limits keep a table well within it; see
// docs/design.md.
const DocumentLimit = 1 << 20

func (hostData) Load(ctx context.Context, key string) ([]byte, error) {
	h, err := hostOf(ctx)
	if err != nil {
		return nil, err
	}
	var out extension.DataResult
	if err := h.Call(ctx, serviceData, extension.DataInput{Op: "read", Name: key}, &out); err != nil {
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
	return h.Call(ctx, serviceData, extension.DataInput{Op: "delete", Name: key}, nil)
}

func (hostData) Save(ctx context.Context, key string, data []byte) error {
	h, err := hostOf(ctx)
	if err != nil {
		return err
	}
	return h.Call(ctx, serviceData, extension.DataInput{Op: "write", Name: key, Document: data}, nil)
}

// hostAsker is the model seats' way to ask a model, over host.ask.
type hostAsker struct{}

func (hostAsker) Ask(ctx context.Context, r modelseat.Request) (modelseat.Response, error) {
	h, err := hostOf(ctx)
	if err != nil {
		return modelseat.Response{}, err
	}
	var out extension.AskResult
	err = h.Call(ctx, serviceAsk, extension.AskInput{Provider: r.Provider, Model: r.Model, System: r.System, Input: r.Input, JSON: r.JSON, MaxTokens: r.MaxTokens}, &out)
	resp := modelseat.Response{Text: out.Text, Cost: modelseat.Cost{Unit: out.Cost.Unit, In: out.Cost.In, Out: out.Cost.Out, Unknown: out.Cost.Unknown}}
	if err == nil && out.Error != "" {
		err = errors.New(out.Error)
	}
	return resp, err
}
