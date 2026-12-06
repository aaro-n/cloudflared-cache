# Phase 0：cloudflared 代码勘察报告

> 基线：cloudflared `2026.3.0`（commit `d2a87e9`），Go `1.24.0`。
> 所有行号均来自该 tag 的上游源码（本地调试检出或 `.build/<tag>/` 组装目录）。

## 1. 结论摘要

1. **规范的核心假设成立**：cloudflared 的 HTTP 转发最终调用一个 `http.RoundTripper`（`ingress.HTTPOriginProxy`），可以在不改动 Tunnel 协议、TCP 流和 WebSocket 管道的情况下包裹缓存。
2. **最合适的插入点是 `proxyHTTPRequest` 里调用 `httpService.RoundTrip` 的那一行**，而不是修改 `http.Transport`，也不在 `proxy.ProxyHTTP` 分支外层提前包裹。此时 WebSocket/Connection/UA 头已设置，缓存键可直接使用公网 `Host`，且后台探测可以调用未包裹的原始 origin，不会递归进入缓存。
3. **不能简单地在 `httpService.RoundTrip` 内部做缓存**：该方法会原地改写 `req.URL.Host`/`Scheme`，缓存键会在改写后失真；且它同时服务用户请求和探测请求，无法区分。
4. **配置热更新会重建 `httpService`、`http.Transport` 和 `proxy.Proxy`**。缓存引擎必须是进程级单例，不能挂在 `Proxy` 或 `Ingress` 上随配置重建。
5. **HTTP/2 与 QUIC 两条入口的请求形态不同**：HTTP/2 来的请求是 server 风格（`URL.Host`/`URL.Scheme` 为空，`req.Host` 有值），QUIC 来的是绝对 URL。缓存键必须用 `req.Host` + `URL.RequestURI()` 构造，不能依赖 `URL.Host`。
6. **上游默认会以 Debug 级别记录完整请求头**（包含 `Cookie`/`Authorization`），缓存模块绝不能复用这种日志模式，也不能把请求头原样写入探针模板。
7. 本勘察报告撰写时，规范第 9 节的开放问题已整理为 `decisions.md`；当时 D8/D9/D10/D20/D21 仍为 Proposed。**状态已更新**：它们现已在 `decisions.md` 第 3 节标为 Accepted；请以决策文档当前状态为准。

## 2. 实测调用链

### 2.1 入口

- HTTP/2：`connection/http2.go:132` 调用 `tracing.NewTracedHTTPRequest`，紧接着调用 `originProxy.ProxyHTTP(...)`。
- QUIC：`connection/quic_connection.go:388` 构造请求，随后调用同一个 `ProxyHTTP`。
- `ProxyHTTP` 的实现位于 `proxy/proxy.go`。

### 2.2 规则匹配与分发

`proxy/proxy.go`：

- `:93` `p.ingressRules.FindMatchingRule(req.Host, req.URL.Path)` 选择规则。
- `:96` 创建请求日志；`proxy/logger.go:60-67` 的 `logHTTPRequest` 在 Debug 级别输出 `Interface("headers", r.Header)`。
- `:106-119` 根据 `rule.Service` 的动态类型分发：
  - `ingress.HTTPOriginProxy`：进入 `proxyHTTPRequest`，这是缓存接入点。
  - `ingress.StreamBasedOriginProxy`：TCP/SSH/RDP 等，缓存不介入。
  - `ingress.HTTPLocalProxy`：management 等本地服务，缓存不介入。

### 2.3 HTTP 转发

`proxy/proxy.go:186-271`：

- `:194` 非 WebSocket 请求直接复用 `tr.Request`（**不是克隆**）。
- `:195-201` WebSocket 请求会克隆并设置 `Connection: Upgrade`、`Upgrade: websocket`。
- `:212` 非 WebSocket 请求设置 `Connection: keep-alive`。
- `:216-218` 如果 `User-Agent` 为空则显式置空，避免 Go 注入默认 UA。
- `:221` 调用 `httpService.RoundTrip(roundTripReq)`。
- `:231` `defer resp.Body.Close()`，**响应 Body 的关闭责任在 `proxyHTTPRequest`**。
- `:233-245` 复制响应头并调用 `w.WriteRespHeaders`。
- `:247-261` 101 Switching Protocols 走双向管道，缓存必须旁路。
- `:263` 普通响应用 `cfio.Copy(w, resp.Body)` 流式写给 Edge。
- `:268` 复制 trailers。

### 2.4 Origin 的实际改写

`ingress/origin_proxy.go:35-59` 的 `(*httpService).RoundTrip`：

1. 原地设置 `req.URL.Host = o.url.Host`；
2. 根据 origin URL 的 scheme 改写 `req.URL.Scheme`；
3. 若配置了 `httpHostHeader`，把原始 Host 写入 `X-Forwarded-Host`，并改写 `req.Host`；
4. 若配置了 `matchSNItoHost`，设置 `DialTLSContext`；
5. 调用 `o.transport.RoundTrip(req)`。

因此：

- 缓存键必须在调用 `httpService.RoundTrip` **之前**计算并快照；
- 后台探测必须构造新的 `http.Request`，不能复用已被改写的请求；
- 探测请求最终仍应调用这个未包裹的 `httpService`，由它完成 origin 地址改写。

### 2.5 配置与热更新

- `config/configuration.go:255-261`：`Configuration` 是强类型 YAML 结构；`ReadConfigFile`（`:384`）在 `:415` 用 `KnownFields(true)` 做严格解析，但解析错误只作为 warning 返回。
- `cmd/cloudflared/tunnel/configuration.go:153` 读取全局配置，`:273-278` 构造 `orchestration.Config`。
- `orchestration/orchestrator.go:150-202` 的 `updateIngress`：
  - `:175` `ingressRules.StartOrigins(...)` 为每条规则创建 `http.Transport`；
  - `:190` 创建新的 `proxy.Proxy`；
  - `:196-201` 关闭旧的 `proxyShutdownC`。
- `UpdateConfig`（`:78`）在远程配置推送时再次执行 `updateIngress`。
- 远程配置只包含 `ingress` 和 `warp-routing`（`newRemoteConfig`），不包含缓存配置。**缓存配置只能是本地配置**，不能被云端下发覆盖。

## 3. 规范假设 vs 真实代码

| 规范假设 | 实测结果 | 结论 |
| --- | --- | --- |
| 可以包裹 `RoundTripper` 而不改变请求语义 | `HTTPOriginProxy` 就是 `http.RoundTripper` 接口；`ProxyHTTP` 在调用前已设置 WebSocket/Connection/UA | 成立，可在 `ProxyHTTP` 分支包裹 |
| 响应 Body 所有权明确 | `proxyHTTPRequest` 在 `:231` defer Close，`:263` 流式复制 | 成立；缓存 Body 必须在 EOF 后提交、Close 时放弃未完成对象 |
| 可以在 cloudflared 配置中增加嵌套 YAML | 强类型结构，严格解析仅告警；但用 token 运行的用户可能没有本地 config 文件 | 可行，但建议额外提供独立缓存配置文件 |
| 用标准库文件存储即可 | 无特殊约束 | 采用 stdlib 文件 + 原子 rename，不引入嵌入式 KV |
| 磁盘缓存可跨重启恢复 | 无特殊约束 | 建议支持，启动时扫描元数据重建索引 |
| 管理 API 可独立监听 | 无特殊约束 | 建议默认关闭，仅 loopback + token |
| 探测可以绕过缓存 | 原始 `httpService` 可被单独持有 | 成立；探测直接调用未包裹的 origin |
| 缓存键可用 URL scheme/host/path/query | HTTP/2 请求的 `URL.Scheme`/`Host` 为空 | 必须用 `req.Host` + `URL.RequestURI()`；scheme 需单独定义 |

## 4. 对实现有直接影响的技术细节

### 4.1 请求形态

- HTTP/2 路径：`req.URL.Path`/`RawQuery` 有值，`req.URL.Host`/`Scheme` 为空，`req.Host` 有值。
- QUIC 路径：`http.NewRequestWithContext(ctx, method, dest, body)`，`dest` 是绝对 URL，`URL.Host`/`Scheme` 有值，同时 `req.Host` 被单独设置。
- 缓存键构造必须对两种形态得到一致结果，并分别有测试。

### 4.2 WebSocket 与 Upgrade

- `proxyHTTPRequest` 只有在 `isWebsocket == true` 时才设置 Upgrade 头；该布尔值不会传给缓存层。
- 缓存层必须自己检查 `Connection`/`Upgrade` 头，并且对 `101` 响应一律不写缓存。
- `stripWebsocketUpgradeHeader` 只删除内部头，不影响判断。

### 4.3 响应写入与流式判定

- `connection/http2.go:238-278` 的 `WriteRespHeaders` 会把 `Content-Length` 作为 HTTP/2 响应头发送，其余用户头序列化到单个内部头。
- `connection/connection.go:280-300` 的 `shouldFlush` 把“无 `Content-Length`”“chunked”“可流式 Content-Type”视为流式响应。这与规范“未知长度/SSE 旁路”一致。
- 因此第一版缓存应只接受 `resp.ContentLength >= 0` 且不超过 `max_object_size` 的响应。

### 4.4 压缩与 `Vary`

已核对锁定的 cloudflared `2026.3.0` 源码：

- `ingress/origin_service.go:352-361` 构造 `http.Transport`，没有设置 `DisableCompression`，因此使用 Go 默认值 `false`。
- `ingress/origin_proxy.go:35-58` 的 `httpService.RoundTrip` 改写 URL 后直接调用该 Transport，没有先规范化 `Accept-Encoding`。
- Go `net/http.Transport` 文档说明：请求无 `Accept-Encoding` 时，Transport 可自行添加 `Accept-Encoding: gzip`；若由 Transport 自动请求到 gzip 响应，会透明解压。显式提供该头时，不按自动协商分支解压。

因此缓存层的原始请求头可能与源站线上收到的头不同，Transport 返回给缓存层的 Body、`Content-Encoding`、`Content-Length` 也可能不同。自动解压只在实际响应为 gzip 等条件下发生，不能假定所有无 `Accept-Encoding` 请求都会得到 `ContentLength == -1` 或自然旁路。

D13 的 implicit `Accept-Encoding` 目标仍有效，但“有效值”如何与当前 Transport 行为对应为 D42 Proposed。T2/T3 前需使用锁定 Transport 行为和 `httptest.Server` 覆盖头缺失、显式空值、`gzip`、`identity`、`gzip;q=0`、`br, gzip`；分别测试源站返回 gzip/identity，以及请求 gzip 返回 identity、请求 identity 却返回 gzip。捕获 Header map 以区分键缺失与显式空值，观察源站线上头与 Transport 后的 Body/headers/`ContentLength`，并断言 MISS→HIT 回放给客户端的 Body、`Content-Encoding`、`Content-Length` 和编码可接受性。优先使用 `.build` 中同包临时测试夹具调用实际 `newHTTPTransport`，测试文件留在忽略目录、不进补丁；单纯用 mock RoundTripper 不足以验证自动压缩。策略获批前，单纯把客户端原始头放进 key 不算解决该问题。`DisableCompression` 方案会改动白名单外的 `ingress/origin_service.go`，需先获准扩展补丁边界。

### 4.4.1 D42a 实测补充（2026-12-06，Go 1.24.4，锁定 `newHTTPTransport`）

> 夹具：`docs/fixtures/ingress-ae-probe_test.go.txt`，复制为 `.build/2026.3.0/ingress/zz_ae_probe_test.go`（package ingress，调用未导出 `newHTTPTransport`）后运行 `go test ./ingress/ -run TestAEProbeTransportBehavior -v`。纯观察、无缓存断言；`.build` 重组装后夹具消失，从 docs 重建。

实测矩阵（源站 gzip Body 45 字节，identity Body 24 字节；`origin_seen_ae` 为源站线上 Header map 中的键与值）：

| 请求 AE | 源站响应 | 源站线上 AE | 响应 CE 头 | 响应 CL 头 | `ContentLength` | `Uncompressed` | 缓存层 Body |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 缺失 | gzip | `gzip`（自动补） | **删除** | **删除** | **-1** | true | 解压后明文（21 B） |
| 缺失 | identity | `gzip`（自动补） | 无 | 保留 | 24 | false | identity |
| `""`（空值） | gzip | `",gzip"` | **删除** | **删除** | **-1** | true | 解压后明文 |
| `""`（空值） | identity | `",gzip"` | 无 | 保留 | 24 | false | identity |
| `gzip` | gzip | `gzip` | `gzip` | 保留 | 45 | false | gzip 原样 |
| `identity` | gzip（违规） | `identity` | `gzip` | 保留 | 45 | false | **gzip 原样，对该客户端不可回放** |
| `gzip;q=0` | gzip（违规） | `gzip;q=0` | `gzip` | 保留 | 45 | false | 同上 |
| `br, gzip` | gzip | `br, gzip` | `gzip` | 保留 | 45 | false | gzip 原样 |
| 任一显式 AE | identity | 同请求值 | 无 | 保留 | 24 | false | identity 原样 |

关键结论（供 D42b 使用）：

1. 缺失与显式空值对 Transport 行为**等价**：都触发自动补 `gzip` 与透明解压；解压后响应被删除 `Content-Encoding` 与 `Content-Length` 头，`ContentLength=-1`——按现有响应准入（`ContentLength >= 0`）自然旁路，不能作为已知长度对象存储。
2. 显式空值会被改写为 `",gzip"`，即空值不构成“显式声明、禁止自动压缩”，与缺失同一类。
3. 显式非空 AE 时 Transport 完全透传：缓存层看到的就是源站线上表示（CE/CL 保留、长度确切）；但源站违反协商（`identity`/`gzip;q=0` 请求却返回 gzip）时，gzip Body 原样到达缓存层，**HIT 回放会把不兼容表示发给该客户端**，D42b 必须在响应准入加“响应 CE ∈ 客户端可接受集合否则旁路”的检查或同等机制。
4. 显式 AE + 合规响应的透传表示，与 HIT 回放（无 Transport 参与）一致，是相对最安全的可缓存候选子集；最终子集由 D42b 契约确认。

### 4.5 配置热更新与探测目标

- 每次远程配置更新都会重建 origin service 和 `Proxy`。
- 缓存引擎必须独立于 `Proxy` 存在。
- 探测任务不能长期持有旧的 `httpService`：origin 地址可能已经变化。
- 推荐方案：探测任务只保存 `host + path + variant`，执行时通过 `Orchestrator` 的只读解析方法取得**当前**匹配规则的 `HTTPOriginProxy`。这样配置更新后探测自动指向新 origin，不需要迁移任务。

### 4.6 日志与隐私

- 上游 `logHTTPRequest` 会在 Debug 级别记录所有请求头。这是上游行为，缓存模块不应扩大它。
- 缓存日志只允许记录：`event`、`cache_key_hash`、脱敏后的 `host`、`result/reason`、`status`、`duration`、`bytes`、`generation`、`probe_attempt`。
- 禁止记录：Body、`Cookie`、`Authorization`、完整查询串、签名 URL 参数。

## 5. 可直接复用的上游能力

| 能力 | 位置 | 用途 |
| --- | --- | --- |
| `zerolog` | 全仓库 | 结构化日志 |
| `prometheus/client_golang` | `go.mod:23` | 指标；`metrics` 包已有 `/metrics` 监听器 |
| `golang.org/x/sync/singleflight` | `go.mod:39` 的 `x/sync` | MISS 合并 |
| `cfio.Copy` | `cfio/` | 带缓冲池的流式复制 |
| `tracing.TracedHTTPRequest` | `tracing/` | 保持原有 trace 行为；缓存 HIT 不产生 origin span |
| `ingress.Ingress.FindMatchingRule` | `ingress/ingress.go:41` | 探测时解析当前 origin |

无需新增第三方依赖。`golang.org/x/time/rate` 不在当前 `go.mod` 中，限速可用简单的令牌桶实现，避免新增依赖。

## 6. 风险清单

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| `req.Host` 可能带端口/大小写差异 | 键碎片或错误命中 | 统一小写并规范化默认端口；测试 IPv6 |
| HTTP/2 请求没有 scheme | 无法区分 http/https | 优先 `X-Forwarded-Proto`，否则固定为 `https` 并记录该限制 |
| `Accept-Encoding` 未声明 `Vary` | 压缩/未压缩 Body 串用 | 缓存键隐式包含 `Accept-Encoding` |
| 浏览器请求普遍带 `Cookie` | 默认策略下命中率接近 0 | 第一版遵守规范；后续为“公开媒体规则”提供显式 opt-in，并单独做安全评审 |
| Cloudflare Edge 已命中 | cloudflared 看不到请求 | 文档明确：本地缓存只对到达 tunnel 的请求生效 |
| 配置热更新 | 探测指向旧 origin | 探测执行时通过 Orchestrator 解析当前 origin |
| Windows 上删除被打开的文件会失败 | 淘汰与并发读取冲突 | 先 rename 到 trash 再删除；Unix 上可直接 unlink |
| Go 1.24 → 1.27 升级 | 上游升级窗口受限 | 记录基线 commit；升级时先跑代理回归测试 |

## 7. 已确认可以直接做的 Phase 1 接入

最小侵入的接线方式：

1. `config/configuration.go` 增加顶层 `Cache *cache.Config` 字段（本地配置，不参与远程下发）。
2. 新增仓库根 `cache/` 包；组装时复制进上游模块，成为 `github.com/cloudflare/cloudflared/cache`，提供 `Engine`、`Config`、策略、键、存储、singleflight。
3. `proxy.Proxy` 增加一个可选的 `*cache.Engine` 字段；`NewOriginProxy` 保持向后兼容（新增可选参数或 setter）。
4. `proxyHTTPRequest` 在调用 `httpService.RoundTrip` 前，如果缓存启用则调用 `engine.RoundTrip(req, httpService)`；MISS 时由引擎把响应 Body 包装成“边转发边落盘”的 Reader。
5. `orchestration.Config` 增加 `Cache *cache.Engine`，`orchestrator.updateIngress` 把它传给 `proxy.NewOriginProxy`。
6. `cmd/cloudflared/tunnel/configuration.go` 根据本地配置创建并启动引擎；初始化失败按 `LIFE-002` 降级为禁用缓存，Tunnel 继续运行。

不修改 `ingress` 包，不修改 `connection` 包，不修改 Tunnel/QUIC 协议代码。
