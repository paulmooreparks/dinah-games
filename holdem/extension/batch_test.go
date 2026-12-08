package extension

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/paulmooreparks/dinah-games/backend"
)

// TestAFinishedHandAndItsTableArePublishedTogether holds a hand's end
// between its two writes, the hand's document and the table that records
// the hand as finished, and opens a new table in that moment with the store
// one document from full. Saved one at a time, as before, the new table
// finds the hand still in progress, cannot prune it, and is refused. Saved
// together under one hold of the lock, it waits, then finds room.
func TestAFinishedHandAndItsTableArePublishedTogether(t *testing.T) {
	for _, together := range []bool{false, true} {
		dinah := standIn(t)
		b := backend.New(Game, seeds())
		b.SetUnbatched(!together)
		id := do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)["table"].(string)
		// The first hand: until it is recorded as finished, there is no
		// finished hand to prune, only the hand being finished.
		untilHandOverDue(t, b, dinah, id)
		dinah.SetLimit(dinah.Count() + 1)
		b.MaxDocuments = dinah.Limit()

		held, release := make(chan struct{}), make(chan struct{})
		var once, freed sync.Once
		free := func() { freed.Do(func() { close(release) }) }
		t.Cleanup(free)
		hold := func() { once.Do(func() { close(held); <-release }) }
		if together {
			// Inside the lock, between the hand's document and the table.
			b.SetWriteHooks(nil, func(next string) {
				if next == "table-"+id {
					hold()
				}
			})
		} else {
			// The table's write, after the hand's document has been saved
			// and the lock let go.
			dinah.Before = func(tool, op, name string) {
				if tool == "host.data" && op == "write" && name == "table-"+id {
					hold()
				}
			}
		}
		ended := make(chan error, 1)
		go func() {
			_, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
			ended <- err
		}()
		reached(t, held, ended, "the table's write after the hand's document")
		created := make(chan error, 1)
		go func() {
			_, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "U", "seats": `+twoModels+`}`))
			created <- err
		}()
		if !together {
			err := <-created
			free()
			if err == nil || !strings.Contains(err.Error(), "no room") {
				t.Fatalf("saved one at a time, the creation in the gap gave %v", err)
			}
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			continue
		}
		select {
		case err := <-created:
			t.Fatalf("a creation went ahead while a hand's end held the lock: %v", err)
		default:
		}
		free()
		if err := <-ended; err != nil {
			t.Fatal(err)
		}
		if err := <-created; err != nil {
			t.Fatalf("saved together, the creation after the hand's end gave %v", err)
		}
		if dinah.Count() > dinah.Limit() {
			t.Fatalf("%d documents in a store of %d", dinah.Count(), dinah.Limit())
		}
		agree(t, b, dinah)
	}
}
