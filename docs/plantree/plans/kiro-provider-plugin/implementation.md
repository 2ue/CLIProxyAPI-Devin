# Implementation

中文版：[implementation_CN.md](implementation_CN.md)

Design: [README.md](README.md) · Roadmap: [roadmap.md](roadmap.md)

Everything here is a build plan. Field names marked **(M0)** are placeholders
that the protocol capture replaces before code is written; they appear in this
document so the shape of the work is clear, not to be copied.

## 1. Layout

```
examples/plugin/kiro/go/
  go.mod                       module github.com/2ue/cliproxyapi-kiro-plugin
  main.go                      C ABI exports, envelope handling, method dispatch
  register.go                  schema 11 registration, capability + profile payload
  auth.go                      auth file parsing, device flow, refresh
  oidc.go                      OIDC client (register client, device auth, token)
  executor.go                  request build, HTTP call, response assembly
  endpoints.go                 ordered endpoint list, retirement state, selection
  probe.go                     cheap liveness probe after register/reconfigure
  decode.go                    AWS event-stream decoder (pure)
  map_openai.go                event -> chat.completion(.chunk)
  map_claude.go                event -> Anthropic Messages events
  usage.go                     usage.parse phases and counter mapping
  models.go                    static model catalog
  errors.go                    error classification helpers
  decode_test.go               unit + fuzz tests for the decoder
  map_test.go                  golden mapping tests
  usage_test.go                accounting tests
  auth_test.go                 refresh single-flight, parse validation
  internal/mockkiro/           mock upstream: frame builder + scripted server
    server.go
    frames.go
  scripts/build.sh             linux/darwin build (c-shared)
  scripts/build.ps1            windows build (dll)
  README.md                    install, configure, troubleshoot
```

`internal/mockkiro` is test-only but lives in the module so scenario tests can
reuse the frame builder without exporting it to the host.

## 2. Registration payload (schema 11)

`plugin.register` and `plugin.reconfigure` return the same payload:

```json
{
  "schema_version": 11,
  "metadata": {
    "Name": "kiro",
    "Version": "0.1.0",
    "Author": "2ue",
    "GitHubRepository": "https://github.com/2ue/cliproxyapi-kiro-plugin",
    "Logo": "",
    "ConfigFields": [
      {"Name": "region", "Type": "string", "Default": "us-east-1",
       "Description": "AWS region for the OIDC and runtime endpoints"},
      {"Name": "runtime-endpoints", "Type": "array",
       "Default": ["https://runtime.{region}.kiro.dev"],
       "Description": "Ordered generateAssistantResponse endpoints; a retired entry is skipped"},
      {"Name": "user-agent", "Type": "string", "Default": "",
       "Description": "Override the SDK-style user agent when the upstream revises it"},
      {"Name": "client-version", "Type": "string", "Default": "",
       "Description": "Version string embedded in x-amz-user-agent"},
      {"Name": "probe-interval", "Type": "integer", "Default": 600,
       "Description": "Seconds a successful endpoint probe stays valid"},
      {"Name": "max-concurrent-streams", "Type": "integer", "Default": 8,
       "Description": "Per-credential concurrency ceiling"},
      {"Name": "debug-frames", "Type": "boolean", "Default": false,
       "Description": "Log decoded frame headers (never payloads)"}
    ]
  },
  "capabilities": {
    "auth_provider": true,
    "executor": true,
    "executor_model_scope": "both",
    "executor_input_formats": ["openai", "claude"],
    "executor_output_formats": ["openai", "claude"],
    "model_registrar": true,
    "usage_parser": true,
    "provider_profiles": [
      {"provider": "kiro", "display_name": "Kiro", "web_search": false}
    ]
  }
}
```

Options are read from `plugins.configs.kiro` YAML on each lifecycle call and
re-parsed on `plugin.reconfigure`; no state survives a reconfigure unless it is
derived from config or credentials.

## 3. Executor

### 3.1 Request build

```go
// executor.go
func buildGenerateRequest(cfg options, auth credential, req pluginapi.ExecutorRequest) (payload []byte, headers http.Header, err error)
```

- Endpoint: the first healthy entry of `runtime-endpoints` (default
  `https://runtime.{region}.kiro.dev/generateAssistantResponse`); refuse any host
  outside the allowlist (`runtime.*.kiro.dev`, `q.*.amazonaws.com`,
  `oidc.*.amazonaws.com`). Endpoint selection and retirement live in
  `endpoints.go`; the executor asks it for one URL per attempt.
- Headers: `Content-Type: application/json`, `Accept:
  application/vnd.amazon.eventstream`, `x-amzn-kiro-agent-mode`,
  `amz-sdk-invocation-id` (UUIDv4 per attempt), `amz-sdk-request:
  attempt=1; max=1`, `x-amz-user-agent` (Rust SDK shape), `Authorization: Bearer
  <access_token>`, and `x-amzn-codewhisperer-optout: true` where applicable.
- Body: `conversationState` with preserved history from
  `pluginapi.ExecutorRequest` metadata (**M0** field names). History
  reconstruction is the riskiest mapping; M2 keeps it minimal (system + current
  user message) and M3 adds assistant turns and tool results.
- Retries: none inside the plugin. Retry policy belongs to the host.

### 3.2 Response assembly

```go
func executeNonStream(ctx context.Context, client *http.Client, payload []byte, headers http.Header) (body []byte, err error)
func executeStream(ctx context.Context, client *http.Client, payload []byte, headers http.Header) <-chan pluginapi.ExecutorStreamChunk
```

- Non-stream: read frames until the terminal event, assemble the client-format
  body, return it with `Content-Type: application/json`.
- Stream: decode frames incrementally and push mapped SSE frames into a bounded
  channel (capacity 8). The channel closes on terminal frame, on error, or on
  context cancellation. A decode error is delivered as a final chunk with `Err`
  classified `stream_truncated`.
- No timeout is applied after `client.Do` returns; the client context gives
  cancellation.

### 3.3 Error classification

```go
// errors.go
func classifyStatus(status int, body []byte) error
```

| Input | Returned error |
| --- | --- |
| 429 + quota wording | `pluginabi.ErrorCodeCredentialQuota`, `Retry-After` preserved |
| 429 + throttle wording | `pluginabi.ErrorCodeTransientRateLimit` |
| 401/403 (auth) | status-carrying error, no classification code |
| 403 + `FEATURE_NOT_SUPPORTED` | `pluginabi.ErrorCodeRequestScoped` with remediation text |
| 410, or 403 `FEATURE_NOT_SUPPORTED` on every endpoint | `pluginabi.ErrorCodeRequestScoped` ("endpoint retired") | configuration error, no cooldown |
| 5xx / transport | `pluginabi.ErrorCodeTransientTransport` |
| decode failure mid-stream | `pluginabi.ErrorCodeStreamTruncated` |

Quota versus throttle is decided from the response body's error code (**M0**
confirms the discriminator); when the body is unreadable the error defaults to
`transient_rate_limit`, which is the safe choice (no account cooling on a guess).

## 4. Event-stream decoder

```go
// decode.go
type frame struct {
    Headers map[string][]byte
    Payload []byte
}

type decoder struct {
    buf []byte
    maxFrame int
}

// push appends bytes and returns every complete frame, in order.
func (d *decoder) push(chunk []byte) ([]frame, error)
func (d *decoder) finish() ([]frame, error) // flush; empty buffer required
```

Algorithm:

1. Append the chunk to `buf`.
2. While `len(buf) >= 12`: read `total_len`, `headers_len`, `prelude_crc`.
   - `total_len < 16` or `total_len > maxFrame` → error (frame ceiling defect).
   - `headers_len + 16 > total_len` → error.
   - `crc32(buf[0:8]) != prelude_crc` → error.
3. If `len(buf) < total_len` → wait for more bytes.
4. `message_crc = buf[total_len-4:]`; validate `crc32(buf[0:total_len-4])`.
5. Slice headers, parse `(name_len, name, type, value)`; keep strings and byte
   arrays, skip other types.
6. Emit the frame, advance `buf` past `total_len`.
7. `finish()` returns an error if bytes remain (truncated tail).

Invariants the tests pin: no allocation proportional to `buf` growth beyond the
frame being decoded, no panic on any byte sequence (fuzz), CRC mismatch never
yields a partial frame to the mapper.

## 5. Test matrix

| ID | Test | Milestone | Asserts |
| --- | --- | --- | --- |
| U-D1 | `decode_test.go` single frame | M3 | headers + payload round-trip |
| U-D2 | frame split across chunks (1 byte at a time) | M3 | reassembly identical to one-shot |
| U-D3 | two frames in one chunk | M3 | both emitted in order |
| U-D4 | prelude CRC mismatch | M3 | error, no frame emitted |
| U-D5 | message CRC mismatch | M3 | error, no frame emitted |
| U-D6 | `total_len` below minimum / above ceiling | M3 | error, bounded memory |
| U-D7 | unknown header value type | M3 | skipped, frame still valid |
| U-D8 | truncated tail at `finish()` | M3 | error |
| U-D9 | fuzz corpus (`go test -fuzz`) | M3 | no panic, no allocation blow-up |
| U-M1 | event → chat.completion golden | M2 | text, finish reason, usage |
| U-M2 | event → chat.completion.chunk golden | M3 | delta sequence + `[DONE]` |
| U-M3 | event → Anthropic message golden | M3 | content blocks, stop reason |
| U-M4 | tool-use event mapping (if captured) | M3 | tool call ids and arguments |
| U-A1 | auth parse: valid / missing refresh / bad region | M2 | accept and reject paths |
| U-A2 | refresh single-flight under 20 goroutines | M4 | one token call, shared result |
| U-A3 | refresh failure classification | M4 | transient vs re-login |
| U-U1 | usage mapping from captured metadata | M5 | exact counters |
| U-U2 | usage with absent cache fields | M5 | zeros, no invented numbers |
| U-U3 | TTFT phase | M5 | `FirstToken` only on first delta |
| U-C1 | classification matrix (6 rows) | M5 | code per [README §6.3](README.md#63-error-classification) |
| U-G1 | retired endpoint skipped, next entry serves | M2 | one `drift.endpoint_retired`, request succeeds, credential not cooled |
| U-G2 | every endpoint retired | M2 | `request_scoped`, no cooldown, actionable message |
| U-G3 | unknown event type during a stream | M3 | frame ignored and counted, stream completes |
| U-G4 | unknown usage field | M5 | counter stays zero, `drift.unknown_field` once |
| U-G5 | probe failure does not block or cool | M5 | requests still served, warning only |
| S-1 | round robin across two credentials | M6 | even split, exact accounting |
| S-2 | transient 5xx failover | M6 | second credential serves |
| S-3 | quota 429 cooling + reopen | M6 | one credential cooled, upstream hits zero while cooled |
| S-4 | stream truncation surfaces and recovers | M6 | classified error, next request fine |
| S-5 | panic fuse under load | M6 | single fuse, no upstream traffic after |
| S-6 | reconfigure replaces profile and parser formats | M6 | no stale capability |
| P-1 | sustained concurrency (3×120) | M6 | exact totals, goroutines settle |
| P-2 | persistent outage fails fast then recovers | M6 | <20s, recovery immediate |
| P-3 | 30-minute window then reopen | M6 | zero upstream hits while cooled |
| P-4 | burst 200 + sustained | M6 | exact accounting |
| P-5 | partial degradation (one cooled) | M6 | healthy credential serves the tail |
| P-6 | slow upstream under concurrency | M6 | all complete, no host timeout |
| P-7 | cooling cycles ×3 | M6 | no dropped request |
| S-7 | drift drill: retired endpoint, then reconfigure | M6 | service returns without restart or re-login |

Commands:

```bash
go test ./... -count=1
go test -race ./... -count=1
go test -run 'TestDecode' -fuzz FuzzDecode -fuzztime 30s
```

## 6. Mock upstream

`internal/mockkiro` builds valid frames so tests need no network:

```go
func Frame(eventType string, payload []byte) []byte            // valid CRC
func CorruptFrameCRC(frame []byte) []byte                      // CRC damage
func SplitFrame(frame []byte, parts int) [][]byte              // boundary cases
func ScriptedServer(t *testing.T, script []Step) *httptest.Server // replies per attempt
```

Scenario and stress tests follow the shape of
`internal/pluginhost/provider_plugin_scenarios_test.go`: two credentials pointing
at the mock server, one scripted behavior per credential, assertions on upstream
hits plus usage records.

## 7. Configuration and credentials

`config.yaml`:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    kiro:
      enabled: true
      priority: 10
      region: "us-east-1"
      max-concurrent-streams: 8
      debug-frames: false
```

Auth file `auths/kiro-account-1.json`:

```json
{
  "type": "kiro",
  "access_token": "<redacted>",
  "refresh_token": "<redacted>",
  "profile_arn": "arn:aws:codewhisperer:us-east-1:...:profile/...",
  "region": "us-east-1",
  "expires_at": "2026-01-01T00:00:00Z"
}
```

Login through management creates the same document; manual placement is for
bringing an existing token over from `kiro-cli`.

## 8. Build and install

```bash
# linux/darwin
go build -buildmode=c-shared -o plugins/kiro.so .

# windows
go build -buildmode=c-shared -o plugins/kiro.dll .
```

Requires `CGO_ENABLED=1` (host and plugin). Install: drop the artifact into
`plugins.dir`, restart or hot-reload; verify with the management plugin list and
one request.

## 9. Verification sequence per milestone

| Milestone | Commands |
| --- | --- |
| M1 | build; start host; check plugin listed; `curl` one request returns the canned body |
| M2 | `go test ./... -run 'U-M1\|U-A1\|U-C1'`; live `curl` for OpenAI and Anthropic |
| M3 | `go test ./... -run 'U-D\|U-M2\|U-M3'`; fuzz 30s; live streamed `curl -N` |
| M4 | management login walkthrough; `go test -run U-A2\|U-A3`; refresh-under-load script |
| M5 | `go test -run 'U-U\|U-C1'`; 100-request accounting comparison |
| M6 | `go test -race ./...`; stress suite; rollback drill |

## 10. When the capture contradicts this design

The capture at M0 is authoritative. If it contradicts the design:

1. Update [README §2 and §6](README.md#2-facts-and-unknowns) first, with the raw
   evidence, and state which sections change.
2. Adjust the milestone that consumes the changed fact; never patch a field name
   in code without recording it in the design.
3. If the change removes a tenant of the design (for example, streaming is not
   event-stream but SSE), record the decision in the plan's change log and
   revisit the executor and decoder sections together.
