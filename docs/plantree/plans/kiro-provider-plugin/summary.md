# Kiro provider plugin · design summary

中文版：[summary_CN.md](summary_CN.md). Full documents, English: [design](README.md) · [roadmap](roadmap.md) · [implementation](implementation.md); 中文: [设计](README_CN.md) · [阶段计划](roadmap_CN.md) · [实施清单](implementation_CN.md).

## Decision

Kiro is not an OpenAI-compatible provider. Login is OIDC (Builder ID / IAM Identity Center / Google / GitHub, device code supported), generation is `POST https://runtime.{region}.kiro.dev/generateAssistantResponse`, and the response is an AWS binary event stream (`application/vnd.amazon.eventstream`), not SSE.

That makes it a **plugin**, not an `openai-compatibility` block or a built-in provider:

- the plugin owns every Kiro protocol detail: request body, frame decoding, usage fields, error classification;
- the host keeps credential selection, cooldown, retry, accounting, management UI, and client-facing protocol;
- **M0–M6 need no host core changes**, and any host defect found on the way becomes its own issue rather than a workaround inside the plugin.

## Capability map

| Capability | Required | Role |
| --- | --- | --- |
| `AuthProvider` | yes | Parse auth files, device-code login, token refresh |
| `Executor` | yes | Build the Kiro request; decode the event stream into SSE |
| `ModelProvider` | yes | Model list, context windows, thinking levels |
| `UsageParser` | yes | Parse Kiro's own `tokenUsage` (schema 11) |
| `ProviderProfiles` | recommended | `{provider:"kiro", display_name:"Kiro", web_search:false}` |
| `QuotaProvider` | optional | Monthly usage in the management UI |

Client-facing protocol covers OpenAI chat, OpenAI responses, and Anthropic messages: the executor declares `openai` and `claude` input and output formats and emits the shape the request asked for.

## Facts versus capture items

**Verified from public material**: the OIDC endpoints and both grants, the device-code flow, the runtime generation endpoint, the mandatory request headers (`Accept`, `x-amzn-kiro-agent-mode`, `amz-sdk-invocation-id`, and the rest), the event stream being binary frames, and the legacy `q.*` / `codewhisperer.*` endpoints answering 403 `FEATURE_NOT_SUPPORTED`.

**Must come from one real capture (M0 gate)**:

1. the exact `conversationState` request fields (history, current message, context);
2. response event names and payload fields (content deltas, tool calls, metadata);
3. `tokenUsage` field names and units;
4. the model ID list and context windows;
5. whether `profile_arn` is mandatory;
6. refresh token lifetime and whether it rotates.

Rule: nothing unconfirmed in M0 reaches production code, and an open item blocks the one milestone that needs it.

## Milestones

| Milestone | Goal | Closing criterion |
| --- | --- | --- |
| M0 protocol freeze | Capture report committed, open items at zero | The report alone lets someone reproduce the call with curl |
| M1 skeleton | Plugin loads, profile and models visible | `c-shared` build succeeds on both platforms |
| M2 non-streaming loop | A real account serves both OpenAI and Anthropic | 401 / 429 / 5xx all reproducible |
| M3 streaming | Correct decoding, truncation and cancellation | Streaming content matches non-streaming; fuzz passes |
| M4 login and refresh | Device-code login in the management UI, refresh without restart | 50 concurrent requests across expiry, no 401 storm |
| M5 usage and classification | Exact accounting, classification matrix green | 100 requests matching upstream usage exactly |
| M6 hardening and release | Scenarios + stress + `-race` + rollback drill | D1–D8 all pass |

Work is estimated in sessions: M0 1–2, M1 1, M2 2, M3 2–3, M4 2, M5 2, M6 2.

## Definition of done

D1 device-code login works and survives restart · D2 refresh does not disturb in-flight requests · D3 streaming matches non-streaming · D4 usage matches upstream · D5 a 429 cools one account only, a 5xx fails over, a retired endpoint cools nothing · D6 200 sustained concurrent requests with exact accounting and no goroutine growth · D7 `-race` clean · D8 rollback recovers within a minute.

## Tests and deliverables

Unit tests (decoding, mapping, refresh, usage) → contract tests (classification matrix) → scenario tests (round robin, failover, cooldown recovery, truncation, fuse, reconfigure) → stress tests (sustained concurrency, long outage, half-hour window, burst, partial degradation, slow upstream, repeated cooldown). All of them build event-stream frames with a mock upstream, so nothing touches the network, and CI runs `-race`.

## Drift defence ([README §6.4](README.md#64-drift-guard))

Four implementable lines, not a risk-table entry:

1. **Tolerant parsing**: unknown event types are skipped and counted, unknown usage fields stay zero and are counted, and only structural damage (frame length or CRC) raises `stream_truncated`. Upstream adding a field does not break service.
2. **Endpoint list and retirement detection**: `runtime-endpoints` is ordered; `403 FEATURE_NOT_SUPPORTED` or `410` marks only that endpoint unavailable and the next one serves; an exhausted list reports a configuration error (`request_scoped`) and **never cools an account**.
3. **Active probe**: one after registration, one after reconfigure, one after an endpoint switch; failures warn without blocking or affecting credentials, and results cache for `probe-interval`.
4. **Configuration-level recovery**: a new endpoint plus a reconfigure, with no restart and no new login. Only a request-body field change needs a release, and body construction lives in one file.

Log events: `drift.endpoint_retired`, `drift.endpoints_exhausted`, `drift.unknown_event`, `drift.unknown_field`, `drift.probe_failed`. Tests cover U-G1..G5 plus an M6 drift drill that reconfigure-to-serving in under a minute.

## Risks

Another protocol move (the `q.*` → `runtime.*` change already happened once): endpoints and headers are configuration, and legacy-endpoint errors report as configuration problems instead of cooling credentials. Refresh races: single-flight inside the plugin. Event-stream boundaries (split prefixes, bad CRCs): pure-function decoder plus fuzz corpus. Shared-account compliance: a per-account concurrency cap, an honest user agent, and no token sharing across accounts.

## What is needed from you

1. A working Kiro account for the M0 capture (one login is enough).
2. The raw response bytes of one `generateAssistantResponse` call (redacted) and one token response.
3. The account type (Builder ID / Identity Center / Google / GitHub), which decides login and the `profile_arn` branch.
4. The model names to expose and whether a `kiro/` prefix is wanted.
