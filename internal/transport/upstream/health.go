// Package upstream owns outbound HTTP: connection pool, circuit breakers,
// and background active health checking across upstream hosts.
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/dickymuliafiqri/firefly/internal/domain"
	"github.com/dickymuliafiqri/firefly/internal/ports"
	"github.com/dickymuliafiqri/firefly/internal/supervisor"
	"golang.org/x/sync/errgroup"
)

// Default health check tuning.
const (
	// DefaultHealthCheckInterval is the process-wide master switch default
	// (-health-check-interval). The per-upstream cadence lives in
	// domain.Upstream.HealthCheckIntervalMs and defaults to 5 minutes in
	// config.Build; this value is only the loop's idle re-check cadence.
	DefaultHealthCheckInterval    = 5 * time.Minute
	DefaultHealthCheckTimeout     = 3 * time.Second
	DefaultHealthCheckConcurrency = 10
	DefaultHealthCheckMethod      = http.MethodGet

	// healthSchedulePollCap bounds how long the single scheduler sleeps before
	// re-reading the snapshot, so an upstream added or given a shorter interval
	// by a hot reload is picked up without waiting out a 5-minute deadline.
	healthSchedulePollCap = 15 * time.Second
)

// HealthCheckConfig holds configuration parameters for the active health checker.
type HealthCheckConfig struct {
	// Interval bounds the scheduler's idle re-check and the master flag's
	// default; each upstream's actual cadence comes from its domain field.
	Interval time.Duration

	// Timeout is the maximum duration for an individual upstream probe.
	Timeout time.Duration

	// Concurrency is the maximum number of concurrent in-flight probes (via errgroup.SetLimit).
	Concurrency int

	// Method is the HTTP method to use for probing (GET or HEAD).
	Method string

	// Path is an optional path appended to the upstream BaseURL (e.g. "/healthz").
	Path string

	// Logger for structured diagnostics.
	Logger *slog.Logger
}

func (c HealthCheckConfig) withDefaults() HealthCheckConfig {
	if c.Interval <= 0 {
		c.Interval = DefaultHealthCheckInterval
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultHealthCheckTimeout
	}
	if c.Concurrency <= 0 {
		c.Concurrency = DefaultHealthCheckConcurrency
	}
	if c.Method == "" {
		c.Method = DefaultHealthCheckMethod
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}

// SnapshotProvider yields the current catalog snapshot for dynamic upstream discovery.
type SnapshotProvider interface {
	Current() *domain.CatalogSnapshot
}

// BreakerManager checks and records health probe outcomes for named upstreams.
type BreakerManager interface {
	Allow(name string) error
	Report(name string, ok bool)
}

// ClientProvider provides HTTP clients for upstreams.
type ClientProvider interface {
	Client(u *domain.Upstream) *http.Client
}

// healthSchedule is one upstream's next probe deadline and the interval that
// produced it. A changed interval re-arms the upstream immediately so a
// dashboard save shortening the cadence takes effect on the next scheduler tick.
type healthSchedule struct {
	due      time.Time
	interval time.Duration
}

// HealthChecker periodically and concurrently probes upstream hosts using errgroup
// with bounded concurrency, reporting status to circuit breakers. Probe outcomes
// on a selected key slot are routed through the shared key error policy
// (HandleKeyOutcome) so background failures advance ConsecutiveErrors toward the
// upstream's key_error_threshold and persist threshold actions via notifier.
type HealthChecker struct {
	cfg      HealthCheckConfig
	provider SnapshotProvider
	clients  ClientProvider
	breakers BreakerManager
	notifier ports.KeyActionNotifier
	logger   *slog.Logger
	// emitter reports probe outcomes. Nil means "report nothing", the default
	// every existing caller and test runs with.
	emitter EventEmitter

	// staticUpstreams is used when provider is nil (e.g. in targeted tests)
	staticUpstreams []*domain.Upstream
}

// SetEmitter installs the event emitter for probe outcomes. Passing nil
// restores the silent default.
func (h *HealthChecker) SetEmitter(e EventEmitter) {
	h.emitter = e
}

// NewHealthChecker constructs a HealthChecker. notifier may be nil (or a
// typed-nil) — threshold actions then stay in-memory only.
func NewHealthChecker(
	cfg HealthCheckConfig,
	provider SnapshotProvider,
	clients ClientProvider,
	breakers BreakerManager,
	notifier ports.KeyActionNotifier,
) *HealthChecker {
	cfg = cfg.withDefaults()
	return &HealthChecker{
		cfg:      cfg,
		provider: provider,
		clients:  clients,
		breakers: breakers,
		notifier: notifier,
		logger:   cfg.Logger,
	}
}

// NewHealthCheckerWithStaticUpstreams constructs a HealthChecker with a fixed list of upstreams (useful for testing).
func NewHealthCheckerWithStaticUpstreams(
	cfg HealthCheckConfig,
	upstreams []*domain.Upstream,
	clients ClientProvider,
	breakers BreakerManager,
	notifier ports.KeyActionNotifier,
) *HealthChecker {
	cfg = cfg.withDefaults()
	return &HealthChecker{
		cfg:             cfg,
		staticUpstreams: upstreams,
		clients:         clients,
		breakers:        breakers,
		notifier:        notifier,
		logger:          cfg.Logger,
	}
}

// intervalFor resolves an upstream's effective probe cadence. A snapshot
// produced by config.Build always carries the operator's resolved value (5m
// by default); 0 means this upstream opts out of background probing entirely.
// cfg.Interval is intentionally NOT a fallback here: doing so would re-enable
// an upstream the operator disabled by setting the field to 0.
func (h *HealthChecker) intervalFor(u *domain.Upstream) time.Duration {
	if u == nil || u.HealthCheckIntervalMs <= 0 {
		return 0
	}
	return time.Duration(u.HealthCheckIntervalMs) * time.Millisecond
}

// Run starts the per-upstream health check loop and runs until ctx is cancelled.
// A single timer always waits for the earliest due upstream; every upstream is
// probed on its own cadence, so no goroutine-per-upstream is spawned on each
// config reload and a hot swap is picked up within healthSchedulePollCap.
func (h *HealthChecker) Run(ctx context.Context) error {
	next := make(map[string]healthSchedule)
	for {
		upstreams := h.getUpstreams()
		now := time.Now()
		delay := h.cfg.Interval
		haveDeadline := false
		live := make(map[string]bool, len(upstreams))

		for _, u := range upstreams {
			if u == nil {
				continue
			}
			live[u.Name] = true
			interval := h.intervalFor(u)
			if interval <= 0 {
				delete(next, u.Name)
				continue
			}
			sched, ok := next[u.Name]
			if !ok || sched.interval != interval {
				// First sight (including an upstream just added by a reload) or a
				// changed interval: probe now, then follow that cadence.
				sched = healthSchedule{due: now, interval: interval}
				next[u.Name] = sched
			}
			d := time.Until(sched.due)
			if d < 0 {
				d = 0
			}
			if !haveDeadline || d < delay {
				delay, haveDeadline = d, true
			}
		}
		for name := range next {
			if !live[name] {
				delete(next, name)
			}
		}
		if delay <= 0 {
			delay = time.Millisecond
		}
		if delay > healthSchedulePollCap {
			delay = healthSchedulePollCap
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			if err := h.probeDue(ctx, now, next); err != nil && !errors.Is(err, context.Canceled) {
				h.logger.Warn("health check round finished with error", "err", err)
			}
		}
	}
}

// probeDue runs one bounded-concurrency round over the upstreams whose
// deadline has passed, re-arming each one before its probe is launched.
func (h *HealthChecker) probeDue(ctx context.Context, now time.Time, next map[string]healthSchedule) error {
	return h.probeUpstreams(ctx, func(u *domain.Upstream) bool {
		sched, ok := next[u.Name]
		return ok && !now.Before(sched.due)
	}, func(u *domain.Upstream) {
		interval := h.intervalFor(u)
		if interval <= 0 {
			delete(next, u.Name)
			return
		}
		next[u.Name] = healthSchedule{due: now.Add(interval), interval: interval}
	})
}

// ProbeOnce runs a single round of parallel probes across all active upstreams
// using errgroup.WithContext and bounded concurrency via SetLimit.
func (h *HealthChecker) ProbeOnce(ctx context.Context) error {
	return h.probeUpstreams(ctx, nil, nil)
}

func (h *HealthChecker) probeUpstreams(
	ctx context.Context,
	due func(*domain.Upstream) bool,
	rearm func(*domain.Upstream),
) error {
	upstreams := h.getUpstreams()
	if len(upstreams) == 0 {
		return nil
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(h.cfg.Concurrency)

	for _, u := range upstreams {
		if u == nil {
			continue
		}
		u := u
		if due != nil && !due(u) {
			continue
		}
		if rearm != nil {
			rearm(u)
		}
		g.Go(func() error {
			if gctx.Err() != nil {
				return gctx.Err()
			}
			h.probeOne(gctx, u)
			return nil
		})
	}

	return g.Wait()
}

func (h *HealthChecker) getUpstreams() []*domain.Upstream {
	if !isNil(h.provider) {
		snap := h.provider.Current()
		if snap == nil {
			return nil
		}
		names := snap.UpstreamNames()
		ups := make([]*domain.Upstream, 0, len(names))
		for _, name := range names {
			if u, ok := snap.Upstream(name); ok && u != nil {
				ups = append(ups, u)
			}
		}
		return ups
	}
	return h.staticUpstreams
}

func (h *HealthChecker) probeOne(ctx context.Context, u *domain.Upstream) {
	// A panic in a probe is a bug in this component, never evidence that the
	// upstream host is down. It is recorded (with its location) by the
	// supervisor and NOT reported to the circuit breaker — reporting it opened
	// the breaker for a perfectly healthy upstream, turning one nil dereference
	// into a sustained false outage.
	defer supervisor.Guard("upstream.health-probe")()

	if err := AllowUpstream(h.breakers, u); err != nil && errors.Is(err, ErrCircuitOpen) {
		// Breaker is open and cooldown has not elapsed yet; skip probing until cooldown elapses.
		// AlwaysAvailable upstreams are exempt (AllowUpstream), so they keep being
		// probed even if an open breaker was recorded before the flag was enabled.
		return
	}

	// Antigravity (Google Cloud Code) serves exactly one verb,
	// `v1internal:generateContent`, and it requires an OAuth access token this
	// component cannot resolve. Probing it here would mean either an
	// unauthenticated call or a fake one whose 401/404 would be reported as a
	// host failure and open the breaker for a perfectly healthy upstream.
	// The dashboard's live probe (POST /api/upstreams/check) does the real
	// work, so the background pass stands down instead of inventing an outcome.
	if u.Protocol == domain.ProtocolAntigravity {
		h.logger.Debug("antigravity background probe skipped: no unauthenticated health route on Cloud Code",
			"upstream", u.Name, "probe_model", u.ProbeModel)
		return
	}

	trimmedBase := strings.TrimRight(u.BaseURL, "/")
	var activeSlot *domain.KeySlot

	if u.KeyRing != nil && u.KeyRing.SlotCount() > 0 {
		activeSlot, _ = SelectKeyForUpstream(u, time.Now().UnixNano())
		if activeSlot == nil {
			activeSlot = u.KeyRing.PrimarySlot()
			if activeSlot != nil && activeSlot.Revoked.Load() {
				for _, s := range u.KeyRing.AllSlots() {
					if s != nil && !s.Revoked.Load() {
						activeSlot = s
						break
					}
				}
			}
		}
	}

	keySecret := ""
	if activeSlot != nil {
		if activeSlot.Secret != "" {
			keySecret = activeSlot.Secret
		} else {
			keySecret = activeSlot.Ref
		}
	} else if u.CredentialRef != "" {
		keySecret = u.CredentialRef
	}

	isOpenCode := u.Protocol == domain.ProtocolOpenCode || u.Protocol == domain.ProtocolOpenCodeGo
	// The endpoint follows the protocol, but a Zen probe with a configured key
	// authenticates with it instead of the anonymous `public` marker. A Go
	// probe never falls back to the free tier.
	isFreeOpenCode := u.Protocol == domain.ProtocolOpenCode &&
		(keySecret == "" || strings.EqualFold(keySecret, "public"))
	if isFreeOpenCode {
		keySecret = "public"
	}

	canProbeModel := u.ProbeModel != "" && (activeSlot != nil || isFreeOpenCode)

	// Model inference requires adequate breathing room beyond network TTFB
	probeTimeout := h.cfg.Timeout
	if canProbeModel && probeTimeout < 10*time.Second {
		probeTimeout = 10 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	var req *http.Request
	var err error

	if canProbeModel {
		var probeURL string
		var probeBody []byte

		if isOpenCode {
			if IsOpenCodeResponsesModel(u.ProbeModel) {
				probePath := "/responses"
				if !strings.HasSuffix(trimmedBase, "/v1") {
					probePath = "/v1/responses"
				}
				probeURL = trimmedBase + probePath
				if isFreeOpenCode {
					probeBody = OpenCodeOfficialResponsesProbePayload(MapOpenCodeFreeModel(u.ProbeModel))
				} else {
					probeBody, _ = json.Marshal(map[string]any{
						"model": u.ProbeModel,
						"input": []map[string]any{
							{
								"type": "message",
								"role": "user",
								"content": []map[string]string{
									{"type": "input_text", "text": "ping"},
								},
							},
						},
						"max_output_tokens": 16,
						"stream":            true,
						"store":             false,
					})
				}
			} else if IsOpenCodeMessagesModel(u.ProbeModel) {
				probePath := "/messages"
				if !strings.HasSuffix(trimmedBase, "/v1") {
					probePath = "/v1/messages"
				}
				probeURL = trimmedBase + probePath
				modelID := u.ProbeModel
				if isFreeOpenCode {
					modelID = MapOpenCodeFreeModel(modelID)
				}
				probeBody, _ = json.Marshal(map[string]any{
					"model": modelID,
					"messages": []map[string]string{
						{"role": "user", "content": "ping"},
					},
					"max_tokens": 16,
				})
			} else {
				probePath := "/chat/completions"
				if !strings.HasSuffix(trimmedBase, "/v1") {
					probePath = "/v1/chat/completions"
				}
				probeURL = trimmedBase + probePath
				if isFreeOpenCode {
					probeBody = OpenCodeOfficialTitleProbePayload(u.ProbeModel)
				} else {
					probeBody, _ = json.Marshal(map[string]any{
						"model": u.ProbeModel,
						"messages": []map[string]string{
							{"role": "user", "content": "ping"},
						},
						"max_tokens": 16,
					})
				}
			}
		} else if u.Protocol == domain.ProtocolAnthropic {
			probePath := "/v1/messages"
			if strings.HasSuffix(trimmedBase, "/v1") {
				probePath = "/messages"
			}
			probeURL = trimmedBase + probePath
			probeBody = []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}],"max_tokens":1}`, u.ProbeModel))
		} else {
			probePath := "/v1/chat/completions"
			if strings.HasSuffix(trimmedBase, "/v1") {
				probePath = "/chat/completions"
			}
			probeURL = trimmedBase + probePath
			probeBody = []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}],"max_tokens":1}`, u.ProbeModel))
		}

		req, err = http.NewRequestWithContext(probeCtx, http.MethodPost, probeURL, bytes.NewReader(probeBody))
	} else {
		probePath := h.cfg.Path
		if probePath == "" && isOpenCode {
			probePath = "/models"
			if !strings.HasSuffix(trimmedBase, "/v1") {
				probePath = "/v1/models"
			}
		}
		url := trimmedBase + probePath
		req, err = http.NewRequestWithContext(probeCtx, h.cfg.Method, url, nil)
	}

	if err != nil {
		h.reportOutcome(u, false, err, 0)
		return
	}

	req.Header.Set("User-Agent", "firefly-healthcheck/1.0")
	if isOpenCode {
		SetOpenCodeHeaders(req, keySecret, isFreeOpenCode, canProbeModel)
	} else if u.Protocol == domain.ProtocolAnthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("Accept", "application/json")
		if canProbeModel {
			req.Header.Set("Content-Type", "application/json")
		}
		if keySecret != "" {
			req.Header.Set("x-api-key", keySecret)
		}
	} else {
		req.Header.Set("Accept", "application/json")
		if canProbeModel {
			req.Header.Set("Content-Type", "application/json")
		}
		if keySecret != "" {
			req.Header.Set("Authorization", "Bearer "+keySecret)
		}
	}
	for k, v := range u.ExtraHeaders {
		req.Header.Set(k, v)
	}

	var client *http.Client
	if !isNil(h.clients) {
		client = h.clients.Client(u)
	}
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		// A transport failure is not a credential error: reset the slot's
		// consecutive-error counter (Layer 1 invariant) so flaky probes never
		// accumulate toward the key threshold.
		h.handleProbeKeyOutcome(u, activeSlot, isFreeOpenCode, 0, "")
		// If a model-level probe timed out or failed, verify host reachability before tripping circuit breaker
		if canProbeModel && h.probeHostFallback(ctx, client, u, trimmedBase, isOpenCode, keySecret) {
			return
		}
		h.reportOutcome(u, false, err, 0)
		return
	}

	// Drain bounded body and close to prevent connection leaks
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}

	// Route the probe status through the shared key error policy BEFORE any
	// early return: credential errors (429/401/402/403) advance the slot's
	// ConsecutiveErrors toward key_error_threshold (triggering the configured
	// deactivate/delete/cooldown action + DB notification when reached), while
	// success, 4xx, and 5xx reset the counter — mirroring the data plane.
	h.handleProbeKeyOutcome(u, activeSlot, isFreeOpenCode, resp.StatusCode, resp.Header.Get("Retry-After"))

	// Status < 500 indicates the host is reachable and healthy at Layer 2.
	// 4xx client errors (401/404/429) are Layer 1 / key issues, NOT host failures.
	isHealthy := resp.StatusCode < 500
	if !isHealthy && canProbeModel {
		// If model returns 5xx, check if upstream host itself is alive
		if h.probeHostFallback(ctx, client, u, trimmedBase, isOpenCode, keySecret) {
			return
		}
	}
	h.reportOutcome(u, isHealthy, nil, resp.StatusCode)
}

// handleProbeKeyOutcome feeds a background-probe result for the selected key
// slot into HandleKeyOutcome. Free/public OpenCode slots are never counted or
// acted on — they must stay routable regardless of probe status.
func (h *HealthChecker) handleProbeKeyOutcome(
	u *domain.Upstream,
	slot *domain.KeySlot,
	isFreeOpenCode bool,
	statusCode int,
	retryAfterHeader string,
) {
	if u == nil || slot == nil || isFreeOpenCode || u.AlwaysAvailable {
		return
	}
	// The free-tier exemption above is a protocol-level special case; this is the
	// operator-level one, and it is deliberately broader: an AlwaysAvailable
	// upstream is never cooled down, revoked, or thresholded from the probe path
	// either, so marking the slot revoked here (as the 401/403 branch below does)
	// cannot close an upstream the operator pinned open.
	if slot.Ref == "opencode-free-public" || strings.EqualFold(slot.Secret, "public") {
		return
	}

	actionTaken, _ := HandleKeyOutcome(u, slot, statusCode, retryAfterHeader, h.notifier, h.logger)

	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		if actionTaken {
			// Threshold action already revoked the slot and notified the sink.
			return
		}
		// Below threshold: keep the key out of in-memory rotation immediately;
		// the DB row is handled once the threshold is reached.
		slot.Revoked.Store(true)
		h.logger.Warn("key marked revoked during background probe",
			"upstream", u.Name, "key_ref", slot.Ref, "status", statusCode,
			"consecutive_errors", slot.ConsecutiveErrors.Load(),
			"threshold", u.KeyErrorThreshold,
		)
	case http.StatusTooManyRequests:
		// HandleKeyOutcome already applied the Retry-After cooldown and counted it.
		h.logger.Warn("key placed in cooldown during background probe",
			"upstream", u.Name, "key_ref", slot.Ref,
			"consecutive_errors", slot.ConsecutiveErrors.Load(),
			"threshold", u.KeyErrorThreshold,
		)
	}
}

func (h *HealthChecker) probeHostFallback(
	ctx context.Context,
	client *http.Client,
	u *domain.Upstream,
	trimmedBase string,
	isOpenCode bool,
	keySecret string,
) bool {
	fallbackTimeout := 3 * time.Second
	fbCtx, fbCancel := context.WithTimeout(ctx, fallbackTimeout)
	defer fbCancel()

	probePath := h.cfg.Path
	if probePath == "" && isOpenCode {
		probePath = "/models"
		if !strings.HasSuffix(trimmedBase, "/v1") {
			probePath = "/v1/models"
		}
	}
	url := trimmedBase + probePath
	req, err := http.NewRequestWithContext(fbCtx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "firefly-healthcheck/1.0")
	if isOpenCode {
		SetOpenCodeHeaders(req, keySecret, false, false)
	} else if keySecret != "" {
		req.Header.Set("Authorization", "Bearer "+keySecret)
	}

	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}

	if resp.StatusCode < 500 {
		h.logger.Debug("upstream host alive via fallback probe despite model probe failure", "upstream", u.Name, "status", resp.StatusCode)
		h.reportOutcome(u, true, nil, resp.StatusCode)
		return true
	}
	return false
}

func (h *HealthChecker) reportOutcome(u *domain.Upstream, ok bool, err error, status int) {
	if u == nil {
		return
	}
	name := u.Name
	// AlwaysAvailable upstreams are never reported to the breaker: they are
	// pinned open, so a probe failure must not be able to trip the very gate
	// that keeps them routable. The probe result is still logged and emitted.
	if !isNil(h.breakers) && !u.AlwaysAvailable {
		h.breakers.Report(name, ok)
	}
	if !ok {
		if err != nil {
			h.logger.Warn("upstream probe failed", "upstream", name, "err", err)
		} else {
			h.logger.Warn("upstream probe returned 5xx", "upstream", name, "status", status)
		}
		emitHealthFailed(h.emitter, name, probeFailureReason(err, status))
		return
	}
	h.logger.Debug("upstream probe healthy", "upstream", name, "status", status)
	emitHealthRecovered(h.emitter, name)
}

// probeFailureReason renders why a probe failed for an event payload. It never
// includes a credential, only the transport error or the status code.
func probeFailureReason(err error, status int) string {
	if err != nil {
		return err.Error()
	}
	if status > 0 {
		return "HTTP " + strconv.Itoa(status)
	}
	return "unknown"
}

// isNil reports whether v is nil, including typed-nil pointers stored in interfaces.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
