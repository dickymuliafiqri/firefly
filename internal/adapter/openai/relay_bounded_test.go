package openai

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

// TestRelayBufferedReturnsPooledBackingArray proves a large body is handed back
// from the buffer's own growth array instead of a second exact-size copy.
func TestRelayBufferedReturnsPooledBackingArray(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 700000)
	got, err := RelayBuffered(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("RelayBuffered: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("body mismatch: got %d bytes, want %d", len(got), len(payload))
	}
	if cap(got) <= len(got) {
		t.Fatalf("body is an exact-size copy (cap=%d len=%d); expected pooled buffer with spare capacity", cap(got), len(got))
	}
}

// TestRelayBufferedReturnsIndependentBytes proves the returned large body stays
// valid when another caller takes a buffer from the pool and overwrites it.
func TestRelayBufferedReturnsIndependentBytes(t *testing.T) {
	payload := []byte(strings.Repeat("x", 700000))
	got, err := RelayBuffered(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("RelayBuffered: %v", err)
	}

	other := bufferPool.Get().(*bytes.Buffer)
	other.Reset()
	other.Grow(len(payload))
	_, _ = other.Write(bytes.Repeat([]byte("y"), len(payload)))

	if !bytes.Equal(got, payload) {
		t.Fatalf("returned body was mutated by pooled buffer reuse")
	}
}

// TestRelayBufferedRecyclesSmallBodies protects the small-payload fast path:
// copying a short body back into an exact-size slice lets the grown buffer go
// into the pool, so the next request does not allocate a fresh array.
func TestRelayBufferedRecyclesSmallBodies(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 30000)
	got, err := RelayBuffered(bytes.NewReader(payload), int64(len(payload)))
	if err != nil {
		t.Fatalf("RelayBuffered: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("body mismatch")
	}
	if cap(got) != len(got) {
		t.Fatalf("small body must be an exact-size copy, got cap=%d len=%d", cap(got), len(got))
	}

	b := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(b)
	if b.Cap() < len(payload) {
		t.Fatalf("small buffer was not recycled: cap=%d, want >= %d", b.Cap(), len(payload))
	}
}

// TestRelayBufferedEnforcesMaxBytes proves an oversized upstream body is
// rejected instead of being retained.
func TestRelayBufferedEnforcesMaxBytes(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 2048)
	got, err := RelayBuffered(bytes.NewReader(payload), 1024)
	if err == nil {
		t.Fatalf("expected error for body larger than maxBytes, got %d bytes", len(got))
	}
}

// TestRelayBufferedHandlesEmptyBody proves an empty body yields a non-nil empty
// slice so callers can write Content-Length 0 safely.
func TestRelayBufferedHandlesEmptyBody(t *testing.T) {
	got, err := RelayBuffered(io.LimitReader(strings.NewReader(""), 0), 1024)
	if err != nil {
		t.Fatalf("RelayBuffered: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty body returned %v, want non-nil empty slice", got)
	}
}

// TestRelayBufferedOverMaxRecyclesBuffer proves a rejected body is reset before
// it leaves the function, so the buffer never carries the oversized payload.
func TestRelayBufferedOverMaxRecyclesBuffer(t *testing.T) {
	_, err := RelayBuffered(bytes.NewReader(bytes.Repeat([]byte("a"), 2048)), 1024)
	if err == nil {
		t.Fatal("expected maxBytes error")
	}
	b := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(b)
	if b.Len() != 0 {
		t.Fatalf("rejected buffer retained %d bytes", b.Len())
	}
}
