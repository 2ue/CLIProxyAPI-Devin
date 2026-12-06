# Kiro 服务商插件（设计文档）

中文版：本文件。English: [README.md](README.md)

范围：在本部署中把 `kiro` 做成一等 provider，以**插件**形式交付（主机从 `plugins/` 加载），不改主机核心。覆盖登录、凭据刷新、请求执行、流式、用量口径、测试、发布与回滚。

本设计建立在 [docs/plugins_CN.md](../../../plugins_CN.md) 的主机契约之上。状态：**仅设计，尚未开始实现。**

- [阶段计划](roadmap_CN.md) — 里程碑、交付物、关门标准
- [实施清单](implementation_CN.md) — 逐文件构建计划、契约、测试矩阵
- [速览](summary_CN.md)（英文 [summary.md](summary.md)）

## 1. 决策

Kiro 账号不是 OpenAI 兼容的：认证走 OIDC（Builder ID、IAM Identity Center、Google、GitHub），生成接口是
`POST https://runtime.{region}.kiro.dev/generateAssistantResponse`，返回 AWS 事件流（`application/vnd.amazon.eventstream`），不是 SSE。

| 方案 | 结论 | 原因 |
| --- | --- | --- |
| `openai-compatibility` 配置项 | 否决 | 没有 OAuth、不解析事件流、没有逐账号额度语义 |
| 写进 `internal/runtime/executor` 的内置 provider | 否决 | 每次协议修复都要改主机源码并发版；AGENTS.md 对 `internal/translator/` 与执行器改动有额外审查约束 |
| 插件（本设计） | **采用** | 主机已具备 `AuthProvider`、`Executor`、`ModelProvider`、`UsageParser`、`ProviderProfiles` 等接缝；插件可独立于主机发版 |

后果：

- 插件独占 Kiro 的线协议、事件流解码、用量映射与错误分类。
- 主机继续负责调度、冷却、重试、记账、管理面与面向客户端的 API。M0–M5 **不计划改动主机**。
- 实现中发现的 host 缺口单独立 issue 并附复现，不在插件里悄悄绕过。

## 2. 事实与未知

以下"已知"来自公开文档与第三方客户端，**尚未用本部署自己的抓包验证**。"未知"明确标注，且本设计没有任何一处依赖对字段名的猜测——每个未知项都在 [M0](roadmap_CN.md#m0--协议冻结) 有验证步骤。

### 已知

| 领域 | 事实 |
| --- | --- |
| 身份 | OIDC 设备授权；端点 `https://oidc.{region}.amazonaws.com`；公共客户端；grant 为 `urn:ietf:params:oauth:grant-type:device_code` 与 `refresh_token` |
| 登录方式 | AWS Builder ID、IAM Identity Center、Google、GitHub；`kiro-cli` 在无头/远程主机上使用设备码 |
| 生成端点 | `https://runtime.{region}.kiro.dev/generateAssistantResponse` |
| 旧端点 | `q.{region}.amazonaws.com`、`codewhisperer.{region}.amazonaws.com` 返回 `403 FEATURE_NOT_SUPPORTED`（"This version of Kiro is no longer supported"） |
| 请求头 | `Accept: application/vnd.amazon.eventstream`、`Content-Type: application/json`、`x-amzn-kiro-agent-mode`、`amz-sdk-invocation-id`、`amz-sdk-request`、`x-amz-user-agent`（Rust SDK 风格）、`x-amzn-codewhisperer-optout` |
| 响应分帧 | AWS event stream：二进制帧，含 prelude、headers、payload、CRC32 |
| 下游协议 | 第三方集成把 Kiro 模型以 Anthropic Messages 语义暴露 |
| 主机契约 | `sdk/pluginabi.SchemaVersion = 11`；可用 `provider_profiles` 与 `usage_parser`；`AuthProvider` 的设备码流程映射到 `auth.login.start` / `auth.login.poll` |

### 抓包前未知

| 未知项 | 为何重要 | 验证方式 |
| --- | --- | --- |
| `conversationState` 请求体的确切结构（history 条目、当前消息、上下文） | 执行器无法构造合法请求 | M0：用 `kiro-cli --verbose` 或本地回环代理抓一次请求 |
| 响应流中的事件名与载荷字段（内容增量、工具调用、metadata/`tokenUsage`） | 流式映射与用量口径 | M0：抓一次完整流式响应并十六进制比对 |
| `tokenUsage` 字段名与单位 | 记账准确性（绝不伪造） | M0：同一次抓包，解码 metadata 帧 |
| 模型标识与上下文窗口 | 模型目录与对外名称 | M0 + M1：抓 `ListAvailableModels` 等价接口或从 `kiro-cli` 读取 |
| 生成调用是否必需 `profile_arn` | 部分网关缺少会拒绝 | M0：带/不带各回放一次 |
| refresh token 有效期与是否轮换 | 刷新节奏与凭据失效 | M0/M4：观察 token 响应；不假设轮换 |
| 浏览器回环登录回调是否可用 | 更简单的登录体验 | M4：尝试一次 `localhost` 重定向；设备码仍是基线 |

规则：M0 无法解决的未知项，会阻塞需要它的那个里程碑。任何占位字段名都不得进入生产代码。

## 3. 目标与验收

### 目标

1. Kiro 账号可以通过管理面设备码登录，或直接放入 auth 文件，**无需重启**即可被使用。
2. 流式与非流式请求都能在客户端选择的协议（OpenAI chat completions、OpenAI responses、Anthropic Messages）上工作。
3. Token 记账准确：输入、输出、缓存读、缓存写全部来自 Kiro 自己的数字，绝不估算。
4. 失败被正确分类：额度耗尽只冷却该账号，瞬时故障转移，端点退役不烧账号，截断如实上报。
5. 以上全部由不依赖外网的单测、契约测试、场景测试与压力测试覆盖。

### 非目标（本设计不做）

- 不改主机核心；不新增插件 ABI 版本。
- 不做多区域编排，不做 AWS SigV4 签名（Kiro 用 bearer token）。
- 若 Kiro 没有图片/视频接口，则不做。
- 不试图复刻 Kiro IDE 的功能（线协议暴露多少就做多少）。

### 完成定义（DoD）

| # | 标准 | 验证方式 |
| --- | --- | --- |
| D1 | 设备码登录创建的凭据可用，且主机重启后仍有效 | M4 验收脚本 |
| D2 | 刷新轮换 token 期间不丢在途请求 | M4 `refresh-during-load` |
| D3 | 同一 prompt 的流式与非流式客户端可见内容一致（帧格式除外） | M2/M3 golden 比对 |
| D4 | 100 次连续请求的用量记录与上游数字完全一致 | M5 记账测试 |
| D5 | 429 只冷却一个凭据；5xx 换号；退役端点不冷却 | M5 分类矩阵 |
| D6 | 200 并发持续请求全部完成、计数正确、无 goroutine 增长 | M6 压力套件 |
| D7 | 插件测试套件在 `-race` 下干净 | M6 CI 卡点 |
| D8 | 回滚到上一个插件构建后一分钟内恢复服务 | M6 回滚演练 |

## 4. 架构

### 4.1 组件

```mermaid
flowchart LR
  subgraph client[客户端]
    c1[OpenAI chat]
    c2[OpenAI responses]
    c3[Anthropic messages]
  end
  subgraph host[CLIProxyAPI 主机]
    api[internal/api]
    cond[cliproxy.auth conductor<br/>选号、冷却、重试]
    usage[用量记账]
    mgmt[管理面]
  end
  subgraph kiro[kiro 插件]
    auth[AuthProvider<br/>设备码 + 刷新]
    exec[Executor<br/>请求构造 + 事件流解码]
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
  auth -->|设备码、refresh_token| kiroidp
  exec -->|generateAssistantResponse| kirort
  models --> cond
  prof --> cond
```

插件是一个动态库，五个能力同进程，共用一条 HTTP/2 连接池。

### 4.2 请求路径

```mermaid
sequenceDiagram
  participant C as 客户端
  participant A as internal/api
  participant M as conductor
  participant E as 插件 Executor
  participant K as Kiro runtime
  participant U as 用量

  C->>A: POST /v1/chat/completions（模型 kiro/...）
  A->>M: Execute / ExecuteStream
  M->>M: 选择凭据（考虑冷却）
  M->>E: executor.execute(_stream)
  E->>E: 构造 conversationState 与请求头
  E->>K: POST generateAssistantResponse
  K-->>E: AWS 事件流帧
  E->>E: 解帧并映射为 SSE 事件
  E-->>M: 分片（data: {...}）
  M-->>A: 翻译后的分片
  A-->>C: SSE
  M->>U: 用量记录
  U->>U: usage.parse(phase, payload) 逐事件
```

关键性质：

- 解码状态属于单个请求；请求之间没有共享可变状态，除 SDK 自身连接池外无需加锁。
- 上游连接建立后执行器不设超时（AGENTS.md 规则）；取消跟随客户端 context。
- 重试与冷却归 conductor；插件只负责上报分类。

### 4.3 登录路径（设备码）

```mermaid
sequenceDiagram
  participant U as 用户
  participant MG as 管理面
  participant P as 插件 AuthProvider
  participant O as OIDC

  U->>MG: 添加 Kiro 账号
  MG->>P: auth.login.start
  P->>O: 注册客户端 + 设备授权
  O-->>P: verification_uri、user_code、interval
  P-->>MG: URL + 验证码（+ 过期时间）
  U->>O: 打开 URL 并输入验证码
  loop 每个 interval（有上限，slow_down 时退避）
    MG->>P: auth.login.poll
    P->>O: token 请求（device_code）
    O-->>P: pending | slow_down | access_token + refresh_token
  end
  P-->>MG: 成功 + Auth 存储
  MG->>MG: 持久化 auth 文件
```

规则：

- 轮询遵守 `interval`，`slow_down` 退避，到达 `expires_in` 硬停止；**绝不低于每秒一次**。
- token 只通过主机持久化（`AuthData.StorageJSON`），插件自己不写文件。
- 日志只记账号标签与 profile ARN 的短哈希，绝不记录 token。

## 5. 接口

### 5.1 标识与格式

| 项 | 值 |
| --- | --- |
| Provider key | `kiro` |
| auth 文件中的 `type` | `kiro` |
| 执行器输入格式 | `openai`、`claude`（主机翻译后送入） |
| 执行器输出格式 | `openai`、`claude` —— 与请求格式保持一致 |
| 客户端可见模型 | 通过主机前缀路由暴露为 `kiro/<kiro-model-id>`；别名沿用现有配置 |

按请求格式输出可避免有损往返：Anthropic 客户端拿 Anthropic 事件，OpenAI 客户端拿 `chat.completion.chunk`。

### 5.2 AuthProvider

| 方法 | 契约 |
| --- | --- |
| `auth.identifier` | 返回 `kiro` |
| `auth.parse` | 接受 `{type:"kiro", access_token, refresh_token, profile_arn, region, expires_at}`；缺少 refresh token 或 region 时拒绝并给出修复提示；返回一个 `AuthData`，其 `StorageJSON` 为规范化文档 |
| `auth.login.start` | 启动设备授权；返回 `URL`、验证码、`ExpiresAt` 与面向主机的状态 |
| `auth.login.poll` | 返回 `pending`、`slow_down`、`success`（附 auth）或 `error` |
| `auth.refresh` | 用 `refresh_token` 换取新 token；返回更新后的 `StorageJSON` 与 `NextRefreshAfter` = `expires_at - 5m`（不得在过去） |

失败语义：token 端点返回 400/401 视为需要重新登录（明确报错，不产生重试风暴）；网络失败属瞬时错误，由主机的刷新循环重试。

### 5.3 Executor

| 方法 | 契约 |
| --- | --- |
| `executor.identifier` | 返回 `kiro` |
| `executor.execute` | 单次非流式请求；返回客户端格式的响应体与 `Content-Type` |
| `executor.execute_stream` | 返回分片通道，产出客户端格式的 SSE 帧；正常关闭或抛出差分片（分类为 `stream_truncated`）为终止条件 |
| `executor.count_tokens` | M2–M5 返回 `not_implemented`，主机退化为自身估算 |

请求构造细节见 [实施清单](implementation_CN.md#3-执行器)。传输规则：连接建立后不设超时；按凭据代理设置复用客户端；`Accept: application/vnd.amazon.eventstream`；每次尝试独立请求 id。

### 5.4 UsageParser

声明格式：执行器输出格式。阶段：

| Phase | 插件行为 |
| --- | --- |
| `response` | 从组装后的响应体里解析 metadata/usage 事件 |
| `stream_event` | 只返回该事件携带的计数（通常是 metadata 帧） |
| `stream_ttft` | 首个内容增量时返回 `FirstToken: true` |

映射（字段名在 M0 确认）：

| Kiro | UsageDetail |
| --- | --- |
| `uncachedInputTokens` | `InputTokens` |
| `cacheReadInputTokens` | `CacheReadTokens` + `CachedTokens` |
| `cacheWriteInputTokens` | `CacheCreationTokens` |
| `outputTokens` | `OutputTokens` |
| 上报或求和的 total | `TotalTokens` |
| 若有 reasoning 拆分 | `ReasoningTokens` |

未知或缺失的计数保持为零；插件每请求最多记一次 debug 日志，**绝不编造数字**。

### 5.5 模型目录与档案

`model.static` 返回 Kiro 模型清单，含已知上下文窗口与思考档位。`ProviderProfiles` 发布：

```json
{ "provider": "kiro", "display_name": "Kiro", "web_search": false }
```

`web_search: false` 是刻意的：本集成不提供原生搜索透传，明确回答优于"未知"。

### 5.6 可选能力

| 能力 | 里程碑 | 价值 |
| --- | --- | --- |
| `QuotaProvider` | M5（可选） | 管理端展示月度用量/配额 |
| `ManagementAPI` | M5（可选） | 逐账号诊断路由 |
| `CommandLinePlugin` | 暂缓 | `--kiro-login` 与设备码流程重复 |

## 6. 线协议细节

### 6.1 事件流分帧

```
prelude:  total_len(4) headers_len(4) prelude_crc(4)
headers:  重复 (name_len(1) name value_type(1) value)
payload:  payload_len 字节（payload_len = total_len - headers_len - 16）
trailer:  message_crc(4)
```

解码规则（每条都有[实施清单](implementation_CN.md#5-测试矩阵)中的单测覆盖）：

1. 缓冲到 `total_len` 字节齐全为止；一帧可能跨多个分片。
2. 两个 CRC 都校验；不匹配按 `stream_truncated` 失败，而不是输出残缺内容。
3. 拒绝超过硬上限（默认 8 MiB）的 `total_len`，限制内存。
4. 只读取字符串（type 7）与字节数组（type 6）头值；未知头类型跳过。
5. 未知事件类型忽略但计数；**只有未知事件且无终止帧**时判为 `stream_truncated`。
6. 解码是纯函数，内部不做 I/O。

### 6.2 客户端可见 SSE

| 请求格式 | 发出的帧 |
| --- | --- |
| `openai` | `data: {"choices":[{"delta":...}]}\n\n`，结束时 `data: [DONE]` |
| `claude` | 逐事件 `event: <type>` + `data: {...}`，以 `message_stop` 结束 |

插件只输出整帧，下游分帧与记账由主机负责。

### 6.3 错误分类

| 上游条件 | 插件返回 | 主机行为 |
| --- | --- | --- |
| HTTP 429（额度上限） | `credential_quota`（有 `Retry-After` 则保留） | 只冷却该凭据 |
| HTTP 429（瞬时限流） | `transient_rate_limit` | 短暂退避，可能重试同一凭据 |
| HTTP 401/403（token 无效） | 带 401 状态的普通错误 | 走刷新/重登，不产生冷却风暴 |
| HTTP 403 `FEATURE_NOT_SUPPORTED`（端点退役） | `request_scoped` + 明确提示 | 不冷却，暴露为配置问题 |
| HTTP 5xx、连接重置、DNS | `transient_transport` | 切换到下一个凭据 |
| 流结束但没有终止帧 | `stream_truncated` | 上报客户端，不冷却凭据 |
| 客户端取消 | context 错误 | `connection_lifecycle`，不冷却 |

每一行都在 M5 分类矩阵里由 mock 上游复现并断言。

### 6.4 协议漂移防线

上游协议已经变过一次（`q.*` / `codewhisperer.*` → `runtime.*`，且明确返回 `403 FEATURE_NOT_SUPPORTED`）。下一次变化必须表现为**降级**而不是中断，且恢复不应依赖发版。

四道防线，按触发顺序：

**1. 解析容忍**：新增内容绝不打断运行中的服务。

- 未知事件类型跳过并计数（`drift.unknown_event`）。
- 未知或缺失的用量计数留零并计数（`drift.unknown_field`）；请求不失败，数字不编造。
- 缺失可选头/字段可容忍；只有结构性损坏（帧长、CRC）才失败，且只报 `stream_truncated`。

**2. 端点列表 + 退役识别**

```yaml
plugins:
  configs:
    kiro:
      runtime-endpoints:                    # 有序，第一个健康者生效
        - "https://runtime.{region}.kiro.dev"
        - "https://q.{region}.amazonaws.com" # 旧端点兜底，可选
```

- 退役端点返回 `403 FEATURE_NOT_SUPPORTED`（或 `410`）；插件**仅在本进程内**把该端点标记为不可用，绝不碰凭据，继续用下一项。
- 列表耗尽返回 `request_scoped` 并给出可执行提示（"upstream endpoint retired; 请更新 plugins.configs.kiro.runtime-endpoints"），**绝不返回 `credential_quota`**——主机侧问题不得冷却账号。
- 端点状态在内存中，探测成功或 `plugin.reconfigure` 后重新评估。

**3. 主动探针**：注册后、`plugin.reconfigure` 后、端点切换后，各用第一个可用端点发一次最小非流式请求。

- 成功则标记健康，`probe-interval`（默认 10 分钟）内有效，之后惰性复检。
- 任何失败只记警告：请求继续走列表，探针不阻塞请求，也不冷却凭据。

**4. 配置级恢复**

| 漂移形态 | 恢复方式 |
| --- | --- |
| 新端点 | 改 `runtime-endpoints` 并重配置；不重启、不重新登录 |
| 请求头或 SDK 版本串变化 | 改 `user-agent` / `client-version` 配置项 |
| 请求体字段变化 | 插件发版；请求体构造集中在一个文件，差异很小 |
| 用量字段变化 | 插件发版，或留零（记账显示缺口而不是错误数字） |

诊断日志（全部经主机日志）：

| 事件 | 字段 | 含义 |
| --- | --- | --- |
| `drift.endpoint_retired` | endpoint、status、body code | 端点退役，已切换 |
| `drift.endpoints_exhausted` | list | 所有端点退役，需要改配置 |
| `drift.unknown_event` | 事件类型、request id | 协议新增了被忽略的事件 |
| `drift.unknown_field` | scope（`usage`/`stream`）、field | 协议新增了被忽略的字段 |
| `drift.probe_failed` | endpoint、错误分类 | 端点有响应但不符合预期 |

## 7. 可靠性与并发

- **熔断**：任一回调 panic 都会熔断插件，主机注销其档案与用量解析器。因此插件必须把每请求状态放在局部、可恢复，且不得因畸形上游帧 panic。
- **热重载**：身份校验保证重载后的构建不会替旧实例作答；在途请求在旧客户端完成，新请求走新构建。
- **并发模型**：每请求一个解码 goroutine，无全局锁；若有共享缓存，读多写少 + `sync.Map`/RWMutex。
- **背压**：分片通道有界；下游消费慢时阻塞解码器，而不是无限缓冲。
- **资源上限**：单帧上限、单响应字节上限（默认 64 MiB）、单凭据并发流上限（配置项，默认 8）。

## 8. 可观测性

结构化日志（经主机 `host.log` 回调或 stderr）：

| 事件 | 字段 |
| --- | --- |
| `login.start` / `login.poll` | 方法、账号标签、状态、耗时 |
| `refresh` | 账号、新旧过期时间、结果 |
| `execute` | request id、模型、凭据指纹、上游状态、TTFB、总耗时 |
| `stream.decode.error` | request id、帧序号、原因（crc/length/unknown） |
| `usage.parse` | request id、phase、找到的计数 |
| `drift.*` | 见 §6.4 |

永不记录：access token、refresh token、完整 profile ARN（只记短哈希）。

诊断开关 `plugins.configs.kiro.debug-frames: true` 在 debug 级别输出帧头（不含载荷），用于 M0–M2 的字段发现。

## 9. 安全

- token 静态存储只在主机的 auth store；插件按调用通过 `ExecutorRequest.AuthAttributes`/`StorageJSON` 接收。
- token 不出现在 URL、不出现在返回给客户端的错误文本里。
- 区域与端点来自配置/凭据，不来自请求输入，客户端无法把流量导向任意主机。
- 端点白名单：仅 `runtime.{region}.kiro.dev` 与 `oidc.{region}.amazonaws.com`；其它在构造请求时拒绝。

## 10. 风险

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 协议再次漂移（如 `q.*` → `runtime.*`） | 服务商不可用 | 漂移防线（§6.4）：解析容忍、端点列表与退役识别、主动探针、配置级恢复且无需发版 |
| 字段与公开客户端不一致 | M0 受阻 | M0 以抓包为准，字段确认前不写代码 |
| 并发下刷新竞态 | 401 风暴 | 插件内单飞刷新；主机的刷新推迟机制已存在 |
| 事件流边界（prelude 被拆、CRC 错） | 输出残缺 | 纯函数解码器 + 属性测试 + fuzz 语料 |
| 长生成超过客户端耐心 | 客户端取消 | 取消沿 context 传播；解码器退出且无泄漏 |
| 账号共享 / 合规 | 账号被封 | 按凭据并发上限、诚实 UA、不跨账号共享 token |

## 11. 开放问题

1. Identity Center 账号生成调用是否必须带 `profile_arn`，还是仅用于用量上报？（M0）
2. 是否存在与月度额度不同的逐模型限流？（M5；决定 `transient_rate_limit` 与 `credential_quota` 的判定）
3. 是否有受支持的 `count_tokens` 等价接口？（若有，M5 之后）
4. runtime 只接受 `Accept-Encoding: identity`，还是也支持 gzip？（影响解码测试）
5. 是否需要按凭据选择第二个 Kiro 区域？（配置字段可留，等 M0 看到区域级账号再启用）

## 附录 A — 参考资料

- 主机契约：[docs/plugins_CN.md](../../../plugins_CN.md)
- 参考插件：`examples/plugin/provider-profile`
- 场景与压力套件：`internal/pluginhost/provider_plugin_scenarios_test.go`、`internal/pluginhost/provider_plugin_stress_test.go`
- Kiro CLI 认证与设备码：<https://kiro.dev/docs/getting-started/authentication/>
- Kiro CLI 命令参考：<https://kiro.dev/docs/reference/cli-commands/>

## 附录 B — 术语

| 术语 | 含义 |
| --- | --- |
| event stream | Kiro 响应用的 AWS 二进制分帧（`application/vnd.amazon.eventstream`） |
| device flow | 用户在浏览器批准验证码、客户端轮询取 token 的 OIDC 流程 |
| credential（凭据） | 一个 Kiro 账号：token + 区域 + profile 身份 |
| fuse（熔断） | 主机在未恢复的 panic 后禁用插件的动作 |
| profile（档案） | `provider_profiles` 中声明的 provider 级属性，主机据此回答能力问题 |
