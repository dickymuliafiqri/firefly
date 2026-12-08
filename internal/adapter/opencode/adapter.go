// Package opencode provides an upstream adapter for OpenCode (opencode.ai),
// supporting both OpenCode Free (Bearer public with client fingerprinting)
// and OpenCode Go (paid subscription with session isolation and dual-route
// Chat Completions vs Responses API dispatching).
package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/dickymuliafiqri/firefly/internal/adapter/anthropic"
	"github.com/dickymuliafiqri/firefly/internal/adapter/openai"
	"github.com/dickymuliafiqri/firefly/internal/domain"
	"github.com/dickymuliafiqri/firefly/internal/ports"
	"github.com/dickymuliafiqri/firefly/internal/transport/httpx"
	"github.com/dickymuliafiqri/firefly/internal/transport/upstream"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	DefaultFreeBaseURL = "https://opencode.ai/zen/v1"
	DefaultGoBaseURL   = "https://opencode.ai/zen/go/v1"
	OpenCodeUserAgent  = upstream.OpenCodeUserAgent
)

type flusher interface {
	Flush()
}

// ClientPool is the outbound client cache the adapter dials through.
type ClientPool interface {
	Client(u *domain.Upstream) *http.Client
}

// BreakerLookup yields a circuit breaker for an upstream name.
type BreakerLookup interface {
	Allow(name string) error
	Report(name string, ok bool)
}

// KeyMetricsObserver receives notifications of key requests and cooldown events.
type KeyMetricsObserver interface {
	ObserveKeyCooldown(upstream, keyRef string)
	ObserveKeyRequest(upstream, keyRef string, status int)
}

// Config tunes the OpenCode adapter.
type Config struct {
	SecretLookup     func(ref string) (string, bool)
	Retry            openai.RetryPolicy
	Logger           *slog.Logger
	MaxBufferedBytes int64
	Metrics          KeyMetricsObserver
	IdleTimeout      time.Duration
	Notifier         ports.KeyActionNotifier
}

// Adapter implements ports.UpstreamAdapter for the OpenCode protocol.
type Adapter struct {
	pool    ClientPool
	breaker BreakerLookup
	cfg     Config
	logger  *slog.Logger
	metrics KeyMetricsObserver
}

// NewAdapter constructs an OpenCode adapter.
func NewAdapter(pool ClientPool, breaker BreakerLookup, cfg Config) *Adapter {
	l := cfg.Logger
	if l == nil {
		l = slog.Default()
	}
	return &Adapter{
		pool:    pool,
		breaker: breaker,
		cfg:     cfg,
		logger:  l,
		metrics: cfg.Metrics,
	}
}

// Protocol identifies this adapter as speaking OpenCode wire protocol.
func (a *Adapter) Protocol() domain.Protocol {
	return domain.ProtocolOpenCode
}

func (a *Adapter) maxBytes() int64 {
	if a.cfg.MaxBufferedBytes > 0 {
		return a.cfg.MaxBufferedBytes
	}
	return 32 << 20 // 32 MB default
}

type attemptResult struct {
	status   int
	headers  http.Header
	streamed bool
	body     []byte
	err      error
}

// Forward sends req to the OpenCode upstream and relays the response to w.
func (a *Adapter) Forward(ctx context.Context, t *domain.Target, req ports.ForwardRequest, w io.Writer) error {
	if t == nil || t.Upstream == nil {
		return errors.New("opencode adapter: nil target")
	}
	respW, ok := w.(http.ResponseWriter)
	if !ok {
		return errors.New("opencode adapter: writer is not an http.ResponseWriter")
	}
	u := t.Upstream

	// An explicitly selected Go upstream has no keyless fallback. Fail closed
	// instead of sending "Bearer " to the paid endpoint (or, worse, silently
	// falling back to the free tier the operator did not choose).
	if u.Protocol == domain.ProtocolOpenCodeGo && a.resolveSecret(u, t) == "" {
		return &openai.ErrUpstream{
			Status: http.StatusServiceUnavailable,
			Body:   []byte(`{"error":{"message":"opencode-go upstream has no credential: configure an OpenCode Go API key","type":"configuration_error"}}`),
		}
	}

	bodyBytes := req.BodyBytes
	if len(bodyBytes) == 0 && req.Body != nil {
		var err error
		bodyBytes, err = io.ReadAll(req.Body)
		if err != nil {
			return fmt.Errorf("opencode: read body: %w", err)
		}
	}

	attempts := 1
	if a.cfg.Retry != nil {
		attempts = a.cfg.Retry.Attempts()
	}
	if u.KeyRing != nil && u.KeyRing.SlotCount() > attempts {
		attempts = u.KeyRing.SlotCount()
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if a.cfg.Retry != nil {
				if !a.cfg.Retry.Wait(ctx, attempt) {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return lastErr
				}
			}
			if a.logger != nil {
				a.logger.Warn("retrying opencode upstream", "upstream", u.Name, "attempt", attempt, "key", t.CredentialRef)
			}
		}

		// Circuit Breaker check
		if a.breaker != nil {
			if bErr := upstream.AllowUpstream(a.breaker, u); bErr != nil {
				return &openai.ErrUpstream{Status: http.StatusServiceUnavailable, Cause: bErr}
			}
		}

		res := a.attempt(ctx, u, req, t, bodyBytes, respW)

		decision := upstream.ProcessAttemptOutcome(u, t, upstream.AttemptOutcome{
			Status:    res.status,
			Err:       res.err,
			Headers:   res.headers,
			Committed: res.streamed,
		}, a.breaker, a.metrics, a.cfg.Notifier, a.logger)

		switch {
		case decision.Success:
			return nil
		case decision.StopCommitted:
			return res.err
		case decision.Failover:
			lastErr = &openai.ErrUpstream{Status: res.status, Retried: true, Body: res.body, Header: res.headers}
			continue
		case decision.Relay:
			upstream.RelayError(respW, res.status, res.headers, res.body)
			return nil
		default: // decision.Fail
			lastErr = &openai.ErrUpstream{Status: res.status, Retried: attempt > 1, Cause: res.err, Body: res.body, Header: res.headers}
			if !decision.IsHostFailure {
				return lastErr
			}
		}
	}

	var lastUE *openai.ErrUpstream
	if errors.As(lastErr, &lastUE) && len(lastUE.Body) > 0 {
		upstream.RelayError(respW, lastUE.Status, lastUE.Header, lastUE.Body)
		return nil
	}
	return lastErr
}

// resolveSecret gets the API key secret, or returns empty string if unauthenticated/free.
func (a *Adapter) resolveSecret(u *domain.Upstream, t *domain.Target) string {
	ref := u.CredentialRef
	if t != nil && t.CredentialRef != "" {
		ref = t.CredentialRef
	}

	if t != nil && t.KeySlot != nil && t.KeySlot.Secret != "" {
		return t.KeySlot.Secret
	}

	if a.cfg.SecretLookup != nil {
		if ref != "" {
			if val, ok := a.cfg.SecretLookup(ref); ok && val != "" {
				return val
			}
		}
		if t != nil && t.KeySlot != nil && t.KeySlot.Ref != "" {
			if val, ok := a.cfg.SecretLookup(t.KeySlot.Ref); ok && val != "" {
				return val
			}
		}
	}

	if ref != "" && !strings.Contains(ref, "ENV") && len(ref) > 8 {
		return ref
	}

	return ""
}

// buildEndpointURL appends the verb path to the upstream's configured base URL.
// The tier is chosen by the operator at config time: `opencode` is pinned to
// /zen/v1 and `opencode-go` to /zen/go/v1. There is deliberately no credential
// based rewrite here — a key must never move an upstream between tiers.
func buildEndpointURL(u *domain.Upstream, isResponses, isMessages bool) string {
	base := u.BaseURL
	if base == "" && len(u.BaseURLs) > 0 {
		base = u.BaseURLs[0]
	}
	if base == "" {
		if u.Protocol == domain.ProtocolOpenCodeGo {
			base = DefaultGoBaseURL
		} else {
			base = DefaultFreeBaseURL
		}
	}
	base = strings.TrimRight(base, "/")

	if isResponses {
		if strings.HasSuffix(base, "/responses") {
			return base
		}
		if strings.HasSuffix(base, "/chat/completions") {
			return strings.TrimSuffix(base, "/chat/completions") + "/responses"
		}
		if strings.HasSuffix(base, "/messages") {
			return strings.TrimSuffix(base, "/messages") + "/responses"
		}
		return base + "/responses"
	}

	if isMessages {
		if strings.HasSuffix(base, "/messages") {
			return base
		}
		if strings.HasSuffix(base, "/chat/completions") {
			return strings.TrimSuffix(base, "/chat/completions") + "/messages"
		}
		if strings.HasSuffix(base, "/responses") {
			return strings.TrimSuffix(base, "/responses") + "/messages"
		}
		return base + "/messages"
	}

	// Standard chat completions
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strings.HasSuffix(base, "/responses") {
		return strings.TrimSuffix(base, "/responses") + "/chat/completions"
	}
	if strings.HasSuffix(base, "/messages") {
		return strings.TrimSuffix(base, "/messages") + "/chat/completions"
	}
	return base + "/chat/completions"
}

// retryOnRefusal re-sends a refused request after dropping or reshaping what the
// upstream said it cannot represent, and returns the replacement response. At
// most two retries run: the reasoning fields are dropped for a reasoning
// refusal, and the tool history is flattened for the Responses translation's
// tool-output refusal (see FlattenToolHistory). It returns the current response
// unchanged when the answer is not one of those refusals, when nothing was left
// to reshape, or when the retry itself failed; the caller then reports exactly
// what the upstream said. The second return value reports whether the history
// was flattened for the surviving response: that backend is then liable to
// imitate the flattened `[tool call <name>] ...` text in its reply instead of
// emitting a native tool call, so the caller must inspect the reply and
// convert any textual call back (see relayChatWithTextToolRescue).
func (a *Adapter) retryOnRefusal(ctx context.Context, u *domain.Upstream, orig *http.Request, resp *http.Response, body []byte) (*http.Response, bool) {
	current := resp
	currentBody := body
	flattened := false
	for range 2 {
		buf, _ := openai.RelayBuffered(current.Body, a.maxBytes())
		_, _ = io.Copy(io.Discard, current.Body)
		_ = current.Body.Close()
		current.Body = io.NopCloser(bytes.NewReader(buf))

		var next []byte
		var ok bool
		switch {
		case IsInvalidReasoningError(buf):
			next, ok = StripReasoning(currentBody)
		case IsResponsesToolOutputError(buf):
			next, ok = FlattenToolHistory(currentBody)
			if ok {
				flattened = true
			}
		}
		if !ok {
			break
		}

		retryReq := orig.Clone(ctx)
		retryReq.Body = io.NopCloser(bytes.NewReader(next))
		retryReq.ContentLength = int64(len(next))
		retryReq.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(next)), nil
		}

		retryResp, err := a.pool.Client(u).Do(retryReq)
		if err != nil {
			a.logger.Warn("opencode: refusal retry failed", "upstream", u.Name, "error", err)
			break
		}
		a.logger.Info("opencode: upstream refused part of the request, retried without it",
			"upstream", u.Name, "status", retryResp.StatusCode)
		current = retryResp
		currentBody = next
	}
	return current, flattened
}

func (a *Adapter) attempt(ctx context.Context, u *domain.Upstream, req ports.ForwardRequest, t *domain.Target, body []byte, w http.ResponseWriter) attemptResult {
	if a.pool == nil {
		return attemptResult{err: errors.New("opencode adapter: nil client pool")}
	}

	// The endpoint stays pinned by protocol, but Zen accepts a credential:
	// without one it is the anonymous `public` free tier, with one the paid
	// model request is authenticated as that account. `opencode-go` has no
	// keyless fallback (Forward fails closed before reaching here).
	secret := a.resolveSecret(u, t)
	isFree := false
	if u.Protocol == domain.ProtocolOpenCode && (secret == "" || strings.EqualFold(secret, "public")) {
		secret = "public"
		isFree = true
	}

	targetModel := t.UpstreamModel
	if targetModel == "" {
		targetModel = gjson.GetBytes(body, "model").String()
	}
	if isFree {
		targetModel = MapFreeModel(targetModel)
	}

	isResponses := IsResponsesModel(targetModel)
	isMessages := IsMessagesModel(targetModel)
	endpoint := buildEndpointURL(u, isResponses, isMessages)

	var outboundBody []byte
	if isResponses {
		transformed, err := TransformChatToResponses(body, targetModel, isFree)
		if err != nil {
			return attemptResult{err: fmt.Errorf("opencode: transform to responses: %w", err)}
		}
		outboundBody = transformed
	} else if isMessages {
		transformed, err := anthropic.TranslateOpenAIToAnthropic(body, targetModel)
		if err != nil {
			return attemptResult{err: fmt.Errorf("opencode: transform to messages: %w", err)}
		}
		outboundBody = transformed
	} else {
		// Standard chat completions: rewrite model if necessary, sanitize tools and reasoning
		out := body
		if targetModel != "" {
			out, _ = sjson.SetBytes(out, "model", targetModel)
		}
		out, _ = SanitizeTools(out)
		out, _ = NormalizeReasoning(out)
		out, _ = NormalizeToolMessages(out)
		out, _ = NormalizeInputItems(out)
		if isFree {
			out = EnforceFreeSessionPayload(out)
		}
		outboundBody = out
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(outboundBody))
	if err != nil {
		return attemptResult{err: err}
	}

	// Session resolution & headers
	tenant := ""
	if ten := httpx.TenantFrom(ctx); ten != nil {
		tenant = ten.Name
	}
	reqID := httpx.RequestIDFrom(ctx)
	clientHeaders := make(http.Header)
	for k, vv := range req.Headers {
		for _, v := range vv {
			clientHeaders.Add(k, v)
		}
	}

	sessionID := ResolveSessionID(clientHeaders, tenant, reqID)

	httpReq.Header.Set("Content-Type", "application/json")
	if req.Stream || (isFree && !isMessages) {
		httpReq.Header.Set("Accept", "text/event-stream")
	} else {
		httpReq.Header.Set("Accept", "*/*")
	}

	httpReq.Header.Set("anthropic-version", "2023-06-01")
	ApplySessionHeaders(httpReq.Header, sessionID)
	httpReq.Header.Set(HeaderRequest, ResolveRequestID(clientHeaders))

	projVal := clientHeaders.Get(HeaderProject)
	if projVal == "" {
		projVal = "global"
	}
	httpReq.Header.Set(HeaderProject, projVal)

	clientVal := clientHeaders.Get(HeaderClient)
	if clientVal == "" {
		clientVal = "desktop"
	}
	httpReq.Header.Set(HeaderClient, clientVal)

	if isFree {
		httpReq.Header.Set("Authorization", "Bearer public")
	} else {
		httpReq.Header.Set("Authorization", "Bearer "+secret)
	}

	// The free-tier gate anchors its User-Agent regex at the END of the value, so
	// a client UA is only forwarded when it already satisfies that shape — a
	// plausible-looking but non-conforming UA ("opencode/1.2 (linux)", a
	// browser string) is replaced by the canonical one instead of being relayed
	// into a 403.
	ua := OpenCodeUserAgent
	if clientUA := clientHeaders.Get("User-Agent"); upstream.IsOpenCodeUserAgent(clientUA) {
		ua = strings.TrimSpace(clientUA)
	}
	httpReq.Header.Set("User-Agent", ua)

	if reqID != "" && !isFree {
		httpReq.Header.Set("X-Request-Id", reqID)
	}

	resp, err := a.pool.Client(u).Do(httpReq)
	if err != nil {
		return attemptResult{err: err}
	}

	// The reasoning field is refused in two different ways, and the client can act
	// on neither. The free tier validates it against a schema its own backend does
	// not always honour: a request accepted on one attempt comes back as
	// `400 [invalid_reasoning]` on the next. A model whose schema has no reasoning
	// member at all (`glm-*`) rejects it outright with `[unknown_parameter] ...
	// json: unknown field "reasoning"`. In both cases the thinking level is a hint,
	// not a requirement, so the request is re-sent once without the reasoning
	// fields and the answer arrives either way. A 400 is refused before
	// generation, so the second attempt costs no tokens.
	flattenedToolHistory := false
	if resp.StatusCode == http.StatusBadRequest {
		resp, flattenedToolHistory = a.retryOnRefusal(ctx, u, httpReq, resp, outboundBody)
	}

	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= 400 {
		buf, _ := openai.RelayBuffered(resp.Body, a.maxBytes())
		if isMessages {
			outStatus, outBody := anthropic.TranslateAnthropicError(resp.StatusCode, buf)
			return attemptResult{
				status:  outStatus,
				headers: resp.Header.Clone(),
				body:    outBody,
				err:     &openai.ErrUpstream{Status: outStatus, Body: outBody, Header: resp.Header.Clone()},
			}
		}
		return attemptResult{
			status:  resp.StatusCode,
			headers: resp.Header.Clone(),
			body:    buf,
			err:     &openai.ErrUpstream{Status: resp.StatusCode, Body: buf, Header: resp.Header.Clone()},
		}
	}

	// Transparent decompression if upstream sent gzip or flate
	reader := resp.Body

	publicModel := gjson.GetBytes(body, "model").String()
	if publicModel == "" {
		publicModel = targetModel
	}

	if isResponses {
		if req.Stream {
			written, rErr := a.relayResponsesStream(ctx, w, reader, publicModel)
			return attemptResult{
				status:   resp.StatusCode,
				headers:  resp.Header.Clone(),
				streamed: written > 0,
				err:      rErr,
			}
		}

		aggregated, aErr := a.aggregateResponsesStream(ctx, reader, publicModel)
		if aErr != nil {
			return attemptResult{status: http.StatusInternalServerError, err: aErr}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(aggregated)
		return attemptResult{
			status:   http.StatusOK,
			headers:  resp.Header.Clone(),
			streamed: true,
		}
	}

	if isMessages {
		if req.Stream {
			written, rErr := a.relayAnthropicSSE(ctx, w, reader, publicModel)
			return attemptResult{
				status:   resp.StatusCode,
				headers:  resp.Header.Clone(),
				streamed: written > 0,
				err:      rErr,
			}
		}

		buf, rErr := io.ReadAll(reader)
		if rErr != nil {
			return attemptResult{status: http.StatusInternalServerError, err: rErr}
		}
		openAIResp, tErr := anthropic.TranslateAnthropicToOpenAI(buf, publicModel)
		if tErr != nil {
			return attemptResult{status: http.StatusInternalServerError, err: tErr}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(openAIResp)
		return attemptResult{
			status:   http.StatusOK,
			headers:  resp.Header.Clone(),
			streamed: true,
		}
	}

	// Standard chat completions relay. A reply that comes back in the
	// flattened textual tool-call format instead of native `tool_calls` must
	// be converted before the client sees it: an agent reads the text as a
	// final answer and stops mid-task. That happens after a flattened retry
	// (the model imitates the replayed history) and, on the streaming route,
	// for the backends known to emit the text format directly, so those
	// replies are buffered whole — the format cannot be told from prose
	// until the reply ends. Non-streaming replies are already buffered, so
	// the conversion there costs nothing and applies to every model.
	if req.Stream {
		if flattenedToolHistory || MayEmitTextToolCalls(targetModel) {
			return a.relayChatWithTextToolRescue(ctx, w, resp, publicModel, outboundBody)
		}
		written, sErr := openai.RelaySSE(ctx, w, resp.Body, a.cfg.IdleTimeout)
		return attemptResult{
			status:   resp.StatusCode,
			headers:  resp.Header.Clone(),
			streamed: written > 0,
			err:      sErr,
		}
	}

	if isFree && strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		aggregated, aErr := a.aggregateChatSSE(ctx, resp.Body, publicModel)
		if aErr != nil {
			return attemptResult{status: http.StatusInternalServerError, err: aErr}
		}
		aggregated = rewriteTextToolCallsJSON(aggregated, outboundBody, publicModel)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(aggregated)
		return attemptResult{
			status:   http.StatusOK,
			headers:  resp.Header.Clone(),
			streamed: true,
		}
	}

	buf, rErr := openai.RelayBuffered(reader, a.maxBytes())
	if rErr != nil {
		return attemptResult{status: resp.StatusCode, err: rErr}
	}
	buf = rewriteTextToolCallsJSON(buf, outboundBody, publicModel)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf)
	return attemptResult{
		status:   resp.StatusCode,
		headers:  resp.Header.Clone(),
		streamed: true,
	}
}

// responsesToolAdded holds tool declaration from response.output_item.added.
type responsesToolAdded struct {
	ItemID string
	CallID string
	Name   string
}

// responsesToolDelta holds streamed tool arguments from response.function_call_arguments.delta.
type responsesToolDelta struct {
	ItemID    string
	ArgsDelta string
}

// responsesToolDone holds finished tool call info from response.output_item.done.
type responsesToolDone struct {
	ItemID string
	CallID string
	Name   string
	Args   string
}

// Normalized Responses API event for SSE streaming
type responsesEvent struct {
	Delta     string
	Reasoning string
	ToolAdded *responsesToolAdded
	ToolDelta *responsesToolDelta
	ToolDone  *responsesToolDone
	Error     string
	Done      bool
	InputTok  int
	OutputTok int
}

func parseResponsesEvent(eventType string, data []byte) (responsesEvent, bool) {
	if !gjson.ValidBytes(data) {
		return responsesEvent{}, false
	}
	root := gjson.ParseBytes(data)
	typ := eventType
	if typ == "" {
		typ = root.Get("type").String()
	}

	switch typ {
	case "response.output_text.delta":
		d := root.Get("delta").String()
		if d == "" {
			return responsesEvent{}, false
		}
		return responsesEvent{Delta: d}, true

	case "response.reasoning_summary_text.delta":
		d := root.Get("delta").String()
		if d == "" {
			return responsesEvent{}, false
		}
		return responsesEvent{Reasoning: d}, true

	case "response.output_item.added":
		itemType := root.Get("item.type").String()
		if itemType == "function_call" || itemType == "custom_tool_call" {
			callID := root.Get("item.call_id").String()
			if callID == "" {
				callID = root.Get("item.id").String()
			}
			itemID := root.Get("item.id").String()
			if itemID == "" {
				itemID = root.Get("item_id").String()
			}
			name := root.Get("item.name").String()
			return responsesEvent{
				ToolAdded: &responsesToolAdded{
					ItemID: itemID,
					CallID: callID,
					Name:   name,
				},
			}, true
		}

	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		itemID := root.Get("item_id").String()
		delta := root.Get("delta").String()
		if delta == "" {
			return responsesEvent{}, false
		}
		return responsesEvent{
			ToolDelta: &responsesToolDelta{
				ItemID:    itemID,
				ArgsDelta: delta,
			},
		}, true

	case "response.output_item.done":
		itemType := root.Get("item.type").String()
		if itemType == "function_call" || itemType == "custom_tool_call" {
			callID := root.Get("item.call_id").String()
			if callID == "" {
				callID = root.Get("item.id").String()
			}
			itemID := root.Get("item.id").String()
			if itemID == "" {
				itemID = root.Get("item_id").String()
			}
			name := root.Get("item.name").String()
			args := root.Get("item.arguments").String()
			return responsesEvent{
				ToolDone: &responsesToolDone{
					ItemID: itemID,
					CallID: callID,
					Name:   name,
					Args:   args,
				},
			}, true
		}

	case "response.completed", "response.done", "response.incomplete":
		ev := responsesEvent{Done: true}
		if u := root.Get("response.usage"); u.Exists() {
			in := int(u.Get("input_tokens").Int())
			if in == 0 {
				in = int(u.Get("prompt_tokens").Int())
			}
			out := int(u.Get("output_tokens").Int())
			if out == 0 {
				out = int(u.Get("completion_tokens").Int())
			}
			ev.InputTok = in
			ev.OutputTok = out
		}
		return ev, true

	case "response.failed", "error":
		errMsg := root.Get("response.error.message").String()
		if errMsg == "" {
			errMsg = root.Get("message").String()
		}
		if errMsg == "" {
			errMsg = "opencode upstream error"
		}
		return responsesEvent{Error: errMsg, Done: true}, true
	}

	return responsesEvent{}, false
}

func scanSSE(ctx context.Context, body io.Reader, fn func(ev responsesEvent) (bool, error)) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 8<<20)

	var eventType string
	var dataBuf strings.Builder

	dispatch := func() (bool, error) {
		if dataBuf.Len() == 0 {
			eventType = ""
			return false, nil
		}
		data := strings.TrimSpace(dataBuf.String())
		dataBuf.Reset()
		et := eventType
		eventType = ""
		if data == "" || data == "[DONE]" {
			return false, nil
		}
		ev, ok := parseResponsesEvent(et, []byte(data))
		if !ok {
			return false, nil
		}
		return fn(ev)
	}

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := scanner.Text()
		if line == "" {
			stop, err := dispatch()
			if err != nil || stop {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			eventType = strings.TrimSpace(line[len("event:"):])
			continue
		}
		if strings.HasPrefix(line, "data:") {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimSpace(line[len("data:"):]))
			continue
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	_, err := dispatch()
	return err
}

func (a *Adapter) relayResponsesStream(ctx context.Context, w http.ResponseWriter, body io.Reader, publicModel string) (int64, error) {
	f, _ := w.(flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if f != nil {
		f.Flush()
	}

	id := "chatcmpl-opencode-" + GenerateRequestID()
	created := time.Now().Unix()
	var written int64

	writeChunk := func(delta map[string]any, finish string, inTok, outTok int) error {
		chunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   publicModel,
			"choices": []map[string]any{
				{
					"index":         0,
					"delta":         delta,
					"finish_reason": nil,
				},
			},
		}
		if finish != "" {
			chunk["choices"].([]map[string]any)[0]["finish_reason"] = finish
		}
		if inTok > 0 || outTok > 0 {
			chunk["usage"] = map[string]int{
				"prompt_tokens":     inTok,
				"completion_tokens": outTok,
				"total_tokens":      inTok + outTok,
			}
		}
		raw, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		n, werr := io.WriteString(w, "data: "+string(raw)+"\n\n")
		written += int64(n)
		if f != nil {
			f.Flush()
		}
		return werr
	}

	// Initial role chunk
	if err := writeChunk(map[string]any{"role": "assistant"}, "", 0, 0); err != nil {
		return written, err
	}

	var finalIn, finalOut int
	var writeErr error
	var hasToolCalls bool

	itemToToolIndex := make(map[string]int)
	toolArgsEmitted := make(map[int]bool)
	nextToolIndex := 0

	scanErr := scanSSE(ctx, body, func(ev responsesEvent) (bool, error) {
		switch {
		case ev.Error != "":
			_ = writeChunk(map[string]any{"content": "[Error: " + ev.Error + "]"}, "", 0, 0)
			return true, nil
		case ev.Reasoning != "":
			if err := writeChunk(map[string]any{"reasoning_content": ev.Reasoning}, "", 0, 0); err != nil {
				writeErr = err
				return true, err
			}
		case ev.Delta != "":
			if err := writeChunk(map[string]any{"content": ev.Delta}, "", 0, 0); err != nil {
				writeErr = err
				return true, err
			}
		case ev.ToolAdded != nil:
			hasToolCalls = true
			key := ev.ToolAdded.ItemID
			if key == "" {
				key = ev.ToolAdded.CallID
			}
			idx, exists := itemToToolIndex[key]
			if !exists {
				idx = nextToolIndex
				nextToolIndex++
				if ev.ToolAdded.ItemID != "" {
					itemToToolIndex[ev.ToolAdded.ItemID] = idx
				}
				if ev.ToolAdded.CallID != "" {
					itemToToolIndex[ev.ToolAdded.CallID] = idx
				}
			}
			tcChunk := map[string]any{
				"index": idx,
				"id":    ev.ToolAdded.CallID,
				"type":  "function",
				"function": map[string]any{
					"name":      ev.ToolAdded.Name,
					"arguments": "",
				},
			}
			if err := writeChunk(map[string]any{"tool_calls": []any{tcChunk}}, "", 0, 0); err != nil {
				writeErr = err
				return true, err
			}

		case ev.ToolDelta != nil:
			hasToolCalls = true
			idx, exists := itemToToolIndex[ev.ToolDelta.ItemID]
			if !exists {
				idx = 0
			}
			toolArgsEmitted[idx] = true
			tcChunk := map[string]any{
				"index": idx,
				"function": map[string]any{
					"arguments": ev.ToolDelta.ArgsDelta,
				},
			}
			if err := writeChunk(map[string]any{"tool_calls": []any{tcChunk}}, "", 0, 0); err != nil {
				writeErr = err
				return true, err
			}

		case ev.ToolDone != nil:
			hasToolCalls = true
			key := ev.ToolDone.ItemID
			if key == "" {
				key = ev.ToolDone.CallID
			}
			idx, exists := itemToToolIndex[key]
			if !exists {
				idx = nextToolIndex
				nextToolIndex++
				if ev.ToolDone.ItemID != "" {
					itemToToolIndex[ev.ToolDone.ItemID] = idx
				}
				if ev.ToolDone.CallID != "" {
					itemToToolIndex[ev.ToolDone.CallID] = idx
				}
				// Tool declaration wasn't previously emitted, emit full declaration now
				tcChunk := map[string]any{
					"index": idx,
					"id":    ev.ToolDone.CallID,
					"type":  "function",
					"function": map[string]any{
						"name":      ev.ToolDone.Name,
						"arguments": ev.ToolDone.Args,
					},
				}
				toolArgsEmitted[idx] = true
				if err := writeChunk(map[string]any{"tool_calls": []any{tcChunk}}, "", 0, 0); err != nil {
					writeErr = err
					return true, err
				}
			} else if !toolArgsEmitted[idx] && ev.ToolDone.Args != "" {
				// Tool declaration was emitted but argument deltas were not; emit full arguments
				toolArgsEmitted[idx] = true
				tcChunk := map[string]any{
					"index": idx,
					"function": map[string]any{
						"arguments": ev.ToolDone.Args,
					},
				}
				if err := writeChunk(map[string]any{"tool_calls": []any{tcChunk}}, "", 0, 0); err != nil {
					writeErr = err
					return true, err
				}
			}
		}
		if ev.Done {
			finalIn = ev.InputTok
			finalOut = ev.OutputTok
			return true, nil
		}
		return false, nil
	})

	if writeErr != nil {
		return written, writeErr
	}
	if scanErr != nil {
		return written, scanErr
	}

	finishReason := "stop"
	if hasToolCalls {
		finishReason = "tool_calls"
	}
	// Terminal stop chunk + [DONE]
	if err := writeChunk(map[string]any{}, finishReason, finalIn, finalOut); err != nil {
		return written, err
	}
	n, werr := io.WriteString(w, "data: [DONE]\n\n")
	written += int64(n)
	if f != nil {
		f.Flush()
	}
	return written, werr
}

func (a *Adapter) aggregateResponsesStream(ctx context.Context, body io.Reader, publicModel string) ([]byte, error) {
	id := "chatcmpl-opencode-" + GenerateRequestID()
	created := time.Now().Unix()

	var content strings.Builder
	var reasoning strings.Builder
	var toolCalls []map[string]any
	var inTok, outTok int
	var upstreamErr string

	err := scanSSE(ctx, body, func(ev responsesEvent) (bool, error) {
		switch {
		case ev.Error != "":
			upstreamErr = ev.Error
			return true, nil
		case ev.Reasoning != "":
			reasoning.WriteString(ev.Reasoning)
		case ev.Delta != "":
			content.WriteString(ev.Delta)
		case ev.ToolDone != nil:
			toolCalls = append(toolCalls, map[string]any{
				"id":   ev.ToolDone.CallID,
				"type": "function",
				"function": map[string]any{
					"name":      ev.ToolDone.Name,
					"arguments": ev.ToolDone.Args,
				},
			})
		}
		if ev.Done {
			inTok = ev.InputTok
			outTok = ev.OutputTok
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	if upstreamErr != "" {
		return nil, fmt.Errorf("opencode upstream error: %s", upstreamErr)
	}

	msg := map[string]any{
		"role":    "assistant",
		"content": content.String(),
	}
	if reasoning.Len() > 0 {
		msg["reasoning_content"] = reasoning.String()
	}
	finishReason := "stop"
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
		finishReason = "tool_calls"
	}

	respObj := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   publicModel,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       msg,
				"finish_reason": finishReason,
			},
		},
		"usage": map[string]int{
			"prompt_tokens":     inTok,
			"completion_tokens": outTok,
			"total_tokens":      inTok + outTok,
		},
	}

	return json.Marshal(respObj)
}

// chatToolCall is one native tool call in a Chat Completions message.
type chatToolCall struct {
	ID        string
	Type      string
	Name      string
	Arguments string
}

// parsedChatCompletion is the slice of a chat completion the textual
// tool-call rescue needs: the visible answer, any native tool calls, and the
// usage the final streaming chunk carries.
type parsedChatCompletion struct {
	ID              string
	Created         int64
	Model           string
	Content         string
	Reasoning       string
	Finish          string
	ToolCalls       []chatToolCall
	UsagePrompt     int
	UsageCompletion int
	UsageTotal      int
}

func parseChatCompletionJSON(raw []byte, publicModel string) (parsedChatCompletion, bool) {
	if !gjson.ValidBytes(raw) {
		return parsedChatCompletion{}, false
	}
	root := gjson.ParseBytes(raw)
	choices := root.Get("choices")
	if !choices.IsArray() || len(choices.Array()) == 0 {
		return parsedChatCompletion{}, false
	}
	comp := parsedChatCompletion{
		ID:      root.Get("id").String(),
		Created: root.Get("created").Int(),
		Model:   root.Get("model").String(),
		Finish:  choices.Array()[0].Get("finish_reason").String(),
	}
	if comp.Model == "" {
		comp.Model = publicModel
	}
	msg := choices.Array()[0].Get("message")
	comp.Content = toolContentText(msg.Get("content"))
	if reasoning := msg.Get("reasoning_content"); reasoning.Type == gjson.String {
		comp.Reasoning = reasoning.String()
	}
	for _, tc := range msg.Get("tool_calls").Array() {
		args := tc.Get("function.arguments")
		argText := args.String()
		if args.Exists() && args.Type != gjson.String {
			argText = args.Raw
		}
		comp.ToolCalls = append(comp.ToolCalls, chatToolCall{
			ID:        tc.Get("id").String(),
			Type:      tc.Get("type").String(),
			Name:      tc.Get("function.name").String(),
			Arguments: argText,
		})
	}
	if usage := root.Get("usage"); usage.Exists() {
		comp.UsagePrompt = int(usage.Get("prompt_tokens").Int())
		if comp.UsagePrompt == 0 {
			comp.UsagePrompt = int(usage.Get("input_tokens").Int())
		}
		comp.UsageCompletion = int(usage.Get("completion_tokens").Int())
		if comp.UsageCompletion == 0 {
			comp.UsageCompletion = int(usage.Get("output_tokens").Int())
		}
		comp.UsageTotal = int(usage.Get("total_tokens").Int())
	}
	return comp, true
}

func marshalChatCompletion(comp *parsedChatCompletion, publicModel string) []byte {
	id := comp.ID
	if id == "" {
		id = "chatcmpl-opencode-" + GenerateRequestID()
	}
	created := comp.Created
	if created == 0 {
		created = time.Now().Unix()
	}
	model := comp.Model
	if model == "" {
		model = publicModel
	}
	finish := comp.Finish
	if len(comp.ToolCalls) > 0 {
		finish = "tool_calls"
	} else if finish == "" {
		finish = "stop"
	}
	msg := map[string]any{
		"role":    "assistant",
		"content": comp.Content,
	}
	if comp.Reasoning != "" {
		msg["reasoning_content"] = comp.Reasoning
	}
	if len(comp.ToolCalls) > 0 {
		msg["tool_calls"] = chatToolCallsWire(comp.ToolCalls)
	}
	respObj := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       msg,
				"finish_reason": finish,
			},
		},
	}
	if comp.UsagePrompt > 0 || comp.UsageCompletion > 0 || comp.UsageTotal > 0 {
		total := comp.UsageTotal
		if total == 0 {
			total = comp.UsagePrompt + comp.UsageCompletion
		}
		respObj["usage"] = map[string]int{
			"prompt_tokens":     comp.UsagePrompt,
			"completion_tokens": comp.UsageCompletion,
			"total_tokens":      total,
		}
	}
	raw, _ := json.Marshal(respObj)
	return raw
}

func chatToolCallsWire(calls []chatToolCall) []map[string]any {
	wire := make([]map[string]any, 0, len(calls))
	for _, call := range calls {
		typ := call.Type
		if typ == "" {
			typ = "function"
		}
		args := call.Arguments
		if args == "" {
			args = "{}"
		}
		wire = append(wire, map[string]any{
			"id":   call.ID,
			"type": typ,
			"function": map[string]any{
				"name":      call.Name,
				"arguments": args,
			},
		})
	}
	return wire
}

// applyTextToolCallRescue converts a reply written in the flattened textual
// tool-call format into native tool calls, in place. It is a no-op — leaving
// the reply exactly as upstream sent it — when the reply already carries
// native tool calls, when no call is recognized, or when a recognized name
// is not a tool the client defined.
func applyTextToolCallRescue(comp *parsedChatCompletion, clientBody []byte) bool {
	if comp == nil || len(comp.ToolCalls) > 0 {
		return false
	}
	prose, calls, ok := ParseTextToolCalls(comp.Content, RequestToolNames(clientBody))
	if !ok {
		return false
	}
	comp.Content = prose
	comp.Finish = "tool_calls"
	comp.ToolCalls = nil
	for _, call := range calls {
		comp.ToolCalls = append(comp.ToolCalls, chatToolCall{
			ID:        "call_" + strings.TrimPrefix(GenerateRequestID(), "msg_"),
			Type:      "function",
			Name:      call.Name,
			Arguments: call.Arguments,
		})
	}
	return true
}

// rewriteTextToolCallsJSON applies the textual tool-call rescue to a buffered
// JSON chat completion. A body it cannot parse, or parses without a
// recognized textual call, is returned byte-identical.
func rewriteTextToolCallsJSON(raw, clientBody []byte, publicModel string) []byte {
	comp, ok := parseChatCompletionJSON(raw, publicModel)
	if !ok || !applyTextToolCallRescue(&comp, clientBody) {
		return raw
	}
	return marshalChatCompletion(&comp, publicModel)
}

// writeChatCompletionAsSSE renders a parsed chat completion as a streaming
// response: prose (if any) as content chunks, then each tool call as one
// complete chunk an agent client can execute on `[DONE]`.
func writeChatCompletionAsSSE(w http.ResponseWriter, comp *parsedChatCompletion, publicModel string) (int64, error) {
	f, _ := w.(flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if f != nil {
		f.Flush()
	}

	id := comp.ID
	if id == "" {
		id = "chatcmpl-opencode-" + GenerateRequestID()
	}
	created := comp.Created
	if created == 0 {
		created = time.Now().Unix()
	}
	model := comp.Model
	if model == "" {
		model = publicModel
	}

	var written int64
	writeChunk := func(delta map[string]any, finish string, withUsage bool) error {
		chunk := map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{
				{
					"index":         0,
					"delta":         delta,
					"finish_reason": nil,
				},
			},
		}
		if finish != "" {
			chunk["choices"].([]map[string]any)[0]["finish_reason"] = finish
		}
		if withUsage && (comp.UsagePrompt > 0 || comp.UsageCompletion > 0 || comp.UsageTotal > 0) {
			total := comp.UsageTotal
			if total == 0 {
				total = comp.UsagePrompt + comp.UsageCompletion
			}
			chunk["usage"] = map[string]int{
				"prompt_tokens":     comp.UsagePrompt,
				"completion_tokens": comp.UsageCompletion,
				"total_tokens":      total,
			}
		}
		raw, err := json.Marshal(chunk)
		if err != nil {
			return err
		}
		n, werr := io.WriteString(w, "data: "+string(raw)+"\n\n")
		written += int64(n)
		if f != nil {
			f.Flush()
		}
		return werr
	}

	if err := writeChunk(map[string]any{"role": "assistant"}, "", false); err != nil {
		return written, err
	}
	if comp.Reasoning != "" {
		if err := writeChunk(map[string]any{"reasoning_content": comp.Reasoning}, "", false); err != nil {
			return written, err
		}
	}
	if comp.Content != "" {
		if err := writeChunk(map[string]any{"content": comp.Content}, "", false); err != nil {
			return written, err
		}
	}
	for i, call := range comp.ToolCalls {
		args := call.Arguments
		if args == "" {
			args = "{}"
		}
		typ := call.Type
		if typ == "" {
			typ = "function"
		}
		tcChunk := map[string]any{
			"index": i,
			"id":    call.ID,
			"type":  typ,
			"function": map[string]any{
				"name":      call.Name,
				"arguments": args,
			},
		}
		if err := writeChunk(map[string]any{"tool_calls": []any{tcChunk}}, "", false); err != nil {
			return written, err
		}
	}
	finish := comp.Finish
	if len(comp.ToolCalls) > 0 {
		finish = "tool_calls"
	} else if finish == "" {
		finish = "stop"
	}
	if err := writeChunk(map[string]any{}, finish, true); err != nil {
		return written, err
	}
	n, werr := io.WriteString(w, "data: [DONE]\n\n")
	written += int64(n)
	if f != nil {
		f.Flush()
	}
	return written, werr
}

// relayChatWithTextToolRescue buffers a streaming chat reply whole,
// aggregates it, converts any textual tool call in it to a native one, and
// renders the result as a fresh stream. Buffering is the price of the
// rescue: a textual call is indistinguishable from prose that merely
// mentions the format until the reply is complete, and relaying the first
// tokens verbatim would commit the text to the client.
func (a *Adapter) relayChatWithTextToolRescue(ctx context.Context, w http.ResponseWriter, resp *http.Response, publicModel string, clientBody []byte) attemptResult {
	var raw []byte
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		aggregated, aErr := a.aggregateChatSSE(ctx, resp.Body, publicModel)
		if aErr != nil {
			return attemptResult{status: http.StatusInternalServerError, err: aErr}
		}
		raw = aggregated
	} else {
		buf, rErr := openai.RelayBuffered(resp.Body, a.maxBytes())
		if rErr != nil {
			return attemptResult{status: resp.StatusCode, err: rErr}
		}
		raw = buf
	}

	comp, ok := parseChatCompletionJSON(raw, publicModel)
	if !ok {
		// Not a completion this adapter can parse; replay it untouched
		// rather than synthesizing an empty answer over the upstream's.
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("Connection", "keep-alive")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		n, werr := w.Write(raw)
		if f, ok := w.(flusher); ok {
			f.Flush()
		}
		return attemptResult{status: http.StatusOK, headers: resp.Header.Clone(), streamed: n > 0, err: werr}
	}

	applyTextToolCallRescue(&comp, clientBody)
	written, wErr := writeChatCompletionAsSSE(w, &comp, publicModel)
	return attemptResult{
		status:   resp.StatusCode,
		headers:  resp.Header.Clone(),
		streamed: written > 0,
		err:      wErr,
	}
}

func (a *Adapter) aggregateChatSSE(ctx context.Context, body io.Reader, publicModel string) ([]byte, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 8<<20)

	var id string
	var created int64
	var content strings.Builder
	var reasoning strings.Builder
	var finishReason string
	var usage map[string]any
	// Native tool calls stream as indexed fragments (id/name once, then
	// argument deltas). They must survive aggregation: dropping them here
	// turned a tool invocation into a content-only answer with a
	// `tool_calls` finish reason and nothing for the agent to execute.
	toolByIndex := make(map[int]*chatToolCall)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		if !gjson.Valid(data) {
			continue
		}
		parsed := gjson.Parse(data)
		if parsed.Get("error").Exists() {
			return nil, fmt.Errorf("opencode upstream error: %s", parsed.Get("error.message").String())
		}
		if id == "" {
			id = parsed.Get("id").String()
		}
		if created == 0 {
			created = parsed.Get("created").Int()
		}
		if u := parsed.Get("usage"); u.Exists() {
			usage = map[string]any{
				"prompt_tokens":     u.Get("prompt_tokens").Int(),
				"completion_tokens": u.Get("completion_tokens").Int(),
				"total_tokens":      u.Get("total_tokens").Int(),
			}
		}
		choices := parsed.Get("choices").Array()
		if len(choices) > 0 {
			c0 := choices[0]
			if delta := c0.Get("delta"); delta.Exists() {
				if text := delta.Get("content").String(); text != "" {
					content.WriteString(text)
				}
				if rText := delta.Get("reasoning_content").String(); rText != "" {
					reasoning.WriteString(rText)
				}
				for pos, tc := range delta.Get("tool_calls").Array() {
					idx := pos
					if iv := tc.Get("index"); iv.Exists() {
						idx = int(iv.Int())
					}
					cur, exists := toolByIndex[idx]
					if !exists {
						cur = &chatToolCall{Type: "function"}
						toolByIndex[idx] = cur
					}
					if callID := tc.Get("id").String(); callID != "" {
						cur.ID = callID
					}
					if typ := tc.Get("type").String(); typ != "" {
						cur.Type = typ
					}
					if name := tc.Get("function.name").String(); name != "" {
						cur.Name = name
					}
					cur.Arguments += tc.Get("function.arguments").String()
				}
			}
			if fr := c0.Get("finish_reason").String(); fr != "" {
				finishReason = fr
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if id == "" {
		id = "chatcmpl-opencode-" + GenerateRequestID()
	}
	if created == 0 {
		created = time.Now().Unix()
	}
	if finishReason == "" {
		finishReason = "stop"
	}
	if len(toolByIndex) > 0 && finishReason == "stop" {
		finishReason = "tool_calls"
	}

	msg := map[string]any{
		"role":    "assistant",
		"content": content.String(),
	}
	if reasoning.Len() > 0 {
		msg["reasoning_content"] = reasoning.String()
	}
	if len(toolByIndex) > 0 {
		indexes := make([]int, 0, len(toolByIndex))
		for idx := range toolByIndex {
			indexes = append(indexes, idx)
		}
		sort.Ints(indexes)
		calls := make([]chatToolCall, 0, len(indexes))
		for _, idx := range indexes {
			calls = append(calls, *toolByIndex[idx])
		}
		msg["tool_calls"] = chatToolCallsWire(calls)
	}

	respObj := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   publicModel,
		"choices": []map[string]any{
			{
				"index":         0,
				"message":       msg,
				"finish_reason": finishReason,
			},
		},
	}
	if usage != nil {
		respObj["usage"] = usage
	}

	return json.Marshal(respObj)
}

func (a *Adapter) relayAnthropicSSE(ctx context.Context, w http.ResponseWriter, body io.Reader, publicModel string) (int64, error) {
	f, _ := w.(flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if f != nil {
		f.Flush()
	}

	scanner := bufio.NewScanner(body)
	var written int64
	var currentEvent string
	var msgID string

	// A malformed upstream chunk must not become one log line per chunk. A bad
	// stream would otherwise emit a warning at token rate, and because each
	// message embeds the upstream's own text, every one would open its own log
	// group. Count them and report once, when the stream ends.
	var (
		translateErrs int
		firstErr      error
	)
	defer func() {
		if translateErrs > 0 && a.logger != nil {
			a.logger.Warn("opencode chunk translation failed; affected chunks were dropped",
				"errors", translateErrs, "err", firstErr)
		}
	}()

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return written, ctx.Err()
		default:
		}

		line := scanner.Text()
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			chunk, isDone, err := anthropic.TranslateAnthropicChunkToOpenAI(currentEvent, []byte(dataStr), publicModel, &msgID)
			if err != nil {
				translateErrs++
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if isDone {
				n, werr := io.WriteString(w, "data: [DONE]\n\n")
				written += int64(n)
				if werr != nil {
					return written, werr
				}
				if f != nil {
					f.Flush()
				}
				continue
			}
			if len(chunk) > 0 {
				n, werr := io.WriteString(w, "data: "+string(chunk)+"\n\n")
				written += int64(n)
				if werr != nil {
					return written, werr
				}
				if f != nil {
					f.Flush()
				}
			}
		}
	}
	return written, scanner.Err()
}
