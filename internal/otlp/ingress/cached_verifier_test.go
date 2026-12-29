package ingress

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubVerifier struct {
	fn func(context.Context, string) (Principal, error)
}

func (s stubVerifier) Verify(ctx context.Context, token string) (Principal, error) {
	return s.fn(ctx, token)
}

func TestCachedVerifierCachesCoalescesAndEvicts(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var calls atomic.Int32
	gate := make(chan struct{})

	upstream := stubVerifier{fn: func(ctx context.Context, token string) (Principal, error) {
		calls.Add(1)
		<-gate
		if token == "revoked-token" {
			return Principal{}, nil
		}
		return Principal{
			AgentID:   "agent-1",
			NodeID:    "node-1",
			Scope:     "otlp.write",
			ExpiresAt: now.Add(time.Hour),
		}, nil
	}}

	cv := NewCachedVerifier(upstream, CacheOptions{
		TTL:         30 * time.Second,
		NegativeTTL: 5 * time.Second,
		MaxEntries:  2,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	})

	// Coalesce 4 concurrent requests on cache miss into 1 upstream call.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := cv.Verify(context.Background(), "valid-token-0123456789012345678901")
			if err != nil || p.AgentID != "agent-1" {
				t.Errorf("unexpected verify result: p=%+v err=%v", p, err)
			}
		}()
	}
	time.Sleep(15 * time.Millisecond)
	close(gate)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced upstream call, got %d", got)
	}

	// Subsequent hit within TTL must not call upstream.
	if p, err := cv.Verify(context.Background(), "valid-token-0123456789012345678901"); err != nil || p.AgentID != "agent-1" {
		t.Fatalf("cache hit failed: p=%+v err=%v", p, err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cache hit without upstream call, got %d", got)
	}

	// Instant eviction by agent_id forces upstream refresh on next request.
	cv.Evict("agent-1", "")
	if _, err := cv.Verify(context.Background(), "valid-token-0123456789012345678901"); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected upstream call after Evict, got %d", got)
	}

	// Instant eviction by node_id also works.
	cv.Evict("", "node-1")
	if _, err := cv.Verify(context.Background(), "valid-token-0123456789012345678901"); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected upstream call after node Evict, got %d", got)
	}

	// TTL expiry refreshes from upstream.
	mu.Lock()
	now = now.Add(31 * time.Second)
	mu.Unlock()
	if _, err := cv.Verify(context.Background(), "valid-token-0123456789012345678901"); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("expected upstream call after TTL expiry, got %d", got)
	}
}

func TestCachedVerifierDoesNotCacheUpstreamErrors(t *testing.T) {
	fail := true
	var calls atomic.Int32
	cv := NewCachedVerifier(stubVerifier{fn: func(context.Context, string) (Principal, error) {
		calls.Add(1)
		if fail {
			return Principal{}, errors.New("fleet down")
		}
		return Principal{AgentID: "agent-2", NodeID: "node-2", Scope: "otlp.write"}, nil
	}}, CacheOptions{TTL: 30 * time.Second})

	if _, err := cv.Verify(context.Background(), "token-0123456789012345678901234567"); err == nil {
		t.Fatal("expected error when upstream fails")
	}
	fail = false
	p, err := cv.Verify(context.Background(), "token-0123456789012345678901234567")
	if err != nil || p.AgentID != "agent-2" {
		t.Fatalf("expected recovery after upstream error, got p=%+v err=%v", p, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls (error not cached), got %d", calls.Load())
	}
}

func TestParseRevocationIDsSupportsFlatAndEnvelopePayloads(t *testing.T) {
	a, n, err := ParseRevocationIDs([]byte(`{"agent_id":"a1","node_id":"n1"}`))
	if err != nil || a != "a1" || n != "n1" {
		t.Fatalf("flat parse failed: a=%q n=%q err=%v", a, n, err)
	}
	a, n, err = ParseRevocationIDs([]byte(`{"event_type":"agent-management.fleet.agent.revoked","payload":{"agent_id":null,"node_id":"n2"}}`))
	if err != nil || a != "" || n != "n2" {
		t.Fatalf("envelope parse failed: a=%q n=%q err=%v", a, n, err)
	}
	a, n, err = ParseRevocationIDs([]byte(`{"agent_id":"agent-rotated","reason":"otlp_credential_rotated"}`))
	if err != nil || a != "agent-rotated" || n != "" {
		t.Fatalf("rotation payload parse failed: a=%q n=%q err=%v", a, n, err)
	}
	if _, _, err := ParseRevocationIDs([]byte(`{"reason":"test"}`)); err == nil {
		t.Fatal("expected error when both agent_id and node_id missing")
	}
}

func TestCachedVerifierClearFlushesAllEntries(t *testing.T) {
	var calls atomic.Int32
	cv := NewCachedVerifier(stubVerifier{fn: func(context.Context, string) (Principal, error) {
		calls.Add(1)
		return Principal{AgentID: "agent-clear", NodeID: "node-clear", Scope: "otlp.write"}, nil
	}}, CacheOptions{TTL: 30 * time.Second})

	if _, err := cv.Verify(context.Background(), "token-clear-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := cv.Verify(context.Background(), "token-clear-2"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls, got %d", calls.Load())
	}
	cv.Clear()
	if _, err := cv.Verify(context.Background(), "token-clear-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := cv.Verify(context.Background(), "token-clear-2"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 4 {
		t.Fatalf("expected 4 calls after Clear(), got %d", calls.Load())
	}
}

func TestCachedVerifierEvictDuringInflightDoesNotReCache(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	cv := NewCachedVerifier(stubVerifier{fn: func(context.Context, string) (Principal, error) {
		n := calls.Add(1)
		if n == 1 {
			close(started)
			<-release
		}
		return Principal{AgentID: "agent-race", NodeID: "node-race", Scope: "otlp.write"}, nil
	}}, CacheOptions{TTL: 30 * time.Second})

	done := make(chan error, 1)
	go func() {
		_, err := cv.Verify(context.Background(), "token-race")
		done <- err
	}()

	<-started
	cv.Evict("agent-race", "")
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first verify failed: %v", err)
	}

	// Because Evict ran while the first Verify was in flight, its result must NOT have been cached.
	if _, err := cv.Verify(context.Background(), "token-race"); err != nil {
		t.Fatalf("second verify failed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected stale in-flight result not to be cached (want 2 upstream calls), got %d", calls.Load())
	}
}
