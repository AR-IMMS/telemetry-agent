package ingress

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"
)

const (
	defaultVerifyCacheTTL         = 30 * time.Second
	defaultVerifyCacheNegativeTTL = 5 * time.Second
	defaultVerifyCacheMaxEntries  = 10000
)

// CacheOptions configures bounded in-memory caching for OTLP token introspection.
type CacheOptions struct {
	TTL         time.Duration
	NegativeTTL time.Duration
	MaxEntries  int
	Now         func() time.Time
}

type cacheEntry struct {
	principal Principal
	expiresAt time.Time
}

type inflightCall struct {
	done      chan struct{}
	principal Principal
	err       error
}

// CachedVerifier wraps a Verifier with a bounded TTL cache keyed by SHA-256 of
// the bearer token, single-flight coalescing per token hash, and instant
// eviction by agent_id or node_id. Authority errors are never cached.
type CachedVerifier struct {
	upstream    Verifier
	ttl         time.Duration
	negativeTTL time.Duration
	maxEntries  int
	now         func() time.Time

	mu         sync.RWMutex
	entries    map[[32]byte]cacheEntry
	byAgent    map[string]map[[32]byte]struct{}
	byNode     map[string]map[[32]byte]struct{}
	inflight   map[[32]byte]*inflightCall
	evictEpoch uint64
}

// NewCachedVerifier constructs a bounded TTL caching wrapper around upstream.
func NewCachedVerifier(upstream Verifier, opts CacheOptions) *CachedVerifier {
	ttl := opts.TTL
	if ttl <= 0 {
		ttl = defaultVerifyCacheTTL
	}
	negTTL := opts.NegativeTTL
	if negTTL <= 0 {
		negTTL = defaultVerifyCacheNegativeTTL
	}
	maxEntries := opts.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultVerifyCacheMaxEntries
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &CachedVerifier{
		upstream:    upstream,
		ttl:         ttl,
		negativeTTL: negTTL,
		maxEntries:  maxEntries,
		now:         now,
		entries:     make(map[[32]byte]cacheEntry),
		byAgent:     make(map[string]map[[32]byte]struct{}),
		byNode:      make(map[string]map[[32]byte]struct{}),
		inflight:    make(map[[32]byte]*inflightCall),
	}
}

// Verify resolves token from cache if fresh, otherwise coalesces one upstream
// verification call. Errors from upstream fail closed and are never cached.
func (c *CachedVerifier) Verify(ctx context.Context, token string) (Principal, error) {
	key := sha256.Sum256([]byte(token))
	now := c.now()

	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.principal, nil
	}

	c.mu.Lock()
	if entry, ok = c.entries[key]; ok && now.Before(entry.expiresAt) {
		c.mu.Unlock()
		return entry.principal, nil
	}
	if call, busy := c.inflight[key]; busy {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.principal, call.err
		case <-ctx.Done():
			return Principal{}, ctx.Err()
		}
	}
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	startEpoch := c.evictEpoch
	c.mu.Unlock()

	principal, err := c.upstream.Verify(ctx, token)
	call.principal = principal
	call.err = err
	close(call.done)

	c.mu.Lock()
	delete(c.inflight, key)
	if err == nil && c.evictEpoch == startEpoch {
		c.storeLocked(key, principal, c.now())
	}
	c.mu.Unlock()

	return principal, err
}

// Evict removes all cached entries matching agentID or nodeID immediately and
// advances the eviction epoch so in-flight upstream checks cannot re-cache
// credentials that were revoked while verification was running.
func (c *CachedVerifier) Evict(agentID, nodeID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evictEpoch++
	if agentID != "" {
		for key := range c.byAgent[agentID] {
			c.deleteKeyLocked(key)
		}
	}
	if nodeID != "" {
		for key := range c.byNode[nodeID] {
			c.deleteKeyLocked(key)
		}
	}
}

// Clear drops all cached entries immediately and advances the eviction epoch.
// Called on NATS disconnect/reconnect so OTLP verification fails closed back
// to Fleet authority instead of serving potentially stale tokens.
func (c *CachedVerifier) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evictEpoch++
	c.entries = make(map[[32]byte]cacheEntry)
	c.byAgent = make(map[string]map[[32]byte]struct{})
	c.byNode = make(map[string]map[[32]byte]struct{})
}

func (c *CachedVerifier) storeLocked(key [32]byte, principal Principal, now time.Time) {
	exp := now.Add(c.negativeTTL)
	if principal.AgentID != "" {
		exp = now.Add(c.ttl)
		if !principal.ExpiresAt.IsZero() && principal.ExpiresAt.Before(exp) {
			exp = principal.ExpiresAt
		}
	}
	if !exp.After(now) {
		c.deleteKeyLocked(key)
		return
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
		c.evictOneLocked(now)
	}
	c.deleteKeyLocked(key)
	c.entries[key] = cacheEntry{principal: principal, expiresAt: exp}
	if principal.AgentID != "" {
		addIndex(c.byAgent, principal.AgentID, key)
	}
	if principal.NodeID != "" {
		addIndex(c.byNode, principal.NodeID, key)
	}
}

func (c *CachedVerifier) evictOneLocked(now time.Time) {
	for k, e := range c.entries {
		if !now.Before(e.expiresAt) {
			c.deleteKeyLocked(k)
			return
		}
	}
	for k := range c.entries {
		c.deleteKeyLocked(k)
		return
	}
}

func (c *CachedVerifier) deleteKeyLocked(key [32]byte) {
	existing, ok := c.entries[key]
	if !ok {
		return
	}
	delete(c.entries, key)
	if existing.principal.AgentID != "" {
		removeIndex(c.byAgent, existing.principal.AgentID, key)
	}
	if existing.principal.NodeID != "" {
		removeIndex(c.byNode, existing.principal.NodeID, key)
	}
}

func addIndex(m map[string]map[[32]byte]struct{}, id string, key [32]byte) {
	set := m[id]
	if set == nil {
		set = make(map[[32]byte]struct{})
		m[id] = set
	}
	set[key] = struct{}{}
}

func removeIndex(m map[string]map[[32]byte]struct{}, id string, key [32]byte) {
	set := m[id]
	if set == nil {
		return
	}
	delete(set, key)
	if len(set) == 0 {
		delete(m, id)
	}
}
