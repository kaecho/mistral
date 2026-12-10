package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kaecho/mistral/internal/abi"
)

const (
	// DefaultAffinityEpochTTL is the in-memory lifetime of a rotated session epoch.
	DefaultAffinityEpochTTL = 30 * time.Minute

	// DefaultAffinityEpochMaxEntries bounds memory usage of rotated sessions.
	DefaultAffinityEpochMaxEntries = 1024
)

type affinityEpochEntry struct {
	epoch     int
	updatedAt time.Time
}

// AffinityEpochStore tracks per-session x-affinity epoch rotations in memory
// with a bounded capacity and sliding TTL (zero disk I/O).
type AffinityEpochStore struct {
	mu         sync.RWMutex
	ttl        time.Duration
	maxEntries int
	now        func() time.Time
	entries    map[string]affinityEpochEntry
}

// NewAffinityEpochStore constructs a bounded in-memory AffinityEpochStore with
// the default 30-minute TTL and 1024-entry cap.
func NewAffinityEpochStore() *AffinityEpochStore {
	return NewAffinityEpochStoreWith(DefaultAffinityEpochTTL, DefaultAffinityEpochMaxEntries, nil)
}

// NewAffinityEpochStoreWith constructs an AffinityEpochStore with custom TTL,
// capacity, and clock function (primarily for deterministic unit tests).
func NewAffinityEpochStoreWith(ttl time.Duration, maxEntries int, now func() time.Time) *AffinityEpochStore {
	if ttl <= 0 {
		ttl = DefaultAffinityEpochTTL
	}
	if maxEntries <= 0 {
		maxEntries = DefaultAffinityEpochMaxEntries
	}
	if now == nil {
		now = time.Now
	}
	return &AffinityEpochStore{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        now,
		entries:    make(map[string]affinityEpochEntry),
	}
}

// Epoch returns the active rotation epoch for baseKey, or 0 if absent or expired.
func (s *AffinityEpochStore) Epoch(baseKey string) int {
	if s == nil {
		return 0
	}
	baseKey = strings.TrimSpace(baseKey)
	if baseKey == "" {
		return 0
	}
	s.mu.RLock()
	entry, ok := s.entries[baseKey]
	now := s.now()
	s.mu.RUnlock()
	if !ok || now.Sub(entry.updatedAt) >= s.ttl {
		return 0
	}
	return entry.epoch
}

// Rotate increments the epoch for baseKey, refreshes its TTL, evicts expired or
// oldest entries if capacity exceeds maxEntries, and returns the new epoch (>= 1).
func (s *AffinityEpochStore) Rotate(baseKey string) int {
	if s == nil {
		return 0
	}
	baseKey = strings.TrimSpace(baseKey)
	if baseKey == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	nextEpoch := 1
	if existing, ok := s.entries[baseKey]; ok && now.Sub(existing.updatedAt) < s.ttl {
		nextEpoch = existing.epoch + 1
	}
	s.entries[baseKey] = affinityEpochEntry{
		epoch:     nextEpoch,
		updatedAt: now,
	}
	if len(s.entries) > s.maxEntries {
		s.evictLocked(now, baseKey)
	}
	return nextEpoch
}

func (s *AffinityEpochStore) evictLocked(now time.Time, protectKey string) {
	for k, e := range s.entries {
		if now.Sub(e.updatedAt) >= s.ttl {
			delete(s.entries, k)
		}
	}
	for len(s.entries) > s.maxEntries {
		var oldestKey string
		var oldestTime time.Time
		found := false
		for k, e := range s.entries {
			if k == protectKey && len(s.entries) > 1 {
				continue
			}
			if !found || e.updatedAt.Before(oldestTime) || (e.updatedAt.Equal(oldestTime) && k < oldestKey) {
				oldestKey = k
				oldestTime = e.updatedAt
				found = true
			}
		}
		if !found {
			return
		}
		delete(s.entries, oldestKey)
	}
}

// ActiveCount returns the number of non-expired rotated sessions currently tracked.
func (s *AffinityEpochStore) ActiveCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	count := 0
	for _, e := range s.entries {
		if now.Sub(e.updatedAt) < s.ttl {
			count++
		}
	}
	return count
}

// Reset clears all tracked affinity epochs from memory.
func (s *AffinityEpochStore) Reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	clear(s.entries)
	s.mu.Unlock()
}

// ApplyAffinityEpoch derives a deterministic, compact (<= 48 chars), header-safe
// affinity token distinct per (baseKey, epoch). When epoch <= 0 or baseKey is
// empty, baseKey is returned unchanged.
func ApplyAffinityEpoch(baseKey string, epoch int) string {
	if epoch <= 0 || strings.TrimSpace(baseKey) == "" {
		return baseKey
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("cli-proxy-api:mistral:affinity-epoch\x00%s\x00%d", baseKey, epoch)))
	return fmt.Sprintf("mstrl-%s-e%d", hex.EncodeToString(sum[:12]), epoch)
}

// ReplacePromptCacheKey returns a JSON payload with prompt_cache_key replaced
// by nextKey. If nextKey is empty or payload cannot be decoded, payload is
// returned unchanged.
func ReplacePromptCacheKey(payload []byte, nextKey string) []byte {
	if nextKey == "" || len(payload) == 0 {
		return payload
	}
	var doc map[string]any
	if err := abi.DecodeJSON(payload, &doc); err != nil || doc == nil {
		return payload
	}
	if existing, _ := doc[PromptCacheKeyField].(string); existing == nextKey {
		return payload
	}
	doc[PromptCacheKeyField] = nextKey
	out, err := abi.EncodeJSON(doc)
	if err != nil {
		return payload
	}
	return out
}
