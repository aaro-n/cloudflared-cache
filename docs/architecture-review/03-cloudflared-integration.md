# 03 cloudflared 上游集成审查

> 基线：`.build/2026.3.0/`（tag `2026.3.0`，commit `d2a87e9b93456ad7f82417400f4209d513668487`）。
> 目标：确认缓存层是“附加能力”，不是第二套代理；缓存关闭/旁路/内部故障不得改变原代理行为。

## 1. 已核对的调用链

| 位置 | 事实 | 对缓存的含义 |
| --- | --- | --- |
| `proxy/proxy.go:200-236` `proxyHTTPRequest` | 非 WebSocket 直接复用 `tr.Request`；WebSocket 克隆并设置 `Connection: Upgrade`、`Upgrade: websocket`；非 WS 设置 `Connection: keep-alive`；空 UA 置空 | 缓存看到的是已完成头规范化的请求；Upgrade 判断可靠；不要因 `keep-alive` 旁路 |
| `proxy/proxy.go:236` | `resp, err := p.roundTrip(httpService, roundTripReq)`（补丁 0001） | 接入点正确：在 URL 改写之前、在响应写出之前 |
| `proxy/proxy.go:246` | `defer resp.Body.Close()` | Body 关闭责任仍在 `proxyHTTPRequest`；缓存 tee 不得提前关闭或重复关闭 |
| `proxy/proxy.go:248-257` | 复制 `resp.Header` 并调用 `w.WriteRespHeaders(resp.StatusCode, headers)` | **HIT 必须把 `Content-Length` 等写入 `resp.Header`**，不能只设 `resp.ContentLength` |
| `proxy/proxy.go:262-276` | 101 走双向管道 | 101 必须旁路 |
| `proxy/proxy.go:278` | `cfio.Copy(w, resp.Body)` 流式复制 | 未知长度/流式响应旁路；tee 必须保持流式 |
| `ingress/origin_proxy.go:35-59` | `httpService.RoundTrip` 原地改写 `req.URL.Host`/`Scheme`、可能改写 `req.Host`/`X-Forwarded-Host` | **缓存键必须在调用 origin 之前计算**；再验证/探测必须构造新请求，不能复用已被改写的请求 |
| `ingress/origin_service.go:346-361` | `newHTTPTransport` 未设置 `DisableCompression` | D42a 的自动 gzip/透明解压行为成立 |
| `orchestration/orchestrator.go`（补丁 0004） | 配置热更新重建 `httpService`/`Transport`/`Proxy` | 引擎是进程级单例；不能挂在 Proxy/Ingress 上 |
| `cmd/cloudflared/tunnel/configuration.go`（补丁 0005） | `cache.Requested` + `cache.Load` + `cache.New`；所有 Cache 专属配置/规则/Store 初始化错误降级（D55/LIFE-005），不注入半初始化 Engine | 与 D55/LIFE-005 一致；CF 自身配置仍 fail-fast |

## 2. 补丁审查

| 补丁 | 内容 | 边界判断 |
| --- | --- | --- |
| `0001-proxy.patch` | `proxy.Proxy` 增加 `cacheEngine` 字段、`SetCache`、`roundTrip` 方法；调用点替换 | 最小；不改变请求/响应语义 |
| `0003-orchestration-config.patch` | `orchestration.Config` 增加 `Cache *cache.Engine` | 最小；仅传递 |
| `0004-orchestrator.patch` | Orchestrator 保存 engine，`updateIngress` 时 `SetCache` | 最小；热更新仍重建 Proxy |
| `0005-tunnel-config.patch` | `prepareTunnelConfig` 加载/创建 engine；所有 Cache 专属错误降级（D55） | 符合 D55/LIFE-005；注意 `Requested` 与 `Load` 两次读环境 |

补丁未触及 `connection`、`ingress`、`cfio`、`stream`、`websocket`，边界正确。

> 后续实现说明（2026-12-15）：本文件保留当时架构审查的原始结论，不回写历史分析。后续 T-CFG6-1..7-LG 实际采用 `SetupWithSources`（主配置 `cache:` 节点 + CLI `--cache-config`/env 文件选择 + 独立文件 + `FromEnvLayer`）完成配置接入，错误顺序与 D55 降级见 `cache/setup.go`；日志使用静态 `sources` 列表并委托 `cache.RedactLogValue` 脱敏 `TUNNEL_CACHE_*`；补丁 `0002`/`0005` 分别接入主配置字段与 Tunnel 配置入口。旧方案中 `Requested + Load + New` 与两次读环境不再代表当前实现。

## 3. 兼容性矩阵

| 维度 | 缓存关闭 | 缓存旁路 | 缓存 HIT | 风险 |
| --- | --- | --- | --- | --- |
| 请求方法/头/URL | 完全原样 | 必须原样 | 不调用 origin | 低 |
| 请求 Body | 不读取 | 不读取 | 不读取 | **GET 带 Body 需旁路（S10）** |
| Context/取消 | 原样 | 原样 | 磁盘读取应尊重 context | 低 |
| Transport/TLS/HTTP2 | 原样 | 原样 | 不涉及 | 低 |
| 响应 Body | 原样 | 原样 | 文件 Body + Close | 中：tee 错误路径 |
| 响应头 | 原样 | 原样 | 重建；补 `Age`/`X-Cache` | **高：Content-Length/204** |
| 101/Upgrade | 原样 | 原样 | 不命中 | 低 |
| 流式/未知长度 | 原样 | 原样 | 不命中 | 低 |
| 源站错误 | 原样 | 原样 | 不涉及 | 低 |
| 日志 | 无新增 | 一条 decision 日志 | 一条 decision 日志 | 低 |
| 热更新 | 原样 | 原样 | 引擎不重建 | 低 |
| 关闭 | 原样 | 原样 | Body/Admin 有界关闭 | 低 |

## 4. 风险与建议

### U1 再验证/探测请求不能复用被改写的请求（High）

`httpService.RoundTrip` 会原地修改 `req.URL.Host`、`req.URL.Scheme`、`req.Host`。如果 MISS 后把同一个 `*http.Request` 交给 origin，再做条件再验证，URL 已经是源站内部地址，可能打错 origin 或算错键。

**建议**：

- 在调用 origin 前快照键输入（host/scheme/path/query/headers），不要依赖之后的 `req`。
- 再验证/探测构造新的 `http.Request`（保留原始公网 Host/URL/Context），再交给 `origin.RoundTrip` 由其完成改写。
- 明确禁止把 origin 调用后的 `req` 用于第二次 origin 调用。
- 增加测试：MISS→304 再验证的第二次 origin 请求 URL/Host/Header 正确。

### U2 HIT 必须写入 `Content-Length` 到 Header（High）

`proxyHTTPRequest` 只复制 `resp.Header` 给 `WriteRespHeaders`，不读取 `resp.ContentLength`。HIT 如果只设置 `resp.ContentLength`，客户端可能收到无长度响应，触发 chunked/streaming 判定或 HTTP/2 行为异常。

**建议**：

- HIT 合成响应时同时设置 `resp.ContentLength` 和 `resp.Header["Content-Length"]`（204 除外，见 S6）。
- 设置 `resp.Request = req`、`resp.Proto/ProtoMajor/ProtoMinor` 的合理值（便于 tracing/日志；`proxyHTTPRequest` 不直接依赖）。
- 增加测试：HIT 的 Header 含正确 `Content-Length`，Body 长度一致。

### U3 204 与 `Content-Length`（High）

见 `01-standards-compliance.md` S6。204 HIT 不得发送 `Content-Length`/`Transfer-Encoding`，Body 用 `http.NoBody`。

### U4 磁盘写失败/慢盘不得失败客户端（Medium）

tee 路径同时写客户端和磁盘。磁盘满、权限错误、慢盘不应导致源站响应被截断或返回 5xx。

**建议**：

- 磁盘写失败时停止落盘、丢弃临时文件，继续把 origin Body 完整转发给客户端；记录 `cache_write_error`。
- 慢盘不得无限阻塞；可设置写入上限/丢弃策略，但不得改变客户端收到的字节。
- 增加故障注入：磁盘满、写错误、rename 失败、慢盘。

### U5 `Location`/`Content-Location` 可能泄漏源站内部地址（Medium）

源站可能返回指向内部地址的 `Location`/`Content-Location`。缓存原样存储/回放会把内部路径/主机暴露给客户端（日志规范禁止记录源站内部路径，但响应头没有对应规则）。

**建议**：

- 明确策略：对 `Location`/`Content-Location` 指向非公网 Host 的响应旁路，或按规则重写；至少不要缓存这类响应。
- 增加测试：源站返回内部 `Location` 时不写入/不回放。

### U6 `probe.*` 在 v1 被接受但未实现（Medium）

`cache.Load`/`FromEnv` 接受 `TUNNEL_CACHE_PROBE_*`；`Config.Validate` 校验 probe 配置；但 `Engine.RoundTrip` 不启动探测。`probe.enabled=true` 会静默无效，误导运维。

**建议**：v1 明确拒绝 `probe.enabled=true`（CFG-005），或启动时 warning 并记录“probe deferred”；不要校验未启用 probe 的无关字段。

### U7 `X-Forwarded-Proto` 信任边界（Medium）

`architecture.md` §5 把 `X-Forwarded-Proto` 放在 scheme 解析第一位。如果该头可被客户端伪造并到达 cloudflared，缓存键的 scheme 可能被污染/碎片化。

**建议**：

- 用 `.build` 中的真实入口或 Edge 行为测试：客户端自带 `X-Forwarded-Proto` 是否会被 Edge 覆盖/剥离。
- 如果无法证明，改用连接/入口提供的信息，或把 scheme 固定为 `https`（项目主要场景）并在文档声明限制。
- 安全审查补充该威胁。

### U8 GET/HEAD 带 Body（Medium）

见 S10。建议旁路 `req.Body != nil && req.ContentLength != 0` 的 GET/HEAD。

### U9 上游升级（Medium）

补丁集中在 4 个文件，边界小；但 `proxyHTTPRequest`、`httpService.RoundTrip`、`newHTTPTransport` 是升级高频区域。

**建议**：

- 每次升级先跑“缓存关闭透明性”和“旁路透明性”回归。
- 补丁应用失败时停止发布，不自动合并。
- 记录 `upstream.lock` 的 commit 与 `go.mod` 依赖版本。

## 5. 必测项（上游兼容性门禁）

| 测试 | 目的 |
| --- | --- |
| A. 缓存关闭透明性 | 关闭时请求/响应/错误/连接/日志与未修改上游一致；无磁盘读写/后台任务 |
| B. 旁路透明性 | 不满足缓存条件的请求不改变语义；不提前消费 Body；不改变 Transport |
| C. 故障隔离 | 磁盘满/权限/元数据损坏/写失败时源站响应仍正常返回 |
| D. 上游回归 | 真实 Transport 下 AE/自动 gzip/透明解压/HTTP2/连接复用/取消/长连接/Upgrade |
| E. 再验证请求 | MISS→304/200 的第二次 origin 请求 URL/Host/Header 正确（U1） |
| F. HIT 响应 | Header/Content-Length/Body/Close/204（U2/U3） |
| G. 非安全方法失效 | POST/PUT/DELETE 2xx/3xx 后 GET 不命中旧对象（S3） |
| H. 内部 Location | 内部地址不被缓存/回放（U5） |
