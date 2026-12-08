package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/backend/backendtest"
	"github.com/paulmooreparks/dinah-games/engine"
)

const twoModels = `[{"kind": "model", "provider": "prov", "model": "small"}, {"kind": "model", "provider": "prov", "model": "small"}]`

// holdBound is the longest a test waits for a caller to reach the point
// where a hook holds it. It is far longer than any step takes, and far
// shorter than the test binary's own timeout.
const holdBound = 10 * time.Second

// reached waits until a caller reaches the point where a hook holds it. It
// fails the test at once if the caller finishes without being held, and
// after holdBound if neither happens, so that a hook that is never called
// fails the test quickly with its reason.
func reached(t *testing.T, held <-chan struct{}, finished <-chan error, where string) {
	t.Helper()
	select {
	case <-held:
	case err := <-finished:
		t.Fatalf("the caller finished (%v) without being held at %s; the hook that holds it was not called", err, where)
	case <-time.After(holdBound):
		t.Fatalf("no caller was held at %s within %v; the hook that holds it was not called", where, holdBound)
	}
}

// agree reconciles, then checks from first principles that the stored
// documents are what the tables allow: a hand document only for a table
// that exists, numbered from 1 to the table's last finished hand, or the
// hand in progress while it is in progress. It reads each table's own
// document for that, not the engine's helper.
func agree(t *testing.T, b *backend.Backend, d *backendtest.Dinah) {
	t.Helper()
	if err := b.Reconcile(bg, d.Host()); err != nil {
		t.Fatal(err)
	}
	docs := d.Documents()
	type saved struct {
		Hands   int              `json:"hands"`
		Current *json.RawMessage `json:"current"`
	}
	tables := map[string]saved{}
	for name, raw := range docs {
		if id, ok := strings.CutPrefix(name, "table-"); ok {
			var s saved
			if err := json.Unmarshal(raw, &s); err != nil {
				t.Fatal(err)
			}
			tables[id] = s
		}
	}
	for name := range docs {
		if strings.HasPrefix(name, "table-") {
			continue
		}
		rest, ok := strings.CutPrefix(name, "hand-")
		if !ok {
			t.Fatalf("an unknown document %s", name)
		}
		k := strings.LastIndexByte(rest, '-')
		var n int
		fmt.Sscan(rest[k+1:], &n)
		s, found := tables[rest[:k]]
		if !found {
			t.Fatalf("%s is stored and its table is not", name)
		}
		finished := s.Hands
		if s.Current != nil {
			finished--
		}
		if !(n >= 1 && n <= finished) && !(s.Current != nil && n == s.Hands) {
			t.Fatalf("%s is stored, and table %s has finished %d hands and %v one in progress", name, rest[:k], finished, s.Current != nil)
		}
	}
}

// untilHandOverDue advances a table until its next step ends a hand.
func untilHandOverDue(t *testing.T, b *backend.Backend, d *backendtest.Dinah, id string) {
	t.Helper()
	for guard := 0; guard < 500; guard++ {
		raw, _ := d.Document("table-" + id)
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
	dinah := standIn(t)
	b := backend.New(Game, seeds())
	_, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "Two of us", "seats": [{"kind": "person"}, {"kind": "person"}]}`))
	if err == nil || !strings.Contains(err.Error(), "at most one person") {
		t.Fatalf("two person seats gave %v", err)
	}
	if dinah.Count() != 0 {
		t.Fatalf("a refused table left %d documents", dinah.Count())
	}
}

func TestAFailedTableWriteLeavesNothing(t *testing.T) {
	for _, done := range []bool{false, true} {
		dinah := standIn(t)
		b := backend.New(Game, seeds())
		dinah.Fail = func(op, name string) (bool, bool) { return op == "write", done }
		if _, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "T", "seats": `+twoModels+`}`)); err == nil {
			t.Fatal("a table was made although its write failed")
		}
		dinah.Fail = nil
		// Either the whole table is stored, or nothing.
		if !done && dinah.Count() != 0 {
			t.Fatalf("a failed write left %d documents", dinah.Count())
		}
		fresh := backend.New(Game, seeds())
		list := do(t, fresh, dinah, "tables", `{}`)["tables"].([]any)
		if len(list) != dinah.Count() {
			t.Fatalf("%d tables listed for %d documents", len(list), dinah.Count())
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
	dinah := standIn(t)
	b := backend.New(Game, seeds())
	id := do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)["table"].(string)
	untilHandOverDue(t, b, dinah, id)
	dinah.Fail = func(op, name string) (bool, bool) { return op == "write" && name == "table-"+id, false }
	if _, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+id+`"}`)); err == nil {
		t.Fatal("the step succeeded although the table's save failed")
	}
	dinah.Fail = nil
	if _, ok := dinah.Document(engine.HandKey(id, 1)); !ok {
		t.Fatal("the hand's document was not written first")
	}
	dinah.SetLimit(dinah.Count()) // the store is full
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
	dinah := standIn(t)
	dinah.SetLimit(12)
	b := backend.New(Game, seeds())
	b.MaxDocuments = 12
	a := do(t, b, dinah, "new-table", `{"title": "A", "seats": `+twoModels+`}`)["table"].(string)
	c := do(t, b, dinah, "new-table", `{"title": "B", "seats": `+twoModels+`}`)["table"].(string)
	hands := func(id string, n int) {
		t.Helper()
		for done := 0; done < n; {
			out, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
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
	dinah.Fail = func(op, name string) (bool, bool) { return op == "delete", false }
	// While every delete fails, pruning moves the tables' first kept hand
	// but frees nothing, so a step that needs room fails; the hands it
	// could not delete stay behind for now.
	failed := 0
	for i := 0; i < 60; i++ {
		if _, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+c+`"}`)); err != nil {
			failed++
		}
	}
	if failed == 0 {
		t.Fatal("no step needed room while deletes failed")
	}
	dinah.Fail = nil
	stale := 0
	for _, name := range dinah.Names() {
		if _, hand, _ := engine.ParseKey(name); hand > 0 {
			stale++
		}
	}
	fresh := backend.New(Game, seeds())
	fresh.MaxDocuments = 12
	agree(t, fresh, dinah)
	if dinah.Count() > 12 {
		t.Fatalf("%d documents in a store of 12", dinah.Count())
	}
	t.Logf("%d hand documents before reconciling, %d documents after", stale, dinah.Count())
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
				dinah := standIn(t)
				dinah.SetLimit(8)
				b := backend.New(Game, seeds())
				b.MaxDocuments = 8
				seen := 0
				dinah.Fail = func(op, name string) (bool, bool) {
					seen++
					return seen == n, done
				}
				ids := []string{}
				for step := 0; step < 120; step++ {
					if len(ids) < 2 {
						out, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "T", "seats": `+twoModels+`}`))
						if err == nil {
							raw, _ := json.Marshal(out)
							var o struct{ Table string }
							json.Unmarshal(raw, &o)
							ids = append(ids, o.Table)
						}
						continue
					}
					_, _ = b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+ids[step%2]+`"}`))
				}
				dinah.Fail = nil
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
		dinah := standIn(t)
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
		dinah.SetLimit(dinah.Count() + 1)
		b.MaxDocuments = dinah.Limit()
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for _, id := range ids {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				_, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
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
		if dinah.Count() > dinah.Limit() {
			t.Fatalf("%d documents in a store of %d", dinah.Count(), dinah.Limit())
		}
		agree(t, b, dinah)
	}
}

// TestAStrayHandDocumentIsDeleted covers the review's leak: a document for
// a hand that is not in progress, past a table's last finished hand, and
// one for a table that does not exist. Reconciling deletes both, and a
// finished hand whose deletion failed during pruning is deleted by the
// next pruning.
func TestAStrayHandDocumentIsDeleted(t *testing.T) {
	dinah := standIn(t)
	b := backend.New(Game, seeds())
	id := do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)["table"].(string)
	untilHandOverDue(t, b, dinah, id)
	do(t, b, dinah, "advance", `{"table": "`+id+`"}`) // hand 1 ends; no hand is in progress
	dinah.Put(engine.HandKey(id, 2), []byte(`{}`))
	dinah.Put(engine.HandKey("000000000000000000000000", 1), []byte(`{}`))
	agree(t, b, dinah)
	for _, name := range []string{engine.HandKey(id, 2), engine.HandKey("000000000000000000000000", 1)} {
		if _, ok := dinah.Document(name); ok {
			t.Fatalf("%s was not deleted", name)
		}
	}
	dinah.Fail = func(op, name string) (bool, bool) { return op == "delete", false }
	if n, _ := b.Prune(bg, dinah.Host(), 5); n != 0 {
		t.Fatalf("%d deleted while deletes fail", n)
	}
	dinah.Fail = nil
	if _, ok := dinah.Document(engine.HandKey(id, 1)); !ok {
		t.Fatal("a hand whose deletion failed is gone")
	}
	agree(t, b, dinah)
	if n, _ := b.Prune(bg, dinah.Host(), 5); n != 1 {
		t.Fatalf("the next pruning deleted %d", n)
	}
	if _, ok := dinah.Document(engine.HandKey(id, 1)); ok {
		t.Fatal("the next pruning left the hand")
	}
	if _, err := b.Hand(bg, dinah.Host(), id, 1); !errors.Is(err, engine.ErrPruned) {
		t.Fatalf("the pruned hand reads as %v", err)
	}
}

// TestNoModelIsAskedWhileTheWriteLockIsHeld plays two tables to many hands
// in a small store, so that tables are made and hands written and pruned,
// and fails if a model is ever asked while the write lock is held. One
// caller plays, so the lock can only be its own.
func TestNoModelIsAskedWhileTheWriteLockIsHeld(t *testing.T) {
	dinah := standIn(t)
	dinah.SetLimit(10)
	b := backend.New(Game, seeds())
	b.MaxDocuments = 10
	asks := 0
	dinah.Before = func(tool, _, _ string) {
		if tool != "host.ask" {
			return
		}
		asks++
		if b.WriteLocked() {
			t.Error("a model was asked while the write lock was held")
		}
	}
	seats := `{"title": "T", "settings": {"talkBetweenHands": true}, "seats": ` + twoModels + `}`
	ids := []string{do(t, b, dinah, "new-table", seats)["table"].(string), do(t, b, dinah, "new-table", seats)["table"].(string)}
	for i := 0; i < 400; i++ {
		do(t, b, dinah, "advance", `{"table": "`+ids[i%2]+`"}`)
	}
	if asks == 0 {
		t.Fatal("no model was asked")
	}
	agree(t, b, dinah)
}

// TestACreationWaitsForAnotherInProgress holds one caller inside the write
// lock, while it writes a finished hand's document, and starts two more: a
// step on the same table and a new table. Neither may create a document
// until the first has written, and all three then succeed.
func TestACreationWaitsForAnotherInProgress(t *testing.T) {
	dinah := standIn(t)
	b := backend.New(Game, seeds())
	id := do(t, b, dinah, "new-table", `{"title": "T", "seats": `+twoModels+`}`)["table"].(string)
	untilHandOverDue(t, b, dinah, id)
	dinah.SetLimit(dinah.Count() + 1)
	b.MaxDocuments = dinah.Limit()
	held, release := make(chan struct{}), make(chan struct{})
	var once, freed sync.Once
	free := func() { freed.Do(func() { close(release) }) }
	t.Cleanup(free) // a failing test must not leave the host holding a caller
	var mu sync.Mutex
	var order []string
	dinah.Before = func(tool, op, name string) {
		if tool != "host.data" || op != "write" {
			return
		}
		if strings.HasPrefix(name, "hand-") {
			once.Do(func() { close(held); <-release })
		}
		mu.Lock()
		order = append(order, name)
		mu.Unlock()
	}
	first := make(chan error, 1)
	go func() {
		_, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
		first <- err
	}()
	reached(t, held, first, "the finished hand's write")
	if !b.WriteLocked() {
		t.Fatal("a finished hand is being written without the write lock")
	}
	same, other := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+id+`"}`))
		same <- err
	}()
	go func() {
		_, err := b.Do(bg, dinah.Host(), "new-table", json.RawMessage(`{"title": "U", "seats": `+twoModels+`}`))
		other <- err
	}()
	mu.Lock()
	early := len(order)
	mu.Unlock()
	if early != 0 {
		t.Fatalf("documents were written while another creation held the lock: %v", order)
	}
	free()
	for _, ch := range []chan error{first, same, other} {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
	if len(order) < 2 || !strings.HasPrefix(order[0], "hand-") {
		t.Fatalf("the writes happened in the order %v", order)
	}
	if dinah.Count() > dinah.Limit() {
		t.Fatalf("%d documents in a store of %d", dinah.Count(), dinah.Limit())
	}
	agree(t, b, dinah)
}

// TestAStepThatCreatesNothingDoesNotWaitForTheLock holds the write lock in
// one table's finished-hand write and checks that a model's move at another
// table goes ahead, asking its model, while the lock is held elsewhere.
func TestAStepThatCreatesNothingDoesNotWaitForTheLock(t *testing.T) {
	dinah := standIn(t)
	b := backend.New(Game, seeds())
	a := do(t, b, dinah, "new-table", `{"title": "A", "seats": `+twoModels+`}`)["table"].(string)
	c := do(t, b, dinah, "new-table", `{"title": "C", "seats": `+twoModels+`}`)["table"].(string)
	untilHandOverDue(t, b, dinah, a)
	for i := 0; i < 3; i++ {
		do(t, b, dinah, "advance", `{"table": "`+c+`"}`) // introductions and the deal
	}
	held, release := make(chan struct{}), make(chan struct{})
	var once, freed sync.Once
	free := func() { freed.Do(func() { close(release) }) }
	t.Cleanup(free) // a failing test must not leave the host holding a caller
	dinah.Before = func(tool, op, name string) {
		if tool == "host.data" && op == "write" && strings.HasPrefix(name, "hand-"+a) {
			once.Do(func() { close(held); <-release })
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := b.Do(bg, dinah.Host(), "advance", json.RawMessage(`{"table": "`+a+`"}`))
		done <- err
	}()
	reached(t, held, done, "table A's finished hand's write")
	out := do(t, b, dinah, "advance", `{"table": "`+c+`"}`)
	if kind := out["step"].(map[string]any)["kind"]; kind != "moved" && kind != "introduced" {
		t.Fatalf("the other table's step was %v", kind)
	}
	free()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	agree(t, b, dinah)
}
