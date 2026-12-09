package memory

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WilliamN06/rate-limiter/internal/storage"
)

const (
	// DefaultRingBufferCapacity is the default max timestamps per key
	DefaultRingBufferCapacity = 1000
	
	// DefaultCleanupInterval is how often to clean up stale entries
	DefaultCleanupInterval = 5 * time.Minute
	
	// DefaultMaxKeys is the maximum number of keys to track
	DefaultMaxKeys = 10000
)

// InMemoryStore implements storage.Store using in-memory data structures
type InMemoryStore struct {
	// Counters for fixed window algorithm
	counters   sync.Map // key -> *counterEntry
	
	// Timestamp buffers for sliding window algorithm
	timestamps sync.Map // key -> *RingBuffer
	
	// Token bucket states
	tokens     sync.Map // key -> *storage.TokenState
	
	// Configuration
	maxKeys       int
	cleanupTicker *time.Ticker
	stopCleanup   chan struct{}
	
	// Statistics
	stats struct {
		sync.RWMutex
		counterKeys     int64
		timestampKeys   int64
		tokenKeys       int64
		timestampCount  int64 // Total timestamp entries across all keys
	}
}

// counterEntry is a counter with an optional expiry time
type counterEntry struct {
	value     atomic.Int64
	expiresAt atomic.Int64 // unix nanoseconds, 0 means it never expires
}

// reserveKey claims a slot for a new key, failing if the store is full.
// Using a running count keeps the check O(1) instead of scanning every key.
func (s *InMemoryStore) reserveKey(count *int64) bool {
	n := atomic.AddInt64(count, 1)
	if s.maxKeys > 0 && n > int64(s.maxKeys) {
		atomic.AddInt64(count, -1)
		return false
	}
	return true
}

// Config configures the in-memory store
type StoreConfig struct {
	// MaxKeys is the maximum number of keys to track (0 = unlimited)
	MaxKeys int
	
	// RingBufferCapacity is the max timestamps per key for sliding window
	RingBufferCapacity int
	
	// CleanupInterval is how often to prune old entries (0 = disabled)
	CleanupInterval time.Duration
}

// DefaultConfig returns a reasonable default configuration
func DefaultConfig() *StoreConfig {
	return &StoreConfig{
		MaxKeys:            DefaultMaxKeys,
		RingBufferCapacity: DefaultRingBufferCapacity,
		CleanupInterval:    DefaultCleanupInterval,
	}
}

// NewInMemoryStore creates a new in-memory store with default configuration
func NewInMemoryStore() *InMemoryStore {
	return NewInMemoryStoreWithConfig(DefaultConfig())
}

// NewInMemoryStoreWithConfig creates a new in-memory store with custom configuration
func NewInMemoryStoreWithConfig(config *StoreConfig) *InMemoryStore {
	store := &InMemoryStore{
		maxKeys:       config.MaxKeys,
		stopCleanup:   make(chan struct{}),
	}
	
	// Start cleanup goroutine if interval is set
	if config.CleanupInterval > 0 {
		store.cleanupTicker = time.NewTicker(config.CleanupInterval)
		go store.cleanupLoop()
	}
	
	return store
}

// cleanupLoop periodically prunes stale entries
func (s *InMemoryStore) cleanupLoop() {
	for {
		select {
		case <-s.cleanupTicker.C:
			s.cleanup()
		case <-s.stopCleanup:
			return
		}
	}
}

// cleanup removes expired counters and old timestamps to prevent unbounded growth
func (s *InMemoryStore) cleanup() {
	now := time.Now()
	oneHourAgo := now.Add(-1 * time.Hour)

	s.counters.Range(func(key, value interface{}) bool {
		entry := value.(*counterEntry)
		exp := entry.expiresAt.Load()
		if exp != 0 && exp < now.UnixNano() {
			if s.counters.CompareAndDelete(key, value) {
				atomic.AddInt64(&s.stats.counterKeys, -1)
			}
		}
		return true
	})

	s.timestamps.Range(func(key, value interface{}) bool {
		if rb, ok := value.(*RingBuffer); ok {
			// Prune timestamps older than 1 hour
			removed := rb.Prune(oneHourAgo)
			if removed > 0 {
				atomic.AddInt64(&s.stats.timestampCount, -int64(removed))
			}
		}
		return true
	})
}

// Increment implements CounterStore.Increment
func (s *InMemoryStore) Increment(ctx context.Context, key string, delta int64) (int64, error) {
	return s.IncrementWithExpiry(ctx, key, delta, time.Time{})
}

// IncrementWithExpiry implements CounterStore.IncrementWithExpiry.
// A zero expiresAt means the counter never expires.
func (s *InMemoryStore) IncrementWithExpiry(ctx context.Context, key string, delta int64, expiresAt time.Time) (int64, error) {
	val, ok := s.counters.Load(key)
	if !ok {
		if !s.reserveKey(&s.stats.counterKeys) {
			return 0, fmt.Errorf("maximum number of keys (%d) exceeded", s.maxKeys)
		}
		var loaded bool
		val, loaded = s.counters.LoadOrStore(key, &counterEntry{})
		if loaded {
			// Another goroutine created it first, give the slot back
			atomic.AddInt64(&s.stats.counterKeys, -1)
		}
	}

	entry := val.(*counterEntry)
	if !expiresAt.IsZero() {
		entry.expiresAt.Store(expiresAt.UnixNano())
	}
	return entry.value.Add(delta), nil
}

// Get implements CounterStore.Get
func (s *InMemoryStore) Get(ctx context.Context, key string) (int64, error) {
	if val, ok := s.counters.Load(key); ok {
		return val.(*counterEntry).value.Load(), nil
	}
	return 0, nil
}

// GetCounters implements CounterStore.GetCounters
func (s *InMemoryStore) GetCounters(ctx context.Context) (map[string]int64, error) {
	result := make(map[string]int64)
	s.counters.Range(func(key, value interface{}) bool {
		if k, ok := key.(string); ok {
			if entry, ok := value.(*counterEntry); ok {
				result[k] = entry.value.Load()
			}
		}
		return true
	})
	return result, nil
}

// AddTimestamp implements TimestampStore.AddTimestamp
func (s *InMemoryStore) AddTimestamp(ctx context.Context, key string, ts time.Time) error {
	val, ok := s.timestamps.Load(key)
	if !ok {
		if !s.reserveKey(&s.stats.timestampKeys) {
			return fmt.Errorf("maximum number of timestamp keys (%d) exceeded", s.maxKeys)
		}
		var loaded bool
		val, loaded = s.timestamps.LoadOrStore(key, NewRingBuffer(DefaultRingBufferCapacity))
		if loaded {
			atomic.AddInt64(&s.stats.timestampKeys, -1)
		}
	}

	val.(*RingBuffer).Add(ts)
	atomic.AddInt64(&s.stats.timestampCount, 1)
	return nil
}

// GetTimestamps implements TimestampStore.GetTimestamps
func (s *InMemoryStore) GetTimestamps(ctx context.Context, key string, after time.Time) ([]time.Time, error) {
	if val, ok := s.timestamps.Load(key); ok {
		buffer := val.(*RingBuffer)
		return buffer.GetValid(after), nil
	}
	return []time.Time{}, nil
}

// PruneTimestamps implements TimestampStore.PruneTimestamps
func (s *InMemoryStore) PruneTimestamps(ctx context.Context, key string, before time.Time) error {
	if val, ok := s.timestamps.Load(key); ok {
		buffer := val.(*RingBuffer)
		removed := buffer.Prune(before)
		if removed > 0 {
			atomic.AddInt64(&s.stats.timestampCount, -int64(removed))
		}
	}
	return nil
}

// GetTokenState implements TokenStore.GetTokenState
func (s *InMemoryStore) GetTokenState(ctx context.Context, key string) (*storage.TokenState, error) {
	if val, ok := s.tokens.Load(key); ok {
		// Return a copy so callers can't mutate shared state without a write
		state := *val.(*storage.TokenState)
		return &state, nil
	}
	return nil, nil
}

// UpdateTokenState implements TokenStore.UpdateTokenState
func (s *InMemoryStore) UpdateTokenState(ctx context.Context, key string, state *storage.TokenState) error {
	if _, ok := s.tokens.Load(key); !ok {
		if !s.reserveKey(&s.stats.tokenKeys) {
			return fmt.Errorf("maximum number of token keys (%d) exceeded", s.maxKeys)
		}
		if _, loaded := s.tokens.LoadOrStore(key, &storage.TokenState{}); loaded {
			atomic.AddInt64(&s.stats.tokenKeys, -1)
		}
	}


	// Store a fresh copy instead of mutating the existing value in place
	newState := &storage.TokenState{
		Tokens:     state.Tokens,
		LastRefill: state.LastRefill,
	}

	s.tokens.Store(key, newState)
	
	return nil
}

// Ping implements Store.Ping (an in-memory store is always reachable)
func (s *InMemoryStore) Ping(ctx context.Context) error {
	return nil
}

// Close implements Store.Close
func (s *InMemoryStore) Close(ctx context.Context) error {
	if s.cleanupTicker != nil {
		s.cleanupTicker.Stop()
	}
	close(s.stopCleanup)
	return nil
}

// Flush implements Store.Flush (no-op for in-memory store)
func (s *InMemoryStore) Flush(ctx context.Context) error {
	// In-memory store doesn't need to flush
	return nil
}

// Load implements Store.Load (no-op for in-memory store)
func (s *InMemoryStore) Load(ctx context.Context) error {
	// In-memory store has no persistent data to load
	return nil
}

// Stats implements Store.Stats
func (s *InMemoryStore) Stats(ctx context.Context) (storage.StoreStats, error) {
	var stats storage.StoreStats
	
	stats.Counters = int(atomic.LoadInt64(&s.stats.counterKeys))
	stats.TimestampKeys = int(atomic.LoadInt64(&s.stats.timestampKeys))
	stats.TimestampEntries = int(atomic.LoadInt64(&s.stats.timestampCount))
	stats.TokenKeys = int(atomic.LoadInt64(&s.stats.tokenKeys))
	
	// Estimate memory usage
	// Each counter: ~80 bytes (key overhead + atomic int)
	stats.MemoryUsageBytes = int64(stats.Counters * 80)
	
	// Each timestamp entry: ~32 bytes (timestamp + overhead)
	stats.MemoryUsageBytes += int64(stats.TimestampEntries * 32)
	
	// Each token state: ~64 bytes
	stats.MemoryUsageBytes += int64(stats.TokenKeys * 64)
	
	// Ring buffer overhead: ~100 bytes per key
	stats.MemoryUsageBytes += int64(stats.TimestampKeys * 100)
	
	return stats, nil
}

// Clear clears all data in the store (primarily for testing)
func (s *InMemoryStore) Clear() {
	// Delete entries in place: replacing the maps would race with cleanupLoop
	clearMap := func(m *sync.Map) {
		m.Range(func(key, _ interface{}) bool {
			m.Delete(key)
			return true
		})
	}
	clearMap(&s.counters)
	clearMap(&s.timestamps)
	clearMap(&s.tokens)

	// Other goroutines update these atomically, so reset them the same way
	atomic.StoreInt64(&s.stats.counterKeys, 0)
	atomic.StoreInt64(&s.stats.timestampKeys, 0)
	atomic.StoreInt64(&s.stats.tokenKeys, 0)
	atomic.StoreInt64(&s.stats.timestampCount, 0)
}