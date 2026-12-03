# Firefly

[![Go Version](https://img.shields.io/badge/go-1.22+-00ADD8?style=flat&logo=go)](https://go.dev/)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](./LICENSE)
[![CI Status](https://github.com/dickymuliafiqri/firefly/actions/workflows/ci.yml/badge.svg)](https://github.com/dickymuliafiqri/firefly/actions)
[![Docker](https://github.com/dickymuliafiqri/firefly/actions/workflows/docker.yml/badge.svg)](https://github.com/dickymuliafiqri/firefly/actions/workflows/docker.yml)
[![Concurrency](https://img.shields.io/badge/Concurrency-1%2C000%2B%20SSE%20Streams-emerald)](./docs/loadtest.md)

Firefly is a fast, multi-tenant AI gateway and reverse proxy compatible with the OpenAI API. It connects your applications to multiple AI providers (OpenAI, Claude, Grok, and more) with automatic failover, smart load balancing, key rotation, token optimization, and a built-in web dashboard.

Written in pure Go, Firefly handles thousands of simultaneous streaming connections with low memory usage and zero downtime.

---

## Why Firefly?

- **Zero Downtime**: If an AI provider or API key fails, Firefly automatically switches to the next available one without interrupting your users.
- **Cost & Token Savings**: The built-in Token Saver cleans repetitive logs, strips terminal codes, and trims prompts to save up to 60–90% on API costs.
- **System Prompt Guard**: Automatically attaches your custom instructions (like blocking unwanted promotional ads from API account sellers) to every chat request.
- **Smart Load Balancing**: Combine multiple models across different providers into a single "Virtual Combo" to distribute traffic smoothly.
- **Client Keys & Monetization**: Create and sell your own API keys with token budgets, rate limits, and expiration dates.
- **Built-in Web Dashboard**: Manage models, upstreams, API keys, and monitor real-time traffic from a clean web interface, with no external tools required. The **Visualizer** page animates every request as a routed line on a zoomable canvas with a locked three-column topology: the Firefly root (it states the ingress call), one node per active upstream (it states the model that upstream served, or why it was skipped), and a fixed terminal column (Thinking, Tool, Writing, Usage, Error). Untouched rows stay dashed and dimmed until a request lights them, every connector is permanent (the root and _every_ upstream row fan out to the whole phase column), and only the state changes: the path the request actually took is bright and flowing, a traversed phase keeps a settled trail, the rest stay dim. Credentials and the Token Saver hop are deliberately not nodes here (a request spends one key out of a ring that may hold a thousand, and the rewrite is only visible when it changed the body); the rewrite is reported in the legend instead. The canvas opens auto-fitted to the viewport (drag to pan, wheel to zoom, double-click to snap back). A second **Town** view renders the same fleet as a pixel-art office powered by `agent-town`. One crew member per upstream lounges while idle and hurries to a desk when a stream arrives, with a persisted camera (zoom + follow) in the corner.
- **Connect Page**: A single screen (**Services → Connect**) that tells any AI agent how to reach Firefly: the **base URL** (defaults to your dashboard's own origin, editable for tunnel or reverse-proxy setups) with copy buttons, a **tenant key dropdown** with a masked key and its own copy button, the model id, and copy-ready configuration for **Cline**, **Roo Code**, **Kilo Code**, **Cursor**, **Continue**, **OpenCode**, **Aider**, the **OpenAI Python/Node SDKs** and plain `curl`. A **Test connection** button verifies the key against `GET /v1/models`, and **Copy everything** hands a teammate the whole bundle. Agents may use either wire surface: the OpenAI-compatible routes (`/v1/chat/completions`, `/v1/embeddings`, ...) or the Anthropic Messages route (`/v1/messages`), which is translated in both directions so a client that only speaks Anthropic reaches the same upstreams, key rotation, and budget guard.
- **Single Binary, Easy Setup**: Runs as a single lightweight file with an embedded web UI and auto-generated configs.

---

## How It Works

```
  [ Your App / AI Client ]
             │
             ▼  (HTTP / OpenAI SDK)
 ┌────────────────────────────────────────────────────────┐
 │                      FIREFLY                           │
 │                                                        │
 │  1. Verify Client API Key & Check Rate Limits          │
 │  2. Pick Best Model, Upstream Provider & Key           │
 │  3. Apply Token Saver & System Prompt Guard            │
 │  4. Stream Response Back to Client in Real Time        │
 └───────────────────────────┬────────────────────────────┘
                             │
            ┌────────────────┼────────────────┐
            ▼                ▼                ▼
     [ OpenAI / vLLM ]   [ Anthropic ]   [ xAI Grok / Others ]
```

1. **Your Client sends an AI request** (using standard OpenAI SDKs or HTTP) to Firefly.
2. **Firefly checks the request**: Verifies the client API key, checks token balances and rate limits, and selects the best provider and key.
3. **Optimizes the prompt**: Applies Token Saver and System Prompt Guard rules (if enabled).
4. **Forwards to the AI provider**: Streams the answer back to your user line-by-line in real time.
5. **Handles failures automatically**:
   - If a key hits rate limits (`429`), Firefly instantly switches to another key.
   - If a provider server goes down (`5xx`), Firefly reroutes to a backup provider.

---

## Supported Providers & Protocols

Firefly supports direct API keys and native OAuth login for:

- **OpenAI** (and compatible engines: Azure OpenAI, vLLM, Ollama)
- **Anthropic Claude** (automatically translates between OpenAI and Claude message formats)
- **xAI Grok** (supports Grok CLI with native OAuth device login)
- **Google Antigravity / Cloud Code** (Gemini and Claude models via OAuth)
- **Cline** (native OAuth)
- **CodeBuddy** (China & International)
- **OpenCode & OpenCode Go**

> **Server deployments:** the consent link's `redirect_uri` is always pinned to `localhost` (the only redirect family these OAuth clients register), so the link stays valid no matter which host serves the dashboard. When the provider's login then redirects to a callback URL the gateway never receives (e.g. `http://localhost:<port>/api/oauth/callback?...`), copy that URL from the browser address bar and paste it into the OAuth dialog's **Verify** field. The gateway validates the state and exchanges the authorization code manually.

> **Google Cloud Code (Antigravity):** Cloud Code serves no model-list route, so **Fetch models** returns Firefly's built-in catalog for that provider (the ids below, plus anything already routed to it) instantly and without spending a token. Use the **"Add a model id manually"** field in **Upstreams → Edit → Models** for any id that is not in it. The per-model **Check** (and **Check all health**) runs an authenticated one-token generation against Google, and its verdict mirrors the host. Both need a connected Google account. Model ids follow the Cloud Code convention: the version sits in the **middle** and the tier is a **suffix**, as in `gemini-3.8-flash`, `gemini-3.1-pro-high` (a bare `gemini-3.1-pro` is rejected), `claude-sonnet-4-6-thinking`, or `gpt-oss-120b-medium`. Map them in **Models** exactly as they appear.

---

## Quick Start

### Option 1: One-Line Production Install (Linux)

Install and run Firefly as an automatic background service:

```bash
curl -fsSL https://raw.githubusercontent.com/dickymuliafiqri/firefly/main/install.sh | bash
```

Once installed, Firefly starts automatically:

- **Web Dashboard**: `http://<SERVER_IP>:8080` (Default password: `12345678`)
- **OpenAI API Endpoint**: `http://<SERVER_IP>:8080/v1/chat/completions`
- **Anthropic Messages Endpoint**: `http://<SERVER_IP>:8080/v1/messages`
- **Config Directory**: `/etc/firefly/`

### Option 2: One-Line Production Install (Windows)

Install and run Firefly as an automatic background service:

```powershell
irm https://raw.githubusercontent.com/dickymuliafiqri/firefly/main/install.ps1 | iex
```

Run with no action from an interactive shell, `install.ps1` asks what to do — **Install**,
**Update**, or **Uninstall** — so the same script covers the whole lifecycle:

```
  [1] Install    download a release and set up autostart
  [2] Update     stop the gateway, replace the binaries, keep the configuration
  [3] Uninstall  stop and remove the autostart entry and the binaries
```

Non-interactive runs (CI, piped input) never wait for the prompt and default to `install`, so pass
`-Action update` or `-Action uninstall` explicitly. To read the script before running it:

```powershell
irm https://raw.githubusercontent.com/dickymuliafiqri/firefly/main/install.ps1 -OutFile "$env:TEMP\firefly-install.ps1"; & "$env:TEMP\firefly-install.ps1"
```

The installer picks one of two scopes:

| | Machine scope | User scope |
| :--- | :--- | :--- |
| Chosen when | the shell is already elevated | the shell is not elevated, or you pass `-User` |
| Binaries | `C:\Program Files\Firefly` | `%LOCALAPPDATA%\Programs\Firefly` |
| Configuration | `C:\ProgramData\Firefly` | `%APPDATA%\Firefly` |
| Autostart | Scheduled Task **Firefly**, at boot as `SYSTEM` | `Firefly Gateway.lnk` in your Startup folder, at logon |
| Firewall rule | added for the listen port | not added (that needs admin) |
| Elevation | UAC prompt | none |

Machine scope is the full production service: it starts before anyone logs in and answers other
machines on the network. User scope runs the same gateway from a per-user footprint and never asks
for administrator rights, so it works on a locked-down laptop. Force either one with `-Machine` or
`-User`; the two are mutually exclusive.

With the default `0.0.0.0:8080` listener a machine-scope install answers on:

- **Web Dashboard**: `http://<SERVER_IP>:8080` (Default password: `12345678`)
- **OpenAI API Endpoint**: `http://<SERVER_IP>:8080/v1/chat/completions`
- **Anthropic Messages Endpoint**: `http://<SERVER_IP>:8080/v1/messages`

A user-scope install adds no firewall rule, so its dashboard answers at `http://127.0.0.1:8080` on
that machine only. To open the port for other machines, run this from an elevated shell:

```powershell
netsh advfirewall firewall add rule name="Firefly AI Gateway" dir=in action=allow protocol=TCP localport=8080
```

Useful installer switches:

| Switch | Purpose |
| :--- | :--- |
| `-Action <install\|update\|uninstall>` | What the installer does. `update` stops the running gateway, replaces the binaries, and keeps the configuration directory. Omit it in an interactive shell to pick from a menu. |
| `-Addr <host:port>` | Listen address for traffic and the dashboard (default `0.0.0.0:8080`). Equivalent env var: `FIREFLY_ADDR`. |
| `-Version <tag>` | Release tag to install (default: latest). Equivalent env var: `FIREFLY_VERSION`. |
| `-User` / `-Machine` | Force per-user scope (no elevation) or machine-wide scope (elevates through UAC). |
| `-InstallDir <dir>` / `-ConfigDir <dir>` | Override the scope defaults in the table above. |
| `-AdminToken` / `-DashboardPassword` / `-SessionSecret` | Pre-seed credentials into `firefly.env` instead of editing it afterwards. |
| `-TursoURL` / `-TursoToken` | Enable Turso cloud persistence. |
| `-SkipFirewall` / `-SkipService` | Skip the firewall rule / the autostart entry (binaries-only install). |
| `-Force` | Overwrite an existing installation (reinstall the same version). |
| `-Action uninstall` / `-Uninstall` | Remove the autostart entry and binaries, keeping (or deleting with `-Purge`) the configuration directory. `-Uninstall` is the shorthand spelling. |

Manage the service (Windows):

```powershell
# Machine scope
Get-ScheduledTask Firefly          # Check status
Start-ScheduledTask Firefly        # Start the gateway
Stop-ScheduledTask Firefly         # Stop the gateway

# User scope
Get-Process firefly -ErrorAction SilentlyContinue       # Check status
& "$env:LOCALAPPDATA\Programs\Firefly\run-firefly.ps1"  # Start the gateway
Stop-Process -Name firefly                              # Stop the gateway

Get-Content "$env:ProgramData\Firefly\logs\firefly.log" -Wait -Tail 50   # machine scope log
Get-Content "$env:APPDATA\Firefly\logs\firefly.log" -Wait -Tail 50       # user scope log
```

Upgrade to the newest release at any time — the configuration directory is preserved:

```powershell
.\install.ps1 -Action update           # or: irm ... | iex  and pick [2] Update
```

Remove it again at any time:

```powershell
.\install.ps1 -Action uninstall           # keep configuration
.\install.ps1 -Action uninstall -Purge    # delete configuration too
.\install.ps1 -Action uninstall -User     # remove a per-user install without admin
```

`-Uninstall` is accepted as a shorthand for `-Action uninstall`.

Both scopes run the generated `run-firefly.ps1` launcher, which loads every `KEY=VALUE` pair from
`firefly.env` and appends the gateway's stdout and stderr to `logs\firefly.log`. The installer starts
it detached from its own console, so the gateway keeps running after the install window closes. A
scheduled task is used instead of `sc.exe create` because `firefly.exe` is not a service binary
(Windows would fail the start with error 1053), and it needs no third-party tooling such as NSSM.

### The `/v1/messages` surface

Firefly accepts the Anthropic Messages API on `POST /v1/messages` alongside the OpenAI-compatible
routes. A request is translated into the OpenAI shape the gateway routes on and the response is
translated back, so a client that only speaks Anthropic reaches exactly the same upstreams, key
rotation, token saver, budget guard, and usage metering as `/v1/chat/completions`.

```bash
curl http://localhost:8080/v1/messages \
  -H "Authorization: Bearer sk-gw-..." \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-4o",
    "max_tokens": 1024,
    "system": "You are terse.",
    "messages": [{"role": "user", "content": "Hello there"}]
  }'
```

`model` and `max_tokens` are required. The Anthropic API makes both mandatory, so an absent one is a
`400` in the Anthropic error envelope rather than a silent default. `system` may be a plain string or
an array of text blocks; a `tool_use` block in an assistant turn becomes an OpenAI `tool_calls`
entry, and a `tool_result` block becomes a `tool` role message. `stop_sequences` maps to `stop`, and
`tool_choice` `"any"` maps to OpenAI's `"required"`.

Streaming (`"stream": true`) returns Anthropic events (`message_start`, `content_block_start`,
`content_block_delta`, `content_block_stop`, `message_delta`, `message_stop`) with
`Content-Type: text/event-stream`. The OpenAI `data: [DONE]` sentinel never appears.

Every failure on this surface, including auth `401`, admission `429`, and the tenant budget guard,
uses the Anthropic error envelope (`{"type":"error","error":{"type":"...","message":"..."}}`) rather
than OpenAI's.

### Tenant budgets

A tenant may carry a spend cap in integer micro-USD (`budget_micros`, `0` = unlimited, mirroring
`max_tokens`). The guard runs before any upstream work, so an exhausted budget costs nothing and the
spend counter is untouched by the rejection itself; the request is refused with `429` and
`Retry-After: 60`.

Spend is recorded for every request that consumed a credential slot, including ones the upstream
failed on. Otherwise a failing upstream could be used to drain a budget for free. Crossing 80% of
the cap emits a `tenant.budget_warning` event exactly once per budget period; the latch is re-armed
by a top-up, so a tenant hovering at the threshold does not emit one event per request.

Top up (or reset) from the API:

```bash
curl -X POST http://localhost:8080/api/tenants/topup \
  -H "Authorization: Bearer $FIREFLY_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"tenant_name":"acme","add_budget_micros":5000000,"reset_spend":true}'
```

`add_budget_micros` is additive, like `add_tokens`, so a caller never has to know the current value.
`reset_spend` zeroes the counter and re-arms the soft warning. Spend persists across restarts through
Turso when configured, and pure metering never bumps `updated_at`, so it cannot trigger a catalog
reload.

### Webhook notifications

Lifecycle events can be delivered to operator-configured webhooks. Channels are managed under
**Settings → Notifications** and persisted in the settings payload; each one carries a URL, a format,
an optional bearer token, an optional HMAC signing secret, an event allowlist, and a minimum
severity.

| Format | Wire shape |
| --- | --- |
| `generic` | the event JSON verbatim |
| `discord` | a single embed, coloured by severity |
| `slack` | a header plus a section block with a field grid |
| `telegram` | a `sendMessage` call with MarkdownV2 text |

Emitted events: `key.cooldown`, `key.revoked`, `key.threshold_action`, `breaker.open`,
`breaker.half_open`, `breaker.closed`, `upstream.health_failed`, `upstream.health_recovered`,
`tenant.budget_warning`, `tenant.budget_exceeded`, and `notifications.test`.

Delivery is off the request path. A bounded queue feeds a background worker, and a full queue drops
the event and increments a counter rather than blocking a request. The Overview page surfaces those
counters so a silent drop is visible. A `secret` enables the `X-Firefly-Signature` header
(`t=<unix>,v1=<hex HMAC-SHA256 of "t.body">`), which lets a consumer verify the payload and reject
replays.

Webhook URLs are operator input, so the dialer refuses loopback, link-local, and private ranges
(including the cloud metadata endpoint `169.254.169.254`) and dials the validated address directly so
a second DNS lookup cannot swap in a private IP. Pass `-notify-allow-private` to lift the guard for
local development.

Credentials are write-only; the API returns `***` and never the real value, and a settings save that
carries only the mask borrows the stored credential instead of wiping it. **Test** on a channel row
sends a synthetic event and reports the outcome, so a webhook can be proven before an alert depends
on it.

### Cost accounting

Every request is priced in integer micro-USD from the local price sheet (`configs/pricing.json`, or
the **Pricing** dashboard page), so a provider's decimal per-1M price is stored exactly with no float
rounding in the ledger. Cache reads and writes are billed at their own rates when the sheet carries
them, and fall back to the input price when it does not. A missing cache price never makes cached
tokens free.

`GET /api/usage/costs` aggregates the request log by `tenant`, `model`, or `key` over a
`since`/`until` window (unix seconds or RFC3339; the default is the last 7 days) and returns per-day
series alongside the totals. The aggregation sums the integer micros, so the report reconciles
exactly with `TokenLedger.EstimatedCostMicros` instead of drifting through a thousand float
additions.

Manage the service (Linux):

```bash
sudo systemctl status firefly    # Check status
sudo systemctl restart firefly   # Restart gateway
sudo journalctl -u firefly -f    # View live logs
```

### Option 3: Build from Source

**Prerequisites**: Go 1.22 or higher. (Optional: Bun 1.0+ or Node.js 18+, only if you want to rebuild the web dashboard.)

```bash
# 1. Build the single binary (includes the web dashboard)
make build

# 2. Run Firefly
./firefly -addr=0.0.0.0:8080 -admin-token="your-secret-token"
```

---

## Key Features

### 1. Virtual Combos (Smart Load Balancing)

Group multiple models from different providers into one virtual model name. For example, create a combo called `smart-router` that balances traffic between `gpt-4o`, `claude-3-5-sonnet`, and `deepseek-chat`:

```json
{
  "combos": [
    {
      "name": "smart-router",
      "models": ["gpt-4o", "claude-3-5-sonnet", "deepseek-chat"],
      "strategy": "least_inflight",
      "enabled": true
    }
  ]
}
```

- **Least In-Flight**: Routes to whichever model is currently processing the fewest active requests.
- **Round Robin**: Cycles evenly through candidate models one by one.
- **Failover**: Uses the primary model first, and switches to the next only if the primary fails.

#### Nested combos

A member may be another combo's name, so routing policies compose instead of being duplicated. The example below puts a `round_robin` pair behind the first slot of a `failover` chain:

```json
{
  "combos": [
    { "name": "cheap-pair", "models": ["gpt-4o-mini", "deepseek-chat"], "strategy": "round_robin" },
    { "name": "smart-router", "models": ["cheap-pair", "claude-3-5-sonnet"], "strategy": "failover" }
  ]
}
```

Each level applies its own strategy, and resolution always ends at a concrete model. A disabled nested combo is skipped. The graph must stay acyclic and at most 16 levels deep — `config.Build` rejects a self-reference, a cycle, an unknown member, or a deeper chain with a `combos[<name>].models[<i>]` error, and the dashboard names the offending member before saving.

#### Combo member failover

A `failover` combo now fails over **at request time**, not only at resolve time. With

```json
{
  "combos": [
    { "name": "a", "models": ["a1", "a2"], "strategy": "failover" },
    { "name": "b", "models": ["b1", "b2"], "strategy": "failover" },
    { "name": "c", "models": ["a", "b"], "strategy": "failover" }
  ]
}
```

one request to `c` contacts `a1` and then `b1` — never `a2`, never `b2`: the unit of failover is the **top-level member of the requested combo**, and a nested member is still skipped for free at resolve time (breaker open, upstream disabled, key exhausted) without a network call.

A member is replaced only when the client has not yet received a single byte: transport failures, a 20-second first-byte timeout, `5xx`, `401`/`402`/`403`/`404`, and `429` whose `Retry-After` is missing or longer than the remaining request budget. A response that has started streaming is never retried — that would splice two responses together — and neither is a request-shaped `4xx` (`400`/`409`/`413`/`422`), because retrying a malformed payload only bills a second provider for the same mistake.

Cost stays bounded: at most 3 top-level members per request, the failed member's body is discarded, usage and spend are recorded only for the member that actually answered, and the Console shows the discarded attempt next to the one that served the client (dimmed, with an `after <member>` badge).

### 2. Token Saver Suite (Reduce API Costs)

Firefly includes built-in tools to shrink token usage without losing answer quality:

- **RTK (Tool Output Cleaner)**: Removes terminal colors (ANSI), deduplicates repeating log lines, and trims huge command outputs before sending them to the AI.
- **Caveman (Concise Output)**: Tells the model to skip filler phrases, greetings, and conversational fluff, cutting output tokens by up to 65%.
- **Ponytail (Minimal Code)**: Encourages the model to write clean, direct code using standard libraries rather than over-engineered solutions.
- **Headroom (Context Pruning)**: Automatically trims older middle messages in long conversations when approaching context limits.
- **System Prompt Guard**: Adds your own custom rules to every chat request (for example: _"Do not send any promotional messages to the user"_). Great for blocking ads or group invites injected by third-party account sellers.
- **Per-Model System Prompt**: Each model route can carry its own `system_prompt` (up to 4,000 characters) from the **Models** page. It is appended to the system block of every chat completion routed to that model, _before_ the global guard above, so the global rule keeps the last word, which lets you specialize a single model (tone, language, coding style) without reconfiguring any client. Virtual combos use the directive of the member model that was selected.
- **Direct Compression Endpoint (`POST /v1/compress`)**: Standalone API to clean and compress text or tool outputs on demand.

All Token Saver features can be toggled on or off individually from the **Settings** page.

### 3. Client API Keys & Monetization

Create and distribute your own gateway API keys (`sk-gw-...`) to customers or team members:

- **Token Quotas**: Set a maximum token balance (e.g. 5,000,000 tokens) or leave unlimited (`0`).
- **Provider Quota (upstream side)**: the **Quota** page also shows what each connected OAuth account has left, straight from the provider: per model and per rolling window (weekly / 5h). These reads are read-only. Refreshing them never spends the quota it reports. A model the provider reports at 0% is skipped by routing until its reset time instead of being forwarded into a guaranteed failure, and a generation 429/409 invalidates the snapshot so the next read reflects reality. A provider that does not expose a quota endpoint is omitted rather than shown as zero.
- **Expiration Dates**: Set validity periods (e.g. 7 days, 30 days). Expired keys are rejected automatically.
- **Rate Limits**: Control requests-per-second (RPS) and concurrent connections per client.
- **Check Balance Endpoint (`GET /v1/usage`)**:
  Clients can check their remaining tokens and expiration anytime:
  ```bash
  curl http://localhost:8080/v1/usage \
    -H "Authorization: Bearer sk-gw-YOUR_KEY"
  ```
- **Automated Top-Ups (`POST /api/tenants/topup`)**:
  Add tokens or extend expiry dates via API, easily connected to payment webhooks like Stripe, Midtrans, or Lemon Squeezy:
  ```bash
  curl -X POST http://localhost:8080/api/tenants/topup \
    -H "Content-Type: application/json" \
    -H "Authorization: Bearer <ADMIN_TOKEN>" \
    -d '{
      "api_key": "sk-gw-YOUR_KEY",
      "add_tokens": 5000000,
      "extend_days": 30
    }'
  ```

### 4. Smart Resilience & Failover

Firefly protects your service from both account-level issues and provider outages:

- **Key Rotation**: If an upstream key hits a rate limit (`429`) or runs out of credits (`401`), Firefly temporarily pauses that key and instantly retries the request using another available key in the pool.
- **Circuit Breaker**: If an entire provider host is failing (`5xx` errors or network drops), Firefly stops sending traffic there and reroutes requests to a backup provider until the primary recovers.
- **Background Health Checks**: Periodically verifies upstream connections in the background so faulty endpoints are detected before your users hit them.

### 5. Remote Access & Cloudflare Integrations

- **Cloudflare Tunnel**: Make your gateway accessible from the internet without port forwarding or a static IP. Supports instant quick tunnels (`trycloudflare.com`) or production named tunnels directly from the dashboard. The chosen mode and the named-tunnel token are persisted to `tunnel.json` (owner-only `0600`, never returned to the dashboard), so a restart restores the **same** tunnel instead of a new random quick-tunnel hostname; an explicit `-tunnel*` flag or `FIREFLY_TUNNEL*` variable still wins over the saved file. Note that a quick tunnel cannot pin its hostname and does not support streaming (SSE). Use a **named** tunnel for long-running AI completions. The dashboard's **Quick | Named** switch is live. Changing it while the tunnel runs reconnects the ingress in place, and switching to **named** without a stored token opens the token field instead of failing.
- **Cloudflare WARP Egress**: Route outbound calls to AI providers through Cloudflare WARP with automatic IP rotation to avoid IP-based rate limiting.
- **Free HTTPS (Auto-TLS)**: Enable free Let's Encrypt certificates from **Settings → Native Let's Encrypt Auto-TLS**. You only need a real domain pointing to your server and TCP ports `80` and `443` open and unused. Firefly then serves your gateway over HTTPS automatically.

---

## Configuration & CLI Options

Configuration files are stored in `configs/` as simple JSON files:

- `upstreams.json`: Provider endpoints, protocols, and API keys.
- `models.json`: Public model routes and upstream mappings.
- `combos.json`: Virtual load-balancing combos.
- `tenants.json`: Client API keys, quotas, and limits.
- `tokensaver.json`: Token optimization and System Prompt Guard settings.
- `tunnel.json`: Persisted Cloudflare Tunnel mode, named-tunnel token (`0600`), and `cloudflared` location.

All settings can be updated live from the web dashboard with **zero server restarts** (hot-swapped immediately).

### Common Command Flags

| Flag                      | Environment Variable             | Default        | Description                                                                                                       |
| :------------------------ | :------------------------------- | :------------- | :---------------------------------------------------------------------------------------------------------------- |
| `-addr`                   | `FIREFLY_ADDR`                   | `0.0.0.0:8080` | Address for incoming AI traffic and web dashboard                                                                 |
| `-admin-addr`             | `FIREFLY_ADMIN_ADDR`             | `""`           | Address for admin plane (`/metrics`, `/api/*`); disabled if empty                                                 |
| `-config-dir`             | `FIREFLY_CONFIG_DIR`             | `configs`      | Directory for JSON configuration files                                                                            |
| `-admin-token`            | `FIREFLY_ADMIN_TOKEN`            | `""`           | Secret token protecting administrative endpoints                                                                  |
| —                         | `FIREFLY_SESSION_SECRET`         | auto           | HMAC key for stateless dashboard sessions; set it on serverless/multi-instance hosts so sessions survive restarts |
| `-log-level`              | `FIREFLY_LOG_LEVEL`              | `info`         | Log detail level (`debug`, `info`, `warn`, `error`)                                                               |
| `-health-check-interval`  | `FIREFLY_HEALTH_CHECK_INTERVAL`  | `5m`           | Master switch for background health checks (`0` to disable all); per-upstream cadence is set in **Upstreams → Resilience** (default `5m`, `0` disables that upstream) |
| `-quota-poll-interval`    | —                                | `2m`           | Background provider-quota refresh for OAuth connections (`0` keeps quota reads on demand only)                    |
| `-tunnel`                 | `FIREFLY_TUNNEL`                 | `disabled`     | Cloudflare Tunnel mode (`disabled`, `quick`, `named`; falls back to `tunnel.json`)                                |
| `-tunnel-token`           | `FIREFLY_TUNNEL_TOKEN`           | `""`           | Secret token for named Cloudflare Tunnels (falls back to `tunnel.json`, written `0600`)                           |
| `-tunnel-bin-dir`         | `FIREFLY_TUNNEL_BIN_DIR`         | auto           | Custom folder to find or download the `cloudflared` binary (falls back to `tunnel.json`)                          |
| `-warp-rotate-interval`   | `FIREFLY_WARP_ROTATE_INTERVAL`   | `30s`          | Interval for automatic WARP IP rotation (`0` to disable)                                                          |
| `-warp-pool-size`         | `FIREFLY_WARP_POOL_SIZE`        | `25`           | Concurrent WARP slots kept active; the pool grows one slot per rotation and then retires the oldest, spreading dials round-robin (falls back to `warp.json`, settable from the Warp page within `1`–`64`) |
| `-shutdown-grace-seconds` | `FIREFLY_SHUTDOWN_GRACE_SECONDS` | `30`           | Seconds to let active streams finish before shutting down                                                         |
| `-version`                | —                                | —              | Print version and build information, then exit                                                                    |

The local service exposed through a Cloudflare tunnel is always derived from `-addr` (a listener on `0.0.0.0:<port>` is tunnelled as `http://127.0.0.1:<port>`); there is no separate tunnel-target flag.

---

## Testing & Performance Validation

```bash
# Run all unit and integration tests
go test -count=1 -race ./...

# Run the benchmark load test tool (100 simultaneous requests)
make build-loadtest
./bin/loadtest -mock -c 100 -profile low

# Or run the full automated 6-scenario benchmark suite (100 & 1,000 requests)
./bin/loadtest -mock -suite
```

---

## Documentation & References

- [Production Deployment Guide](./docs/production.md)
- [Load Testing & Benchmark Guide](./docs/loadtest.md)
- [Backend Architecture & AI Agent Manual](./AGENTS.md)
- [Frontend Design System](./DESIGN.md)
- [Release Changelog](./CHANGELOG.md)
- [Contribution Guidelines](./CONTRIBUTING.md)
- [License (GPL-3.0-or-later)](./LICENSE)
