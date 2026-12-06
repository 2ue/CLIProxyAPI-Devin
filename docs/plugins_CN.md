# 服务商插件（Provider plugins）

中文版：本文件。English: [plugins.md](plugins.md)

插件可以让 CLIProxyAPI 增加一个服务商，而无需改动主机源码。插件提供凭据、请求执行、模型目录与用量口径，主机把它当作内置 provider 一样调度。

运行时分布在三处：`internal/pluginhost`（加载、生命周期、桥接）、`sdk/pluginapi`（插件实现的接口）、`sdk/pluginabi`（线协议：方法名、信封、schema 版本）。可运行的参考实现见 [`examples/plugin/provider-profile`](../examples/plugin/provider-profile)。

## 插件如何接入

```mermaid
flowchart LR
  subgraph plugin[插件动态库]
    R[plugin.register]
    A[AuthProvider]
    X[Executor]
    M[ModelProvider]
    P[ProviderProfiles]
    U[UsageParser]
  end
  subgraph host[主机]
    L[pluginhost 加载器]
    C[cliproxy.auth conductor<br/>选号 + 凭据选择]
    H[helps 用量统计]
    G[registry 能力应答]
  end
  L -->|C ABI 上的 JSON| R
  C -->|executor.execute / execute_stream| X
  C -->|auth.parse / auth.refresh| A
  C -->|model.static / model.for_auth| M
  H -->|usage.parse| U
  G -->|web search 应答| P
```

1. 主机加载动态库并调用 `cliproxy_plugin_init`，把主机 API 表交给插件；插件返回自己的 call/free/shutdown 表（`sdk/pluginabi.ABIVersion = 1`）。
2. 主机调用 `plugin.register`，传入主机配置与主机 schema 版本；插件返回元数据与能力集。
3. **只有声明过的能力才会被桥接**；未声明的能力永不被调用，主机在该步骤使用内置行为。
4. 配置热重载时主机调用 `plugin.reconfigure`，排空前调用 `plugin.quiesce`，卸载时调用 `plugin.shutdown`。

插件在 `config.yaml` 的 `plugins` 下配置：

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

`plugins.configs.<pluginID>` 会以 YAML 形式在每次生命周期调用时传给插件。用 `Metadata.ConfigFields` 声明字段，管理端才能渲染。

凭据放在 auth 目录（默认 `auths/`），`type` 写插件 provider：

```json
{ "type": "acme-chat", "access_token": "…", "endpoint": "https://api.example.invalid" }
```

主机会把文件交给插件的 `AuthProvider.ParseAuth`；一个文件可通过 `Auths` 展开成多个运行时凭据。

## ABI 契约

每次调用都是一个 JSON 信封进、一个 JSON 信封出：

```json
{ "ok": true, "result": { } }
{ "ok": false, "error": { "code": "credential_quota", "message": "…", "http_status": 429 } }
```

- 请求与响应载荷是 JSON 对象；`[]byte` 字段在线上是 base64。
- 主机会解释的 `Error.Code` 定义在 `sdk/pluginabi`（`credential_quota`、`transient_rate_limit`、`request_scoped`、`force_cooldown`、`stream_truncated`、`connection_lifecycle`、`transient_transport`、`model_not_found`、`not_implemented`）；其他错误码按普通失败处理。
- 插件通过同一机制回调主机（`host.http.do`、`host.model.execute`、`host.auth.list`、`host.log`、`host.stream.emit` 等），完整清单见 `sdk/pluginabi/types.go`。

### Schema 版本

`plugin.register` 收到主机 schema 版本，并返回插件自己的版本。插件可以返回更低的版本以沿用旧契约；高于主机的版本会被拒绝。声明较早版本的插件，其后续新增能力会被忽略。

| Schema | 新增内容 |
| --- | --- |
| 1 | 基础契约：模型、认证、执行器、翻译器、拦截器、用量记录、CLI、管理路由 |
| 2 | 请求生命周期完成事件与主动终止 |
| 3 | 流式分片不再携带每片的请求体 |
| 4 | 上游 WebSocket 响应观测 |
| 5 | 流式分片不再携带每片的历史 |
| 6 | 插件管理响应保留原始 JSON |
| 7 | 请求拦截器 / 前端鉴权可选择不接收请求体 |
| 8 | 原始请求体与字节区间补丁（`request.patch_body_before/after`） |
| 9 | 一次注册可上报多 provider 的模型目录 |
| 10 | 多认证 provider 标识与逐条目展示元数据 |
| 11 | Provider 档案（`provider_profiles`）与用量解析能力（`usage_parser`） |

当前主机 schema 版本为 `pluginabi.SchemaVersion`。

## 能力矩阵

做服务商插件通常实现前五行，其余可选，且只有声明后才桥接。

| 能力 | 接口 | 方法 | 主机调用时机 |
| --- | --- | --- | --- |
| 凭据 | `AuthProvider`、`AuthProviders[]`、`AuthProviderEntries` | `auth.identifier`、`auth.parse`、`auth.login.start`、`auth.login.poll`、`auth.refresh` | 发现 auth 文件、登录流程、凭据过期前刷新 |
| 执行 | `Executor` | `executor.identifier`、`executor.execute`、`executor.execute_stream`、`executor.count_tokens` | 每次路由到该 provider 凭据的请求 |
| 模型目录 | `ModelProvider`、`ModelRegistrar` | `model.static`、`model.for_auth` | 注册时与凭据模型刷新时 |
| Provider 档案 | `Capabilities.ProviderProfiles`（schema 11） | 仅注册报文 | 过去由内置 provider 表回答的能力问题 |
| 用量解析 | `UsageParser`（schema 11） | `usage.formats`、`usage.parse` | 为非流式响应与每个流式事件记账 |
| 协议翻译 | `RequestTranslator`、`ResponseTranslator`、`RequestNormalizer`、`ResponseBeforeTranslator`、`ResponseAfterTranslator` | `request.translate`、`response.translate`、`request.normalize`、`response.normalize_before/after` | 客户端协议与执行器声明的格式不同时 |
| 请求改写 | `RequestInterceptor`、`RequestBodyPatcher` | `request.intercept_before`、`request.intercept_after`、`request.patch_body_before`、`request.patch_body_after` | 选凭据前后；补丁阶段拿到原始字节 |
| 响应改写 | `ResponseInterceptor`、`StreamChunkInterceptor`、`WebSocketResponseObserver` | `response.intercept_after`、`response.intercept_stream_chunk`、`websocket.response_event` | 响应路径与每个流式分片 |
| 选号 | `Scheduler`、`SchedulerContinuity`、`ModelRouter` | `scheduler.pick`、`scheduler.continuity`、`model.route` | 内置调度与模型到 provider 解析之前 |
| 思考档位 | `ThinkingApplier` | `thinking.identifier`、`thinking.apply` | 思考管线中；插件实现优先于内置 provider 表 |
| 用量观测 | `UsagePlugin` | `usage.handle` | 请求完成后，收到完整用量记录 |
| 配额 | `QuotaProvider` | `quota.identifier`、`quota.describe`、`quota.fetch`、`quota.reset` | 说明凭据为何不可用，以及管理端查询配额 |
| 管理面 | `ManagementAPI` | `management.register`、`management.handle` | 提供插件路由与资源 |
| 命令行 | `CommandLinePlugin` | `command_line.register`、`command_line.execute` | 启动时（`-help`、插件参数） |
| 前端鉴权 | `FrontendAuthProvider` | `frontend_auth.identifier`、`frontend_auth.authenticate` | 每个客户端请求在路由前 |
| 请求生命周期 | `RequestLifecyclePlugin` | `request.complete` | 请求完成、取消或终止时 |

### Provider 档案

档案就是过去内置 provider 从 `switch` 里拿到的那组数据：

```json
{
  "provider": "acme-chat",
  "display_name": "Acme Chat",
  "web_search": true
}
```

- `provider` 大小写不敏感，必须与执行器、认证 provider 使用同一个 key。
- `web_search` 供给 Responses API 路径的原生搜索能力判断。**不清楚就留空**，主机会保持"未知"而不是猜测。
- `display_name` 供管理端展示。
- **内置答案永远优先**：档案只补主机不认识的 provider，插件无法改变内置 provider 的行为。
- 档案在注册时发布，在卸载、熔断、重配置时与插件其它注册一起撤回。

## 用量契约

主机为每个请求记账。对内置输出格式使用自己的协议解析器；对不认识的格式会退化成 OpenAI 形状解析，从而悄悄丢掉计数——`UsageParser` 正是解决这个问题。

1. 注册时主机调用一次 `usage.formats`，把解析器绑定到每个返回的格式（大小写不敏感）。请求路径上只做一次 map 查找。
2. 记账时主机按 `Phase` 逐次调用 `usage.parse`：

   | Phase | 载荷 | 期望 |
   | --- | --- | --- |
   | `response` | 完整非流式响应体 | 响应里携带的全部计数 |
   | `stream_event` | 一行/一个流式事件 | **只返回该事件携带的计数** |
   | `stream_ttft` | 一行/一个流式事件 | 携带首个模型 token 时 `FirstToken: true` |

3. `Handled: false` 表示"不是我的"，主机会对该格式使用内置解析，效果与插件不存在时一致。
4. `stream_event` 的结果按内置格式相同的单调规则合并进请求总量：后续事件可以补空缺，但不会把先前的计数改小。**返回事件自身的数据，不要返回累计值。**
5. v2 token 记账明细由主机从你的计数推导，插件不需要计算。`UsageParseResponse.Detail` 的字段与主机用量结构对齐，且有合约一致性测试：主机新增计数器若漏进插件契约会直接构建失败。
6. 解析器报错、panic 或拒答，该载荷一律回落到内置解析，绝不影响请求本身。

## 可靠性语义

服务商插件被视为不受信任的动态库：

- **panic 隔离**：每次调用都有保护。panic 会熔断插件——标记不可用，立即注销它的思考档位、Provider 档案与用量解析器，受影响的步骤回落到内置行为；同一插件的其它能力也不再被调用。
- **身份校验**：凡是落到主机注册表的调用，都会复核插件仍是同一路径、同一版本的活动构建，热重载后旧实例无法继续为新实例作答。
- **注册原子性**：每次注册、重配置、卸载、关闭都会重建插件-owned 条目集合（先清空插件条目，再按活动插件列表重新发布），被移除的插件不会留下过期档案或解析器。
- **能力隔离**：未声明的能力永不被调用，即使二进制里存在对应方法。
- **拒答是安全的**：返回 `Handled: false`、空结果或 `not_implemented` 永远安全，主机保持自己的行为。

## 构建与测试插件

```bash
# Linux/macOS
go build -buildmode=c-shared -o plugins/provider-profile.so .

# Windows
go build -buildmode=c-shared -o plugins/provider-profile.dll .

# Rust 与 C 插件同样受支持，见 examples/plugin/*/rust 与 /c
```

以 `CGO_ENABLED=1` 构建的主机通过 `dlopen`（Linux、macOS）或 `LoadLibrary`（Windows）加载插件；加载需要 `plugins.enabled: true`。

主机行为由场景与压力测试覆盖（mock 上游、mock 凭据、故障注入）：

- `internal/pluginhost/provider_plugin_scenarios_test.go`：轮询分配、瞬时上游故障转移、额度冷却与恢复、流式记账、流式启动失败、流中途截断、panic 熔断与能力撤回、重配置、并发请求。
- `internal/pluginhost/provider_plugin_stress_test.go`：持续高并发且计数精确、持续故障快速失败并在上游恢复后立刻可用、半小时额度窗口与其重开、突发洪峰后持续流量、部分降级、高并发下 panic 只熔断一次、慢上游、反复冷却。

两套套件在 `-race` 下均干净。

本地测试：把 `plugins.dir` 指到构建产物，在 `auths/` 放一个 `type` 为你 provider 的 auth 文件，调用插件发布的模型即可。`examples/plugin/` 下按能力各有示例：

| 目标 | 示例 |
| --- | --- |
| 完整 provider（认证 + 执行 + 模型 + 档案 + 用量解析） | `examples/plugin/provider-profile` |
| 仅凭据 | `examples/plugin/auth` |
| 仅执行 | `examples/plugin/executor` |
| 仅模型目录 | `examples/plugin/model` |
| 自定义线协议翻译 | `examples/plugin/protocol-format`、`examples/plugin/request-translator` |
| 思考档位翻译 | `examples/plugin/thinking` |
| 用量观测 | `examples/plugin/usage` |
| 选号 | `examples/plugin/scheduler` |
| 管理路由 | `examples/plugin/management-api` |
| 回调主机 | `examples/plugin/host-callback` |

## 已知缺口

以下主机行为仍在内置 provider 表中，尚未开放给插件：

- **思考签名净化与回放安全**：只有内置执行器会调用签名净化器，插件执行器若要回放上游签名的思考块，必须自行实现兼容规则。
- 已弃用的 `/v0/management` 端点下的逐 provider 账号维护与配额工具。
- 远端模型目录更新器（`internal/registry`）仍只刷新内置 provider 的模型清单。

在补齐之前，插件 provider 应依赖 `Capabilities.QuotaProvider` 与自己的管理路由，而不是弃用端点。
