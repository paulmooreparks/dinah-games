package extension

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/engine"
)

const twoModels = `[{"kind": "model", "provider": "prov", "model": "small"}, {"kind": "model", "provider": "prov", "model": "small"}]`

// agree checks that the stored documents and the tables say the same: after
// reconciliation, every hand document belongs to a table that keeps it, and
// every hand a table keeps has its document.
func agree(t *testing.T, b *backend.Backend, d *standInDinah) {
	t.Helper()
	if err := b.Reconcile(bg, d.host()); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	docs := map[string][]byte{}
	for k, v := range d.docs {
		docs[k] = v
	}
	d.mu.Unlock()
	tables := map[string]engine.TableInfo{}
	for name, raw := range docs {
		if id, hand, ok := engine.ParseKey(name); ok && hand == 0 {
			info, err := engine.Peek(raw)
			if err != nil {
				t.Fatal(err)
			}
			tables[id] = info
		}
	}
	for name := range docs {
		id, hand, ok := engine.ParseKey(name)
		if !ok {
			t.Fatalf("an unknown document %s", name)
		}
		if hand == 0 {
			continue
		}
		if info, found := tables[id]; !found || !info.Keeps(hand) {
			t.Fatalf("%s is stored, and no table refers to it", name)
		}
	}
	for id, info := range tables {
		for h := info.First; info.First > 0 && h <= info.Finished; h++ {
			if _, ok := docs[engine.HandKey(id, h)]; !ok {
				t.Fatalf("table %s keeps hand %d, and its document is missing", id, h)
			}
		}
	}
}

// untilHandOverDue advances a table until its next step ends a hand.
func untilHandOverDue(t *testing.T, b *backend.Backend, d *standInDinah, id string) {
	t.Helper()
	for guard := 0; guard < 500; guard++ {
		raw := d.docs["table-"+id]
		var sv struct {
			Current *engine.HandRecord `json:"current"`
		}
		json.Unmarshal(raw, &sv)
		if sv.Current != nil {
			// A hand is in progress; see whether the rules wait for anyone.
			opened := do(t, b, d, "open", `{"table": "`+id+`"}`)
			view := opened["view"].(map[string]any)["view"].(map[string]any)
			if _, toAct := view["toAct"]; !toAct {
				return
			}
		}
		do(t, b, d, "advance", `{"table": "`+id+`"}`)
	}
	t.Fatal("no hand came to its end")
}

func TestTwoPersonSeatsWriteNothing(t *testing.T) {
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	_, err := b.Do(bg, dinah.host(), "new-table", json.RawMessage(`{"title": "Two of us", "seats": [{"kind": "person"}, {"kind": "person"}]}`))
	if err == nil || !strings.Contains(err.Error(), "at most one person") {
		t.Fatalf("two person seats gave %v", err)
	}
	if len(dinah.docs) != 0 {
		t.Fatalf("a refused table left %d documents", len(dinah.docs))
	}
}

func TestAFailedTableWriteLeavesNothing(t *testing.T) {
	for _, done := range []bool{false, true} {
		dinah := newStandInDinah(t)
		b := backend.New(Game, seeds())
		dinah.fail = func(op, name string) (bool, bool) { return op == "write", done }
		if _, err := b.Do(bg, dinah.host(), "new-table", json.RawMessage(`{"title": "T", "seats": `+twoModels+`}`)); err == nil {
			t.Fatal("a table was made although its write failed")
		}
		dinah.fail = nil
		// Either the whole table is stored, or nothing.
		if !done && len(dinah.docs) != 0 {
			t.Fatalf("a failed write left %d documents", len(dinah.docs))
		}
		fresh := backend.New(Game, seeds())
		list := do(t, fresh, dinah, "tables", `{}`)["tables"].([]any)
		if len(list) != len(dinah.docs) {
			t.Fatalf("%d tables listed for %d documents", len(list), len(dinah.docs))
		}
		for _, entry := range list {
			if e := entry.(map[string]any); e["error"] != nil || len(e["seats"].([]any)) != 2 {
				t.Fatalf("a table was stored in part: %v", e)
			}
		}
		do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)
		agree(t, b, dinah)
	}
}

// TestAFailureBetweenTheHandAndTheTableWrites lets a hand's document be
// written and the table's save fail, then fills the store. The retry writes
// over the hand's document, needs no room, and finishes the hand.
func TestAFailureBetweenTheHandAndTheTableWrites(t *testing.T) {
	dinah := newStandInDinah(t)
	b := backend.New(Game, seeds())
	id := do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)["table"].(string)
	untilHandOverDue(t, b, dinah, id)
	dinah.fail = func(op, name string) (bool, bool) { return op == "write" && name == "table-"+id, false }
	if _, err := b.Do(bg, dinah.host(), "advance", json.RawMessage(`{"table": "`+id+`"}`)); err == nil {
		t.Fatal("the step succeeded although the table's save failed")
	}
	dinah.fail = nil
	if _, ok := dinah.docs[engine.HandKey(id, 1)]; !ok {
		t.Fatal("the hand's document was not written first")
	}
	dinah.limit = len(dinah.docs) // the store is full
	out := do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
	if step := out["step"].(map[string]any); step["kind"] != "hand-over" {
		t.Fatalf("the retry did not end the hand: %v", step)
	}
	agree(t, b, dinah)
	// A backend started afresh sees the same.
	agree(t, backend.New(Game, seeds()), dinah)
}

// TestFailedDeletesAreFoundAgain fills a small store, makes every delete
// fail while pruning, and checks that the documents left behind are found
// and removed at the next decision, by this backend or a fresh one.
func TestFailedDeletesAreFoundAgain(t *testing.T) {
	dinah := newStandInDinah(t)
	dinah.limit = 12
	b := backend.New(Game, seeds())
	b.MaxDocuments = 12
	a := do(t, b, dinah, "new-table", `{"title": "A", "seats": `+twoModels+`}`)["table"].(string)
	c := do(t, b, dinah, "new-table", `{"title": "B", "seats": `+twoModels+`}`)["table"].(string)
	hands := func(id string, n int) {
		t.Helper()
		for done := 0; done < n; {
			out, err := b.Do(bg, dinah.host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
			if err != nil {
				t.Fatal(err)
			}
			if out.(interface{}) != nil {
				raw, _ := json.Marshal(out)
				if strings.Contains(string(raw), `"kind":"hand-over"`) {
					done++
				}
			}
		}
	}
	hands(a, 5)
	hands(c, 5)
	dinah.fail = func(op, name string) (bool, bool) { return op == "delete", false }
	// While every delete fails, pruning moves the tables' first kept hand
	// but frees nothing, so a step that needs room fails; the hands it
	// could not delete stay behind for now.
	failed := 0
	for i := 0; i < 60; i++ {
		if _, err := b.Do(bg, dinah.host(), "advance", json.RawMessage(`{"table": "`+c+`"}`)); err != nil {
			failed++
		}
	}
	if failed == 0 {
		t.Fatal("no step needed room while deletes failed")
	}
	dinah.fail = nil
	stale := 0
	for name := range dinah.docs {
		if _, hand, _ := engine.ParseKey(name); hand > 0 {
			stale++
		}
	}
	fresh := backend.New(Game, seeds())
	fresh.MaxDocuments = 12
	agree(t, fresh, dinah)
	if len(dinah.docs) > 12 {
		t.Fatalf("%d documents in a store of 12", len(dinah.docs))
	}
	t.Logf("%d hand documents before reconciling, %d documents after", stale, len(dinah.docs))
	// Play goes on once deletes work again.
	hands(c, 2)
	agree(t, b, dinah)
}

// TestInterruptedWritesLeaveDocumentsAndTablesAgreeing fails each write
// and each delete of a game in turn, both before and after the host did
// the work, then opens the tables afresh and plays on.
func TestInterruptedWritesLeaveDocumentsAndTablesAgreeing(t *testing.T) {
	for _, done := range []bool{false, true} {
		for n := 1; n <= 40; n++ {
			t.Run(fmt.Sprintf("operation %d, done %v", n, done), func(t *testing.T) {
				dinah := newStandInDinah(t)
				dinah.limit = 8
				b := backend.New(Game, seeds())
				b.MaxDocuments = 8
				seen := 0
				dinah.fail = func(op, name string) (bool, bool) {
					seen++
					return seen == n, done
				}
				ids := []string{}
				for step := 0; step < 120; step++ {
					if len(ids) < 2 {
						out, err := b.Do(bg, dinah.host(), "new-table", json.RawMessage(`{"title": "T", "seats": `+twoModels+`}`))
						if err == nil {
							raw, _ := json.Marshal(out)
							var o struct{ Table string }
							json.Unmarshal(raw, &o)
							ids = append(ids, o.Table)
						}
						continue
					}
					_, _ = b.Do(bg, dinah.host(), "advance", json.RawMessage(`{"table": "`+ids[step%2]+`"}`))
				}
				dinah.fail = nil
				fresh := backend.New(Game, seeds())
				fresh.MaxDocuments = 8
				agree(t, fresh, dinah)
				for _, id := range ids {
					do(t, fresh, dinah, "advance", `{"table": "`+id+`"}`)
				}
				agree(t, fresh, dinah)
			})
		}
	}
}

// TestHandsFinishingTogetherAtTheLimit brings two tables to the end of a
// hand with the store one document short, and ends both hands at once.
func TestHandsFinishingTogetherAtTheLimit(t *testing.T) {
	for round := 0; round < 5; round++ {
		dinah := newStandInDinah(t)
		b := backend.New(Game, seeds())
		ids := []string{}
		for i := 0; i < 2; i++ {
			ids = append(ids, do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)["table"].(string))
		}
		for _, id := range ids {
			for h := 0; h < 2; h++ {
				untilHandOverDue(t, b, dinah, id)
				do(t, b, dinah, "advance", `{"table": "`+id+`"}`)
			}
			untilHandOverDue(t, b, dinah, id)
		}
		dinah.limit = len(dinah.docs) + 1
		b.MaxDocuments = dinah.limit
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for _, id := range ids {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				_, err := b.Do(bg, dinah.host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
				errs <- err
			}(id)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("a hand could not end at the limit: %v", err)
			}
		}
		if len(dinah.docs) > dinah.limit {
			t.Fatalf("%d documents in a store of %d", len(dinah.docs), dinah.limit)
		}
		agree(t, b, dinah)
	}
}
