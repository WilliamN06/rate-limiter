package memory

import (
	"sync"
	"time"
)

// RingBuffer stores timestamps in a fixed-size circular buffer
type RingBuffer struct {
	mu         sync.RWMutex
	timestamps []time.Time
	head       int
	size       int
	capacity   int
}

// NewRingBuffer creates a new ring buffer with the given capacity
func NewRingBuffer(capacity int) *RingBuffer {
	return &RingBuffer{
		timestamps: make([]time.Time, capacity),
		head:       0,
		size:       0,
		capacity:   capacity,
	}
}

// Add adds a timestamp to the buffer
func (rb *RingBuffer) Add(ts time.Time) {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	rb.timestamps[rb.head] = ts
	rb.head = (rb.head + 1) % rb.capacity
	if rb.size < rb.capacity {
		rb.size++
	}
}

// GetValid returns all timestamps after the given time
// The returned slice is sorted from oldest to newest
func (rb *RingBuffer) GetValid(after time.Time) []time.Time {
	rb.mu.RLock()
	defer rb.mu.RUnlock()

	if rb.size == 0 {
		return []time.Time{}
	}

	// Collect valid timestamps
	var valid []time.Time
	for i := 0; i < rb.size; i++ {
		// Read in chronological order (oldest first)
		idx := (rb.head - rb.size + i + rb.capacity) % rb.capacity
		ts := rb.timestamps[idx]
		if ts.After(after) {
			valid = append(valid, ts)
		}
	}

	return valid
}

// Prune removes all timestamps before the given time.
// Timestamps are stored oldest first, so this only advances past the oldest
// entries instead of rebuilding the buffer.
func (rb *RingBuffer) Prune(before time.Time) int {
	rb.mu.Lock()
	defer rb.mu.Unlock()

	removed := 0
	for rb.size > 0 {
		tail := (rb.head - rb.size + rb.capacity) % rb.capacity
		if rb.timestamps[tail].After(before) {
			break
		}
		rb.timestamps[tail] = time.Time{}
		rb.size--
		removed++
	}

	return removed
}

// Size returns the current number of timestamps in the buffer
func (rb *RingBuffer) Size() int {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	return rb.size
}

// Clear removes all timestamps
func (rb *RingBuffer) Clear() {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	rb.timestamps = make([]time.Time, rb.capacity)
	rb.head = 0
	rb.size = 0
}

// IsEmpty returns true if the buffer has no timestamps
func (rb *RingBuffer) IsEmpty() bool {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	return rb.size == 0
}