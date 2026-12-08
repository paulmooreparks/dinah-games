package backend

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/paulmooreparks/dinah-games/engine"
)

// store is the tables' data port. It is hostData with the one guard that
// keeps the store within Dinah's document limit, placed where a document
// is created: a Save to a name that may not exist yet takes the write
// lock, checks for room, prunes if it must, writes and lets go. A Save over
// a document that exists needs no room. No model is ever asked while the
// lock is held, since only Save takes it and Save asks no model.
type store struct {
	b *Backend

	known sync.Map // table documents this backend has read or written

	mu   sync.Mutex  // the write lock
	held atomic.Bool // set while mu is held, for tests
}

func (s *store) Load(ctx context.Context, key string) ([]byte, error) {
	return hostData{}.Load(ctx, key)
}

func (s *store) Delete(ctx context.Context, key string) error {
	return hostData{}.Delete(ctx, key)
}

func (s *store) Save(ctx context.Context, key string, data []byte) error {
	if _, known := s.known.Load(key); known {
		// A table's own document, which this backend has read or written:
		// writing it again needs no room.
		return hostData{}.Save(ctx, key, data)
	}
	return s.SaveAll(ctx, []engine.Document{{Key: key, Data: data}})
}

// SaveAll saves several documents under one hold of the write lock: one
// check for room counting every document not yet stored, then every write
// in order. A table finishes a hand through it, so no other creation can
// come between the hand's document and the table that records the hand as
// finished, and find the hand still in progress.
func (s *store) SaveAll(ctx context.Context, docs []engine.Document) error {
	s.lock()
	defer s.unlock()
	if s.b.beforeWrite != nil {
		s.b.beforeWrite()
	}
	all, err := names(ctx)
	if err != nil {
		return err
	}
	fresh := 0
	for _, d := range docs {
		if !slices.Contains(all, d.Key) {
			fresh++
		}
	}
	if err := s.makeRoom(ctx, all, fresh); err != nil {
		return err
	}
	for i, d := range docs {
		if i > 0 && s.b.betweenWrites != nil {
			s.b.betweenWrites(d.Key)
		}
		if err := (hostData{}).Save(ctx, d.Key, d.Data); err != nil {
			return err
		}
		if _, hand, ok := engine.ParseKey(d.Key); ok && hand == 0 {
			s.known.Store(d.Key, true)
		}
	}
	return nil
}

func (s *store) lock()   { s.mu.Lock(); s.held.Store(true) }
func (s *store) unlock() { s.held.Store(false); s.mu.Unlock() }

// WriteLocked reports whether the write lock is held, for tests.
func (b *Backend) WriteLocked() bool { return b.store.held.Load() }

// tablesIn reads what each table in a list of documents refers to, from
// its saved document. It never touches an open table, so it takes no
// table's lock.
func tablesIn(ctx context.Context, all []string) (map[string]engine.TableInfo, error) {
	tables := map[string]engine.TableInfo{}
	for _, n := range all {
		if id, hand, ok := engine.ParseKey(n); ok && hand == 0 {
			raw, err := hostData{}.Load(ctx, n)
			if err != nil {
				return nil, err
			}
			info, err := engine.Peek(raw)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", n, err)
			}
			tables[id] = info
		}
	}
	return tables, nil
}

// orphans are the hand documents in a list that no table refers to.
func orphans(all []string, tables map[string]engine.TableInfo) []string {
	var out []string
	for _, n := range all {
		id, hand, ok := engine.ParseKey(n)
		if !ok || hand == 0 {
			continue
		}
		if info, found := tables[id]; !found || !info.Refers(hand) {
			out = append(out, n)
		}
	}
	return out
}

// makeRoom makes room for fresh new documents when the store cannot take
// them. It
// deletes the hand documents no table refers to, then the oldest finished
// hands of the least recently played table, then of the next, and so on.
// A table's own document and a hand in progress are never deleted. A
// deletion that fails leaves a document that is found again next time.
// The caller holds the write lock.
func (s *store) makeRoom(ctx context.Context, all []string, fresh int) error {
	max := s.b.MaxDocuments
	if fresh == 0 || len(all)+fresh <= max {
		return nil
	}
	tables, err := tablesIn(ctx, all)
	if err != nil {
		return err
	}
	count := len(all)
	gone := map[string]bool{}
	for _, n := range orphans(all, tables) {
		if (hostData{}).Delete(ctx, n) == nil {
			count--
			gone[n] = true
		}
	}
	if count+fresh <= max {
		return nil
	}
	need := count + fresh - max
	if freed := dropOldest(ctx, all, tables, gone, need+pruneSlack); freed < need {
		return fmt.Errorf("there is no room for another document among the %d Dinah keeps for this extension", max)
	}
	return nil
}

// dropOldest deletes up to target finished hands, the oldest of the least
// recently played table first, and returns how many it deleted. Documents
// already gone are skipped, and a hand in progress is never touched.
func dropOldest(ctx context.Context, all []string, tables map[string]engine.TableInfo, gone map[string]bool, target int) int {
	hands := map[string][]int{}
	for _, n := range all {
		if id, hand, ok := engine.ParseKey(n); ok && hand > 0 && !gone[n] && hand <= tables[id].Finished {
			hands[id] = append(hands[id], hand)
		}
	}
	ids := make([]string, 0, len(hands))
	for id := range hands {
		slices.Sort(hands[id])
		ids = append(ids, id)
	}
	slices.SortStableFunc(ids, func(x, y string) int {
		if c := tables[x].Played.Compare(tables[y].Played); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	})
	freed := 0
	for _, id := range ids {
		for _, h := range hands[id] {
			if freed >= target {
				return freed
			}
			if (hostData{}).Delete(ctx, engine.HandKey(id, h)) == nil {
				freed++
			}
		}
	}
	return freed
}

// Reconcile deletes every hand document no table refers to, as makeRoom
// does first when the store is full.
func (b *Backend) Reconcile(ctx context.Context, h Caller) error {
	ctx = withHost(ctx, h)
	b.store.lock()
	defer b.store.unlock()
	all, err := names(ctx)
	if err != nil {
		return err
	}
	tables, err := tablesIn(ctx, all)
	if err != nil {
		return err
	}
	for _, n := range orphans(all, tables) {
		_ = hostData{}.Delete(ctx, n)
	}
	return nil
}

// Prune deletes up to n of the oldest finished hands of the least recently
// played tables, as makeRoom does when the store is full, and returns how
// many it deleted.
func (b *Backend) Prune(ctx context.Context, h Caller, n int) (int, error) {
	ctx = withHost(ctx, h)
	b.store.lock()
	defer b.store.unlock()
	all, err := names(ctx)
	if err != nil {
		return 0, err
	}
	tables, err := tablesIn(ctx, all)
	if err != nil {
		return 0, err
	}
	return dropOldest(ctx, all, tables, nil, n), nil
}
