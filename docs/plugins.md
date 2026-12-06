# Provider plugins

中文版：[plugins_CN.md](plugins_CN.md)

A provider plugin adds a service provider to CLIProxyAPI without touching host
source code. It supplies credentials, request execution, a model catalog, and the
provider's accounting, and the host treats it exactly like a built-in provider.

The runtime lives in `internal/pluginhost` (loading, lifecycle, bridging),
`sdk/pluginapi` (the interfaces a plugin implements), and `sdk/pluginabi` (the
wire contract: method names, envelopes, schema versions). A working reference is
[`examples/plugin/provider-profile`](../examples/plugin/provider-profile).

## How a plugin plugs in

```mermaid
flowchart LR
  subgraph plugin[Plugin shared library]
    R[plugin.register]
    A[AuthProvider]
    X[Executor]
    M[ModelProvider]
    P[ProviderProfiles]
    U[UsageParser]
  end
  subgraph host[Host]
    L[pluginhost loader]
    C[cliproxy.auth conductor<br/>provider + credential selection]
    H[helps usage accounting]
    G[registry capability answers]
  end
  L -->|JSON over the C ABI| R
  C -->|executor.execute / execute_stream| X
  C -->|auth.parse / auth.refresh| A
  C -->|model.static / model.for_auth| M
  H -->|usage.parse| U
  G -->|web search answer| P
```

1. The host loads the shared library and calls `cliproxy_plugin_init` with its
   host API table. The plugin returns its own call/free/shutdown table
   (`sdk/pluginabi.ABIVersion = 1`).
2. The host calls `plugin.register` with the host configuration and the host
   schema version. The plugin returns metadata plus its capability set.
3. Only advertised capabilities are bridged. Anything not declared is never
   called, and the host answers that step with its built-in behaviour.
4. The host re-registers the plugin through `plugin.reconfigure` on configuration
   reload, `plugin.quiesce` before draining work, and `plugin.shutdown` on unload.

Plugins are configured under `plugins` in `config.yaml`:

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    my-provider:
      enabled: true
      priority: 10
      api-endpoint: "https://api.example.invalid"
```

`plugins.configs.<pluginID>` is passed to the plugin as YAML on every lifecycle
call. Declare the fields with `Metadata.ConfigFields` so management clients can
render them.

Credentials live in the auth directory (`auths/` by default) with the plugin
provider as `type`:

```json
{ "type": "acme-chat", "access_token": "…", "endpoint": "https://api.example.invalid" }
```

The host hands the file to the plugin's `AuthProvider.ParseAuth`. A single file
may expand into several runtime credentials through `Auths`.

## ABI contract

Every call is one JSON envelope in, one JSON envelope out:

```json
{ "ok": true, "result": { } }
{ "ok": false, "error": { "code": "credential_quota", "message": "…", "http_status": 429 } }
```

- Request and response payloads are JSON objects; `[]byte` fields are base64 on
  the wire.
- `Error.Code` values the host interprets are listed in
  `sdk/pluginabi` (`credential_quota`, `transient_rate_limit`, `request_scoped`,
  `force_cooldown`, `stream_truncated`, `connection_lifecycle`,
  `transient_transport`, `model_not_found`, `not_implemented`). Any other code is
  reported as a plain failure.
- Plugins call back into the host through the same mechanism
  (`host.http.do`, `host.model.execute`, `host.auth.list`, `host.log`,
  `host.stream.emit`, …); the exhaustive list is in `sdk/pluginabi/types.go`.

### Schema versions

`plugin.register` receives the host schema version and returns the plugin's own.
A plugin may return a lower version and keep the older contract; the host refuses
a version above its own. Capabilities introduced in a later version are ignored
for plugins that declare an earlier one.

| Schema | Adds |
| --- | --- |
| 1 | Base contract: models, auth, executor, translators, interceptors, usage records, CLI, management |
| 2 | Request lifecycle completion and active request termination |
| 3 | Stream chunks omit per-chunk request bodies |
| 4 | Upstream WebSocket response observation |
| 5 | Stream chunks omit per-chunk history |
| 6 | Raw JSON plugin management responses |
| 7 | Request interceptors and frontend auth may opt out of the request body |
| 8 | Raw request bodies and byte-range body patching (`request.patch_body_before/after`) |
| 9 | Multi-provider model catalogs in one registration response |
| 10 | Multiple auth provider identifiers and per-entry display metadata |
| 11 | Provider profiles (`provider_profiles`) and the usage parser capability (`usage_parser`) |

The current host schema version is `pluginabi.SchemaVersion`.

## Capability matrix

A provider plugin normally implements the first five rows; the rest are optional
and each is bridged only when declared.

| Capability | Interface | Methods | When the host calls it |
| --- | --- | --- | --- |
| Credentials | `AuthProvider`, `AuthProviders[]`, `AuthProviderEntries` | `auth.identifier`, `auth.parse`, `auth.login.start`, `auth.login.poll`, `auth.refresh` | On auth file discovery, login flows, and before an expired credential is used |
| Execution | `Executor` | `executor.identifier`, `executor.execute`, `executor.execute_stream`, `executor.count_tokens` | For every request routed to a credential of this provider |
| Model catalog | `ModelProvider`, `ModelRegistrar` | `model.static`, `model.for_auth` | At registration and whenever a credential's models are refreshed |
| Provider profile | `Capabilities.ProviderProfiles` (schema 11) | registration payload only | Capability answers that used to come from built-in provider tables |
| Usage parsing | `UsageParser` (schema 11) | `usage.formats`, `usage.parse` | While accounting a completed response and each stream event |
| Protocol translation | `RequestTranslator`, `ResponseTranslator`, `RequestNormalizer`, `ResponseBeforeTranslator`, `ResponseAfterTranslator` | `request.translate`, `response.translate`, `request.normalize`, `response.normalize_before/after` | When a client protocol differs from the executor's declared formats |
| Request rewriting | `RequestInterceptor`, `RequestBodyPatcher` | `request.intercept_before`, `request.intercept_after`, `request.patch_body_before`, `request.patch_body_after` | Before and after credential selection; body patch phases see raw bytes |
| Response rewriting | `ResponseInterceptor`, `StreamChunkInterceptor`, `WebSocketResponseObserver` | `response.intercept_after`, `response.intercept_stream_chunk`, `websocket.response_event` | On the response path, including each stream chunk when declared |
| Credential selection | `Scheduler`, `SchedulerContinuity`, `ModelRouter` | `scheduler.pick`, `scheduler.continuity`, `model.route` | Before the built-in scheduler and model-to-provider resolution |
| Thinking | `ThinkingApplier` | `thinking.identifier`, `thinking.apply` | During the thinking pipeline; a plugin applier outranks the built-in provider table |
| Usage observation | `UsagePlugin` | `usage.handle` | After a request completes, with the full usage record |
| Quota | `QuotaProvider` | `quota.identifier`, `quota.describe`, `quota.fetch`, `quota.reset` | Why a credential is unavailable, and when management asks for quota |
| Management surface | `ManagementAPI` | `management.register`, `management.handle` | When serving plugin routes and resources |
| CLI | `CommandLinePlugin` | `command_line.register`, `command_line.execute` | At startup (`-help`, plugin flags) |
| Frontend auth | `FrontendAuthProvider` | `frontend_auth.identifier`, `frontend_auth.authenticate` | For each inbound client request, before provider routing |
| Request lifecycle | `RequestLifecyclePlugin` | `request.complete` | When a request finishes, is cancelled, or is terminated |

### Provider profiles

A profile is the data a built-in provider used to get from a `switch` statement:

```json
{
  "provider": "acme-chat",
  "display_name": "Acme Chat",
  "web_search": true
}
```

- `provider` is matched case-insensitively and is the same key the executor and
  auth provider use.
- `web_search` feeds the native web search capability answers used by the
  Responses API path. Leave it out when the provider's support is unknown; the
  host then keeps the answer unknown instead of guessing.
- `display_name` is for management clients.
- Built-in answers always win. A profile only fills providers the host does not
  already know, so a plugin can never change a built-in provider's behaviour.
- Profiles are published on registration and withdrawn on unload, fuse, or
  reconfigure, together with the plugin's other registrations.

## Usage accounting contract

The host accounts tokens for every request. For a built-in output format it uses
its own protocol parser; for an unfamiliar format it would fall back to
OpenAI-shaped parsing and silently lose counters. A `UsageParser` fixes that.

1. At registration the host calls `usage.formats` once and binds the parser to
   each returned format (case-insensitive). The request path then only performs a
   map lookup.
2. While accounting a request the host calls `usage.parse` with one payload per
   call and a `Phase`:

   | Phase | Payload | Expectation |
   | --- | --- | --- |
   | `response` | The complete non-streaming response body | All counters the response carries |
   | `stream_event` | One stream line or event | Only the counters this event carries |
   | `stream_ttft` | One stream line or event | `FirstToken: true` when it carried the first model token |

3. `Handled: false` means "not mine": the host applies its built-in parser for
   that format, exactly as if the plugin did not exist.
4. `stream_event` results are merged into the request totals with the same
   monotonic rules the host uses for built-in formats: a later event fills gaps
   but never lowers an earlier count. Report what the event carries, not
   cumulative totals.
5. The host derives the v2 token accounting breakdown from your counters; a
   plugin never computes it. Field names in `UsageParseResponse.Detail` mirror
   the host usage detail, and a parity test fails the build if the contract drifts
   from the host counters.
6. A parser that returns an error, panics, or declines leaves accounting to the
   built-in path for that payload. It never fails the request.

## Reliability semantics

Provider plugins are treated as untrusted shared libraries:

- **Panic isolation.** Every call is guarded. A panic fuses the plugin: it is
  marked unavailable, its thinking appliers, provider profiles, and usage parsers
  are unregistered immediately, and the affected step falls back to built-in
  behaviour. Other capabilities of the same plugin stop being called.
- **Identity checks.** Calls that resolve into host registries re-check that the
  plugin is still the active build at the same path and version, so a hot reload
  cannot leave a stale parser or profile answering for the new incarnation.
- **Registration atomicity.** Registrations are rebuilt as a set on every
  registration, reconfigure, unload, and shutdown: plugin-owned entries are
  cleared and re-published from the active plugin list, so a removed plugin can
  never leave a stale profile or parser behind.
- **Capability isolation.** A capability that is not declared is never called,
  even if the method exists in the binary.
- **Declines are free.** Returning `Handled: false`, an empty result, or
  `not_implemented` is always safe; the host keeps its own behaviour.

## Building and testing a plugin

```bash
# Linux/macOS
go build -buildmode=c-shared -o plugins/provider-profile.so .

# Windows
go build -buildmode=c-shared -o plugins/provider-profile.dll .

# Rust and C plugins are equally supported; see examples/plugin/*/rust and /c
```

A host built with `CGO_ENABLED=1` loads plugins with `dlopen` (Linux, macOS) or
`LoadLibrary` (Windows). Loading requires `plugins.enabled: true`.

Host behaviour is covered by scenario and stress tests that mock the upstream,
the credentials, and the failure modes:

- `internal/pluginhost/provider_plugin_scenarios_test.go`: round-robin
  distribution, transient upstream failure failover, credential quota cooldown
  and recovery, streaming accounting, stream start failure, mid-stream
  truncation, panic fuse and capability withdrawal, reconfigure, concurrent
  requests.
- `internal/pluginhost/provider_plugin_stress_test.go`: sustained high
  concurrency with exact accounting, a persistent outage that fails fast and
  recovers when the upstream heals, a thirty-minute quota window and its
  reopening, a sudden burst followed by steady traffic, partial degradation with
  one cooled credential, a plugin panic under load (fused exactly once), a slow
  upstream under concurrency, and repeated cooling cycles.

Both suites run clean under `-race`.

To test locally, point `plugins.dir` at your build output, add an auth file under
`auths/` with your provider `type`, and call the model your plugin publishes. The
example plugins under `examples/plugin/` cover each capability in Go, Rust, and
C; the table below points at the closest one to copy.

| Goal | Example |
| --- | --- |
| Full provider (auth + executor + models + profile + usage parser) | `examples/plugin/provider-profile` |
| Credentials only | `examples/plugin/auth` |
| Execution only | `examples/plugin/executor` |
| Model catalog only | `examples/plugin/model` |
| Custom wire format translation | `examples/plugin/protocol-format`, `examples/plugin/request-translator` |
| Thinking translation | `examples/plugin/thinking` |
| Usage observation | `examples/plugin/usage` |
| Credential selection | `examples/plugin/scheduler` |
| Management routes | `examples/plugin/management-api` |
| Calling back into the host | `examples/plugin/host-callback` |

## Known gaps

These host behaviours still live in built-in provider tables and are not offered
to plugins yet:

- Thinking-signature sanitization and replay safety: only built-in executors call
  the signature sanitizer, so a plugin executor that replays provider-signed
  thinking blocks must enforce its own compatibility rules.
- Per-provider account maintenance and quota tools under the deprecated
  `/v0/management` endpoints.
- The remote model catalog updater (`internal/registry`), which still refreshes
  built-in provider model lists only.

Until these are pluggable, a plugin provider should rely on
`Capabilities.QuotaProvider` and its own management routes rather than the
deprecated endpoints.
