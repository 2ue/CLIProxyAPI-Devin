# 实施清单

中文版：本文件。English: [implementation.md](implementation.md)

设计：[README_CN.md](README_CN.md) · 阶段计划：[roadmap_CN.md](roadmap_CN.md)

本文是构建计划。标注 **(M0)** 的字段名是占位，抓包结果会替换它们；它们出现在这里是为了让工作形状清楚，不是拿来照抄的。

## 1. 目录结构

```
examples/plugin/kiro/go/
  go.mod                       module github.com/2ue/cliproxyapi-kiro-plugin
  main.go                      C ABI 导出、信封处理、方法分发
  register.go                  schema 11 注册报文、能力与档案
  auth.go                      auth 文件解析、设备码流程、刷新
  oidc.go                      OIDC 客户端（注册客户端、设备授权、token）
  executor.go                  请求构造、HTTP 调用、响应组装
  endpoints.go                 有序端点列表、退役状态、选择
  probe.go                     注册/重配置后的轻量存活探测
  decode.go                    AWS 事件流解码器（纯函数）
  map_openai.go                事件 → chat.completion(.chunk)
  map_claude.go                事件 → Anthropic Messages 事件
  usage.go                     usage.parse 各阶段与计数映射
  models.go                    静态模型目录
  errors.go                    错误分类辅助
  decode_test.go               解码器单测 + fuzz
  map_test.go                  映射 golden 测试
  usage_test.go                记账测试
  auth_test.go                 刷新单飞、解析校验
  internal/mockkiro/           mock 上游：帧构造器 + 脚本化服务端
    server.go
    frames.go
  scripts/build.sh             linux/darwin 构建（c-shared）
  scripts/build.ps1            windows 构建（dll）
  README.md                    安装、配置、排错
```

`internal/mockkiro` 只用于测试，但放在模块内，使场景测试能复用帧构造器而无需向主机暴露。

## 2. 注册报文（schema 11）

`plugin.register` 与 `plugin.reconfigure` 返回同一报文：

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
       "Description": "OIDC 与 runtime 端点使用的 AWS 区域"},
      {"Name": "runtime-endpoints", "Type": "array",
       "Default": ["https://runtime.{region}.kiro.dev"],
       "Description": "有序生成端点；退役项会被跳过"},
      {"Name": "user-agent", "Type": "string", "Default": "",
       "Description": "上游修订 UA 时可覆盖"},
      {"Name": "client-version", "Type": "string", "Default": "",
       "Description": "嵌入 x-amz-user-agent 的版本串"},
      {"Name": "probe-interval", "Type": "integer", "Default": 600,
       "Description": "端点探测结果的缓存秒数"},
      {"Name": "max-concurrent-streams", "Type": "integer", "Default": 8,
       "Description": "单凭据并发上限"},
      {"Name": "debug-frames", "Type": "boolean", "Default": false,
       "Description": "输出解码后的帧头（不含载荷）"}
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

配置项在每次生命周期调用时从 `plugins.configs.kiro` 读取；`plugin.reconfigure` 重新解析。除配置与凭据推导出的状态外，重配置不保留任何状态。

## 3. 执行器

### 3.1 请求构造

```go
// executor.go
func buildGenerateRequest(cfg options, auth credential, req pluginapi.ExecutorRequest) (payload []byte, headers http.Header, err error)
```

- 端点：`runtime-endpoints` 中第一个健康的条目（默认 `https://runtime.{region}.kiro.dev/generateAssistantResponse`）；拒绝白名单之外的 host（`runtime.*.kiro.dev`、`q.*.amazonaws.com`、`oidc.*.amazonaws.com`）。端点选择与退役状态在 `endpoints.go`，执行器每次尝试向它要一个 URL。
- 请求头：`Content-Type: application/json`、`Accept: application/vnd.amazon.eventstream`、`x-amzn-kiro-agent-mode`、`amz-sdk-invocation-id`（每次尝试一个 UUIDv4）、`amz-sdk-request: attempt=1; max=1`、`x-amz-user-agent`（Rust SDK 形状）、`Authorization: Bearer <access_token>`，以及适用时的 `x-amzn-codewhisperer-optout: true`。
- 请求体：`conversationState`，历史由 `pluginapi.ExecutorRequest` 的 metadata 还原（**M0** 字段名）。历史还原是最有风险的一段映射；M2 只做最小版（system + 当前用户消息），M3 再加助手轮次与工具结果。
- 重试：插件内不重试。重试策略属于主机。

### 3.2 响应组装

```go
func executeNonStream(ctx context.Context, client *http.Client, payload []byte, headers http.Header) (body []byte, err error)
func executeStream(ctx context.Context, client *http.Client, payload []byte, headers http.Header) <-chan pluginapi.ExecutorStreamChunk
```

- 非流式：读到终止事件为止，组装客户端格式的响应体，带 `Content-Type: application/json` 返回。
- 流式：增量解码并推入有界通道（容量 8）。通道在终止帧、错误或 context 取消时关闭。解码错误作为最后一个带 `Err` 的分片送达，分类为 `stream_truncated`。
- `client.Do` 返回后不再设置超时；取消由客户端 context 提供。

### 3.3 错误分类

```go
// errors.go
func classifyStatus(status int, body []byte) error
```

| 输入 | 返回错误 |
| --- | --- |
| 429 + 额度措辞 | `pluginabi.ErrorCodeCredentialQuota`，保留 `Retry-After` |
| 429 + 限流措辞 | `pluginabi.ErrorCodeTransientRateLimit` |
| 401/403（认证） | 携带状态码的普通错误，无分类码 |
| 403 + `FEATURE_NOT_SUPPORTED` | `pluginabi.ErrorCodeRequestScoped`，附修复提示 |
| 410，或所有端点都返回退役特征 | `pluginabi.ErrorCodeRequestScoped`（"endpoint retired"） |
| 5xx / 传输错误 | `pluginabi.ErrorCodeTransientTransport` |
| 流中途解码失败 | `pluginabi.ErrorCodeStreamTruncated` |

额度与限流的区分依据响应体错误码（**M0** 确认判别字段）；响应体不可读时默认 `transient_rate_limit`——这是安全选择（不凭猜测冷却账号）。

## 4. 事件流解码器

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

// push 追加字节并返回所有完整帧（按序）。
func (d *decoder) push(chunk []byte) ([]frame, error)
// finish 收尾；缓冲区非空则报错。
func (d *decoder) finish() ([]frame, error)
```

算法：

1. 把分片追加到 `buf`。
2. 当 `len(buf) >= 12`：读取 `total_len`、`headers_len`、`prelude_crc`。
   - `total_len < 16` 或 `> maxFrame` → 错误（帧长缺陷）。
   - `headers_len + 16 > total_len` → 错误。
   - `crc32(buf[0:8]) != prelude_crc` → 错误。
3. `len(buf) < total_len` → 等待更多字节。
4. `message_crc = buf[total_len-4:]`；校验 `crc32(buf[0:total_len-4])`。
5. 切出头区，解析 `(name_len, name, type, value)`；保留字符串与字节数组，跳过其它类型。
6. 输出该帧，`buf` 前移 `total_len`。
7. `finish()` 若有残留字节则报错（尾部截断）。

测试固定的不变量：除正在解码的帧外不产生与 `buf` 增长成比例的复制；任何字节序列都不 panic（fuzz）；CRC 不匹配时绝不把半帧交给映射层。

## 5. 测试矩阵

| ID | 测试 | 里程碑 | 断言 |
| --- | --- | --- | --- |
| U-D1 | 单帧解码 | M3 | headers + payload 往返一致 |
| U-D2 | 逐字节拆分 | M3 | 重组结果与一次送达一致 |
| U-D3 | 一个分片含两帧 | M3 | 按序输出两帧 |
| U-D4 | prelude CRC 错 | M3 | 报错，不输出帧 |
| U-D5 | message CRC 错 | M3 | 报错，不输出帧 |
| U-D6 | `total_len` 过小/超上限 | M3 | 报错，内存有界 |
| U-D7 | 未知头值类型 | M3 | 跳过，帧仍合法 |
| U-D8 | `finish()` 尾部残留 | M3 | 报错 |
| U-D9 | fuzz 语料（`go test -fuzz`） | M3 | 不 panic、内存不爆 |
| U-M1 | 事件 → chat.completion golden | M2 | 文本、结束原因、用量 |
| U-M2 | 事件 → chat.completion.chunk golden | M3 | 增量序列 + `[DONE]` |
| U-M3 | 事件 → Anthropic message golden | M3 | 内容块、结束原因 |
| U-M4 | 工具调用事件映射（若抓到） | M3 | tool call id 与参数 |
| U-A1 | auth 解析：合法 / 缺 refresh / 区域错误 | M2 | 接受与拒绝路径 |
| U-A2 | 20 goroutine 下刷新单飞 | M4 | 只调一次 token，结果共享 |
| U-A3 | 刷新失败分类 | M4 | 瞬时 vs 需重登 |
| U-U1 | 抓包 metadata 的用量映射 | M5 | 计数精确 |
| U-U2 | 缓存字段缺失 | M5 | 留零，不编造 |
| U-U3 | TTFT 阶段 | M5 | 仅首个增量为 `FirstToken` |
| U-C1 | 分类矩阵（6 行） | M5 | 按 [README §6.3](README_CN.md#63-错误分类) 返回 |
| U-G1 | 退役端点跳过，下一项服务 | M2 | 一条 `drift.endpoint_retired`，请求成功，凭据未冷却 |
| U-G2 | 所有端点退役 | M2 | `request_scoped`，不冷却，提示可执行 |
| U-G3 | 流中出现未知事件类型 | M3 | 忽略并计数，流正常结束 |
| U-G4 | 未知用量字段 | M5 | 计数留零，`drift.unknown_field` 只记一次 |
| U-G5 | 探针失败不阻塞、不冷却 | M5 | 请求照常，仅警告 |
| S-1 | 两凭据轮询 | M6 | 均分、记账精确 |
| S-2 | 瞬时 5xx 故障转移 | M6 | 第二凭据服务 |
| S-3 | 额度 429 冷却与重开 | M6 | 只冷却一个凭据，冷却期内上游零命中 |
| S-4 | 流截断上报并恢复 | M6 | 分类错误，下次请求正常 |
| S-5 | 负载中 panic 熔断 | M6 | 只熔断一次，之后零上游流量 |
| S-6 | 重配置替换档案与解析格式 | M6 | 无过期能力 |
| S-7 | 漂移演练：退役端点 → 改配置 | M6 | 不重启、不重登即恢复 |
| P-1 | 持续并发（3×120） | M6 | 计数精确、goroutine 回落 |
| P-2 | 长期故障快速失败后恢复 | M6 | <20s，恢复即时 |
| P-3 | 半小时窗口与重开 | M6 | 冷却期上游零命中 |
| P-4 | 突发 200 + 持续 | M6 | 记账精确 |
| P-5 | 部分降级（一个冷却） | M6 | 健康凭据服务尾部流量 |
| P-6 | 慢上游并发 | M6 | 全部完成，主机不超时 |
| P-7 | 冷却循环 ×3 | M6 | 不掉请求 |

命令：

```bash
go test ./... -count=1
go test -race ./... -count=1
go test -run 'TestDecode' -fuzz FuzzDecode -fuzztime 30s
```

## 6. mock 上游

`internal/mockkiro` 构造合法帧，使测试无需外网：

```go
func Frame(eventType string, payload []byte) []byte            // 合法 CRC
func CorruptFrameCRC(frame []byte) []byte                      // 破坏 CRC
func SplitFrame(frame []byte, parts int) [][]byte              // 边界用例
func ScriptedServer(t *testing.T, script []Step) *httptest.Server // 逐次应答
```

场景与压力测试沿用 `internal/pluginhost/provider_plugin_scenarios_test.go` 的形状：两个凭据指向 mock 服务端，每个凭据一段脚本化行为，断言上游命中次数与用量记录。

## 7. 配置与凭据

`config.yaml`：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    kiro:
      enabled: true
      priority: 10
      region: "us-east-1"
      runtime-endpoints:
        - "https://runtime.{region}.kiro.dev"
      max-concurrent-streams: 8
      debug-frames: false
```

auth 文件 `auths/kiro-account-1.json`：

```json
{
  "type": "kiro",
  "access_token": "<已脱敏>",
  "refresh_token": "<已脱敏>",
  "profile_arn": "arn:aws:codewhisperer:us-east-1:...:profile/...",
  "region": "us-east-1",
  "expires_at": "2026-01-01T00:00:00Z"
}
```

通过管理面登录会生成同样结构的文档；手工放置用于把 `kiro-cli` 已有的 token 迁移过来。

## 8. 构建与安装

```bash
# linux/darwin
go build -buildmode=c-shared -o plugins/kiro.so .

# windows
go build -buildmode=c-shared -o plugins/kiro.dll .
```

主机与插件都需要 `CGO_ENABLED=1`。安装：把产物放进 `plugins.dir`，重启或热重载；用管理面的插件列表与一次请求验证。

## 9. 各里程碑的验证顺序

| 里程碑 | 命令 |
| --- | --- |
| M1 | 构建；启动主机；确认插件已列出；`curl` 一次请求返回固定响应 |
| M2 | `go test ./... -run 'U-M1\|U-A1\|U-C1\|U-G1\|U-G2'`；对 OpenAI 与 Anthropic 各做一次真实 `curl` |
| M3 | `go test ./... -run 'U-D\|U-M2\|U-M3\|U-G3'`；fuzz 30s；真实 `curl -N` 流式 |
| M4 | 管理面登录走一遍；`go test -run 'U-A2\|U-A3'`；刷新压力脚本 |
| M5 | `go test -run 'U-U\|U-C1\|U-G4\|U-G5'`；100 次请求记账比对 |
| M6 | `go test -race ./...`；压力套件；回滚演练；漂移演练 |

## 10. 当抓包结果与设计冲突

M0 的抓包是权威。若与设计冲突：

1. 先更新 [README §2 与 §6](README_CN.md#2-事实与未知) 并附原始证据，写明哪些小节需要修改。
2. 调整消费该事实的那个里程碑；**不得**在没有记录到设计里的情况下直接改代码中的字段名。
3. 若变化触及设计的支柱（例如流式不是事件流而是 SSE），在计划的变更记录里写明决策，并同时修订执行器与解码器两节。
