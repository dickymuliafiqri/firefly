# AGENTS.md — AI Agent Guidelines & Backend Architecture Manual

This document is the comprehensive technical manual for AI Coding Agents (Cline, Claude Code, GitHub Copilot, etc.) and backend engineers working on the **Firefly** codebase.

It details **backend architecture, the complete request lifecycle, upstream connection management, high-concurrency controls (1,000+ simultaneous SSE streams), and non-negotiable architectural invariants**.

---

## 1. Core Principles & Invariable Rules (Non-Negotiable Invariants)

Before modifying or adding code to Firefly, every AI Agent **must understand and strictly adhere to** the following invariants:

1. **Never Set `http.Server.WriteTimeout` on the Data Plane:**
   Firefly serves long-lived Server-Sent Events (SSE) streams (e.g. LLM inference runs lasting several minutes). Setting a `WriteTimeout` at the `http.Server` level abruptly terminates active streaming connections. Streaming timeout protection is handled granularly via `ResponseHeaderTimeout` on `http.Transport` (time-to-first-byte) and `StreamWatchdog` in `openai.RelaySSE` (idle gap between consecutive tokens).
2. **Strict Separation Between Layer 1 (Key/4xx) and Layer 2 (Host/5xx) Errors:**
   - Status `429 Too Many Requests` and `401 Unauthorized` from upstream indicate **credential/quota exhaustion**, **NOT** host infrastructure failure. These are handled exclusively by `KeyRing` (dynamic cooldown or key revocation) and retried across remaining keys in the keyring.
   - Only network transport errors (dial failure, TCP reset, DNS error) and HTTP `5xx` responses are reported to the upstream **Circuit Breaker**. Client 4xx errors or key 429 quota exhaustion **MUST NEVER** trip an upstream Circuit Breaker.
   - This classification is enforced in a single place — `upstream.ProcessAttemptOutcome` (`internal/transport/upstream/attempt.go`) — which every protocol adapter (`openai`, `anthropic`, `antigravity`, `cline`, `codebuddy`, `grok`, `opencode`) calls after each attempt. Adapters must not re-implement breaker/failover logic; doing so previously caused OpenAI/Anthropic to mis-report wrapped 4xx errors as host failures.
   - **Consecutive-Error Counter Resets on Anything but a Credential Error (Non-Negotiable):** `KeySlot.ConsecutiveErrors` drives the automated deactivate/delete threshold (`HandleKeyOutcome` in `policy.go`). It must be incremented **only** for genuine credential errors (`429`, `401`, `402`, `403`); **every other outcome resets it to `0`** — success, client cancellation (HTTP `499` / `context.Canceled`), transport drops (status `0`), and host `5xx`. A previous version only reset on a clean `< 400` response, so the very frequent client cancellations coding-agent clients produce (aborted streams retried on the next connection) never cleared the counter, and occasional genuine `429`s slowly accumulated across unrelated requests until healthy keys crossed the threshold and were deleted. Client cancellation is detected via `errors.Is(err, context.Canceled)` regardless of the accompanying status, so it never trips the breaker (Layer 2) and never advances the key counter (Layer 1).
   - **A Pinned Upstream Never Closes On Our Own Verdict (`always_available`) — Non-Negotiable:** One setting sits *above* both layers. `always_available` (tri-state `*bool` on the wire, resolved once in `config.Build` as `pickBool(d.AlwaysAvailable, freePublicSlot)`, defaulted **on** only for a keyless upstream explicitly configured as `opencode` (OpenCode Zen) — whose credential is the literal string `public` and whose allowance follows the caller's egress IP, not the key; `opencode-go` is a separate paid protocol and is never exempt) means *this provider meters the network, not the credential, so no local verdict may refuse it*. It must be enforced at **every** place that can close an upstream, or the exemption leaks: `domain.KeySlot.IsAvailableLenient` / `KeyRing.SelectKeyLenient` (and the shared `upstream.SelectKeyForUpstream`) keep a cooling or revoked slot selectable; `snapshot.selectSlotFor` / `slotAvailableFor` skip both the `ErrAllKeysExhausted` path and the breaker/quota candidate vetoes; `upstream.HandleKeyOutcome` returns the failover signal without touching `ConsecutiveErrors` and without taking a cooldown/deactivate/delete action; `upstream.AllowUpstream` short-circuits the `BreakerRegistry` (and `HealthChecker.reportOutcome` skips the failure report); `Limiter.AcquireKeySlotLenient` skips the revoked/cooldown re-check. RPS and `MaxConcurrent` are **not** exempt — those bound our own traffic, so a saturated key is still refused with an honest `429`. Failures are still logged and still rotate to another key; only the local closing verdict is dropped. This exists because one busy OpenCode free-tier deployment spent its shared IP allowance, every response became `429`, the keyring cooled the single free key, and the gateway then answered `429 all upstream credentials exhausted; retry shortly` for hours while the provider was perfectly reachable — three layers each independently deciding to close an upstream the operator never wanted closed. The value round-trips as `config.UpstreamDTO.AlwaysAvailable` (JSON `always_available`, omitted = server decides), the Turso `always_available` column must stay **NULL ≠ 0** across a save/load cycle (a `0` default would silently opt every upstream out of the default on the first dashboard save), and `GET /api/settings` reports the effective value read back from the built snapshot so the dashboard switch (`frontend/src/components/upstream/ResilienceTab.tsx`) renders what is actually applied instead of duplicating the rule.
3. **Fail-Closed & Typed-Nil Interface Safety (`httpx.IsNil`):**
   In Go, an interface holding a typed `nil` pointer (e.g. `(*Registry)(nil)`) evaluates `v != nil` as `true`. Firefly requires the `httpx.IsNil(v)` helper at every dependency injection boundary to prevent nil-pointer dereference panics inside handlers, immediately responding fail-closed (HTTP 401 or 503).
4. **Memory Allocation Discipline & Buffer Recycling (`sync.Pool`):**
   All request body reading and streaming relay pipelines must utilize `sync.Pool` (`requestBufferPool`, `copyBufferPool`, `readerPool`). Every buffer retrieved must check its capacity upon release (`buf.Cap() <= 512KB`); buffers exceeding this threshold must be discarded to the Garbage Collector to avoid persistent heap bloat.
5. **Decoupled Stream Context on Graceful Shutdown:**
   When SIGINT/SIGTERM is received, the root application context is canceled to cease accepting new requests and terminate background workers. Active streaming connections are governed by a decoupled `streamCtx`, allowing ongoing token streams to drain naturally until `ShutdownGrace` (default 30 seconds) expires without sudden disconnection.
6. **Zero-Leaking Secret Masking:**
   Sensitive credentials (`Authorization: Bearer ...`, `x-api-key`, `KeySlot.Ref`, tenant keys) must never be logged in plain-text to `slog` nor returned in client error JSON. Use redacted masking formats (`[REDACTED]` or `sk-gw-***`).
7. **Provider-Managed Upstream Endpoints Are Immutable:**
   An upstream whose host is fixed by the provider must never take its `base_url` — or any fallback `base_urls` entry — from operator input. Two families qualify: protocols that authenticate with a provider OAuth token (`antigravity`, `cline`, `codebuddy-cn`, `codebuddy-intl`, `grok-cli`) and provider-hosted gateways whose request shape only works against the vendor's own host (`opencode`, `opencode-go`, `qoder`). The adapter forwards the provider's credential to that host, so an editable endpoint is a credential-exfiltration path. **Only `openai` and `anthropic` keep an operator-chosen host** (Azure, vLLM, self-hosted, …).
   The endpoints live in exactly one place, `domain.OAuthManagedBaseURL` (`internal/domain/protocol_endpoint.go`); `config.Build` (`pinOAuthManagedEndpoint`) replaces whatever a hand-edited file, a Turso row, or an API payload supplies with the managed value, and `config.PinOAuthManagedEndpoints` normalizes the settings payload *before* it is persisted — so the JSON files, the database rows, the rebuilt snapshot, and `GET /api/settings` can never disagree. Adapters keep honoring `Upstream.BaseURL` (their tests inject mock hosts through it), but the value they receive is always the pinned one in production. An adapter may refine the pinned host further from the credential at request time: qoder reroutes job tokens to api2 via `qoder.ResolveBaseURL` because api3 rejects `jt-` with 403. OpenCode is deliberately different: the operator picks `opencode` (Zen, `/zen/v1`) or `opencode-go` (paid, `/zen/go/v1`) explicitly, and neither the adapter, the probe, nor the health checker rewrites that choice from the credential. The dashboard mirrors the lock: `lockedOAuthBaseUrl` / `resolveBaseUrl` (`frontend/src/components/upstream/GeneralTab.tsx`) render the field read-only, refuse fallback hosts, and freeze the protocol of an existing managed upstream.
   The grok-cli pin (`https://cli-chat-proxy.grok.com/v1`, adapter appends `/responses`) lives in the same table; the provider login itself stays served by the `grok-cli` OAuth provider (`internal/security/oauth/providers/grokcli`, `POST /api/oauth/authorize` + poll), whose refresh lifecycle is independent of the endpoint pin.

8. **Dashboard Sessions Are Stateless and Self-Verifying (Never Reintroduce a Session Map):**
   `auth.Manager` must never go back to keeping sessions in process memory. It used to hold a `sessions map[string]Session` in RAM, so on any horizontally scaled or ephemeral host (Railway with more than one replica, Vercel/Lambda cold starts, container restarts, zero-downtime instance swaps) the request carrying a valid token was routinely served by a process that had never seen it: `ValidateToken` returned false, `/api/auth/verify` answered 401, and `frontend/src/services/api.ts` cleared the stored token and redirected the operator to `#login` — seconds after signing in, because the dashboard polls `/api/telemetry` every 2 seconds. The 24-hour TTL was never the failure; the token was simply unrecognized by the process that received it.
   Sessions are now HMAC-signed tokens (`internal/security/auth/session_token.go`) whose claims are verified by recomputation, so every instance honors a token as long as it holds the same signing secret. The secret resolves from `$FIREFLY_SESSION_SECRET` first — the only source that survives a cold start on an ephemeral filesystem — then from `session_secret` in `configs/auth.json`.
   Revocation is generation-based, not record-based: `UpdatePassword` and `RevokeSession` advance the persisted `password_epoch`, which retires every token carrying an older `ep`. `RevokeSession` advances the generation only for a genuine session token, so an arbitrary bearer value cannot force a write (and a disk write) on every sign-out call. Sign-out is therefore dashboard-wide, which is the intended semantic for a single-operator console and what makes sign-out meaningful for tokens the server never stored; where no shared state exists, rotating `$FIREFLY_SESSION_SECRET` revokes fleet-wide, and the TTL is the hard bound.
   The static `adminToken` path stays exactly as it is: it is a **machine credential** for fetch/API callers (harvester, operator CRUD), never a dashboard session, and it must not be repurposed as a login shortcut. The token parser must fail closed on malformed, forged, expired, or superseded-generation input, with the tag compared via `hmac.Equal`.
   Regression coverage lives in `TestSessionToken_ValidAcrossInstances` (package level) and `TestAuthEndpoints_SessionHonoredByAnotherInstance` (HTTP level: login on one instance, authorized request on another).

9. **Model Identity Is Per-Upstream — Never Gate Registration On The Global Name List:**
   The catalog is keyed by the globally-unique `public_name` (`config.Build` rejects a duplicate), but the same provider model id (`gpt-4o`) legitimately exists on many upstreams and must be routable on each. The dashboard must therefore answer "is this already registered?" **per upstream**, never against the global catalog name list — doing so previously reported upstream B's `gpt-4o` as `REGISTERED` the moment upstream A registered its own, and both the Models tab and the upstream editor's "Add route" / "Add all routes" dead-ended the operator on *"Already registered"*.
   The single source of truth is `frontend/src/services/schema.ts`: `findRegisteredRoute(catalogModels, upstreamName, modelName)` (this upstream maps this id; a `public_name` match is accepted for legacy rows) and `uniquePublicName(modelName, upstreamName, catalogModels)`, which keeps `public_name` unique by namespacing under the upstream (`<upstream>--<model>`, deterministic, 128-char budget with the model part truncated before the upstream prefix) and only then appending a bounded numeric suffix. The Models page form refuses a cross-upstream overwrite (otherwise appending a same-named entry silently deletes another upstream's route), and `config.Build`'s `duplicate public_name` error names both mappings and suggests a namespaced name (`suggestNamespacedPublicName`).
   New code paths that add or check model routes must go through these helpers; re-introducing a raw `catalogNames.includes(...)` check is the regression this replaced.

10. **Self-Update Is Upstream-Only, Digest-Verified, and Refuses What It Cannot Do Safely:**
   `POST /api/update/apply` replaces the running binary and restarts the process, so it is a remote-code-execution primitive that must never accept a destination from anyone but a pinned, hard-coded source. Three rules are non-negotiable:
   - **The release source is Firefly's own public repository.** `selfupdate.DefaultRepo` (`dickymuliafiqri/firefly`) is fixed in code; there is no operator-configurable endpoint, no mirror, and no pre-release channel. `Client.validateAssetURL` additionally refuses any asset URL outside `github.com` / `objects.githubusercontent.com` / `github-releases.githubusercontent.com` unless a test explicitly relaxed it via `WithAPIBase`. Do not add a settings field for this.
   - **An install is verified or it does not happen.** The digest comes from the release's own `checksums.txt` and is compared before any byte is published (`binx.Download`'s `ExpectedSHA256`); a release that does not publish a digest for the exact asset is an error, never a warning. The extracted payload is magic-byte checked so the wrong archive entry cannot be installed, and Windows swaps by renaming the live `.exe` aside and restoring it on failure, so a failed update never leaves the host without an executable.
   - **A host that cannot update safely is told so, not half-updated.** `DetectEnvironment` decides once and the panel renders the reason: a container (ephemeral filesystem, root-owned `/usr/local/bin/firefly`, non-root process) is told to pull a new image instead, an unwritable install directory is refused, and `FIREFLY_DISABLE_SELF_UPDATE` (only `1/true/yes/on`) disables it. The reason is reported even when a newer release exists — the operator must still learn what they are behind.
   The apply path must stay single-flight (`ErrUpdateInProgress` → `409`), detached from the request context (`context.WithoutCancel` plus `supervisor.Guard`) so a tab navigation cannot abort a half-installed binary, and must ride the existing graceful shutdown rather than bypassing it: the restart cancels the root context exactly as a signal does, so in-flight SSE streams drain to `ShutdownGrace` and only then does `selfupdate.Relaunch` run.

11. **A WARP Session Teardown Must Never Race The Packet Handoff:**
   `internal/transport/warp/netstack.go` vendors the TUN half of `golang.zx2c4.com/wireguard/tun/netstack` and must never be replaced by the upstream package again. Upstream's `netTun` hands every outbound packet to the WireGuard reader over an **unbuffered** channel (`tun.go:166`, `tun.incomingPacket <- view`) that `netTun.Close()` closes underneath it, and `Device.Close()` closes the tun *before* it stops the goroutines that write into it (`device.go:381` then `:394`). A session teardown — a rotation tick, a `429`-driven `evictSession`, a grace-expired `drainSession`, or shutdown — therefore lands on a parked sender as soon as the tunnel is actually carrying traffic, and the result is `panic: send on closed channel` raised on a netstack goroutine: `supervisor` cannot recover it (it is not a goroutine Firefly started), so the whole gateway and every in-flight SSE stream die, which is what an operator saw as unexplained restarts whenever two or more clients shared a WARP-egress upstream. The same handoff deadlocks `Close` itself once the tun reader is gone (`stack.Close()` -> `endpoint.Abort()` -> RST -> handoff with nobody left to serve it), and `Session.Close()` has no timeout, so `Manager.Close()`'s `drainWG.Wait()` hung graceful shutdown forever.
   The local `netTun` keeps the upstream dialling and DNS behaviour and changes only the teardown: `incomingPacket` is buffered, every handoff is a `select` against a `done` channel that `Close` closes **first** (a sender that can no longer be served releases its view), `incomingPacket` is never closed (making "send on closed channel" unrepresentable), `Close` is idempotent via `sync.Once`, and views are released after `Read` (upstream leaks one chunk per packet). Regression coverage lives in `internal/transport/warp/netstack_test.go` (`TestNetTunTeardownUnderTrafficIsPanicFree`, `TestNetTunTeardownWithoutReaderReturns`, `TestNetTunCloseIsIdempotent`, `TestNetTunClosedDeviceFailsClosed`, `TestNetTunResolvesNumericHost`) and needs no Cloudflare account or network — a panic there crashes the test binary, so a green run *is* the assertion. Do not "simplify" `Session.Close()` back to closing the stack while callers may still hold dialled connections, and do not reintroduce the upstream import to save the vendored file.

12. **A Combo Member Failover Must Never Outlive Its Commit Point:**
   A combo whose strategy is `failover` fails over at request time, one top-level member at a time, and the decision is bound by four rules that cannot be relaxed independently:
   - **The unit is the top-level member of the requested combo, never a nested one.** For `a=[a1,a2]`, `b=[b1,b2]`, `c=[a,b]`, one client request may contact `a1` and then `b1`; it must never touch `a2`. Re-resolving the graph after excluding exactly `domain.Target.ComboMember` (stamped at depth 0 by `snapshot.resolveLeaf`) is what enforces this, so a nested member is still skipped at *resolve* time by the pre-existing breaker/quota skip — that is free, whereas contacting it would silently double the request's provider cost. The budget is `domain.MaxComboFailoverAttempts` (3) for a combo and exactly 1 for a direct model, which is why the non-combo path is byte-for-byte the single pass it always was.
   - **A retry is only allowed while no byte has reached the client.** `internal/server/combo_writer.go`'s `comboAttemptWriter` buffers every response until it commits, and it commits only on a status `< 400` (`WriteHeader`) or the first `Write`/`Flush` of one. A committed response is never retried — retrying would splice two responses into one stream. This is also what keeps SSE latency unchanged: a `200` commits on the first frame, so nothing is held back.
   - **The retry verdict reads the attempt writer's status, not the adapter's error.** `openai.Adapter.Forward` relays an upstream error body to the writer and returns `nil`, so a gate keyed on `err != nil` would never fire for the most common failure. `retryableAcrossMembers(err, status, header, ctx)` therefore takes the recorded status as its primary signal: retry on transport failures (status `0`), the TTFB watchdog, `5xx`, `401`/`402`/`403`/`404`, `ErrCircuitOpen`, and `429` only when `Retry-After` is absent or longer than the client's remaining budget; never on `context.Canceled`, a committed response, or a request-shaped `4xx` (`400`/`409`/`413`/`422`).
   - **The TTFB watchdog is not a context deadline.** `comboAttemptTTFB` (20 s) cancels the attempt only while `!Committed()`, so a healthy long stream is never cut; a `context.WithTimeout` here would violate §1.1. Because its cancellation reaches the adapter as `context.Canceled`, the outcome carries `ttfbTimeout` separately and the loop retries on it — otherwise a hung member would look like an abandoned client and the combo would give up.
   Server-side execution lives in `internal/server/combo_attempt.go` (`comboAttemptContext.forward` / `.settle`) and the loop in `forwardEndpoint`: per-attempt state that must be released between members (`AcquireKeySlot`/`AcquireKeySlotLenient`, key in-flight counters, the prompt guard, the body reset from `origBody`) belongs to the attempt, while request-scoped state (the tenant ticket, the request buffer, `capture.Finish`) stays outside. The next member is resolved **before** `Discard()`, so a request whose remaining members are all unusable still returns the current attempt's real response instead of an envelope synthesized from a `nil` error. Usage, cost and the tenant spend are accounted only for the delivered attempt; each discarded attempt still gets its own console row (`attemptLogID` appends `#<n>`, because `LiveLogHub.Publish` upserts by ID) with `attempt` and the final row's `fallbackFrom`, which `frontend/src/pages/ConsolePage.tsx` renders and dims. A retry is not started while the host is draining (`RouterDeps.Draining`) or when less than `comboAttemptMinRunway` of the client's deadline remains. Regression coverage is `internal/server/combo_failover_test.go` and `internal/domain/snapshot_test.go`.

---

## 2. Package Map

| Package | Path | Primary Responsibilities |
| :--- | :--- | :--- |
| `main` | `cmd/firefly/main.go` | CLI entrypoint, flag parsing, OS signal coordinator, data and admin HTTP servers, adapter registration, graceful shutdown orchestration. |
| `loadtest` | `cmd/loadtest/` | Standalone CLI load tester, in-process mock server, and 100/1,000 concurrency low/medium/heavy synchronized benchmark runner. |
| `domain` | `internal/domain/` | Core domain models: `CatalogSnapshot`, `Tenant`, `Upstream`, `Model`, `Combo`, `KeyRing`, `KeySlot`, `Target`. Pure data structures without side-effects. A `Combo.Models` entry is a concrete model public name **or another combo's name**, so routing policies compose instead of being duplicated: `ResolveTargetWithCandidates` walks the graph recursively (`resolveMember` → `resolveComboMembers` → `resolveLeaf`), each level applying its own `Strategy`, a disabled nested combo being skipped rather than fatal, and `resolveState` carrying the shared clock, the breaker filter, the account-level candidate veto, and the `hadExhaustedKey`/`quotaVetoed` classification down every level so a nested level reports the same honest failure as a flat one. `MaxComboDepth` (16) plus a `path` stack guard recursion even for a hand-built snapshot, since `config.Build` is not the only producer. `ResolveTargetExcluding(tenant, name, exclude, canUseUpstream, canUseCandidate)` is the combo-failover entry point: it skips each excluded top-level member, stamps `Target.ComboMember` with the depth-0 member name that produced the target, and `ResolveTargetWithCandidates` is the same call with a nil exclusion set (§1.12). `MaxComboFailoverAttempts` (3) bounds how many top-level members one client request may contact. `ResolveMemberCandidates(name)` flattens the graph to concrete model names for callers that need leaves rather than the routing tree (`comboContextLength`, the fallback log's `from_upstream`, the trace's skipped-candidate capture). `Upstream.AlwaysAvailable` pins an upstream open (see §1.2): `KeySlot.IsAvailableLenient` and `KeyRing.SelectKeyLenient` keep a cooling/revoked slot selectable while still honoring `MaxConcurrent`, and the snapshot resolver's `selectSlotFor`/`slotAvailableFor` skip both the exhaustion error and the breaker/quota vetoes for a pinned upstream. |
| `ports` | `internal/ports/` | Go interface contracts: `UpstreamAdapter`, `TenantStore`, `UsageRecorder`, `AdapterRegistry`, `ForwardRequest`. |
| `server` | `internal/server/` | HTTP server construction, Go 1.22+ `http.ServeMux` routing, middleware chain assembly, shared forward handler (`forwardEndpoint`), drain guard. `combo_attempt.go` holds the combo member failover attempt (`comboAttemptContext.forward`/`.settle`, `retryableAcrossMembers`, `attemptLogID`, the `comboAttemptTTFB` first-byte watchdog) and `combo_writer.go` the `comboAttemptWriter` that buffers a response until it commits, which is what makes a pre-commit retry possible without ever splicing two responses together (§1.12). `RouterDeps.Draining` lets the attempt loop refuse to open another upstream connection during graceful shutdown. Admin surfaces live here too: `/api/providers*` + `/api/keys/{id}` operator CRUD (`providers_admin.go`) and the single catalog-file writer (`catalog_files.go`). Machine callers (the external harvester) use that same CRUD with the admin token. |
| `config` | `internal/config/` | JSON configuration loader (`upstreams.json`, `models.json`, `tenants.json`, `combos.json`, `tunnel.json`) with strict schema validation and keyless free tier auto-provisioning. `UpstreamDTO.AlwaysAvailable` is the tri-state operator switch (JSON `always_available`, absent = let the default decide) and `config.Build` resolves it once per upstream as `pickBool(d.AlwaysAvailable, freePublicSlot)` — on only for the keyless OpenCode free tier whose credential is the literal string `public` (see §1.2). Combo member validation is two-phase for exactly this reason: `translateCombo` only checks the entry itself (name regex, non-empty members, strategy), then `validateComboGraph` runs once over the fully-built map so a member may reference a combo declared later in the file; it rejects an unknown member, a self-reference, a cycle of any length, and nesting deeper than `domain.MaxComboDepth`, all with a `combos[<name>].models[<i>]` field path. `tunnel.go` round-trips the Cloudflare Tunnel ingress config: `SaveTunnel` writes atomically (temp file + `rename`) and switches to the owner-only `SecretFileMode` (`0600`) whenever the payload carries a token, while `LoadTunnel` strict-decodes the file, normalizes the mode through `TunnelDTO.NormalizeMode`, and treats a missing file as "unset" so upgrades stay backward compatible. Model DTO validation lives here too, so every cap is enforced in one place (`ModelDTO.SystemPrompt` is trimmed and rejected above `domain.MaxModelSystemPromptChars`, ~32,000 tokens — the global guard keeps its own smaller `domain.MaxSystemPromptChars` bound). |
| `registry` | `internal/registry/` | Thread-safe catalog snapshot store backed by `atomic.Pointer[domain.CatalogSnapshot]`. Zero-downtime hot-swap configuration reloads. |
| `limits` | `internal/limits/` | Token-bucket rate limiters (`golang.org/x/time/rate`) per tenant, and CAS atomic concurrency gates per-credential/keyslot. `AcquireKeySlotLenient` is the gate for an upstream with the `always_available` pin: it skips the revoked/cooldown re-check (the resolver already chose the key deliberately) while still enforcing RPS and `MaxConcurrent`. |
| `tokensaver` | `internal/tokensaver/` | Token Saver optimization suite: tool output compression (RTK - ANSI stripping, log deduplication, git diff compacting, head/tail truncation), brevity prompt injection (Caveman), minimal code bias (Ponytail), and conversation middle context pruning (Headroom). Also hosts the operator System Prompt Guard (`guard.go`, `InjectSystemPrompt`): appends the `token_saver.system_prompt` directive to the tail of every chat request's system block (idempotent, independent of the master switch, capped at `domain.MaxSystemPromptChars`) so third-party proxy-inserted promotional prompts are overridden. Standalone compression via `POST /v1/compress`. The same `InjectSystemPrompt` helper also applies a model route's own `system_prompt` (`domain.ModelEntry.SystemPrompt`, capped at `domain.MaxModelSystemPromptChars` ≈ 32,000 tokens because it only rides that route's traffic, resolved onto `domain.Target` by `ResolveTargetWithCandidates`) immediately **before** the global guard in `server.forwardEndpoint`, so the operator's global directive keeps the final word in the system block. Chat requests report their rewrite to the trace recorder as `trace.StageTokenSaver` — emitted only when a pass actually changed the body — which is what the Visualizer Line canvas draws as the rewrite hop. |
| `watch` | `internal/watch/` | File watcher combining `fsnotify`, periodic polling, and SIGHUP signals for atomic configuration hot-reloading with quiet-window debounce coalescing. |
| `reqid` | `internal/reqid/` | Leaf package managing context-bound request identifiers without external dependencies. |
| `binx` | `internal/binx/` | Global binary management utilities: platform-specific executable naming (`ExecutableName`), fallback directory resolution (`DefaultDir`), binary resolution (`Find` across PATH, home, local paths, and custom directories), archive extraction (`ExtractTarGz`, `ExtractZip`), and atomic HTTP binary downloading (`Download`). `Download` is verify-then-publish: the body streams to `<dest>.download` while being hashed, `ExpectedSHA256` (mandatory for a checked install) is compared with `strings.EqualFold`, `Archive` (`""` / `tar.gz` / `zip` — an enum, so the invalid "both" state is unrepresentable) decides whether the staged bytes are a raw executable or an archive to extract, and only then is the destination replaced. `Progress func(written, total int64)` (throttled to one callback per 100 ms, with a final callback so a bar can reach 100%) lets a caller render the transfer. A failure at any step leaves the destination untouched and removes the staging file. |
| `selfupdate` | `internal/selfupdate/` | Self-update engine behind `Settings → Update`. `Client` resolves the newest release from the public GitHub Releases API of Firefly's own repository (`DefaultRepo`, cached for `DefaultTTL` = 15 min because unauthenticated GitHub allows 60 calls/hour/IP, revalidated with `If-None-Match`, recalling the stale release on failure); `AssetName(tag, goos, goarch)` maps the running platform onto the archive the release pipeline publishes; `ParseChecksums` reads the release's own `checksums.txt` and an install is **refused** when the digest for that exact asset is absent. `Installer.Install` verifies the digest, magic-byte checks the payload (`ELF`/`Mach-O`/`PE`), and publishes over the running binary (on Windows renaming the live `.exe` aside first, restoring it if the swap fails). `DetectEnvironment` reports once whether this host may self-update at all and why not (container, unwritable install directory, `FIREFLY_DISABLE_SELF_UPDATE`), `CleanupStale` removes the Windows backup/staging files left by a previous run, and `Relaunch` is supervisor-aware (`syscall.Exec` on Unix keeps the PID and stdio, a detached child on Windows, and a Windows service simply exits so the SCM restarts it). |
| `httpx` | `internal/transport/httpx/` | Middleware pipeline: `RequestID`, `Metrics`, `Recover`, `Logging`, `GlobalLimiter` (admission semaphore), `Auth`, context utilities, `IsNil`. |
| `supervisor` | `internal/supervisor/` | Process-wide background-worker watchdog. `Go` runs a long-lived loop and restarts it after a panic with exponential backoff (`Policy{MinBackoff, MaxBackoff, ResetAfter, MaxRestarts}`, defaults 1s → 1m, unlimited); a normal return is a deliberate stop and is never restarted, a cancel during backoff does not count as a restart, and `MaxRestarts` exhaustion disables the worker while the process stays up. `Guard` is the deferred one-shot form for request-scoped goroutines (records + logs, never retries). Both report the panicking function and `file:line` via `PanicLocation` (parsed from `debug.Stack()`), log the full stack, and feed `Observer` (`WorkerPanic`/`WorkerRestart`, satisfied structurally by `*metrics.Metrics` — hence no import cycle). `Snapshot()` powers the admin-only `workers` array on `GET /api/telemetry`. |
| `upstream` | `internal/transport/upstream/` | Outbound HTTP client pool (`upstream.Pool`), Circuit Breaker (`Breaker`), KeyRing selection & 429/401 cooldown handler, key error policy (`HandleKeyOutcome` with granular per-status `KeyErrorRule` support), multi-protocol active health checker (`HealthChecker` with host reachability fallback and probe key error policy routing), and the shared post-attempt decision engine (`ProcessAttemptOutcome` in `attempt.go`) that centralizes breaker classification, key failover, and metrics for every adapter. Also houses centralized OpenCode ID generation and session utilities (`health_opencode.go`). The `always_available` pin is enforced here too: `HandleKeyOutcome` short-circuits before any cooldown/deactivate/delete action, `AllowUpstream` is the breaker guard adapters and the health prober call instead of `Breaker.Allow` directly, `SelectKeyForUpstream` is the one selector both the resolver's failover path and the transport retry use, and `HealthChecker.reportOutcome` skips the failure report for a pinned upstream. |
| `warp` | `internal/transport/warp/` | Embedded Cloudflare WARP and Egress Proxy Engine. Implements zero-privilege userspace WireGuard via `golang.zx2c4.com/wireguard` on a **vendored** userspace tun (`internal/transport/warp/netstack.go`, GVisor TCP/IP) rather than upstream `tun/netstack` — see §1.11: upstream hands packets to the WireGuard reader over an unbuffered channel it closes during teardown, which panics `send on closed channel` on a goroutine `supervisor` cannot recover and deadlocks `Close` when the reader is gone. Dynamic device registration with Cloudflare edge (`https://api.cloudflareclient.com`), SOCKS5/HTTP egress routing, singleflight-coalesced lock-free session rotation, eager cold-start tunnel warm-up (`WarmUp`, called by `main` so `/api/warp/status` reports a live session from boot instead of after the first rotation tick), periodic background auto-rotation scheduler (`StartAutoRotation`, `-warp-rotate-interval`), and non-disruptive session drain. Dials round-robin across a pool of concurrent sessions that grows one slot per rotation tick up to the configured pool size (default 25, settable from the Warp page within `warp.MinPoolSize`–`warp.MaxPoolSize` = 1–64 and persisted in `warp.json`) and then retires the oldest slot per tick, so the fleet is never registered in a burst that trips Cloudflare 429s; `Status` exposes the pool (`pool_size`, `pool_size_min`, `pool_size_max`, `active_sessions`, `egress_ips`) and a dedicated **Proxies → Warp** dashboard page renders it (`frontend/src/pages/WarpPage.tsx`), including the **Pool settings** card that writes the ceiling through `POST /api/warp/pool-size` (admin-guarded, rejected with 400 outside the window, persisted before it is applied). |
| `openai` | `internal/adapter/openai/` | OpenAI wire-compatible adapter, SSE streaming relay engine (`RelaySSE`), stream idle watchdog, transparent gzip/deflate response decompression (`decodeResponseBody`), OpenAI error formatting (`WriteError`), and a configurable output-token default/floor policy (`DefaultMaxTokens`/`MinMaxTokens`, `applyMaxTokensPolicy`) that gives reasoning models enough completion budget without breaking transparent pass-through (both `0` = disabled). |
| `tunnel` | `internal/transport/tunnel/` | Embedded Cloudflare Tunnel (cloudflared) Ingress Engine. Orchestrates managed child process lifecycle tied to root context, extracts public trycloudflare URLs or operates persistent named tunnels via tokens, and provides real-time API status via `GET /api/tunnel/status`. The effective mode/token are persisted through `config.SaveTunnel` on every dashboard toggle — a disable or a switch to quick deliberately keeps the stored token so the next named enable reuses it — and `main` re-loads them with **flag > env (`FIREFLY_TUNNEL*`) > file** precedence, logging and ignoring a malformed `tunnel.json` instead of aborting boot. Status never exposes the credential: it reports `token_configured` (`Manager.tokenConfigured`, an atomic so `Status` never races `Start`). The dashboard surfaces the mode as a live **Quick | Named** switch in the card body (`frontend/src/pages/SettingsPage.tsx`): choosing the other mode while the tunnel runs reconnects the ingress in place because `Start` already stops the previous `cloudflared` process, a switch to `named` with no stored token and nothing pasted reveals the token field client-side instead of round-tripping a `400 token is required`, and a failed reconnect reverts the switch to the mode the server actually accepted. The token field lives in an always-reachable drawer behind an explicit **Apply & Reconnect** / **Save & Enable** action, so a credential can be rotated without stopping the tunnel first. |

| `anthropic` | `internal/adapter/anthropic/` | Anthropic Claude Messages adapter (`/v1/messages`), bi-directional schema translation for payloads and SSE chunks. |
| `antigravity` | `internal/adapter/antigravity/` | Google Antigravity Cloud Code adapter, translating OpenAI requests to Google Cloud Code internal protobuf/JSON protocols with authentic Google Cloud companion project ID binding and non-blocking OAuth onboarding. Inference requests present the Cloud Code identity headers (`X-Goog-Api-Client`, `Client-Metadata`) the probe already sends. Failure classification is explicit so none of it masquerades as a host outage: an unresolvable credential is reported as a synthetic `401` (Layer 1, failover-eligible) and a 2xx body the translator cannot parse as a committed `502` carrying the reason, so neither trips the breaker or the key's consecutive-error counter; `server.writeUpstreamFailure` maps the bare `upstream.ErrCircuitOpen` sentinel every adapter returns to `503`, never the generic `502`. |
| `cline` | `internal/adapter/cline/` | Cline OAuth adapter, request rewriting with `HTTP-Referer`/`X-Title` headers, envelope unwrapping, and SSE streaming relay. |
| `codebuddy` | `internal/adapter/codebuddy/` | CodeBuddy (CN & Intl) adapter supporting device authorization flows, request forwarding, and SSE relays. |
| `grok` | `internal/adapter/grok/` | Grok CLI / Grok Build adapter (`grok-cli` protocol) for the xAI Grok CLI inference API (`cli-chat-proxy.grok.com/v1/responses`, OpenAI Responses API). Authenticates with an xAI OAuth bearer token — either harvested into the key ring as `KeySlot.Secret` or resolved from a native OAuth connection (`oauth:<id>`, onboarded via the `grokcli` provider and refreshed proactively by the background `Refresher`). Translates OpenAI Chat Completions → Responses `input`, sends the `x-grok-*` client fingerprint headers, and translates the Responses-API SSE stream back to OpenAI SSE/JSON. Recognizes `grok-build` plus the `grok-4.5`/`grok-4.6`/`grok-4.7` families with synthesized `-low`/`-medium`/`-high` effort variants; unknown ids route verbatim without `reasoning.effort` (a family that may reject the field is never sent one). Credential errors (401/403/429) stay in Layer 1 (cooldown/failover) and never trip the breaker. Base URL is pinned in `domain.OAuthManagedBaseURL`. |
| `opencode` | `internal/adapter/opencode/` | OpenCode adapter registered under two separately selected protocols: `opencode` (Zen endpoint pinned to `https://opencode.ai/zen/v1`, `Bearer public` only when no credential is configured — a configured API key is sent instead so non-free models on that endpoint work — with the `desktop` client fingerprint and global project ID) and `opencode-go` (paid subscription, pinned to `https://opencode.ai/zen/go/v1`, requires a configured API key and fails closed without one). The operator chooses the tier explicitly — a credential never moves an upstream between the two, and no rewrite remains in the adapter, probe, or health checker. Only the keyless Zen tier defaults `always_available` on: its "key" is the literal string `public` and its allowance follows the caller's egress IP, so a `429` from it describes the network rather than the credential and must never cool the key or open the breaker (see §1.2). Dispatches three-route traffic: `/responses` for `muse-*`, `grok-*`, `gpt-5.6-luna` with Chat $\rightarrow$ Responses payload translation, multi-turn conversation support with `output_text` for assistant turns, full Cline tool-calling compatibility via sequential 0-based delta streaming and `finish_reason: "tool_calls"`; `/messages` for `union-alpha` via bidirectional Anthropic translation; and `/chat/completions` for standard models (`mimo-v2.6-flash-free`) with tool schema sanitization, mandatory `bash`/`read` verification tool presence (`EnforceFreeSessionPayload`), and OpenAI SSE relay. Enforces official client fingerprint headers (`x-opencode-client: desktop`, `anthropic-version: 2023-06-01`, `User-Agent: opencode/1.18.31 ...`), reasoning effort normalization (`ultra` $\rightarrow$ `max`, `summary: "auto"`), and session/request isolation via canonical 30-char Base62 IDs (`x-opencode-session: ses_<descending_id>`, `x-opencode-request: msg_<id>`). The `reasoning` field is sanitized into the single object shape OpenCode validates (`NormalizeReasoning`, shared by the Chat and Responses routes), and because the free tier also refuses a *well-formed* field with `400 [invalid_reasoning]` on an intermittent attempt — and a model whose schema declares no reasoning member at all (`glm-*`) refuses it outright with `400 [unknown_parameter] … json: unknown field "reasoning"` — a response carrying either marker triggers exactly one retry of the same request with `reasoning`/`reasoning_effort` stripped (`StripReasoning`); no other `400` is ever retried, and a `400` is refused before generation so the second attempt bills nothing. |
| `auth` | `internal/security/auth/` | Dashboard credential vault (salted SHA-256 hash + salt in `auth.json`), **stateless** HMAC-signed session tokens (`session_token.go`), and tenant key verification. `Authenticate` verifies the master password (or the static admin token) and mints a self-verifying token `ff_sess_<base64url(payload)>.<base64url(tag)>` carrying `sub`/`iat`/`exp`/`jti`/`ep`; `ValidateToken` recomputes the tag (`hmac.Equal`, constant time) and checks expiry plus the credential generation, so any instance holding the same signing secret honors it with **no shared memory**. The signing secret resolves from `$FIREFLY_SESSION_SECRET` first, then `session_secret` in `auth.json`, and `password_epoch` retires every earlier token on sign-out or password change. The static `adminToken` (machine credential) is a separate path that bypasses sessions entirely. |
| `oauth` | `internal/security/oauth/` | Third-party AI OAuth manager, token refresh lifecycle, encrypted JSON credential vault (`oauth.json`), and provider implementations (`providers/antigravity`, `providers/cline`, `providers/codebuddy`, `providers/grokcli`). The `grokcli` provider runs the xAI RFC 8628 device flow (`auth.x.ai`) and rotates refresh tokens; it plugs into the existing `Refresher`/`TokenSource` lifecycle, so `oauth:<id>` grok-cli credentials refresh proactively like every other provider. |
| `logging` | `internal/observability/logging/` | Structured `slog.Logger` wrapper with custom `RedactHandler` for automatic token and credential header masking. |
| `metrics` | `internal/observability/metrics/` | Isolated Prometheus registry exposing latencies, in-flight gauges, cooldown counters, and circuit breaker states. |
| `resmon` | `internal/observability/resmon/` | Lazy host/process resource sampler powering the dashboard htop-style resource monitor (`resource_monitor` on `GET /api/telemetry`, admin only): CPU % aggregate + per logical core, memory/swap, network throughput, goroutines, Go heap, process RSS/CPU via gopsutil. `Sample()` computes rates as deltas between consecutive telemetry polls — no background goroutine; windows staler than 15s are re-primed instead of averaged. |
| `usage` | `internal/observability/usage/` | Usage recorder and token ledger for metering inference traffic. |
| `turso` | `internal/storage/turso/` | Optional Turso/libSQL backing store: catalog + settings persistence (`SaveSettings`/`LoadSettings`), the provider/key CRUD store (`provider_store.go`), periodic syncer, and the usage flusher that persists key lifecycle actions. Deletes are gated by authoritative `manage_*` flags so a partial/stale save never wipes the catalog. The `upstreams.always_available` column is nullable and must stay that way (NULL = "let `config.Build` decide", `0` = an explicit operator decision to keep closing the upstream); `LoadSettings` returns a nil pointer for NULL, and a save/load round trip may never turn NULL into `0`. **Invariant:** before an authoritative sweep runs, `SaveSettings` must mark *every* identity a surviving row is indexed under as active — for tenants that means the payload key **and** the `key_hash` derived from a plaintext `sk-gw-…` key, not just whichever field the payload happened to carry — otherwise an update is followed by a self-inflicted delete in the same transaction (see CHANGELOG 1.24.1). Coordinated via `Client.Lock`/`RLock` with single-connection pooling, exponential busy backoff, and self-healing rollback to prevent stale transaction deadlocks. |
| `analytics` | `internal/storage/analytics/` | Persistent disk store for request execution logs, token ledger metrics, and manual/automatic circuit breaker overrides. |

> **Per-upstream health cadence:** `domain.Upstream.HealthCheckIntervalMs` (JSON `health_check_interval_ms`, dashboard: Upstreams → Resilience) defaults to 5 minutes in `config.Build`; an explicit `0` opts that upstream out of background probing, while `-health-check-interval` / `FIREFLY_HEALTH_CHECK_INTERVAL` stays the master on/off switch. `HealthChecker.Run` keeps one deadline per upstream behind a single supervised timer and re-reads the snapshot at most 15 seconds later, so a hot reload shortening an interval takes effect without a restart. A newly seen upstream is probed immediately, then only on its own cadence.

---

## 3. End-to-End Request Flow Diagram

```
[HTTP Client]
    │
    ▼ 1. Incoming Connection
[Drain Guard (server.Server)] ──(If Server Is Shutting Down)──► HTTP 503 Service Unavailable
    │
    ▼ 2. Global Middleware Pipeline (httpx)
    ├── RequestIDMiddleware      : Generate UUIDv4 / extract X-Request-ID -> Context
    ├── MetricsMiddleware        : Record total requests, status codes, & duration
    ├── RecoverMiddleware        : Catch panics, log stack trace, return HTTP 500 JSON
    ├── LoggingMiddleware        : Output structured JSON logs with secret masking
    └── GlobalLimiter (Admission): Server-wide in-flight semaphore (Default 1,500 slots).
                                   If full, queues up to 1.5s. If timeout -> HTTP 429
    │
    ▼ 3. Routing (http.ServeMux - Go 1.22+)
    ├── GET  /healthz             : Bypass admission & auth -> HTTP 200 "ok"
    ├── GET  /api/docs{,/admin}   : Interactive OpenAPI 3.1 reference docs
    ├── GET  /api/openapi*.yaml   : OpenAPI 3.1 specs with build version stamping
    ├── CRUD /api/tenants{,/{name}}: Admin tenant management CRUD
    ├── GET  /api/update/status  : Admin-only self-update status (running version,
    │                               newest upstream release, own-platform asset,
    │                               environment verdict, live install progress)
    ├── POST /api/update/apply   : Admin-only, single-flight, detached from the
    │                               request context: verify + install + restart (202)
    ├── CRUD /api/providers{,/{id}}: Admin provider catalog CRUD (create/update/delete, operator-token only)
    ├── GET  /api/providers/{id}/keys : Hint-only key listing (`api_key_hint`, never the raw secret)
    ├── POST /api/providers/{id}/keys : Batch key upsert; `PATCH /api/keys/{id}` rotates a secret
    │                                   in place preserving the row `id` (refs stay stable)
    ├── GET  /v1/models           : AuthMiddleware -> Filter catalog by tenant access -> JSON
    ├── GET  /v1/models/{id}      : AuthMiddleware -> Check model access -> JSON / 404
    └── POST /v1/chat/completions : Protected Handler (Auth -> Admission -> forwardEndpoint)
        POST /v1/completions
        POST /v1/embeddings
        POST /v1/compress
    │
    ▼ 4. Route Protection Middleware (deps.protected)
    ├── AuthMiddleware            : Validate `Authorization: Bearer sk-gw-...`. Lookup tenant.
    │                               If invalid -> HTTP 401 Unauthorized JSON
    └── AdmissionMiddleware       : Verify tenant RPS token bucket & in-flight limits.
                                    If tenant overlimit -> HTTP 429 (Retry-After: 1)
    │
    ▼ 5. Forward Handler Execution (server.forwardEndpoint)
    ├── Fast-fail Size Check      : Reject if Content-Length > 32 MB -> HTTP 413
    ├── Buffer Pooling            : Borrow `bytes.Buffer` from `requestBufferPool` (sync.Pool)
    │                               Read body up to 32 MB via `io.LimitReader`
    ├── Fast Decode Routing Field : Zero-alloc extract `model` & `stream` via gjson.
    │                               Validate `model != ""` -> If empty HTTP 400
    ├── Target & Model Resolution : Snapshot resolves model (`ResolveTargetExcluding`, so a
    │                               retried combo skips the members already tried):
    │                               - If Virtual Combo: load balance across members (least_inflight, round_robin, failover).
    │                                 A member may itself be a combo: the graph is walked recursively
    │                                 (`resolveMember`), each level keeping its own strategy, with an
    │                                 independent cycle/depth guard (`domain.MaxComboDepth` = 16).
    │                               - If Direct Model: map directly to target Upstream & KeySlot.
    │                               Check Circuit Breaker status (`Breakers.Allow(name)`).
    │                               If primary breaker open, route to candidate fallback.
    ├── Combo Attempt Budget      : A combo may spend up to `domain.MaxComboFailoverAttempts` (3)
    │                               top-level members; a direct model exactly 1. Steps 5-7 below run
    │                               per attempt against a `comboAttemptWriter`, which buffers until
    │                               it commits. A pre-commit failure (transport, TTFB watchdog, 5xx,
    │                               401/402/403/404, long 429) discards the buffer, stamps the console
    │                               row, and re-resolves the next top-level member — never after a
    │                               commit, never for `context.Canceled` or a request-shaped 4xx (§1.12).
    ├── KeyRing Key Selection     : Select best KeySlot (LeastInflight or RoundRobin)
    │                               excluding keys in cooldown (429) or revoked (401).
    │                               If all keys cooldown -> HTTP 429 (Retry-After: 1)
    ├── Credential In-Flight Gate : `deps.Limiter.AcquireKeySlot()` acquires key concurrency ticket.
    │                               If key limit reached -> HTTP 429
    ├── Token Saver Rewrite       : Chat only (`upstreamPath == "/chat/completions"`). The operator
    │                               System Prompt Guard (`tokensaver.InjectSystemPrompt`) runs
    │                               first, then `tokensaver.Process` (RTK/Caveman/Ponytail/Headroom)
    │                               rewrites the body before the adapter reads it, and
    │                               `trace.StageTokenSaver` is recorded *only* when a pass really
    │                               changed the body — absence is the pass-through signal the
    │                               Visualizer Line canvas reads. `tokensIn` is then re-estimated
    │                               from the rewritten body.
    │
    ▼ 6. Upstream Adapter Execution (ports.UpstreamAdapter)
    ├── Protocol Lookup           : Select adapter (`openai` or `anthropic`)
    ├── Header & Body Prep        : Strip hop-by-hop, client auth, and Accept-Encoding headers
    │                               (so the transport negotiates encoding and gzip/deflate
    │                               responses are transparently decompressed, never relayed raw).
    │                               Inject secret upstream API key (`KeySlot.Ref`).
    │                               Rewrite public model name to upstream private name.
    │                               (On Anthropic: convert OpenAI schema to Anthropic Messages).
    ├── Outbound HTTP Call        : Borrow persistent `http.Client` from `upstream.Pool`.
    │                               Execute HTTP POST with client context.
    │
    ▼ 7. Upstream Response Handling
    ├── Case 1: Upstream 429      : KeyRing sets dynamic cooldown via `Retry-After` header.
    │                               Failover instantly to next available key in KeyRing!
    ├── Case 2: Upstream 401      : KeyRing marks key permanently revoked (`MarkRevoked`).
    ├── Case 3: Upstream 5xx/Err  : Report failure to Circuit Breaker (`breaker.Report(ok=false)`).
    │                               Retry fallback if zero response bytes sent to client.
    └── Case 4: Upstream Success (200 OK)
        ├── Non-Streaming Body    : Buffer JSON response -> Write to ResponseWriter
        └── Streaming SSE Body    : Activate `openai.RelaySSE()`:
                                    - Set headers: `text/event-stream`, `Cache-Control: no-cache`
                                    - Attach `StreamWatchdog` (idle gap timeout & client abort)
                                    - Read line-by-line using buffer from `readerPool`
                                    - Call `flusher.Flush()` immediately after each event
                                    - Recycle buffer back to pool upon stream completion
    │
    ▼ 8. Request Completion & Teardown
    ├── Release Credential Slot   : Release key concurrency ticket (`releaseCred()`)
    ├── Release Tenant Slot       : Release tenant in-flight ticket (`releaseTenant()`)
    ├── Record Usage & Metrics    : Record token/request usage to `UsageRecorder` & Prometheus
    └── Release Buffer            : Reset and return `bytes.Buffer` to `requestBufferPool`
```

---

## 4. Connection Architecture & Upstream Components

### 4.1. Client Pool Management (`upstream.Pool`)
Outbound HTTP connections to upstream AI providers carry substantial TLS and TCP handshake overhead.
- Firefly maintains **one singleton `*http.Client` per upstream configuration**, cached indefinitely in `upstream.Pool`.
- Configured with high-concurrency transport tuning:
  ```go
  MaxIdleConns:          2000,
  MaxIdleConnsPerHost:   1000,
  MaxConnsPerHost:       1500,
  IdleConnTimeout:       90 * time.Second,
  ForceAttemptHTTP2:     true,
  ResponseHeaderTimeout: 30 * time.Second, // Timeout to first byte (TTFB)
  ```
- **Important Note:** `http.Client.Timeout` **is not set** (remains 0) so long-lived SSE streaming inference connections are never cut off mid-generation.
- `CheckRedirect` returns `http.ErrUseLastResponse` because AI API endpoints should never issue redirects; redirects indicate misconfiguration and must not be followed silently.

### 4.2. 2-Layer Resilience Architecture

1. **Layer 1 — `upstream.KeyRing` (429 & 401 Handling):**
   - Supports multiple keys per upstream using `round_robin` or `least_inflight` rotation strategies.
   - **Dynamic Cooldown:** When an upstream returns `429 Too Many Requests`, cooldown duration is parsed from the `Retry-After` header (RFC 7231 / integer seconds, default 30s, max 5m) and recorded via `MarkCooldownAt(nowNano)`.
   - Keys under cooldown are bypassed in a lock-free manner without lock contention.
   - If an upstream returns `401 Unauthorized`, the key is marked permanently revoked (`MarkRevoked`) until the next configuration reload.
   - **Automated Threshold Key Removal from KeyRing:** When a key crosses the consecutive-error threshold (`KeyErrorThreshold` or a matching `KeyErrorRule`) and executes a terminal action (`delete` or `deactivate`), the key is not only persisted to the database sink (`ports.KeyActionNotifier`), but also immediately removed from the live in-memory `KeyRing` via lock-free Copy-On-Write (`KeyRing.RemoveSlot`). This ensures subsequent background health probes and incoming requests immediately stop targeting the dead key, and request failover (`selectNextKey`) cleanly rotates across any remaining keys in the ring.
   - A 429 on a key triggers immediate failover to the next available key in the keyring as long as zero response bytes have been transmitted to the client.
   - **Rotation Must Survive Hot-Swaps (Non-Negotiable):** Key selection fairness is anchored to a process-wide `globalRotation` counter in `internal/domain`, NOT to a per-`KeyRing` cursor. Every catalog hot-swap rebuilds each `KeyRing` via `NewKeyRing`; a per-ring cursor would reset to 0 on every rebuild and, combined with frequent reloads, would collapse all traffic onto the first few keys of a large ring. `NewKeyRing` (and `Combo.NextCursor`) therefore seed their starting offset from `globalRotation` so rotation progress persists across reloads. Distribution stays uniform across the entire ring regardless of ring size (1,000+ keys) or reload frequency. The `inflight == 0` early-`break` in `selectLeastInflight` is a valid optimization (0 is the minimum possible inflight) — fairness is guaranteed by the rotating start offset, not by where the scan stops.
   - **Do Not Trigger Reloads on Usage Metering:** The Turso syncer treats `MAX(api_keys.updated_at)` as a structural-change signal. Pure usage metering (`total_requests`, `last_used_at`) MUST NOT bump `updated_at`, otherwise active traffic forces a full catalog reload every sync interval (rebuilding every `KeyRing`). Only structural changes (key added/removed/revoked/deactivated, catalog revision bump) may advance that signal.
   - **Never Fabricate or Retain Empty-Secret Slots:** DB-sourced credentials whose secret has not yet replicated (empty `secret`, no joined `api_keys` row) are dropped at load time in `LoadCatalogSnapshot`. `config.translateUpstream` only resolves a credential `ref` from the environment when it matches POSIX ENV var naming (`envVarNameRe`); a DB-style ref (e.g. `openai-cred-3`) with an empty secret fails with a clear `empty secret` error rather than being misread as an ENV var (which previously collapsed the whole build into zero-config mode).

2. **Layer 2 — `upstream.Breaker` (Upstream Host Circuit Breaker):**
   - Protects the gateway from upstream host outages, network partitions, or repeated 5xx errors.
   - States:
     - `StateClosed`: Normal traffic forwarding.
     - `StateOpen`: Triggered by 5 consecutive failures (`FailureThreshold = 5`). Requests fail fast or redirect to fallback upstreams without touching the network.
     - `StateHalfOpen`: After a 10-second cooldown, 2 trial requests (`SuccessThreshold = 2`) are allowed through. If both succeed, status transitions back to `StateClosed`.
   - **False Outage Prevention:** Client 4xx errors or key 429 quota exhaustion **NEVER** count as circuit breaker failures.

---

## 5. SSE Streaming Engine (`openai.RelaySSE`) & Disconnect Abort

Streaming LLM inference requires strict lifecycle management to prevent memory leaks, socket hangs, and upstream billing waste:

1. **Immediate Token Flusher:**
   The handler checks `flusher, ok := w.(http.Flusher)`. Stream headers (`text/event-stream`, `Cache-Control: no-cache`, `Connection: keep-alive`, `X-Accel-Buffering: no`) are sent immediately, and `flusher.Flush()` is called right after each token line is received from upstream.
2. **Stream Watchdog & Idle Timeout:**
   `newStreamWatchdog(ctx, body, idleTimeout)` spawns a background watchdog goroutine:
   - If upstream stops transmitting bytes exceeding `idleTimeout` (e.g. upstream hangs without closing the socket), the watchdog immediately calls `body.Close()`.
   - Calling `body.Close()` forces active blocking `Read()` calls to produce an IO error, terminating the loop and releasing the goroutine and socket.
3. **Client Disconnect Abort:**
   The main loop in `RelaySSE` checks `ctx.Done()` on every iteration. Once the client disconnects (browser window closed or client-side cancellation), the context cancels, `body.Close()` is called, and upstream reading ceases immediately. This stops ongoing token generation and billing on the provider account.
4. **Zero-Allocation Event Framing:**
   Employs `bufio.Reader` borrowed from `readerPool` (`sync.Pool`) with a 32 KiB buffer to process lines without per-chunk heap allocations.

---

## 6. Multi-Layer Admission & Rate Limiting

Firefly enforces three layers of traffic control:

```
[Inbound TCP]
      │
      ▼ (Layer 1: Server-Wide In-Flight Semaphore)
[GlobalLimiter] ──(1,500 slots saturated & 1.5s timeout)──► HTTP 429 Fail-Fast
      │
      ▼ (Layer 2: Per-Tenant RPS & In-Flight Gate)
[AdmissionMiddleware] ──(Tenant RPS / MaxConcurrent exhausted)──► HTTP 429
      │
      ▼ (Layer 3: Per-Credential / KeySlot In-Flight Gate)
[Limiter.AcquireKeySlot] ──(Provider account slot saturated)──► HTTP 429
      │
      ▼
[Upstream Call]
```

1. **Layer 1 — `httpx.GlobalLimiter` (Global Admission Gate):**
   - Channel semaphore `chan struct{}` with 1,500 slots.
   - When saturated, requests queue up to `waitTimeout` (default 1.5s).
   - If queue expires, requests fail fast with `HTTP 429` and `Retry-After: 2` to protect the process from memory exhaustion.
   - Endpoint `/healthz` bypasses this check.
2. **Layer 2 — `httpx.AdmissionMiddleware` (Per-Tenant Limiter):**
   - Enforces tenant RPS via Token Bucket (`golang.org/x/time/rate`).
   - Limits tenant concurrency (`Tenant.MaxConcurrent`).
3. **Layer 3 — `Limiter.AcquireKeySlot` (Per-Credential / KeySlot Limiter):**
   - Restricts concurrent requests per individual upstream API key account.
   - Enforced via atomic CAS counters (`atomic.Int64`) with zero mutex overhead.

---

## 7. Developer & AI Agent Guidelines

When making bug fixes, refactorings, or feature additions:

### Pre-Commit / Pre-Completion Verification Checklist:
- [ ] **Interface Safety:** Always use `httpx.IsNil` when validating dependencies (avoid bare `if iface == nil`).
- [ ] **Error Classification:** Ensure upstream 4xx status codes never invoke `breaker.Report(false)`.
- [ ] **Context Propagation:** Ensure client `r.Context()` is consistently propagated to outbound adapter calls.
- [ ] **Buffer Cleanup:** Ensure every borrow from `sync.Pool` has a paired `defer` that resets and returns the buffer if capacity `<= 512KB`.
- [ ] **Goroutine Leak Check:** Background goroutines must always terminate cleanly upon `ctx.Done()`.
- [ ] **Every Background Goroutine Runs Under `internal/supervisor`:** a `panic` in a bare `go func()` is an unrecovered runtime crash — it takes the whole process (and every in-flight SSE stream) down, and on a container host the operator only sees an unexplained restart. Long-lived loops go through `supervisor.Go(ctx, "<worker>", supervisor.DefaultPolicy(), fn)`; one-shot/request-scoped goroutines use `defer supervisor.Guard("<worker>")()`. Never re-introduce a bare `_ = recover()` (`warp.Session.Close` used to swallow panics entirely) nor an ad-hoc `recover()` that only logs: neither reports the panicking function or `file:line`, and the health prober additionally must never turn its own panic into a host failure (`reportOutcome`) — a bug in a prober is not evidence that an upstream is down. Worker names are a bounded hand-written set; reuse the existing name for an existing loop instead of inventing a per-request label (metric label cardinality must not grow with traffic).
- [ ] **Pinned-Upstream Completeness:** To exempt an upstream from *all* local closing verdicts, `always_available` must reach every layer — `KeyRing.SelectKeyLenient`, `snapshot.selectSlotFor`/`slotAvailableFor`, `HandleKeyOutcome`, `AllowUpstream` (both in the adapters and in `HealthChecker.reportOutcome`), and `Limiter.AcquireKeySlotLenient`. Adding a new place that cools, revokes, or vetoes a key without consulting the flag re-opens the leak that produced `429 all upstream credentials exhausted` for a reachable keyless OpenCode upstream (§1.2).
- [ ] **Combo Failover Only Before The Commit Point:** A retry decision must never be taken on `aw.Committed() == true`, must read the attempt writer's status rather than the adapter's error (which is `nil` after a relayed upstream error body), must exclude exactly the top-level `Target.ComboMember`, must run per-attempt defers (`releaseCred`, key in-flight counters) so the next member can reserve its credential, and must consult `ttfbTimeout` before treating a `context.Canceled` attempt as an abandoned client (§1.12).
- [ ] **Embed Sentinel:** Never delete `frontend/dist/.gitkeep`, and keep the build-only `keepDistGitkeep()` plugin in `frontend/vite.config.ts`. `//go:embed all:dist` fails with `pattern all:dist: contains no embeddable files` when `dist/` holds nothing embeddable, which is exactly the state of a clean clone (`vite build` collects the sentinel unless the plugin re-emits it through `emitFile`).

### Verification Commands:
```bash
# 1. Run complete test suite with Go race detector enabled
go test -count=1 -race ./...

# 2. Run server unit tests specifically
go test -v -race ./internal/server/...

# 3. Run middleware & admission tests
go test -v -race ./internal/transport/httpx/...

# 4. Run memory allocation benchmarks
go test -benchmem -bench=. ./internal/server/...

# 5. Run dashboard session/auth tests (stateless token verification)
go test -v -race ./internal/security/auth/...
```
