# Roadmap

中文版：[roadmap_CN.md](roadmap_CN.md)

Design: [README.md](README.md) · Implementation: [implementation.md](implementation.md)

Seven milestones. M0 is capture-gated: nothing is coded until the protocol facts
it produces are recorded. Every later milestone ends with a demonstrable
behavior, not a merged file.

## Overview

| Milestone | Goal | Exit gate | Host changes |
| --- | --- | --- | --- |
| M0 | Protocol freeze | Capture report committed; every unknown resolved or explicitly deferred | none |
| M1 | Buildable skeleton that registers | Plugin loads, publishes `kiro` profile and model list, executor returns a canned response | none |
| M2 | Non-streaming end-to-end | Real account answers one OpenAI chat and one Anthropic message request | none |
| M3 | Streaming end-to-end | Same prompt streamed matches non-streamed content; decoder fuzz corpus green | none |
| M4 | Login and refresh | Device-flow login in management; refresh under load without 401s | none |
| M5 | Usage, classification, quota surface | Accounting exact on 100 requests; classification matrix green; optional quota view | none |
| M6 | Hardening and release | Stress + `-race` + rollback drill green; tagged build published | none |

Effort is expressed in working sessions, not dates; each session is a focused
block with a written outcome.

| Milestone | Sessions (est.) | Blocking dependency |
| --- | --- | --- |
| M0 | 1–2 | One working Kiro account and one capture |
| M1 | 1 | M0 |
| M2 | 2 | M1 |
| M3 | 2–3 | M2 |
| M4 | 2 | M2 (flow), M0 (token fields) |
| M5 | 2 | M3, M4 |
| M6 | 2 | M5 |

## M0 — Protocol freeze

**Goal.** Replace every "unknown" in [README §2](README.md#2-facts-and-unknowns)
with an observed fact.

Deliverables:

1. `capture/` folder committed with **redacted** artifacts: one login token
   response, one `generateAssistantResponse` request, one full streamed response
   as raw bytes (`.bin`) plus a decoded frame dump (`.txt`).
2. `capture/REPORT.md`: request body shape, required headers, event names, the
   metadata frame's usage fields with units, model identifiers, and whether
   `profile_arn` is required.
3. Updated [README §2](README.md#2-facts-and-unknowns) with confirmed facts, and
   any design correction called out explicitly (a design change is allowed at M0
   only).

Exit gate: a reviewer can build the request from `REPORT.md` alone and get a
valid response with `curl`.

Risks: no capture possible → stop and report; do not proceed on guesses.
Rollback point: nothing shipped, delete the plan folder if abandoned.

## M1 — Skeleton

**Goal.** A library the host loads and lists.

Deliverables:

1. `examples/plugin/kiro/go/` module: `main.go` (C ABI + method dispatch),
   `register.go` (schema 11 payload with `provider_profiles`, `usage_parser`),
   `models.go` (static catalog from M0).
2. Executor returns a canned OpenAI completion so the wiring is observable.
3. `docs/` note on how to build and install it for local testing.
4. Host-side check: profile visible (`providercaps`), model listed, request
   served.

Exit gate: `go build -buildmode=c-shared` succeeds on Linux and Windows; host log
shows the plugin registered and the `kiro` profile published; one request returns
the canned body.

Risks: none material. Rollback: remove the plugin file from `plugins.dir`.

## M2 — Non-streaming end-to-end

**Goal.** Real traffic, one shot at a time.

Deliverables:

1. `auth.parse` for the documented auth file; `execute` builds the real body and
   sends it to the runtime endpoint.
2. Response mapping to the client format (both `openai` and `claude`).
3. Error mapping for 401/403/429/5xx/retired-endpoint, asserted by unit tests
   with a mock upstream.
4. Endpoint list with retirement detection ([README §6.4](README.md#64-drift-guard)):
   a retired endpoint is skipped, never cools a credential, and exhaustion
   reports a configuration error.
5. `auth.refresh` implemented (needed to keep a manual token alive).

Exit gate: one OpenAI `chat/completions` and one Anthropic `messages` request
succeed against a real account; the three failure classes are reproduced with the
mock upstream; a mock retired endpoint falls through to the next entry without
cooling the credential.

Risks: body shape differs per account class (Builder ID vs Identity Center) →
cover both if M0 saw both; otherwise document the gap.

## M3 — Streaming

**Goal.** Streaming is the default path and is correct.

Deliverables:

1. Event-stream decoder per [README §6.1](README.md#61-event-stream-framing), with
   CRC and split-frame tests plus a fuzz corpus.
2. Chunk mapping to SSE for both output formats; TTFT flagging.
3. Truncation handling: end without terminal frame → `stream_truncated`.
4. Cancellation: client cancel stops reading and closes the upstream body.
5. Tolerant decoding: unknown event types and unknown usage fields are skipped and
   counted, never fail a response ([README §6.4](README.md#64-drift-guard)).

Exit gate: for a fixed prompt, streamed content equals non-streamed content
(text and stop reason); a corrupted frame yields `stream_truncated` and no torn
output; cancel leaves no goroutine.

Risks: Kiro may stream tool-use or thinking payloads that need their own mapping;
if M0 shows them, they are in scope for M3, otherwise deferred with a note.

## M4 — Login and refresh

**Goal.** A person can add an account without touching tokens by hand.

Deliverables:

1. `auth.login.start` / `auth.login.poll` device flow with interval handling,
   `slow_down` backoff, and expiry.
2. Management flow verified end to end (URL + code shown, success creates the
   credential).
3. Single-flight refresh inside the plugin; `NextRefreshAfter` set 5 minutes
   before expiry.
4. Refresh-under-load test: 50 concurrent requests across a token expiry.

Exit gate: a fresh account is added through management and serves traffic;
expiring a token mid-load produces no 401 storm and no dropped request.

Risks: browser-loopback login is not assumed; device flow is the baseline.

## M5 — Accounting, classification, quota

**Goal.** Numbers and failure semantics are trustworthy.

Deliverables:

1. `usage.parse` per [README §5.4](README.md#54-usageparser) with the mapping
   table, asserted against captured payloads.
2. Full classification matrix ([README §6.3](README.md#63-error-classification))
   with a scripted mock upstream.
3. Provider profile finalized (`web_search: false`), display name, model catalog
   with context windows.
4. Drift diagnostics: `drift.*` log events plus the startup/reconfigure probe
   ([README §6.4](README.md#64-drift-guard)).
5. Stretch: `QuotaProvider` for monthly usage; otherwise deferred with a note.

Exit gate: 100 consecutive requests produce usage records equal to upstream
numbers; every classification row has a passing test; no credential is cooled by
a retired-endpoint error.

## M6 — Hardening and release

**Goal.** Ship it, and be able to take it back.

Deliverables:

1. Scenario suite mirroring
   `internal/pluginhost/provider_plugin_scenarios_test.go` (round robin, failover,
   cooldown/recovery, truncation, panic fuse, reconfigure).
2. Stress suite mirroring `internal/pluginhost/provider_plugin_stress_test.go`
   (sustained load, persistent outage, 30-minute window, burst, partial
   degradation, panic under load, slow upstream, cooling cycles).
3. CI job: build both platforms, run unit + scenario + stress, `-race`.
4. Release note with install/rollback commands; build published where the
   deployment pulls plugins from.
5. Rollback drill performed and timed.
6. Drift drill: point the plugin at a retired endpoint, re-configure the endpoint
   list, and confirm service returns without a restart or a re-login.

Exit gate: all of D1–D8 in [README §3](README.md#definition-of-done) pass; CI
green; rollback drill and drift drill both under one minute from config edit to
serving traffic.

## Deferred

| Item | Reason | Trigger to revisit |
| --- | --- | --- |
| `count_tokens` | No upstream equivalent confirmed | M0 finds one |
| Native web search passthrough | Not exposed by the integration | Kiro ships it |
| Multi-region failover per account | One region per credential is enough now | Accounts in several regions |
| Command-line login flag | Management device flow covers it | Automation asks for CLI login |
| Image endpoints | Not part of Kiro's API surface | Kiro adds them |
