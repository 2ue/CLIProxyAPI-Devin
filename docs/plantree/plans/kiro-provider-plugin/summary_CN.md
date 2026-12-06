# Kiro 服务商插件 · 设计摘要（中文）

中文全文档：[设计](README_CN.md) · [阶段计划](roadmap_CN.md) · [实施清单](implementation_CN.md)。英文见 [README.md](README.md)、[roadmap.md](roadmap.md)、[implementation.md](implementation.md)、[summary.md](summary.md)。本文件是速览。

## 决策

Kiro 不是 OpenAI 兼容服务：登录是 OIDC（Builder ID / IAM Identity Center / Google / GitHub，支持设备码），生成接口是 `POST https://runtime.{region}.kiro.dev/generateAssistantResponse`，返回 AWS 二进制事件流（`application/vnd.amazon.eventstream`）而非 SSE。

因此采用**插件**形态，而不是 `openai-compatibility` 配置或内置 provider：

- 插件独占 Kiro 的协议细节（请求体、事件流解帧、用量字段、错误分类）；
- host 继续负责选号、冷却、重试、计费、管理面与对客户端协议；
- **M0–M6 不需要改 host 核心**，发现的 host 缺陷单独立 issue 解决，不在插件里绕过。

## 能力映射

| 能力 | 必须 | 作用 |
| --- | --- | --- |
| `AuthProvider` | ✅ | 解析 auth 文件、设备码登录、token 刷新 |
| `Executor` | ✅ | 构造 Kiro 请求；把事件流解帧成 SSE |
| `ModelProvider` | ✅ | 模型清单、上下文窗口、thinking 档位 |
| `UsageParser` | ✅ | 解析 Kiro 自己的 `tokenUsage`（schema 11 能力） |
| `ProviderProfiles` | 建议 | `{provider:"kiro", display_name:"Kiro", web_search:false}` |
| `QuotaProvider` | 选做 | 管理面展示月度用量 |

对外协议同时支持 OpenAI chat / OpenAI responses / Anthropic messages：executor 声明输入输出格式为 `openai` 与 `claude`，按请求格式输出对应事件。

## 事实与待抓包项（分开列，避免把推测当事实）

**已核实（公开资料）**：OIDC 端点与两种 grant、设备码流程、runtime 生成端点、必须的请求头（`Accept`、`x-amzn-kiro-agent-mode`、`amz-sdk-invocation-id` 等）、事件流为二进制帧、旧端点 `q.*`/`codewhisperer.*` 会 403 FEATURE_NOT_SUPPORTED。

**必须靠一次真实抓包确定（M0 关门项）**：

1. `conversationState` 请求体的确切字段（history / currentMessage / context）；
2. 响应事件名与 payload 字段（内容增量、工具调用、metadata）；
3. `tokenUsage` 的字段名与单位；
4. 模型 ID 清单与上下文窗口；
5. `profile_arn` 是否必需；
6. refresh token 的生命周期与是否轮换。

规则：M0 没确认的字段不许进生产代码；一个待确认项卡住需要它的那个里程碑。

## 里程碑

| 里程碑 | 目标 | 关门标准 |
| --- | --- | --- |
| M0 协议冻结 | 抓包报告入库，未知项清零 | 仅凭报告就能用 curl 打通 |
| M1 骨架 | 插件能被加载、profile 与模型可见 | 双平台 `c-shared` 构建成功 |
| M2 非流式闭环 | 真实账号打通 OpenAI 与 Anthropic 两种协议 | 三类错误（401/429/5xx）可复现 |
| M3 流式 | 解帧正确、截断与取消语义正确 | 流式内容与非流式一致；fuzz 通过 |
| M4 登录与刷新 | 管理面设备码登录、并发刷新不需要重启 | 过期中途 50 并发无 401 风暴 |
| M5 用量与分类 | 计费精确、错误分类矩阵全绿 | 100 次请求用量与上游完全一致 |
| M6 加固与发布 | 场景 + 压力 + `-race` + 回滚演练 | D1–D8 全部通过 |

工作量按"工作会话"估算，M0 1–2、M1 1、M2 2、M3 2–3、M4 2、M5 2、M6 2。

## 验收（DoD）

D1 设备码登录可用且重启后仍有效 · D2 刷新不影响在途请求 · D3 流式与非流式内容一致 · D4 用量与上游一致 · D5 429 只冷却单个账号、5xx 换号、旧端点不冷却 · D6 200 并发持续压测用量正确、无 goroutine 增长 · D7 `-race` 干净 · D8 回滚 1 分钟内恢复。

## 测试与交付物

单测（解帧、映射、刷新、用量）→ 契约测试（错误分类矩阵）→ 场景测试（轮询、故障转移、冷却恢复、截断、熔断、重配置）→ 压力测试（持续并发、长期故障、半小时窗口、突发、部分降级、慢上游、冷却反复）。全部用 mock 上游构造事件流帧，不依赖外网；CI 跑 `-race`。

## 协议漂移怎么防（[README §6.4](README.md#64-drift-guard)）

不是"写进风险表就完了"，而是四道可实施的防线：

1. **解析容忍**：未知事件类型跳过并计数、未知用量字段留零并计数、只对结构性损坏（帧长/CRC）报 `stream_truncated`。上游加字段不会打断服务。
2. **端点列表 + 退役识别**：`runtime-endpoints` 有序配置；`403 FEATURE_NOT_SUPPORTED` / `410` 只把该端点标记为不可用，继续用下一个；列表耗尽报"配置错误"（`request_scoped`），**绝不冷却账号**。
3. **主动探针**：注册后、重配置后、端点切换后各探一次；失败只告警不阻断、不影响账号，结果缓存 `probe-interval`。
4. **配置级恢复**：新端点改配置 + 重配置即可，不重启、不重新登录；只有请求体字段变化才需要发版，且请求体构造集中在一个文件。

配套日志事件：`drift.endpoint_retired` / `drift.endpoints_exhausted` / `drift.unknown_event` / `drift.unknown_field` / `drift.probe_failed`；测试覆盖 U-G1..G5 与 M6 的漂移演练（改配置到恢复服务 < 1 分钟）。

## 风险

协议再次变更（`q.*` → `runtime.*` 已发生过一次）：端点与请求头做成配置，旧端点错误按"配置问题"上报而不是冷却账号；token 刷新竞态：插件内单飞（single-flight）；事件流边界（前缀被拆、CRC 错）：纯函数解码器 + fuzz 语料；共享账号合规：每账号并发上限、诚实 UA、不跨账号共享 token。

## 需要你提供的东西

1. 一个可用的 Kiro 账号，用于 M0 抓包（登录一次即可）；
2. 一次 `generateAssistantResponse` 的原始响应字节流（脱敏后），以及一次 token 响应；
3. 账号类型（Builder ID / Identity Center / Google / GitHub），决定登录与 `profile_arn` 分支；
4. 期望对外暴露的模型名与是否需要 `kiro/` 前缀。
