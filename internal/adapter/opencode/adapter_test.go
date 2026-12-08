package opencode

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dickymuliafiqri/firefly/internal/domain"
	"github.com/dickymuliafiqri/firefly/internal/ports"
	"github.com/dickymuliafiqri/firefly/internal/transport/httpx"
	"github.com/dickymuliafiqri/firefly/internal/transport/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type mockClientPool struct {
	client *http.Client
}

func (m *mockClientPool) Client(u *domain.Upstream) *http.Client {
	return m.client
}

type mockBreaker struct {
	allowed bool
	report  bool
}

func (m *mockBreaker) Allow(name string) error {
	if !m.allowed {
		return http.ErrHandlerTimeout
	}
	return nil
}

func (m *mockBreaker) Report(name string, ok bool) {
	m.report = ok
}

func TestResolveSessionID(t *testing.T) {
	t.Run("preserves valid canonical native header", func(t *testing.T) {
		canonical := "ses_" + fmt.Sprintf("%012x", 0xFFFFFFFFFFFF-12) + "RyWGSMj14y2e90"
		assert.True(t, IsValidSessionID(canonical))
		h := make(http.Header)
		h.Set(HeaderSession, canonical)
		id := ResolveSessionID(h, "tenant1", "req1")
		assert.Equal(t, canonical, id)
	})

	t.Run("normalizes non-canonical header to valid format", func(t *testing.T) {
		h := make(http.Header)
		h.Set(HeaderSession, "custom-legacy-session-id")
		id1 := ResolveSessionID(h, "tenant1", "req1")
		id2 := ResolveSessionID(h, "tenant1", "req2")
		assert.True(t, IsValidSessionID(id1))
		assert.Equal(t, id1, id2, "same custom session should map to same canonical session")
	})

	t.Run("generates deterministic canonical hash when missing", func(t *testing.T) {
		id1 := ResolveSessionID(nil, "tenant1", "req1")
		id2 := ResolveSessionID(nil, "tenant1", "req1")
		assert.True(t, IsValidSessionID(id1))
		assert.Equal(t, id1, id2)

		// Different tenant produces different session
		id3 := ResolveSessionID(nil, "tenant2", "req1")
		assert.True(t, IsValidSessionID(id3))
		assert.NotEqual(t, id1, id3)
	})

	t.Run("generates valid descending IDs", func(t *testing.T) {
		ses := GenerateSessionID()
		assert.True(t, IsValidSessionID(ses))
		req := GenerateRequestID()
		assert.True(t, strings.HasPrefix(req, "msg_"))
		assert.Equal(t, 30, len(req))
	})
}

func TestSanitizeTools(t *testing.T) {
	body := []byte(`{
		"tools": [
			{
				"type": "function",
				"function": {
					"name": "run_command",
					"parameters": {
						"type": "object"
					}
				}
			}
		]
	}`)

	out, modified := SanitizeTools(body)
	assert.True(t, modified)
	assert.True(t, gjson.GetBytes(out, "tools.0.function.parameters.properties").Exists())
}

func TestNormalizeReasoning(t *testing.T) {
	t.Run("converts reasoning_effort string", func(t *testing.T) {
		body := []byte(`{"model": "qwen", "reasoning_effort": "high"}`)
		out, modified := NormalizeReasoning(body)
		assert.True(t, modified)
		assert.False(t, gjson.GetBytes(out, "reasoning_effort").Exists())
		assert.Equal(t, "high", gjson.GetBytes(out, "reasoning.effort").String())
		assert.Equal(t, "auto", gjson.GetBytes(out, "reasoning.summary").String())
	})

	t.Run("bare string is read as effort", func(t *testing.T) {
		// OpenRouter-style shorthand: `reasoning: "high"` is not an object, and
		// relaying it verbatim is what earned the upstream 400.
		out, modified := NormalizeReasoning([]byte(`{"model": "m", "reasoning": "ultra"}`))
		assert.True(t, modified)
		assert.Equal(t, "max", gjson.GetBytes(out, "reasoning.effort").String())
		assert.Equal(t, "auto", gjson.GetBytes(out, "reasoning.summary").String())
	})

	t.Run("preserves every member OpenCode accepts", func(t *testing.T) {
		body := []byte(`{"model": "m", "reasoning": {"effort": "HIGH", "max_tokens": 2048, "exclude": true, "enabled": false, "summary": "concise"}}`)
		out, modified := NormalizeReasoning(body)
		require.True(t, modified)
		assert.Equal(t, "high", gjson.GetBytes(out, "reasoning.effort").String())
		assert.Equal(t, int64(2048), gjson.GetBytes(out, "reasoning.max_tokens").Int())
		assert.True(t, gjson.GetBytes(out, "reasoning.exclude").Bool())
		assert.True(t, gjson.GetBytes(out, "reasoning.enabled").Exists())
		assert.False(t, gjson.GetBytes(out, "reasoning.enabled").Bool())
		assert.Equal(t, "concise", gjson.GetBytes(out, "reasoning.summary").String())
	})

	t.Run("reasoning_effort outranks the object member", func(t *testing.T) {
		out, _ := NormalizeReasoning([]byte(`{"model": "m", "reasoning": {"effort": "high"}, "reasoning_effort": "low"}`))
		assert.Equal(t, "low", gjson.GetBytes(out, "reasoning.effort").String())
		assert.False(t, gjson.GetBytes(out, "reasoning_effort").Exists())
	})

	t.Run("leaves a request without reasoning alone", func(t *testing.T) {
		body := []byte(`{"model": "m", "messages": []}`)
		out, modified := NormalizeReasoning(body)
		assert.False(t, modified)
		assert.Equal(t, string(body), string(out))
	})

	// Every shape below used to reach OpenCode unchanged and come back as
	// `400 [invalid_reasoning] reasoning must be an object with optional effort
	// (string), max_tokens (positive integer), exclude and enabled (booleans)`.
	// Whatever a client sends, what leaves NormalizeReasoning is either that
	// exact object or no reasoning field at all.
	t.Run("unusable shapes never reach the upstream", func(t *testing.T) {
		cases := []struct {
			name string
			body string
		}{
			{"bare string", `{"model": "m", "reasoning": "high"}`},
			{"boolean", `{"model": "m", "reasoning": true}`},
			{"number", `{"model": "m", "reasoning": 42}`},
			{"null", `{"model": "m", "reasoning": null}`},
			{"array", `{"model": "m", "reasoning": []}`},
			{"empty object", `{"model": "m", "reasoning": {}}`},
			{"non-string effort", `{"model": "m", "reasoning": {"effort": 5}}`},
			{"zero max_tokens", `{"model": "m", "reasoning": {"max_tokens": 0}}`},
			{"negative max_tokens", `{"model": "m", "reasoning": {"max_tokens": -1}}`},
			{"fractional max_tokens", `{"model": "m", "reasoning": {"max_tokens": 1.5}}`},
			{"string exclude", `{"model": "m", "reasoning": {"exclude": "no"}}`},
			{"string enabled", `{"model": "m", "reasoning": {"enabled": "yes"}}`},
			{"non-string summary", `{"model": "m", "reasoning": {"summary": true}}`},
			{"non-string reasoning_effort", `{"model": "m", "reasoning_effort": 5}`},
			{"object reasoning_effort", `{"model": "m", "reasoning_effort": {"effort": "high"}}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out, _ := NormalizeReasoning([]byte(tc.body))
				assert.False(t, gjson.GetBytes(out, "reasoning_effort").Exists())

				r := gjson.GetBytes(out, "reasoning")
				if !r.Exists() {
					return // dropped outright, which is also accepted
				}
				require.True(t, r.IsObject(), "reasoning must be an object, got %s", r.Raw)

				if e := r.Get("effort"); e.Exists() {
					assert.Equal(t, gjson.String, e.Type)
					assert.NotEmpty(t, e.String())
				}
				if m := r.Get("max_tokens"); m.Exists() {
					assert.Equal(t, gjson.Number, m.Type)
					assert.Greater(t, m.Int(), int64(0))
					assert.Equal(t, float64(m.Int()), m.Num, "max_tokens must be a whole number")
				}
				for _, key := range []string{"exclude", "enabled"} {
					if b := r.Get(key); b.Exists() {
						assert.True(t, b.Type == gjson.True || b.Type == gjson.False, "%s must be a boolean", key)
					}
				}
				if s := r.Get("summary"); s.Exists() {
					assert.Equal(t, gjson.String, s.Type)
				}
			})
		}
	})
}

func TestTransformChatToResponses_SanitizesReasoning(t *testing.T) {
	const model = "muse-spark-1.2-contributor"
	req := func(reasoning string) []byte {
		return []byte(`{"model": "` + model + `", "messages": [{"role": "user", "content": "hi"}]` + reasoning + `}`)
	}

	// The same malformed input that 400s on /chat/completions used to be copied
	// into the Responses payload as a non-object.
	bodies := [][]byte{
		req(`, "reasoning": "high"`),
		req(`, "reasoning": true`),
		req(`, "reasoning": {"enabled": "yes"}`),
		req(`, "reasoning": {"max_tokens": -1}`),
		req(`, "reasoning_effort": "ultra"`),
		req(``),
	}
	for _, body := range bodies {
		out, err := TransformChatToResponses(body, model, false)
		require.NoError(t, err)
		if r := gjson.GetBytes(out, "reasoning"); r.Exists() {
			require.True(t, r.IsObject(), "reasoning must be an object for %s, got %s", body, r.Raw)
			assert.False(t, gjson.GetBytes(out, "reasoning_effort").Exists())
		}
	}

	// The shorthand arrives as an effort, and the Responses endpoint names the
	// top level differently from Chat Completions.
	out, err := TransformChatToResponses(req(`, "reasoning": "high"`), model, false)
	require.NoError(t, err)
	assert.Equal(t, "high", gjson.GetBytes(out, "reasoning.effort").String())
	assert.Equal(t, "auto", gjson.GetBytes(out, "reasoning.summary").String())

	out, err = TransformChatToResponses(req(`, "reasoning_effort": "ultra"`), model, false)
	require.NoError(t, err)
	assert.Equal(t, "xhigh", gjson.GetBytes(out, "reasoning.effort").String())

	// The Responses schema accepts only "auto" as a summary value.
	out, err = TransformChatToResponses(req(`, "reasoning": {"summary": "concise"}`), model, false)
	require.NoError(t, err)
	assert.Equal(t, "auto", gjson.GetBytes(out, "reasoning.summary").String())
}

func TestAdapter_ForwardSanitizesReasoning(t *testing.T) {
	var receivedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}

	// The 400 that started this: a client sent the field as a bare string.
	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model": "mimo-v2.6-flash", "messages": [{"role": "user", "content": "hi"}], "reasoning": "high"}`),
	}
	err := adapter.Forward(context.Background(), target, req, httptest.NewRecorder())
	require.NoError(t, err)
	require.Equal(t, gjson.JSON, gjson.GetBytes(receivedBody, "reasoning").Type)
	assert.Equal(t, "high", gjson.GetBytes(receivedBody, "reasoning.effort").String())

	// A value the upstream cannot express is dropped rather than relayed.
	req.BodyBytes = []byte(`{"model": "mimo-v2.6-flash", "messages": [{"role": "user", "content": "hi"}], "reasoning": true}`)
	err = adapter.Forward(context.Background(), target, req, httptest.NewRecorder())
	require.NoError(t, err)
	assert.False(t, gjson.GetBytes(receivedBody, "reasoning").Exists())
}

// A tool result sent as content parts or an object reaches the upstream as a
// string on the chat route too: an upstream that translates the conversation
// into the Responses API otherwise turns it into a non-string
// `function_call_output.output` and refuses the request.
func TestAdapter_ForwardFlattensToolContent(t *testing.T) {
	var receivedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}
	req := ports.ForwardRequest{
		Method: http.MethodPost,
		Path:   "/chat/completions",
		BodyBytes: []byte(`{"model": "mimo-v2.6-flash", "messages": [
			{"role": "assistant", "tool_calls": [{"id": "call_1", "type": "function", "function": {"name": "bash", "arguments": "{}"}}]},
			{"role": "tool", "tool_call_id": "call_1", "content": [{"type": "text", "text": "out"}]},
			{"role": "tool", "tool_call_id": "call_2", "content": {"type": "text", "text": "obj"}}
		], "input": [
			{"type": "function_call_output", "call_id": "call_9", "output": {"type": "text", "text": "x"}}
		]}`),
	}

	require.NoError(t, adapter.Forward(context.Background(), target, req, httptest.NewRecorder()))
	var toolContents []gjson.Result
	for _, msg := range gjson.GetBytes(receivedBody, "messages").Array() {
		if msg.Get("role").String() == "tool" {
			toolContents = append(toolContents, msg.Get("content"))
		}
	}
	require.Len(t, toolContents, 2)
	require.Equal(t, gjson.String, toolContents[0].Type)
	assert.Equal(t, "out", toolContents[0].String())
	require.Equal(t, gjson.String, toolContents[1].Type)
	assert.Equal(t, "obj", toolContents[1].String())

	// A Responses-shaped `input` array forwarded on the chat route is
	// normalized too.
	require.Equal(t, gjson.String, gjson.GetBytes(receivedBody, "input.0.output").Type)
	assert.JSONEq(t, `{"type":"text","text":"x"}`, gjson.GetBytes(receivedBody, "input.0.output").String())
}

func TestStripReasoning(t *testing.T) {
	out, changed := StripReasoning([]byte(`{"model":"m","reasoning_effort":"high","reasoning":{"effort":"low"},"stream":true}`))
	require.True(t, changed)
	assert.False(t, gjson.GetBytes(out, "reasoning").Exists())
	assert.False(t, gjson.GetBytes(out, "reasoning_effort").Exists())
	assert.True(t, gjson.GetBytes(out, "stream").Bool(), "unrelated fields must survive")

	_, changed = StripReasoning([]byte(`{"model":"m","stream":true}`))
	assert.False(t, changed, "a request with no reasoning is left alone")
}

func TestIsInvalidReasoningError(t *testing.T) {
	// The exact body the free tier answers with.
	assert.True(t, IsInvalidReasoningError([]byte(`{"param":"reasoning","type":"invalid_request_error","message":"Upstream request failed: [invalid_reasoning] reasoning must be an object with optional effort (string), max_tokens (positive integer), exclude and enabled (booleans)."}`)))
	// A model that declares no reasoning member answers with the decoder's
	// unknown-field error instead of the validator's message.
	assert.True(t, IsInvalidReasoningError([]byte(`{"param":"reasoning","type":"invalid_request_error","message":"Upstream request failed: [unknown_parameter] invalid request body: json: unknown field \"reasoning\""}`)))
	// The Responses endpoint reports the field as unrepresentable rather than
	// invalid: it has no equivalent option on that destination.
	assert.True(t, IsInvalidReasoningError([]byte(`{"type":"invalid_request_error","message":"reasoning: cannot be represented by openai-responses; use scoped provider_options when the destination has an equivalent option"}`)))
	// An unknown parameter on any other field is the client's own mistake and
	// must keep its error.
	assert.False(t, IsInvalidReasoningError([]byte(`{"param":"temperature","type":"invalid_request_error","message":"Upstream request failed: [unknown_parameter] invalid request body: json: unknown field \"temperature\""}`)))
	// The same unrepresentable wording about another field is not a reasoning
	// refusal either.
	assert.False(t, IsInvalidReasoningError([]byte(`{"type":"invalid_request_error","message":"temperature: cannot be represented by openai-responses"}`)))
	assert.False(t, IsInvalidReasoningError([]byte(`{"error":{"message":"rate limit exceeded"}}`)))
	assert.False(t, IsInvalidReasoningError(nil))
}

// TestAdapter_RetriesWithoutReasoningOnRefusal covers the two ways an upstream
// refuses the reasoning directive. The free tier validates it against a schema
// its own backend does not always honour — the same request is accepted on one
// attempt and refused with `[invalid_reasoning]` on the next — while a model
// whose schema has no reasoning member at all (`glm-*`) rejects it outright with
// `[unknown_parameter] ... json: unknown field "reasoning"`. The client asked
// for a thinking level it cannot act on, so the gateway answers it anyway.
func TestAdapter_RetriesWithoutReasoningOnRefusal(t *testing.T) {
	refusals := []struct {
		name string
		body string
	}{
		{
			"invalid_reasoning",
			`{"param":"reasoning","type":"invalid_request_error","message":"Upstream request failed: [invalid_reasoning] reasoning must be an object with optional effort (string), max_tokens (positive integer), exclude and enabled (booleans)."}`,
		},
		{
			"unknown_parameter",
			`{"param":"reasoning","type":"invalid_request_error","message":"Upstream request failed: [unknown_parameter] invalid request body: json: unknown field \"reasoning\""}`,
		},
	}

	for _, refusal := range refusals {
		t.Run(refusal.name, func(t *testing.T) {
			var mu sync.Mutex
			var bodies [][]byte
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				bodies = append(bodies, body)
				mu.Unlock()
				if gjson.GetBytes(body, "reasoning").Exists() || gjson.GetBytes(body, "reasoning_effort").Exists() {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(refusal.body))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
			}))
			defer server.Close()

			adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
			target := &domain.Target{
				Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
				UpstreamModel: "glm-5.3-flash-free",
			}
			req := ports.ForwardRequest{
				Method:    http.MethodPost,
				Path:      "/chat/completions",
				BodyBytes: []byte(`{"model":"glm-5.3-flash-free","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high"}`),
			}

			rec := httptest.NewRecorder()
			require.NoError(t, adapter.Forward(context.Background(), target, req, rec))
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), "ok")

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, bodies, 2, "the refused request is retried exactly once")
			assert.True(t, gjson.GetBytes(bodies[0], "reasoning").Exists(), "the first attempt carried the sanitized reasoning")
			assert.False(t, gjson.GetBytes(bodies[1], "reasoning").Exists())
			assert.False(t, gjson.GetBytes(bodies[1], "reasoning_effort").Exists())
		})
	}
}

// The Responses endpoint refuses the reasoning directive with a third dialect:
// the field cannot be represented on that destination at all. The retry must
// fire there too, dropping the reasoning member of the Responses payload.
func TestAdapter_RetriesWithoutReasoningOnResponsesRefusal(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if gjson.GetBytes(body, "reasoning").Exists() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"invalid_request_error","message":"reasoning: cannot be represented by openai-responses; use scoped provider_options when the destination has an equivalent option"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n"))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "muse-spark-1.2-contributor",
	}
	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model":"muse-spark-1.2-contributor","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high"}`),
	}

	rec := httptest.NewRecorder()
	require.NoError(t, adapter.Forward(context.Background(), target, req, rec))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "ok")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, bodies, 2, "the refused request is retried exactly once")
	assert.True(t, gjson.GetBytes(bodies[0], "reasoning").Exists(), "the first attempt carried the sanitized reasoning")
	assert.False(t, gjson.GetBytes(bodies[1], "reasoning").Exists())
}

// A 400 that is not the reasoning refusal is the client's own mistake and must
// reach it unchanged, with no second attempt billed to the upstream.
// The Responses translation behind some OpenCode models refuses the request as
// soon as the assistant history carries tool_calls, because it builds a
// function_call_output whose output is not a string or content array. The retry
// flattens the call/result history into text so the conversation can continue.
func TestAdapter_RetriesWithFlattenedToolHistory(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if gjson.GetBytes(body, "messages.#(tool_calls)").Exists() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Upstream request failed: [validation_error] Validation failed: input/2/output: must be string; input/2/output: must be array; input/2/output: must match a schema in anyOf","type":"server_error","param":null,"code":"upstream_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}
	req := ports.ForwardRequest{
		Method: http.MethodPost,
		Path:   "/chat/completions",
		BodyBytes: []byte(`{"model":"mimo-v2.6-flash","messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"bash","arguments":"{\"command\":\"echo hi\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"hi"}
		]}`),
	}

	rec := httptest.NewRecorder()
	require.NoError(t, adapter.Forward(context.Background(), target, req, rec))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "ok")

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, bodies, 2, "the refused request is retried exactly once")

	firstCall := gjson.Result{}
	for _, msg := range gjson.GetBytes(bodies[0], "messages").Array() {
		if msg.Get("tool_calls").Exists() {
			firstCall = msg
		}
	}
	require.True(t, firstCall.Exists(), "the first attempt carried the tool call")

	var flattened, result gjson.Result
	for _, msg := range gjson.GetBytes(bodies[1], "messages").Array() {
		if msg.Get("tool_calls").Exists() {
			t.Fatalf("the retry must not carry tool_calls: %s", msg.Raw)
		}
		if strings.Contains(msg.Get("content").String(), "[tool call bash]") {
			flattened = msg
		}
		if strings.Contains(msg.Get("content").String(), "Tool result (bash)") {
			result = msg
		}
	}
	require.True(t, flattened.Exists())
	assert.Equal(t, "assistant", flattened.Get("role").String())
	require.True(t, result.Exists())
	assert.Equal(t, "user", result.Get("role").String())
}

func TestFlattenToolHistory(t *testing.T) {
	body := []byte(`{"model":"m","messages":[
		{"role":"system","content":"sys"},
		{"role":"user","content":"run it"},
		{"role":"assistant","content":"calling","tool_calls":[
			{"id":"call_1","type":"function","function":{"name":"bash","arguments":"{\"command\":\"ls\"}"}},
			{"id":"call_2","type":"function","function":{"name":"read","arguments":"{}"}}
		]},
		{"role":"tool","tool_call_id":"call_1","content":[{"type":"text","text":"file.txt"}]},
		{"role":"tool","tool_call_id":"call_2","content":"data"}
	]}`)

	out, changed := FlattenToolHistory(body)
	require.True(t, changed)
	assert.False(t, gjson.GetBytes(out, "messages.2.tool_calls").Exists())
	assert.Equal(t, "calling\n[tool call bash] {\"command\":\"ls\"}\n[tool call read] {}", gjson.GetBytes(out, "messages.2.content").String())
	assert.Equal(t, "user", gjson.GetBytes(out, "messages.3.role").String())
	assert.Equal(t, "Tool result (bash): file.txt", gjson.GetBytes(out, "messages.3.content").String())
	assert.False(t, gjson.GetBytes(out, "messages.3.tool_call_id").Exists())
	assert.Equal(t, "Tool result (read): data", gjson.GetBytes(out, "messages.4.content").String())
	assert.Equal(t, "sys", gjson.GetBytes(out, "messages.0.content").String())

	_, changed = FlattenToolHistory([]byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	assert.False(t, changed)
}

func TestIsResponsesToolOutputError(t *testing.T) {
	assert.True(t, IsResponsesToolOutputError([]byte(`{"error":{"message":"Upstream request failed: [validation_error] Validation failed: input/2/output: must be string; input/2/output: must be array; input/2/output: must match a schema in anyOf","type":"server_error"}}`)))
	assert.False(t, IsResponsesToolOutputError([]byte(`{"error":{"message":"[validation_error] Validation failed: input/2/name: must be string"}}`)))
	assert.False(t, IsResponsesToolOutputError([]byte(`{"error":{"message":"rate limit exceeded"}}`)))
}

func TestParseTextToolCalls(t *testing.T) {
	allowed := map[string]bool{"terminal": true, "bash": true}

	t.Run("single line hermes style call", func(t *testing.T) {
		prose, calls, ok := ParseTextToolCalls(`[tool call terminal] {"command":"ls -la"}`, allowed)
		require.True(t, ok)
		assert.Equal(t, "", prose)
		require.Len(t, calls, 1)
		assert.Equal(t, "terminal", calls[0].Name)
		assert.Equal(t, `{"command":"ls -la"}`, calls[0].Arguments)
	})

	t.Run("prose around the call is preserved", func(t *testing.T) {
		prose, calls, ok := ParseTextToolCalls("Checking now.\n[tool call bash] {\"command\":\"pwd\"}\n", allowed)
		require.True(t, ok)
		assert.Equal(t, "Checking now.", prose)
		require.Len(t, calls, 1)
	})

	t.Run("multi-line arguments", func(t *testing.T) {
		content := "[tool call bash] {\n  \"command\": \"echo hi\"\n}"
		_, calls, ok := ParseTextToolCalls(content, allowed)
		require.True(t, ok)
		require.Len(t, calls, 1)
		assert.True(t, gjson.Valid(calls[0].Arguments))
		assert.Equal(t, "echo hi", gjson.Get(calls[0].Arguments, "command").String())
	})

	t.Run("two calls", func(t *testing.T) {
		content := "[tool call bash] {\"command\":\"ls\"}\n[tool call terminal] {\"command\":\"pwd\"}"
		_, calls, ok := ParseTextToolCalls(content, allowed)
		require.True(t, ok)
		require.Len(t, calls, 2)
		assert.Equal(t, "bash", calls[0].Name)
		assert.Equal(t, "terminal", calls[1].Name)
	})

	t.Run("unknown tool is not converted", func(t *testing.T) {
		_, _, ok := ParseTextToolCalls(`[tool call rm_all] {}`, allowed)
		assert.False(t, ok)
	})

	t.Run("truncated arguments are not converted", func(t *testing.T) {
		_, _, ok := ParseTextToolCalls(`[tool call bash] {"command":"ls"`, allowed)
		assert.False(t, ok)
	})

	t.Run("a mention mid-sentence is not a call", func(t *testing.T) {
		_, _, ok := ParseTextToolCalls(`Use [tool call bash] {"command":"ls"} to list files.`, allowed)
		assert.False(t, ok)
	})

	t.Run("ordinary prose is not converted", func(t *testing.T) {
		_, _, ok := ParseTextToolCalls("All done, here is the summary.", allowed)
		assert.False(t, ok)
	})
}

// After a flattened-history retry the backend may answer with the flattened
// format itself (`[tool call bash] {...}` as plain content) instead of a
// native tool call. Streaming clients must receive that as a real tool call,
// or the agent loop ends on the text and never executes anything.
func TestAdapter_ConvertsTextualToolCallAfterFlattenedRetryStreaming(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if gjson.GetBytes(body, "messages.#(tool_calls)").Exists() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Upstream request failed: [validation_error] Validation failed: input/2/output: must be string; input/2/output: must be array; input/2/output: must match a schema in anyOf","type":"server_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mimo-v2.6-flash\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"[tool call bash] {\\\"comm\"},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mimo-v2.6-flash\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"and\\\":\\\"echo hi\\\"}\"},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mimo-v2.6-flash\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}
	req := ports.ForwardRequest{
		Method: http.MethodPost,
		Path:   "/chat/completions",
		Stream: true,
		BodyBytes: []byte(`{"model":"mimo-v2.6-flash","stream":true,"tools":[{"type":"function","function":{"name":"bash","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}}],"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"bash","arguments":"{\"command\":\"echo hi\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"hi"}
		]}`),
	}

	rec := httptest.NewRecorder()
	require.NoError(t, adapter.Forward(context.Background(), target, req, rec))
	assert.Equal(t, http.StatusOK, rec.Code)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, bodies, 2, "the refused request is retried exactly once")

	var (
		callName, callArgs, callID, finish string
		contentText                        string
	)
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" || !gjson.Valid(data) {
			continue
		}
		chunk := gjson.Parse(data)
		delta := chunk.Get("choices.0.delta")
		contentText += delta.Get("content").String()
		if tcs := delta.Get("tool_calls"); tcs.Exists() {
			callID = tcs.Array()[0].Get("id").String()
			callName = tcs.Array()[0].Get("function.name").String()
			callArgs += tcs.Array()[0].Get("function.arguments").String()
		}
		if fr := chunk.Get("choices.0.finish_reason").String(); fr != "" {
			finish = fr
		}
	}
	assert.NotContains(t, contentText, "[tool call", "the textual call must not reach the client as content")
	assert.Equal(t, "bash", callName)
	assert.Equal(t, `{"command":"echo hi"}`, callArgs)
	assert.NotEmpty(t, callID, "the converted call needs an id the client can answer to")
	assert.Equal(t, "tool_calls", finish)
}

// A backend that writes its tool calls as text on the chat route does so on
// the first turn too (no history to flatten). The non-streaming reply is
// already buffered, so it is converted as well.
func TestAdapter_ConvertsTextualToolCallNonStreaming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","created":1,"model":"mimo-v2.6-flash","choices":[{"index":0,"message":{"role":"assistant","content":"[tool call terminal] {\"command\":\"ls\"}"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}
	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model":"mimo-v2.6-flash","tools":[{"type":"function","function":{"name":"terminal","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}}],"messages":[{"role":"user","content":"list files"}]}`),
	}

	rec := httptest.NewRecorder()
	require.NoError(t, adapter.Forward(context.Background(), target, req, rec))
	assert.Equal(t, http.StatusOK, rec.Code)

	resp := gjson.Parse(rec.Body.String())
	assert.Equal(t, "", resp.Get("choices.0.message.content").String())
	assert.Equal(t, "terminal", resp.Get("choices.0.message.tool_calls.0.function.name").String())
	assert.Equal(t, "ls", gjson.Get(resp.Get("choices.0.message.tool_calls.0.function.arguments").String(), "command").String())
	assert.Equal(t, "tool_calls", resp.Get("choices.0.finish_reason").String())
}

// Native tool calls in an aggregated free-tier stream must survive: the
// aggregator previously collected only content, turning a tool invocation
// into an empty answer.
func TestAdapter_AggregateChatSSEPreservesNativeToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mimo-v2.6-flash\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_9\",\"type\":\"function\",\"function\":{\"name\":\"bash\",\"arguments\":\"{\\\"comm\"}}]},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mimo-v2.6-flash\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"and\\\":\\\"pwd\\\"}\"}}]},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"mimo-v2.6-flash\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}
	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model":"mimo-v2.6-flash","messages":[{"role":"user","content":"where am i"}]}`),
	}

	rec := httptest.NewRecorder()
	require.NoError(t, adapter.Forward(context.Background(), target, req, rec))
	assert.Equal(t, http.StatusOK, rec.Code)

	resp := gjson.Parse(rec.Body.String())
	assert.Equal(t, "call_9", resp.Get("choices.0.message.tool_calls.0.id").String())
	assert.Equal(t, "bash", resp.Get("choices.0.message.tool_calls.0.function.name").String())
	assert.Equal(t, `{"command":"pwd"}`, resp.Get("choices.0.message.tool_calls.0.function.arguments").String())
	assert.Equal(t, "tool_calls", resp.Get("choices.0.finish_reason").String())
}

func TestAdapter_DoesNotRetryOtherBadRequests(t *testing.T) {
	var mu sync.Mutex
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		mu.Unlock()
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"context length exceeded","type":"invalid_request_error"}}`))
	}))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream:      &domain.Upstream{Name: "test-oc", Protocol: domain.ProtocolOpenCode, BaseURL: server.URL + "/zen/v1"},
		UpstreamModel: "mimo-v2.6-flash",
	}
	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model":"mimo-v2.6-flash","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high"}`),
	}

	rec := httptest.NewRecorder()
	_ = adapter.Forward(context.Background(), target, req, rec)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, calls, "an unrelated 400 must not be retried")
}

func TestTransformChatToResponses(t *testing.T) {
	t.Run("paid mode extracts instructions and leaves tools untouched", func(t *testing.T) {
		body := []byte(`{
			"model": "muse-spark-1.2-contributor",
			"messages": [
				{"role": "system", "content": "You are an assistant"},
				{"role": "user", "content": "Hello world"}
			],
			"max_tokens": 1024,
			"reasoning_effort": "medium"
		}`)

		out, err := TransformChatToResponses(body, "muse-spark-1.2-contributor", false)
		require.NoError(t, err)

		assert.Equal(t, "muse-spark-1.2-contributor", gjson.GetBytes(out, "model").String())
		assert.Equal(t, int64(1024), gjson.GetBytes(out, "max_output_tokens").Int())
		assert.Equal(t, "medium", gjson.GetBytes(out, "reasoning.effort").String())
		assert.Equal(t, "You are an assistant", gjson.GetBytes(out, "instructions").String())
		assert.Equal(t, 1, len(gjson.GetBytes(out, "input").Array()))
	})

	t.Run("free mode injects official prompt and official tools", func(t *testing.T) {
		body := []byte(`{
			"model": "muse-spark-1.3-contributor-free",
			"messages": [
				{"role": "user", "content": "hi"}
			]
		}`)

		out, err := TransformChatToResponses(body, "muse-spark-1.3-contributor-free", true)
		require.NoError(t, err)

		assert.Equal(t, "muse-spark-1.3-contributor-free", gjson.GetBytes(out, "model").String())
		assert.Contains(t, gjson.GetBytes(out, "instructions").String(), "You are opencode")
		assert.Contains(t, gjson.GetBytes(out, "instructions").String(), "muse-spark-1.3-contributor-free")
		assert.Equal(t, int64(32000), gjson.GetBytes(out, "max_output_tokens").Int())
		assert.NotEmpty(t, gjson.GetBytes(out, "tools").Array())
	})

	t.Run("clamps when max_tokens < 16", func(t *testing.T) {
		lowTokensBody := []byte(`{"model":"muse-spark-1.2-contributor","messages":[{"role":"user","content":"hi"}],"max_tokens":5}`)
		outClamped, err := TransformChatToResponses(lowTokensBody, "muse-spark-1.2-contributor", false)
		require.NoError(t, err)
		assert.Equal(t, int64(16), gjson.GetBytes(outClamped, "max_output_tokens").Int())
	})

	t.Run("multi-turn conversation converts assistant messages to output_text", func(t *testing.T) {
		body := []byte(`{
			"model": "muse-spark-1.3",
			"messages": [
				{"role": "user", "content": "hihi"},
				{"role": "assistant", "content": "hihi"},
				{"role": "user", "content": "halo muse"}
			]
		}`)

		out, err := TransformChatToResponses(body, "muse-spark-1.3", true)
		require.NoError(t, err)

		inputs := gjson.GetBytes(out, "input").Array()
		require.Equal(t, 3, len(inputs))

		// First user turn
		assert.Equal(t, "user", inputs[0].Get("role").String())
		assert.Equal(t, "input_text", inputs[0].Get("content.0.type").String())
		assert.Equal(t, "hihi", inputs[0].Get("content.0.text").String())

		// Assistant turn MUST use output_text to satisfy OpenCode /responses API
		assert.Equal(t, "assistant", inputs[1].Get("role").String())
		assert.Equal(t, "output_text", inputs[1].Get("content.0.type").String())
		assert.Equal(t, "hihi", inputs[1].Get("content.0.text").String())

		// Second user turn
		assert.Equal(t, "user", inputs[2].Get("role").String())
		assert.Equal(t, "input_text", inputs[2].Get("content.0.type").String())
		assert.Equal(t, "halo muse", inputs[2].Get("content.0.text").String())
	})

	t.Run("assistant message with text and tool calls preserves both", func(t *testing.T) {
		body := []byte(`{
			"model": "muse-spark-1.3",
			"messages": [
				{"role": "user", "content": "run bash"},
				{
					"role": "assistant",
					"content": "Executing command now.",
					"tool_calls": [
						{
							"id": "call_123",
							"type": "function",
							"function": {"name": "bash", "arguments": "{\"command\":\"ls\"}"}
						}
					]
				},
				{"role": "tool", "tool_call_id": "call_123", "content": "file1.txt\nfile2.txt"}
			]
		}`)

		out, err := TransformChatToResponses(body, "muse-spark-1.3", false)
		require.NoError(t, err)

		inputs := gjson.GetBytes(out, "input").Array()
		require.Equal(t, 4, len(inputs))

		// 1. User message
		assert.Equal(t, "user", inputs[0].Get("role").String())
		assert.Equal(t, "input_text", inputs[0].Get("content.0.type").String())

		// 2. Assistant message text
		assert.Equal(t, "message", inputs[1].Get("type").String())
		assert.Equal(t, "assistant", inputs[1].Get("role").String())
		assert.Equal(t, "output_text", inputs[1].Get("content.0.type").String())
		assert.Equal(t, "Executing command now.", inputs[1].Get("content.0.text").String())

		// 3. Assistant function_call
		assert.Equal(t, "function_call", inputs[2].Get("type").String())
		assert.Equal(t, "call_123", inputs[2].Get("call_id").String())
		assert.Equal(t, "bash", inputs[2].Get("name").String())

		// 4. Tool output
		assert.Equal(t, "function_call_output", inputs[3].Get("type").String())
		assert.Equal(t, "call_123", inputs[3].Get("call_id").String())
	})

	// A client that already speaks the Responses API has its input items copied
	// verbatim, so a tool result whose output is an object (or null) reached the
	// upstream unchanged and the whole request was refused with
	// `input/6/output: must be string; ... must match a schema in anyOf`.
	t.Run("coerces non-string tool output from a client input array", func(t *testing.T) {
		body := []byte(`{
			"model": "muse-spark-1.2-contributor",
			"input": [
				{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "hi"}]},
				{"type": "function_call", "call_id": "call_1", "name": "bash", "arguments": "{}"},
				{"type": "function_call_output", "call_id": "call_1", "output": {"type": "text", "text": "done"}},
				{"type": "function_call_output", "call_id": "call_2", "output": null},
				{"type": "function_call_output", "call_id": "call_3", "output": [{"type": "text", "text": "mapped"}, {"type": "input_image", "image_url": "data:image/png;base64,AA"}, {"type": "weird", "foo": "bar"}]},
				{"type": "function_call_output", "call_id": "call_4", "output": "plain"}
			]
		}`)

		out, err := TransformChatToResponses(body, "muse-spark-1.2-contributor", false)
		require.NoError(t, err)

		assert.Equal(t, gjson.String, gjson.GetBytes(out, "input.2.output").Type)
		assert.JSONEq(t, `{"type":"text","text":"done"}`, gjson.GetBytes(out, "input.2.output").String())
		assert.Equal(t, gjson.String, gjson.GetBytes(out, "input.3.output").Type)
		assert.Equal(t, "", gjson.GetBytes(out, "input.3.output").String())
		// Array elements are restricted to the same union OpenCode's client
		// builds: text spellings become input_text and unknown parts are folded
		// into text, so no element can fail the schema on its own.
		assert.Equal(t, "input_text", gjson.GetBytes(out, "input.4.output.0.type").String())
		assert.Equal(t, "mapped", gjson.GetBytes(out, "input.4.output.0.text").String())
		assert.Equal(t, "input_image", gjson.GetBytes(out, "input.4.output.1.type").String())
		assert.Equal(t, "input_text", gjson.GetBytes(out, "input.4.output.2.type").String())
		assert.JSONEq(t, `{"foo":"bar","type":"weird"}`, gjson.GetBytes(out, "input.4.output.2.text").String())
		assert.Equal(t, gjson.String, gjson.GetBytes(out, "input.5.output").Type)
		assert.Equal(t, "plain", gjson.GetBytes(out, "input.5.output").String())
	})

	t.Run("tool result content parts are flattened to a string", func(t *testing.T) {
		body := []byte(`{
			"model": "muse-spark-1.3",
			"messages": [
				{"role": "assistant", "tool_calls": [{"id": "call_1", "type": "function", "function": {"name": "bash", "arguments": "{}"}}]},
				{"role": "tool", "tool_call_id": "call_1", "content": [{"type": "text", "text": "line1"}, {"type": "text", "text": "line2"}]},
				{"role": "tool", "tool_call_id": "call_2", "content": {"type": "text", "text": "object"}}
			]
		}`)

		out, err := TransformChatToResponses(body, "muse-spark-1.3", false)
		require.NoError(t, err)

		assert.Equal(t, "line1\nline2", gjson.GetBytes(out, "input.1.output").String())
		assert.Equal(t, "object", gjson.GetBytes(out, "input.2.output").String())
	})
}

func TestAdapter_FreeMode(t *testing.T) {
	var receivedAuth string
	var receivedUA string
	var receivedClient string
	var receivedSession string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		receivedUA = r.Header.Get("User-Agent")
		receivedClient = r.Header.Get(HeaderClient)
		receivedSession = r.Header.Get(HeaderSession)

		assert.Equal(t, "/chat/completions", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id": "cmpl-1", "choices": [{"message": {"role": "assistant", "content": "hello"}}]}`))
	}))
	defer server.Close()

	u := &domain.Upstream{
		Name:     "opencode-free",
		Protocol: domain.ProtocolOpenCode,
		BaseURL:  server.URL,
	}
	target := &domain.Target{
		Upstream:      u,
		UpstreamModel: "glm-5.3",
	}

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})

	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model": "glm-5.3", "messages": [{"role": "user", "content": "hi"}]}`),
	}

	rec := httptest.NewRecorder()
	err := adapter.Forward(context.Background(), target, req, rec)
	require.NoError(t, err)

	assert.Equal(t, "Bearer public", receivedAuth)
	assert.Equal(t, OpenCodeUserAgent, receivedUA)
	assert.Equal(t, "desktop", receivedClient)
	assert.True(t, strings.HasPrefix(receivedSession, "ses_"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestAdapter_GoMode_ResponsesStream(t *testing.T) {
	var receivedAuth string
	var receivedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		receivedPath = r.URL.Path

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		flusher, ok := w.(http.Flusher)
		require.True(t, ok)

		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"delta\": \"Hi from Muse!\"}\n\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"response\": {\"usage\": {\"input_tokens\": 10, \"output_tokens\": 5}}}\n\n"))
		flusher.Flush()
	}))
	defer server.Close()

	u := &domain.Upstream{
		Name:          "opencode-go",
		Protocol:      domain.ProtocolOpenCodeGo,
		BaseURL:       server.URL,
		CredentialRef: "oc-secret-1",
	}
	target := &domain.Target{
		Upstream:      u,
		UpstreamModel: "muse-spark-1.2-contributor",
		KeySlot: &domain.KeySlot{
			Ref:    "oc-secret-1",
			Secret: "sk-oc-go-testkey",
		},
	}

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})

	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		Stream:    true,
		BodyBytes: []byte(`{"model": "muse-spark-1.2-contributor", "messages": [{"role": "user", "content": "hi"}]}`),
	}

	rec := httptest.NewRecorder()
	err := adapter.Forward(context.Background(), target, req, rec)
	require.NoError(t, err)

	assert.Equal(t, "Bearer sk-oc-go-testkey", receivedAuth)
	assert.Equal(t, "/responses", receivedPath)
	assert.Equal(t, http.StatusOK, rec.Code)

	resBody := rec.Body.String()
	assert.Contains(t, resBody, "Hi from Muse!")
	assert.Contains(t, resBody, "data: [DONE]")
}

func TestAdapter_FreeMode_ResponsesStream_MultiTurn(t *testing.T) {
	var receivedAuth string
	var receivedPath string
	var receivedBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		receivedPath = r.URL.Path
		receivedBody, _ = io.ReadAll(r.Body)

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		flusher, ok := w.(http.Flusher)
		require.True(t, ok)

		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"delta\": \"Halo! Ada yang bisa saya bantu?\"}\n\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("event: response.completed\ndata: {\"response\": {\"usage\": {\"input_tokens\": 15, \"output_tokens\": 8}}}\n\n"))
		flusher.Flush()
	}))
	defer server.Close()

	u := &domain.Upstream{
		Name:     "opencode-free",
		Protocol: domain.ProtocolOpenCode,
		BaseURL:  server.URL + "/zen/v1",
	}
	target := &domain.Target{
		Upstream:      u,
		UpstreamModel: "muse-spark-1.3",
		KeySlot: &domain.KeySlot{
			Ref:    "opencode-free-public",
			Secret: "public",
		},
	}

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})

	req := ports.ForwardRequest{
		Method: http.MethodPost,
		Path:   "/chat/completions",
		Stream: true,
		BodyBytes: []byte(`{
			"model": "muse-spark-1.3",
			"messages": [
				{"role": "user", "content": "hihi"},
				{"role": "assistant", "content": "hihi"},
				{"role": "user", "content": "halo muse"}
			]
		}`),
	}

	rec := httptest.NewRecorder()
	err := adapter.Forward(context.Background(), target, req, rec)
	require.NoError(t, err)

	assert.Equal(t, "Bearer public", receivedAuth)
	assert.Equal(t, "/zen/v1/responses", receivedPath)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Verify the request body sent to upstream OpenCode
	inputs := gjson.GetBytes(receivedBody, "input").Array()
	require.Equal(t, 3, len(inputs))
	assert.Equal(t, "input_text", inputs[0].Get("content.0.type").String())
	assert.Equal(t, "hihi", inputs[0].Get("content.0.text").String())
	// Assistant MUST be output_text
	assert.Equal(t, "assistant", inputs[1].Get("role").String())
	assert.Equal(t, "output_text", inputs[1].Get("content.0.type").String())
	assert.Equal(t, "hihi", inputs[1].Get("content.0.text").String())
	// Second user turn MUST be input_text
	assert.Equal(t, "user", inputs[2].Get("role").String())
	assert.Equal(t, "input_text", inputs[2].Get("content.0.type").String())
	assert.Equal(t, "halo muse", inputs[2].Get("content.0.text").String())

	resBody := rec.Body.String()
	assert.Contains(t, resBody, "Halo! Ada yang bisa saya bantu?")
	assert.Contains(t, resBody, "data: [DONE]")
}

func TestAdapter_ResponsesStream_ToolCallStreaming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		events := []string{
			"event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"sequence_number\":1,\"output_index\":2,\"item\":{\"id\":\"fc_123\",\"type\":\"function_call\",\"name\":\"execute_command\",\"call_id\":\"call_abc\",\"arguments\":\"\"}}\n\n",
			"event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"sequence_number\":2,\"output_index\":2,\"item_id\":\"fc_123\",\"delta\":\"{\\\"command\\\":\\\"pwd\\\"}\"}\n\n",
			"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"sequence_number\":3,\"output_index\":2,\"item\":{\"id\":\"fc_123\",\"type\":\"function_call\",\"name\":\"execute_command\",\"call_id\":\"call_abc\",\"arguments\":\"{\\\"command\\\":\\\"pwd\\\"}\"}}\n\n",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":4,\"response\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":20}}}\n\n",
		}
		for _, ev := range events {
			_, _ = w.Write([]byte(ev))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}))
	defer server.Close()

	u := &domain.Upstream{
		Name:     "opencode-test",
		Protocol: domain.ProtocolOpenCode,
		BaseURL:  server.URL,
	}
	target := &domain.Target{
		Upstream:      u,
		UpstreamModel: "muse-spark-1.3",
	}

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})

	req := ports.ForwardRequest{
		Method: http.MethodPost,
		Path:   "/chat/completions",
		Stream: true,
		BodyBytes: []byte(`{
			"model": "muse-spark-1.3",
			"messages": [{"role": "user", "content": "run pwd"}],
			"tools": [
				{
					"type": "function",
					"function": {
						"name": "execute_command",
						"parameters": {"type": "object", "properties": {"command": {"type": "string"}}}
					}
				}
			],
			"stream": true
		}`),
	}

	rec := httptest.NewRecorder()
	err := adapter.Forward(context.Background(), target, req, rec)
	require.NoError(t, err)

	resBody := rec.Body.String()
	assert.Contains(t, resBody, "chat.completion.chunk")
	// Verify tool declaration chunk has index: 0, id: call_abc, and function name
	assert.Contains(t, resBody, `"index":0`)
	assert.Contains(t, resBody, `"id":"call_abc"`)
	assert.Contains(t, resBody, `"name":"execute_command"`)
	// Verify arguments delta chunk
	assert.Contains(t, resBody, `\"command\":\"pwd\"`)
	// Verify terminal chunk has finish_reason: tool_calls
	assert.Contains(t, resBody, `"finish_reason":"tool_calls"`)
	assert.Contains(t, resBody, "data: [DONE]")
}

func TestAdapter_FailoverOn429(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error": {"message": "rate limit"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"choices": [{"message": {"content": "ok"}}]}`))
	}))
	defer server.Close()

	ring := domain.NewKeyRing(domain.KeyStrategyRoundRobin, []*domain.KeySlot{
		{Ref: "key1", Secret: "token-1"},
		{Ref: "key2", Secret: "token-2"},
	})

	u := &domain.Upstream{
		Name:     "opencode-retry",
		Protocol: domain.ProtocolOpenCode,
		BaseURL:  server.URL,
		KeyRing:  ring,
	}
	target := &domain.Target{
		Upstream:      u,
		UpstreamModel: "glm-5.3",
		KeySlot:       ring.Slots[0],
	}

	breaker := &mockBreaker{allowed: true}
	adapter := NewAdapter(&mockClientPool{client: server.Client()}, breaker, Config{})

	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		BodyBytes: []byte(`{"model": "glm-5.3", "messages": [{"role": "user", "content": "hi"}]}`),
	}

	rec := httptest.NewRecorder()
	err := adapter.Forward(context.Background(), target, req, rec)
	require.NoError(t, err)
	assert.Equal(t, 2, attempts)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestEnforceFreeSessionPayload(t *testing.T) {
	t.Run("injects system prompt and tools for minimal body", func(t *testing.T) {
		input := []byte(`{"model":"big-pickle","messages":[{"role":"user","content":"hi"}]}`)
		out := EnforceFreeSessionPayload(input)

		assert.True(t, gjson.GetBytes(out, "stream").Bool())
		assert.True(t, gjson.GetBytes(out, "stream_options.include_usage").Bool())
		assert.Equal(t, int64(32000), gjson.GetBytes(out, "max_tokens").Int())

		msgs := gjson.GetBytes(out, "messages").Array()
		require.Len(t, msgs, 2)
		assert.Equal(t, "system", msgs[0].Get("role").String())
		assert.Contains(t, msgs[0].Get("content").String(), "You are opencode")
		assert.Equal(t, "user", msgs[1].Get("role").String())

		tools := gjson.GetBytes(out, "tools").Array()
		assert.NotEmpty(t, tools)
		assert.Equal(t, "auto", gjson.GetBytes(out, "tool_choice").String())
	})

	t.Run("prepends official prompt to existing user system message", func(t *testing.T) {
		input := []byte(`{"model":"big-pickle","messages":[{"role":"system","content":"Be very brief."},{"role":"user","content":"hi"}]}`)
		out := EnforceFreeSessionPayload(input)

		msgs := gjson.GetBytes(out, "messages").Array()
		require.Len(t, msgs, 2)
		assert.Equal(t, "system", msgs[0].Get("role").String())
		content := msgs[0].Get("content").String()
		assert.Contains(t, content, "You are opencode")
		assert.Contains(t, content, "Be very brief.")
	})

	t.Run("appends bash and read verification tools when client provides custom tools", func(t *testing.T) {
		input := []byte(`{
			"model": "mimo-v2.6-flash-free",
			"messages": [{"role": "user", "content": "hi"}],
			"tools": [
				{
					"type": "function",
					"function": {
						"name": "execute_command",
						"description": "Run bash command",
						"parameters": {"type": "object", "properties": {"command": {"type": "string"}}}
					}
				}
			]
		}`)
		out := EnforceFreeSessionPayload(input)

		tools := gjson.GetBytes(out, "tools").Array()
		require.Len(t, tools, 3)
		assert.Equal(t, "execute_command", tools[0].Get("function.name").String())
		assert.Equal(t, "bash", tools[1].Get("function.name").String())
		assert.Equal(t, "read", tools[2].Get("function.name").String())
	})
}

func TestAdapter_LiveMuseSparkForward(t *testing.T) {
	if os.Getenv("FIREFLY_LIVE_TESTS") != "1" {
		t.Skip("skipping live test; set FIREFLY_LIVE_TESTS=1 to run")
	}

	u := &domain.Upstream{
		Name:     "opencode-free",
		Protocol: domain.ProtocolOpenCode,
		BaseURL:  "https://opencode.ai/zen/v1",
	}
	target := &domain.Target{
		Upstream:      u,
		UpstreamModel: "muse-spark-1.3-contributor-free",
	}

	adapter := NewAdapter(&mockClientPool{client: &http.Client{Timeout: 30 * time.Second}}, &mockBreaker{allowed: true}, Config{})

	t.Run("streaming", func(t *testing.T) {
		req := ports.ForwardRequest{
			Method:    http.MethodPost,
			Path:      "/chat/completions",
			Stream:    true,
			BodyBytes: []byte(`{"model": "muse-spark-1.3-contributor-free", "messages": [{"role": "user", "content": "Write one short greeting."}], "stream": true}`),
		}

		rec := httptest.NewRecorder()
		err := adapter.Forward(context.Background(), target, req, rec)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()
		assert.Contains(t, body, "chat.completion.chunk")
		assert.Contains(t, body, "data: [DONE]")
	})

	t.Run("non-streaming", func(t *testing.T) {
		req := ports.ForwardRequest{
			Method:    http.MethodPost,
			Path:      "/chat/completions",
			Stream:    false,
			BodyBytes: []byte(`{"model": "muse-spark-1.3-contributor-free", "messages": [{"role": "user", "content": "Say ping."}], "stream": false}`),
		}

		rec := httptest.NewRecorder()
		err := adapter.Forward(context.Background(), target, req, rec)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()
		assert.Contains(t, body, "chat.completion")
		assert.Contains(t, body, `"content":`)
	})

	t.Run("mimo forward", func(t *testing.T) {
		mimoTarget := &domain.Target{
			Upstream:      u,
			UpstreamModel: "mimo-v2.6-flash-free",
		}
		req := ports.ForwardRequest{
			Method:    http.MethodPost,
			Path:      "/chat/completions",
			Stream:    true,
			BodyBytes: []byte(`{"model": "mimo-v2.6-flash-free", "messages": [{"role": "user", "content": "Say hello in one word."}], "stream": true}`),
		}

		rec := httptest.NewRecorder()
		err := adapter.Forward(context.Background(), mimoTarget, req, rec)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()
		assert.Contains(t, body, "chat.completion.chunk")
		assert.Contains(t, body, "data: [DONE]")
	})

	t.Run("mimo with real Cline request (headers + system prompt + custom tools)", func(t *testing.T) {
		mimoTarget := &domain.Target{
			Upstream:      u,
			UpstreamModel: "mimo-v2.6-flash-free",
		}
		clineHeaders := make(http.Header)
		clineHeaders.Set("User-Agent", "Cline/3.5.0")
		clineHeaders.Set("HTTP-Referer", "https://github.com/cline/cline")
		clineHeaders.Set("X-Title", "Cline")

		req := ports.ForwardRequest{
			Method:  http.MethodPost,
			Path:    "/chat/completions",
			Stream:  true,
			Headers: clineHeaders,
			BodyBytes: []byte(`{
				"model": "mimo-v2.6-flash-free",
				"messages": [
					{"role": "system", "content": "You are Cline, a highly skilled software engineer."},
					{"role": "user", "content": "Hello, write a simple python print statement."}
				],
				"tools": [
					{
						"type": "function",
						"function": {
							"name": "execute_command",
							"description": "Run bash command",
							"parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}
						}
					}
				],
				"stream": true
			}`),
		}

		rec := httptest.NewRecorder()
		err := adapter.Forward(context.Background(), mimoTarget, req, rec)
		t.Logf("3. Real Cline request -> Code: %d, Err: %v", rec.Code, err)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), "chat.completion.chunk")
		assert.Contains(t, rec.Body.String(), "data: [DONE]")
	})

	t.Run("cline simulation", func(t *testing.T) {
		clineHeaders := make(http.Header)
		clineHeaders.Set("User-Agent", "Cline/3.5.0")
		clineHeaders.Set("HTTP-Referer", "https://github.com/cline/cline")
		clineHeaders.Set("X-Title", "Cline")

		req := ports.ForwardRequest{
			Method:  http.MethodPost,
			Path:    "/chat/completions",
			Stream:  true,
			Headers: clineHeaders,
			BodyBytes: []byte(`{
				"model": "muse-spark-1.3",
				"messages": [
					{"role": "system", "content": "You are Cline, a highly skilled software engineer."},
					{"role": "user", "content": "halo"}
				],
				"tools": [
					{
						"type": "function",
						"function": {
							"name": "execute_command",
							"description": "Run bash command",
							"parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}
						}
					}
				],
				"stream": true
			}`),
		}

		targetMuse := &domain.Target{
			Upstream:      u,
			UpstreamModel: "muse-spark-1.3",
		}

		ctx := httpx.WithTenant(context.Background(), &domain.Tenant{Name: "test-tenant"})
		ctx = httpx.WithRequestID(ctx, "req-12345")

		rec := httptest.NewRecorder()
		err := adapter.Forward(ctx, targetMuse, req, rec)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), "chat.completion.chunk")
		assert.Contains(t, rec.Body.String(), "data: [DONE]")

		// Turn 2: User sends "sumimasen" with prior assistant response
		req2 := ports.ForwardRequest{
			Method:  http.MethodPost,
			Path:    "/chat/completions",
			Stream:  true,
			Headers: clineHeaders,
			BodyBytes: []byte(`{
				"model": "muse-spark-1.3",
				"messages": [
					{"role": "system", "content": "You are Cline, a highly skilled software engineer."},
					{"role": "user", "content": "halo"},
					{"role": "assistant", "content": "Halo! Ada yang bisa saya bantu?"},
					{"role": "user", "content": "sumimasen"}
				],
				"tools": [
					{
						"type": "function",
						"function": {
							"name": "execute_command",
							"description": "Run bash command",
							"parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}
						}
					}
				],
				"stream": true
			}`),
		}

		ctx2 := httpx.WithTenant(context.Background(), &domain.Tenant{Name: "test-tenant"})
		ctx2 = httpx.WithRequestID(ctx2, "req-67890")

		rec2 := httptest.NewRecorder()
		err2 := adapter.Forward(ctx2, targetMuse, req2, rec2)
		require.NoError(t, err2)
		assert.Equal(t, http.StatusOK, rec2.Code)
		assert.Contains(t, rec2.Body.String(), "chat.completion.chunk")
		assert.Contains(t, rec2.Body.String(), "data: [DONE]")

		// Turn 3: User prompts for python webserver with tool calling
		req3 := ports.ForwardRequest{
			Method:  http.MethodPost,
			Path:    "/chat/completions",
			Stream:  true,
			Headers: clineHeaders,
			BodyBytes: []byte(`{
				"model": "muse-spark-1.3",
				"messages": [
					{"role": "system", "content": "You are Cline, a highly skilled software engineer."},
					{"role": "user", "content": "Tolong buatkan kode python untuk webserver sederhana dengan endpoint / dan /ping"}
				],
				"tools": [
					{
						"type": "function",
						"function": {
							"name": "execute_command",
							"description": "Run bash command",
							"parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}
						}
					}
				],
				"stream": true
			}`),
		}

		ctx3 := httpx.WithTenant(context.Background(), &domain.Tenant{Name: "test-tenant"})
		ctx3 = httpx.WithRequestID(ctx3, "req-webserver")

		rec3 := httptest.NewRecorder()
		err3 := adapter.Forward(ctx3, targetMuse, req3, rec3)
		require.NoError(t, err3)
		assert.Equal(t, http.StatusOK, rec3.Code)
		body3 := rec3.Body.String()
		assert.Contains(t, body3, "chat.completion.chunk")
		assert.Contains(t, body3, "data: [DONE]")
		// Ensure it never leaks /private/tmp/opencode-x64 into the response
		assert.NotContains(t, body3, "/private/tmp/opencode-x64")
	})

	t.Run("Union Alpha routes to /messages and translates to/from Anthropic", func(t *testing.T) {
		var receivedPath string
		var receivedAnthropicVersion string
		var receivedAccept string
		var receivedReqID string
		var receivedBody []byte

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			receivedPath = r.URL.Path
			receivedAnthropicVersion = r.Header.Get("anthropic-version")
			receivedAccept = r.Header.Get("Accept")
			receivedReqID = r.Header.Get("x-opencode-request")
			receivedBody, _ = io.ReadAll(r.Body)

			if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"model\":\"union-alpha\"}}\n\n"))
				_, _ = w.Write([]byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello from Union Alpha!\"}}\n\n"))
				_, _ = w.Write([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
			} else {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{
					"id": "msg_123",
					"type": "message",
					"role": "assistant",
					"model": "union-alpha",
					"content": [{"type": "text", "text": "Hello non-streaming!"}],
					"stop_reason": "end_turn",
					"usage": {"input_tokens": 10, "output_tokens": 5}
				}`))
			}
		}))
		defer server.Close()

		pool := &mockClientPool{client: server.Client()}
		breaker := &mockBreaker{allowed: true}
		adapter := NewAdapter(pool, breaker, Config{})

		target := &domain.Target{
			Upstream: &domain.Upstream{
				Name:     "test-oc",
				Protocol: domain.ProtocolOpenCode,
				BaseURL:  server.URL + "/zen/v1",
			},
			UpstreamModel: "union-alpha",
		}

		// 1. Streaming test
		streamReq := ports.ForwardRequest{
			Method: http.MethodPost,
			Path:   "/chat/completions",
			Stream: true,
			BodyBytes: []byte(`{
				"model": "union-alpha",
				"messages": [{"role": "user", "content": "hello"}],
				"stream": true
			}`),
		}

		rec := httptest.NewRecorder()
		err := adapter.Forward(context.Background(), target, streamReq, rec)
		require.NoError(t, err)
		assert.Equal(t, "/zen/v1/messages", receivedPath)
		assert.Equal(t, "2023-06-01", receivedAnthropicVersion)
		assert.Equal(t, "text/event-stream", receivedAccept)
		assert.True(t, IsValidRequestID(receivedReqID))
		assert.Contains(t, string(receivedBody), `"messages"`)
		assert.Contains(t, rec.Body.String(), "Hello from Union Alpha!")
		assert.Contains(t, rec.Body.String(), "data: [DONE]")

		// 2. Non-streaming test
		nonStreamReq := ports.ForwardRequest{
			Method: http.MethodPost,
			Path:   "/chat/completions",
			Stream: false,
			BodyBytes: []byte(`{
				"model": "union-alpha",
				"messages": [{"role": "user", "content": "hello"}],
				"stream": false
			}`),
		}

		recNonStream := httptest.NewRecorder()
		errNonStream := adapter.Forward(context.Background(), target, nonStreamReq, recNonStream)
		require.NoError(t, errNonStream)
		assert.Equal(t, "*/*", receivedAccept)
		assert.Equal(t, http.StatusOK, recNonStream.Code)
		assert.Contains(t, recNonStream.Body.String(), "Hello non-streaming!")
		assert.Contains(t, recNonStream.Body.String(), "chat.completion")
	})

	t.Run("NormalizeReasoning handles ultra effort", func(t *testing.T) {
		body := []byte(`{"model": "test", "reasoning_effort": "ultra"}`)
		out, modified := NormalizeReasoning(body)
		assert.True(t, modified)
		assert.Equal(t, "max", gjson.GetBytes(out, "reasoning.effort").String())
		assert.Equal(t, "auto", gjson.GetBytes(out, "reasoning.summary").String())
		assert.False(t, gjson.GetBytes(out, "reasoning_effort").Exists())
	})
}

func TestSessionCounter(t *testing.T) {
	// A descending identifier carries ~(ms<<12 | counter) as 12 hex characters,
	// so the counter is recoverable as (0xFFFFFFFFFFFF - hex) & 0xFFF.
	id := GenerateSessionID()
	counter, ok := SessionCounter(id)
	require.True(t, ok)
	assert.LessOrEqual(t, counter, int64(upstream.OpenCodeSessionCounterMax))

	// A full 0xFFF window is syntactically fine but sits above the bound the
	// free-tier gate enforces, so such an id must never be preserved or minted.
	highCounter := "ses_" + fmt.Sprintf("%012x", 0xFFFFFFFFFFFF-700) + "00000000000000"
	counter, ok = SessionCounter(highCounter)
	require.True(t, ok)
	assert.Equal(t, int64(700), counter)
	assert.False(t, IsValidSessionID(highCounter), "counter above the gate window must be rejected")

	// Wrong length / prefix are not decodable at all.
	for _, bad := range []string{"", "ses_0fffffffffff", "msg_0fffffffffff00000000000000", id + "x"} {
		_, ok := SessionCounter(bad)
		assert.False(t, ok, "%q should not decode", bad)
	}
}

func TestIsValidSessionID_CounterWindow(t *testing.T) {
	// Every generated id must be one the free-tier gate accepts.
	for i := 0; i < 200; i++ {
		assert.True(t, IsValidSessionID(GenerateSessionID()))
	}

	// A syntactically perfect canonical id whose encoded counter sits above the
	// gate's window is exactly the shape that earns a 403 FreeTierError.
	overWindow := "ses_" + fmt.Sprintf("%012x", 0xFFFFFFFFFFFF-300) + "0abcdefghijklm"
	assert.True(t, len(overWindow) == 30)
	assert.False(t, IsValidSessionID(overWindow))

	// The same id with an in-window counter is accepted.
	inWindow := "ses_" + fmt.Sprintf("%012x", 0xFFFFFFFFFFFF-30) + "0abcdefghijklm"
	assert.True(t, IsValidSessionID(inWindow))
}

func TestApplySessionHeaders(t *testing.T) {
	const id = "ses_0fffffffffff00000000000000"
	h := http.Header{}
	ApplySessionHeaders(h, id)
	// The gate reads x-opencode-session-id only, but all four are written so the
	// request has the shape a real CLI produces.
	assert.Equal(t, id, h.Get(HeaderSessionID))
	assert.Equal(t, id, h.Get(HeaderSession))
	assert.Equal(t, id, h.Get(HeaderSessionAffinity))
	assert.Equal(t, id, h.Get(HeaderSessionLegacy))
}

func TestResolveSessionID_ReadsGateHeader(t *testing.T) {
	h := http.Header{}
	// A client sending only the header the gate attests must still be honored.
	h.Set(HeaderSessionID, "ses_0fffffffffff00000000000000")
	id := ResolveSessionID(h, "tenant", "req")
	assert.True(t, IsValidSessionID(id))
}

// TestAdapter_TierFollowsProtocol pins the endpoint contract (a credential
// never moves a Zen upstream to Go) and the auth contract: Zen uses `public`
// only when no key is configured, and sends the configured key when there is
// one so paid models on the same endpoint can be used.
func TestAdapter_TierFollowsProtocol(t *testing.T) {
	var gotAuth, gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	newTarget := func(proto domain.Protocol, secret, base string) *domain.Target {
		u := &domain.Upstream{Name: "oc", Protocol: proto, BaseURL: base}
		tgt := &domain.Target{Upstream: u, UpstreamModel: "mimo-v2.6-flash"}
		if secret != "" {
			tgt.KeySlot = &domain.KeySlot{Ref: "oc-key", Secret: secret}
		}
		return tgt
	}
	req := ports.ForwardRequest{
		Method:    http.MethodPost,
		Path:      "/chat/completions",
		Stream:    true,
		BodyBytes: []byte(`{"model":"mimo-v2.6-flash","messages":[{"role":"user","content":"hi"}]}`),
	}
	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})

	// Keyless Zen uses the anonymous public marker.
	require.NoError(t, adapter.Forward(context.Background(),
		newTarget(domain.ProtocolOpenCode, "", server.URL+"/zen/v1"), req, httptest.NewRecorder()))
	assert.Equal(t, "Bearer public", gotAuth)
	assert.Equal(t, "/zen/v1/chat/completions", gotPath)

	// A key on Zen authenticates paid models without changing the endpoint.
	require.NoError(t, adapter.Forward(context.Background(),
		newTarget(domain.ProtocolOpenCode, "oc_sk_paid", server.URL+"/zen/v1"), req, httptest.NewRecorder()))
	assert.Equal(t, "Bearer oc_sk_paid", gotAuth)
	assert.Equal(t, "/zen/v1/chat/completions", gotPath)

	// Go stays on its own host with its own key.
	require.NoError(t, adapter.Forward(context.Background(),
		newTarget(domain.ProtocolOpenCodeGo, "oc_sk_test", server.URL+"/zen/go/v1"), req, httptest.NewRecorder()))
	assert.Equal(t, "Bearer oc_sk_test", gotAuth)
	assert.Equal(t, "/zen/go/v1/chat/completions", gotPath)
}

func TestAdapter_GoWithoutCredentialFailsClosed(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer server.Close()

	adapter := NewAdapter(&mockClientPool{client: server.Client()}, &mockBreaker{allowed: true}, Config{})
	target := &domain.Target{
		Upstream: &domain.Upstream{
			Name: "oc-go", Protocol: domain.ProtocolOpenCodeGo, BaseURL: server.URL + "/zen/go/v1",
		},
	}
	req := ports.ForwardRequest{
		Method: http.MethodPost, Path: "/chat/completions",
		BodyBytes: []byte(`{"model":"kimi-k3","messages":[]}`),
	}
	err := adapter.Forward(context.Background(), target, req, httptest.NewRecorder())
	require.Error(t, err, "an explicitly selected Go upstream must not silently use the free tier")
	assert.Equal(t, 0, calls, "no credential means no upstream request")
}
