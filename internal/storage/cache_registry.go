package storage

import (
	"slices"
	"strings"
	"sync"
)

// CacheStats captures current memory usage and hit/miss metrics for a named in-memory cache.
type CacheStats struct {
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	Entries        int    `json:"entries"`
	UsedBytes      int64  `json:"used_bytes"`
	MaxBytes       int64  `json:"max_bytes"`
	MaxObjectBytes int64  `json:"max_object_bytes,omitempty"`
	TTLSeconds     int64  `json:"ttl_seconds,omitempty"`
	Hits           uint64 `json:"hits"`
	Misses         uint64 `json:"misses"`
}

// CacheFlushResult summarizes entries and bytes reclaimed by a cache flush.
type CacheFlushResult struct {
	EntriesRemoved int   `json:"entries_removed"`
	BytesFreed     int64 `json:"bytes_freed"`
}

// ManagedCache represents a named in-memory cache managed by CacheRegistry.
type ManagedCache interface {
	Stats() CacheStats
	Flush() (entriesRemoved int, bytesFreed int64)
}

// BlobCacheInvalidator is an optional interface implemented by ManagedCaches
// that cache archived media blobs by (accountID, blobID) and support targeted eviction.
type BlobCacheInvalidator interface {
	DeleteBlob(accountID, blobID string)
}

// CacheRegistry provides thread-safe registration, inspection, and selective or full flushing
// of named in-memory caches without touching persisted SQLite or MediaVault data.
type CacheRegistry interface {
	Register(name string, cache ManagedCache)
	Unregister(name string)
	Stats() []CacheStats
	StatsByName(name string) (CacheStats, bool)
	Flush(names ...string) CacheFlushResult
	FlushAll() CacheFlushResult
	InvalidateBlob(accountID, blobID string)
}

type cacheRegistry struct {
	mu     sync.RWMutex
	caches map[string]ManagedCache
}

// NewCacheRegistry constructs a thread-safe CacheRegistry.
func NewCacheRegistry() CacheRegistry {
	return &cacheRegistry{
		caches: make(map[string]ManagedCache),
	}
}

func (r *cacheRegistry) Register(name string, cache ManagedCache) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || cache == nil {
		return
	}
	r.mu.Lock()
	r.caches[trimmed] = cache
	r.mu.Unlock()
}

func (r *cacheRegistry) Unregister(name string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return
	}
	r.mu.Lock()
	delete(r.caches, trimmed)
	r.mu.Unlock()
}

func (r *cacheRegistry) Stats() []CacheStats {
	r.mu.RLock()
	names := make([]string, 0, len(r.caches))
	for name := range r.caches {
		names = append(names, name)
	}
	slices.Sort(names)
	snapshot := make([]ManagedCache, 0, len(names))
	for _, name := range names {
		snapshot = append(snapshot, r.caches[name])
	}
	r.mu.RUnlock()

	out := make([]CacheStats, 0, len(snapshot))
	for i, c := range snapshot {
		st := c.Stats()
		if st.Name == "" {
			st.Name = names[i]
		}
		out = append(out, st)
	}
	return out
}

func (r *cacheRegistry) StatsByName(name string) (CacheStats, bool) {
	trimmed := strings.TrimSpace(name)
	r.mu.RLock()
	c, ok := r.caches[trimmed]
	r.mu.RUnlock()
	if !ok {
		return CacheStats{}, false
	}
	st := c.Stats()
	if st.Name == "" {
		st.Name = trimmed
	}
	return st, true
}

func (r *cacheRegistry) Flush(names ...string) CacheFlushResult {
	if len(names) == 0 {
		return r.FlushAll()
	}
	r.mu.RLock()
	targets := make([]ManagedCache, 0, len(names))
	seen := make(map[string]struct{}, len(names))
	for _, raw := range names {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		if c, ok := r.caches[trimmed]; ok {
			targets = append(targets, c)
		}
	}
	r.mu.RUnlock()

	var res CacheFlushResult
	for _, c := range targets {
		entries, freed := c.Flush()
		res.EntriesRemoved += entries
		res.BytesFreed += freed
	}
	return res
}

func (r *cacheRegistry) FlushAll() CacheFlushResult {
	r.mu.RLock()
	targets := make([]ManagedCache, 0, len(r.caches))
	for _, c := range r.caches {
		targets = append(targets, c)
	}
	r.mu.RUnlock()

	var res CacheFlushResult
	for _, c := range targets {
		entries, freed := c.Flush()
		res.EntriesRemoved += entries
		res.BytesFreed += freed
	}
	return res
}

func (r *cacheRegistry) InvalidateBlob(accountID, blobID string) {
	if strings.TrimSpace(blobID) == "" {
		return
	}
	r.mu.RLock()
	targets := make([]BlobCacheInvalidator, 0, len(r.caches))
	for _, c := range r.caches {
		if inv, ok := c.(BlobCacheInvalidator); ok {
			targets = append(targets, inv)
		}
	}
	r.mu.RUnlock()

	for _, inv := range targets {
		inv.DeleteBlob(accountID, blobID)
	}
}

// FuncCache adapts lightweight flush-only subsystem caches (e.g. Zalo metadata or AI provider caches)
// into ManagedCache for unified CacheRegistry management.
type FuncCache struct {
	CacheName string
	FlushFn   func() (entriesRemoved int, bytesFreed int64)
	StatsFn   func() CacheStats
}

// Stats returns current statistics for the adapted cache.
func (f *FuncCache) Stats() CacheStats {
	if f != nil && f.StatsFn != nil {
		st := f.StatsFn()
		if st.Name == "" {
			st.Name = f.CacheName
		}
		return st
	}
	name := ""
	if f != nil {
		name = f.CacheName
	}
	return CacheStats{
		Name:    name,
		Enabled: true,
	}
}

// Flush clears the adapted cache.
func (f *FuncCache) Flush() (int, int64) {
	if f == nil || f.FlushFn == nil {
		return 0, 0
	}
	return f.FlushFn()
}
