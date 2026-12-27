package debugui

import "sync"

// ring is a thread-safe ring buffer that numbers its entries and notifies
// subscribers of new ones.
type ring[T any] struct {
	mu          sync.RWMutex
	size        int
	entries     []T
	nextID      int
	subscribers []func(T)
}

func newRing[T any](size int) *ring[T] {
	return &ring[T]{size: size, entries: make([]T, 0, 256)}
}

// Subscribe registers a callback for new entries.
func (r *ring[T]) Subscribe(fn func(T)) {
	r.mu.Lock()
	r.subscribers = append(r.subscribers, fn)
	r.mu.Unlock()
}

// Clear removes all entries and restarts numbering.
func (r *ring[T]) Clear() {
	r.mu.Lock()
	r.reset()
	r.mu.Unlock()
}

// Entries returns a page of entries, oldest first.
func (r *ring[T]) Entries(offset, limit int) []T {
	r.mu.RLock()
	defer r.mu.RUnlock()

	n := len(r.entries)
	if offset >= n {
		return nil
	}
	end := min(offset+limit, n)
	result := make([]T, end-offset)
	oldest := r.oldest()
	for i := range result {
		result[i] = r.entries[(oldest+offset+i)%n]
	}
	return result
}

// All returns all stored entries, oldest first.
func (r *ring[T]) All() []T {
	r.mu.RLock()
	defer r.mu.RUnlock()

	oldest := r.oldest()
	result := make([]T, 0, len(r.entries))
	result = append(result, r.entries[oldest:]...)
	return append(result, r.entries[:oldest]...)
}

// add stores the entry build returns for its ID, then notifies subscribers.
// build runs with mu held.
func (r *ring[T]) add(build func(id int) T) {
	r.mu.Lock()
	id := r.nextID
	r.nextID++
	e := build(id)
	if len(r.entries) < r.size {
		r.entries = append(r.entries, e)
	} else {
		r.entries[id%r.size] = e
	}
	subs := make([]func(T), len(r.subscribers))
	copy(subs, r.subscribers)
	r.mu.Unlock()

	for _, fn := range subs {
		fn(e)
	}
}

// oldest returns the index of the oldest entry. Caller holds mu.
func (r *ring[T]) oldest() int {
	if len(r.entries) < r.size {
		return 0
	}
	return r.nextID % r.size
}

// reset empties the ring. Caller holds mu.
func (r *ring[T]) reset() {
	r.entries = r.entries[:0]
	r.nextID = 0
}
