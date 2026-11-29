package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRequestBodyCeilingIsBounded proves the gateway-wide request body limit
// stays at a size appropriate for chat payloads, not 32 MiB per request.
func TestRequestBodyCeilingIsBounded(t *testing.T) {
	if maxRequestBodyBytes > 8<<20 {
		t.Fatalf("maxRequestBodyBytes = %d, want <= 8 MiB", maxRequestBodyBytes)
	}
}

// TestRecycledBufferCeilingMatchesRequestCeiling proves buffers large enough
// for a real chat payload are recycled instead of being discarded to GC.
func TestRecycledBufferCeilingMatchesRequestCeiling(t *testing.T) {
	if maxRecycleBufferSize < 1<<20 {
		t.Fatalf("maxRecycleBufferSize = %d, want >= 1 MiB", maxRecycleBufferSize)
	}
}

// TestRequestBufferPoolReusesLargeBuffer proves a ~1 MiB request buffer is
// returned to the pool for reuse instead of being dropped after one request.
func TestRequestBufferPoolReusesLargeBuffer(t *testing.T) {
	buf := requestBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	buf.Grow(1 << 20)
	requestBufferPool.Put(buf)

	again := requestBufferPool.Get().(*bytes.Buffer)
	if again.Cap() < 1<<20 {
		t.Fatalf("large buffer not reused: cap = %d, want >= 1 MiB", again.Cap())
	}
}

// TestChatCompletionsBodyOverCeilingIs413 exercises the real handler path: a
// body above the configured ceiling must be refused before any routing work.
func TestChatCompletionsBodyOverCeilingIs413(t *testing.T) {
	deps, _ := testDeps()
	s := newTestServer(t, deps)

	body := `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"` +
		strings.Repeat("a", int(maxRequestBodyBytes)+1) + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testKey)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body=%s", rec.Code, rec.Body.String())
	}
}

// TestChatCompletionsLargeButLegalBodyIsAccepted guards against setting the
// ceiling so low that realistic long-context chats start failing.
func TestChatCompletionsLargeButLegalBodyIsAccepted(t *testing.T) {
	fa := &fakeAdapter{body: `{"id":"x","object":"chat.completion"}`}
	deps, _ := testDepsWithAdapter(fa)
	s := newTestServer(t, deps)

	body := `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"` +
		strings.Repeat("a", 1<<20) + `"}],"stream":true}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testKey)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
}
