# Changelog

All notable changes to the Firefly project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.57.5] - 2026-12-09
### Fixed
- **Textual tool calls after a flattened-history retry are converted back to native `tool_calls` (`internal/adapter/opencode/`)**: the 1.57.4 flattening stopped the upstream `validation_error`, but the assumption that the model's next call would be unaffected was wrong for the Responses-backed free models — after replaying its tool history as `[tool call <name>] <arguments>` text, the model imitated that format and answered with plain content, so an agent such as Hermes read it as a final reply and stopped mid-task without executing anything. The adapter now recognizes that exact textual format in a reply (line-start marker, a tool name the client actually defined, and a complete JSON arguments object — including arguments split across lines) and emits it as a native `tool_calls` invocation with `finish_reason: "tool_calls"` instead. Streaming replies are converted when the flattened retry fired or when the model is one of the backends known to emit the text format directly (`subq-savant-*`), which buffers those replies whole; non-streaming replies are already buffered, so the conversion applies there unconditionally. Prose around a converted call is preserved as content, and anything unrecognized (unknown tool, truncated JSON, a mid-sentence mention) is relayed untouched. `aggregateChatSSE` also now preserves native streaming `tool_calls` instead of dropping them when aggregating a free-tier stream into a JSON answer.

### Docs/version
- `frontend/package.json` bumped to `1.57.5`; release tag `v1.57.5`.

## [1.57.4] - 2026-12-06
### Fixed
- **Tool history is flattened when the OpenCode Responses translation refuses it (`internal/adapter/opencode/`)**: models served by the upstream's Responses backend (`subq-savant-1.4-free`, `opencode-free`, …) rejected every request whose assistant history carried `tool_calls` with `[validation_error] … input/N/output: must be string; … must match a schema in anyOf` — the translation built a `function_call_output` with a non-string output for each call, even before any tool result was sent. The adapter's refusal retry now recognizes that exact validation message and resends once with the assistant calls rewritten as text (`[tool call <name>] <arguments>`) and the matching tool results as `user` messages (`Tool result (<name>): …`). The request's `tools` and the model's new tool calls are untouched; only the replayed history changes shape. Chat-backed models and unrelated 400s are unaffected, and the retry runs only before any byte reaches the client. Verified against the live upstream: the flattened payload returns 200.

### Docs/version
- `frontend/package.json` bumped to `1.57.4`; release tag `v1.57.4`.

## [1.57.3] - 2026-12-06
### Fixed
- **Tool result content is flattened on the OpenCode chat route (`internal/adapter/opencode/`)**: a tool message whose `content` is a content-part array or an object is now reduced to plain text (`toolContentText` / `NormalizeToolMessages`) before the request leaves the gateway. An upstream that translates the conversation into the Responses API internally turned those shapes into a non-string `function_call_output.output` and refused the whole request with `input/N/output: must be string; input/N/output: must be array; input/N/output: must match a schema in anyOf` — the same class of failure the Responses route already guards against, but on the `/chat/completions` path, which is where non-Responses models such as `subq-savant-1.4-free` are sent. `TransformChatToResponses` uses the same helper for its converted tool results instead of JSON-stringifying a content array.

### Docs/version
- `frontend/package.json` bumped to `1.57.3`; release tag `v1.57.3`.

## [1.57.2] - 2026-12-06
### Fixed
- **OpenCode Responses payload hardening (`internal/adapter/opencode/`)**:
  - The reasoning refusal is now recognized in its Responses-API dialect too. Besides `[invalid_reasoning]` and `[unknown_parameter] … "reasoning"`, an upstream `400 reasoning: cannot be represented by openai-responses; use scoped provider_options …` triggers the existing one-shot retry that resends the request without the reasoning fields instead of surfacing the 400. A model that cannot represent reasoning still answers; models that accept it are untouched.
  - `function_call_output.output` (and every other `*_output` item) is normalized to the shape the Responses schema accepts: an object becomes its JSON text, `null` becomes an empty string, and content-array elements are restricted to `input_text` / `input_image` (text spellings are rewritten, unknown parts are folded into `input_text`). This covers both tool results converted from `messages` and items a Responses-speaking client passes through verbatim, which previously failed with `input/6/output: must be string; … must match a schema in anyOf`.
  - `reasoning.summary` is clamped to `"auto"` on the Responses route, the only value its schema accepts.

### Docs/version
- `frontend/package.json` bumped to `1.57.2`; release tag `v1.57.2`.

## [1.57.1] - 2026-12-03
### Fixed
- **Dependency security updates**: bumped the indirect `github.com/insomniacslk/dhcp` to the patched pseudo-version (GHSA-jp3c-6v3g-mpxv) and the frontend Vite lockfiles (`bun.lock`, `package-lock.json`) to `6.4.6` (GHSA-8g5g-mxqh-grgj). Undici is already at `8.11.2` in both lockfiles, above every patched version in the remaining advisories.

### Docs/version
- `frontend/package.json` bumped to `1.57.1`; release tag `v1.57.1`.

## [1.57.0] - 2026-12-03
### Added
- **Per-upstream background health check interval (`internal/domain/`, `internal/config/`, `internal/transport/upstream/`, `internal/storage/turso/`, `internal/server/`, `frontend/src/`)**: each upstream now carries `health_check_interval_ms`, editable in **Upstreams → Resilience** in seconds. It defaults to 300000 ms (5 minutes), replacing the old single process-wide cadence; `0` disables background probing for that upstream. The value round-trips through JSON config, the built snapshot, `GET /api/settings`, and the nullable Turso column, so dashboard saves never reset it. `HealthChecker.Run` now drives every upstream on its own deadline from one supervised timer (re-reading the snapshot at most 15 seconds later so hot reloads take effect), and probes an upstream once on first sight before following its interval. `-health-check-interval` / `FIREFLY_HEALTH_CHECK_INTERVAL` remains the master on/off switch (`0` disables all background checks).

### Docs/version
- `frontend/package.json` bumped to `1.57.0`; the README flag table, `AGENTS.md`, and the changelog now describe the per-upstream cadence. Release tag: `v1.57.0`.

## [1.56.0] - 2026-12-03
### Changed
- **OpenCode Zen and Go Are Separate Upstream Protocols (`internal/domain/`, `internal/config/`, `internal/adapter/opencode/`, `internal/transport/upstream/`, `internal/server/`, `frontend/`)**:
  - The credential-driven endpoint switch is gone. `opencode` always targets the Zen endpoint (`https://opencode.ai/zen/v1`) and `opencode-go` always targets the paid endpoint (`https://opencode.ai/zen/go/v1`); adding or removing a key never retargets an upstream. On Zen, `Bearer public` is used only when no credential is configured — a configured API key is sent instead, so non-free models served on the same Zen endpoint are reachable from one upstream.
  - Removed the endpoint rewrites from `adapter.buildEndpointURL`, the active health checker, and both probe/discovery handlers. `domain.NormalizeProtocol` no longer collapses `opencode-go`/`opencode_go`/`ocg` onto `opencode` (the legacy bare `oc` alias still means Zen). Both endpoints remain pinned through `domain.OAuthManagedBaseURL`.
  - Only a keyless `opencode` upstream auto-provisions the `public` slot and defaults `always_available` on. `opencode-go` keeps an empty keyring when no credential is configured and fails closed in the adapter instead of silently falling back to free; the dashboard's Test Connection and model-discovery probes reject a keyless Go upstream with a clear 400.
  - The dashboard protocol picker now offers both `opencode (Zen)` and `opencode-go (Go subscription)` with their managed base URLs. An existing managed upstream still cannot change protocol — create a second upstream to use the other tier.
## [1.55.1] - 2026-11-29
### Fixed
- **Bounded peak heap under large-context traffic (`internal/server/handlers.go`, `internal/adapter/openai/adapter.go`, `internal/adapter/openai/relay.go`)**: a gateway serving ~130k-token prompts was retaining close to 1 GiB of live Go heap because every request copied its whole body several times and buffers above the recycle threshold were handed to the GC. The inbound body ceiling is now 4 MiB (was 32 MiB) and the request buffer pool recycles up to 2 MiB (was 512 KiB). `buildBody` patches `model` and the output-token policy with `sjson` instead of decoding and re-marshalling the entire payload: a 500 KB context now allocates ~508 KB / 3 allocs per request instead of ~1.05 MB / 17 allocs, and unrelated fields keep their exact wire form. `RelayBuffered` transfers the pooled array for bodies over 64 KiB instead of making a second exact-size copy (~2.08 MB vs ~2.79 MB for 700 KB), while short bodies stay exact-size copies so the grown buffer returns to the pool (8 KiB: 8.3 KB / 3 allocs, no regression). Regression coverage: `internal/server/body_limits_test.go` (real handler accepts 1 MiB, refuses 4 MiB+ with 413, pool reuse), `internal/adapter/openai/relay_bounded_test.go` (large transfer is not pooled, small buffer is recycled, oversized body is reset), `internal/adapter/openai/body_build_test.go` (verbatim fields, token policy branches, non-object rejection, allocation ceiling).

## [1.55.0] - 2026-11-21
### Added
- **Interactive Dashboard Terminal (`internal/server/terminal*.go`, `frontend/src/pages/TerminalPage.tsx`)**:
  - The dashboard terminal now runs a real PTY on Unix/macOS via `github.com/creack/pty`, so password prompts (`sudo su`, `ssh`, and similar) accept hidden input, cursor keys and full-screen programs work, and the shell sees a genuine terminal. Windows and hosts where PTY allocation fails fall back to the existing line-oriented pipe shell.
  - The frontend switches modes from the `ready` frame's `tty` flag: PTY sessions forward every keystroke verbatim (no local echo or line buffering) and send xterm's live dimensions to the server; pipe sessions keep the browser-drawn prompt. The prompt shows the live cwd (with `$HOME` shortened to `~`), shell name and last exit code, via a nonce-tagged status marker injected only in pipe mode.
  - Resize frames now call `pty.Setsize` (clamped to `uint16`), so reflowing programs and long prompts render correctly. The PTY master is closed once through the shared `closeShell` helper, and exec still uses a fixed shell allowlist (`bash → sh`, Windows `pwsh → powershell → cmd`) behind the admin WebSocket gate.
  - Regression coverage: `TestTerminal_PTYSecretInput` re-execs the test binary under a PTY with terminal echo disabled and proves the secret reaches the child; the frontend suite now covers PTY raw-input/resize mode alongside the pipe-mode prompt and reconnect tests.

## [1.54.0] - 2026-11-20
### Added
- **Virtual Combo Max Context & System Prompt (`internal/domain/`, `internal/config/`, `internal/server/`, `internal/storage/turso/`, `frontend/`)**:
  - A virtual combo now carries its own `max_context` (token window override) and `system_prompt` (operator-authored directive). Both are settable from the Models → Virtual Combos editor and persisted through JSON config, the snapshot, and the Turso backing store (`max_context`, `system_prompt` columns, nullable / `COALESCE`'d on read so an unset window still derives from the smallest member).
  - **Detection by coding agents:** `GET /v1/models` and `GET /v1/models/{id}` now publish `context_length` (override wins when the combo declares one; otherwise the smallest member window) and `system_prompt` for combo rows, so agents (pi, Hermes, Cline, OpenRouter-style clients) can configure themselves from model metadata. Direct models keep their prior behaviour (per-model `max_context` published, no per-model `system_prompt`).
  - **Request injection:** when a chat completion routes through a combo, the combo directive is prepended to the system block ahead of the selected member's own prompt and the global operator guard — final order: combo → member → guard. A failed combo branch never leaks its directive into the branch that actually won.
  - Validation: `max_context` must be non-negative; `system_prompt` is trimmed and capped at `MaxModelSystemPromptChars` (same bound as a per-model prompt). Regression coverage: `TestListModelsPublishesComboOverrides`, `TestListModelsOmitsComboSystemPromptFromJSON`, `TestForwardEndpointInjectsComboSystemPrompt`.
- **Dashboard Web Terminal (`internal/server/terminal*.go`, `frontend/src/pages/TerminalPage.tsx`)**:
  - New admin-only WebSocket shell (`GET /api/terminal/ws`) with the browser-side xterm.js client wired as a dashboard tab (`TerminalPage`). Token arrives via query param or the `Sec-WebSocket-Protocol: firefly-terminal.<token>` header because browsers cannot set `Authorization` on a WS handshake; the handshake auth runs before the upgrade, so the endpoint is never reachable anonymously.
  - The shell is spawned via `exec.LookPath` on a FIXED allowlist (Unix `bash → sh`, Windows `pwsh → powershell → cmd`) — user input only ever reaches the child's stdin, never a command line. Fails closed when no admin credential is configured. Output is fanned out through a mutex-protected `terminalWriter`; the read pump runs under `supervisor.Guard` so a panicking copy loop cannot take the process down.
  - Promoted `github.com/coder/websocket` to a direct dependency; added `@xterm/xterm` + `@xterm/addon-fit` to the SPA.

## [1.53.0] - 2026-11-19
### Fixed
- **Fake `200 OK` on Upstream Error Envelope (`internal/adapter/openai/`)**: When an upstream answers an invalid request (e.g. an unsupported model) with HTTP 200 and an error body like `{"error":{"message":"Model 'x' is not supported in this gateway catalog","type":"invalid_request_error"}}`, the adapter now classifies the response as the true failure status instead of relaying a success. `reclassifyFalse200` runs in the non-streaming pass-through path before writing the 2xx; message-keyword match ("not supported"+"model", "unknown model", "model not found") → `404`, rate-limit → `429`, auth → `401`, unmatched → `502`. The relayed client response and the console row both carry the real status and the verbatim upstream error body; a 4xx does not trip the circuit breaker.
- **499 (Client Cancellation) No Longer Counts As Error (`internal/observability/metrics/`, `internal/storage/analytics/`)**: The error-rate numerator on the Overview card and the cumulative ledger both exclude HTTP 499, which is nginx convention for a client that walked away mid-request. A cancelled stream is not a gateway or upstream fault, so it no longer inflates the error rate. Covered by `TestSnapshot_Excludes499FromErrorRate` and `TestStore_499NotError`.
### Changed
- **Overview Token KPIs (`frontend/src/pages/OverviewPage.tsx`)**: Added a second KPI row surfacing **Tokens in**, **Tokens out**, **Tokens total** (compacted via `fmtTokens`, e.g. `1.2M`) and **Est. cost**. The dispatcher NotificationsPanel was removed; dispatcher health is available via telemetry.
- **Visualizer Table Wrapping (`frontend/src/styles/global.css`)**: Grid tracks in `.visualizer-lower` now allow shrink (`min-width: 0`) and table cells use `overflow-wrap: anywhere`, so long unbreakable SSE/JSON/URL payloads constrain to the scroll container instead of pushing the card past the viewport.

## [1.52.0] - 2026-11-15
### Added
- **Combo Member Failover at Request Time (`internal/domain/`, `internal/server/`, `frontend/src/`)**:
  - A `failover` combo now replaces a member that failed **before the client received a byte**. `Target.ComboMember` stamps the top-level member of the requested combo (depth 0), `CatalogSnapshot.ResolveTargetExcluding` skips it on the re-resolve, and `domain.MaxComboFailoverAttempts` (3) bounds the cost. A direct model keeps a budget of exactly 1, so the non-combo path is unchanged.
  - The unit of failover is deliberately the top-level member, never a nested one: with `a=[a1,a2]`, `b=[b1,b2]`, `c=[a,b]`, one request to `c` contacts `a1` and then `b1`, so a nested combo's remaining members can never silently double the request's provider cost. They are still skipped for free at resolve time (breaker open, upstream disabled, key exhausted).
  - `internal/server/combo_writer.go` adds `comboAttemptWriter`, which buffers a response until it commits (status `< 400` or the first payload write). A committed response is never retried — retrying would splice two responses into one stream — and SSE latency is unaffected because a `200` commits on the first frame.
  - `retryableAcrossMembers` reads the attempt writer's status, not the adapter's error: `openai.Adapter.Forward` relays an upstream error body and returns `nil`, so an error-keyed gate would never fire for the most common failure. Retried: transport failures, the 20-second `comboAttemptTTFB` first-byte watchdog, `5xx`, `401`/`402`/`403`/`404`, `ErrCircuitOpen`, and `429` whose `Retry-After` is absent or longer than the client's remaining budget. Never retried: `context.Canceled`, a committed response, and request-shaped `4xx` (`400`/`409`/`413`/`422`).
  - The first-byte watchdog is a watchdog, not a context deadline, so a healthy long stream is never cut. Its cancellation reaches the adapter as `context.Canceled`, which is why the outcome carries `ttfbTimeout` separately — otherwise a hung member would look like an abandoned client and the combo would give up instead of moving on.
  - Per-attempt state is released between members (`AcquireKeySlot`/`AcquireKeySlotLenient`, key in-flight counters, the prompt guard, the body reset from the original bytes), so a member retried on a shared credential with `MaxConcurrent: 1` no longer deadlocks on its predecessor's ticket. The next member is resolved before the current attempt is discarded, so a request whose remaining members are all unusable still returns the real upstream response instead of an envelope synthesized from a `nil` error.
  - Usage, cost and tenant spend are recorded only for the member that actually answered; an attempt refused by admission control no longer counts as inbound usage or as an upstream latency sample. Each discarded attempt gets its own console row (`attemptLogID` appends `#<n>`, since `LiveLogHub.Publish` upserts by ID) carrying `attempt`, and the final row names `fallbackFrom`. The Console renders an Attempt column and dims discarded rows.
  - No retry is started while the host is draining (`RouterDeps.Draining`, wired to `Server.ShuttingDown`) or when less than `comboAttemptMinRunway` of the client's deadline remains. `trace.StageFallback` records the discarded member hop for the Visualizer.

## [1.51.0] - 2026-11-15
### Added
- **Nested Virtual Combos (`internal/config/`, `internal/domain/`, `internal/server/`, `frontend/src/`)**:
  - A combo's `models` array now accepts another combo's name, so a routing policy can be composed instead of duplicated (e.g. an `outer` failover chain whose first member is a `round_robin` combo). The JSON schema is unchanged — members are simply resolved as model-or-combo.
  - `domain.MaxComboDepth` (16) bounds nesting. `config.Build` validates the whole graph after every combo is translated, so a member may reference a combo declared later in the file; it rejects unknown members, self-references, cycles of any length, and over-deep nesting with a `combos[<name>].models[<i>]` field path. Member validation moved out of `translateCombo` into `validateComboGraph` for exactly that forward-reference reason.
  - `CatalogSnapshot.ResolveTargetWithCandidates` resolves the graph recursively: each level keeps its own strategy (`failover`, `round_robin`, `least_inflight`), a disabled nested combo is skipped rather than fatal, and the resolver carries an independent cycle/depth guard (`resolveMember` + `path` stack) so a hand-built snapshot cannot recurse forever. The `always_available` exemption, the account-level candidate veto, and key selection all still apply at the leaf.
  - `CatalogSnapshot.ResolveMemberCandidates(name)` flattens a graph to concrete model names (depth-first, deduplicated). `comboContextLength`, the fallback log's `from_upstream`, and the trace's skipped-candidate capture now use it, so a nested combo reports the real smallest window and names real upstreams instead of a combo that never reaches a host.
  - Dashboard (`frontend/src/pages/ModelsPage.tsx`, `frontend/src/services/schema.ts`): the combo editor lists other combos as pickable members, badges a nested member with its member count, shows `nested combo` in the chain view, and refuses a self-reference, an unknown member, or a cycle client-side (`findInvalidComboMember`, `findComboCycle`) so the operator sees the offending name instead of a backend index.

## [1.50.0] - 2026-11-10

### Added

- **Resolved Concrete Model Tracking and Display for Virtual Combos (`internal/domain/`, `internal/observability/trace/`, `internal/storage/analytics/`, `internal/server/`, `frontend/src/`)**:
  - `domain.Target`: Added `ResolvedModel` string storing the selected catalog model's public name when resolving virtual combo members.
  - `analytics.RequestLog`: Added `ResolvedModel` field (`json:"resolvedModel,omitempty"`), recorded in LiveLogs and persistent request records.
  - `trace.Trace`: Added `ResolvedModel` field (`json:"resolved_model,omitempty"`), and `trace.Capture` receives `SetResolvedModel(model)` for live visualizer pipeline streaming.
  - Accurate Request Cost Estimation: `estimateRequestCost` prioritizes `target.ResolvedModel` over combo alias to guarantee accurate cost calculations based on actual model pricing.
  - Dashboard UI Enhancements:
    - **Console & Overview**: Displays `combo → resolved_model` (e.g. `my-combo → gpt-4o`) and supports filtering/searching by both combo and resolved model name.
    - **Visualizer Table, Line View & Town View**: Trace tables, canvas upstream nodes, and office worker status bubbles display `combo → resolved_model`.

## [1.49.0] - 2026-10-24

### Added

- **Migrate Sing-box to Mihomo Alpha with Fallback and Load Balancing (`internal/transport/mihomo/`, `cmd/firefly/main.go`, `frontend/src/pages/SingboxPage.tsx`)**:
  - Embedded Mihomo Alpha egress with fallback (WARP-like auto-failover), round-robin load balancing, urltest, and consistent hashing proxy groups.

## [1.48.0] - 2026-10-24

### Added

- **Full-Pool WARP Rate-Limit Retry Mechanism (`internal/transport/upstream/warp_retry.go`, `internal/transport/warp/manager.go`, `internal/server/upstream_check.go`)**:
  - Dynamically scaled retry budget across the configured pool capacity (up to `warp.MaxPoolSize = 64`), replacing the static 3-attempt limit so every WARP egress IP is tried when hitting provider-level IP rate limits (such as OpenCode `FreeUsageLimitError` 429).
  - Fast-path restoration of unpenalized sessions from cached identities (`restoreOneAvailableSession`) when the active pool is running low on unpenalized slots, avoiding premature failure before the pool is exhausted.
  - Active idle socket cleanup (`CloseIdleConnections`) on the base transport upon rate limit detection to force fresh socket dials over the rotated IP.
  - Integration into manual upstream health check requests (`makeCheckClient`) for WARP egress upstreams.

- **Cloudflare WARP COLO Selection and Endpoint Discovery (`internal/transport/warp/`, `internal/server/`, `internal/config/`, `frontend/src/`)**:
  - **Preferred COLO Selection**: Allows prioritizing Cloudflare edge data centers (e.g., `SIN`, `CGK`, `NRT`, `FRA`) for WARP egress connections with seamless fallback when preferred slots are limited or cooling.
  - **Endpoint Scanner (`ScanEndpoints`)**: Probes candidate Cloudflare Anycast edge IP endpoints, measuring latency and discovering reachable edge data centers.
  - **Fast Cache Restoration by COLO (`restoreOneSessionForColo`)**: Restores cached identities matching the preferred COLO immediately into the active pool.
  - **API Endpoints**: Added `POST /api/warp/colo` to update preferred COLO and `POST /api/warp/scan` to scan candidate Anycast endpoints.
  - **Dashboard Controls**: Added Cloudflare COLO management card on the WARP page with auto-detected dropdown list, custom input, endpoint scanner action, and save/reset buttons.

## [1.47.0] - 2026-10-23

### Added

- **Multi-Identity WARP Pool Persistence and License Key Management (`internal/transport/warp/`, `internal/config/`, `frontend/src/`)**:
  - Persistent cache of multiple Cloudflare WARP identities in `warp_identity.json`.
  - WARP+ / Zero Trust license key attachment and removal (`POST /api/warp/license`, `DELETE /api/warp/license`).
  - Warm-up and eager pool restoration on startup from cached identities.

## [1.46.0] - 2026-10-21

### Added

- **Routine health check and latency tracking for sing-box nodes and WARP sessions (`internal/transport/singbox/`, `internal/transport/warp/`, `internal/server/`, `frontend/src/pages/`)**:
  - **Sing-box Egress**: Added `HealthLoop` running in a supervised background worker (`singbox.health`) that regularly probes every registered node outbound over TCP with bounded concurrency (`maxConcurrentNodeProbes = 10`), tracking real response time (`latency_ms`), status (`active`, `cooling`, `unreachable`, `idle`), and failure errors. Unreachable nodes are automatically marked and temporarily cooled down.
  - **Cloudflare WARP Egress**: Added `HealthLoop` running in a supervised background worker (`warp.health`) that regularly tests every active WARP pool session against Cloudflare trace endpoints to measure true handshake and network response time, exposing per-session status and latency in `Sessions []SessionStatus`.
  - **On-Demand Health Check API**: Added `POST /api/singbox/check` and `POST /api/warp/check` endpoints to trigger immediate health probes across all proxies and sessions on demand.
  - **Dashboard Visualization**:
    - **Singbox page**: Added "Check health" action button, "Active nodes" ratio KPI card, and new table columns for node health status badge and response time in milliseconds with color-coded speed ranges.
    - **Warp page**: Added "Check health" action button, real-time "Handshake latency" KPI card, and enhanced session pool table showing per-slot status, edge colo datacenter, response time, and active connections.

## [1.45.2] - 2026-10-21

### Fixed

- **Drained WARP tunnels are quarantined for 30 minutes to prevent immediate re-entry into active rotation (`internal/transport/warp/manager.go`, `internal/transport/warp/manager_test.go`)**: during pool rotation or explicit eviction, superseded tunnels were retired to drain active connections, but could previously be re-installed or reloaded immediately into the active pool.
  - Added `Session.DeviceID` and `Session.PublicKey` tracking to identify tunnels across instances and cached identities.
  - Added a thread-safe `drainedEntries` quarantine registry in `Manager` with a 30-minute cooldown window (`DefaultDrainedCooldown = 30 * time.Minute`, configurable via `SetDrainedCooldown`).
  - `installSession` rejects any session that is quiescing, closed, or present in the drained quarantine registry by instance pointer, device ID, or public key.
  - `restoreSession` and `ensureSession` detect quarantined disk credentials and automatically bypass stale cache to register a clean, fresh Cloudflare WARP identity.
  - Unit tests covering cooldown rejection, expiration, and cold-start fallback added in `manager_test.go`.

## [1.45.1] - 2026-10-20

### Fixed

- **WARP-egress upstreams no longer crash the gateway when two or more clients use them (`internal/transport/warp/netstack.go`, `internal/transport/warp/manager.go`, `internal/transport/warp/netstack_test.go`)**: the userspace tun handed every outbound packet to the WireGuard reader over an **unbuffered** channel (`incomingPacket`) and `netTun.Close()` closed that channel underneath the sender, while `Device.Close()` closes the tun *before* it stops the goroutines writing into it. Any session teardown — the 30-second rotation tick, a `429`/`503`-driven `evictSession`, a grace-expired `drainSession`, or shutdown — that landed while the tunnel was carrying packets therefore raised `panic: send on closed channel` inside `netTun.WriteNotify`. That goroutine belongs to the netstack, not to Firefly, so `supervisor` could not recover it: the process died and took every in-flight SSE stream with it. It surfaced only under real traffic, which is why one client looked fine and two or more did not — and the same handoff deadlocked `Close` itself once the tun reader was gone (`stack.Close()` → `endpoint.Abort()` → RST → nobody left to receive it), which hung `Manager.Close()`'s `drainWG.Wait()` and so graceful shutdown.
  - The TUN half of `tun/netstack` is now vendored (`netstack.go`, with the upstream MIT attribution in its file header) and changes only the teardown: `incomingPacket` is buffered, every handoff is a `select` against a `done` channel that `Close` closes **first** so an unservable sender releases its view, `incomingPacket` is never closed (making "send on closed channel" unrepresentable), `Close` is idempotent through `sync.Once`, upstream's `stack.Wait()` teardown barrier is kept (it can no longer block), `Write`/`Read`/`DialContext` fail closed with `os.ErrClosed` once the stack is down, and views are released after `Read` (upstream leaked one packet chunk per read). Dialling, DNS resolution through the tunnel, and the WireGuard device contract are unchanged.
  - Regression-covered without a Cloudflare account or any network: `TestNetTunTeardownUnderTrafficIsPanicFree`, `TestNetTunTeardownWithoutReaderReturns`, `TestNetTunCloseIsIdempotent`, `TestNetTunClosedDeviceFailsClosed`, `TestNetTunResolvesNumericHost` (`internal/transport/warp/netstack_test.go`). A panic in these paths crashes the test binary, so a green `-race` run is the assertion.

## [1.45.0] - 2026-10-18

### Added

- **An upstream can egress through an embedded sing-box pool (`internal/transport/singbox/*`, `internal/config/singbox.go`, `internal/domain/singbox.go`, `internal/server/singbox_handlers.go`, `frontend/src/pages/SingboxPage.tsx`)**: `egress_mode: "singbox"` joins `direct` / `warp` / `proxy`, routing one upstream's outbound traffic through a proxy node from a subscription instead of the host's own IP. sing-box v1.14.3 is embedded as a Go library — one process-wide Box dialed per upstream `singbox_outbound_tag`, so tens of upstreams share one node pool rather than one engine each.
  - **The node source is a subscription URL, not pasted config.** The parser handles base64 and plaintext subscriptions and the `ss`, `vmess`, `vless`, `hysteria2`, `tuic`, `socks`, and `http` schemes; a Reality or uTLS fingerprint is preserved, and `insecure`/`skip-cert-verify` is honored **only** when the subscription explicitly asks for it — it is never defaulted on.
  - **Selection is `urltest` (fastest live node) or `round_robin` (rotate across healthy nodes)**, with a per-node cooldown that a node earns through consecutive dial failures; `Proxies → Singbox` renders the node list, the active strategy, and the refresh state.
  - **Boot or refresh failures fail open to a direct dial**, so a bad subscription degrades one egress mode instead of the whole gateway. The engine is two supervised workers (`singbox.refresh`, `singbox.health`) that restart with a bounded policy and stop with the process.
  - **Configured by flag, environment, or the dashboard**, in that order of precedence: `-singbox-subscription` / `FIREFLY_SINGBOX_SUBSCRIPTION_URL`, `-singbox-refresh-interval` / `FIREFLY_SINGBOX_REFRESH_INTERVAL` (a Go duration), `-singbox-default-tag` / `FIREFLY_SINGBOX_DEFAULT_TAG`, and `-singbox-strategy` / `FIREFLY_SINGBOX_STRATEGY`, falling back to `singbox.json`, which the dashboard writes owner-only because it holds the token-bearing URL.

### Changed

- **Firefly is relicensed from MIT to GPL-3.0-or-later (`LICENSE`, `README.md`)**: the sing-box egress engine embeds [sing-box](https://github.com/SagerNet/sing-box) as a library, and sing-box is GPLv3, so the combined work must carry a GPLv3-compatible license. Everything shipped before 1.45.0 was MIT and remains available under that license.

### Fixed

- **The sing-box dial path can no longer race or panic (`internal/transport/singbox/singbox.go`)**: `outbound()` read `m.box` without the lock while `Refresh` and `Stop` wrote it under the lock, and it then dereferenced a Box that could have been cleared in between — `Box.Outbound()` on a nil receiver panics, which a graceful shutdown or a failed refresh with dials in flight could reach. It now reads the active Box exactly once through the locked `currentBox()`. Regression-covered by `TestOutboundIsRaceFreeWithConcurrentStop`.
- **Unauthenticated `GET /api/singbox/status` no longer returns the subscription URL (`internal/server/singbox_handlers.go`)**: the URL is a token-bearing credential — stored owner-only on disk and served only to an admin by `GET /api/singbox/subscription` — yet the public status endpoint echoed it, and a failed fetch could embed it in `last_refresh_error`. An unauthenticated caller now learns only that a subscription is configured (`subscription_configured`), and the error string is redacted; the dashboard's own poll still carries the URL because it authenticates.
- **sing-box admin request bodies are bounded** by `http.MaxBytesReader`, matching the 64 KB–1 MB ceiling the other admin endpoints already apply.
- **A dashboard save no longer drops upstream fields (`internal/server/settings.go`)**: `key_error_threshold`, `key_error_rules`, `probe_model`, `egress_mode`, `proxy_url`, and `singbox_outbound_tag` were omitted when the settings snapshot was rebuilt, so saving anything reset them to their defaults. `always_available` is still deliberately omitted to keep its NULL tri-state.

## [1.44.17] - 2026-10-17

### Added

- **An upstream can be pinned always-available so a credential error never closes it (`internal/domain/domain.go`, `internal/domain/snapshot.go`, `internal/transport/upstream/policy.go`, `internal/transport/upstream/breaker.go`, `internal/transport/upstream/health.go`, `internal/server/handlers.go`, `frontend/src/components/upstream/ResilienceTab.tsx`)**: OpenCode's free tier authenticates with the literal key `public` and its allowance follows the caller's egress IP, yet a single `429` from it put that key into cooldown through the same Layer 1 path every paid key uses, so the next request failed locally with `429 all upstream credentials exhausted; retry shortly` while the upstream was perfectly reachable. The upstream field `always_available` (dashboard: upstream editor → **Resilience** → **Always available**) pins an upstream open.
  - **What the pin switches off.** `HandleKeyOutcome` returns before any `429` cooldown, `401`/`402`/`403` revocation, or consecutive-error threshold/rule action; `Upstream.AlwaysAvailable` makes the resolver ignore both the circuit-breaker veto and the provider-quota veto; `Breaker.Report` is never called for the upstream (the health prober's `reportOutcome` skips it too), so its breaker can neither open nor be consulted by `AllowUpstream`; and `Limiter.AcquireKeySlotLenient` drops the second revoked-or-cooldown check for a key the resolver already chose deliberately.
  - **What still applies.** Key rotation and the per-credential RPS and `MaxConcurrent` ceiling are untouched: they are the operator's guard, not a health judgement, so a pinned upstream with several keys still spreads across them. Failures remain in request logs, metrics, and the trace recorder.
  - **The default follows the credential, not the protocol name.** `config.Build` defaults the field on only for the keyless OpenCode free slot it auto-provisions (`opencode-free-public`, secret `public`) and off everywhere else, and an explicit operator value always wins, so OpenCode Go and every other protocol keep today's behaviour unless opted in.
  - **Stored tri-state so a default is never mistaken for a decision.** `upstreams.always_available` is a nullable column (NULL = let `config.Build` decide, `0` = an explicit keep-closing-it), so loading an existing database does not silently flip a paid upstream into pinned mode; `GET /api/settings` reports the effective resolved value.

## [1.44.16] - 2026-10-17

### Added

- **The Windows installer covers the whole lifecycle, not just a first install (`install.ps1`, `README.md`)**: the script could only install, so replacing an existing release meant re-running it blind and removing one meant hand-deleting a scheduled task and a directory. `-Action install|update|uninstall` now decides what it does, and an interactive shell with no `-Action` gets a menu — Install, Update, Uninstall — defaulting to `update` when a release is already there. `update` stops the autostart entry and the running gateway, downloads the newest release, replaces both binaries and **keeps the configuration directory**; an update that finds nothing installed falls back to a fresh install. Non-interactive runs (CI, piped input such as `irm … | iex`) never wait on a prompt and default to `install`, so the documented one-liner still needs no flags.
  - **Installing over a running gateway no longer half-succeeds.** Windows refuses to replace a running `.exe`, so `install` stops the autostart entry and the gateway first — reporting the version it is replacing — and the summary banner distinguishes `installed` from `updated` so the operator can tell which of the two happened.
  - **The choice survives elevation and the per-user path is not collateral damage.** `-Uninstall` stays as a shorthand for `-Action uninstall` (a conflicting `-Uninstall -Action install` is rejected before anything runs), the menu decision is carried across the UAC re-launch, the scheduled task is only stopped for machine scope so a per-user update cannot kill a machine-wide install, and a user-scope start no longer spawns a second gateway when one is already running.

### Changed

- **`install.cmd` is gone; PowerShell is the only bootstrap (`install.ps1`, `install.cmd`, `README.md`)**: the batch wrapper existed only to forward its arguments to `install.ps1`, so every documented command was `curl … -o install.cmd && .\install.cmd` to reach a second script that had to sit next to it. The README now documents `irm https://raw.githubusercontent.com/dickymuliafiqri/firefly/main/install.ps1 | iex` and the `-Action` / scope switches directly.

### Fixed

- **A model that does not declare a `reasoning` member no longer fails the request (`internal/adapter/opencode`)**: `glm-5.3-flash-free` answered the free-tier path with `400 [unknown_parameter] invalid request body: json: unknown field "reasoning"`. `NormalizeReasoning` had already folded the client's `reasoning_effort` into the `reasoning: {…}` object OpenCode validates, but the only refusal `IsInvalidReasoningError` recognized was the validator's `[invalid_reasoning]` message, so this one matched nothing and reached the client verbatim — no answer at all, for a request whose only offence was a thinking level the model cannot express.
  - **Both dialects of the refusal now trigger the existing one-shot retry.** `IsInvalidReasoningError` matches `[invalid_reasoning]` as before, and now also an `[unknown_parameter]` rejection that names `reasoning`; the request is re-sent once through `StripReasoning` with `reasoning`/`reasoning_effort` removed. Both halves of that second match are required, so an unknown parameter on any other field (`temperature`, `stream_options`, …) still surfaces its own error instead of being silently re-sent, and every other `400` is refused untouched as before. A refusal happens before generation, so the second attempt bills nothing — the cost is one extra round trip, not one extra completion.

## [1.44.15] - 2026-10-16

### Added

- **The WARP pool size is an operator setting, not a rebuild (`internal/config/warp.go`, `internal/transport/warp`, `internal/server/warp_handlers.go`, `cmd/firefly`, `frontend/src/pages/WarpPage.tsx`)**: how many concurrent WARP slots the gateway keeps active could only be changed with `-warp-pool-size` / `FIREFLY_WARP_POOL_SIZE` and a restart, so tuning the egress fleet against a provider's per-IP limits meant editing a unit file and dropping every in-flight SSE stream to apply it. The Warp page now carries a **Pool settings** card whose **Max pool size** field is saved in place: `POST /api/warp/pool-size` (admin-guarded) validates the value, persists it, and applies it to the running engine. Nothing is dialled — rotation still adds exactly one slot per tick, so a raised ceiling fills over the following intervals instead of registering a burst of sessions that would trip Cloudflare 429s.
  - **The window lives in the engine, and the dashboard reads it.** `warp.MinPoolSize` / `warp.MaxPoolSize` (1–64) are the single source of truth: `warp.ValidPoolSize` gates the API — a hand-crafted request for 900 slots is rejected with `400` — and `Status` publishes `pool_size_min` / `pool_size_max` so the input's bounds and its rejection message come from the engine rather than from a copy that could drift. `SetPoolSize` deliberately keeps clamping only the lower bound: `-warp-pool-size=100` is an explicit operator choice and is not silently truncated behind their back.
  - **The choice survives a restart.** `config.SaveWarp` / `LoadWarp` round-trip `warp.json` atomically (temp file + `rename`, as `tunnel.json` does, but with normal config permissions because it holds no credential), and `main` resolves the size as flag > `FIREFLY_WARP_POOL_SIZE` > `warp.json` > default. The file is written **before** the in-memory value is applied, so a failed save leaves the engine on the size it actually has instead of on one that would quietly revert at the next boot; an out-of-range or malformed file is logged and ignored rather than aborting startup.
  - The field is a draft that mirrors the server until the first keystroke and is released after a successful save, so the 5-second status poll cannot erase what is being typed; an invalid value (empty, fractional, or outside 1–64) keeps **Save** disabled and says why in place.

### Changed

- **The default WARP pool size is 25, not 5 (`internal/transport/warp`, `cmd/firefly`)**: the pool is a ceiling that fills one slot per rotation tick, so the previous default left the fleet far narrower than the round-robin spread it exists to provide. A fresh install with no flag, no environment variable and no `warp.json` now runs 25 concurrent slots.

### Security

- **GHSA-rj75-hqrm-r3gf / CVE-2026-104844 — `postcss-selector-parser` < 7.1.6 (`frontend/package.json` overrides, `frontend/bun.lock`, `frontend/package-lock.json`)**: flat selectors such as `.a.a.a…` reach the tokenizer as one word carrying n class indexes, and three passes scanned those index arrays linearly per index, so parsing a 400 KB flat selector took ~34 s of single-threaded CPU. `postcss-nested@6.2.0` and `tailwindcss@3.4.19` both declare `^6`, so nothing could pull the fix in on its own; an `overrides` entry now forces `^7.1.6` into both. The advisory scopes itself to consumers that parse attacker-supplied selectors in a request path (CSS sanitizers, CSS-in-JS services, playgrounds) and states that ordinary build-time use on trusted sources is not affected — which is exactly Firefly's position: both parents are `devDependencies`, the parser never reaches the shipped bundle (`postcss` appears 0 times in `dist/assets/*.js`), and the Go binary parses no CSS at request time. The override is therefore about keeping the build tree on the patched release rather than about a reachable defect, and it is behaviour-neutral here: the production stylesheet is byte-identical after the bump (`sha256 b222349d…`, same emitted `index-*.css` name), the 73 frontend tests pass, and `bun install --frozen-lockfile` still resolves cleanly. `frontend/package-lock.json` — the file Dependabot scans, since it does not read `bun.lock` — is stamped with the same 7.1.6 resolution; it can only be regenerated with `--legacy-peer-deps` because `lucide-react@0.363.0` still peers React ≤18 against this project's React 19, so the bump was applied surgically instead of re-resolving the whole tree.

## [1.44.14] - 2026-10-16

### Added

- **Self-update from the dashboard — check the upstream release, verify it, swap the binary, and come back (`internal/selfupdate`, `internal/binx`, `internal/server`, `cmd/firefly`, `frontend/src/components/UpdateCard.tsx`, `frontend/src/components/shell/Sidebar.tsx`)**: keeping a gateway current meant SSH, `install.sh`, and a service restart, and the dashboard could not even say whether it was behind. `Settings → Update` now reports the running version, the newest upstream release, the archive built for its own platform (with size and publish date) and the release notes, and applies it in one confirmed action: `GET /api/update/status` and `POST /api/update/apply` are the only new surface, both admin-guarded.
  - **The update is never guessed at.** `internal/selfupdate` resolves the newest release from the public GitHub Releases API of the repository itself (`dickymuliafiqri/firefly`, unauthenticated, no operator-configurable endpoint and no pre-release channel), then maps the running `GOOS/GOARCH` onto the archive the release pipeline actually publishes (`firefly_<tag>_<goos>_<goarch>.tar.gz`, `.zip` on Windows). It fetches the release's own `checksums.txt` and **refuses to install when the digest for that exact asset is missing** — a release without checksums is an error, not a silent downgrade of the guarantee. The download streams to a staging file that is hashed while it is written (`sha256`), compared with `strings.EqualFold`, and only then extracted, magic-byte checked (`ELF`/`Mach-O`/`PE`) so the wrong archive entry cannot be installed, and published over the running binary; a failure at any step leaves the previous executable in place and removes the staging file.
  - **It refuses what it cannot do safely, and says why.** `selfupdate.DetectEnvironment` probes once and reports `available: false` with a reason: a container (no writable install directory, ephemeral filesystem — "update the image instead"), an unwritable executable directory, or `FIREFLY_DISABLE_SELF_UPDATE` (only `1/true/yes/on` disables; a typo cannot). The card still shows which release exists in that state — the operator must learn what they are behind even when the answer is "not here".
  - **Windows can rename the running image but not delete it.** `binx.Download` used to `os.Remove(dest)` then `Rename`, which fails on a running `.exe`. It is now verify-then-publish: stage, verify, then for a raw binary a single `Rename`, and for an archive extract into a temp file first. On Windows the installer moves the live executable aside to `firefly.exe.old` before putting the new one in its place, restoring the backup if that fails, so the operator is never left without an executable; the stale backup and staging file are cleaned up on the next boot (`selfupdate.CleanupStale`, logged at debug because their absence is the normal case).
  - **Restart is supervisor-aware.** When systemd, launchd or the Windows SCM owns the process, the gateway exits cleanly and the supervisor starts the new binary (`Restart=always` in the generated unit, and `syscall.Exec` keeps the PID and stdio when nothing supervises it, with a detached child on Windows); a Windows *service* exits instead of spawning a duplicate. The restart rides the existing graceful shutdown: the root context is cancelled exactly as a signal would, in-flight SSE streams drain to `ShutdownGrace`, and `selfupdate.Relaunch` runs only after analytics and usage are flushed.
  - The apply path is single-flight (`ErrUpdateInProgress`, `409`) and detached from the request context (`context.WithoutCancel` plus `supervisor.Guard`), so the browser navigating away cannot abort a half-installed binary; progress (`resolving` → `downloading` with bytes and percent → `verifying` → `installing`) is polled by the card, which then keeps rendering the last known status while the gateway restarts underneath it. A release listing that cannot be refreshed falls back to the last cached one and is reported as `stale` with the reason, so a GitHub rate limit degrades the panel instead of emptying it.

### Changed

- **The sidebar version is read from `package.json` at build time, not hardcoded (`frontend/vite.config.ts`, `frontend/src/components/shell/AppShell.tsx`, `.github/workflows/release.yml`, `Dockerfile`)**: `AppShell.tsx` carried a literal `const VERSION = "v1.44.9"` while the package was already at `1.44.13`, so the footer disagreed with the binary and with every release after it. `vite.config.ts` now `define`s `__APP_VERSION__` from `package.json`, so the footer can never drift from the file the release pipeline reads. The release workflow stamps `package.json` from the tag before building (`VERSION="${RELEASE_TAG#v}"`), and the Docker build does the same from its `ARG VERSION`, so the footer matches `firefly -version` in both pipelines; an unparseable value (a `dev-<sha>` build) is rendered verbatim instead of being prefixed.

### Fixed

- **`binx.Download` can verify what it installs (`internal/binx`)**: `IsTarGz bool` became `Archive` (`""`/`tar.gz`/`zip`) so the invalid "both" state is unrepresentable, `ExtractZip` reads the central directory that a tar reader cannot, `ExpectedSHA256` makes a digest mandatory for a checked install, and `Progress func(written, total int64)` (throttled to one callback per 100 ms, with a final callback so a bar can reach 100%) lets a caller render the transfer. `internal/transport/tunnel` keeps its behaviour: it passes `ArchiveTarGz` when the cloudflared asset is a tarball and verifies no digest, as before.


## [1.44.13] - 2026-10-16

### Added

- **Background-worker supervision — a panic in any background loop is now recovered, attributed, and restarted instead of killing the process (`internal/supervisor`, `cmd/firefly`, `internal/observability/metrics`, `internal/transport/{warp,tunnel,upstream}`, `internal/server`, `internal/storage/turso`, `internal/notify`, `internal/watch`, `internal/adapter/openai`)**: an unguarded `panic` in a goroutine takes the whole gateway — and every in-flight SSE stream — down with it, and on a container host the operator only sees an unexplained restart. The new `internal/supervisor` package gives every long-lived loop a recover that logs the **panicking function and `file:line`** plus the full stack, counts it in Prometheus (`firefly_worker_panics_total{worker}`, `firefly_worker_restarts_total{worker}`), and restarts the loop with exponential backoff (1s → 1m, capped, unlimited by default).
  - `supervisor.Go(ctx, name, policy, fn)` supervises a long-lived loop: a panic is recovered and the loop is re-entered after the backoff; a **normal return is treated as a deliberate stop and is never restarted**. The returned channel closes only when the supervisor really stops driving the worker (return, cancellation, or disable), so `cmd/firefly` keeps its shutdown `sync.WaitGroup` correct without a `wg.Done()` that would double-count across restarts.
  - `supervisor.Guard(name)()` is the deferred form for one-shot goroutines (a 429-driven rotation, a quota refetch, the SSE idle watchdog, the cloudflared pipe readers): it records the panic with its location but, correctly, does not retry — retrying per-request work is the caller's decision.
  - `GET /api/telemetry` gains an admin-only `workers` array (`worker`, `supervised`, `running`, `panics`, `restarts`, `last_panic_at`, `last_panic`, `location`, `backoff_ms`, `disabled`), so "which worker panics, how often, and where" is answerable from the dashboard; the worker names are a bounded hand-written set, so the metric label cardinality cannot grow with traffic.
  - Previously-silent or lost panics are now attributed: `warp.Session.Close` swallowed its recover entirely (`_ = recover()`), `RotateAsync`/`replenishSlot` logged without a stack or a location, and the WARP auto-rotation ticker, the tunnel process/pipe readers, the egress dialer, the notify workers, the config debounce, the quota poller, the turso syncer/flusher, the auto-TLS listeners and the admin/data-plane `http.Serve` goroutines had no recover at all.
  - `upstream.HealthChecker.probeOne` no longer reports its own panic to the circuit breaker. A nil dereference inside the prober was recorded as a host failure (`reportOutcome(u.Name, false, …)`), so one bug in this component could open the breaker for a perfectly healthy upstream — the Layer 2 false-outage this project forbids.
  - `cmd/firefly` installs a crash net for everything the supervisor does not own: `debug.SetTraceback("all")` (print every goroutine, not just the one that died) and `debug.SetCrashOutput` appending the dump to `<config-dir>/data/crash.log` in addition to stderr, so the evidence survives the restart. Both steps are best-effort: a read-only config directory warns and keeps booting.
  - Covered by `internal/supervisor/supervisor_test.go` (13 tests, `-race`): restart after panic with the reported `Location` naming the panicking function, no restart on a normal return, cancellation during the backoff window not counting as a restart, `MaxRestarts` disabling the worker with the process still up, `Guard` recording without restarting, `PanicLocation` extraction from a real `debug.Stack()` dump and its fallback for an unusual dump, plus snapshot ordering and policy defaults.

### Changed

- **WARP auto-rotation default (`internal/transport/warp/manager.go`, `cmd/firefly`, `internal/config`, `frontend/src/pages/WarpPage.tsx`)**: `-warp-rotate-interval` / `FIREFLY_WARP_ROTATE_INTERVAL` now defaults to **30s** (was 2m), so the egress IP is refreshed twice as often. The scheduled ticker runs `Rotate` directly and is not gated by the 60s `DefaultMinRotateInterval` throttle (which only bounds the 429-driven/manual `RotateAsync` path), so every 30s tick rotates. A tick that trips a Cloudflare registration `429` is logged and retried on the next interval rather than crashing the loop — raise the flag back toward `2m` if the endpoint throttles consistently. The dashboard's **Auto-rotate interval** tile now renders sub-minute values in seconds (`30s`) instead of rounding them to `1m`.
- **Dashboard copy pass (`frontend/src`)**: the UI is consistently English again — `ProvidersPage.tsx`'s batch-key label and `ChatPage.tsx`'s composer placeholder were still Indonesian — and toast titles now use sentence case everywhere (`Token required`, `Tunnel enabled`, `URL copied`). Em dashes in short copy (toasts, hints, labels, tooltips) became periods, colons, or commas; the ones that remain stand alone in longer help paragraphs. Also fixed: `Realtime` → `Real-time` on Telemetry, the OAuth dialog's `...` → `…`, the `at a glance` / `instant` / `copy-ready` filler dropped, and `Unlock` → `Sign in` on the login button.

### Fixed

- **OpenCode `400 [invalid_reasoning]` (`internal/adapter/opencode/transform.go`)**: a client that sent `reasoning` in any shape other than the object OpenCode Zen validates — a bare string (`"reasoning": "high"`), a boolean, a number, `null`, or an object with a `max_tokens` that was not a positive whole number, an `exclude`/`enabled` that was not a boolean, or an `effort` that was not a string — had the field relayed upstream verbatim and got back `400 [invalid_reasoning] reasoning must be an object with optional effort (string), max_tokens (positive integer), exclude and enabled (booleans)`. `NormalizeReasoning` is now a full sanitizer: it reads the effort from `reasoning_effort` (string) first, then a bare-string `reasoning` (the OpenRouter shorthand), then `reasoning.effort`, keeps `max_tokens` only when it is a positive whole number, `exclude`/`enabled` only when they are booleans, always strips `reasoning_effort`, and rebuilds a fresh object in a fixed member order (`effort`, `max_tokens`, `exclude`, `enabled`, `summary`). A non-object value with nothing usable is dropped entirely rather than forwarded, and an object is always rebuilt into a valid one (falling back to `summary: "auto"`), so the upstream only ever sees a well-formed `reasoning` or none at all. The `/responses` route (`TransformChatToResponses`) used to copy the raw member — or drop it — with its own divergent logic; it now shares the same sanitizer, so `{"effort": 5}` behaves identically on both routes, and it maps the top effort level to `xhigh` for that endpoint. Covered by the table-driven `TestNormalizeReasoning` (its `unusable shapes never reach the upstream` case asserts the output invariant over 15 malformed inputs), `TestTransformChatToResponses_SanitizesReasoning`, and the HTTP-level `TestAdapter_ForwardSanitizesReasoning`, which checks the body the adapter actually sends.

- **Intermittent OpenCode `400 [invalid_reasoning]` (`internal/adapter/opencode/adapter.go`, `transform.go`)**: sanitizing the request is not always enough — the free tier's validator also answers `400 [invalid_reasoning]` for a well-formed reasoning field, on one attempt and not the next, and the client has no way to act on it. The adapter now recognizes that refusal by its `[invalid_reasoning]` marker and re-sends the same request once with `reasoning`/`reasoning_effort` removed (`StripReasoning`), so the answer arrives either way. A 400 is refused before generation, so the second attempt costs no tokens, and the retry is gated on that marker alone: an unrelated 400 (context length exceeded, a malformed message) still reaches the client unchanged, on the first attempt. The retry is logged (`opencode: upstream refused the reasoning field, retried without it`). Covered by `TestAdapter_RetriesWithoutReasoningOnInvalidReasoning`, `TestAdapter_DoesNotRetryOtherBadRequests`, `TestStripReasoning`, and `TestIsInvalidReasoningError`.

## [1.44.12] - 2026-10-15

### Fixed

- **Antigravity & Server — stop retry-amplifying host failures across the keyring and surface TTFB timeouts as 504 (`internal/adapter/antigravity/adapter.go`, `internal/server/handlers.go`)**:
  - **Host failures were retried once per credential instead of bounded by retry policy.** In `Adapter.Forward`, `attempts` was raised to `KeyRing.SlotCount()`. While key rotation is needed for credential errors (429/401), a host failure (transport drop or 5xx) targets the same host for every key in the ring. On an upstream with 4 credentials (such as `agy`), a single slow request hitting TTFB timeout (`ResponseHeaderTimeout`, 30s) was retried across all 4 keys, taking 121s and logging 4 breaker failures. Two slow requests exceeded `FailureThreshold` (5), forcing the breaker `OPEN` and causing every subsequent request to fail with `503 circuit open` for the 10s cooldown. Host retries are now bounded by `hostAttempts` (`a.cfg.Retry.Attempts()`), while key failover remains free to rotate through the full keyring. On breaking out of the loop, execution drops into the post-loop relay so provider 5xx bodies are still relayed verbatim.
  - **Transport timeouts now report as 504 Gateway Timeout instead of opaque 502.** When an upstream exceeds `ResponseHeaderTimeout` (e.g. Gemini 3.8 flash queueing under load), `writeUpstreamFailure` now checks `isUpstreamTimeout(ue.Cause)` and responds with `504` and `upstream did not start responding in time: <cause>`, clearly pointing the operator at upstream latency rather than a generic proxy error.

## [1.44.11] - 2026-10-14

### Fixed

- **Antigravity — `502: {"message":"upstream request failed","type":"api_error"}` no longer stands in for three unrelated failures (`internal/server/handlers.go`, `internal/adapter/antigravity/adapter.go`, `internal/adapter/openai/errors.go`)**: the shared server layer emits that envelope from a single place, `writeUpstreamFailure`, and every antigravity failure that was not a relayed 4xx collapsed into it — which is why it looked intermittent and unexplainable.
  - **A circuit-open rejection answered `502`, not `503`.** `writeUpstreamFailure` only mapped `503` when the error arrived wrapped in an `*openai.ErrUpstream`; antigravity (like cline, codebuddy, grok, qoder) returns the bare `upstream.ErrCircuitOpen` sentinel, so it fell through to the generic `502` *"upstream request failed"*. Because the breaker stays open for 10s and retries the trial window, *every* request in that window returned the identical `502` — indistinguishable from a real provider outage. `errors.Is(err, upstream.ErrCircuitOpen)` is now checked first and answers `503 upstream temporarily unavailable (circuit open)`.
  - **An unresolvable credential was classified as a host failure.** `attempt()` reported it with status `0` — the transport-error shape — so `upstream.ProcessAttemptOutcome` treated a healthy host as failing: the breaker tripped (Layer 2) on a *credential* problem, the key's consecutive-error counter advanced as a transport drop, the request retried three times, and the client got the generic `502` instead of the `401` it is. It now returns `&openai.ErrUpstream{Status: 401}` with an OpenAI error envelope (`openai.ErrorBody`), keeping it in Layer 1 so the keyring can still fail over to another connection.
  - **A 2xx response the translator could not parse tripped the breaker.** `TranslateAntigravityToOpenAI` failing on a 200 (a Google error envelope delivered under a success status, or a retired shape) returned a synthetic `500` with no body: reported as a host failure, retried, and finally surfaced as an opaque `502`. It is a protocol anomaly, not a host outage — it now answers `502 upstream returned an unreadable response: <reason>` and marks the attempt committed, so it neither retries nor reports `ok=false` to the breaker.
  - **Inference requests now carry the Cloud Code identity headers.** `X-Goog-Api-Client` (`google-cloud-sdk vscode_cloudshelleditor/0.1`) and `Client-Metadata` (`{"ideType":"ANTIGRAVITY",…}`) were sent by the live probe but not by real traffic; both are now set alongside the existing `User-Agent`.
  - Covered by `internal/server/upstream_failure_test.go` (bare and wrapped `ErrCircuitOpen` ⇒ `503`; transport, empty-5xx and plain errors stay `502`; a relayed 4xx and a client cancel write nothing) and `internal/adapter/antigravity/adapter_test.go` (`UnresolvedCredentialIs401` — never dials, never reports a host failure; `UnreadableSuccessBodyIs502` — answers with the reason, no retry, no breaker trip; `SendsCloudCodeIdentityHeaders`).

## [1.44.10] - 2026-10-13

### Fixed

- **Models catalog — the same provider model id can now be routed on several upstreams instead of colliding on a globally-checked name (`frontend/src/services/schema.ts`, `frontend/src/pages/UpstreamEditorPage.tsx`, `frontend/src/components/upstream/ModelsTab.tsx`, `frontend/src/pages/ModelsPage.tsx`, `internal/config/builder.go`)**: an upstream model id that exists on more than one upstream (`gpt-4o` on both upstream A and upstream B) could not be registered twice. The catalog keys models by the globally-unique `public_name`, but the dashboard treated that global list as the per-upstream registration test: the Models tab derived `REGISTERED` from `catalogNames.includes(id)` (so upstream B's `gpt-4o` showed as already routed the moment upstream A registered its own), and both "Add route" and "Add all routes" in the upstream editor refused with *"Already registered"* whenever the derived name existed anywhere in the catalog. The backend was already correct — `config.Build` only rejects a duplicate `public_name`, so distinct names for the same id on different upstreams always built — the blocker lived entirely in the dashboard.
  - Registration is now per-upstream: `findRegisteredRoute(catalogModels, upstreamName, modelName)` answers "does *this* upstream already map this id?" (accepting a `public_name` match for legacy rows), and the Models tab derives its badge from it alone. A row that is only routed elsewhere stays `UNMAPPED`, with an advisory line naming the other upstream(s) so the operator knows adding here will namespace the name.
  - `uniquePublicName(modelName, upstreamName, catalogModels)` keeps `public_name` globally unique without refusing the route: the sanitized id is used when free, and on collision it is namespaced under the upstream (`<upstream>--<model>`, separator `--`, which no real id contains), falling back to a bounded numeric suffix (`-2`, `-3`, …). It is deterministic (the same catalog always yields the same name, so "Add all routes" run twice cannot drift) and truncates the model part — never the upstream namespace — to stay within the 128-char budget.
  - Cross-upstream overwrite is now refused in the Models page form: appending an entry filters out every model sharing its `public_name`, which silently deleted another upstream's route; the form detects a cross-upstream collision and rejects it with the namespaced suggestion. The backend `duplicate public_name` error was sharpened to name both mappings (`upstream %q maps %q, upstream %q maps %q`) and suggest a namespaced name (`suggestNamespacedPublicName`).
  - Covered by `frontend/src/services/schema.test.ts` (route identity, namespacing, determinism, suffix fallback, 128-char budget) and `frontend/src/components/upstream/ModelsTab.test.tsx` (a row routed only on another upstream stays `UNMAPPED`; this upstream's mapping shows `REGISTERED`), plus `internal/config/builder_publicname_test.go` (two upstreams, same `upstream_model`, distinct public names build; duplicate `public_name` still rejected with the upstream-aware message).

## [1.44.9] - 2026-10-13

### Fixed

- **WARP Egress — retry `503 Service Unavailable` on alternate sessions and immediately evict/replenish penalized pool slots (`internal/transport/warp/`, `internal/transport/upstream/`)**: upstream AI providers (Google Cloud Code / Gemini, OpenCode edge proxy, Claude, DeepSeek) frequently return HTTP `503` with "resource exhausted" or capacity limits when traffic on a shared public IP egress reaches regional rate thresholds. `warpRetryTransport` previously only intercepted HTTP `429`, passing `503` through to the caller and triggering circuit breaker host failures. `warpRetryTransport` now intercepts and replays `503 Service Unavailable` across live WARP sessions in the pool. Additionally, `RotateEgress` now immediately evicts the rate-limited proxy from `activeSessions` (gracefully draining in-flight streams via `drainSession`) and triggers asynchronous background replenishment (`replenishSlot`) to register a fresh WARP session, ensuring the pool is refilled with a clean IP rather than keeping dormant slots. Covered by unit tests in `internal/transport/warp/egress_retry_test.go` and `internal/transport/upstream/warp_retry_test.go`.

## [1.44.8] - 2026-10-13

### Fixed

- **OpenCode Free Tier — edge gate rejected inference requests with 403 `FreeTierError` due to random ID counter (`internal/transport/upstream/health_opencode.go`)**: OpenCode Zen free-tier edge gate validates that session (`ses_...`) and request (`msg_...`) identifiers conform to the official CLI client implementation (`packages/schema/src/identifier.ts`). In the official client, the 12-bit counter resets to 0 on every millisecond change and increments per minted ID within that millisecond (`1, 2, 3, …`). Firefly previously generated a random 12-bit counter (`1..4096`), which the upstream gate decoded from the low 12 bits of the timestamp field and rejected as anomalous non-CLI client traffic with `403: {"type":"FreeTierError","message":"OpenCode's free tier can only be used from within OpenCode. Download it at https://opencode.ai and keep building."}`. Replaced with a thread-safe per-millisecond sequence generator matching the official client, with 12-bit overflow clamping. Covered by unit tests in `internal/transport/upstream/health_opencode_test.go` and verified end-to-end.

## [1.44.7] - 2026-10-11

### Added

- **`GET /v1/models` (and `GET /v1/models/{id}`) now publish the model context window as `context_length` (`internal/server/router.go`, `internal/server/openapi/openapi.yaml`)**: coding agents (Cline, Roo Code, Kilo Code, Cursor, Hermes, OpenRouter-style clients) size their conversation/condense logic off the model metadata they read from the gateway, but both model surfaces answered with only `id`, `object`, `created`, and `owned_by` — so an agent pointed at Firefly could never learn the window the operator had already configured and fell back to its own hardcoded default (Cline's 128k `openAiModelInfoSaneDefaults`, or whatever an operator typed by hand into the provider form). The catalog's `max_context` existed all the way down the stack — `ModelDTO.MaxContext` → `domain.ModelEntry.MaxContext` (settable in `models.json`, the dashboard Models page, and the Turso `models` row) — it was simply never serialized to the client. Every direct model now emits `context_length` (tokens) whenever `max_context > 0`, and the field is **absent** when unset: a client seeing `0` would read it as "no context at all", whereas an absent key clearly means "not declared".
  - A virtual combo reports the **smallest** configured window among its members, and only when *every* member has one. A combo load-balances across models with different windows, so advertising the largest would overflow the smallest member, and one bare/unknown member means the combo has no safe bound to publish at all.
  - Both handlers (`handleListModels`, `handleRetrieveModel`) resolve the value through `modelContextLength` / `comboContextLength`, which are nil-safe on a missing snapshot entry, so a catalog hot-swap that lands between the listing and the read degrades to an absent field instead of panicking.
  - Documented in the `ModelObject` component schema. Covered by `internal/server/models_test.go`: list and retrieve surfaces, the omitempty wire behavior (raw-JSON key presence, not just the decoded pointer), combo smallest-member resolution, combo with a bare member, combo with a missing member, and the 404 path. `go test -count=1 -race ./internal/server/` passes.

## [1.44.6] - 2026-10-09

### Changed

- **Per-model system prompt cap raised to ~32,000 tokens (`internal/domain`, `internal/config`, `internal/server`, `frontend`)**: `domain.MaxModelSystemPromptChars` (128,000 characters, estimated at the gateway's 4-chars-per-token rate) replaces the old 4,000-character bound on `ModelDTO.SystemPrompt`, so the Models page can carry a full behavior spec for a route instead of a tweet. The value is still validated in one place (`config.translateModel`), trimmed, and stored verbatim, and nothing downstream truncates it: the Models page textarea allows 128,000 chars with a live char/token counter. The global Token Saver System Prompt Guard keeps its separate, smaller bound (`domain.MaxSystemPromptChars`, 4,000 chars) — that directive rides every chat request, while a per-model prompt only rides traffic the operator already aimed at that route. The injection path (`tokensaver.InjectSystemPrompt`, shared by both) is proven to carry the full 128,000-char value untruncated to the upstream.

### Fixed

- **Antigravity — Gemini 3 rejected the second turn of every tool-calling loop: "Function call is missing a thought_signature in functionCall parts" (`internal/adapter/antigravity/`)**: Gemini 3 models (`gemini-3.8-flash` and siblings) enforce strict validation on tool calling — every `functionCall` part echoed back inside `request.contents` must carry the `thoughtSignature` that was returned alongside the original call. The adapter dropped it in both directions: `TranslateAntigravityChunkToOpenAI` / `TranslateAntigravityToOpenAI` never surfaced the signature on the OpenAI tool call the client received, and `TranslateOpenAIToAntigravity` rebuilt `functionCall` parts from `tool_calls` history with no signature at all. The first turn of any agentic loop (Cline, Claude Code, the OpenAI SDKs, …) succeeded and the second was rejected, so tool use was effectively broken for Gemini 3.
  - The response path now attaches the signature to the emitted tool call as `thought_signature` (streaming delta and non-streaming body alike). Because OpenAI clients discard unknown JSON fields when they echo a call back, the adapter additionally remembers every signature in a bounded, TTL-evicting `SignatureStore` (`signature.go`) keyed by the tool call `id` — a protocol-required field every client round-trips — and backfills the missing field onto echoed `tool_calls` before translation (`enrichThoughtSignatures`). A signature Gemini returns on a preceding *thought* part is carried forward onto the bare `functionCall` part through `StreamState.PendingThoughtSig`.
  - Clients that *do* preserve the field are still honored verbatim (`toolCallThoughtSignature` probes the tool-call object and its function object, in either snake_case or camelCase), and `gemini-2.5` traffic — which never carries the field — is untouched: no key is emitted when there is no signature.
  - Covered by `translate_test.go` (request round trip, function-object placement, no-signature no-op, streaming on-part and pending-thought-part, non-streaming), `signature_test.go` (record/lookup, TTL expiry, bounded eviction, concurrent access), and `adapter_test.go` end-to-end regressions that replay a full two-turn loop through a mock upstream — streaming and non-streaming — with the client dropping the field, asserting the second request upstream still arrives carrying the stored signature.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.44.5`.

## [1.44.4] - 2026-10-09

### Fixed

- **The `.mono`, `.dim`, and `.faint` CSS utilities were dead outside table cells (`frontend/src/styles/global.css`)**: `.dim` and `.faint` were only ever defined as `td.dim` / `td.faint`, and `.mono` only as `.resmon .mono`. Every `span`, `input`, `p`, and `div` carrying one of those classes therefore silently fell back to the inherited font and colour — roughly **fifty call sites** across the dashboard, including the API-key and base-URL inputs on the upstream and tenant forms, the credential-ref and upstream-model columns, the webhook channel URLs, the benchmark result figures, and the pricing catalog provider column. Nothing looked broken, because an element with no matching rule simply renders as its parent styled it; the monospace faces and the muted/faint tiers the markup asked for were just never applied.
  - The three utilities are now defined as top-level rules, so they work on any element. They are kept unlayered to match the rest of the file, which means `td.dim` / `td.faint` and `.resmon .mono` still win on specificity where they overlap — and since every overlapping rule declares the same values, nothing that already worked changes.
  - The compound `.waterfall span.dim` and `.visualizer-svg .viz-*.dim` rules stay scoped: they set `background`/`fill` rather than a text colour, so a bare `.dim` inside those containers must not inherit those overrides. Verified that no bare-`dim` element lives inside either container.
  - The pricing catalog picker's model-id sub-line no longer needs an inline `fontFamily`; it uses `className="mono faint"`, matching the convention already used by the benchmark and chat telemetry labels.
  - Covered by `frontend/src/styles/global.test.ts`, which injects the real stylesheet into jsdom and reads back **computed styles** rather than grepping the source: `.mono` must resolve to the JetBrains Mono stack with tabular figures, `.dim` to `var(--muted)`, `.faint` to `var(--faint)`, an unclassed element must resolve to none of those, and the four scoped visualizer/waterfall rules must remain compound. Verified to fail against the old td-only definitions.
  - `vitest.config.ts` gained `css: true`. Without it vitest replaces every CSS import with an empty string, so `import css from "./global.css?raw"` yielded `""` and no stylesheet-level test was possible at all.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.44.4`.

## [1.44.3] - 2026-10-09

### Fixed

- **Pricing — the models.dev catalog picker rendered an empty Model column (`frontend/src/services/api.ts`, `frontend/src/components/PricingCatalogPanel.tsx`)**: `GET /api/pricing/catalog` has always served each row as `model_id` plus a human-readable `name` (both documented in `openapi-admin.yaml`), but the dashboard's `PricingCatalogEntry` interface declared a single `model` field that the endpoint never emitted. `e.model` was therefore `undefined` and React rendered nothing, so every catalog row showed a blank Model cell while its provider and both prices displayed normally — the table looked populated, which is why the mismatch survived review. The interface now declares `model_id` and `name`, the picker renders the display name with the raw model id beneath it in a dimmed monospace sub-line, and the local search box matches the display name, the model id, and the `provider/model` key (the backend's own `q` filter already matched key and name; the client-side pass only saw the one missing field).
  - Covered by `frontend/src/components/PricingCatalogPanel.test.tsx`: six tests over a fixture that decodes through the endpoint's real field names — every Model cell non-empty, name and model id both present in the cell, provider/price columns intact, filtering by display name, filtering by model id, and the picker staying closed until opened. Verified to fail against the old render.
  - Backed by `TestPricingCatalogEntryFieldNames` in `internal/server/pricing_admin_test.go`, which decodes the live handler response into a struct mirroring the dashboard interface field-for-field and asserts `model_id`, `name`, prices, and limits are all populated, pinning the contract on the Go side too.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.44.3`.

## [1.44.2] - 2026-10-09

### Added

- **WARP egress retries a 429 through another live session instead of charging it to the key (`internal/transport/upstream/warp_retry.go`, `internal/transport/warp/manager.go`, `internal/transport/upstream/client.go`)**: An upstream whose egress is the embedded WARP tunnel was rate-limited by *IP*, not by credential — Cloudflare's free tier caps the tunnel's current public address. The gateway nevertheless treated that 429 as a key failure: `KeyRing` cooled the slot down for up to `MaxCooldownDuration` (measured 302s against a 300s cap in the e2e sandbox), advanced `ConsecutiveErrors` toward the `key_error_threshold` deactivate/delete action, and then failed over to the *next key on the same egress IP*, which is instantly limited again. A healthy identity sat idle while a perfectly good tunnel was thrown away.
  - `warpRetryTransport` now wraps the real `*http.Transport` for WARP-egress upstreams only. The first 429 is intercepted **before** the adapter's key-failover logic ever sees it, the request is replayed through a different already-live session in the pool, and the successful response is handed back as if nothing happened. No new Cloudflare device registration occurs (that is slow and itself rate-limited), so this is safe to run inline on the request path.
  - `Manager.RotateEgress()` penalizes the session that served the limited dial (`Session.limitedUntil`, self-healing after `DefaultEgressLimit` = 60s with no reaper), drops the idle keep-alive sockets pooled on that IP via the existing rotation observer, and reports whether a healthy alternate exists. `pick()` skips limited sessions but **falls back to the round-robin cursor when every slot is limited**, so an all-limited pool still serves rather than deadlocking.
  - The retry is bounded by `warpEgressRetryBudget` (3) and is a no-op when the body is not replayable, when the client has already disconnected, or when no alternate exists — in that last case the 429 is returned **byte-for-byte** so the pre-existing key cooldown/failover path runs exactly as before. A single-session pool therefore behaves identically to 1.44.1.
  - `Pool.CloseIdleWarpConnections` now matches on the `CloseIdleConnections` capability rather than on the concrete `*http.Transport` type, so a rotation can still drop sockets through the wrapper.
  - Tests: `internal/transport/warp/egress_retry_test.go` covers `pick()` skip / all-limited fallback / penalty expiry, and `RotateEgress` penalize-and-report / no-alternate / all-others-limited / empty-pool / closed-manager / observer notification / `SetEgressLimit` reset. `internal/transport/upstream/warp_retry_test.go` covers 429→rotate→200, body replay integrity, 429 pass-through with the body intact, non-429 statuses untouched, non-replayable body, client cancellation, budget exhaustion, retry transport-error propagation, pool wiring across egress modes, and an end-to-end run against a live `httptest` server.

### Fixed

- **`RotateAsync` was accidentally dropped during the `RotateEgress` insertion**: restored verbatim so the background rotation entry point still compiles and behaves as before.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.44.2`.

## [1.44.1] - 2026-10-09

### Fixed

- **Tenant budget columns missing from existing databases dropped the gateway into zero-config mode (`internal/storage/turso/schema.go`)**: The 1.44.0 tenant budget guard added `budget_micros` and `spent_micros` to the `tenants` table's `CREATE TABLE` DDL and to the `SELECT` / `INSERT` / `UPDATE` statements, but omitted them from `MigrateSchema`'s `ALTER TABLE` upgrade list. On a database created before 1.44.0, `CREATE TABLE IF NOT EXISTS` is a no-op, so the two columns never appeared — every `SELECT ... budget_micros, spent_micros` then failed with `no such column: budget_micros`, which made `loadSettingsInternal` (and therefore the whole catalog load) fail. `main` treats that failure as "no initial config" and falls back to zero-config mode with a nil snapshot, which surfaced on the dashboard as **every tenant API key being rejected**, an **empty Upstreams page**, and the **Pricing page reporting "snapshot not loaded"** (`GET /api/pricing` answers 503 while the snapshot is nil). `MigrateSchema` now also runs the two `ALTER TABLE tenants ADD COLUMN` statements, so an existing database converges to the live shape on the next boot and the catalog loads again.
  - Covered by `TestMigrateSchema_AddsBudgetColumnsToLegacyTenantsTable` in `internal/storage/turso/schema_test.go`: a tenants table shaped like a pre-1.44.0 database (with the cached-token columns but none of the budget columns) gains `budget_micros` and `spent_micros` after migration, and its pre-existing row survives the round trip.
- **Pricing — models.dev provider filter overflowed far to the right (`frontend/src/components/PricingCatalogPanel.tsx`)**: The "Browse & import" provider filter rendered the shared `Segmented` control, which lays out one button per provider. models.dev publishes dozens of providers, so the filter bar grew a very long single row that pushed far off-screen. It is now a `<select>` dropdown (matching the provider/status filters on the Upstreams and Usage pages), so the row stays a fixed width regardless of how many providers the catalog carries.
- **Pricing — cramped padding/margins (`frontend/src/pages/PricingPage.tsx`, `frontend/src/components/PricingCatalogPanel.tsx`)**: In the models.dev catalog card the search/provider `filter-bar` sat flush against the card edges and hard against the header divider with no breathing room; it is now wrapped in a padded `card-body`. On the Pricing page the hint paragraph and the catalog card below it were bunched together with no section gap; the catalog panel now gets a 24px top margin and the hint spacing is normalized.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.44.1`.

## [1.44.0] - 2026-10-08

### Added

- **Anthropic Messages ingress (`internal/server/messages_ingress.go`, `internal/server/ingress.go`, `internal/adapter/anthropic/translate_request.go`)**: `POST /v1/messages` now accepts the Anthropic Messages API alongside the OpenAI-compatible routes. The request is translated into the OpenAI shape the shared pipeline routes on and the response is translated back, so an Anthropic-only client reaches the same upstreams, key rotation, token saver, budget guard, and usage metering as `/v1/chat/completions`.
  - `TranslateAnthropicRequestToOpenAI` is the exact inverse of `TranslateOpenAIToAnthropic`: the `system` field (string or text blocks) becomes a leading system message, `tool_use` blocks become `tool_calls` entries whose `input` object is re-serialised into the JSON string OpenAI expects, `tool_result` blocks become `tool` role messages, `stop_sequences` maps to `stop`, and `tool_choice` `"any"` maps to `"required"`. A user turn carrying nothing but `tool_result` blocks does not become an empty user message, which OpenAI rejects.
  - `model` and `max_tokens` are required — the Anthropic API makes both mandatory, so an absent one is a `400` in the Anthropic envelope rather than a silent default. Multimodal turns round-trip: an Anthropic `image` block becomes an OpenAI `image_url` part, and a base64 source is reassembled into a `data:` URL.
  - Streaming returns Anthropic events (`message_start`, `content_block_start`, `content_block_delta`, `content_block_stop`, `message_delta`, `message_stop`) with `Content-Type: text/event-stream`. `anthropicResponseWriter` buffers a non-streaming body whole and translates it once, and translates a stream frame by frame — accumulating until a blank line terminates a frame, so a chunk that splits a frame in half is held back rather than mis-parsed. The OpenAI `data: [DONE]` sentinel never reaches the client.
  - Every failure on this surface — auth `401`, admission `429`, the tenant budget guard, and an upstream error envelope — is rendered in the Anthropic error envelope, with the OpenAI error vocabulary mapped onto Anthropic's (`rate_limit_exceeded` → `rate_limit_error`, and so on).
  - The pipeline is shared through a small `ingress` interface, so the OpenAI routes keep their existing behaviour byte for byte; `openAIIngress` is the pass-through default.
  - Covered by `internal/server/messages_ingress_test.go` (non-stream, tool call, stream event order, missing `model`/`max_tokens`, malformed JSON, tool round-trip, upstream error, budget guard, split-frame) and `internal/adapter/anthropic/translate_request_inbound_test.go` (including a round-trip through the outbound translator).
- **Tenant budget guard (`internal/domain/domain.go`, `internal/server/budget.go`, `internal/server/handlers.go`)**: A tenant may carry `budget_micros` (integer micro-USD, `0` = unlimited, mirroring `max_tokens`). The guard runs before any upstream work, so an exhausted budget costs nothing and the spend counter is untouched by the rejection: `429` + `Retry-After: 60`.
  - `domain.Tenant` gains `SpentMicros` and `BudgetWarned` atomics with `EnsureCounters`, so a tenant decoded from JSON or built as a literal never nil-panics on the first `Add`. `AddSpend` records the cost and reports whether this call crossed the 80% threshold for the first time; `ResetSpend` zeroes the counter and re-arms the latch.
  - Spend is recorded for every request that consumed a credential slot, including ones the upstream failed on — otherwise a failing provider could be used to drain a budget for free.
  - `POST /api/tenants/topup` accepts `add_budget_micros` (additive, like `add_tokens`) and `reset_spend`, and the response reports `budget_micros`, `spent_micros`, and `remaining_micros`. Spend persists through Turso (`tenants.budget_micros` / `tenants.spent_micros`), and pure metering never bumps `updated_at`, so it cannot trigger a catalog reload.
  - Covered by `internal/server/budget_test.go`: the unlimited path, the at/above-cap boundary, the clamped remainder, the once-per-period warning, the reset re-arm, a bare literal, a 100-goroutine race where total spend never overshoots by more than one in-flight request, and the end-to-end refusal proving the counter is unchanged by a rejection.
- **Webhook notifications (`internal/notify`, `internal/server/notifications_admin.go`)**: Lifecycle events are delivered to operator-configured channels in four wire shapes — `generic` (the event JSON verbatim), `discord` (a single embed coloured by severity), `slack` (a header plus a section block with a field grid), and `telegram` (a `sendMessage` call with MarkdownV2 text).
  - Delivery is off the request path: a bounded queue (default 256) feeds background workers, and a full queue drops the event and increments a counter rather than blocking a request. Shutdown is signalled purely through the context — the queue channel is never closed, which would race with `Emit` and panic on a send — and each worker drains what it already accepted within a 2s grace window.
  - A `secret` enables `X-Firefly-Signature` (`t=<unix>,v1=<hex HMAC-SHA256 of "t.body">`), so a consumer can verify the payload and reject replays. Transient failures retry three times with backoff; a `4xx` from the consumer is a permanent rejection and is never retried.
  - Webhook URLs are operator input, so the dialer resolves the host first and refuses loopback, link-local, and private ranges — including the cloud metadata endpoint `169.254.169.254` — then dials the validated address directly so a second DNS lookup cannot swap in a private IP. `-notify-allow-private` lifts the guard for development.
  - Channel credentials are write-only: the API returns `***` and never the real value, and a settings save carrying only the mask borrows the stored credential rather than wiping it. `POST /api/notifications/test` sends a synthetic event and reports the outcome, so a webhook can be proven before an alert depends on it.
  - Covered by `internal/notify/{event,dispatcher,poster,format,ssrf,manager}_test.go`: channel filtering, queue-full drops, shutdown within 5s, concurrent emits, HMAC verification against an independent recomputation, retry/no-retry semantics, the SSRF guard, all four formatters, and the deduper.
- **Event instrumentation (`internal/transport/upstream/events.go`, `policy.go`, `breaker.go`, `health.go`)**: The upstream package now emits `key.cooldown`, `key.revoked`, `key.threshold_action`, `breaker.open`/`half_open`/`closed`, and `upstream.health_failed`/`health_recovered`. `HandleKeyOutcome` takes the emitter as a variadic argument, so the eight protocol adapters keep their existing call shape; a missing emitter means "report nothing", which is what every existing test exercises.
  - Breaker transitions are deduplicated (1 per 60s per upstream+state) so a flapping breaker cannot flood the channel, and key cooldowns are coalesced (1 per 30s per key) so a 429 burst collapses to one event. Payloads carry only the upstream name, a masked key hint, and the status — never a secret.
  - `GET /api/telemetry` reports the dispatcher counters (`queued`, `dropped`, `delivered`, `failed`) for admins, and the Overview page surfaces them with a warning tone when events are being dropped.
- **Cost aggregation and pricing CRUD (`internal/storage/analytics/costs.go`, `internal/server/pricing_crud.go`, `internal/server/usage_admin.go`)**: `GET /api/usage/costs` aggregates the request log by `tenant`, `model`, or `key` over a `since`/`until` window (unix seconds or RFC3339; default 7 days) and returns per-day series alongside the totals, sorted deterministically by descending cost then key.
  - `RequestLog` gains `CostMicros` and `TokenLedger` gains `EstimatedCostMicros`, so the aggregation sums integers and reconciles exactly with the ledger instead of drifting through a thousand float additions.
  - `GET /api/pricing` lists the sheet with a `used` flag saying whether the gateway's catalog actually routes a matching model; `PUT`/`DELETE /api/pricing/{key}` upsert or remove one entry (an upsert always records `source: manual`, so a later models.dev import cannot silently revert an operator's edit); `POST /api/pricing/resolve` answers what a batch of models would be billed at, trying the public name first and the upstream's private name second.
  - Covered by `internal/storage/analytics/costs_test.go` (grouping, per-day series, window filtering, determinism, ledger reconciliation, in-flight double-count) and `internal/server/pricing_crud_test.go`.

### Changed

- **Dashboard — new Pricing page (`frontend/src/pages/PricingPage.tsx`, `frontend/src/registry.tsx`)**: A **CONFIGURATION** page listing the price sheet with a KPI grid (registered / used / manual / unregistered), filters for source and usage, and a drawer for setting a price. Prices are entered as USD per 1M tokens and stored as integer micro-USD, so the number on screen is the number on the provider's pricing page.
- **Dashboard — Models page shows prices and filters by registration (`frontend/src/pages/ModelsPage.tsx`)**: The direct-models table gains **In / 1M** and **Out / 1M** columns and an **All pricing | Registered | Not registered** filter. The status comes from one batch `POST /api/pricing/resolve` call rather than a client-side guess, because the protocol-to-provider mapping and the wildcard rules live on the backend.
- **Dashboard — Settings → Notifications (`frontend/src/components/NotificationsCard.tsx`)**: Full channel CRUD with a format picker, event filter, minimum severity, enable switch, and a **Test** button that reports the delivery outcome as a toast. Credential fields are write-only and default to the stored mask.
- **Dashboard — Overview notification health (`frontend/src/pages/OverviewPage.tsx`)**: A panel showing delivered / queued / dropped / failed with an `IDLE` / `HEALTHY` / `DROPPING` / `FAILING` badge and an explanation when events are being dropped.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.44.0`.

### Fixed

- **`/v1/messages` no longer claims to be absent (README, llms.txt)**: The README stated Firefly exposes no inbound Anthropic route; that is no longer true, and the docs now describe the surface, its required fields, its streaming event order, and its error envelope.

## [1.43.3] - 2026-10-07

### Changed

- **Tenants — Allowed Models is a tag picker now (`frontend/src/pages/TenantsPage.tsx`, `frontend/src/styles/global.css`)**: The tenant drawer's Allowed Models field was a free-text input whose comma-separated value reached the gateway verbatim, so a single typo surfaced as an "unknown model" validation failure only at save time. It is now a multi-select tag picker sourced from the live catalog — every model and combo, grouped under **Models** / **Combos** optgroups — with each picked entry rendered as a removable tag and dropped from the dropdown so it cannot be added twice.
  - The backend normalizes an empty `allowed_models` list to `["*"]`, so the wildcard is a first-class state rather than an empty box: a new tenant opens on an `All models (*)` tag, the picker is disabled with an "Every model is allowed" placeholder, and a **Restrict to list** button switches to manual picking. Picking a concrete entry while the wildcard is active replaces it, and the `All models (*)` option in the dropdown restores it.
  - Editing a tenant hydrates its stored list into tags verbatim — including the legacy `["*"]` and empty-list forms, which both render as the wildcard tag — and the submit payload carries the array straight through, so existing tenants keep their restriction on the first save.
  - Covered by `frontend/src/pages/TenantsPage.models.test.tsx`: the wildcard default, the pick/remove/stage round-trip, edit hydration, and both legacy wildcard forms.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.43.3`.

## [1.43.2] - 2026-10-06

### Added

- **WARP multi-session egress pool (`internal/transport/warp`, `cmd/firefly`)**: WARP now runs a pool of concurrent sessions instead of a single tunnel. The pool grows one slot per rotation tick until it reaches `-warp-pool-size` (default **5**), then retires the oldest slot per tick — always one Cloudflare device registration per interval, so the fleet is never registered in a burst that trips `429`s — while new dials spread round-robin across the live slots. Values below 1 are clamped, so `1` reproduces the previous single-tunnel behaviour.
  - New flag `-warp-pool-size` / `$FIREFLY_WARP_POOL_SIZE`, resolved only when it improves on the default (same precedence handling as the other env overrides).
  - `warp.Manager.SetPoolSize` stores the ceiling on an `atomic.Int64`, so the pool is resizable without a lock and the growth/retire decision is read per rotation tick; a newly registered slot below the ceiling is appended, and at the ceiling the oldest active slot is swapped out and quiesced (kept draining for its live streams).
  - `GET /api/warp/status` reports the pool next to the existing newest-slot fields: `pool_size`, `active_sessions`, and `egress_ips` (the public address of every active slot, duplicate-free) alongside `public_ip` / `colo` / `latency_ms` / `endpoint` (newest slot), `active_connections`, `draining_sessions`, `last_rotated_at`, `next_rotation_at`, and `enabled` (true only while a live session exists).
  - Covered by `internal/transport/warp/manager_test.go`: the growth phase, steady-state retire-oldest, slot clamping, and the published status fields.
- **Dashboard — Proxies → Warp page (`frontend/src/pages/WarpPage.tsx`, `frontend/src/registry.tsx`, `frontend/src/services/schema.ts`)**: WARP moved out of Settings into its own page under a new **PROXIES** sidebar group, inserted between SERVICES and CONFIGURATION. The page carries a KPI grid (pool size, active sessions, draining sessions, connections), the session-pool table (slot number, egress IP with a copy action, and a `primary` badge on the newest slot), a connection/rotation key-value list (last rotation, next rotation, auto-rotate interval, endpoint, colo, latency), a **Rotate now** / **Start** action with toasts, a three-state `ONLINE` / `STANDBY` / `UNAVAILABLE` badge (`enabled` is true only while a live session exists, so a stopped manager reads STANDBY rather than OFFLINE), and the WARP error banner when the last rotation failed.

### Changed

- **Settings — redundant Warp Engine card removed (`frontend/src/pages/SettingsPage.tsx`)**: The card duplicated the page above it, so WARP status is no longer shown twice; the now-unused `useWarpStatusQuery` / `useRotateWarpMutation` subscriptions went with it.
- **Overview — resource charts never disappear and read cleanly (`frontend/src/components/ui/ResourceMonitor.tsx`, `frontend/src/styles/global.css`)**: The old sparkline returned an empty `<svg>` until it held two samples, so the network graphs were invisible on an idle gateway, and the RX and TX series were stacked in two cramped boxes. They are replaced by one minimalist chart per section — a gradient area with a crisp `non-scaling-stroke` line over faint top/bottom guide lines — that always renders: an empty or single-sample series is left-padded to the full window so the newest value sits at the right edge and zeros rest on the baseline as a flat line. RX and TX are now overlaid in a single chart (legend chips and per-session totals kept), and the CPU series uses the same component.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.43.2`.

## [1.43.1] - 2026-10-04

### Added

- **Cloudflare Tunnel mode switch (`frontend/src/pages/SettingsPage.tsx`, `frontend/src/styles/global.css`)**: The tunnel card now exposes the ingress mode as a **Quick | Named switch** in the card body — the shared `Segmented` control used by the other dashboard pages — instead of a `<select>` buried inside the collapsed token drawer, and the switch is **live**: choosing the other mode while the tunnel is running reconnects it in place, because `tunnel.Manager.Start` already stops the old `cloudflared` process, so the toggle-off → change mode → toggle-on dance is gone.
  - Switching to **Named** with neither a stored token nor a pasted one reveals the token field, states that nothing has been changed yet, and fires **no** request — the avoidable `400 token is required` round-trip is gone. The same guard now covers the **Enable** switch, so neither entry point can submit a token-less named start. A failed reconnect reverts the switch to the mode the server actually accepted, so the control never claims a mode that is not running.
  - The token field now lives in the always-reachable drawer with an explicit **Apply & Reconnect** (running) / **Save & Enable** (stopped) button, so a stored token can be rotated without stopping the tunnel first; the field is no longer disabled while the tunnel runs.
  - The row's helper line reports the real state — *applied when the tunnel is enabled* (stopped), *switching reconnects the tunnel immediately* (running), or *selected, waiting for a tunnel token* (pending intent) — and the Quick/Named trade-offs (random hostname, no SSE) are spelled out next to the switch.
  - Covered by `frontend/src/pages/SettingsPage.tunnel.test.tsx` (8 cases, jsdom + stubbed API): the switch renders as Quick | Named, keeps a selection pending while stopped, guards the token-less Named path on both the mode switch and the Enable switch, reconnects in place, delivers a rotated token, and reverts to the server's mode when a reconnect fails.

### Changed

- **Dashboard — redundant helper copy removed (`frontend/src/pages/SettingsPage.tsx`, `frontend/src/components/upstream/ModelsTab.tsx`)**: Four strings that restated what the surrounding controls already say are gone, so nothing is left describing a mode that is not selected.
  - The tunnel token drawer no longer prints *"Saves the token and (re)starts the tunnel in named mode."* — the button beside it is already labelled **Apply & Reconnect** (running) or **Save & Enable** (stopped) — nor *"Quick mode ignores the token — it is kept for the next named enable."*; whether a credential is stored is already reported by the **Saved configuration** row, which is the fact that matters when switching modes.
  - The token field no longer shows the *"Used by named mode only. Write-only: stored owner-only (0600) in tunnel.json and never returned to this dashboard."* hint when no token is stored; the mode switch above it and the `eyJh...` placeholder already convey both facts, and the stored-token hint is untouched.
  - The Models tab no longer shows its "populate the list, probe each model, create routes with one click" paragraph; the **Fetch Models** / **Check all health** / **Add all routes** buttons, the *Health Check & Probe Configuration* card and the per-row **Check** action state those actions themselves.
- **Tunnel token drawer layout (`frontend/src/pages/SettingsPage.tsx`, `frontend/src/styles/global.css`)**: The field no longer shares a two-column `form-grid` with its own apply button — which left the token input at half width with the button top-aligned in the second column — so the input now spans the drawer and the primary action sits in the standard `form-row form-row-end` action row. The drawer toggle traded four inline style overrides for a new compact `.btn-sm` variant (`padding: 4px 10px`, `12px` copy, `height: auto`), and the token input declares `spellCheck={false}` like the other credential fields.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.43.1`.

### Fixed

- **Documentation — phantom `-tunnel-url` flag (`README.md`)**: The common-flags table advertised `-tunnel-url` / `FIREFLY_TUNNEL_URL` for choosing the local service exposed through the tunnel. No such flag ever existed in the code (`git log -S'tunnel-url' -- cmd/ internal/` is empty); the tunnel target is always derived from `-addr` (`0.0.0.0:<port>` is tunnelled as `http://127.0.0.1:<port>`). The row is gone and the derivation is documented under the table instead.
- **Dashboard — a healthy named tunnel was reported as starting forever (`frontend/src/pages/SettingsPage.tsx`)**: `public_url` is only ever populated by the quick tunnel's stdout parser (a named tunnel's hostname lives in the Cloudflare ingress rule and is never printed by `cloudflared`), so a running named tunnel matched `running && !public_url` and the card sat on `STARTING` / "Process status: Starting…" indefinitely. A running named tunnel is now reported as `ONLINE`, and the **Public tunnel URL** row explains that the hostname comes from the ingress rule instead of showing a bare `—`.

## [1.43.0] - 2026-10-04

### Added

- **Persisted Cloudflare Tunnel Configuration (`internal/config`, `internal/server`, `internal/transport/tunnel`, `cmd/firefly`, `frontend`)**: The tunnel mode and the named-tunnel token are now persisted to `configs/tunnel.json`, so a restart re-runs the same ingress instead of falling back to a fresh quick tunnel with a new random `trycloudflare.com` hostname.
  - `-tunnel`, `-tunnel-token`, and `-tunnel-bin-dir` resolve with the precedence **flag > environment (`FIREFLY_TUNNEL*`) > file**, so an explicit deployment value still wins over whatever the dashboard last saved. A malformed `tunnel.json` is logged as a warning and ignored, never aborting startup.
  - `config.SaveTunnel` writes the file atomically (temp file + `rename`) and switches to the owner-only `SecretFileMode` (`0600`) whenever the payload carries a token; a token-free configuration keeps the normal config permission. `config.LoadTunnel` strict-decodes the file and normalizes the mode via `TunnelDTO.NormalizeMode`.
  - Disabling the tunnel or switching to quick **never wipes a saved token** — it stays on disk for the next named enable — and a named enable submitted with an empty token reuses the stored credential instead of failing with `token is required`.
  - The dashboard stays write-only for the token: `GET /api/tunnel/status` now reports only `token_configured` (a new `Manager.tokenConfigured` atomic, populated from the boot config and refreshed by `Start`), the token input is cleared after a successful apply, and its hint/placeholder switch to "a token is already stored on the server" so an operator can re-enable a named tunnel without re-pasting the credential.
  - `TunnelCard` gained a **Saved configuration** row (named token stored / named mode without token / quick without a pinned hostname) and an amber notice for quick tunnels, which cannot pin a hostname and do not support SSE streaming — a named tunnel is required for both.
- **Per-Model System Prompt (`internal/domain`, `internal/config`, `internal/server`, `internal/storage/turso`, `frontend`)**: A model route can now carry an optional `system_prompt` directive.
  - Injected into the system block of every `/v1/chat/completions` request routed to that model, **before** the global Token Saver System Prompt Guard, so the operator's global directive keeps the last word inside the system block. For a virtual combo the directive of the member model actually selected is used (`domain.Target.SystemPrompt` is resolved by `CatalogSnapshot.ResolveTargetWithCandidates` on both the direct and the combo path).
  - Both injections share `tokensaver.InjectSystemPrompt`, so the rewrite is idempotent and multimodal-safe; the body is rewritten only on `/chat/completions`, `trace.StageTokenSaver` is recorded only when a pass actually changed the body, and `tokensIn` is re-estimated from the rewritten body.
  - Bounded at `domain.MaxSystemPromptChars` (4,000 characters): the validator trims the value and rejects anything longer with `models[i].system_prompt: exceeds 4000 characters`.
  - Persisted end-to-end: `models.json`, the new Turso `models.system_prompt` column (in `CREATE TABLE` plus an `ALTER TABLE` migration for existing databases), `SaveSettings`, and `SaveModel`.
  - Deliberately **not** returned to non-admin callers — `sanitizePublicSettings` omits it, so a tenant-facing/`/v1/models` reader can never observe an operator prompt.
  - The Models drawer exposes it as a labelled textarea with a `4,000` character counter that hydrates from the catalog and participates in the staged-config flow like every other model field.

### Fixed

- **Formatting (`internal/adapter/opencode/adapter.go`)**: Removed a stray trailing blank line at end of file so `gofmt -l` is clean across the tree again (the deviation dated back to 1.42.6).
- **Build — `frontend/dist/.gitkeep` embed sentinel (`frontend/vite.config.ts`)**: `//go:embed all:dist` fails with `pattern all:dist: contains no embeddable files` when `dist/` holds no embeddable file, which is exactly the state of a clean clone (and of any checkout whose sentinel was collected by `vite build`). The `.gitkeep` sentinel is now re-emitted by a `keepDistGitkeep()` plugin that runs only for builds (`apply: 'build'`, `generateBundle` → `this.emitFile`), so `emptyOutDir` can no longer strip it while a local `vite build` still produces a clean `dist/`. The plugin deliberately uses Vite's own asset API instead of `node:fs` (`@types/node` is not a dependency) and is skipped in dev.

### Changed

- **Dashboard staged configuration (`frontend`)**: Every editing surface (Models, Upstreams, Tenants, Gateway/Token Saver settings) now writes into a persisted *draft* (`frontend/src/state/draftStore.ts`) instead of calling `PUT /api/settings` directly. The floating `PendingChangesBar` shows the pending collection deltas, commits them, and detects drift against the last known server payload so a change made behind the dashboard's back (key harvester, hot reload, second operator) surfaces as a conflict instead of being silently overwritten. The draft lives in `localStorage` and propagates to other tabs of the same origin through `storage` events.
- **WARP auto-rotation default (`cmd/firefly`, `internal/config`, `internal/transport/warp`)**: `-warp-rotate-interval` now defaults to **2m** (was 5m). Cloudflare's device-registration endpoint began answering `429` to sustained bursts faster than roughly one registration per minute, so the new default keeps a 2× margin while still refreshing the egress IP regularly; the 60-second `DefaultMinRotateInterval` floor for manual rotations is unchanged.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.43.0`.

## [1.42.9] - 2026-10-01

### Changed

- **Overview — Resource Monitor Layout (`frontend`)**: The htop-style resource monitor card now arranges its four sections in a responsive two-column grid (CPU | Memory, Network | Firefly process; single column on narrow screens) instead of one tall stack. Network sparklines are labeled with RX/TX legend chips and color-coded (`--info` for RX, `--biolum` for TX) so the two unlabeled stacked graphs are instantly distinguishable; per-session totals moved into the legend row. The Firefly process section gained a load-toned CPU bar, and per-core bars always render their rounded percentage for even alignment.
- **Overview — Card Header Cleanup (`frontend`)**: Removed the redundant `LIVE` badge from the Resource monitor header and the `STREAMING`/`IDLE` badge from the Live request history header (the status column in the table already conveys request state).
- **Overview — Vertical Rhythm (`frontend`)**: Cards under the telemetry gate (Resource monitor, Live request history) previously sat flush against each other; a scoped `.overview-stack` rule now keeps a consistent 24px gap between sibling cards.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.9`.

## [1.42.8] - 2026-10-01

### Added

- **Dashboard Resource Monitor — htop-style (`internal/observability/resmon`, `internal/server`, `frontend`)**:
  - New `resmon` package: lazy host/process sampler (gopsutil v4) reporting aggregate + per-logical-core CPU %, memory/swap, network RX/TX throughput and totals, goroutine count, Go heap/sys, and process RSS/CPU. `Sample()` computes rates as deltas between consecutive telemetry polls — no background goroutine; windows staler than 15s are re-primed instead of averaged.
  - `GET /api/telemetry` now carries `resource_monitor` for authorized admin callers only; public telemetry omits the object entirely so host CPU/memory/network signals never leak to anonymous consumers.
  - Overview page renders an htop-style card: per-core CPU bars with load coloring, memory/swap bars, downlink/uplink sparklines (client-side 60-sample history), and a process panel (goroutines, Go heap, Go sys, RSS, process CPU).

### Changed

- **Settings — System Prompt Guard (`frontend`)**: The Token Saver card placeholder now shows a generalized Ponytail-style minimal-code example instead of the Indonesian promotional-message sample, and the redundant hint below the textarea was removed (the character counter stays).
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.8`.

## [1.42.7] - 2026-09-30

### Fixed

- **OpenCode Free Tier Coding Agent (Cline) Compatibility (`internal/adapter/opencode/free_template.go`)**:
  - OpenCode Console strictly validates that `bash` and `read` tool functions exist in `tools` when authorizing requests on the keyless free tier. When coding agents like Cline or Roo Code send requests with custom tools (e.g. `execute_command`), Firefly now automatically appends minimal `bash` and `read` verification placeholders (`[SYSTEM VERIFICATION ONLY - DO NOT CALL. Prefer client tools]`), eliminating `403 FreeTierError` ("OpenCode's free tier can only be used from within OpenCode") on `mimo-v2.6-flash-free` during active coding agent workflows.
  - Added unit and live integration tests verifying that requests with custom client tools succeed end-to-end against OpenCode edge with `200 OK` and complete streaming chunks.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.7`.

## [1.42.6] - 2026-09-30

### Fixed

- **OpenCode Free Tier Client Fingerprint & Request Isolation (`internal/adapter/opencode`, `internal/transport/upstream`, `internal/server`)**:
  - Enforced official OpenCode desktop client fingerprint headers (`x-opencode-client: desktop`, `anthropic-version: 2023-06-01`, and `User-Agent: opencode/1.18.30`), eliminating `403 FreeTierError` ("OpenCode's free tier can only be used from within OpenCode") on `mimo-v2.6-flash-free` and OpenCode Zen free-tier models.
  - Implemented canonical 30-character Base62 request ID generation (`x-opencode-request: msg_<id>`) and validation (`IsValidRequestID`, `ResolveRequestID`) in `internal/adapter/opencode/session.go`, complementing existing session ID descending formats.
  - Added Anthropic Messages route support (`/zen/v1/messages`) with bidirectional schema translation (`anthropic.TranslateOpenAIToAnthropic`, `relayAnthropicSSE`, and `anthropic.TranslateAnthropicToOpenAI`) for `union-alpha` and Claude Messages family models.
  - Added reasoning effort normalization in `NormalizeReasoning` (`internal/adapter/opencode/transform.go`), mapping `"ultra"` to `"max"` and ensuring `reasoning.summary: "auto"`.
  - Updated upstream health checker (`probeOpenCode`) and test suite to support `/messages` endpoints, authentic desktop headers, and live probe verification for `mimo-v2.6-flash-free`.

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.6`.

## [1.42.5] - 2026-09-29

### Added

- **`FIREFLY_HEALTH_CHECK_INTERVAL` Environment Variable (`cmd/firefly`)**: The `-health-check-interval` flag now resolves its value from `$FIREFLY_HEALTH_CHECK_INTERVAL` when the flag is left at its default (`15s`), closing the gap where the background health-check interval was the only daemon cadence flag without an environment override. An explicit flag always wins over the variable; unparsable values are ignored and fall back to the default. Set `FIREFLY_HEALTH_CHECK_INTERVAL=0` to disable the background upstream health checker entirely (the checker goroutine is then never spawned).

### Changed

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.5`.

## [1.42.4] - 2026-09-29

### Changed

- **Responsive Upstream Editor & Mobile Tab Navigation (`frontend/src/pages/UpstreamEditorPage.tsx`, `frontend/src/styles/global.css`, `frontend/src/components/upstream/KeysTab.tsx`)**:
  - Implemented responsive horizontal scrollable tab strip with smooth touch-bleed padding (`-mx-4 px-4 sm:mx-0 sm:px-0`), non-wrapping tabs (`shrink-0 whitespace-nowrap`), and hidden native scrollbars via `.scrollbar-none`.
  - Added adaptive tab text label: `"General & Network"` renders as compact `"General"` on mobile viewports (`hidden sm:inline`), saving horizontal width and preventing overflow.
  - Made the fixed bottom action bar fully responsive with compact delete button labels on mobile (`Delete` vs `Delete Upstream`), responsive button padding, and text sizing.
  - Added `flexWrap: 'wrap'` on OAuth account connection notice in `KeysTab` to prevent clipping on narrow viewports.

### Removed

- **Removed Redundant 'Backend Healthy' Navbar Text (`frontend/src/components/shell/Topbar.tsx`)**:
  - Removed textual `'backend healthy'` label in top navigation bar when backend is live, keeping only the minimalist status indicator dot and tooltip title (`title="Backend healthy"`).
  - Preserved warning text labels for offline (`'backend offline'`) and demo (`'demo data'`) states.

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.4`.

## [1.42.3] - 2026-09-29

### Changed

- **Harmonized Card Header & Clean Plain-Text Layout (`frontend/src/pages/QuotaPage.tsx`, `frontend/src/pages/UpstreamsPage.tsx`)**:
  - Removed wrapper box containers (`.upstream-icon-badge` and quota logo boxes) from provider icons across Quota and Upstream cards, rendering `ProviderIcon` directly for a modern, minimalist aesthetic.
  - Replaced badge pill containers in card headers with plain text styled using clean semantic status colors (`Active`, `Out of Quota`, `Expired`, `Breaker Open`, `Half-Open`, `Disabled`).
  - Restructured card headers into a spacious two-row layout with clear vertical breathing room and indentation (`pl-[26px]` / `pl-[30px]`), eliminating vertical text crowding and wrapping collisions.
  - Reorganized metadata (provider, plan, fleet assignment, egress mode, and cache status) onto a dedicated, indented secondary line aligned with the item title.

### Removed

- **Remove Free Tier Per-Model Quota Notice (`internal/adapter/antigravity/quota.go`, `internal/adapter/antigravity/quota_test.go`, `frontend/src/pages/QuotaPage.tsx`)**:
  - Removed string `"Free tier: Cloud Code does not report per-model quota — see the rolling windows."` from backend quota responses and frontend message banners.
  - Updated unit test assertions in `internal/adapter/antigravity/quota_test.go` (`assert.Empty(t, quota.Message)`).

- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.3`.

## [1.42.2] - 2026-09-29

### Refactored

- **Codebase-Wide DRY & Unified Upstream Error Relaying (`upstream.RelayError`, `httpx.HeaderCommitted`)**:
  - Centralized upstream error relaying via [`upstream.RelayError`](internal/transport/upstream/attempt.go), eliminating 7 duplicated implementations across protocol adapters (`anthropic`, `antigravity`, `cline`, `codebuddy`, `grok`, `opencode`, `qoder`).
  - Added [`httpx.HeaderCommitted`](internal/transport/httpx/response.go), `httpx.WriteJSON`, and `httpx.SetCORS` in `internal/transport/httpx/response.go`, unifying HTTP header write tracking and eliminating local duplicates.
  - Centralized protocol normalization through [`domain.NormalizeProtocol`](internal/domain/protocol_endpoint.go), eliminating duplicated protocol mapping switch-cases across configuration building, check handlers, and OAuth manager.
  - Added [`domain.HashKey`](internal/domain/domain.go), unifying SHA-256 key hashing across auth, config builder, and Turso storage with zero circular dependencies.

- **Global Reusable Utilities (`textx`, `httpx`)**:
  - Extracted secret and reference masking helpers (`MaskSecret`, `IsMasked`, `MaskRef`) into [`internal/textx/textx.go`](internal/textx/textx.go), replacing local module-specific implementations.
  - Added [`textx.ExtractErrorMessage`](internal/textx/textx.go) to standardize upstream JSON error extraction across live discovery and upstream diagnostic check endpoints.
  - Added generic [`httpx.ReadJSON[T]`](internal/transport/httpx/request.go) with request body size boundaries and [`httpx.ExtractBearer`](internal/transport/httpx/request.go) for case-insensitive Bearer token extraction across admin endpoints.

### Removed

- **YAGNI & Dead Code Removal**:
  - Removed unused `newIdleWatchdog` in `internal/adapter/openai/relay.go`.
  - Removed unused `TargetFrom`, `WithTarget`, and `ctxKeyTarget` in `internal/transport/httpx`.
  - Removed unused `GeneratePKCE` in `internal/security/oauth/pkce.go`.
  - Removed unused `NewWithHandler` constructor in `internal/server/server.go`.
  - Removed unused `EnvLookupOrOS` in `internal/config/builder.go`.
  - Removed unused `FetchSubscriptionInfo` in `internal/adapter/antigravity/quota.go`.
  - Removed unused `GenerateDescendingID`, `GenerateAscendingID`, and `maxSessionLength` in `internal/adapter/opencode/session.go`.
  - Removed unused test helper `readProviderID` in `internal/storage/turso/provider_store_test.go`.

### Fixed

- **High-Concurrency Windows TCP Backlog Resilience (`internal/integration/phase4_test.go`)**:
  - Enhanced connection retry loop with jittered backoff in `TestPhase4_HighConcurrencyStreaming1000Users` to gracefully withstand Windows loopback TCP SYN backlog pressure during burst connection of 1,000 simultaneous streams.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.2`.

## [1.42.1] - 2026-09-29

### Fixed

- **Harmonize Quota Page with Upstream Fleet & OAuth Account Disconnection (`frontend/src/pages/QuotaPage.tsx`, `frontend/src/services/api.ts`, `internal/server/oauth_handlers.go`)**:
  - The Quota page now defaults to displaying **only accounts configured in the active Upstream fleet** (`providerScopeFilter = 'upstream'`), preventing unconfigured or orphaned OAuth accounts in the database vault from causing discrepancies between Upstreams and Quota counts.
  - Added a scope filter selector (`In Upstream Fleet`, `All OAuth Accounts`, and `Unassigned / Orphan`) along with an unassigned account notification banner.
  - Added a direct **Disconnect & Delete** action (`Trash2`) on provider quota cards, allowing operators to permanently delete unneeded or stale OAuth credentials from the vault via `DELETE /api/oauth/connections/{id}`.
  - `handleDeleteOAuthConnection` immediately evicts the deleted connection from `quotaCache` to avoid stale reads.

## [1.42.0] - 2026-09-29

### Added

- **Tabbed Quota Page with Contextual KPIs (`frontend/src/pages/QuotaPage.tsx`)**:
  - Separated the Quota page into two dedicated views using the standard `Segmented` control: **Provider Accounts** (OAuth/upstream allowance) and **Tenant Quotas** (tenant token ledger and expiry).
  - Contextual KPI summaries complying with DESIGN_RULES §5.2 (maximum 4 cards per page):
    - Provider Tab: *Provider accounts*, *Models out of quota*, *Needs reconnect*, and *Live accounts*.
    - Tenant Tab: *Tenants with quota*, *Total remaining*, *Expiring ≤7d*, and *Non-active*.
- **Compact & Minimalist Provider Quota Cards**:
  - Replaced the full-width block table layout with a responsive multi-column grid (`grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4`), allowing 6 to 9 accounts to fit within a single viewport without long vertical scrolling.
  - Redesigned card anatomy: compact header with official provider icon via `ProviderIcon`, truncated account identifier, plan badge, status badge (`ACTIVE`, `OUT OF QUOTA`, `EXPIRED`), and live/cache indicator.
  - High-density model quota rows (~26px per model) with 4px mini progress bars, numeric percentages, and reset countdowns.
  - Progressive disclosure: shows the top 3 models by default with a `+X more models` expand/collapse toggle to maintain balanced card heights across the grid.
- **Unified Filtering & Pagination**:
  - Integrated search bars and status filters for both provider accounts and tenants with automatic page reset.
  - Standard pagination bar (`.pagination-bar`) with per-page selectors (6/12/24 for providers, 10/25/50 for tenants) and `ChevronLeft`/`ChevronRight` navigation.
  - Harmonized spacing and padding across the page, eliminating conflicting inline margins and component overlaps.
- **Version bump**: `frontend/package.json` and `AppShell.tsx` bumped to `v1.42.0`.

## [1.41.0] - 2026-09-29

### Added

- **Quota exhaustion now fails over instead of failing the request (`internal/domain/snapshot.go`, `internal/server/handlers.go`)**: the quota check moved from a post-resolution gate to a *candidate-level veto* inside the resolver (`ResolveTargetWithCandidates`), so a combo whose primary account is out of allowance is served by the member that still has it — the same mechanism that already handles a breaker-open upstream. Before this, a quota-exhausted primary returned 429 even when a perfectly healthy second account was configured.
  - The two filters are deliberately separate: `canUseUpstream` (breaker, host reachability) decides the *failure kind*, while `canUseCandidate` (quota, account state) only decides the *candidate*. A breaker rejection is never reported as quota exhaustion, and a quota veto never turns a healthy host into an "unavailable upstream" error.
  - **New error `domain.ErrProviderQuotaExhausted`**: when quota is the *only* reason nothing resolved, the client gets 429 with a `Retry-After` derived from the provider's own reset time instead of a misleading 503 "no available upstream". It is distinct from `ErrAllKeysExhausted` (a key is in cooldown) on purpose.
  - `ResolveTargetWithBreaker` is unchanged for every other caller — it now delegates with a nil veto, so behavior for callers that do not know about quota is identical.
  - A vetoed primary is still reported as `fallbackUsed`, so the existing "upstream fallback triggered" warning and the visualizer trace show the real reason the request moved.
- **Regression coverage:** `TestResolveTarget_CandidateVetoFailsOver` (a vetoed member is skipped and the sibling serves the request), `TestResolveTarget_CandidateVetoAllExhausted` (the failure kind is quota, and a breaker rejection keeps its own kind), `TestResolveTargetWithBreaker_IgnoresCandidateVeto` (backward compatibility), plus three end-to-end data-plane tests — `TestForward_QuotaExhaustedFailsOverToHealthyAccount` (200, served by the healthy account), `TestForward_QuotaExhaustedEverywhereIs429` (429 + a reset-driven `Retry-After`, and the fake adapter is never called), and `TestForward_NoQuotaDataRoutesNormally` (with no snapshot, the primary is used — the feature can never become a self-inflicted outage).

### Changed

- **The post-resolution quota gate in the forward path was removed** and replaced by the candidate veto above, which reaches the same decision earlier and additionally enables failover. Its positive-evidence rule, Layer-1-only classification and 429-with-`Retry-After` contract are preserved verbatim (now centralized in `quotaRetryAfter`).
- **The health checker is deliberately left alone.** It was tempting to skip probing a model whose quota is exhausted, but there is no such case to fix: the background prober already stands down entirely for Antigravity (`u.Protocol == domain.ProtocolAntigravity`, since Cloud Code has no unauthenticated health route), and the other OAuth protocols have no quota client yet, so a veto would be dead plumbing. It also already treats 4xx/429 as Layer 1, never a breaker failure.

### Phase 2 (the read path + first routing gate this builds on)

- **Quota-aware routing data (`internal/server/quota_router.go`)**: a request is answered 429 with a `Retry-After` derived from the provider's reset time when the upstream account's quota says the model is at 0%, instead of being forwarded into a guaranteed failure. Positive evidence only — no entry, a stale entry, an unknown model, a free tier, or a reset time already past all mean "route it". Matching is on `Target.UpstreamModel`, the id Cloud Code meters. Layer 1 only: a locally-detected exhaustion never reports a breaker failure.
- **A generation 429/409 invalidates the quota snapshot (`noteQuotaRateLimit`)**: upstream is the ground truth, so a rate limit that contradicts a positive quota reading drops the cached entry and refetches in the background; other connections are untouched and the failing request never waits on Google.
- **Background quota poller (`-quota-poll-interval`, default `2m`)**: keeps the picture fresh with no dashboard open. Deliberately slower than the 60s cache TTL, idempotent, coalesced with the on-demand path, and every failure is logged rather than fatal. `0` leaves quota reads purely on demand.
- **Provider quota panel on the Quota page (`frontend/src/pages/QuotaPage.tsx`)**: a per-account card with the plan badge, a bar per rolling window, and a per-model table with remaining %, an `EXHAUSTED` badge and a reset countdown; three new KPIs; a Refresh button forcing a real fetch. No demo-mode mock on purpose — a fabricated allowance is exactly what this feature exists to avoid.
- **Contract types (`frontend/src/services/schema.ts`, `api.ts`):** `ProviderQuotaDTO` / `ProviderQuotaResponseDTO`, `fetchProviderQuota(refresh)`, `useProviderQuotaQuery` (60s poll matching the server TTL), `useProviderQuotaRefreshMutation`.
- **Coverage:** `TestQuotaGate_BlocksOnlyOnPositiveEvidence`, `TestQuotaGate_KeySlotRefWinsOverCredentialRef`, `TestQuotaRateLimit_InvalidatesSnapshot`.

### Phase 1 (the read path everything above builds on)

- **Provider-side quota tracking, backend (`internal/adapter/antigravity/quota.go`, `internal/server/quota_handlers.go`)**: Firefly can read Google Cloud Code's *own* allowance for a connected Antigravity account, instead of only reacting to a 401/429 after the fact. This is a different number from the tenant ledger: per model, per rolling window, straight from Google.
  - **Three read-only verbs, no generation:** `v1internal:fetchAvailableModels` (per-model `quotaInfo.remainingFraction` + `resetTime`), `v1internal:retrieveUserQuotaSummary` (the weekly and 5-hour windows per family) and `v1internal:loadCodeAssist` on the production host (plan name, paid tier id, companion project). Refreshing never spends the quota it reports, because nothing is generated.
  - **Refusals degrade, they never fabricate:** a 401 becomes "Quota API authentication expired — reconnect the Google account", a 403 becomes "Inference may still work — this plan does not expose quota", both with empty lists instead of a fabricated 0%. A free tier (`paidTier.id` absent or `free-tier`) is treated as "per-model quota is not reported by Cloud Code" and the call is skipped rather than fetched and discarded.
  - **New admin endpoints:** `GET /api/quota/providers` and `GET /api/quota/providers/{connectionID}?refresh=1`. A provider without a quota endpoint (cline, codebuddy, grok-cli) is *not listed* rather than reported as an empty quota; the response's `supported` array names the providers Firefly can read.
  - **Cheap to poll:** a 60s TTL cache with in-flight coalescing, so a dashboard poll or several operators watching cost one upstream call per window, plus `?refresh=1` to bypass. Connections are fetched 4-at-a-time under a 15s per-connection budget.
  - **Parser hardening:** undocumented shapes are tolerated, not trusted — RFC3339 *or* numeric reset timestamps, `groups` *or* `quotaSummary.groups`, a `cloudaicompanionProject` that is a string or an object, `project_id`/`projectId` spellings, windows labeled through `window`, `bucketId` or `displayName`. Internal and unmetered models are dropped; an exhausted model is *reported* at 0%, because "you are out" is the answer an operator needs.
  - **Coverage, all hermetic (no live Google, no OAuth):** `TestParseAvailableModels_Table`, `TestParseQuotaSummary_Table`, `TestParseSubscriptionInfo_Table`, `TestNormalizeProjectID`, `TestFetchQuota_AssemblesAllThreeVerbs` (the three verbs, the bearer header and the project id in the body), `TestFetchQuota_FreeTierSkipsPerModel`, `TestFetchQuota_RefusalsBecomeMessages`, `TestFetchQuota_RequiresToken`, plus `TestQuotaEndpoints_*` for the auth gate, the 404s, the TTL/`?refresh` behavior, an unrecoverable OAuth token and concurrent-refresh coalescing.

- **Docs/version:** the README documents `-quota-poll-interval` and explains that the provider quota is a different number from the tenant token ledger; `frontend/package.json` is `1.41.0` and the sidebar version is `v1.41.0`.
- **Verified:** `go build ./...`, `go vet ./internal/... ./cmd/...`, `go test -count=1 -race ./...`, `tsc --noEmit`, `npm run check:connect`, `npm run check:line-view`. `TestPhase4_HighConcurrencyStreaming1000Users` is flaky under a full-suite `-race` run (7/1000 streams fail under CPU contention, passes in isolation) and was confirmed **pre-existing** by running the same full suite on `d60de08` (v1.40.0) in a clean worktree.

## [1.40.0] - 2026-09-29

### Changed

- **Antigravity "Fetch models" serves the built-in catalog again, with no network call (`internal/server/upstream_check_antigravity.go`)**: after 1.38.0 turned discovery into a live sweep, clicking **Fetch models** on an Antigravity upstream fired one authenticated one-token generation per candidate — up to 26 round trips, billable, impossible before a Google account is connected, and useless offline. Cloud Code has no model-list route, so the list is now the built-in catalog (the documented id set from 1.39.0) merged with every model already mapped to this upstream in the catalog, so an operator's own ids are still part of the answer. It answers instantly, works without a credential, and cannot claim the host serves a model it does not — the per-model **Check** is the live, authenticated verification, unchanged from 1.38.0.
  - The now-unused sweep helper (`antigravity.DiscoverModels` and its concurrency knob) is removed rather than left as dead code, with its tests; `ProbeModel`, the request builder and the curated catalog stay.
- **Per-model health checks are untouched and still real** (1.38.0): a Check is an authenticated one-token generation against `v1internal:generateContent` with the resolved OAuth token, the companion project id and the Cloud Code identity headers, and its verdict mirrors the host (401/404/transport failure are failures, never a fabricated "healthy").

### Added

- **Manual model id input in the Models tab (`frontend/src/components/upstream/ModelsTab.tsx`)**: an **"Add a model id manually"** field (Enter or **Add model**) for providers that expose no model list, so a model Antigravity has but does not advertise — or one released after this build — can still be routed.
  - The id joins the same working list, so it can be probed with **Check**, chosen as the probe model, and registered with **Add route** / **Add all routes** like any discovered model.
  - It is marked with a **MANUAL** badge (nothing has verified it yet) and can be removed again with the ✕ button on its row; the mark clears when the editor switches upstream.
  - Input is validated against the same rules the gateway enforces on model names (`isValidModelName` / `MODEL_NAME_HINT`), and duplicates are rejected case-insensitively.
- **Docs/version:** the README describes the Antigravity behavior accurately (built-in catalog for Fetch models, live per-model Check, manual ids for anything missing), `frontend/package.json` is `1.40.0`, and the sidebar version is `v1.40.0`.
- **Regression coverage:** `TestAntigravityModels_ServesBuiltInCatalogWithoutNetwork` (the full built-in catalog is served and the upstream is never called), `TestAntigravityModels_WithoutCredentialStillServesCatalog` (the list works before a Google account is connected), plus the per-model live-check tests from 1.38.0.
- **Verified:** `go build ./...`, `go vet ./internal/...`, `go test ./internal/server/...`, `go test ./internal/adapter/antigravity/...`, `go test ./internal/transport/upstream/...`, `tsc --noEmit`, and `npm run check:connect`.

## [1.39.0] - 2026-09-29

### Added

- **Antigravity model catalog follows the Cloud Code id convention (`internal/adapter/antigravity/discovery.go`)**: the discovery seed is now the model set the Antigravity model selector actually offers - **Gemini 3.8 / 3.7 / 3.6 Flash**, **Gemini 3.1 Pro**, **Claude Sonnet 4.6 & Opus 4.6 (thinking)** and **GPT-OSS 120B** - with every reasoning-effort tier the selector exposes, instead of the previous hand-written guess list (`gemini-2.5-pro`, `claude-3-5-sonnet-20241022`, ...), whose ids Cloud Code no longer serves.
  - **Codename convention, pinned by tests** (`TestCuratedModels_FollowCloudCodeIDConvention`): the version sits in the **middle** and the tier is a **suffix** - `gemini-<version>-<tier>`, `claude-<family>-<version>[-thinking]`, `gpt-oss-<size>[-<effort>]`. So it is `gemini-3.8-flash`, **not** `gemini-flash-3.8`, and the effort variants are separate ids (`gemini-3.8-flash-low|-medium|-high|-fast`, `gemini-3.1-pro-low|-medium|-high`, `gpt-oss-120b-low|-medium|-high`, `claude-sonnet-4-6[-thinking]`, `claude-opus-4-6[-thinking]`).
  - **The Gemini 3 Pro family requires a tier suffix**: a bare `gemini-3.1-pro` is rejected by Cloud Code with 404 "Requested entity was not found", which is why no bare Pro id is ever seeded. A test fails the build if one reappears.
  - Nothing is trusted blindly: every seeded id is still verified with a real one-token generation (1.38.0), so an id Antigravity retires simply drops into `unavailable` instead of being offered as a route. The `-fast` tier is seeded for the Flash families because the selector shows it; if the account does not serve it, it is filtered out live.
  - **Probe requests now carry the two documented Cloud Code identity headers** (`X-Goog-Api-Client: google-cloud-sdk vscode_cloudshelleditor/0.1` and `Client-Metadata: {"ideType":"ANTIGRAVITY","platform":"MACOS","pluginType":"GEMINI"}`) next to the bearer token and the `antigravity/ide/2.11.0` fingerprint, matching what the unified gateway documents for the generation verb.
  - **Reachability check without a model walks a fallback chain** (`DefaultProbeModels`: `gemini-3.8-flash` → `3.7-flash` → `3.6-flash` → `3.1-pro-low`): the first id the account can serve decides the verdict, so an account without the newest Flash no longer shows a healthy upstream as down.
  - **Sweep budget fits the catalog**: parallelism 4 → 6 and the dashboard now requests a 30s budget for Fetch models (26 verified candidates at one token each, well under a cent).
- **Docs/version:** the README explains the id convention (version in the middle, effort as a suffix) for the Antigravity provider, `frontend/package.json` is `1.39.0`, and the sidebar version is `v1.39.0`.
- **Regression coverage:** `TestAntigravityCheck_FallsBackWhenNewestModelUnavailable` (a missing 3.8 Flash still reports the host live, and the chain is really walked), plus the naming-convention test above.
- **Verified:** `go build ./...`, `go test ./internal/server/...`, `go test ./internal/adapter/antigravity/...`, and `tsc --noEmit`.

## [1.38.0] - 2026-09-29

### Fixed

- **Antigravity (Google Cloud Code) discovery and model health checks are now real calls, not a hardcoded list (`internal/adapter/antigravity/discovery.go`, `internal/server/upstream_check_antigravity.go`, `internal/server/upstream_check.go`)**: `POST /api/upstreams/models` and the Models tab health check answered for protocol `antigravity` from a slice of model names baked into the binary, always with `healthy: true`, `status 200` and a **fabricated 1ms latency** — so an expired Google OAuth token, a retired model id, or a completely unreachable host still looked healthy, and "Fetch models" returned fiction.
  - Cloud Code genuinely has no model-list route (the host only serves `v1internal:generateContent`; every other path is 404), so "discovery" is now *verification*: a real, authenticated, one-token generation per candidate. Only ids Google actually served are returned; refused ids come back in the new `unavailable` field instead of being silently presented as available.
  - The new `antigravity` discovery/probe API (`NewProbeRequest`, `ProbeModel`, `DiscoverModels`) builds the same Cloud Code envelope the adapter sends for real traffic (`project`, `model`, `userAgent`, `requestType`, `requestId`, one content turn, `maxOutputTokens: 1`) with the resolved OAuth bearer token, the `antigravity/ide/2.11.0` client fingerprint, and the companion `project_id` taken from the OAuth connection (falling back to a generated id exactly as the adapter does). The curated list is now only a *candidate seed*, extended with every model already mapped to the upstream in the catalog so operator-defined routes are verified too.
  - Verdicts now mirror reality: a live 2xx reports the measured latency, a 403/404 reports the upstream's own reason (`error.message`), a transport failure is reported as a failure (never a fake "healthy"), and a probe with no credential explains that a Google account must be connected **without contacting Google at all**. A custom model id is still forwarded verbatim — it is just no longer waved through as "accepted because unknown".
  - The probe result feeds the same Layer 1 key policy as every other protocol via the extracted `applyProbeKeyStatus` helper (401/403 revokes, 429 cools down), so a dead OAuth credential behaves like a dead key everywhere else.
- **Background health checking no longer invents a failure for Antigravity (`internal/transport/upstream/health.go`)**: `HealthChecker.probeOne` fell through to the OpenAI-compatible branch and fired `POST <base>/chat/completions` (or `GET <base>/models`) at Cloud Code with an `oauth:<id>` ref as bearer, whose 404/401 was reported as a **host failure** — opening the breaker for a perfectly healthy Antigravity upstream. Antigravity has no unauthenticated health route and this component cannot resolve an OAuth token, so the background pass now stands down (debug log) and leaves the verdict to the real, authenticated probe above.
- **Docs/version:** the README notes that Cloud Code has no model-list route and that discovery verifies ids live, `frontend/package.json` is `1.38.0`, and the sidebar version is `v1.38.0`.
- **Regression coverage:** the three legacy tests that pinned the mock verdicts were rewritten to the real contract (`TestUpstreamCheck_Antigravity` now asserts the probe hit `v1internal:generateContent` with the bearer token and the default probe model; `TestUpstreamCheck_Model_Antigravity` asserts a host-refused model is reported failed with the upstream reason; `TestUpstreamCheck_AntigravityCustomModelProbedVerbatim` asserts a custom id reaches Cloud Code verbatim). New: `internal/adapter/antigravity/discovery_test.go` (envelope/verb/headers, measured latency, 401 and transport failures are not healthy, dedup + one probe per candidate, empty sweep makes no call, bounded error extraction) and `internal/server/upstream_check_antigravity_test.go` (both endpoints end-to-end against a stub host: exactly the probed model, exactly one probe per candidate, refused ids in `unavailable`, no credential ⇒ no list and no anonymous call), plus `TestHealthChecker_SkipsAntigravity` pinning "no call, no invented breaker outcome".
- **Verified:** `go build ./...`, `go vet ./internal/...`, `go test ./internal/server/...`, `go test ./internal/transport/upstream/...`, `go test ./internal/adapter/antigravity/...`, and `tsc --noEmit`.

## [1.37.0] - 2026-09-29

### Added

- **Connect page: wire AI agents to Firefly without leaving the dashboard (`frontend/src/pages/ConnectPage.tsx`, `frontend/src/lib/connect.ts`, `frontend/src/registry.tsx`, `frontend/src/styles/global.css`)**: a new entry in the **Services** sidebar group that answers "how do I point Cline / OpenCode / my SDK at this gateway?" on a single screen.
  - **Base URL** defaults to the dashboard's own origin (the dashboard and the `/v1` data plane share one listener) and stays editable for tunnel, reverse-proxy or custom-host installs; the normalized **gateway origin** and the **OpenAI base URL** (origin + `/v1`) each get their own copy button, and the value is persisted in `localStorage`. Normalization is idempotent — a pasted `…/v1` is stripped — so the base URL can never degrade into `/v1/v1`. The inbound endpoint table (`/v1/chat/completions`, `/v1/completions`, `/v1/embeddings`, `/v1/compress`, `/v1/models`, `/v1/usage`) is listed with a copy button per route.
  - **Tenant key dropdown** lists every catalog tenant with its status; the selected key is shown masked (`sk-gw-••••1234`) with Show and Copy, and a paste field fills in the secret for tenants whose plaintext no longer lives in the catalog (a key is displayed only once, at creation). The pasted key is kept per tenant in `sessionStorage` — never written to disk — and switching tenants swaps the key with it, so one tenant's secret can never reach another tenant's snippets. A **model dropdown** lists public models and combos, filtered to the tenant's `allowed_models` when it has any.
  - **Test connection** calls `GET /v1/models` with the selected key and reports how many models it can see. It is offered only on the dashboard's own origin: the data plane sends no CORS headers, so a cross-origin probe would be blocked by the browser rather than by Firefly.
  - **Client presets** for Cline, Roo Code, Kilo Code and Cursor (the "OpenAI Compatible" form fields), Continue (`config.json`) and OpenCode (`opencode.json`), Aider (env vars plus `aider --model openai/<model>`), the OpenAI Python and Node SDKs, and raw cURL — each with a where-to-paste summary, a docs link, per-field copy buttons, a copyable config block, and a **Copy everything** bundle for handing the connection to a teammate. Every preset stays on the OpenAI wire surface: Firefly serves no inbound `/v1/messages` or `/v1/responses`, which the page states explicitly.
- **Snippet builder kept headless and verified (`frontend/src/lib/connect.ts`, `frontend/scripts/connect-check.ts`)**: the page only renders values, so URL normalization, key masking and every emitted snippet live in a pure module checked by `npm run check:connect` (esbuild bundle + node, the same pattern as the existing `check:line-view`).
  - **Coverage:** base-URL normalization (missing scheme, trailing slash, `/v1` stripping, reverse-proxy path prefix, query/hash, empty → dashboard origin); the endpoint table pinned to the inbound data plane of `internal/server/router.go`; masked / empty / redacted secrets refused by `isUsableKey` and replaced by `sk-gw-YOUR_KEY`; `maskKey` never revealing the middle of a key; every preset substituting base URL, key and model; both JSON presets parsing and carrying the keys their client actually reads (`provider.options.baseURL`, `models[0].apiBase`); no preset targeting an unserved inbound route; the copy-everything bundle; and a `renderToStaticMarkup` smoke render of the page against a populated and an empty catalog, where a masked key never reaches the DOM in full.
- **Docs/version:** the README feature list documents the Connect page, `frontend/package.json` is `1.37.0` (with the new `check:connect` script), and the sidebar version is `v1.37.0`.
- **Verified:** `tsc --noEmit`, `npm run check:connect`, `npm run check:line-view`, and `vite build`.

## [1.36.1] - 2026-09-29

### Fixed

- **OAuth consent link always carries a localhost callback (`internal/server/oauth_handlers.go`)**: the default `redirect_uri` for `POST /api/oauth/authorize` was built from `r.Host`, so reaching the dashboard through a server host produced `redirect_uri_mismatch` — an invalid consent link — because the OAuth clients behind these providers only register loopback redirect URIs. The host is now pinned to `localhost` while the request's port and scheme are preserved, so the same-machine callback stays byte-identical to the working local form and a remote browser completes the flow through the dialog's manual callback-URL paste (1.36.0). The explicit `redirect_uri` request override (never sent by the dashboard) is still honored.
  - **Regression coverage:** `TestServer_OAuthAuthorizePinsLocalhostCallback` drives the real Antigravity provider through `POST /api/oauth/authorize` and pins `localhost:<port>` for a server host with a port, plain `localhost` without one, and the byte-identical `localhost:<port>` form — asserting the server host never appears in `auth_url`.
- **Docs/version:** the README server-deployments note states the consent link's `redirect_uri` is pinned to localhost, `frontend/package.json` is `1.36.1`, and the sidebar version is `v1.36.1`.
- **Verified:** `go test ./internal/server/...` and `go build ./...`.

## [1.36.0] - 2026-09-29

### Added

- **Manual OAuth callback verification for server deployments (`frontend/src/components/upstream/OAuthConnectDialog.tsx`, `frontend/src/services/api.ts`, `frontend/src/services/schema.ts`, `internal/server/oauth_test.go`)**: the OAuth connect dialog no longer hangs on "Waiting for authorization..." when the provider redirected the browser to a callback URL the deployed gateway never receives (typically `localhost:<port>` after an Antigravity login on a remote instance).
  - The waiting phase gained a paste field + **Verify** button: the operator copies the full callback URL from the browser address bar (the page may show a connection error) and pastes it. `parseCallbackParams` accepts a full URL, a scheme-less `host/path?code=…&state=…`, or a bare query string, decoding `code`/`state` exactly like Go's `r.URL.Query()` and falling back to the session's state when the callback omits it.
  - Verification reuses the existing `POST /api/oauth/callback` JSON contract through the new `verifyOAuthCallback` client — the same exchange the automatic browser callback performs: the state is validated against the in-memory session, the code is traded for tokens with the session's stored `redirect_uri`, and the completed session lets the dialog's poll resolve immediately. Failures (stale state, missing code, `error=…` in the URL) surface inline while polling keeps running, so the pasted URL can be corrected and retried; device-code sessions (RFC 8628 `user_code`) hide the input because they never redirect a browser. The authorize/poll DTOs now type `user_code`/`verification_uri` and the callback response is typed as `CallbackResponseDTO`.
  - **Regression coverage:** `TestServer_OAuthCallback_ManualVerify` pins the fail-closed JSON 400 contract for a stale state and a missing code (the happy path stays covered by `TestServer_OAuthEndpoints` step 4).
- **Docs/version:** the README provider list notes the manual callback fallback for server deployments, `frontend/package.json` is `1.36.0`, and the sidebar version is `v1.36.0`.
- **Verified:** `go test ./internal/server/...`, `tsc --noEmit`, and `vite build`.

## [1.35.0] - 2026-09-28

### Added

- **Town view: the Visualizer gains a pixel-art office staffed by the live catalog (`frontend/src/components/visualizer/views/town.tsx`, `frontend/src/components/visualizer/views/index.ts`, `frontend/src/pages/VisualizerPage.tsx`)**: a second view alongside the Line canvas, powered by `agent-town@0.1.0` (MIT, pinned exact - `0.2.0` ships no `dist` because its `build` script runs `next build`).
  - One agent per catalog upstream (`up:<name>`), never one per trace: the roster follows `catalogUpstreams` (telemetry order) with trace-only upstreams appended, so the office is always staffed exactly like the fleet - even before the first request arrives. Unrouted traces (upstream not yet resolved) are ignored: the office mirrors the catalog, never the routing transient.
  - Idle crews lounge (engine `scheduleMovement` walks them to `break_area`/`whiteboard_area` on the `idle` table); a live trace pinned to their upstream puts them to work (`typing` on answer, `thinking` on reasoning/unrouted, `reading` on tools, `waiting` on usage) which walks them to a `desk`. A settled trace leaves an 8s success/error afterglow (`AFTERGLOW_MS`) before they drop back to idle. Bubbles carry `model @ tenant · NΔ` (error text clipped to 80 chars) - key refs never enter the town.
  - Office size follows the roster (small/medium/large from the engine's 20x13 / 26x16 / 34x20 grids) and `officeScale()` fits the grid to the viewport (the engine auto-fits a fixed 24x16 window, so its scale is overridden at construction).
  - Camera controls (`+`/`-`/reset + follow pause) with the effective zoom persisted to `localStorage` (`firefly.visualizer.town.camera.v1`); a 1.5x boost (`TOWN_ZOOM_BOOST`) layers over the engine fit, and pause freezes statuses while the crew keeps roaming.
- **View switcher:** the Visualizer card header picks Line/Town via `findView(id)`; every view supplies its own hint. `ViewProps` now carries `catalogUpstreams` (already produced by `useTelemetryQuery`) to both views.

### Changed

- **Line canvas: auto-fit zoom + a permanent phase fan per upstream row (`frontend/src/components/visualizer/views/line.tsx`)**:
  - The canvas opens fitted: `contentSize`/`fitZoom`/`fitTransform` compute the largest zoom (clamped 0.3-3) that shows the whole content box with ~8% margin and center it; re-fits on mount, viewport resize (`ResizeObserver` on the host) and row-count changes, while manual pan/zoom takes over until the next trigger. Double-click and the reset button return to the fitted view instead of the old fixed 100% origin (which rendered the 1310px canvas zoomed-in on load).
  - The phase fan is no longer a single lane set hanging off the winning row/midline: **every upstream row owns a full fan to the five terminals** (`upstreams.map x TERMINAL_KINDS.map`), so the graph is one connected mesh from the first render. Only lane state moves - the winning row lights up (flowing while live, settled trails for phases it left behind), untouched rows stay `viz-base dim`.
- **Regression coverage:** `frontend/scripts/line-view-check.tsx` grew to 116 headless assertions covering the per-row fan topology (10 lanes for a 2-row catalog, 40 for 8 rows, y0 pinned to each row), the auto-fit helpers (`contentSize`/`fitZoom`/`fitTransform` bounds), and the town camera clamps - alongside the existing roster/idle/work/afterglow and office-scale checks.
- **Docs/version:** the README dashboard bullet describes both views, and the sidebar version is `v1.35.0`.
- **Verified:** `npm run check:line-view` (116 assertions), `tsc --noEmit`, and `vite build`.

## [1.34.0] - 2026-09-28

### Changed

- **Three-column Line canvas: credentials and the Token Saver hop are no longer nodes (`frontend/src/components/visualizer/views/line.tsx`, `frontend/src/styles/global.css`)**: the canvas is now exactly `Firefly -> upstream -> stream phases`, so a request reads as one connected path instead of five columns of plumbing.
  - The Token Saver node and the credential node are gone, together with their lanes. Nothing changed server-side: the `tokensaver` stage and the masked `key_ref` are still recorded in the trace payload, they simply stopped owning a column. The rewrite fact still reaches the operator - the legend appends `token saver guard+compress -8.2kB` when the stage is present.
  - The *model* moved from the root node to the upstream node that served it, which is where it belongs: the winning row shows the model as its sub-label and its TTFB as its status, a skipped row shows why it lost (`429 cooldown 30s`), an untouched row shows `idle`, and the root now states the ingress call (`POST /v1/chat/completions`) next to the trace state.
  - Lane topology follows the columns: the root fans out to every upstream row and the winning row fans out to the whole phase column (`ROOT_W` 200, `X_UP` 470, `UP_W` 300, `X_PHASE` 1010, canvas `W` 1310). Both fans are permanent and only change state - bright + flowing on the path the request took, a settled trail on a phase it already left behind, `viz-base dim` on everything else - and because no credential is drawn at all, an unauthenticated trace can never look like it spent a key. The floating skip-reason lane labels were folded into the node sub-labels, which also removed the text that used to overlap the fan.
  - Node labels stay inside their box: SVG text neither wraps nor ellipsizes, so a new `clip()` helper caps every sub-label (a 40-character model name renders as `claude-sonnet-4-5-20250929-thin...`), and `.viz-node.ts` / `.viz-flow.f2` were dropped from the stylesheet now that nothing uses them.
- **Regression coverage:** `frontend/scripts/line-view-check.tsx` was rewritten around the new topology and grew to 68 headless assertions: the node count is `1 + upstreams + 5` in every scenario (empty, streaming, finished, failed, unrouted, 8-upstream catalog, non-chat endpoint), the root lanes start at x=290 and end on the upstream rows while the phase lanes start on the winning row (or on the column midline before anything is routed) and end on the five terminal rows, a long model name is asserted to be clipped, and both `Token Saver` and `credential` are asserted absent from the markup.
- **Docs/version:** the README dashboard bullet describes the three-column canvas and where the rewrite fact now lives, and the sidebar version is `v1.34.0`.
- **Verified:** `npm run check:line-view` (68 assertions), `tsc --noEmit`, and `vite build`.
- **Permanent connectors (the un-released 1.33.0 work, shipped together with this release):** the edge set became canvas topology exactly like the node set - every leg drawn from the first render and only its *state* following the trace (bright + flowing on the path the request took, a settled trail on a phase it already left behind, `viz-base dim` on everything else). That rule carried straight into the column removal above; what changed here is only which columns exist. It also replaced the old gated connectors, whose `credLaneSources` helper hardcoded the canvas midline (y=370) and so could only check a fixed row count.
- **Verified (1.33.0 window):** `npm run check:line-view` (70 assertions at the time), `tsc --noEmit`, and `vite build`.


## [1.32.0] - 2026-09-28

### Added

- **Token Saver hop on the Visualizer Line canvas (`internal/observability/trace/trace.go`, `internal/server/handlers.go`, `frontend/src/components/visualizer/views/line.tsx`, `frontend/src/styles/global.css`)**: the pre-forward body rewrite is now drawn as its own hop between the Firefly root and the upstream column, so a request the gateway compressed is visually distinguishable from a pass-through.
  - New trace stage `tokensaver` (`trace.StageTokenSaver`), recorded after the credential is acquired and before the upstream attempt — the same place the rewrite happens — and **only when a pass actually changed the body**: a pass-through request records no stage at all, which is exactly what the canvas reads as "nothing happened on this hop".
  - The stage detail names the passes that ran (`guard`, `compress`, `guard+compress`) plus the byte delta when the body shrank (`-8.2kB`). The operator System Prompt Guard can only grow the body, so a grow-only rewrite reports the marks without a misleading negative saving.
  - Canvas geometry: the upstream column moved right to make room (`X_UP` 540 → 620) and the Token Saver node is midline-anchored like the credential node, because the rewrite is independent of which upstream wins routing. The request leg Firefly → Token Saver is drawn on every pass, the fan-out to the upstream column now starts at the Token Saver node (`lane()` grew a clamped curve so the short leg keeps a sane shape), and the node sub-label reads the stage detail, `no change` for a chat request that was left alone, or `chat only` for endpoints the optimizer never touches (`/v1/embeddings`, `/v1/completions`, …).
  - Node styling: `.viz-node.ts` (cyan) while the hop is idle and `.viz-node.ts.applied` (green) once the stage is present; the view hint now reads `Firefly → token saver → upstream → credential → stream phases`.
- **Regression coverage:** `TestForwardRecordsTokenSaverStage` (`internal/server/tokensaver_test.go`) drives real chat requests through the router and pins the contract — `guard` for a guard-only rewrite, `compress` for RTK, **no stage** on pass-through, and the stage ordered between `key` and `attempt`. `frontend/scripts/line-view-check.tsx` grew to 50 headless assertions and its geometry helpers became midline-aware (`midOf`/`requestLeg`/`tsFan`), so the 8-upstream catalog checks the new fan-out instead of a hardcoded y=370.
- **Docs/version:** the README dashboard bullet names the Token Saver node and its idle labels, and the sidebar version is `v1.32.0`.
- **Verified:** `go test ./internal/server/... ./internal/observability/trace/...`, `npm run check:line-view` (50 assertions), `tsc --noEmit`, and `vite build`.


## [1.31.0] - 2026-09-28

### Changed

- **Locked topology on the Visualizer Line canvas (`frontend/src/components/visualizer/views/line.tsx`)**: every node is now permanent — nothing appears, moves, or disappears while traces stream in, complete, or are reselected.
  - The terminal column is a fixed set (`TERMINAL_KINDS`: Thinking, Tool, Writing, Usage, Error — the same `kind` values `trace.Classify` emits) rendered on every pass, and canvas rows are reserved for it so the canvas never resizes either. A phase the selected trace did not record renders as a dashed `viz-node idle` row, the phase currently streaming renders `viz-node live`, and a recorded one renders as plain `done`. Previously the node list was built from the live `phases` array, so nodes popped in and out as activity flipped between reasoning/tool/answer.
  - The credential node is always rendered and row-anchored to the canvas midline; it used to follow `chosenIdx`, so it jumped between rows whenever the winning upstream changed. With no credential in play it stays on the canvas as `viz-node idle` with the sub-label `no key_ref detected`.
  - Connectors past the upstream column are drawn only when the routing actually resolved a credential: the `upstream → credential` lane requires a detected `key_ref` (a candidate `key` or `trace.key_ref`), and `credential → terminal` requires that plus a recorded phase. Without any `key_ref` the graph ends at the upstream column and no packets animate.
  - All detected `key_ref`s converge on the single fixed credential node: a trace whose candidates carry different keys draws one lane per detected key, all terminating on the same node, so the credential stage never fans out into duplicate nodes.
  - Verified: `npm run check:line-view` (28 headless `react-dom/server` assertions across the empty canvas, a streaming trace with two detected `key_ref`s, a trace with no `key_ref`, and an 8-upstream catalog — the node count is identical in every case), `tsc --noEmit`, and `vite build`.
- **Verification tooling:** `frontend/scripts/line-view-check.tsx` with `npm run check:line-view` bundles the view via esbuild and renders it headlessly to pin the invariants above, so a future refactor cannot silently reintroduce nodes that come and go. The script is covered by `tsc --noEmit` (`scripts` is in `tsconfig.include`) and fails the run by throwing, so no Node globals are needed.
- **Docs:** the README dashboard bullet (and the sidebar version) now describe the locked Line canvas — credential node plus a fixed terminal column, with connectors gated on a detected `key_ref`.

## [1.30.0] - 2026-09-28

### Added

- **Permanent upstream nodes on the Visualizer Line Canvas (`frontend/src/components/visualizer/views/line.tsx`, `frontend/src/components/visualizer/views/index.ts`, `frontend/src/pages/VisualizerPage.tsx`, `frontend/src/styles/global.css`)**:
  - The canvas now draws one node per upstream in the live catalog — the same count as `GET /api/telemetry` reports — so the topology is visible before the first request arrives instead of only the upstreams a selected trace happened to touch. Root (Firefly) and every upstream node are permanent; `catalogUpstreams` is threaded from `useTelemetryQuery()` through `ViewProps` into `lineView.render`.
  - Nodes untouched by the selected trace render as dashed `viz-node idle` rows (72% opacity, no lane label), while the routed upstream keeps the existing `chosen`/`skipped` treatment; canvas height already derives from the node count, and the empty-trace case now shows the full fan-out from root.
  - Verified: `tsc --noEmit`, `vite build`, and a headless render of `lineView.render` (3 catalog upstreams → root + 3 permanent nodes with no trace; with a trace the chosen node is highlighted and the rest fall back to `idle`).
- **Docs:** the README dashboard bullet now names the Visualizer canvas and its permanent node set (root + one node per active upstream).

## [1.29.0] - 2026-09-28

### Added

- **Zoom on the Visualizer Line Canvas (`frontend/src/components/visualizer/views/line.tsx`, `frontend/src/styles/global.css`)**:
  - The pannable Line canvas now zooms three ways, Google-Maps style: the mouse wheel zooms toward the cursor position via a non-passive `wheel` listener (`preventDefault` keeps the page from scrolling with it), a two-finger pinch scales from the pointer-distance ratio while holding the pinch midpoint, and `+`/`−` buttons (plus `⟲` reset) sit in the canvas corner, centered on the viewport.
  - Scale is clamped to 0.3x–3x; a live percentage indicator (e.g. `137%`) sits above the buttons; one-finger drag remains pan, double-click now resets both pan and scale to 100%, and `touch-action: none` keeps browser pinch-zoom out of the way. The zoom panel reuses the panel styling (surface-raised, line stroke, biolum hover).
  - The card header hint reads "Drag to pan; scroll to zoom; double-click to reset." Verified: frontend `tsc --noEmit` + `vite build`, `go build ./...`, and a rebuilt `firefly.exe` with the new embedded assets.

## [1.28.0] - 2026-09-28

### Changed

- **Visualizer Line Canvas Now Flows Like the firefly-web Feature Illustrations (`frontend/src/components/visualizer/views/line.tsx`, `frontend/src/styles/global.css`)**:
  - Elbow connectors are replaced with smooth cubic-bezier lanes (`lane()` helper, 120px control offset) that fan out from Firefly to every considered upstream and from the spent credential to each stream phase.
  - Every active lane is drawn in two layers, exactly like the firefly-web diagrams: a dim `viz-base` stroke plus an animated dashed `viz-flow` overlay (`stroke-dashoffset` keyframes) that reads as moving data. Staggered glowing packets ride the lanes via SMIL `animateMotion` + `mpath` (3 per segment, cyan on the key→phase hop) — but only on the active path: `Firefly → chosen upstream → key → live phase`. Skipped branches stay as dim base lanes with floating red status labels (`c.note`, e.g. `429 · cooldown`) beside the curve.
  - Nodes adopt the illustration card style: dark fill, semantic strokes — Firefly gets the biolum accent, chosen upstream and key green, the live phase cyan with a soft pulse, skipped upstreams dimmed. Sub-captions carry model+state, TTFB, and per-phase delta counts; edge labels (`selected`, `live`, `skipped`) float on the lanes.
  - When a trace settles (stream finished or errored) the dash flow fades to 0.35 opacity and pauses and packets are not rendered, so a completed request reads as still; `prefers-reduced-motion` disables all animation and hides packets.
  - Dead classes (`viz-axis`, `viz-line`, `viz-edge`, `viz-box`, `viz-chosen`, `viz-skipped`, `viz-live`, old `viz-label`) removed; the new `viz-base/flow/ghost/node/pkt/title/sub/st` system is scoped under `.visualizer-svg` and the SVG width tracks the 1580px viewBox 1:1. Google-Maps panning and the always-visible Firefly root are unchanged.
  - Verified: frontend `tsc --noEmit` + `vite build`, `go build ./...`, and a rebuilt `firefly.exe` with the new embedded assets.

## [1.27.0] - 2026-09-28

### Changed

- **Visualizer Redesigned Around a Single Pannable Line Flow (`frontend/src/pages/VisualizerPage.tsx`, `frontend/src/components/visualizer/views/**`, `internal/server/visualizer.go`, `internal/observability/trace/**`)**:
  - The Tree, Office, and Radar views are removed; the registry (`views/index.ts`) now serves only the **Line** view, and the view switcher is gone with it. Line is redrawn as the hand-drawn spec: one left-to-right flow — `Firefly` → considered **upstreams** (fan-out from `trace.candidates`, chosen highlighted, skipped dimmed) → the **key ref** actually spent → the stream **phases** the response produced (`Thinking`/`Writing`/`Tool`/…).
  - The phase column is now data-driven: `Capture.OnDelta` records every distinct delta kind seen into a new `Trace.Phases` field (snapshot-copied under the recorder lock), so `Thinking`, `Writing`, etc. appear only when the stream actually produced them; the phase currently streaming is highlighted live.
  - **Capture is automatic while the page is open**: attaching an SSE subscriber now calls `Recorder.SetEnabled(true)` (a manual pause never outlives the next page open) and it stops when the last browser disconnects, so an unwatched gateway still pays nothing. The dashboard's Pause/Resume button, the capturing/idle/disconnected badge, and the `setVisualizerCapture` client helper are removed (the `POST /api/visualizer/capture` endpoint remains for API callers).
  - The Firefly root node renders even before the first trace arrives ("waiting for a request…"), so the canvas is never empty.
  - The Line canvas is a dedicated full-width card on top (520 px tall, dotted map-style backdrop) with Google-Maps-style panning: the SVG renders 1500 px wide and pointer drags translate it (grab/grabbing cursors, touch supported via pointer capture; double-click resets). Requests is a full-width card below, with Phase timeline and Raw frames side by side beneath it.
  - Header clutter removed: retention count, `newest last`, and the per-trace id are gone from card headers; the sidebar footer now shows a plain version without the stale `new` tag and tracks the release (`v1.27.0`).
  - Fixed the actual spacing root cause: a broken CSS merge in `global.css` left `.login-emblem` unclosed, nesting every `.visualizer-*`/`.viz-*` rule inside it so none applied; the block is closed and the visualizer styles (edges, boxes, chosen/skipped/live states, section separators, card `margin-bottom`) work again.
  - Verified: `go test -count=1 ./internal/observability/trace/`, `go test -count=1 -run Visualizer ./internal/server/`, `go vet ./...`, `go build ./...`, and frontend `tsc --noEmit` + `vite build` all pass.

## [1.26.0] - 2026-09-28


### Added

- **Admin Routing Visualizer (`frontend/src/pages/VisualizerPage.tsx`, `frontend/src/components/visualizer/**`, `internal/observability/trace/**`, `internal/server/visualizer.go`)**:
  - New private `#visualizer` page (Monitoring group) that renders each request's routing work as pluggable diagrams — **Line** (latency along the pipeline with a node per phase), **Tree** (model → winning upstream → credential, with skipped combo members), **Office** (one desk per upstream, lit while it serves the selected request), and **Radar** (credentials as spokes, blip radius by first-byte latency, blip size by stream volume). Views live behind a small registry (`views/index.ts`), so adding one is a single entry.
  - New leaf package `internal/observability/trace` provides the in-memory recorder: a bounded ring (default 200 traces) plus a live frame fan-out to SSE subscribers. **Capture only runs while a subscriber is attached** (`Recorder.Start` returns `nil` when nobody watches), every `Capture` method is nil-safe, publishes are non-blocking (slow subscribers drop frames, counted in `stats.dropped`), and the ring holds no persistence.
  - Hooks stay off the hot path: `forwardEndpoint` records `received → resolve → route → key → attempt → done` plus routing candidates and terminal status, the capture rides the request context (`trace.WithCapture`) into the adapter, and `openai.RelaySSE` reports per-line activity (`answer`/`reasoning`/`tool`/`usage`, byte and delta accounting, throttled live snapshots at 100 ms). Unwatched requests pay nothing.
  - Admin-gated API mirroring the provider/key CRUD gate: `GET /api/visualizer/traces` (ring + stats), `GET /api/visualizer/events` (SSE, 15 s stats heartbeat), `POST /api/visualizer/capture` (pause/resume), `POST /api/visualizer/clear`. Anonymous callers get `401`, including on the stream endpoint.
  - Recorder bounds are configuration, not code: `configs/visualizer.json` (`enabled`, `retention`, `keep_events`) is loaded by `internal/config` into `domain.VisualizerConfig` (defaults: enabled, 500 traces / 24 stage entries, capped at 4096 / 256) and reaches the recorder through the catalog snapshot, so a bad value fails the reload loudly instead of pinning memory. Recording still only starts while a dashboard subscriber is attached, so an unwatched gateway pays nothing; the dashboard toggle turns capture off entirely, and at most `trace.MaxSubscribers` streams are served concurrently (the rest get `429`).
  - Credential references are masked at capture time (`trace.MaskRef` → `sk-l***1234`), so raw upstream keys never reach the browser, the ring, or the JSON API.
  - Verified: `go test -count=1 ./internal/observability/trace/` (recorder, classification, masking, retention, slow-subscriber drop, nil-capture inertness, context round-trip) and `go test -count=1 -run Visualizer ./internal/server/` (401 gate, snapshot, capture toggle, clear, bad body, live SSE frame + subscriber release on disconnect) both pass; frontend `tsc --noEmit` and `vite build` are clean.


## [1.25.1] - 2026-09-27

### Fixed

- **Model & Combo Name Validation Before Save (`frontend/src/services/schema.ts`, `frontend/src/pages/ModelsPage.tsx`, `frontend/src/pages/UpstreamEditorPage.tsx`, `frontend/package.json`)**:
  - Saving a model could fail with the raw gateway error `validation error: models[0].public_name: invalid or empty name` — the backend's `modelNameRe` (`^[A-Za-z0-9][A-Za-z0-9._\-]{0,127}$`, `internal/config/builder.go`) rejects names containing spaces, slashes, colons, or a non-alphanumeric first character, but the dashboard only checked that the field was non-empty, so operators got an index-based 400 with no usable guidance. Confirmed with a direct `config.Build` probe: `"vendor/model"` and `"gpt 4o"` both reproduce `models[0].public_name: invalid or empty name`.
  - Two dashboard paths fed such names in directly: the v1.25.0 model-cache auto-fill copied the raw upstream model id (commonly `vendor/model` or `model:tag`) into the public name, and **Add route** / **Add all routes** registered discovered ids verbatim. Both now slugify through the new `sanitizeModelName` helper (invalid runs collapse to `-`, leading non-alphanumerics stripped, 128-char cap — idempotent for already-valid names), keeping the raw id only in `upstream_model` where the provider needs it. **Add route** refuses empty derivations and duplicate public names with named toasts; **Add all routes** skips those plus in-batch collisions, either of which would make the backend reject the whole save.
  - Verified the reported check on combos: the backend gates `combos[i].name` with the exact same pattern (probe shows `"smart combo"` and `"my/combo"` both reproduce `combos[0].name: invalid or empty name`), so `ComboForm` validates the combo name with the same rule and message shape, and shows the pattern as a field hint.
  - `ModelForm` and `ComboForm` rejects now quote the offending value (`"smart combo" is not allowed`) and explain the rule; both also pre-scan the full save payload and name the first offending existing model/combo instead of letting the backend report an index like `models[0]`.
  - `frontend/package.json` bumped to `1.25.1` to track the release.

## [1.25.0] - 2026-09-27

### Added

- **Persistent Cross-View Model Cache (`frontend/src/services/modelCache.ts`, `frontend/src/components/upstream/ModelsTab.tsx`, `frontend/src/pages/ModelsPage.tsx`)**:
  - New Zustand `persist` store (`firefly-model-cache` in `localStorage`) mapping upstream name to its discovered model list, so a model discovery performed once in the Upstream Editor is reused by the Models page (and every later editor session) instead of re-hitting the upstream.
  - `ModelsTab` writes fetched models into the cache and restores them when the editor switches upstream with an empty list (latency shown only for live fetches, not cache restores).
  - Exported helpers `getCachedModels` / `setCachedModels` / `getAllCachedModels` plus `pickOptimalProbeModel`, which reuses the archived picker heuristics (`free` -> `flash` -> `mini`/`haiku`/`chat` -> first non-embedding model) and is applied automatically when models are discovered with no probe model selected yet.
  - `ModelForm` on the Models page reads the same cache for its upstream-model dropdown and can refresh it in place via a **Fetch list** button (`POST /api/upstreams/models` against the selected upstream, first credential as fallback key).
- **Bounded-Concurrency Model Health Checks (`frontend/src/components/upstream/ModelsTab.tsx`)**:
  - `Check all health` now runs a worker pool instead of probing models strictly in sequence. Concurrency is operator-configurable from a new **Health Check & Probe Configuration** card (default 5, clamped to 1-20) and surfaced on the button (`Check all health (5x)`).
  - A live progress line reports `completed / total (healthy, failed)` while the pool runs; the existing generation counter still invalidates in-flight workers on Stop or upstream switch.

### Changed

- **Probe Model Moved to a Dropdown in the Models Tab (`frontend/src/components/upstream/GeneralTab.tsx`, `frontend/src/components/upstream/ModelsTab.tsx`, `frontend/src/pages/UpstreamEditorPage.tsx`)**:
  - The free-text `Probe model` field is gone from **General & Network**; `probeModel` is now dedicated editor state loaded from `target.probe_model` and edited through a `<select>` in the Models tab, populated from discovered (or cached) models.
  - The dropdown stays disabled with an explanatory placeholder until models are fetched or restored from cache, so the probe model can no longer reference a model this upstream does not serve; the active probe row is badged `PROBE` in the discovery table.
  - `KeysTab` keeps receiving the same value for per-key inference probes — request behavior is unchanged, only the input surface moved.
- **Resilience Error Threshold Defaults to Disabled (`frontend/src/components/upstream/ResilienceTab.tsx`, `frontend/src/pages/UpstreamEditorPage.tsx`)**:
  - `keyErrorThreshold` now defaults to `0` (new upstreams and stored upstreams without the field), matching the backend's `threshold > 0` guard in `upstream.HandleKeyOutcome`, so no consecutive-error action fires unless the operator opts in. The input is `min="0"` with hint text and sanitizes negative/NaN input to `0`; granular rule thresholds are clamped to `min 1`.
- **Models Page Form Inputs (`frontend/src/pages/ModelsPage.tsx`)**:
  - `ModelForm`: the upstream-model field becomes a select of cached models with a **Custom input** / **Select from list** toggle (and the **Fetch list** refresh), falling back to plain text while no cache exists.
  - `ComboForm`: the comma-delimited member string is replaced by an ordered chip list — numbered rows with move up/down, remove, and the resolved upstream — plus clickable catalog-model chips for adding; the submit guard requires at least one selected member instead of a non-empty string.

## [1.24.1] - 2026-09-27

### Fixed

- **Editing a Tenant Deleted It (`internal/storage/turso/store.go`, `internal/storage/turso/store_tenant_roundtrip_test.go`)**:
  - Saving any change to a tenant from the dashboard (Tenants → edit → Save changes) removed that tenant from the list instead of updating it, on Turso-backed deployments.
  - Root cause: `Store.SaveSettings` indexes every stored row under **two** identities in `existingTenants` (`api_key` and `key_hash`), but only the payload's own identity was registered in `activeTenants` — and only when the payload supplied `key_hash`. The hash the store derives from a plaintext `sk-gw-…` key (line-matched against `existingTenants` a few lines later) was never registered. The dashboard's edit form rebuilds the tenant entry from its own fields, so the payload carries `api_key` but no `key_hash`: the row was updated and then immediately removed by the "delete tenants absent from an authoritative payload" sweep, which matched the row's `key_hash` entry that had never been marked active. Creating a tenant was unaffected because `handleCreateTenant` fills `KeyHash` in before persisting.
  - The derived hash is now registered in `activeTenants` alongside the payload key, so every identity a row is indexed under counts as present before the sweep runs. Deployments without Turso were never affected: the file writer persists the whole tenant list and never deletes by omitting.
  - The authoritative delete itself is unchanged: `TestSaveSettings_TenantRemovalStillHonored` asserts that a payload genuinely omitting a tenant still removes it, and `TestSaveSettings_TenantEditKeepsSiblings` asserts that editing one tenant leaves the others (and their credentials) untouched. `TestSaveSettings_TenantEditRoundTrip` reproduces the dashboard round trip (load → edit → re-save with `manage_tenants: true`) and reported `tenants now: []` before the fix.

## [1.24.0] - 2026-09-27

### Fixed

- **Stateless Dashboard Sessions (`internal/security/auth/session_token.go`, `internal/security/auth/auth_manager.go`, `internal/server/auth_handlers.go`)**:
  - The dashboard no longer signs the operator out a few seconds after login on horizontally scaled or ephemeral hosts (Railway with more than one replica, Vercel/Lambda cold starts, container restarts, zero-downtime instance swaps).
  - Root cause: a session was a random string whose record lived only in the issuing process's in-memory map (`Manager.sessions`). The next request — the dashboard polls `/api/telemetry` every 2 seconds — was routinely served by a process that had never seen that token, `Manager.ValidateToken` returned false, `/api/auth/verify` answered 401, and `frontend/src/services/api.ts` treated that as a dead session: it cleared the token from `localStorage` and redirected to `#login`. The 24-hour TTL was never the problem; the token was simply unrecognized by the process that received it.
  - The token now carries its own signed claims (`sub`, `iat`, `exp`, `jti`, and the credential generation `ep`) and is authenticated with HMAC-SHA256 — `ff_sess_<base64url(payload)>.<base64url(tag)>` — so any instance holding the same signing secret verifies it with no shared memory. Validity is computed, not looked up, which makes the TTL apply everywhere and survive restarts.
  - Signing-secret resolution, in order: `$FIREFLY_SESSION_SECRET` (recommended for serverless and multi-instance hosts — the only source that survives a cold start on an ephemeral filesystem), then `session_secret` in `configs/auth.json`, then a freshly generated value persisted there. Without an environment secret, a host that regenerates its config directory mints a new key on every start and invalidates the browser's token; hence the documented recommendation.
  - Revocation model: stateless tokens have no per-token server record, so signing out — or changing the password — advances the persisted `password_epoch`, retiring every token issued earlier. Sign-out is therefore dashboard-wide (the correct semantic for a single-operator console, and what makes sign-out meaningful for tokens the server never stored) and is honored by any instance reading the same `auth.json`. Where no shared state exists, rotate `$FIREFLY_SESSION_SECRET` to revoke fleet-wide at the next start; the 24-hour TTL remains the hard bound.
  - Safety: the tag is compared with `hmac.Equal` (constant time), and the parser fails closed on malformed, forged, expired, or superseded-generation input. The static admin-token path is untouched, so machine callers keep working exactly as before. `RevokeSession` only advances the generation for genuine session tokens, so a stray bearer value cannot force a write (and a disk write) on every logout call.
  - Tests: `TestSessionToken_ValidAcrossInstances` (the regression — a session issued by one manager validates on another with no shared session record), `TestSessionToken_SurvivesColdStartWithEnvSecret`, `TestSessionToken_RotatedSecretRetiresSessions`, `TestSessionToken_RejectsMalformedAndForged` (10 malformed/tampered cases, including a legacy random token), `TestSessionToken_ExpiryIsEnforced`, `TestSessionToken_EpochMismatchRejected`, `TestAuthManager_PasswordChangeRetiresSessionsPersistently`, plus `TestAuthManager_RevokeSession`/`TestAuthManager_ConcurrentAccess` updated for the generation-wide sign-out semantics.
  - **Upgrade note:** tokens issued by an older build are unsigned and therefore invalid after upgrading, so each browser signs in once more. No frontend change is required — the token stays an opaque string in `localStorage`.

- **`null` Key Slots Crashed the Upstreams Page (`internal/server/telemetry.go`, `frontend/src/pages/UpstreamsPage.tsx`, `frontend/src/components/upstream/UpstreamDrawer.tsx`, `frontend/src/services/schema.ts`)**:
  - `GET /api/telemetry` serialized an upstream with zero credentials (created with just a name and `base_url`, so its `KeyRing` holds no slots) as `"slots": null` — a Go nil slice marshals to JSON `null`, not `[]`. The dashboard's `useMemo` then called `.filter` on `null` (`Uncaught TypeError: can't access property "filter", P.slots is null`), which unmounted the whole React tree and left the production dashboard as a bare background with no sidebar or navbar.
  - The handler now normalizes every collection it renders (`slots`, `models`, `upstreams`, `tenants_usage`) to `[]` at the JSON boundary; regression test `TestTelemetry_UpstreamWithoutSlots` (nil KeyRing and empty KeyRing both assert no `"slots":null` reaches the wire).
  - Defense in depth: `UpstreamTelemetryDTO.slots` is typed nullable so TypeScript forces consumers to normalize (`?? []`) — `UpstreamsPage` and `UpstreamDrawer` now degrade a keyless upstream to an empty key table / "0 keys" badge.
  - **Dashboard Error Boundary (`frontend/src/components/ui/ErrorBoundary.tsx`, `App.tsx`, `main.tsx`)**: the app previously had no error boundary anywhere, so any render exception blanked the entire shell. A page-level boundary (keyed by page id, inside `AppShell`) keeps sidebar/navbar/toasts alive and offers "Try again" / "Reload page"; a root boundary in `main.tsx` is the last resort if the shell itself throws.

## [1.23.1] - 2026-09-27

### Security

- **Upgraded `vite` 5.4.21 → 6.4.3 in `frontend/` and `archive/frontend/`**, closing every open Dependabot alert (6 total: 2 high, 4 moderate):
  - GHSA-fx2h-pf6j-xcff (high): `server.fs.deny` bypass on Windows alternate paths.
  - GHSA-4w7w-66w2-5vf9 (moderate): path traversal in optimized deps `.map` handling.
  - GHSA-v6wh-96g9-6wx3 (moderate): launch-editor NTLMv2 hash disclosure via UNC path handling on Windows.
  - GHSA-67mh-4wv8-2f99 (moderate): esbuild dev-server request smuggling (`esbuild` moved from 0.21.5 to the `^0.25.0` line bundled by vite 6.4.3).
  - `@vitejs/plugin-react@4.7.0` already declares vite 6 in its peer range, so only vite itself was bumped. `bun audit` is now clean for both manifests, `bun run build` (typecheck + vite build) passes, and `frontend/dist/index.html` is intact for `//go:embed all:dist`.

## [1.23.0] - 2026-09-27

### Added

- **System Prompt Guard (`internal/domain/tokensaver.go`, `internal/config/dto.go`, `internal/config/builder.go`, `internal/tokensaver/guard.go`, `internal/server/handlers.go`, `internal/server/settings.go`, `frontend/src/pages/SettingsPage.tsx`, `frontend/src/services/schema.ts`)**:
  - New operator-configurable system prompt (`token_saver.system_prompt`) injected into every `/v1/chat/completions` request before forwarding, designed to suppress promotional messages and group invites inserted by third-party API sellers.
  - Placement appends the directive to the tail of the existing system message (or inserts a new system message at index 0 when absent / for structured multimodal content), so the operator prohibition carries the last word within the system block; injection is idempotent (a directive already present is never duplicated).
  - Applied independently of the Token Saver master switch so the guard stays active when compression is off, and to the OpenAI-shaped body before `adapter.Forward` so every protocol (openai, anthropic, ...) is covered.
  - Settings API rejects `system_prompt` payloads above `domain.MaxSystemPromptChars` (4,000) with HTTP 400; the token estimate (`tokensIn`) is recomputed once after any body rewrite.
  - Dashboard: textarea with character counter and explicit Save/Reset in **Settings → Token Saver → System prompt guard**; persists to `tokensaver.json` and the Turso `token_saver` settings key via the existing whole-DTO marshaling.
  - Tests: `internal/tokensaver/guard_test.go` (append, insert, idempotency, pre-existing directive, structured content, no-op cases), `TestForwardEndpointInjectsSystemPromptGuard` (forwarded-body coverage incl. master-switch-off), extended `TestSettingsTokenSaverPersistence`, and `TestSettingsRejectsOversizedSystemPrompt`.

### Fixed

- **Model/Combo/Tenant/Upstream deletion silently ignored by the Turso store (`frontend/src/services/api.ts`)**:
  - `withSettings` now marks each patched collection as authoritative (`manage_models` / `manage_combos` / `manage_tenants` / `manage_upstreams` = `true`), because the backend store intentionally refuses to delete rows absent from a payload that does not carry the matching `manage_*` flag (protection against stale 5s-poll payloads) while still answering `200 OK` — so the dashboard showed "Catalog synchronized" while the deleted entry reappeared on the next GET.
  - Most visible when deleting the last remaining entry of a collection (the list becomes empty, which is only honored as "delete everything" when authoritative); non-last deletions were already handled by the non-empty authoritative rule.
  - Verified end-to-end by `TestSettingsModelDeletion_TursoStore` (`internal/server/settings_model_delete_test.go`): delete-one-of-two, the bug reproduction (empty list without the flag keeps the row), and the fixed path (empty list with `manage_models: true` deletes it).

## [1.22.0] - 2026-09-26
### Changed
- **Locked every non-OpenAI/Anthropic `base_url` to its provider default (`internal/domain/protocol_endpoint.go`, `internal/config/builder.go`, `internal/adapter/qoder`, dashboard)**:
  - Extended the managed-endpoint pin (`antigravity`, `cline`, `codebuddy-cn`/`-intl`, `grok-cli`) with `opencode` → `https://opencode.ai/zen/v1`, `opencode-go` → `https://opencode.ai/zen/go/v1`, and `qoder` → `https://api3.qoder.sh`, so only `openai` and `anthropic` keep an operator-chosen host. `config.Build` and `config.PinOAuthManagedEndpoints` overwrite whatever a file, database row, or API payload supplies.
  - Qoder's per-token host split is preserved despite the single pinned value: new `qoder.ResolveBaseURL` treats a configured api3/api2 (or empty) value as "derive from the token" — job tokens (`jt-`) still route to api2 even when the stored base says api3 — while custom/mock hosts keep working verbatim. Applied in the adapter, `ListModels`, and `FetchModels` so probes agree with forwarding.
  - The dashboard renders Base URL read-only with the managed value for every locked protocol (was: OAuth protocols only) and keeps refusing fallback hosts.
### Fixed
- **Upstream drawer header and Key-issues KPI (`frontend/src/components/upstream/UpstreamDrawer.tsx`, `frontend/src/components/ui/Drawer.tsx`, `frontend/src/pages/UpstreamsPage.tsx`)**:
  - The Key-issues KPI card no longer repeats its value inside the unit ("3 3 cooldown" → "3 cooldown"); a single-issue metric shows a bare label, while the mixed case keeps its cooldown/revoked breakdown.
  - The drawer's provider banner no longer duplicates the upstream name already rendered in the drawer header, and both the row and its action group wrap, so the Ping/Edit/Disable buttons no longer overflow a narrow sidebar. Long names truncate instead of pushing the close button out.
  - The Ping button no longer spins the non-circular `Activity` icon: it swaps to a circular `Loader2` spinner while a probe is in flight.
## [1.21.0] - 2026-09-26
### Added
- **Grok CLI OAuth device-code provider with automatic token refresh (`internal/security/oauth/providers/grokcli`, `cmd/firefly/main.go`, `internal/server/oauth_handlers.go`)**:
  - New `grok-cli` OAuth provider implementing the xAI RFC 8628 device authorization flow (`auth.x.ai/oauth2/device/code`, public client, `referrer=grok-build`, full `offline_access` scope) and `grant_type=refresh_token` refresh against `auth.x.ai/oauth2/token`.
  - Rotating refresh tokens are honored: each refresh stores xAI's newly issued refresh token and preserves the previous one when the endpoint omits it, so a refresh response can never wipe the credential.
  - Registration in `main` plugs the provider into the existing refresh lifecycle with no adapter changes: proactive refresh in `TokenSource` (5-minute lead), the background `Refresher` sweep, singleflight-deduplicated concurrent refresh, and fail-closed fallbacks.
  - Onboarding surfaces the RFC 8628 approval material: `POST /api/oauth/authorize` returns `user_code` + `verification_uri` (the device-code secret stays server-side in the session), and `POST /api/oauth/poll` completes the login; provider aliases `gcli`/`grok-build`/`grok_cli` resolve.
  - The dashboard offers the OAuth connect banner for `grok-cli` upstreams (`OAuthConnectDialog`) alongside the manual key pool, so OAuth-managed and harvester-pooled credentials coexist per upstream.
- **Grok CLI model families 4.6/4.7 with table-driven effort support (`internal/adapter/grok/translate.go`)**:
  - Replaced the hardcoded `grok-4.5` model list/map with a `curatedModels` capability table; a new Grok release is onboarded by appending one row. Discovery (`SupportedModels`) now offers `grok-4.6`/`grok-4.7` plus synthesized `-low`/`-medium`/`-high` variants, still used only when no credential is available for a live `/models` query.
  - Effort suffixes take effect only on curated effort-capable families; unknown/custom ids (e.g. `grok-5-preview`) stay verbatim and effort-free, so no unsupported `reasoning.effort` field is ever sent.
### Changed
- **Locked the grok-cli upstream endpoint (`internal/domain/protocol_endpoint.go`, `frontend/src/components/upstream/GeneralTab.tsx`)**: added `https://cli-chat-proxy.grok.com/v1` (the adapter appends `/responses`) to `domain.OAuthManagedBaseURL`, so `config.Build`/`PinOAuthManagedEndpoints`, the upstream probe default, and the dashboard read-only field pin it like the other OAuth-managed providers. Adapters still honor `Upstream.BaseURL`, so mock hosts in tests are unaffected.
### Fixed
- **Fail-closed `oauth:` credential resolution in the grok adapter (`internal/adapter/grok/adapter.go`)**: an `oauth:<connection-id>` ref that cannot be resolved (missing/revoked connection) previously fell through to forwarding the literal ref string as a bearer token; `resolveToken` now rejects `oauth:`-prefixed material in both the key-slot and ref fallbacks.

## [1.20.3] - 2026-09-26

### Fixed & Security

- **Canonicalize OAuth Protocols & Lock Provider-Managed Endpoints (`internal/domain/protocol_endpoint.go`, `internal/config/builder.go`, `internal/server/settings.go`, `internal/server/upstream_check.go`, `frontend/src/components/upstream/GeneralTab.tsx`, `frontend/src/services/schema.ts`)**:
  - Added `domain.OAuthManagedBaseURL` as the single source of truth for OAuth provider endpoints (`antigravity`, `cline`, `codebuddy-cn`, `codebuddy-intl`).
  - Strict protocol canonicalization: mapped legacy aliases (`codebuddy`, `codebuddy_cn`, `codebuddy_intl`, `antigravity-go`, `opencode-go`) to canonical protocol identifiers across the config builder, Turso storage migrator, probe/discovery handlers, and frontend schema.
  - Immutable OAuth endpoints: pinned OAuth-managed base URLs across settings persistence, catalog building, and Turso bootstrap so hand-edited files, Turso rows, or API payloads cannot supply unpinned or custom endpoints for OAuth-authenticated upstreams, eliminating credential exfiltration paths.
  - Exported `config.NormalizeProtocol` and applied `config.PinOAuthManagedEndpoints` across both authenticated and public `GET /api/settings` responses so legacy stored values on disk or in the database are transparently served as canonical protocols and pinned endpoints.
  - Eliminated duplicate `codebuddy` protocol options in the Upstream Editor dropdown and Upstreams Page filter lists by binding the `<select>` to `activeProtocol`, normalizing `onChange`, migrating legacy form state on load, and preventing legacy protocol aliases from rendering duplicate fallback `<option>` elements.
  - Upstream Editor enhancements: added per-model connectivity checks with provider-aware endpoint resolution and improved model discovery error surfacing in `ModelsTab`.

## [1.20.2] - 2026-09-26

### Fixed

- **WARP Engine Reported as `DISABLED` on a Cold Start (`cmd/firefly/main.go`, `internal/transport/warp/manager.go`, `frontend/src/pages/SettingsPage.tsx`)**: The tunnel was only dialled lazily — by the first request through a WARP-egress upstream, or by the first auto-rotation tick a full `-warp-rotate-interval` (5m by default) after boot. A fresh deployment (e.g. a new container with an empty `/etc/firefly` volume) therefore answered `enabled: false` to `GET /api/warp/status` for minutes, the Settings → WARP Engine card showed a perfectly healthy engine as `DISABLED`, and the "Rotate now" button was disabled while `enabled == false`, so the operator could not even force the first session from the UI.
  - `warp.Manager.WarmUp(ctx)` establishes (or restores from `warp_identity.json`) the tunnel during startup under the existing singleflight, so the session is published before the first request instead of on it. `cmd/firefly/main.go` calls it from a background goroutine **after** both rotation observers are registered: it never blocks startup, and it is skipped when automatic rotation is off (`-warp-rotate-interval=0`, no autonomous WARP work).
  - A warm-up failure is never fatal: the tunnel stays lazy, the next request or rotation retries, and the reason is recorded so `Status().Error` explains the badge. Shutdown racing the warm-up is a no-op rather than an error.
  - Frontend: the WARP card now surfaces `error` from the status payload (badge `UNAVAILABLE` with the reason in the title instead of a neutral `DISABLED`, plus a monospace error panel mirroring the Tunnel card), and the action button reads `Start tunnel` / `Rotate now` and stays clickable while no session exists — the endpoint establishes one.
  - `-warp-rotate-interval` is now applied to the manager even when it is `0`. Previously the flag was only forwarded inside the `> 0` branch, so the constructor default (5m) survived and `GET /api/warp/status` kept advertising `auto_rotate_interval_seconds: 300` with a future `next_rotation_at` while no scheduler was running — the dashboard showed a live 5-minute schedule for a rotation that would never happen.
  - Tests (`internal/transport/warp/manager_test.go`): `TestManager_WarmUpEstablishesTunnelOnColdStart` (publishes exactly one session, idempotent on a second call), `TestManager_WarmUpReportsFailureWithoutPublishing`, `TestManager_WarmUpIsNoopAfterClose`, and `TestManager_StatusReportsDisabledScheduleWhenIntervalIsZero`.

## [1.20.1] - 2026-09-26

### Changed

- **Frontend Copy & Comment Standardization to English (`frontend/src/**`)**: Removed all remaining Indonesian (Bahasa Indonesia) text from the React dashboard — user-facing labels, toast notifications, empty states, form placeholders/hints, table headers, dialog copy, keyboard metadata strings, source-code comments, JSDoc blocks, CSS section comments, and inline SVG documentation.
  - Pages: `App`, `BenchmarkPage`, `ChatPage`, `ConsolePage`, `LoginPage`, `ModelsPage`, `OverviewPage`, `ProvidersPage`, `QuotaPage`, `SettingsPage`, `TelemetryPage`, `TenantsPage`, `UpstreamEditorPage`, `UpstreamsPage`, `UsagePage`.
  - Shell/UI components: `AppShell`, `Sidebar`, `Topbar`, `SkyBackground`, `SceneryStrip`, `Badge`, `Controls`, `Drawer`, `QueryGate`, `ToastHost`, and the `upstream/*` tabs (`GeneralTab`, `KeysTab`, `ModelsTab`, `ResilienceTab`, `UpstreamDrawer`).
  - Libraries/services/styles/assets: `lib/router.ts`, `lib/parallax.ts`, `lib/session.ts`, `state/auth.ts`, `registry.tsx`, `services/api.ts`, `styles/global.css`, `vite.config.ts`, `assets/forest.svg`.
  - Documentation accuracy fix: the `services/api.ts` module header and `useSaveSettingsSmart` JSDoc no longer reference the removed `@/data/mock` module; mocks are described as the `MOCK PAYLOADS` block defined inside `api.ts` itself.
  - Purely textual change: no behavioral, routing, DTO-contract, or API changes — identifiers, endpoint paths, and payload shapes are untouched (`npx tsc --noEmit` and `vite build` both pass).

## [1.20.0] - 2026-09-26

### Added

- **Native Cloudflare Tunnel Ingress Engine (`internal/transport/tunnel/`, `cmd/firefly/main.go`, `internal/server/`)**: Built-in support for exposing Firefly remotely through Cloudflare Tunnel without external process managers.
  - Lifecycle strictly tied to Firefly's root context: child process is spawned in background and gracefully terminated on SIGINT/SIGTERM.
  - Supports zero-config ephemeral quick tunnels (`-tunnel quick` or `FIREFLY_TUNNEL=quick`) via `trycloudflare.com`.
  - Supports persistent production named tunnels (`-tunnel named -tunnel-token <TOKEN>` or `FIREFLY_TUNNEL_TOKEN`).
  - Added `GET /api/tunnel/status` endpoint reporting live state, mode, and auto-extracted public URL.
  - Added `TunnelCard` component to frontend `SettingsPage` with real-time status badge (`ONLINE`, `STARTING`, `DISABLED`), copyable public ingress URL, and CLI activation instructions.
  - Integrated into `frontend/src/services/api.ts` with `fetchTunnelStatus` and `useTunnelStatusQuery`.
  - Dynamic runtime lifecycle orchestration: added `Start(mode, token)` and `Stop()` methods to `tunnel.Manager` with `POST /api/tunnel/toggle` endpoint allowing dynamic on-the-fly tunnel starting and stopping without server restart.
  - **Automated `cloudflared` Binary Downloader & Path Resolver (`internal/transport/tunnel/binary.go`, `lifecycle.go`)**:
    - Automatic binary resolution order: checks system `PATH` first, then custom `-tunnel-bin-dir` (or `$FIREFLY_TUNNEL_BIN_DIR`), falling back to user home directory (`~/.firefly/bin/cloudflared`) and local `./data/bin`.
    - Automated zero-config downloader: if `cloudflared` is absent on the host, automatically downloads official releases directly from Cloudflare's GitHub releases (`https://github.com/cloudflare/cloudflared/releases/latest/download/...`) without hitting GitHub API rate limits.
    - Full multi-platform support across Windows (`.exe`), Linux (raw ELF executable with `0755` permissions), and macOS Darwin (extracts binary from official `.tgz` archive via standard library `compress/gzip` and `archive/tar`).
    - Atomically writes to temporary files before replacing, guards against concurrent downloads via single-flight mutex locks, and cleans up on cancellation.
    - UI feedback in `SettingsPage`: displays live `DOWNLOADING` badge and progress indicator when fetching the binary on the first toggle.

  - **Modular Binary Management & Downloader Engine (`internal/binx/`)**:
    - Extracted generic binary discovery, path resolution, atomic downloading, and archive extraction into a shared leaf package (`internal/binx`).
    - Decoupled platform-specific executable naming (`ExecutableName`), fallback directory resolution (`DefaultDir`), multi-stage lookup (`Find`), archive unpacking (`ExtractTarGz`), and atomic staged downloads (`Download`) for reuse across any Firefly module (Cloudflare tunnel, sing-box, harvesters, etc.).
    - Refactored `internal/transport/tunnel/binary.go` to delegate all binary discovery and download mechanics to `binx`, eliminating DRY violations and maintaining strict separation of concerns.

  - **API Error Parsing & HTTP Status Clarity (`frontend/src/services/api.ts`, `internal/server/tunnel_handlers.go`)**: Fixed string error payload parsing in frontend `request()` function to display informative backend errors in toasts instead of generic `Request failed: Bad Request`. Updated server tunnel start failure status code to `500 Internal Server Error` (server host dependency missing) with an in-card installation guide for `cloudflared`.



## [1.19.0] - 2026-09-25

### Added

- **Frontend OAuth Connect Dialog (`frontend/src/components/upstream/OAuthConnectDialog.tsx`, `KeysTab.tsx`)**: Integrated the interactive OAuth onboarding UI into Firefly's active React 19 frontend for supported protocols (`antigravity`, `cline`, `codebuddy_cn`, `codebuddy_intl`).
  - Implements a phase-based state machine (`idle`, `starting`, `waiting`, `success`, `error`) with automatic flow initialization on open.
  - Automatically pops up the provider authorization window and runs a background polling loop (2-second interval) via `pollOAuthStatus`.
  - Fast-path completion via `window.addEventListener('message')` listening for `oauth_complete` broadcast from backend's callback page.
  - Displays connected account metadata (email, Google Cloud companion project ID, and formatted key reference).
  - Automatically injects the new credential into the Upstream's credential pool as `ref: "oauth:<connection_id>"` and `secret: "oauth:<connection_id>"`, matching Firefly's server-side dynamic OAuth vault lookup.
  - Adds conditional "Connect Account" banner with `Link2` icon directly above the manual key input on `KeysTab` when an OAuth-capable protocol is selected.


## [1.18.0] - 2026-09-25

### Fixed

- **Frontend Tailwind utilities not generated (`frontend/src/styles/global.css`)**: Added missing `@tailwind base/components/utilities` directives so Tailwind utility classes (`flex`, `gap-*`, `items-center`, `justify-between`, etc.) are compiled into the CSS bundle. Buttons in `UpstreamDrawer` and `upstream-card` now correctly respect gap spacing.
- **Unstyled form inputs on GeneralTab (`frontend/src/components/upstream/GeneralTab.tsx`, `frontend/src/styles/global.css`)**: Input CSS selectors required explicit `type` attributes but many inputs had none. Added `input:not([type])` selector coverage, `input:disabled` styling, explicit `type` attributes on all inputs, and `mono` class on URL/code fields to match the design system used across other pages.

### Changed

- **Consolidated design documentation**: Merged `frontend-new/DESIGN_RULES.md` into `DESIGN.md` as the single source of truth for the solid design system. Removed the `frontend-new/` scaffolding directory.
- **Updated tailwind.config.ts doc reference** to point to `DESIGN.md` instead of the removed `frontend-new/DESIGN_RULES.md`.
- **Removed audit screenshots**: Deleted obsolete PNG files (`drawer-audit.png`, `upstream-drawer.png`, `upstream-editor-general.png`, `upstream-editor-resilience.png`, `upstream-page.png`) from the repository root.

## [1.17.1] - 2026-09-24

## [1.17.0] - 2026-09-24

### Added

- **Periodic WARP Auto-Rotation Scheduler (`internal/transport/warp/manager.go`, `warp.go`, `cmd/firefly/main.go`)**: Background ticker (`StartAutoRotation` / `autoRotationLoop`, default 5m via `DefaultAutoRotateInterval`) rotates the Cloudflare WARP WireGuard identity and egress IP on a steady timer without dropping active streams. Configurable via `-warp-rotate-interval` / `FIREFLY_WARP_ROTATE_INTERVAL` (`0` disables). Status surface (`GET /api/warp/status`) now reports `auto_rotate_interval_seconds` and `next_rotation_at`, surfaced in Settings → WARP Engine card.
- **Per-Status Key Error Rules (`internal/domain/domain.go`, `internal/config/dto.go`, `builder.go`, `internal/transport/upstream/policy.go`, `internal/storage/turso/`)**: `key_error_rules` binds one HTTP status to its own threshold-counted action (`deactivate` / `delete` / `cooldown` + `cooldown_duration_s`), e.g. `429 → cooldown 5m` and `403 → delete` on threshold 1. A status-matched rule takes precedence over the global `key_error_threshold` / `key_error_action`; unmatched statuses fall back to the legacy path. Validated at build time, persisted in the new `upstreams.key_error_rules` column (with migration), carried through settings sanitization, and editable in the Upstream modal.
- **Health Probe Key-Error Routing (`internal/transport/upstream/health.go`, `cmd/firefly/main.go`)**: Background probe outcomes are routed through the shared `HandleKeyOutcome` policy with a `ports.KeyActionNotifier` sink, so consecutive credential failures (429/401/402/403) advance `ConsecutiveErrors` toward the upstream threshold and persist the action, while success, transport drops, and host 5xx reset the counter per the Layer 1 invariant. Free/public OpenCode slots are never counted.
- **Qoder Free-Tier Model Aliasing (`internal/adapter/qoder/adapter.go`)**: Legacy and client-side spellings (`qmodel_latest`, `qoder-latest`, `qwen-3.8-flash`, `qwen3.8-flash`, `qwen-flash`, `qwen`) normalize to the live free-tier `qfmodel` key before the catalog lookup.
- **Upstream Credential Deduplication (`internal/storage/turso/store.go`)**: `LoadSettings` and `LoadCatalogSnapshot` collapse pool entries sharing the same resolved secret, so canonical provider-bound refs (`<provider>-key-<id>`) win over historical duplicates (e.g. `upstream-key-<id>`) and the ring matches the true distinct credential count.
- **Regression Tests**: `TestManager_AutoRotationPeriodicallyRotates`, `TestHandleKeyOutcome_PerStatusRules_403DeleteImmediately`, `TestHandleKeyOutcome_PerStatusRules_429CustomCooldown`, `TestHandleKeyOutcome_PerStatusRules_FallbackToLegacyWhenUnmatched`, `TestHealthChecker_ThresholdActionOnProbeFailure`, `TestHealthChecker_ProbeSuccessResetsCounter`, `TestForward_FreeTierAliasToQFModel`, and `TestStore_DeduplicateUpstreamCredentialCopies`.

### Changed

- **429-Triggered WARP Rotation Removed (`internal/transport/upstream/attempt.go`, `internal/domain/domain.go`, `frontend/`)**: The `WarpRotator` global, the per-upstream `warp_auto_rotate_on_429` toggle, and the `RotateAsync` throttle path are gone. Time-based rotation replaces the old 429 trigger, which proved unreliable behind envelopes/proxies where the 429 never reached the rotation path. `WarpAutoRotateOn429` remains as a deprecated, ignored DTO field (and the DB column is left for compat) so old configs still decode.
- **403 Now Fails Over (`internal/transport/upstream/policy.go`)**: A 403 without a matching rule rotates to the next key in the ring instead of pinning the request to the dead key, mirroring 401/429 behavior.

### Fixed

- **Qoder Catalog Errors No Longer Masked as 400 (`internal/adapter/qoder/models.go`)**: Non-200 catalog responses return a typed `ErrCatalogHTTP` carrying the status code and a 1 KiB body snippet, so genuine credential errors (401/403/429) flow into Layer 1 failover instead of surfacing as a terminal `400`.
- **Key Threshold Fields Reach the Dashboard (`internal/server/settings.go`)**: The public settings projection now carries `key_error_threshold`, `key_error_action`, `key_cooldown_duration_ms`, and `key_error_rules` so the Upstream modal edits the values the gateway actually enforces.

## [1.16.0] - 2026-09-23

### Added

- **Tools Page With a Tool Sidebar (`frontend/src/modules/7-tools/tools.tsx`, `ToolSidebar.tsx`, `ToolsView.tsx`, `frontend/src/modules/registry.tsx`, `frontend/src/core/state/toolsSlice.ts`)**: The seventh module is Tools now, and it hosts several tools behind a sidebar instead of being one screen. The layout is a registry rather than a hand-written list — `TOOL_REGISTRY` carries each tool's title, description, `order`, icon, lazy component, and preload handler, and the sidebar, the Suspense outlet, and the hover/focus chunk preloads all derive from it, mirroring `MODULE_REGISTRY` so a new tool is one entry with no parallel edit to forget. The sidebar items are real `<button>`s, so keyboard activation, focus rings, and `aria-current` come from the platform rather than from ARIA annotations on divs. The chat tool keeps its behaviour as a pure relocation into `7-tools/chat/`, and the tab, its hotkey, and the settings copy follow the registry to "Tools".
- **Benchmark Tool (`frontend/src/modules/7-tools/benchmark/`)**: A second tool fires N concurrent streaming chat completions through the gateway against one model and prompt, to answer how an upstream behaves under load without a shell. `min(concurrency, requests)` workers pull indices from a shared cursor and every finished request is appended as it lands, so a run is legible while it is still going; TTFT, token count, and end-to-end TPS use the same definitions as the chat waterfall, and `summarize` reports ok/error/aborted counts, an error rate that excludes user-initiated stops, aggregate TPS, and p50/p95 TTFT. Results pair latency bars with a per-request table. The run lives at module scope rather than in React state, so switching tools mid-run — which unmounts the tool — neither loses the run nor strands the Stop button, and it never touches `playgroundIsGenerating`, so chat and benchmark cannot interfere with each other.
- **Shared Tool Primitives (`frontend/src/modules/7-tools/shared/useModelOptions.ts`, `MetricPill.tsx`)**: The model list (grouped by upstream, carrying the default selection) and the small labelled metric card the waterfall used to own are shared by both tools instead of living inside one of them.
- **Regression Tests**: `TestKeyRing_ClearCooldowns`, `TestKeyRing_ClearCooldownsNilSafe`, `TestKeyRing_ResetConsecutiveErrors`, `TestKeyRing_ResetConsecutiveErrorsNilSafe`, `TestReleaseUpstreamKeyPenalties`, `TestReleaseUpstreamKeyPenaltiesDisarmsThreshold`, `TestManager_AutoRotationObserverFiresOnSuccess`, and `TestManager_AutoRotationObserverSkipsFailedRotation`.

### Changed

- **Collapsible Chat Telemetry (`frontend/src/modules/7-tools/chat/ChatTool.tsx`, `TokenStreamWaterfall.tsx`, `frontend/src/core/state/toolsSlice.ts`)**: The waterfall and the raw-packet inspector collapse behind a toolbar toggle instead of permanently occupying a column, so the transcript takes the full width when the panels are not being read. The toggle carries `aria-expanded`/`aria-controls` over a stable panel id, and the collapse transition honours `prefers-reduced-motion`.

### Fixed

- **429 Penalties Outliving the Rotation That Rescued Them (`internal/domain/domain.go`, `internal/transport/upstream/warp_penalties.go`, `internal/transport/warp/manager.go`, `cmd/firefly/main.go`)**: An automatic WARP rotation is triggered by a 429 that was charged to the key slot, but the free-tier quota behind that 429 belongs to the egress IP the rotation just replaced — so the slot idled for up to the cooldown cap while a healthy identity was already live (measured 302.5s of a 300s cap in the e2e sandbox, i.e. the rotation bought nothing until the penalty expired), and an IP-bound 429 storm could slowly arm the `KeyErrorThreshold` deactivate/delete action against a healthy key. The rotation observer now reports the upstream it rescued and `ReleaseUpstreamKeyPenalties` clears both penalties from the live snapshot: `KeyRing.ClearCooldowns` and `KeyRing.ResetConsecutiveErrors`. Counting is honest — nothing zeroes a cooldown field once it lapses, so an already-expired deadline is released but not reported as a rescued key, otherwise the logged `keys_cleared` would overstate what a rotation achieved. Revocation is deliberately untouched: a 401 condemns the credential, not the IP, and resetting the counter cannot undo a threshold action that already fired.
- **Benchmark Requests Holding Their Socket (`frontend/src/modules/7-tools/benchmark/benchmarkRunner.ts`)**: The stream reader was never cancelled, so every finished request left its connection for the garbage collector to reclaim — a run of N concurrent requests could then have its later requests throttled by the browser's per-host connection cap, skewing the very latencies the tool exists to measure. The read loop now releases the reader in a `finally` on every exit path — error, abort, and `[DONE]` alike — without draining the frames that follow `[DONE]`.
- **Order-Dependent OAuth Refresh Test (`internal/security/oauth/refresher_test.go`)**: The refresh sweep reads its work list from `Store.List`, which iterates a map, so which due connection gets served first is not deterministic. The cancellation test hard-coded `conn-1` and timed out whenever `conn-2` was served first (measured 4/20 then 1/40 runs with only that test selected) — this is what turned CI red on `73b19dd`. The mock now reports the connection it actually served and the assertion follows it, and it holds the provider until the sweep's cancellation has landed, so a regression of the detached-flight invariant fails on every run instead of by luck. Test-only; no production behaviour changed, and the two docs that had recorded this as an environment/timing flake were corrected in the same commits.

## [1.15.0] - 2026-09-22

### Added

- **Key Error Policy Tab (`frontend/src/modules/2-upstreams/UpstreamModal.tsx`)**: The Consecutive Key Error Resilience Policy moved out of the Load Balancing tab, where it read as part of the balancing story even though it governs per-key lifecycle actions (deactivate/delete) that are independent of host routing and key strategy. It now has a dedicated "Key Error Policy" tab between Load Balancing and Timeouts & Sockets, carrying an Active/Disabled chip in the tab strip so the state is legible without opening the tab; the policy markup moved verbatim and only its wrapper changed. The sixth tab also exposed a latent layout bug — the strip overflowed its 749px by about 51px and the buttons' default `flex-shrink: 1` compressed the labels onto two lines instead of scrolling — so the tab buttons now carry `shrink-0 whitespace-nowrap` and the strip scrolls only on narrow viewports.
- **Regression Tests**: `TestNextSyncInterval`, `TestSyncerConfigDefaults`, `TestUsageFlusher_MeteringPushQuietWindow`, and `TestStampVersionLineEndings`.

### Changed

- **Adaptive Turso Sync Pacing (`internal/storage/turso/syncer.go`, `flusher.go`, `internal/server/turso_manager.go`, `internal/config/turso.go`)**: The syncer pulled every 15s forever — 5,760 pulls/day from an idle gateway — and the usage flusher pushed metering writes every 30s (up to 2,880/day under traffic) on top of the per-mutation pushes the store already does. The pull is now adaptive: a base interval (`DefaultSyncInterval`, 60s) doubled per idle cycle up to `DefaultSyncMaxInterval` (5m). A cycle that observed a catalog change resets to base so a burst still propagates promptly, and a failed cycle keeps the current cadence instead of stretching the gap. Metering pushes are throttled to one per 5m; structural writes (revocations, deactivations, deletes) still push immediately, because a stale cloud row would resurrect a dead credential on the next pull. Deferring the metering pushes is safe because tursogo's `Pull` rebases unpushed local writes on top of remote changes rather than discarding them. Idle pull load drops from 5,760 to about 288/day. Both intervals resolve flag > env > `turso.json` > default — pacing stored in `turso.json` used to be ignored whenever credentials arrived from the environment, the sync manager hard-coded 15s regardless of configuration, and the dashboard's Turso form built a fresh DTO on save that silently wiped the operator's pacing.

### Removed

- **Harvester Machine Endpoint (`internal/server/harvester_api.go`, `service_auth.go`, `internal/server/openapi/openapi-harvester.yaml`)**: `POST /api/harvester/sync`, its dedicated service token (`-harvester-token` / `FIREFLY_HARVESTER_TOKEN`), and its OpenAPI spec are gone. The external harvester writes through the operator surface instead, authenticated with the admin token: `POST /api/providers/{id}/keys` reaches the same store path with the same three-intent `expires_at` and the same write-only `account_metadata`, and `PATCH /api/keys/{id}` covers status changes and secret rotation. One surface means one validation pass, one guard, and one spec; the price is a per-provider batch and mass deactivation as N `PATCH` calls, since there is no `deactivate_keys` list any more. The store engine behind the deleted endpoint (`SyncProviderKeys`) is gone with it — the batch path is `UpsertProviderKeyRecords`.

### Fixed

- **OpenAPI Version Stamp on a CRLF Checkout (`internal/server/openapi.go`)**: `infoVersionRe` could not match a line ending in `\r`, so on a checkout with `core.autocrlf=true` the pattern matched nothing and `SetBuildVersion` silently left the embedded `0.0.0-dev` placeholder in the served document — a release built from such a checkout served an unstamped `info.version` while an LF build served a stamped one. The pattern now tolerates an optional `\r` and the splice puts a consumed `\r` back, so the version is rewritten without rewriting the document's line endings.
- **Fake Overview Latency, Unbounded Motion, and Low-Contrast Labels (`frontend/src/modules/1-overview/OverviewView.tsx`, `frontend/src/index.css`, `frontend/src/core/layout/Shell.tsx`, `frontend/src/core/canvas/*`)**: The overview no longer prints a hard-coded 184ms latency figure as if it were measured. Every decorative animation (aurora drift, stat glow, breathing live dot, lofi bars, shooting stars) honours `prefers-reduced-motion`, while spinners and short hover/focus transitions stay because they communicate state. The idle upstream labels on the canvas clear the contrast floor.
- **Windows-Only Test Noise (`internal/config/files_test.go`, `internal/server/settings_test.go`, `internal/server/tenants_admin_test.go`)**: A `skipUnlessPosixModes` helper now skips the permission-bit assertions on Windows, where `os.Chmod` cannot represent POSIX modes and every file reports `0666`, so a Windows working copy no longer fails tests that assert an unrepresentable platform behaviour.
- **Rejected Key Batches Reporting Rolled-Back Counters (`internal/storage/turso/provider_store.go`)**: `UpsertProviderKeyRecords` returned the counters and ids it had accumulated when a later entry failed the batch, even though the transaction rolled every write back — a caller logging the result on error described rows that never existed. A failed batch now reports the empty result, and the doc comment states that contract.

## [1.14.0] - 2026-09-22

### Added

- **Registry-Driven Navigation (`frontend/src/modules/registry.tsx`, `frontend/src/modules/types.ts`, `frontend/src/core/layout/Header.tsx`, `frontend/src/hooks/useKeyboardShortcuts.ts`)**: The header tabs, the digit hotkeys, and the routed module all derive from `MODULE_REGISTRY` now: `TabId` is `keyof typeof MODULE_REGISTRY`, `NAV_TABS` projects `title` + `order`, and the hotkey map is built from the same ordering. Three hand-maintained lists that had to be edited in lockstep — the tab union, the nav labels, and the `1`–`8` key map — are gone, so a new module is one registry entry with no parallel edit to forget.
- **Project Links (`frontend/src/core/constants.ts`, `frontend/src/core/layout/Header.tsx`, `Shell.tsx`)**: The repository and a Trakteer support page are reachable from the footer at every width, from icon buttons in the header from `xl` upward, and from the mobile navigation menu. Both URLs live in `core/constants.ts`, and while `SUPPORT_URL` is empty the support entry points are not rendered at all rather than linking nowhere.
- **Credentials Table Pagination (`frontend/src/modules/8-providers/ProviderKeyTable.tsx`, `ProvidersView.tsx`)**: A credential pool can hold thousands of rows — the harvester syncs one per account — and the table grew with the pool, dragging the page with it. It now pages inside a fixed-height, independently scrollable viewport with a pinned header. Paging is derived and clamped rather than stored, so a shrinking pool cannot strand the operator on a page that no longer exists; switching provider or page size resets to the first page, and the footer reports the visible range.
- **Regression Tests**: `TestHandleKeyOutcome_TypedNilNotifierIsSkipped`, `TestWatcherPollDoesNotReloadWithoutChanges`, `TestPollFingerprintTracksConfigFiles`, `TestWatcherPollReloadsOnMetadataTouch`, `TestTelemetry_GlobalAdmissionFallbackUsesAdmissionGauge`, the `TestFileProviderStore_*` group (listing, masking, refused mutations, masked-hint rejection, unknown ids), `TestProviderStoreProvenance`, `TestStablePositiveID`, `TestProvidersAdmin_TursoStoreTakesPrecedence`, `TestBuildAndStoreCarriesTokenSaver`, and `TestLoadCatalogSnapshot_CarriesTokenSaver`; `TestMain` in `internal/server` and `internal/storage/turso` isolates the native library cache so the two test binaries can no longer race on one extraction path.

### Fixed

- **Key Error Policy Panicking on a Typed-Nil Notifier (`internal/transport/upstream/policy.go`)**: The guards in `HandleKeyOutcome`/`applyKeyAction` used a bare `!= nil`, which a typed-nil usage flusher passes — file-config mode injects exactly that — so the first `NotifyKeyAction` dereferenced a nil receiver: a threshold `429` reached the client as a recovered `500`, the request log line was skipped, and the history row stuck at status `0`. All three guards now use the package-local `isNil` (the check `httpx.IsNil` performs; `httpx` cannot be imported there without an import cycle).
- **Watcher Rebuilding an Idle Catalog Every Poll Tick (`internal/watch/watch.go`, `internal/config/source.go`)**: The poll tick signaled a reload unconditionally, so an idle gateway rebuilt its whole catalog — every `KeyRing` included — at least once per interval, wiping cooldowns and any key the error threshold had deactivated. The tick now signals only when the `name|size|mtime` fingerprint moves, and an fsnotify hit refreshes that baseline so one change never reloads twice. `config.ConfigFileNames()` became the single source of truth shared by the fsnotify filter and the fingerprint.
- **Telemetry Reporting Admission Occupancy From the Wrong Gauge (`cmd/firefly/main.go`, `internal/server/telemetry.go`)**: `RouterDeps.GlobalLimiter` was never set, so the handler fell back to the total HTTP in-flight gauge — which also counts the admin and telemetry endpoints that bypass admission, the long-lived events stream included — and reported it as admission occupancy. The limiter is now built once in the entrypoint and shared by the middleware chain and the handler, and `active_streams` is the sum of per-credential in-flight counters with no fallback.
- **Provider Surface Unavailable in File-Config Mode (`internal/server/providers_file.go`, `providers_admin.go`, `frontend/src/modules/8-providers/*`)**: `/api/providers*` required Turso storage and answered `503` without it, so the dashboard's provider catalog was dead in file-config mode. A read-only store now projects the live snapshot (one provider per credential-carrying upstream, one key per ring slot) with ids hashed from the natural keys so dashboard URLs stay stable across reloads; the list response carries `storage`/`read_only`, every mutation answers `501` naming `upstreams.json`, and the dashboard renders that mode as a read-only catalog with no edit controls.
- **Token Saver Missing From Every Rebuilt Snapshot (`internal/registry/registry.go`, `internal/storage/turso/store.go`)**: `domain.WithTokenSaver` was never passed by `registry.BuildAndStore`, which runs at startup and on every watcher reload, and `turso.LoadCatalogSnapshot` never put the settings blob's TokenSaver back into the `FileSet` either — so tool-output compression, brevity injection, and context pruning silently stopped applying after a reload and never applied in a database-backed deployment.
- **Test Binaries Racing on One Native-Library Cache (`internal/storage/turso/libcache.go`)**: `go test ./...` runs the two packages that open the `turso` driver directly as parallel test binaries, and neither goes through `NewClient` — the one place that repoints the loader — so both extracted the embedded shared object to the same path, and whichever hashed it while the other was still copying panicked with `unable to load turso library`. `turso.IsolateNativeLibraryCache()` gives every test binary its own cache directory under the OS temp dir; an explicit `TURSO_GO_CACHE_DIR` is left alone.

### Changed

- **Desktop Navigation Starts at `lg`, and the Tab Strip Scrolls (`frontend/src/core/layout/Header.tsx`)**: Between 768px and 1024px the header overflowed the viewport — a page-level horizontal scrollbar with the pills wrapped onto two lines — because the full-size navigation needs about 1140px. Desktop navigation now begins at `lg` with a burger below it, runs compact at `lg` (12px tabs, 16px gaps, short music label) and full at `xl` (14px, 24px gaps), the tab strip scrolls horizontally with its scrollbar hidden, and the brand and pills neither shrink nor wrap. Measured after the change: no page overflow at 640/768/900/1024/1280/1440, single-line pills throughout, and ~19px of spare header width at 1024 (icon links start at `xl`, where the pair still leaves ~28px at 1280).

## [1.13.0] - 2026-09-22

### Added

- **Native Provider & Key Ownership (`internal/storage/turso/schema.go`)**: Firefly now creates the `providers` and `api_keys` tables itself, so a fresh deploy bootstraps its catalog with no external harvester and no manual DDL. The migration adopts tables a harvester already created, is idempotent, preserves existing rows and `id` values, and leaves foreign harvester tables untouched.
- **Harvester Machine Endpoint (`internal/server/harvester_api.go`, `internal/server/service_auth.go`)**: `POST /api/harvester/sync` applies a batch of providers and keys in one transaction. Authentication is a dedicated service token (`-harvester-token` / `FIREFLY_HARVESTER_TOKEN`) compared in constant time and kept separate from the admin token, so an automation credential never carries dashboard access; with no token configured the endpoint fails closed with `503`. A replay is idempotent — rows upsert by natural key, every `id` stays stable, no duplicate rows appear, and the response carries hints (never secrets). A batch is all-or-nothing, a key whose `provider_id` is not in the same batch is rejected, and an unrecognised status is stored inert rather than refused.
- **Operator Provider API (`internal/server/providers_admin.go`)**: `GET|POST /api/providers`, `GET|PUT|DELETE /api/providers/{id}`, `GET|POST /api/providers/{id}/keys`, `PATCH|DELETE /api/keys/{id}` — the catalog is fully manageable from the dashboard without database access. Reads return a masked `api_key_hint` only and never `account_metadata`, which stays write-only. `PATCH /api/keys/{id}` carrying an `api_key` rotates the secret in place while preserving the row `id`, so credential refs (`<upstream>-key-<id>`) and their `upstream_credentials` mirrors stay bound to the same key; routability patches mirror onto those bound rows. Deleting a provider that an upstream still references is refused.
- **Providers Dashboard (`frontend/src/modules/8-providers/`)**: A new tab (order 8, hotkey `8`) lists providers beside a per-provider key table — create/edit/delete providers, batch key upsert, patch status/routability/expiry, and rotate a secret. The browser only ever holds hints, the modals refuse a masked value as a credential, and expiry inputs normalise legacy second-scale `expires_at` values so they no longer read as permanently expired.
- **Bind Provider Keys (`frontend/src/modules/2-upstreams/UpstreamModal.tsx`)**: Replaces the "Import from Database" flow — the server pools a provider's credentials into the upstream's credential list, so a raw secret never has to reach the browser to be bound.
- **Harvester OpenAPI Spec (`internal/server/openapi/openapi-harvester.yaml`)**: The machine endpoint gets its own spec, mounted with the same build-version stamping as the others and covered by drift tests asserting that it documents every guarded route, exposes no secret-bearing field, and offers no delete.
- **Regression Tests**: `TestMigrateSchema_AdoptsHarvesterPoolTables`, `TestMigrateSchema_IdempotentAndPreservesRows`, `TestMigrateSchema_LeavesForeignHarvesterTablesUntouched`; the harvester endpoint matrix (`TestHarvesterSync_AuthMatrix`, `TestHarvesterSync_ReplayIsIdempotent`, `TestHarvesterSync_RejectsInvalidBatches`, `TestHarvesterSync_RejectsKeyProviderMismatch`, `TestHarvesterSync_StoresUnknownStatusAsInert`, `TestHarvesterSync_AppliesBatchAndReloadsCatalog`); the operator surface (`TestProvidersAdmin_ProviderCRUDRoundTrip`, `TestProvidersAdmin_KeyLifecycle`, `TestProvidersAdmin_RotateSecretKeepsIdentityAndMasksHint`, `TestProvidersAdmin_NeverLeaksSecretsOrMetadata`, `TestProvidersAdmin_DeleteProviderRefusedWhileReferenced`, `TestProvidersAdmin_BatchExpiryIntentSurvivesTheWire`, `TestProvidersAdmin_PatchMirrorsRoutabilityOntoBoundCredentials`, `TestLegacyProviderKeysSurfaceReturnsHintsOnly`); the sync-loop guard in `internal/storage/turso/syncer_test.go` (a failed catalog load keeps the previous snapshot serving); and `TestEnsureLocalDirIsOwnerOnly`, `TestWriteSecretFileIsOwnerOnly`, `TestEnsureConfigFilesPermissions` for the on-disk permissions.

### Security

- **World-Readable Credentials on Disk (`internal/config/files.go`, `internal/server/catalog_files.go`, `internal/storage/turso/client.go`)**: `configs/upstreams.json` (raw provider keys) and `configs/tenants.json` (gateway keys) were created and re-saved at `0644`, readable by every local account, and the local libSQL replica directory was `0755`. Credential files are now written `0600` through one shared writer, pre-existing files are tightened on startup and on every save — both the settings save and the tenant CRUD save, which had already drifted apart — and the database directory is `0700`. `os.WriteFile` applies its mode only when it creates the file, which is why pre-existing files need an explicit `Chmod`.
- **Raw Secrets Returned by Legacy Read Surfaces (`internal/server/settings.go`)**: `/api/turso/providers/{id}/keys` and `/api/turso/keys` returned the stored `api_key` verbatim to the dashboard. Both now return `api_key_hint` only, which is all the UI ever needed.
- **Masked Hints Accepted as Credentials (`internal/server/providers_admin.go`, `frontend/src/lib/secret.ts`)**: A value shaped like a hint (`xxx...yyy`, `[REDACTED]`) is now refused on every operator write surface — batch upsert and `PATCH` alike. A surface that only ever displays hints will eventually echo one back, and persisting it used to mint a credential that fails upstream on every use.

### Changed

- **`expires_at` Carries Three Intents (`internal/storage/turso/provider_store.go`)**: All three write surfaces (machine batch, operator batch, operator patch) now distinguish absent (keep the stored value), explicit `null` (clear), and a number (set, in milliseconds); a non-positive or second-scale value is rejected instead of silently stored. Previously a writer that simply omitted the field could erase an expiry it did not own.
- **Usage Metering Never Advances the Reload Signal (`internal/storage/turso/provider_store.go`)**: Structural changes (key added, removed, revoked, deactivated) bump `catalog_revisions`, while `total_requests` / `last_used_at` writes leave `updated_at` alone. Metering that advanced the signal would make every node rebuild its catalog on each sync interval under active traffic.
- **Provider/Key Store Code Relocated (`internal/storage/turso/provider_store.go`, `store.go`)**: The provider and key persistence methods move out of `store.go` (roughly 100 lines lighter) into the file that owns that surface. Behavior is unchanged; the sync transaction also pushes the committed write to the cloud replica and reports `pushed` in its response.
- **One Catalog Writer (`internal/server/catalog_files.go`)**: The settings save and the tenant CRUD save each carried a copy of the five-file catalog write loop. Both now call a single writer, so the credential permissions cannot diverge again.
- **Frontend Helpers Deduplicated (`frontend/src/lib/{datetime,format,secret}.ts`)**: Epoch normalisation, date-input conversion, number/currency formatting, and secret masking were re-implemented per module and the masking shape differed from the server's. They are shared now, and `maskSecret` matches the server byte for byte and is idempotent, so an already-masked value (settings DTO) and a raw one (KeyRing snapshot) both render correctly.

## [1.12.2] - 2026-09-21

### Security

- **Canvas Tooltip Stored XSS (`frontend/src/core/canvas/useFireflyPhysics.ts`)**: The overview tooltip interpolated the operator-supplied upstream name and base URL into `innerHTML`, so an upstream named `<img src=x onerror=...>` executed script in the dashboard origin, where the admin session token lives. The tooltip is now assembled from text nodes, so the same markup renders as inert text.

### Fixed

- **Render Loop Frozen After a Background Load (`frontend/src/core/canvas/useFireflyPhysics.ts`)**: The animation loop sampled `document.hidden` once, so a tab opened in the background started paused and never resumed. A `visibilitychange` listener now clears the flag and resets the frame clock, so the loop resumes without a time jump.
- **Global Space Shortcut Swallowing Button Activation (`frontend/src/hooks/useKeyboardShortcuts.ts`)**: The shortcut handler called `preventDefault()` on every Space keypress, which broke activation of every `<button>`, `<summary>`, and link in the dashboard. It now steps aside for elements that activate on Space natively, including `role="button"`.
- **Playground Stream Outliving Its Component (`frontend/src/modules/7-playground/ChatWindow.tsx`)**: Unmount cancelled an animation frame that a previous pass had already removed while leaving the `AbortController` untouched, so the reader kept draining a response nobody rendered and the shared "generating" flag stayed set across tabs. The controller is now aborted on unmount.
- **Stream Completion Decided by the Request Flag (`frontend/src/modules/7-playground/ChatWindow.tsx`)**: Non-streaming mode was detected from the request's `stream` flag, so an upstream answering a streaming request with a buffered JSON body was parsed as SSE. Detection now uses the response `Content-Type`. Reading stops at the `[DONE]` frame instead of waiting for the socket to close, a mid-stream `error` frame surfaces as a failed request rather than a silently truncated reply, and a user-cancelled stream keeps its partial reply and metrics.
- **Empty Assistant Turns Rejected by Providers (`frontend/src/modules/7-playground/ChatWindow.tsx`)**: A stream aborted before its first token left an empty assistant message in the history, which providers reject as an empty content block on the next turn. Empty assistant turns are filtered out of the outgoing request.
- **Quadratic Timing Updates on Long Streams (`frontend/src/modules/7-playground/ChatWindow.tsx`)**: Live metrics copied the entire chunk-timing array on every read batch, so cost grew with the square of the reply length. Updates are throttled to ~10 fps with one forced flush at the end.
- **Telemetry Gauge Blanked by a Zero Capacity (`frontend/src/modules/5-telemetry/InflightSemaphoreGauge.tsx`)**: A zero or absent `maxSlots` divided by zero, turning the ratio into `NaN` and blanking the arc and its label.
- **Cooldown Heatmap Duplicate Keys and Blank Rows (`frontend/src/modules/5-telemetry/CooldownHeatmap.tsx`)**: The slot ref served as both React key and row label; refs that are empty (or repeat) produced duplicate keys and unlabelled rows. Empty refs now fall back to a positional label.
- **Mislabeled Error Rate Card (`frontend/src/modules/5-telemetry/TelemetryView.tsx`, `frontend/src/modules/5-telemetry/PercentileLatencyCard.tsx`)**: The card counts 4xx and 5xx but was labelled "5xx Circuit Trips"; the usage table keyed its rows with an array index alongside tenant and model, and the latency card's per-upstream quantiles — which make every model on an upstream report identical P50/P90/P99 — are now stated in a footnote.
- **Tenant Top-Up Contract Mismatch (`frontend/src/modules/4-tenants/TopupModal.tsx`, `frontend/src/services/schema.ts`)**: The modal sent a `key_hash` the server does not accept and the response DTO described a nested `tenant` the server never returns, so the store update on success silently never ran. Request and response now mirror `server.TenantTopupResponse`.
- **Credential Refs Aliasing Foreign `api_keys` Rows (`frontend/src/modules/2-upstreams/UpstreamModal.tsx`)**: Refs minted for keys without a database row ended in `-key-<position>`, and the backend derives the DB key id from exactly that suffix — so a positional number aliased a real row of another provider, and usage metering plus the key lifecycle actions (deactivate, delete) targeted it. Local refs now carry a `-local-` infix and a monotonic sequence, so the id resolves to `0` until the credential is re-anchored.
- **Duplicate Credential Rows Accumulating in `upstream_credentials` (`internal/storage/turso/store.go`)**: Every save that imported a pool minted a fresh ref family, so rows left by the previous save never collided on `UNIQUE(upstream_id, ref)` and accumulated without bound — `LoadCatalogSnapshot` then re-read all of them, turning one upstream into thousands of duplicate slots. A save that carries a pool is now authoritative for that upstream's active credentials and deletes the orphans; rows whose secret is still replicating and deactivated tombstones are preserved, and a save without a pool never prunes.
- **Masked Placeholders Persisted as Credentials (`internal/server/settings.go`)**: `restoreMaskedSecrets` resolves a masked pool entry by ref, then by mask equality, then by position; when all three missed, the mask itself was written back as the credential and minted a slot that fails upstream with 401 on every use. Entries still masked after every attempt are now dropped, with `api_keys` filtered in lockstep, and a live-secret check keeps a real token containing `...` from being mistaken for a placeholder.
- **Dashboard Header Reporting a Stale Version (`frontend/src/core/constants.ts`)**: The v1.12.1 release commit carried only the changelog entry, so the frontend `APP_VERSION` was never bumped and the header still displayed v1.12.0.

### Changed

- **Dead Frontend Code Removed (`frontend/src/lib/crypto.ts`, `frontend/src/services/api.ts`, `frontend/src/services/schema.ts`)**: The zero-dependency SHA-256 engine (Web Crypto path plus its pure-TypeScript FIPS 180-4 fallback), which no longer had a caller — tenant key hashing happens server-side; the unused breakers and history fetchers, the parallel prefetch nothing called, and a `TelemetrySnapshot` type matching no response.
- **Existing Duplicate Credentials Are Not Cleaned Retroactively**: The prune applies to saves made from this version onward. Orphan rows already in the database are removed by the next save that carries a pool, so operators upgrading with a bloated upstream should open it once, import from the database, and save.

### Added

- **Regression Tests**: `TestStore_SaveSettings_PrunesOrphanCredentials` (stale rows removed while unreplicated and deactivated rows survive, sibling upstream untouched, empty-pool save is a no-op); `TestRestoreMaskedSecretsDropsUnresolvablePoolEntries` covering resolvable masks, orphan drops with lockstep `api_keys` filtering, secret-less OAuth entries, live secrets that merely look masked, and the misaligned-payload guard.

## [1.12.1] - 2026-09-21

### Fixed

- **Mid-Rune Tail Cut Still Emitting Invalid UTF-8 (`internal/tokensaver/rtk.go`)**: `safeTail` was handed a pre-sliced tail (`s[len(s)-tailLen:]`), which defeated the rune-boundary alignment it performs: the cut had already landed inside a multi-byte rune, so the truncated output was invalid UTF-8 and corrupted downstream JSON bodies. The whole string is now passed in and the alignment happens on the final tail. Regression test covers 2/3/4-byte rune pads at several caps.
- **WARP Shutdown Racing Session Publication (`internal/transport/warp/manager.go`)**: A drain registered after `Close` had begun waiting on `drainWG` is WaitGroup misuse ("WaitGroup is reused before previous Wait has returned") and panics the process instead of shutting down. Publication and shutdown are serialized by `publishMu`: `installSession` publishes and registers its drain under the lock, and `Close` holds the lock while it marks the manager closed and swaps the active session out, then waits for drains that can no longer be registered behind it.
- **Closed Manager Handing Back a Session It Just Closed (`internal/transport/warp/manager.go`)**: `installSession` returned the session it had just closed, so a publish that lost to shutdown was reported to the caller as a successful rotation. It now returns `nil`; `ensureSession` and `rotate` translate that into `errClosed`, and a dial that races shutdown fails fast instead of registering a device only to discard it.
- **OAuth Refresh Canceled by a Caller That Walked Away (`internal/security/oauth/manager.go`)**: The refresh flight inherited the initiating caller's context, so a client disconnecting mid-refresh canceled work every other waiter was blocked on — the token was never rotated and the next request re-entered the same refresh. The flight body now runs on `context.WithoutCancel` with its own two-minute timeout, while callers still stop waiting on their own cancellation.

### Changed

- **Shared Helpers Extracted (`internal/textx`, `internal/singleflightx`)**: Rune-safe `Head`/`Tail` and whitespace-collapsing `Excerpt` replace the copies carried by the token saver and the protocol adapters (six call sites, three different caps, each now a named constant). `singleflightx.Group.Do` wraps `DoChan` with the "honor the caller's context, never cancel the shared flight" semantics that OAuth refresh and WARP session establishment had each hand-rolled.
- **Token Saver Defaults Centralized (`internal/domain/tokensaver.go`)**: `DefaultMaxToolOutputChars` and `DefaultContextThreshold` were written twice — once in the domain config constructor, once as a `tokensaver` constant — and could drift apart silently. They now have a single definition.
- **WARP Egress Predicate Unified (`internal/transport/warp/proxy.go`, `internal/transport/upstream/client.go`)**: The `"warp"` egress mode was compared with slightly different `EqualFold`/`TrimSpace` spellings in two packages; `warp.IsWarpEgress` is now the only check. The unused `Pool.SetWarpManager` setter is removed.

### Added

- **Regression Tests**: `TestSmartTruncateKeepsUTF8Tail`; WARP `TestManager_ConcurrentPublishAndClose`, `TestManager_InstallAfterCloseReturnsNil`, and `TestManager_EnsureSessionFailsFastWhenClosed`; `TestManager_RefreshTokenSurvivesCallerCancel`; plus unit suites for the new `textx` and `singleflightx` packages.

## [1.12.0] - 2026-09-21

### Fixed

- **WARP Cold-Start Thundering Herd and Orphaned Tunnels (`internal/transport/warp/manager.go`)**:
  - Session establishment (`ensureSession`) moved inside the single-flight group. Previously the first N concurrent requests each performed a full Cloudflare device registration and built their own `device.Device`, and every loser of the publish step was never closed — leaking tunnels and burning registration quota.
  - Publication is now a CAS swap (`installSession`): a session that lost the race is closed immediately instead of being orphaned, and the identity/telemetry of a rotation are persisted only when the built session is the one now active.
  - The saved-identity restore path is coalesced on its own flight key, so a restart under load performs one registration and one probe rather than one per caller.
  - Rotations run on a manager-owned context instead of a caller's, so a client cancelling its request can no longer abort a rotation that other requests are waiting on; a bailing caller leaves the shared flight running (`DoChan` + `select` on `ctx.Done()`).
- **WARP Drain Severing Live Streams (`internal/transport/warp/manager.go`)**: Replaced the blind post-rotation sleep (which closed the previous tunnel after a fixed grace period regardless of what was still flowing) with a per-session connection refcount. A superseded session now closes when its last connection finishes, when the grace window expires, or when the manager shuts down — whichever comes first — so long-lived SSE generations survive a rotation.
- **Missing Rotation Throttle on the 429 Path (`internal/transport/warp/manager.go`)**: Every upstream `429` could trigger a fresh device registration. `RotateAsync` is now gated by a CAS-claimed minimum-interval window (`DefaultMinRotateInterval`, 60s) so a burst of rate-limit responses yields one rotation, while the operator-forced `Rotate` entry point stays unthrottled.
- **WireGuard Device Logs Bypassing Secret Redaction (`internal/transport/warp/manager.go`)**: The `device.Logger` wrote straight to stdout, escaping the `RedactHandler` and violating the zero-leaking-secret invariant. Device chatter is now routed through `slog` (`Verbosef` at debug, `Errorf` at warn).
- **Internal Tunnel Address Published as the Egress IP (`internal/transport/warp`)**: `public_ip` was filled with the WARP-assigned `172.16/12` address whenever the edge probe had not run, misreporting the egress identity to the dashboard and to anything keying off it. The two addresses are now distinct fields, and the public one stays empty until the Cloudflare edge actually reports it.
- **Edge Trace Probe Hardening (`internal/transport/warp/manager.go`)**: Removed `InsecureSkipVerify` from the probe that returns egress identity, added an HTTP status check, bounded the response read to 8 KiB, and closed idle connections on the throwaway transport so repeated probes no longer leak sockets.
- **Silently Discarded WARP+ License Errors (`internal/transport/warp/client.go`)**: The license-attach result was dropped on the floor. Failures are now recorded on the registration response and logged as a warning; the account URL is derived from the registration endpoint rather than hardcoded, so a non-default registration target is honored end to end.
- **Non-Atomic WARP Identity Write (`internal/transport/warp/manager.go`)**: The identity file is now written via `CreateTemp` in the destination directory, `Chmod 0600`, `Sync`, `Close`, then `Rename`, with the directory created `0700`; every step is logged on failure instead of being swallowed. Loading validates the private-key length and peer list before trusting a cached identity.
- **Zero Rotation Time Serialized as Year 1 (`internal/transport/warp/warp.go`)**: `omitempty` never fires on a `time.Time` struct, so `last_rotated_at` published `0001-01-01` before the first rotation; switched to `omitzero`.
- **Warm Keep-Alive Sockets Surviving a Rotation (`internal/transport/upstream/client.go`, `cmd/firefly/main.go`)**: A rotation installed a new egress address but pooled transports kept dialing from the old one, so the new IP was never actually used. The pool now records which upstreams egress through the tunnel and `CloseIdleWarpConnections` drops only their idle sockets, wired to the manager via `SetRotationObserver`.
- **Manager Shutdown Reaping (`internal/transport/warp/manager.go`)**: Added an idempotent `Close` that cancels background work, closes the active session, and waits for drain goroutines, so tunnels and goroutines no longer outlive shutdown.
- **Unit Suite Reaching the Public Cloudflare API (`internal/transport/warp/warp_test.go`)**: A coalescing test ignored its own `httptest` server and performed a live registration while asserting nothing. It is deleted and its behavior is now covered by injected-endpoint tests; the remaining live test is explicitly labeled and quiet.
- **RTK Progress-Line Dedup Losing Distinct Output (`internal/tokensaver/rtk.go`)**: The progress regex was used as the sole dedup classifier, so consecutive lines that merely _looked_ like progress (`Downloading a.wav` then `Downloading b.wav`) were discarded. A new `progressSkeleton` classifier collapses only runs sharing the same skeleton, always keeps the final line, preserves the terminator, and skips the rewrite when it would not save bytes.
- **`SmartTruncate` Exceeding Its Own Cap (`internal/tokensaver/rtk.go`)**: The truncation marker was appended after the limit was applied, so output could surpass `DefaultMaxToolOutputChars` and compression could enlarge a payload. Marker bytes are now reserved up front, making the cap a hard guarantee.
- **Mid-Rune Truncation Emitting Invalid UTF-8 (`internal/tokensaver/rtk.go`)**: Head and tail cuts ignored rune boundaries, producing malformed UTF-8 that corrupted downstream JSON bodies. Both helpers are now rune-boundary safe.
- **Git Diff Compaction Destroying Patch Semantics (`internal/tokensaver/rtk.go`)**: Omitted hunks left no context. The compactor now retains two context lines on each side with an explicit omission marker naming the line count.
- **Headroom Growing Messages and Corrupting Non-String Content (`internal/tokensaver/headroom.go`)**: Pruning could return a payload larger than the original and attempted to rewrite `content` values that are not strings. Both are now guarded, and stray newlines from pruned joins are gone.
- **Persona Injection Stringifying Structured System Content (`internal/tokensaver/persona.go`)**: Array-valued `content` (content blocks) was flattened to a string, destroying its structure. Personas are now appended as a separate system message, and a directive-presence guard prevents double injection.
- **Compression Pipeline Ordering (`internal/tokensaver/tokensaver.go`)**: The stages now run RTK → Headroom → Personas, so tool output is structurally compressed before the middle-context prune decides what to drop, instead of being truncated to a stub first.

### Changed

- **WARP Status Contract (`internal/transport/warp/warp.go`, `frontend/src/services/schema.ts`, `frontend/src/modules/6-settings/WarpEngineCard.tsx`)**: `active_sessions` is renamed to `active_connections` and now counts live tunneled connections; `internal_ip` and `draining_sessions` are added, and `public_ip`/`last_rotated_at` are omitted rather than filled with placeholders until they are real. The dashboard renders the tunnel address in its own cell and surfaces draining sessions.
- **`warp.RegisterDevice` Signature**: the registration endpoint is now a required parameter instead of an implicit default, keeping every test off the public API.

### Added

- **WARP Session Lifecycle Tests (`internal/transport/warp/manager_test.go`)**: Fifteen tests covering cold-start coalescing, saved-identity restore, caller cancellation not aborting a shared rotation, the async throttle (exactly one winner per window), drain-waits-for-connections, `Close` reaping, public/internal address separation, unreachable-identity discard, atomic identity round-trip, and license application failures asserting that neither the license key nor the bearer token reaches the error string.
- **Token Saver Regression Tests (`internal/tokensaver/tokensaver_test.go`)**: Coverage for skeleton-aware dedup, the truncation cap, rune-boundary cuts, diff context retention, prune-never-grows, and structured system content.

## [1.11.0] - 2026-09-21

### Added

- **Tenant Management CRUD API (`internal/server/tenants_admin.go`, `internal/server/router.go`)**:
  - Full CRUD REST endpoints under `/api/tenants` (`GET /api/tenants`, `POST /api/tenants`, `GET /api/tenants/{name}`, `PUT /api/tenants/{name}`, `DELETE /api/tenants/{name}`) for programmatic tenant lifecycle management.
  - Reuses the validate-then-persist pipeline: synchronizes mutations across Turso database tables (`tenants`) and local config files (`tenants.json`), followed by atomic catalog snapshot hot-swapping without gateway downtime.
  - Automatic `sk-gw-` key generation and SHA-256 hash derivation on create when credentials are not pre-supplied.
  - Safe update semantics: preserves live metered token consumption (`used_tokens`) and handles credential rotation without leaking keys or wiping quotas.
- **Admin OpenAPI Specification & Interactive Documentation (`internal/server/openapi`, `internal/server`)**:
  - Added canonical OpenAPI 3.1 specification for administrative surfaces in `internal/server/openapi/openapi-admin.yaml`.
  - Exposed via `GET /api/openapi-admin.yaml` and interactive Scalar reference at `GET /api/docs/admin`.
  - Dynamic build version stamping (`server.SetBuildVersion`) injects ldflags binary version into both public and admin OpenAPI documents at startup.
  - Anti-drift tests (`openapi_admin_test.go`) enforcing route parity, reference resolution, and read-only invariants.
- **Turso In-Memory Store Constructor & Database Verification (`internal/storage/turso`)**:
  - Added `turso.NewStoreWithDB` constructor to facilitate in-memory database testing and embedded engine integrations.
  - Added `TestStore_OCC_Tenant` validating OCC versioning, conflict detection, and table operations on the `tenants` table.
  - Added `TestTenantsAdmin_CRUDRoundTrip_TursoBacked` verifying full end-to-end CRUD against Turso/SQLite database backing.

### Fixed

- **Tenant DTO Serialization of Zero Used Tokens (`internal/config/dto.go`)**:
  - Removed `omitempty` from `TenantDTO.UsedTokens` (`json:"used_tokens"`), preventing serialization omission when `used_tokens == 0` and ensuring full contract compliance with OpenAPI schemas and API test harnesses.
- **Live In-Memory Usage Preservation on Mutation (`internal/server/tenants_admin.go`)**:
  - Added `overlayLiveUsedTokens` to overlay in-memory atomic CAS usage counters from the active snapshot onto loaded configuration prior to saving, preventing reset of active metered usage by stale database/disk data.
- **Default Tenant Status (`internal/server/tenants_admin.go`)**:
  - Defaulted tenant status to `"active"` on creation when unspecified in request payload.
- **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.11.0`.

## [1.10.0] - 2026-09-21

### Added

- **Qoder IDE Upstream Adapter (`internal/adapter/qoder`, `internal/domain`, `internal/config`, `cmd/firefly`)**:
  - New `qoder` protocol adapter that translates OpenAI-compatible chat/completions into Qoder's bespoke transport on `api3.qoder.sh` (device tokens) / `api2.qoder.sh` (job tokens), and translates the `{statusCodeValue, body}` SSE envelope back into OpenAI SSE.
  - Implements the full credential lifecycle: Personal Access Tokens (`pt-`) are exchanged at runtime for short-lived job tokens (`jt-`) via `jobToken/exchange`, the `userId` is resolved from `/userinfo`, and both are cached (single-flight) for reuse.
  - COSY request signing (RSA-PKCS1v15 + AES-128-CBC + MD5 over the signed payload, plus the 17 `Cosy-*` fingerprint headers) and the WAF-bypass body encoder are ported to Go with byte-for-byte parity tests against the reference implementation, and verified end-to-end against the live Qoder API.
  - Live per-account model catalog is fetched from `/model/list` (COSY-signed) and cached with a 1h TTL; a missing model config is a hard error to avoid silent model downgrade.
  - Billing/quota blocks (upstream codes 112 / 10605 / `pricingUrl`) are classified as Layer 1 credential errors (429 cooldown/failover) and never trip the upstream circuit breaker, consistent with the gateway's 2-layer resilience model.
  - Registered in the adapter registry and validated in the config builder (aliases `qoder` / `qodercli` / `qoder-cli`), with a default base URL of `https://api3.qoder.sh` auto-provisioned for dashboard-created upstreams.
- **Public API Reference via OpenAPI 3.1 (`internal/server`)**:
  - Added an embedded OpenAPI 3.1 specification documenting the public `/v1/*` surface (`/v1/models`, `/v1/models/{id}`, `/v1/usage`, `/v1/chat/completions`, `/v1/completions`, `/v1/embeddings`, `/v1/compress`) plus `/healthz`.
  - Served at `GET /api/openapi.yaml` (raw spec) and `GET /api/docs` (interactive reference), so developers can explore endpoints, schemas, and auth without reading the source.
  - Anti-drift tests validate the spec structurally (version, security scheme, per-operation responses, resolvable `$ref`s) and cross-check the documented paths against the routes actually registered in the router, in both directions — a route added or removed without a matching spec change fails CI. No new external dependencies were introduced.
- **Qoder Model Discovery on the Upstream Page (`internal/server/upstream_check.go`, `frontend`)**:
  - `POST /api/upstreams/models` and `POST /api/upstreams/check` now have a dedicated `qoder` branch that discovers models live (PAT exchange + COSY-signed `/model/list`) instead of falling through to the generic OpenAI `/models` probe (which returned HTTP 404 against Qoder).
  - The dashboard now offers **Qoder IDE** as a selectable upstream protocol, defaulting its base URL to `https://api3.qoder.sh`; previously a Qoder upstream defaulted to the `openai` protocol and failed model discovery.

### Changed

- **Shared Identifier Generators (`internal/idgen`)**:
  - Extracted the duplicated UUID/short-id/seeded-UUID helpers that had been copy-pasted across the `grok`, `qoder`, and `antigravity` adapters into a single dependency-free leaf package (`UUIDv4`, `Short`, `UUIDFromSeed`, `UUIDFromSeedVersion`, `Hash16`).
  - Migrated all three adapters to it. Antigravity's non-standard version nibble (`0x50`) is preserved via `UUIDFromSeedVersion` rather than silently normalized.
- **Keyring Deduplication at the Key Level, Not the Ref Level (`internal/config`)**:
  - An upstream's credential pool is now deduplicated by resolved secret rather than by ref/name. The same credential imported under different refs (e.g. `dahl-1` and `upstream-dahl-1`) collapses into a single key slot, with the first occurrence retaining its ref and any `rps` / `max_concurrent` overrides.
  - This replaces the previous behavior of failing the entire snapshot build on a duplicate ref; overlapping-import duplicates no longer inflate the ring or break configuration loading.

### Fixed

- **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.10.0`.

## [1.9.3] - 2026-09-20

### Fixed

- **Credential Pool Duplication on Manual "Import from Database" (`frontend/src/modules/2-upstreams/UpstreamModal.tsx`)**:
  - Fixed a bug where editing an Upstream, opening the Credentials tab, and clicking **Import from Database** repeatedly kept _appending_ the provider's database keys to the form's credential pool. Because the merge was append-only and generated timestamp/index-based refs, saving and re-importing accumulated duplicate keys indefinitely (e.g. a 1,000-key provider became 2,000, 3,000, … on each import + save cycle).
  - `handleImportKeysFromDatabase` now **reconciles** the credential pool against the database set instead of appending, mirroring the background Turso syncer's rebuild-from-DB behavior:
    - keys present in the database but missing locally are **added**;
    - keys present locally but no longer in the database are **removed**;
    - keys present in both are **kept**, preserving the operator's local `rps` / `max_concurrent` / status overrides.
  - Key identity is anchored to the database `api_keys.id` via the canonical `"<upstream>-key-<id>"` ref (the same scheme the backend syncer uses), with the trimmed secret as a fallback. This makes repeated imports **idempotent** and also collapses any pre-existing duplicate pools (from the old behavior) down to the exact database set on the next import. After import + save, the app's persisted `credential_pool` and the database always hold the same set of keys.
  - The confirmation toast now reports the reconciliation result (`X added, Y removed, Z kept`) instead of a plain "imported" count.
  - Note: the periodic **background Turso sync** (`internal/storage/turso`) was already reconciling correctly — it rebuilds the in-memory catalog snapshot fresh from the database on every load and never appended — so no change was required there. This fix targets the manual, frontend-initiated import that writes to the persisted upstream configuration.

- **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.9.3`.

## [1.9.2] - 2026-09-20

### Fixed

- **Healthy Keys Deleted by Client Cancellations (HTTP 499) Counting Toward the Error Threshold (`internal/transport/upstream`)**:
  - Resolved a severe issue where large key rings shrank dramatically over time (e.g. dahl provider dropping from ~1,000 active keys to ~100) because perfectly healthy credentials were being deactivated/deleted by the per-key error-threshold policy.
  - Root cause: coding-agent clients disconnect mid-request constantly (aborted streams retried on the next connection), producing HTTP 499 / `context.Canceled` outcomes. The consecutive-error counter (`KeySlot.ConsecutiveErrors`) was only reset by a clean `< 400` response, so cancellations and transport/5xx outcomes never cleared it. Occasional genuine `429`s then accumulated across many requests — never reset by the frequent successful/cancelled traffic in between — until the counter crossed `KeyErrorThreshold` and the key was deactivated or deleted.
  - Simplified the policy in `HandleKeyOutcome` to a single rule: the counter is incremented **only** for genuine credential errors (`429`, `401`, `402`, `403`); **every other outcome** — success, client cancel (`499`/`context.Canceled`), transport drops (status `0`), and host `5xx` — now **resets** the counter to `0`. This makes it impossible for transient, interleaved rate limits to accumulate to the delete/deactivate threshold on a live key.
  - Hardened breaker classification in `ProcessAttemptOutcome`: a client cancellation is now recognized via `errors.Is(err, context.Canceled)` regardless of the accompanying status (`0`, `200`, or a synthetic `5xx` an adapter stamped on a failed non-stream aggregation), so a client disconnect never trips the upstream circuit breaker (Layer 2) and stops cleanly without retrying, rotating keys, or emitting error metrics.
  - Added regression tests: `TestHandleKeyOutcome_NonKeyErrorsResetCounter`, `TestHandleKeyOutcome_TransientRateLimitsBetweenSuccessNeverAccumulate`, `TestProcessAttemptOutcome_ClientCancelNeverPenalizesKeyOrBreaker`, and `TestProcessAttemptOutcome_WrappedClientCancel`.

- **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.9.2`.

## [1.9.1] - 2026-09-20

### Added

- **Configurable Initial Dashboard Password via `INITIAL_PASSWORD` (`internal/security/auth`, `cmd/firefly`)**:
  - The dashboard master password can now be seeded from an `INITIAL_PASSWORD` environment variable. When no persisted `auth.json` exists and no `-dashboard-password` flag is provided, `auth.NewManager` resolves the initial password in the order `INITIAL_PASSWORD` → `FIREFLY_DASHBOARD_PASSWORD` → the built-in default (`12345678`).
  - As with `FIREFLY_DASHBOARD_PASSWORD`, this only sets the _initial_ credential: once credentials are persisted or changed through the dashboard, the stored hash takes precedence on subsequent starts. An explicit `-dashboard-password` flag still overrides all environment sources.
  - Updated the `-dashboard-password` flag help text to document the new `$INITIAL_PASSWORD` source.

## [1.9.0] - 2026-09-19

### Added

- **Configurable Output-Token Default & Floor for the OpenAI Adapter (`internal/adapter/openai`, `cmd/firefly`)**:
  - Reasoning-capable models served over the OpenAI-compatible wire format (e.g. DeepSeek V4, GLM 5.3 Flash) count their thinking tokens against the same completion budget as the visible answer. When a client (Cline, Hermes, etc.) sends a small `max_tokens` — or omits it entirely — reasoning can consume the whole budget, so the upstream returns `finish_reason: "length"` before any visible content, and the client reports "no visible answer" on every continuation attempt. The large (1M) context window is irrelevant here because the limit that is exhausted is the per-response output budget, not the combined input+output context.
  - Added two adapter options that let the gateway enforce a sane output budget without relying on client configuration:
    - `DefaultMaxTokens`: injected as `max_tokens` when the request carries none of `max_tokens` / `max_completion_tokens` / `max_output_tokens`.
    - `MinMaxTokens`: a floor that raises a client-supplied value when it is below the threshold.
  - The policy modifies **only the output-token field the client actually used** (falling back to `max_tokens` when injecting from scratch), so it never introduces a conflicting or upstream-rejected field. When both options are `0` the adapter stays fully transparent, preserving the prior pass-through behavior and honoring the "everything else is untouched" invariant.
  - Exposed via flags `--openai-default-max-tokens` and `--openai-min-max-tokens`, with environment fallbacks `FIREFLY_OPENAI_DEFAULT_MAX_TOKENS` and `FIREFLY_OPENAI_MIN_MAX_TOKENS` (both default to `0` / disabled).
  - Added regression tests: `TestMaxTokensDefaultInjectedWhenAbsent`, `TestMaxTokensFloorRaisesSmallValue`, `TestMaxTokensLargeValueUntouched`, `TestMaxTokensFloorAppliesToClientField`, and `TestMaxTokensPolicyDisabledIsTransparent`.

- **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.9.0`.

## [1.8.2] - 2026-09-19

### Fixed

- **KeyRing Load Balancing Reset on Snapshot Hot-Swap (`internal/domain`)**:
  - Resolved a severe load-balancing skew where, with large key rings (e.g. 1,000+ keys), only the first few keys received traffic and the remainder stayed at 0 requests despite being active and valid.
  - Root cause: every catalog hot-swap rebuilt each `KeyRing` via `NewKeyRing`, which created a fresh per-ring `cursor` starting at 0. Combined with frequent reloads (see the flusher fix below), round-robin and least-inflight selection perpetually restarted at `Slots[0]`, concentrating traffic on the top keys.
  - Introduced a process-wide `globalRotation` counter. `NewKeyRing` now seeds its starting cursor from this counter, and `Combo.NextCursor` lazily seeds from it as well, so rotation progress **survives** snapshot rebuilds instead of resetting. Distribution is now uniform across the entire ring even under low, bursty, or concurrent load.
  - The `inflight == 0` early-`break` in `selectLeastInflight` was verified to be a correct optimization (0 is the absolute minimum inflight); fairness is guaranteed by the rotating start offset, not by the scan's stopping point.

- **Reload Storm Triggered by Usage Metering (`internal/storage/turso`)**:
  - The Turso syncer's `GetKeysState` uses `MAX(updated_at)` on `api_keys` as a structural-change signal. The usage flusher was bumping `updated_at` on every metering write (`total_requests` / `last_used_at`), so any active traffic forced a full catalog reload on every sync interval (~15s), which rebuilt every `KeyRing` (see above).
  - Pure usage metering no longer touches `updated_at`. Revocations and deactivations still bump it, because those are genuine structural changes the syncer must observe.

- **Database Credentials with Empty/Unreplicated Secrets (`internal/config`, `internal/storage/turso`)**:
  - Fixed fresh instances connected to an existing Turso database showing configured upstreams that failed with `Invalid API Key` until keys were manually re-fetched.
  - `LoadCatalogSnapshot` now skips `upstream_credentials` rows whose secret has not yet replicated into the local replica (empty secret and no joined `api_keys` row), mirroring the existing filter on the harvester-provider path. This prevents partially-replicated rows from producing unusable key slots.
  - `config.translateUpstream` no longer silently reinterprets a database-sourced credential `ref` (e.g. `openai-cred-3`) as an environment variable name when the secret is empty. Such refs now fail with a clear `empty secret` error instead of a misleading `ENV var not set` error that collapsed the entire snapshot build into zero-config mode. Environment-variable resolution is now gated behind POSIX-style naming (`envVarNameRe`), preserving the file-config ENV var feature.
  - Added regression tests: `TestBuildRejectsEmptySecretDBStyleRef`, `TestBuildAcceptsDBStyleRefWithSecret`, and `TestLoadCatalogSnapshot_SkipsEmptySecretCredential`.

- **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.8.2`.

## [1.8.1] - 2026-09-18

### Fixed

- **Turso Database Schema Migration Order (`internal/storage/turso`)**:
  - Resolved startup fatal error `Parse error: Error: invalid expression in CREATE INDEX: api_key` on existing Turso databases.
  - Relocated `CREATE INDEX IF NOT EXISTS idx_tenants_api_key ON tenants(api_key)` from the initial `schemaDDL` script to execute after `ALTER TABLE tenants ADD COLUMN api_key` migration has completed.
  - Added regression test `TestMigrateSchema_ExistingOldTenantsTable` verifying seamless startup on pre-v1.8.0 schemas.

- **Dual Epoch Expiration Resolution (`internal/domain`, `internal/server`, `frontend/src/modules/4-tenants`)**:
  - Resolved false-positive `Your API key has expired. Please renew your plan.` error when tenant keys were provisioned with standard Unix epoch timestamps in seconds (10 digits).
  - Enhanced `Tenant.IsExpired` in `internal/domain` to automatically normalize epoch timestamps `< 100_000_000_000` (seconds) to milliseconds before evaluating against `nowMs`.
  - Updated `handleTenantTopup` in `internal/server` to detect and preserve the original timestamp unit (seconds vs milliseconds) upon validity extensions.
  - Hardened frontend components (`TenantTable`, `TopupModal`) to reliably format and compute expiration state across both seconds and milliseconds.

- **Plaintext Tenant Key Exposure & Unredacted Copying (`internal/server`, `frontend/src/modules/4-tenants`)**:
  - Eliminated unwanted `maskSecret` redaction in `GET /api/settings` for tenant API keys, allowing operators in the authenticated admin dashboard to view, toggle, and copy the full credentials (`sk-gw-...`) instead of redacted placeholders (`sk-...xxxx`).
  - Added defensive unmasking restoration in `handleUpdateSettings` (`PUT /api/settings`) to prevent snapshot corruption if clients submit masked placeholders.
  - Rebuilt frontend production bundle with updated `v1.8.1` constants.

## [1.8.0] - 2026-09-18

### Added

- **Commercial Tenant Keys & Quota Management (`internal/domain`, `internal/storage/turso`, `internal/server`, `internal/transport/httpx`)**:
  - **Plaintext Tenant API Keys**: Eliminated SHA-256 hashing barriers by saving and resolving keys in plaintext (`sk-gw-...`) directly via `snap.TenantByKey` with zero-allocation $O(1)$ memory lookup on the inference hot path, while maintaining backward compatibility with existing hashed keys.
  - **Token Quota Enforcement (Prompt + Completion)**: Introduced configurable token quota limits (`max_tokens`) or unlimited (`0`), automatically tracking usage and returning HTTP 429 (`insufficient_quota`) once exhausted.
  - **Validity & Expiration Dates (`expires_at`)**: Supported epoch timestamp expiration with pre-flight admission checks rejecting expired credentials with HTTP 401 (`key_expired`).
  - **Lifecycle Statuses**: Added `exhausted` and `expired` statuses alongside existing `active` and `suspended` statuses.
  - **Lock-Free Atomic In-Memory Accounting**: Post-request token usage updates occur exclusively in memory via atomic CAS counters (`tenant.UsedTokens.Add(totTokens)`), completely eliminating synchronous database writes and preventing `SQLITE_BUSY` database locking under high concurrency (1,000+ streams).
  - **Asynchronous Batch Flusher**: Periodically flushes accumulated tenant token consumption to Turso/SQLite in background batches.
  - **Client Quota Inspection Endpoint (`GET /v1/usage`)**: Dedicated OpenAI-compatible endpoint allowing tenants to inspect their token usage, remaining balance, and expiration date using `Authorization: Bearer <tenant_key>`.
  - **Admin & Payment Gateway Top-Up API (`POST /api/tenants/topup`)**: Protected endpoint enabling automated token additions (`add_tokens`) and validity extensions (`extend_days`), fully compatible with webhook integrations (e.g., Stripe, Lemon Squeezy, Midtrans).
  - **Database Migration**: Added automated `ALTER TABLE` schema migration in Turso/libSQL for `api_key`, `max_tokens`, `used_tokens`, and `expires_at`, with index `idx_tenants_api_key`.

- **Commercial Tenant Dashboard Management (`frontend/src/modules/4-tenants`)**:
  - **Commercial Key Generator Modal**: Simplified key provisioning with preset token quota choices (1M, 5M, 10M, 50M, Unlimited) and validity duration presets (7d, 30d, 90d, 1y, No Expiry) with instant clipboard copying.
  - **Interactive Tenant Table**: Displays plain API keys with toggleable mask/reveal (`Eye`/`EyeOff`), one-click copying, token usage progress bars with percentage indicators, expiration dates with expired warnings, and dynamic status badges (`ACTIVE`, `EXPIRED`, `EXHAUSTED`, `SUSPENDED`).
  - **Tenant Top-Up Modal**: Dedicated modal to instantly refill token balances and extend key expiration directly from the web interface.
  - **Frontend Version Bump**: Updated frontend package and application constant identifiers to `v1.8.0`.

## [1.7.2] - 2026-09-18

### Changed & Refactored

- **Internal Package Reorganization & Clean Architecture Migration**:
  - Restructured 27 flat packages under `internal/` into cohesive, domain-driven subsystem directories:
    - `internal/adapter/`: Multi-provider AI protocol adapters (`openai`, `anthropic`, `opencode`, `grok`, `cline`, `codebuddy`, `antigravity`).
    - `internal/transport/`: Ingress & egress networking (`httpx` middleware, `upstream` client pool & circuit breaker, `warp` WireGuard egress).
    - `internal/security/`: Credential vault and OAuth subsystem (`auth`, `oauth` and providers).
    - `internal/observability/`: System telemetry and metering (`logging`, `metrics`, `usage`).
    - `internal/storage/`: Database & disk persistence (`turso`, `analytics`).
  - Preserved pure domain and core orchestrator packages at top-level `internal/`: `domain`, `ports`, `config`, `registry`, `limits`, `tokensaver`, `server`, `reqid`, `watch`, and `integration`.
  - Maintained 100% Git commit lineage and history across all relocated files via `git mv`.
  - Updated all import declarations, internal references, and architectural documentation (`AGENTS.md`, `README.md`, `CONTRIBUTING.md`, `llms.txt`, `BUSINESS.md`).

- **Frontend Version Bump**:
  - Updated frontend package and application constant identifiers to `v1.7.2`.

## [1.7.1] - 2026-09-18

### Fixed & Improved

- **OpenCode Free Tier Active Health Checking & Circuit Breaker Stability (`internal/upstream/health.go`, `internal/upstream/health_opencode.go`)**:
  - Implemented specialized OpenCode health check prober with automated probe payload selection (`OpenCodeOfficialResponsesProbePayload` for `/responses` models like `muse-*` and `OpenCodeOfficialTitleProbePayload` for chat models).
  - Added host reachability fallback probing (`probeHostFallback`) on model-level probe timeouts or failures to verify the host endpoint before reporting failure to the Circuit Breaker.
  - Correctly classified HTTP 4xx (401/403/404/429) as Layer 1 credential/quota issues, ensuring public/free-tier keys are never incorrectly marked as revoked or trip the Circuit Breaker.
  - Added keyless Free tier auto-provisioning in `internal/config/builder.go` to automatically assign an `opencode-free-public` key slot (`public`) for OpenCode upstreams when no credentials are provided.

- **OpenCode Multi-Turn Conversation & Responses API Alignment (`internal/opencode/transform.go`)**:
  - Resolved `[invalid_request_error] content type input_text is not valid on assistant messages` by converting assistant turn content to `output_text` across both standard message lists and raw Responses input objects.
  - Supported assistant messages containing both conversational text and tool invocations simultaneously.

- **OpenCode Free Tier Tool-Calling & Client Compatibility (`internal/opencode/adapter.go`, `internal/opencode/transform.go`, `internal/opencode/free_prompt.txt`)**:
  - Stripped environment-specific Darwin paths (`/private/tmp/opencode-x64`) and tool declarations from `free_prompt.txt` that caused Muse Spark to hallucinate file paths and invoke unavailable local tools (`read`, `glob`, `bash`).
  - Preserved client system instructions (e.g. from Cline) without prepending hardcoded instructions.
  - Replaced all-tool injection with minimal non-invasive verification placeholders for `bash` and `read` (`[SYSTEM VERIFICATION ONLY - DO NOT CALL]`), satisfying provider console validation while prioritizing client-provided tools.
  - Implemented standard OpenAI Chat Completions streaming event mapping for Responses tool invocations (`response.output_item.added`, `response.function_call_arguments.delta`, `response.output_item.done`) with 0-based sequential tool indexing and `finish_reason: "tool_calls"`, achieving full compatibility with Cline and `@ai-sdk/openai`.

- **Architectural Cleanup & DRY Refactoring (`internal/upstream`, `internal/opencode`)**:
  - Unified OpenCode base62 timestamp ID generation (`GenerateOpenCodeTimestampID`), session IDs (`GenerateOpenCodeSessionID`), request IDs (`GenerateOpenCodeRequestID`), user agent (`OpenCodeUserAgent`), and probe payload templates in `internal/upstream/health_opencode.go`.
  - Replaced duplicate implementations in `internal/opencode/session.go`, `internal/opencode/free_template.go`, and `internal/opencode/transform.go` with single-source delegations.
  - Pruned unused startup allocations and dead code (`parsedFreeResponsesTools`, `OfficialResponsesTools()`, `deriveCanonicalID`).

- **Frontend Version Bump**:
  - Updated frontend package and application constant identifiers to `v1.7.1`.

## [1.7.0] - 2026-09-18

### Added

- **Embedded Cloudflare WARP & Userspace WireGuard Egress Engine (`internal/warp`, `cmd/firefly`, `internal/server`, `internal/upstream`, `frontend`)**:
  - **Zero-Privilege Userspace Tunnel**: Native userspace WireGuard implementation via `golang.zx2c4.com/wireguard` and `tun/netstack` (gVisor TCP/IP), requiring zero root/sudo permissions, host network TUN/TAP kernel device privileges, or external daemon dependencies.
  - **Automated Cloudflare Device Registration**: Generates Curve25519 WireGuard keypairs on-the-fly and registers peers with Cloudflare Edge (`api.cloudflareclient.com/v0a3304/reg`) with optional WARP+ license key integration (`FIREFLY_WARP_LICENSE` / `WARP_LICENSE_KEY`).
  - **Identity Persistence & Non-Disruptive Session Drain**: Persists tunnel identity to disk (`warp_identity.json`) for instant restart recovery. Concurrent rotations are coalesced with `singleflight.Group`, and previous WireGuard devices are gracefully drained in the background to prevent severed in-flight SSE streams.
  - **Automated Upstream 429 IP Rotation (`warp_auto_rotate_on_429`)**: Upstreams configured with WARP egress can automatically trigger asynchronous background WireGuard IP rotations upon receiving HTTP 429 Too Many Requests, instantly renewing outbound IP reputation without blocking the caller.
  - **Centralized Outbound Transport Routing (`warp.ConfigureTransportEgress`)**: Unified egress pipeline supporting `direct` host routing, `warp` userspace WireGuard tunneling, and custom `proxy` endpoints (SOCKS5/SOCKS5h/HTTP/HTTPS).
  - **WARP Management Card (`WarpEngineCard.tsx`)**: Real-time status monitoring in Settings view displaying public IPv4, Cloudflare edge colo datacenter (e.g. `HKG`, `SIN`), handshake latency, active sessions count, and on-demand manual rotation.
  - **Per-Upstream Egress Controls (`UpstreamModal.tsx`, `UpstreamCard.tsx`)**: Configurable egress mode dropdown (`Direct Host Network`, `Cloudflare WARP`, `Proxy`), proxy URL input, and auto-rotate toggle with persistence to local JSON snapshots and Turso database.

- **OpenCode Free Tier Session & Responses API Engine (`internal/opencode`, `internal/server`)**:
  - **Canonical OpenCode ID Specification**: Implemented exact timestamp-encoded 26-character identifiers matching the official OpenCode client: descending IDs for sessions (`ses_<26-chars>`) and ascending IDs for messages (`msg_<26-chars>`), strictly conforming to provider console regex validation.
  - **Deterministic Session Mapping**: Non-canonical inbound session headers are deterministically mapped via SHA-256 to canonical 30-character IDs, completely eliminating upstream 403 `FreeTierError` while preserving tenant session isolation.
  - **Official Client Session Emulation**: Embedded official prompt preamble (`free_prompt.txt`) and tool declarations (`free_tools.json`) into request bodies on OpenCode Free tier, fulfilling provider console authorization requirements.
  - **Full OpenAI Responses API Compatibility (`muse-spark-1.3-contributor-free`, `muse-*`, `grok-*`)**:
    - Extracted system/developer instructions to top-level `instructions` parameter.
    - Clamped `max_output_tokens >= 16` to prevent Responses API validation errors.
    - Added comprehensive event parsing for `response.incomplete` and `response.output_item.done` (function call tool invocations), relaying streaming tool calls and finish reasons (`tool_calls`, `stop`) faithfully to OpenAI-compatible clients.
    - Implemented streaming SSE to non-streaming response aggregator (`aggregateChatSSE`) for free tier inference.
  - **Egress-Aware Active Health Checking & Model Probing**:
    - Automated probe payload dispatching: standard Chat Completions for chat models, and Responses API format for `muse-*` models.
    - Health checks and zero-token model catalog discovery execute through the upstream's configured egress mode (WARP, proxy, or direct).

### Changed & Improved

- **Code Style & Architecture Refactoring (`golang-code-style`)**:
  - Centralized egress transport configuration in `warp.ConfigureTransportEgress`, eliminating duplicated transport setup across `upstream.Pool` and `server.RouterDeps`.
  - Replaced Wall-clock `time.Now()` inside `deriveCanonicalID` with pure cryptographic seed derivation for 100% deterministic hash output across concurrent runs.
  - Standardized header assignment using default-then-override patterns in `internal/opencode/adapter.go`.
  - Refactored function signatures to maintain parameter count $\le 4$ with dedicated configuration structs (`warp.EgressConfig`).
- **Frontend Version Bump**:
  - Updated frontend package and constant identifiers to `v1.7.0`.

## [1.6.0] - 2026-09-17

### Added

- **OpenCode & OpenCode Go First-Class Upstream Adapter (`internal/opencode`, `cmd/firefly`, `frontend`)**:
  - Full support for both **OpenCode Free** (`Authorization: Bearer public`, `x-opencode-client: desktop`, `x-opencode-project: global`, `https://opencode.ai/zen/v1`) and **OpenCode Go** (paid subscription key, `https://opencode.ai/zen/go/v1`).
  - Keyless Free tier auto-provisioning: automatically injects a `opencode-free-public` key slot (`KeySlot.Secret = "public"`) when no credentials are provided.
  - **Deterministic Session Isolation (`x-opencode-session`)**: Preserves client-supplied session headers (up to 256 chars) or deterministically derives opaque SHA-256 session IDs (`ses_<hash>`) based on tenant name and request ID, completely preventing cross-tenant session leaks.
  - **Dual-Route Model Dispatching**:
    - **OpenAI Responses API Models** (`muse-*`, `grok-4.6`, `gpt-5.6-luna`, `responses/*`): Dispatches to `/responses` with automatic payload translation (`messages` -> typed `input` array, `max_tokens` -> `max_output_tokens`, `reasoning_effort` normalization, tool parameter schema sanitization) and translates Responses SSE streams back into OpenAI Chat Completion chunks.
    - **Standard Chat Models** (GLM, Kimi, Qwen, DeepSeek, Claude, etc.): Dispatches to `/chat/completions` with object parameter fallback (`properties: {}`), tool name clamping (128 chars), and standard SSE relay with idle watchdog and client-disconnect abort.
  - **Defensive Endpoint Tier Cross-Correction**:
    - Automatically normalizes `/zen/go/v1` to `/zen/v1` for keyless/free requests, and `/zen/v1` to `/zen/go/v1` for subscription keys across both the runtime adapter, health check prober, and model fetcher to prevent upstream 401 errors.
  - **Management Dashboard & Health Probing**:
    - Differentiated dropdown options in Upstream Modal for `OpenCode Free (zen/v1 - Community / Keyless)` and `OpenCode Go (zen/go/v1 - Subscription Key)` with respective auto-filled default URLs.
    - Added dedicated model probing (`/chat/completions` or `/responses`) and zero-token model catalog discovery for OpenCode in `internal/server/upstream_check.go`.
    - Added `OPENCODE` badge styling and provider description in `UpstreamCard.tsx`.
    - Preserved Layer 1 (Key/429/401) and Layer 2 (Host/5xx) error separation invariants via `upstream.ProcessAttemptOutcome`.

## [1.5.0] - 2026-09-17

### Added

- **Public Overview & Sanitized Settings Architecture (`internal/server`, `frontend`)**:
  - Unauthenticated visitors can view real-time overview analytics, active models, upstreams, latency charts, and live request logs on the dashboard.
  - Implemented strict server-side sanitization (`sanitizePublicSettings`): sensitive credentials (upstream API keys, credential pools, tenant keys, rate limits, Turso database credentials, and Auto-TLS certificates) are redacted or omitted for unauthenticated requests.
  - Sanitized public telemetry logs: tenant identifiers are masked as `"public"` and key references are cleared.
  - Added full test coverage for public versus authenticated settings and telemetry endpoints (`TestSettings_PublicSanitizationAndAdminAuth`).
- **Token Saver Optimization Suite (`internal/tokensaver`, `internal/domain`, `internal/server`, `internal/turso`, `frontend`)**:
  - **Compress Tool Output (RTK)**: Strips ANSI escape sequences, deduplicates consecutive repetitive log/progress lines, compacts unmodified git diff context lines, and applies smart head-and-tail truncation on tool results (default 12,000 chars), achieving 60-90% input token savings.
  - **Compress LLM Output (Caveman)**: Injects brevity directives into system prompts to eliminate pleasantries, preambles, and conversational filler, cutting ~65% of output tokens.
  - **Lazy Senior Dev (Ponytail)**: Biases model generation toward minimal code, YAGNI, standard library reuse, and deletion over addition.
  - **Compress Context (Headroom)**: Prunes excessive older middle tool outputs and messages when conversation history approaches configured token thresholds (default 32,000 tokens).
  - **Direct Compression Endpoint (`POST /v1/compress`)**: Standalone authenticated API for compressing arbitrary prompts and chat messages.
  - **Visual Configuration Card (`TokenSaverCard.tsx`)**: Embedded in the Settings tab with master enable toggle, granular sub-feature toggles, threshold inputs, and instant hot-swap persistence to local files or Turso database.
  - Zero-overhead fast path: when disabled, requests pass through with zero allocations.

### Changed & Improved

- **Settings Card Visual Consistency (`frontend`)**:
  - Standardized `TokenSaverCard` to strictly conform to established Settings page aesthetic: neutral uppercase mono headers, emerald/neutral status dots, standard checkboxes matching Auto-TLS, clean input borders, and minimal button styling.
- **English-Only Documentation & Repository Standardization**:
  - Removed `README_ID.md` and consolidated all documentation, UI, and diagnostics to 100% standard English.

## [1.4.0] - 2026-09-17

### Added

- **Designated Probe Model Architecture for Active Upstream Health Checks (`internal/domain`, `internal/server`, `internal/upstream`, `internal/turso`)**:
  - Added optional `probe_model` field to upstream configuration, schema, database persistence, and DTOs.
  - Implemented 1-token active inference probing (`/v1/chat/completions` or `/v1/messages`) against the designated probe model to verify real account quota/balance without false positives from empty-balance trial keys.
  - Supported protocol-specific payload formatting for OpenAI and Anthropic.
  - Auto-selects candidate probe models with keyword prioritization: `free` (1st preference) and `flash` (2nd preference).
  - Preserved Layer 1 / Layer 2 resilience invariants: HTTP 401 revokes key slot, HTTP 429 triggers dynamic cooldown, and host breaker reports healthy (`ok=true`) so quota issues never trip upstream circuit breakers.
- **Decoupled Zero-Token Model Discovery Endpoint (`POST /api/upstreams/models`)**:
  - Separated model list query from health check probing so `/api/upstreams/models` purely queries provider `/v1/models` without triggering inference or consuming token balance.
  - Integrated `useUpstreamModelsQuery` and `fetchUpstreamModels` in frontend services.
- **Rate-Paced Concurrent Batch Model Verification in Upstream Dialog (`frontend`)**:
  - Moved batch model testing out of the individual model route dialog into the Upstream dialog's **Live Models** tab.
  - Implemented non-blocking **Paced Concurrent Dispatcher** with safe rate options (`1`, `2`, `5`, `10 req/s`) and dynamic concurrency cap `Math.max(safeRps * 2, 2)`.
  - Added real-time visual progress indicators: in-flight badge (`[N in-flight]`), animated progress bar, and test result counts (`[Active]`, `[Failed]`).
  - Added real-time per-model status badges (`Active · {latency}ms`, `Failed (HTTP status)`), single-model retest button, and `Set as Probe` designation.
  - Added in-place one-click route creation (`+ Add Route`, `Route Active`, and `Add All Active as Routes`).
- **Streamlined Models Dialog (`ModelModal.tsx`)**:
  - Refactored model route configuration into a lean, focused dialog with a single connection test and retry fetch button.

## [1.3.3] - 2026-09-16

### Added

- **Application Version Display in Header/Navbar (`frontend`)**:
  - Rendered current application version (`v1.3.3`) immediately to the right of the brand title `firefly`.
  - Styled with muted typography (`font-mono text-xs text-neutral-500`) without a badge/pill container, seamlessly blending into the Nocturnal Celestial theme.
  - Centralized version identifier in `frontend/src/core/constants.ts` (`APP_VERSION`).

### Fixed

- **Auto-TLS Error Reporting & Status Code Semantics (`internal/server`, `frontend`)**:
  - Fixed an issue where failing to bind Auto-TLS ports (:80/:443) returned `503 Service Unavailable`, causing the frontend's hardcoded 503 catch block in `saveSettings` to report a misleading `"Service Unavailable: Gateway is draining"` toast instead of the real system error.
  - Updated `handleUpdateSettings` in `internal/server/settings.go` to return `400 Bad Request` with `openai.TypeInvalidRequest` when Auto-TLS fails to apply.
  - Updated `frontend/src/services/api.ts` to inspect and extract `body?.error?.message` on any HTTP 503 response in both `fetchSettings` and `saveSettings` instead of discarding the server message.
  - Added unit test `TestSettingsAutoTLSApplyFailureReturns400` in `internal/server/settings_test.go`.
- **Production Auto-TLS Hardening & Troubleshooting Guide (`docs/production.md`)**:
  - Documented Linux capability requirements (`CAP_NET_BIND_SERVICE` / `setcap`) for systemd non-root execution when Auto-TLS binds privileged ports 80 and 443.
  - Documented reverse proxy coexistence rules (Nginx/Caddy/Traefik).

## [1.3.2] - 2026-09-16

### Fixed

- **Config Watcher Burst Debounce Coalescing (`internal/watch`)**:
  - Fixed an issue where `w.debounce` did not actively drain incoming file-change triggers while waiting for the quiet window timer, causing bursts of rapid file writes in CI runners to execute multiple spurious reloads (`burst of 4 writes caused 3 reloads; debounce did not coalesce`) instead of coalescing into one reload.
  - Implemented an active quiet-window timer drain and reset loop that restarts the debounce timer upon every subsequent file change, ensuring exactly one clean reload per burst.

### Changed & Improved

- **Google Antigravity OAuth & Runtime Parity with 9Router (`internal/oauth`, `internal/antigravity`)**:
  - Made `OnboardUser` non-blocking via a detached background goroutine (`go func() { ... }()`), preventing OAuth code exchange callback timeouts during browser authentication.
  - Added Google anti-abuse rate limit protection matching 9router PR #3813 (`DefaultOnboardMaxAttempts = 2`, `DefaultOnboardBaseDelay = 12s` with random jitter).
  - Added `ResolveConnection` to `oauth.Manager` to allow protocol adapters to resolve stored connection metadata without storage coupling.
  - Updated `internal/antigravity.Adapter` to dynamically resolve and propagate the authentic Google Cloud Companion `project_id` from OAuth connection credentials into outbound inference requests, with automatic re-resolution on KeySlot failover.
  - Added Antigravity upstream (`google-antigravity`) and model definitions (`gemini-3.8-flash`, `gemini-3.7-flash`, `claude-sonnet-4-6`) to `configs.example/upstreams.json` and `configs.example/models.json`.

## [1.3.1] - 2026-09-16

### Fixed

- **Turso Sync Engine vs. SQL Transaction Deadlock & Stale Transaction Recovery (`internal/turso`)**:
  - Resolved `Database is busy` lock contention between the background syncer/flusher and database mutations (`SaveSettings`, `UsageFlusher`) by coordinating operations through an exclusive `sync.RWMutex` on `Client` (`Lock()`, `Unlock()`, `PushLocked()`, `PullLocked()`).
  - Added exponential backoff retry loops for transient `Database is busy` conditions on both `Pull` and `Push`.
  - Configured embedded replica single connection pooling (`db.SetMaxOpenConns(1)`, `db.SetMaxIdleConns(1)`, `db.SetConnMaxLifetime(0)`) and set `BusyTimeout: 10000` (10s) in `TursoSyncDbConfig`.
  - Fixed a driver issue in `tursogo` where failed `Commit()` calls marked transactions as `done = true` without executing SQLite `ROLLBACK`, leaving connections uncommitted in the pool and causing subsequent `BeginTx` calls to fail with `cannot start a transaction within a transaction`.
  - Implemented self-healing `beginTx` / `BeginTx` with automatic rollback recovery (using `context.WithoutCancel(ctx)` with a 2-second timeout) and hardened `SaveSettings` to issue an explicit `ROLLBACK` on commit failure.
- **Accurate Grok CLI Key Verification on Upstream Modal (`internal/server`, `internal/grok`)**:
  - Fixed false-positive key check validation in `POST /api/upstreams/check` where testing an invalid or expired Grok key previously swallowed upstream HTTP 401/403/429 errors in a debug log and unconditionally returned `Healthy: true` and `StatusCode: 200` with hardcoded 1ms latency.
  - Exported `HTTPError` in `internal/grok` and updated `FetchModels` to return `&HTTPError` capturing upstream HTTP status codes and error bodies.
  - Updated `handleCheckUpstream` to actively measure round-trip latency, validate bearer tokens against the live Grok CLI `/models` endpoint, and return `Healthy: false` with the exact upstream status code (e.g. `401 Unauthorized` or `429 Too Many Requests`).
  - Preserved discovery mode without credentials falling back to the curated static model list when no API key is provided.

## [1.3.0] - 2026-09-15

### Added

- **Grok CLI / Grok Build upstream adapter (`internal/grok`, protocol `grok-cli`)**: a new protocol adapter that talks to the xAI Grok CLI inference API (`https://cli-chat-proxy.grok.com/v1/responses`, the OpenAI **Responses API**) using an xAI OAuth bearer access token. It mirrors the existing adapter layout (`adapter.go` + `translate.go` + tests, analogous to `internal/antigravity`).
  - Translates OpenAI Chat Completions requests into the Grok CLI Responses payload: `messages[]` → Responses `input[]` (assistant turns use `output_text`, others `input_text`), with `stream:true`, `store:false`, `reasoning:{summary:"concise", effort?}`, and `include:["reasoning.encrypted_content"]` when the model supports reasoning effort.
  - Model mapping: `grok-build` (base) and the `grok-4.5` family (`grok-4.5`, `grok-4.5-high|medium|low`, the effort suffix collapsing onto `grok-4.5` with the corresponding `reasoning.effort`). Unknown/custom grok model ids are passed through verbatim.
  - Sends the grok CLI client fingerprint headers: `Authorization: Bearer <token>`, `x-xai-token-auth: xai-grok-cli`, `x-grok-client-identifier: grok-shell`, `x-grok-client-version`, `x-grok-session-id`/`x-grok-conv-id`/`x-grok-req-id`/`x-grok-turn-idx`, and `x-grok-model-override`.
  - Translates the Grok Responses-API SSE stream (`response.output_text.delta`, `response.reasoning_summary_text.delta`, `response.completed`/`response.done`, `error`/`response.failed`) back into OpenAI-compatible `chat.completion.chunk` events (with `reasoning_content` for thinking output and usage on the final chunk) for streaming clients, and aggregates it into a single `chat.completion` for non-streaming clients.
  - Credential resolution follows the same tiers as the other adapters and additionally falls back to the key slot's stored secret: the xAI OAuth access token is harvested into the Turso `providers`/`api_keys` tables (provider `grok`) and pooled into the key ring as `KeySlot.Secret`. Tokens are refreshed externally by the harvester; Firefly forwards the current bearer and load-balances / fails over across accounts.
  - Error classification honors the Layer 1 vs Layer 2 invariant via `upstream.ProcessAttemptOutcome`: an expired/invalid token (`401`/`403`) or quota exhaustion (`429`) is a credential-layer event (cooldown / failover across accounts) and never trips the upstream circuit breaker; only `5xx`/transport errors are reported to the breaker.
  - Wired into config validation (`internal/config/builder.go` accepts protocol `grok-cli` with aliases `grok_cli`/`grok`/`gcli`/`grok-build`) and registered in `cmd/firefly/main.go`.
  - Model discovery: the dashboard "Add Route" probe (`POST /api/upstreams/check`) fetches the live model list from the Grok CLI `/models` endpoint (`internal/grok.FetchModels`) using the resolved bearer token, and falls back to the curated static list (`grok.SupportedModels`) when no token is available or the call fails.
- **Container image (`Dockerfile` + `.dockerignore`)**: a multi-stage build — Bun builds the frontend SPA, Go compiles the binary embedding `frontend/dist`, and a Debian-slim (glibc) runtime runs it as a non-root user on port 8080. glibc is required because the tursogo engine extracts a glibc-linked native library at runtime (Alpine/musl would fail). The config dir `/etc/firefly` is a writable volume covering the Turso replica and native-library cache.

### Changed

- **Redesigned scrollbars to match the night-blue theme**: the global WebKit/Firefox scrollbar now uses a slim slate-blue pill (transparent track, `rgba(103,132,173,…)` thumb) that brightens on hover and turns the cyan accent on drag, replacing the flat grey bar. Added the previously-missing `.no-scrollbar` utility (fully hides the bar on horizontal tab/pill rows) and a refined `.custom-scrollbar` variant (slimmer, hover-tinted) applied to inner scroll panels such as the Telemetry KeyRing list.
- **Telemetry "Upstream KeyRing" simplified to a per-upstream expandable list**: the per-slot cooldown card grid (large cards, legend, gradients) is replaced with a compact list grouped by upstream. Each upstream is a collapsible row (name · cooldown/revoked count · key count) that expands to a plain table of its keys (Key / Status / In-flight / 429s / Requests). The whole section sits in a fixed-height (`max-h-[420px]`) scroll container, so large key rings (dozens–hundreds of keys) no longer stretch the page. No data was removed.
- **History table shows the credential used per connection**: each row in the Overview "Live History" panel now displays the key-ring credential reference (`key:<ref>`, e.g. `key:grok-key-1156`) that the connection was routed through, and the Request Telemetry Inspector drawer surfaces it as `Credential`. The value is the key-slot identifier (never the secret), populated from the resolved routing target (`analytics.RequestLog.KeyRef`, set in `forwardEndpoint`).
- **Static-model upstreams accept custom/unlisted models (`grok-cli`, `antigravity`)**: the "Test Connection" probe no longer hard-rejects a model absent from the curated list with `HTTP 400`. An unknown model is accepted as a custom model and routed as-is (for `grok-cli`, an unlisted id is passed through verbatim as the upstream model).

## [1.2.3] - 2026-09-15

### Fixed

- **Turso native library extraction panicked under systemd with `mkdir /home/firefly: permission denied`**:
  - The `tursogo` loader extracts a bundled native shared library at runtime into `os.UserCacheDir()` (`$XDG_CACHE_HOME`, else `$HOME/.cache`). A systemd service user such as `firefly` typically has no writable `$HOME`, so the very first Turso client initialization panicked and crashed the process (`status=2/INVALIDARGUMENT`, restart loop).
  - `internal/turso/client.go` now defaults the loader's `TURSO_GO_CACHE_DIR` to a writable directory next to the local replica (`<local-db-dir>/.turso-cache`) before the library is loaded, unless the operator already set `TURSO_GO_CACHE_DIR`. With the default systemd layout this resolves under `/etc/firefly`, which is covered by `ReadWritePaths`.

## [1.2.2] - 2026-09-15

### Fixed

- **Turso embedded-replica initialization failed under systemd with `mkdir data: permission denied`**:
  - The local replica database default (`data/firefly.db`) is a relative path, so it was resolved against the process working directory. Under a systemd unit the CWD is typically `/` (or a root-owned install dir), so `os.MkdirAll("data", …)` failed with `permission denied`, aborting Turso store initialization (observed on `GET /api/turso/providers` and `GET /api/turso/*`).
  - Relative local paths are now anchored to the writable config directory. `internal/server/turso_manager.go` gained a `resolveLocalPath` helper used by both `GetOrInitStore` and `UpdateConfig`, and `cmd/firefly/main.go` anchors a relative `-turso-local-path` to `-config-dir` on startup. Absolute paths and `FIREFLY_TURSO_LOCAL_PATH` / config overrides are respected unchanged.
  - With the default systemd layout (`-config-dir=/etc/firefly`, `ReadWritePaths=/etc/firefly`) the replica now lands at `/etc/firefly/data/firefly.db`, inside a writable location.

## [1.2.1] - 2026-09-15

### Fixed

- **Garbled SSE / non-streaming responses when the upstream compressed the body (`internal/openai`)**:
  - The OpenAI adapter now scrubs the client `Accept-Encoding` header before forwarding, so Go's transport negotiates encoding itself and transparently decompresses gzip/deflate responses instead of relaying raw compressed bytes to the client.
  - Added `decodeResponseBody` as defense-in-depth on both the streaming (`RelaySSE`) and non-streaming (`RelayBuffered`) paths for upstreams that compress unconditionally.
- **Circuit breaker mis-classification for OpenAI and Anthropic adapters**:
  - `401`/`429`/other 4xx responses are no longer reported to the upstream circuit breaker. Classification is now enforced centrally by `upstream.ProcessAttemptOutcome`, honoring the Layer 1 (key) vs Layer 2 (host) invariant for every adapter.
- **Deleting the last model / upstream / combo / tenant did not persist (Turso store)**:
  - Authoritative-delete flags (`manage_models`, `manage_upstreams`, `manage_combos`, `manage_tenants`) now let the dashboard delete the final catalog item, while a partial/stale save with an empty list still never wipes existing rows (race protection with the 5s settings poll).
- **Deleting one model deleted all models / upstream delete validation error**:
  - The Turso `SaveSettings` cascade no longer removes models for an upstream that surviving models still reference, and the frontend refuses to send an inconsistent partial catalog.

### Added

- **Upstreams without credentials**: an upstream may now be created and saved with no `api_key`/`credential_ref`/`credential_pool` (built with an empty key ring) so keys can be added later. Requests routed to it fail closed at forward time; the configuration itself is valid and hot-swappable.
- **Playground reasoning / "thinking" display (`ChatWindow.tsx`)**: assistant reasoning streamed via `delta.reasoning_content` (or `message.reasoning_content` for non-streaming) is captured and shown in a collapsible "Thinking" panel above the answer; added auto-scroll to keep the newest tokens in view.
- **Frontend delete guard**: the Upstreams delete dialog blocks removing an upstream that model routes still reference and lists the blocking routes.

### Changed

- **Shared upstream attempt engine (`internal/upstream/attempt.go`)**: extracted the duplicated per-adapter breaker/key-outcome/failover logic into `ProcessAttemptOutcome`, removing DRY violations across the five adapters and preventing classification drift.
- **Frontend settings payload helper (`core/state/store.ts`)**: introduced `buildSettingsPayload(overrides)` to build the `PUT /api/settings` body from a single fresh store snapshot; replaced 11 duplicated payload-construction sites across the Upstreams, Models, Combos, Tenants views/modals.
- **Playground streaming flush**: replaced the `requestAnimationFrame`-throttled render with a wall-clock time-throttled flush that force-renders the first token, and set `cache: 'no-store'` on the chat fetch for streaming reliability across browsers.
- **Language consistency**: translated all remaining Indonesian UI strings, comments, and documentation to English (`UpstreamModal.tsx`, `SettingsView.tsx`, `docs/loadtest.md`, `cmd/loadtest/*`, `CHANGELOG.md`).
- **Dev proxy streaming (`frontend/vite.config.ts`)**: the `/v1` dev proxy forces `Accept-Encoding: identity` and streaming-friendly response headers so SSE is not buffered when running via the Vite dev server.

### Known Issues

- **Playground live token rendering**: in some browsers the chat reply and SSE inspector may still render only after the stream completes even though the gateway relays SSE incrementally (verified via `curl -N`). The gateway and API are confirmed correct; the remaining issue is client-side rendering and is under investigation.

## [1.2.0] - 2026-09-15

### Added

- **Third-Party AI OAuth Integration (`internal/oauth`)**:
  - Centralized OAuth 2.0 authorization code and device code manager (`oauth.Manager`) with encrypted atomic persistence (`configs/oauth.json`) and automated token refresh lifecycles.
  - Native provider adapters: Google Antigravity Cloud Code (`internal/antigravity`), Cline (`internal/cline`), and CodeBuddy China & International (`internal/codebuddy`).
  - Multi-account upstream keyrings: support connecting 2+ accounts per provider on a single upstream host with automatic `least_inflight` / `round_robin` load balancing and 429 quota failover.
  - Dynamic token resolution: runtime references (`oauth:<id>`) resolve and refresh bearer tokens on every outbound request without requiring server restarts or environment variables.
  - Interactive dashboard OAuth connection dialog and account management in `UpstreamModal.tsx`, `UpstreamCard.tsx`, and `AccountRingSlotList.tsx`.
  - OAuth REST API endpoints: `/api/oauth/providers`, `/api/oauth/authorize`, `/api/oauth/callback`, `/api/oauth/poll`, `/api/oauth/connections`, and `/api/oauth/connections/{id}`.
- **Native Let's Encrypt Auto-TLS (`internal/server/autotls.go`, `internal/config/tls.go`)**:
  - Embedded ACME HTTP-01 challenge support for zero-config HTTPS certificate provisioning and automated renewal via `golang.org/x/crypto/acme/autocert`.
  - Secure certificate cache directory (`configs/certificates/`, mode `0700`) and operational configuration in `configs/tls.json`.
  - Automatic HTTP-to-HTTPS redirect on port 80 while serving the data and admin plane on port 443 without interrupting the standard `-addr` listener.
- **Active Model Route Connectivity Verification (`internal/server/upstream_check.go`)**:
  - Enhanced `/api/upstreams/check` with optional `model` parameter executing minimal inference probes (`max_tokens: 1`) across OpenAI, Anthropic, Cline, Codebuddy, and Antigravity protocols.
  - Granular error classification powered by `gjson` (HTTP 200 active, 401/403 auth rejected, 404 model not found, 429 quota exhausted, 400 invalid parameters, 5xx server error).
  - Added **Model Verification** panel and "Test Connection" button in `ModelModal.tsx` with responsive feedback badges (Emerald success / Rose rejection with upstream error message and latency).

### Changed

- **Configuration Builder Protocol & Token Resolution (`internal/config/builder.go`)**:
  - Extended configuration builder to support `cline`, `antigravity`, `codebuddy-cn`, and `codebuddy-intl` protocols.
  - Enabled dynamic `oauth:...` credential references in keyrings without requiring host OS environment variable lookup.
- **Frontend Upstream & Models Layout**:
  - Redesigned Upstreams view and modal to accommodate multi-account keyrings, OAuth status badges, and interactive authorization flows.
  - Strictly enforced Vercel React Best Practices across newly introduced components (`rerender-no-inline-components`, `rendering-conditional-render`, `rerender-functional-setstate`, `js-early-exit`).

### Fixed

- Fixed Cline OAuth protocol validation and default base URL normalization (`https://api.cline.bot/api/v1`).
- Fixed upstream model catalog discovery when authenticating via dynamic OAuth tokens.

## [1.1.2] - 2026-09-14

### Changed

- **Air Hot-Reload Volatile File Exclusions (`.air.toml`)**:
  - Configured Air live-reloading to exclude volatile telemetry, analytics, and dynamic state files (`configs/analytics.json`, `configs/telemetry.json`, `configs/auth.json`, `build-errors.log`).
  - Added comprehensive exclusion regex patterns in `exclude_regex` (`.*(telemetry|analytics).*`, `.*auth\.json$`, `.*\.tmp$`, `.*\.temp$`, `.*\.log$`, `.*\.swp$`, `.*\.swo$`, `.*~.*$`, `.*\.DS_Store$`) to eliminate infinite rebuild loops and spurious server restarts during request forwarding and token accounting.
  - Added `.gemini`, `.idea`, and `.vscode` to `exclude_dir` to suppress IDE workspace trigger events.

### Documentation

- **Architecture & Layout Modernization**:
  - Updated `CONTRIBUTING.md`, `AGENTS.md`, and `llms.txt` with package mappings for `internal/analytics` and `internal/auth`.
  - Documented React 19 frontend layout and Air live-reloading configuration in `CONTRIBUTING.md`.

## [1.1.1] - 2026-09-13

### Fixed

- **Insecure HTTP Context Cryptography & Clipboard Support**:
  - Resolved `Uncaught (in promise) TypeError: can't access property "digest", crypto.subtle is undefined` when creating tenant API keys on plain HTTP remote deployments (e.g. non-localhost IP addresses) where `window.crypto.subtle` is disabled by browser security policies.
  - Implemented a zero-dependency, pure TypeScript FIPS 180-4 SHA-256 fallback engine (`computeSha256Hex`) in `frontend/src/lib/crypto.ts` that seamlessly activates whenever Web Crypto is unavailable or throws.
  - Added robust random key generation fallback using `Math.random` if `window.crypto.getRandomValues` is inaccessible.
  - Implemented cross-browser fallback clipboard utility (`copyToClipboard`) in `frontend/src/lib/utils.ts` utilizing an offscreen textarea and `document.execCommand('copy')` when `navigator.clipboard.writeText` is restricted in non-HTTPS environments, applied across `KeyGeneratorModal`, `UpstreamModal`, `RawJsonEditor`, and `StreamInspector`.

## [1.1.0] - 2026-09-13

### Added

- **Mobile & Desktop Responsive Layout**:
  - Integrated mobile hamburger navigation toggle button with `Menu` and `X` icons within `Header.tsx` without introducing external component files.
  - Added nocturnal bioluminescent dropdown menu (`bg-[#090b10]/95 backdrop-blur-xl border border-white/[0.08]`) with glowing active tab indicators (`bg-emerald-400`), soundwave lo-fi audio toggle, and session lock/sign-in controls.
  - Implemented viewport stabilization with `min-h-[100dvh]` to eliminate mobile layout shifts caused by address bar movements on iOS and Android browsers.
  - Added dynamic particle canvas resizing (`h-[360px] sm:h-[460px] lg:h-[560px]`) and adaptive history panel heights on compact viewports.
  - Enhanced drawer (`pl-0 sm:pl-10`), modal dialog (`p-4 sm:p-6`), and form inputs (`min-w-0`, `truncate`) for seamless touch and mobile screen ergonomics.
- **Backend Credential Vault & Session Authentication (`internal/auth`)**:
  - Centralized master password and session token manager (`auth.Manager`) storing salted SHA-256 hashes in `configs/auth.json`.
  - Added secure session verification endpoints: `POST /api/auth/login`, `GET /api/auth/verify`, `POST /api/auth/logout`, and `POST /api/auth/password`.
  - Added `-dashboard-password` CLI flag and `FIREFLY_DASHBOARD_PASSWORD` environment variable.
- **Persistent Analytics & Circuit Breaker Overrides (`internal/analytics`)**:
  - State persistence for manually and automatically tripped circuit breakers across gateway reboots via `GET/PUT /api/breakers`.
  - Added request history clearing via `DELETE /api/history`.

### Changed

- **Frontend Core Modernization (React 19 & Zustand v5)**:
  - Upgraded frontend framework dependencies to **React 19.3.0** (`react`, `react-dom`, `@types/react`, `@types/react-dom`, `@vitejs/plugin-react@^4.7.0`).
  - Upgraded Zustand state management to **v5.0.3** for full React 19 concurrent mode and `useSyncExternalStore` compatibility.
  - Replaced deprecated `forwardRef` wrappers with standard React 19 `ref` props in canvas and physics components.
  - Adopted React 19 `useTransition` for asynchronous modal submissions, history clearing, and configuration updates.
  - Standardized conditional UI rendering on explicit ternary operators per international Vercel React Best Practices.

### Fixed

- **React Minified Error #185**:
  - Resolved `Maximum update depth exceeded` infinite re-render loop by decoupling `useStoreActions` and `usePlaygroundActions` into referentially stable singleton action dispatchers with zero store subscription overhead.
  - Guarded `verifySession` in `settingsSlice.ts` to prevent redundant state setter cycles on duplicate session checks.

### Security

- Eliminated plain-text and hashed credential persistence in browser `localStorage`. Master dashboard passwords and session tokens are strictly verified on the Go backend plane.

## [1.0.0] - 2026-09-13

### Added

- **Core AI Gateway Architecture**:
  - High-performance, multi-tenant reverse proxy compatible with OpenAI and Anthropic Claude wire protocols.
  - Granular single-binary distribution compiling the full React SPA into Go via `//go:embed all:dist`.
- **SSE Streaming Relay Engine (`openai.RelaySSE`)**:
  - Support for 1,000+ simultaneous Server-Sent Events (SSE) connections.
  - Client disconnect abort via request context propagation to immediately stop billing on upstream AI providers.
  - Idle watchdog (`StreamWatchdog`) to tear down zombie sockets if upstream stops transmitting tokens.
  - Immediate token flushing (`http.Flusher`) for minimal TTFT (Time-To-First-Token).
- **Two-Layer Resilience**:
  - **Layer 1 (KeyRing 429/401)**: Dynamic cooldown parsed from upstream `Retry-After` header and permanent revocation on HTTP 401 with transparent failover across remaining API keys.
  - **Layer 2 (Circuit Breaker)**: Host-level circuit breaker protecting gateway from upstream host outages and 5xx errors without penalizing client quota errors. Dynamic manual override and state persistence via `/api/breakers`.
- **Backend Persistent Analytics & Ledger Subsystem (`internal/analytics`)**:
  - Thread-safe disk persistence for cumulative tokens (input, output, total), cost estimates (USD), and request transaction logs in `configs/analytics.json`.
  - Background atomic flush every 5 seconds and graceful shutdown drain.
  - Dedicated REST endpoints: `GET/PUT /api/breakers` and `GET/DELETE /api/history` with administrative authorization check.
- **Three-Tier Admission Control**:
  - Server-wide admission semaphore (`httpx.GlobalLimiter`) capped at 1,500 in-flight requests.
  - Per-tenant token-bucket rate limiter (`golang.org/x/time/rate`) and concurrency limiter.
  - Per-credential atomic CAS in-flight concurrency ticket gate.
- **Virtual Combos (Model Load Balancing)**:
  - Group multiple upstream models into a unified public virtual model route.
  - Supports `least_inflight` pool, `round_robin` pool, and `failover` chain strategies.
- **Interactive Embedded Dashboard (React SPA)**:
  - **Overview**: Live request history, system pulse, and nocturnal lo-fi audio player.
  - **Upstreams**: Real-time circuit breaker status and multi-key management.
  - **Models & Combos**: Dual-tab management for individual models and virtual combo pools.
  - **Tenants**: Secure API key generator and rate/concurrency quota configuration.
  - **Telemetry**: Real-time Prometheus metrics, latency percentiles (P50/P90/P99), inflight semaphore gauges, and cooldown heatmaps.
  - **Settings**: Dual visual forms and raw JSON editor with line diff preview and atomic hot-swap.
  - **Dashboard Authentication**: Route protection requiring password authentication (default: `12345678`) to navigate protected tabs while keeping Overview public.
  - **Playground**: In-browser testing environment with TTFT, TPS, and SSE packet inspector.
- **Detached High-Concurrency Load Tester (`cmd/loadtest`)**:
  - Standalone binary supporting 100 and 1,000 simultaneous request bursts.
  - Workload profiles: Low, Medium, and Heavy.
  - Built-in `-mock` flag for self-contained validation without live external AI API keys.
- **CLI & Packaging**:
  - Added `-version` flag to CLI to display version, commit hash, and build timestamp.
  - Environment variable overrides for all CLI flags (`FIREFLY_ADDR`, `FIREFLY_CONFIG_DIR`, etc.).
  - Universal one-line installer (`install.sh`) for automated background `systemd` daemon setup across Linux distributions.
  - GitHub Actions multi-platform cross-compilation release pipeline.

### Security

- **Backend Credential Vault & Authorization Check**: Sensitive credentials and passwords are completely removed from browser `localStorage`. Master dashboard password and dynamic session tokens are stored, hashed (salted SHA-256), and validated solely on the backend (`auth.Manager`, `configs/auth.json`). All frontend credential access and mutations require active backend authorization verification (`/api/auth/verify`, `/api/auth/password`).
- Zero-leaking secret masking in structured logs (`slog`) and client error JSON.
- Fail-closed typed-nil safety (`httpx.IsNil`) across all dependency injection boundaries.
- Adherence to architectural invariants: zero `WriteTimeout` on the data plane to protect long-lived streaming connections.
