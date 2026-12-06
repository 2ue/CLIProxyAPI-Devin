# Kiro provider plugin

中文版：[README_CN.md](README_CN.md)

Scope: a first-class `kiro` provider for this deployment, delivered as a plugin
(the host loads it from `plugins/`) instead of built-in code. Covers login,
credential refresh, request execution, streaming, usage accounting, tests,
release and rollback.

Read [docs/plugins.md](../../../plugins.md) for the host contract this design
builds on. Status: **design only, no implementation started.**

- [Roadmap](roadmap.md) — milestones, deliverables, exit criteria
- [Implementation](implementation.md) — file-by-file build plan, contracts, test matrix
- [Summary (English)](summary.md) · [中文速览](summary_CN.md)

## 1. Decision

Kiro accounts are not OpenAI-compatible: authentication is OIDC (Builder ID,
IAM Identity Center, Google, GitHub), and generation is
`POST https://runtime.{region}.kiro.dev/generateAssistantResponse` returning an
AWS event stream (`application/vnd.amazon.eventstream`), not SSE.

| Option | Verdict | Why |
| --- | --- | --- |
| `openai-compatibility` config entry | Rejected | No OAuth, no event-stream decoding, no per-account quota semantics |
| Built-in provider in `internal/runtime/executor` | Rejected | Requires host code changes and releases for every protocol fix; AGENTS.md keeps `internal/translator/` and executor changes under review |
| Plugin (this design) | **Chosen** | Host already ships the needed seams: `AuthProvider`, `Executor`, `ModelProvider`, `UsageParser`, `ProviderProfiles`; plugin ships independently of the host binary |

Consequences:

- The plugin owns Kiro's wire protocol, its event-stream decoder, its usage
  mapping, and its error classification.
- The host keeps scheduling, cooldown, retries, accounting, management surfaces,
  and the client-facing API. No host change is planned for M0–M5.
- Any host gap discovered during implementation is raised as a separate issue
  with a reproducer, not worked around silently.

## 2. Facts and unknowns

Facts below are taken from public documentation and third-party clients, and are
**not yet verified against this deployment's own capture**. Unknowns are called
out as such; nothing in this design depends on guessing a field name — each
unknown has a verification step in [M0](roadmap.md#m0--protocol-freeze).

### Known

| Area | Fact |
| --- | --- |
| Identity | OIDC device authorization; endpoints `https://oidc.{region}.amazonaws.com`; public client; grants `urn:ietf:params:oauth:grant-type:device_code` and `refresh_token` |
| Login methods | AWS Builder ID, IAM Identity Center, Google, GitHub; device flow is used by `kiro-cli` on headless/remote hosts |
| Generation endpoint | `https://runtime.{region}.kiro.dev/generateAssistantResponse` |
| Legacy endpoints | `q.{region}.amazonaws.com`, `codewhisperer.{region}.amazonaws.com` answer `403 FEATURE_NOT_SUPPORTED` with "This version of Kiro is no longer supported" |
| Request headers | `Accept: application/vnd.amazon.eventstream`, `Content-Type: application/json`, `x-amzn-kiro-agent-mode`, `amz-sdk-invocation-id`, `amz-sdk-request`, `x-amz-user-agent` (Rust SDK style), `x-amzn-codewhisperer-optout` |
| Response framing | AWS event stream: binary frames with prelude, headers, payload, CRC32 |
| Downstream protocol | Third-party integrations expose Kiro models on Anthropic Messages semantics |
| Host contract | `sdk/pluginabi.SchemaVersion = 11`; capabilities `provider_profiles` and `usage_parser` are available; `AuthProvider` device-style login maps to `auth.login.start` / `auth.login.poll` |

### Unknown until captured

| Unknown | Why it matters | Verification |
| --- | --- | --- |
| Exact `conversationState` request body shape (history items, current message, user input message context) | Executor cannot build a valid body | M0: capture one request from `kiro-cli` with `--verbose` or a loopback proxy |
| Exact event names and payload fields in the response stream (content deltas, tool use, metadata/`tokenUsage`) | Streaming mapping and usage accounting | M0: capture one full streamed response, hex-dump the raw frames |
| `tokenUsage` field names and units | Accounting accuracy (never fabricate) | M0: same capture, decode the metadata frame |
| Model identifiers and context windows | Model catalog and client-facing names | M0 + M1: capture `ListAvailableModels`-equivalent or read from `kiro-cli` |
| Whether `profile_arn` is required on generate calls | Some gateways reject without it | M0: replay with and without |
| Refresh token lifetime and rotation rules | Refresh cadence and credential invalidation | M0/M4: observe token responses; do not assume rotation |
| Browser-based login callback (loopback port) availability | Simpler login UX than device flow | M4: try `localhost` redirect once; device flow stays the baseline |

Rule: an unknown that cannot be resolved in M0 blocks the milestone that needs
it. No placeholder field names reach production code.

## 3. Goals and acceptance

### Goals

1. A Kiro account can be added either by device-flow login through management or
   by dropping an auth file, and is used without restarting the host.
2. Both streaming and non-streaming requests work over the client's chosen
   protocol (OpenAI chat completions, OpenAI responses, Anthropic Messages).
3. Token accounting is accurate: input, output, cache read and cache write come
   from Kiro's own numbers, never estimated.
4. Failures are classified so the host does the right thing: quota exhaustion
   cools only that account, transient transport errors fail over, retired
   endpoints do not burn accounts, truncation is reported.
5. Everything above is covered by unit, contract, scenario, and stress tests that
   run in CI without network access.

### Non-goals (this design)

- No host core changes; no new plugin ABI version.
- No multi-region orchestration, no AWS SigV4 signing (Kiro uses bearer tokens).
- No image/video endpoints if Kiro has none.
- No attempt to replicate Kiro IDE features (agent tools beyond what the wire
  protocol exposes).

### Definition of done

| # | Criterion | Verified by |
| --- | --- | --- |
| D1 | Device-flow login creates a working credential and survives host restart | M4 acceptance script |
| D2 | Refresh rotates tokens without dropping in-flight requests | M4 test `refresh-during-load` |
| D3 | Non-stream and stream produce byte-identical client-visible content for the same prompt (modulo framing) | M2/M3 golden comparison |
| D4 | Usage records match the upstream's own token numbers exactly on 100 consecutive requests | M5 accounting test |
| D5 | 429 cools exactly one credential; 5xx fails over; retired endpoint does not cool | M5 classification matrix |
| D6 | 200 concurrent sustained requests complete with correct accounting and no goroutine growth | M6 stress suite |
| D7 | `-race` clean on the full plugin suite | M6 CI gate |
| D8 | Rollback to the previous plugin build restores service in under one minute | M6 rollback drill |

## 4. Architecture

### 4.1 Components

```mermaid
flowchart LR
  subgraph client[Clients]
    c1[OpenAI chat]
    c2[OpenAI responses]
    c3[Anthropic messages]
  end
  subgraph host[CLIProxyAPI host]
    api[internal/api]
    cond[cliproxy.auth conductor<br/>selection, cooldown, retry]
    usage[usage accounting]
    mgmt[management surface]
  end
  subgraph kiro[kiro plugin]
    auth[AuthProvider<br/>device flow + refresh]
    exec[Executor<br/>request build + event-stream decode]
    models[ModelProvider]
    up[UsageParser]
    prof[ProviderProfiles]
  end
  kiroidp[(OIDC<br/>oidc.region.amazonaws.com)]
  kirort[(runtime.region.kiro.dev)]

  c1 --> api --> cond --> exec
  c2 --> api
  c3 --> api
  cond --> auth
  cond --> usage --> up
  mgmt --> auth
  auth -->|device code, refresh_token| kiroidp
  exec -->|generateAssistantResponse| kirort
  models --> cond
  prof --> cond
```

The plugin is one shared library. All five capabilities live in one process and
share one HTTP/2 connection pool.

### 4.2 Request path

```mermaid
sequenceDiagram
  participant C as Client
  participant A as internal/api
  participant M as conductor
  participant E as plugin Executor
  participant K as Kiro runtime
  participant U as usage

  C->>A: POST /v1/chat/completions (model kiro/...)
  A->>M: Execute / ExecuteStream
  M->>M: pick credential (cooldown-aware)
  M->>E: executor.execute(_stream)
  E->>E: build conversationState, headers
  E->>K: POST generateAssistantResponse
  K-->>E: AWS event-stream frames
  E->>E: decode frames, map to SSE events
  E-->>M: chunks (data: {...})
  M-->>A: translated chunks
  A-->>C: SSE
  M->>U: usage record
  U->>U: usage.parse(phase, payload) per event
```

Key properties:

- Decoding state is per request. No shared mutable state between requests, so
  concurrency needs no locking beyond the SDK's own pools.
- The executor never applies timeouts after the upstream connection is
  established (AGENTS.md rule); cancellation follows the client context.
- The conductor keeps ownership of retries and cooldown; the plugin only reports
  classification.

### 4.3 Login path (device flow)

```mermaid
sequenceDiagram
  participant U as User
  participant MG as management UI
  participant P as plugin AuthProvider
  participant O as OIDC

  U->>MG: add Kiro account
  MG->>P: auth.login.start
  P->>O: register client + device authorization
  O-->>P: verification_uri, user_code, interval
  P-->>MG: URL + code (+ expires_at)
  U->>O: open URL, enter code
  loop every interval (bounded, backoff on slow_down)
    MG->>P: auth.login.poll
    P->>O: token request (device_code)
    O-->>P: pending | slow_down | access_token + refresh_token
  end
  P-->>MG: success + Auth storage
  MG->>MG: persist auth file
```

Rules:

- Poll interval honors `interval`, backoff on `slow_down`, hard stop at
  `expires_in`; never poll faster than once per second.
- Tokens are persisted only through the host (`AuthData.StorageJSON`); the plugin
  never writes files itself.
- Logs carry account label and profile ARN fingerprint prefix only — never tokens.

## 5. Interfaces

### 5.1 Identity and formats

| Item | Value |
| --- | --- |
| Provider key | `kiro` |
| Credential `type` in auth files | `kiro` |
| Executor input formats | `openai`, `claude` (accepted from the host after translation) |
| Executor output formats | `openai`, `claude` — chosen to match the requested format |
| Client-visible models | `kiro/<kiro-model-id>` through the host's prefix routing; alias support via existing config |

Emitting the requested format avoids lossy round-trips: an Anthropic client gets
Anthropic events, an OpenAI client gets `chat.completion.chunk`.

### 5.2 AuthProvider

| Method | Contract |
| --- | --- |
| `auth.identifier` | Returns `kiro` |
| `auth.parse` | Accepts `{type:"kiro", access_token, refresh_token, profile_arn, region, expires_at}`; rejects files without a refresh token or region with a remediation message; returns one `AuthData` whose `StorageJSON` is the normalized document |
| `auth.login.start` | Starts device authorization; returns `URL`, user code, `ExpiresAt`, and the host-facing state blob |
| `auth.login.poll` | Returns `pending`, `slow_down`, `success` (+auth), or `error` |
| `auth.refresh` | Exchanges `refresh_token`; returns updated `StorageJSON` and `NextRefreshAfter` = `expires_at - 5m` (never in the past) |

Failure semantics: a 400/401 from the token endpoint marks the credential as
requiring re-login (error surfaced, no retry storm); network failures are
transient and retried by the host's refresh loop.

### 5.3 Executor

| Method | Contract |
| --- | --- |
| `executor.identifier` | Returns `kiro` |
| `executor.execute` | One non-streamed request; returns the client-format body plus `Content-Type` |
| `executor.execute_stream` | Returns a chunk channel emitting client-format SSE frames; the terminal condition is either a normal close or an error chunk classified as `stream_truncated` |
| `executor.count_tokens` | `not_implemented` in M2–M5; the host falls back to its own estimate |

Request construction is specified in [implementation.md](implementation.md#3-executor).
Transport rules: no timeouts after connect, one HTTP client per credential proxy
setting, `Accept: application/vnd.amazon.eventstream`, request id per attempt.

### 5.4 UsageParser

Declared formats: the executor output formats. Phases:

| Phase | Plugin behavior |
| --- | --- |
| `response` | Parse the metadata/usage event inside the assembled body |
| `stream_event` | Return only the counters that event carries (usually the metadata frame) |
| `stream_ttft` | `FirstToken: true` on the first content delta |

Mapping (field names confirmed in M0):

| Kiro | UsageDetail |
| --- | --- |
| `uncachedInputTokens` | `InputTokens` |
| `cacheReadInputTokens` | `CacheReadTokens` + `CachedTokens` |
| `cacheWriteInputTokens` | `CacheCreationTokens` |
| `outputTokens` | `OutputTokens` |
| total (reported or summed) | `TotalTokens` |
| reasoning split, when reported | `ReasoningTokens` |

Unknown or absent counters stay zero; the plugin logs once per request at debug
level and never invents numbers.

### 5.5 Model catalog and profile

`model.static` returns the Kiro model list with context window and thinking
levels where known. `ProviderProfiles` publishes:

```json
{ "provider": "kiro", "display_name": "Kiro", "web_search": false }
```

`web_search: false` is deliberate: Kiro has no native search passthrough in this
integration, and an explicit answer is better than an unknown capability.

### 5.6 Optional capabilities

| Capability | Milestone | Value |
| --- | --- | --- |
| `QuotaProvider` | M5 (stretch) | Monthly usage/quota view in management |
| `ManagementAPI` | M5 (stretch) | Per-account diagnostics route |
| `CommandLinePlugin` | deferred | A `--kiro-login` flag would duplicate device flow |

## 6. Wire protocol detail

### 6.1 Event stream framing

```
prelude:  total_len(4) headers_len(4) prelude_crc(4)
headers:  repeated (name_len(1) name value_type(1) value)
payload:  payload_len bytes  (payload_len = total_len - headers_len - 16)
trailer:  message_crc(4)
```

Decoder rules (all covered by unit tests in
[implementation.md](implementation.md#5-test-matrix)):

1. Buffer until `total_len` bytes are available; a frame may span chunks.
2. Validate both CRCs; on mismatch, fail the request with `stream_truncated`
   rather than emitting torn content.
3. Reject `total_len` above a hard ceiling (default 8 MiB) to bound memory.
4. Only string (`type 7`) and byte-array (`type 6`) header values are read;
   unknown header types are skipped.
5. Unknown event types are ignored but counted; a run of only-unknown events that
   ends without a terminal frame is `stream_truncated`.
6. Decoding is a pure function of bytes; no I/O inside the decoder.

### 6.2 Client-visible SSE

| Requested format | Frames emitted |
| --- | --- |
| `openai` | `data: {"choices":[{"delta":...}]}\n\n`, final `data: [DONE]` |
| `claude` | `event: <type>` + `data: {...}` per Anthropic Messages event, ending with `message_stop` |

The plugin emits whole frames; the host handles downstream framing and usage.

### 6.3 Error classification

| Upstream condition | Plugin returns | Host effect |
| --- | --- | --- |
| HTTP 429, monthly/quota limit | `credential_quota` (+ `Retry-After` when present) | cools that credential only |
| HTTP 429, throttle burst | `transient_rate_limit` | brief backoff, may retry same credential |
| HTTP 401/403 invalid token | plain error with status 401 | refresh/re-login path, no cooling storm |
| HTTP 403 `FEATURE_NOT_SUPPORTED` (retired endpoint) | `request_scoped` + explicit message | no cooldown, surfaces a configuration error |
| HTTP 5xx, reset, DNS | `transient_transport` | fail over to the next credential |
| Stream ends without terminal frame | `stream_truncated` | reported to the client, credential not cooled |
| Client cancel | context error | `connection_lifecycle`, no cooldown |

Every classification is asserted in the M5 matrix test with a mock upstream that
produces the raw condition.

### 6.4 Drift guard

The upstream protocol already changed once (`q.*` / `codewhisperer.*` →
`runtime.*`, with an explicit `403 FEATURE_NOT_SUPPORTED`). The plugin must
survive the next change with degradation instead of an outage, and recovery must
not require a release.

Four defenses, listed in the order they trigger:

**1. Tolerant decoding.** Additions must never break a running service:

- Unknown event types are skipped and counted (`drift.unknown_event`).
- Unknown or missing usage counters stay zero and are counted
  (`drift.unknown_field`); no request fails and no number is invented.
- Missing optional headers or fields are tolerated. Only structural violations
  (frame length, CRC) fail a response, and only as `stream_truncated`.

**2. Endpoint list with retirement detection.**

```yaml
plugins:
  configs:
    kiro:
      runtime-endpoints:                    # ordered; first healthy entry wins
        - "https://runtime.{region}.kiro.dev"
        - "https://q.{region}.amazonaws.com" # legacy fallback, optional
```

- A retired endpoint answers `403 FEATURE_NOT_SUPPORTED` (or `410`). The plugin
  marks that endpoint unavailable **for this process**, never touches
  credentials, and continues with the next entry.
- Exhausting the list returns `request_scoped` with an actionable message
  ("upstream endpoint retired; update plugins.configs.kiro.runtime-endpoints"),
  never `credential_quota`: accounts must not be cooled for a host-side problem.
- Endpoint state is in memory and re-evaluated after a successful probe or a
  `plugin.reconfigure`.

**3. Active probe.** After registration, after `plugin.reconfigure`, and after
any endpoint switch, the plugin sends one minimal non-streaming request through
the first enabled endpoint:

- Success marks the endpoint healthy for `probe-interval` (default 10 minutes),
  re-checked lazily afterwards.
- Any failure is a warning only: requests keep flowing through the list, the
  probe never blocks a request, and it never cools a credential.

**4. Configuration-level recovery.**

| Drift shape | Recovery |
| --- | --- |
| New endpoint | edit `runtime-endpoints`, then reconfigure; no restart, no re-login |
| Changed headers or SDK version string | edit the `user-agent` / `client-version` config fields |
| Changed body field | plugin release; the body builder lives in one file so the diff stays small |
| Changed usage fields | plugin release, or leave them zero (accounting shows the gap instead of a wrong number) |

Diagnostics, all through the host log:

| Event | Fields | Meaning |
| --- | --- | --- |
| `drift.endpoint_retired` | endpoint, status, body code | an endpoint was retired; another is in use |
| `drift.endpoints_exhausted` | list | every endpoint is retired; configuration change needed |
| `drift.unknown_event` | event type, request id | protocol added an event the plugin ignores |
| `drift.unknown_field` | scope (`usage` / `stream`), field | protocol added a field the plugin ignores |
| `drift.probe_failed` | endpoint, error class | the endpoint answered, but not as expected |

## 7. Reliability and concurrency

- **Fusing.** A panic in any callback fuses the plugin; the host unregisters its
  profiles and usage parsers. The plugin must therefore keep per-request state
  local and recoverable, and must not panic on malformed upstream frames.
- **Reload.** Identity checks mean a reloaded build cannot answer for the old
  one; in-flight requests complete on the old client, new ones use the new build.
- **Concurrency model.** One goroutine per request decode loop; no global locks;
  shared caches (if any) are read-mostly with sync.Map or RWMutex.
- **Backpressure.** The chunk channel is bounded; a slow downstream consumer
  blocks the decoder rather than buffering without limit.
- **Resource ceilings.** Max frame size, max response bytes per request (default
  64 MiB), max concurrent streams per credential (config field, default 8).

## 8. Observability

Structured logs (host `host.log` callback or stderr):

| Event | Fields |
| --- | --- |
| `login.start` / `login.poll` | method, account label, state, latency |
| `refresh` | account, old/new expiry, outcome |
| `execute` | request id, model, credential fingerprint, upstream status, ttfb, total |
| `stream.decode.error` | request id, frame index, reason (crc/length/unknown) |
| `usage.parse` | request id, phase, counters found |

Never logged: access token, refresh token, full profile ARN (only a short hash).

Diagnostics switch `plugins.configs.kiro.debug-frames: true` dumps frame headers
(not payloads) at debug level for field-name discovery during M0–M2.

## 9. Security

- Tokens at rest only inside the host's auth store; the plugin receives them per
  call through `ExecutorRequest.AuthAttributes`/`StorageJSON`.
- No token in URLs; no token in error strings returned to clients.
- Region and endpoint come from config/credential, not from request input, so a
  client cannot redirect traffic to an arbitrary host.
- Endpoint allowlist: `runtime.{region}.kiro.dev` and `oidc.{region}.amazonaws.com`
  only; anything else is refused at build time of the request.

## 10. Risks

| Risk | Impact | Mitigation |
| --- | --- | --- |
| Protocol drifts again (as it did from `q.*` to `runtime.*`) | Provider stops working | Drift guard (§6.4): tolerant decoding, endpoint list with retirement detection, active probe, and configuration-level recovery without a release |
| Field names differ from public clients | M0 blocked | M0 is capture-gated; no code before fields are confirmed |
| Token refresh races under load | 401 storms | Single-flight refresh per credential inside the plugin; host refresh deferral already exists |
| Event-stream edge cases (split prelude, CRC mismatch) | Torn output | Pure decoder with property tests and fuzz corpus |
| Long generations exceed client patience | Client cancels | Cancellation propagates through context; decoder exits without leaks |
| Account sharing / ToS | Account bans | Per-credential concurrency ceiling, honest user-agent, no token pooling across accounts |

## 11. Open questions

1. Does Kiro require a `profile_arn` on generate calls for Identity Center
   accounts, or is it only for usage reporting? (M0)
2. Are there per-model rate limits distinct from the monthly quota? (M5; affects
   `transient_rate_limit` vs `credential_quota`)
3. Is there a supported `count_tokens`-equivalent? (post-M5 if yes)
4. Does the runtime accept `Accept-Encoding: identity` only, or gzip as well?
   (affects decoder tests)
5. Should a second Kiro endpoint region be selectable per credential? (config
   field exists; enable only if M0 shows region-scoped accounts)

## Appendix A — Reference material

- Host contract: [docs/plugins.md](../../../plugins.md)
- Reference plugin: `examples/plugin/provider-profile`
- Scenario and stress harness: `internal/pluginhost/provider_plugin_scenarios_test.go`,
  `internal/pluginhost/provider_plugin_stress_test.go`
- Kiro CLI authentication and device flow: <https://kiro.dev/docs/getting-started/authentication/>
- Kiro CLI commands: <https://kiro.dev/docs/reference/cli-commands/>

## Appendix B — Glossary

| Term | Meaning |
| --- | --- |
| event stream | AWS binary framing (`application/vnd.amazon.eventstream`) used by Kiro responses |
| device flow | OIDC flow where the user approves a code in a browser while the client polls for a token |
| credential | One Kiro account: tokens plus region and profile identity |
| fuse | Host action that disables a plugin after an unrecovered panic |
| profile | Provider-level declaration (`provider_profiles`) the host consults for capability answers |
