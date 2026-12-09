# cloudflared-cache 全面独立审计报告

> 本报告已按 [`dsf-errata.md`](dsf-errata.md) 修订；`dsf-errata.md` 保留修订记录与维护者决策清单。

- 审计日期：2026-12-07
- 审计模式：只读审计（未修改代码、测试、配置、文档、ADR 状态或补丁；除本报告与 `dsf-errata.md` 外未保留项目文件改动）
- 审计对象：`/home/li/cloudflared-cache`
- 审计基线：分支 `main`，HEAD `4f6a1c996c1e867353a22720604fc56baa918c22`（`cache: implement D43 config-layer mechanism (stage A)`，2026-12-06 15:46:42 +0800）
- 上游锁定：`cloudflared 2026.3.0` / `d2a87e9b93456ad7f82417400f4209d513668487` / `go 1.24.0`；本机 Go `1.24.4 linux/amd64`
- 工作树：**不干净**。已跟踪修改：`.gitignore`、`docs/README.md`、`docs/file-size-gate.md`、`scripts/README.md`、`scripts/file-size.policy`；未跟踪：`docs/architecture-review/`、`references/`。这些未提交内容不视为已批准设计，只在报告中作为审查证据引用。
- 说明：审计过程中曾误写 `docs/fixtures/ingress-ae-probe_test.go.txt`，已立即从 HEAD 原样恢复；当前该文件工作树状态干净。

---

## 一、总体结论

### 1.1 总体判断

当前设计方向是合理的：把缓存限制在 `proxy.proxyHTTPRequest` 的 `RoundTrip` 调用点，缓存默认关闭、关闭时严格透传，安全侧采取“未匹配即旁路”和“身份请求旁路”的保守策略，存储采用标准库文件 + 原子 rename，不引入 Nginx/Varnish/Souin 依赖。这些判断与锁定版本 cloudflared 的真实调用链基本吻合。

但项目**远未达到可以继续大规模实现的状态**。当前代码只有配置解析、校验和 `Engine.RoundTrip` 透传骨架；缓存 Key、请求/响应准入、存储、singleflight、Vary、再验证、stale、Admin、指标全部未实现。现有测试只覆盖配置骨架，不能证明任何缓存语义。更严重的是，文档中存在多处与 Accepted 决策冲突的过期表述，AI 若按 `architecture.md` 或根 `README.md` 实现，会直接实现已被否决的 Accept-Encoding 归并方案或认为 D42/D43 尚未决定。

**结论：可以继续做设计收口和 T1b/T2 的准备工作，但不建议在解决本报告的 High 项之前进入 T2/T3 的缓存数据路径实现。** 当前不存在已证实的 Critical 问题（因为缓存数据路径尚不存在，运行时仍是透传）；存在多项 High，主要集中在：文档契约过期、Vary 查找模型缺失、再验证请求重建契约缺失、304 回放语义不清、D43 严格校验未落到活跃路径、未实现功能被配置静默接受。

### 1.2 最大风险

| 风险类别 | 最大风险 | 说明 |
| --- | --- | --- |
| 架构风险 | `Vary` 变体查找模型缺失 | 只定义 `baseKey || variantHash`，但没有 baseKey 到候选变体/Vary 名称的索引；请求到达时无法计算 variantHash。见 H-02、H-03 |
| 协议风险 | 304 回放和 304 合并语义不清 | GTS `/assets` 的主收益就是 `no-cache` + ETag 的 304 验证；若把源站 304 直接转给无条件的客户端，或未按 RFC 9111 §3.2/§4.3.4 处理 `Content-Length`/`Content-Encoding`/validator/`Set-Cookie`，会产生错误响应。见 H-07 |
| 实现风险 | 再验证请求未定义如何忠实重建 | `httpService.RoundTrip` 会原地改写 `req.URL.Host/Scheme/Host`；再验证若复用被改写的请求或漏掉 `User-Agent: ""`、`Connection`、`Cf-Warp-Tag-*`、`hostHeader`/SNI 行为，会把不同源站请求的结果写进同一 Key。见 H-06 |
| 安全/配置风险 | D43 严格校验未落到活跃 JSON/YAML 路径 | JSON 重复键 last-wins、大小写回退、`enabled: null` 被当作未设置（默认 true）可静默改变缓存策略；Accepted D43 明确要求拒绝。见 H-08、H-15 |
| 文档风险 | Accepted/Proposed 状态大面积过期 | 根 `README.md` 仍称 D42/D43 为 Proposed；`architecture.md` 仍写“按 token 排序”的 AE 规范化（与 D42b 保留 q 值/wildcard 冲突）；`implementation-plan.md`、`schedule.md`、`testing.md`、`phase0-recon.md` 同样过期。见 H-01 |

### 1.3 是否适合继续进入下一阶段

- **可以继续**：文档收口、D43 活跃路径严格化、测试基线重建、Edge→cloudflared Accept-Encoding 实测、Vary 查找模型设计、再验证/304 契约设计。
- **不建议**：直接开始 T3 响应准入或 T4 存储实现；在这些契约确定前实现，测试会变成“实现者自己假设的复述”，无法独立验证。
- **不需要推翻的决策**：D2 接入点、D4 标准库存储、D12 身份请求旁路、D40/D41 组装/发布形态、D42b “保留 q 值/wildcard 的完整协商指令”方向、D44 请求阶段规则匹配方向，均有充分依据。
- **需要维护者裁决或补充实验**：Vary v1 范围（完整 Vary vs 仅 AE 变体旁路其他 Vary）、304 对无客户端条件请求的返回形态、304 Set-Cookie 是否转发给本次客户端、Edge 是否转发 Accept-Encoding、`Cache *ConfigLayer` 的主配置字段类型。未实现功能已建议统一 fail-fast（见 `dsf-errata.md` MD-07）。

---

## 二、项目事实和审计范围

### 2.1 基线事实

| 项目 | 当前事实 | 证据位置 | 状态 |
| --- | --- | --- | --- |
| 上游版本 | `cloudflared 2026.3.0`，commit `d2a87e9b93456ad7f82417400f4209d513668487`，Go 指令 `1.24.0` | `upstream.lock`；已用 raw.githubusercontent.com 按该 commit 读取上游源码 | 已确认 |
| 本机工具链 | `go1.24.4 linux/amd64` | `go version` | 已确认 |
| 接入位置 | `proxy/proxy.go` 的 `proxyHTTPRequest`，`httpService.RoundTrip(roundTripReq)` 改为 `p.roundTrip(httpService, roundTripReq)` | `patches/0001-proxy.patch`；上游 `proxy.go` 已核对 | 已实现（补丁文件存在，未在当前工作树组装） |
| 缓存启用条件 | `cache.Requested` + `cache.Load` + `cache.New`；`TUNNEL_CACHE_ENABLED` 或规则来源触发；`Engine.Enabled` 默认 false | `patches/0005`；`cache/env.go`；`cache/engine.go` | 已实现门控；数据路径未实现 |
| 缓存 Key | 文档定义 baseKey（scheme/host/port/escapedPath/rawQuery）+ 变体；D42b 定义 AE 规范化完整协商指令 | `architecture.md` §5；`decisions.md` D42b | 已设计但未实现 |
| 响应准入 | 文档定义 200/203/204、无 Set-Cookie、无 private/no-store、Vary 非 `*`、CL>=0 且不超限、无 Trailer、非 SSE、非 206、非 HEAD 写入 | `architecture.md` §6.2；`requirements.md` CACHE-005 | 已设计但未实现 |
| 存储机制 | Body 独立文件 + JSON 元数据 + 内存索引；临时文件 + 原子 rename；64 MiB 对象 / 2 GiB 总量默认 | `decisions.md` D4/D6；`architecture.md` §8 | 已设计但未实现 |
| 并发控制 | 同 Key MISS 单 leader、等待者读已提交对象；等待者上限 32；`FlightGroup` 自研 | `decisions.md` D17；`architecture.md` §9 | 已设计但未实现 |
| 配置来源 | 环境变量、`TUNNEL_CACHE_RULES` JSON、`TUNNEL_CACHE_RULES_FILE`、`CLOUDFLARED_CACHE_CONFIG` YAML | `cache/env.go`、`rules.go`、`yaml.go` | 已实现解析；CLI/主配置未接线 |
| 配置合并 | CFG-006 优先级 + D43 字段级覆盖 + rules 整体替换；`ConfigLayer` 阶段 A 已实现 | `decisions.md` D43；`cache/layer.go` | 机制已实现未接线；活跃路径仍走旧合并逻辑 |
| 故障处理 | 配置非法 → 启动失败；非 ConfigError 的 engine 初始化失败 → 禁用缓存继续；数据路径 fail-open | `patches/0005`；`cache/engine.go`；`architecture.md` §3.2/§17 | 启动门控已实现；存储初始化/数据路径未实现 |
| 测试门禁 | 文件规模门禁、组装、补丁边界、build、相关包 test、cache race/vet | `scripts/verify.sh` | 脚本存在；当前 HEAD 未复跑；`.build` 为空 |
| 工作树 | 5 个已跟踪修改 + 2 个未跟踪目录；`references/` 被 `.gitignore` 忽略 | `git status` | 不干净 |

### 2.2 实际审查的文档

已完整或重点阅读：

- `AGENTS.md`、根 `README.md`、`upstream.lock`
- `docs/README.md`、`docs/ai-development.md`
- `docs/requirements.md`
- `docs/decisions.md`
- `docs/architecture.md`
- `docs/implementation-plan.md`（重点 T1/T2/T3/T7、准备度、配置/CF 注入章节）
- `docs/phase0-recon.md`
- `docs/security.md`
- `docs/testing.md`
- `docs/verification.md`
- `docs/config-reference.md`
- `docs/static-cache.md`
- `docs/rule-model.md`
- `docs/gotosocial.md`
- `docs/schedule.md`
- `docs/operations.md`
- `docs/upstream-maintenance.md`
- `docs/file-size-gate.md`
- `docs/cloudflared-cache-ai-agent-spec-v0.1.0.md`
- `docs/architecture-review/README.md` 及 01–04（未跟踪的审查记录）
- `docs/fixtures/ingress-ae-probe_test.go.txt`、`docs/fixtures/cache-config-layer-probe_test.go.txt`
- `references/README.md`

### 2.3 实际审查的代码与脚本

- `cache/` 全部：`engine.go`、`config.go`、`env.go`、`rules.go`、`yaml.go`、`layer.go`、`host.go`、`size.go`、`log.go` 及全部 `_test.go`
- `patches/` 全部 4 个补丁及 `patches/README.md`
- `scripts/` 全部脚本与 `scripts/filesize/main.go`、`scripts/file-size.policy`
- 上游锁定版本源码（通过 raw.githubusercontent.com 按 commit 读取）：`proxy/proxy.go`、`proxy/logger.go`、`ingress/origin_proxy.go`、`ingress/origin_service.go`、`connection/http2.go`、`connection/connection.go`、`config/configuration.go`、`orchestration/orchestrator.go`、`cmd/cloudflared/tunnel/configuration.go`、`go.mod`
- Go 1.24.4 `net/http/transport.go` 自动压缩/解压相关源码
- 参考源码：Nginx、Varnish、Caddy、Souin 的关键文件（见第五节）

### 2.4 实际执行的验证

| 验证 | 命令/方式 | 结果 |
| --- | --- | --- |
| 文件规模门禁 | `go run ./scripts/filesize/main.go` | `file-size OK: source warn/max 400/800, test warn/max 600/1200 (0 warning(s))` |
| 独立 Transport AE 探针 | 在 `/tmp/aeprobe` 使用 Go 1.24.4 默认 `http.Transport` + `httptest`，复现 D42a 矩阵 | 与 D42a 表一致，并补充 HEAD 与 HTTP/2 `Content-Length` 观察 |
| 上游源码核对 | `curl` raw.githubusercontent.com 按锁定 commit 读取 | 确认 `DisableCompression` 未设置、`proxyHTTPRequest` 调用点、URL 原地改写、H2 `Content-Length` 特殊处理、`shouldFlush` |
| 参考仓库版本 | `git -C references/... log -1` | 4 个仓库 commit 与 `references/README.md` 一致；Nginx 提交日期不一致（见 L-01） |
| 项目 Go 测试 | **未执行** | `.build` 为空；运行 `assemble.sh` 会下载上游并写入 `.build`，审计纪律下未执行 |
| `go test -race` / `go vet` | **未执行** | 同上 |
| 补丁边界检查 | **未执行** | 依赖 `.build/<tag>`，不存在 |
| GoToSocial E2E / 性能 / Release | **未执行** | 无环境，也不在本次只读审计范围 |

### 2.5 未能审查的内容

- 当前 HEAD 上真实组装后的补丁应用结果、真实 `go build`、`go test`、`race`、`vet`。
- 真实 Edge→cloudflared 请求形态（尤其 `Accept-Encoding`、`X-Forwarded-Proto`、`Host`）。
- 真实 GoToSocial `/assets`、`/fileserver`、S3 302 行为。
- 缓存数据路径（不存在）。
- 性能、内存、磁盘、恢复时间。
- CI、Release、自动上游同步（不存在）。
- 参考项目以外的 ATS/Squid/Envoy/HAProxy（未本地检出）。

---

## 三、架构与职责审查

### 3.1 当前真实调用链

```text
Cloudflare Edge
  |
  v
connection/http2.go 或 connection/quic_connection.go
  |
  v
proxy.Proxy.ProxyHTTP
  |-- ingressRules.FindMatchingRule(req.Host, req.URL.Path)
  |-- applyIngressMiddleware
  |-- isWebsocket / disableChunkedEncoding
  v
proxy.proxyHTTPRequest
  |-- 非 WS: roundTripReq = tr.Request（同一指针，不克隆）
  |-- WS:   tr.Clone + Connection: Upgrade / Upgrade: websocket
  |-- 非 WS: Connection: keep-alive
  |-- 空 User-Agent 显式置空
  v
p.roundTrip(httpService, roundTripReq)        <-- patch 0001
  |-- cacheEngine == nil -> httpService.RoundTrip(roundTripReq)
  |-- 否则 -> cache.Engine.RoundTrip(roundTripReq, httpService)
  v
ingress.httpService.RoundTrip                  <-- 原地改写 URL.Host/Scheme，可能改写 Host/X-Forwarded-Host，可能设置 DialTLSContext
  v
http.Transport（DisableCompression=false） -> origin
  |
  v
(*http.Response) 返回
  |
  v
proxyHTTPRequest:
  defer resp.Body.Close()
  复制 resp.Header 到 headers
  tr.AddSpans(headers)
  w.WriteRespHeaders(resp.StatusCode, headers)
  101 -> stream.Pipe
  其他 -> cfio.Copy(w, resp.Body)
  copyTrailers(w, resp)
```

关键事实（均有上游源码证据）：

1. `proxyHTTPRequest` 对非 WebSocket 请求**复用 `tr.Request` 同一个指针**，并在调用前设置 `Connection: keep-alive`、空 UA；WebSocket 会克隆并设置 Upgrade 头。
2. `httpService.RoundTrip` **原地修改** `req.URL.Host`、`req.URL.Scheme`，可能设置 `X-Forwarded-Host` 并改写 `req.Host`，可能设置 `DialTLSContext`。
3. `proxyHTTPRequest` **只把 `resp.Header` 交给 `WriteRespHeaders`**，不读取 `resp.ContentLength`。
4. `http2RespWriter.WriteRespHeaders` 仅当 `header` 中存在 `content-length` 时把它写到 HTTP/2 响应头；`shouldFlush` 在缺少 `Content-Length` 时把响应当作流式。
5. 响应 Body 的关闭责任在 `proxyHTTPRequest`；缓存返回的 Body 不得提前关闭或重复关闭。
6. `newHTTPTransport` 未设置 `DisableCompression`，Go 默认 `false`。

### 3.2 透明性证明（关闭 / 引擎禁用 / 当前骨架）

#### A. 缓存关闭（`cacheEngine == nil`）

- 路径：`Proxy.roundTrip` 判断 `p.cacheEngine == nil`，直接 `return origin.RoundTrip(req)`。
- 请求：同一个 `*http.Request` 指针，不修改任何字段。
- 响应：原样返回 `*http.Response`，不包装 Body，不改 Header。
- 日志：不产生缓存决策日志。
- 后台任务/磁盘/goroutine：无。
- 证据：`patches/0001-proxy.patch`；`cache/engine_test.go` 的 `TestEngineDisabledPassthrough`、`TestEngineDisabledEmitsNoLog`。
- 结论：**可以证明在当前代码下透明**。这是严格透明路径，不依赖未来实现。

#### B. 引擎存在但 `cfg.Enabled == false`

- 路径：`Engine.RoundTrip` 第一次判断 `!e.cfg.Enabled`，直接 `return origin.RoundTrip(req)`。
- 请求/响应：同一指针、原样返回；不修改 Header/Body；不写日志；不启动任务。
- 证据：`cache/engine.go` 第 38–41 行；`TestEngineDisabledPassthrough`（通过 `New(DefaultConfig())`）。
- 结论：**可以证明在当前代码下透明**。
- 注意：`cache.New` 在校验阶段仍会校验 `Probe`/`Admin` 等未实现字段；若配置文件中存在非法 admin token 路径，即使 `enabled=false` 也可能启动失败。这是启动期行为差异，不是 HTTP 请求路径差异。见 M-15。

#### C. 引擎启用但仍是骨架（当前 `engine_not_implemented`）

- 路径：`Engine.RoundTrip` 记录一条 Debug 决策日志（`event=cache_request`、`result=bypass`、`reason=engine_not_implemented`、`host`、`cache_key_hash`），然后 `return origin.RoundTrip(req)`。
- 请求/响应：同一指针、原样返回；不修改 Header/Body；不写盘；不启动任务。
- 日志：比未修改上游多一条 Debug 日志；字段经 `TestEngineLogFixedFields` 和 `TestEngineLogsHashNotPath` 约束，不含 method/path/query/Cookie/Authorization/Body。
- 证据：`cache/engine.go` 第 42–45 行；`cache/log.go`；上述两个测试。
- 结论：**HTTP 层透明；日志层不完全逐字一致**（这是有意的可观测性差异，不是代理行为差异）。

#### D. BYPASS / MISS / HIT / 缓存内部失败 / 源站错误 / 取消

- **当前代码不存在这些路径**。`Engine.RoundTrip` 只有“关闭透传”和“启用但仍透传”两种行为。
- 因此**无法为这些路径提供透明性证明**。任何声称“BYPASS 不改变行为”“MISS 只是 tee”“HIT 安全”的说法，目前都只是设计承诺，不是代码事实。
- 设计层面需要证明的透明性条件（目前只有文字，没有实现与测试）：
  - BYPASS 不消费 `req.Body`、不修改 `req.Header`、不复制 `req`、不改变 `req.Context()`；
  - BYPASS 返回的 `*http.Response` 必须与 origin 返回的是同一对象或等价对象（Header/Body/Trailer/ContentLength/Request 字段一致）；
  - MISS 的 tee Body 必须保持 origin Body 的字节流和关闭语义；磁盘写失败不得截断客户端响应；
  - HIT 必须重建 `Header`（含 `Content-Length`，204 除外）、`StatusCode`、`Status`、`Proto`、`Request`、`Body`，且不得重放 hop-by-hop；
  - 缓存内部错误只能 fail-open 到 origin，不得把缓存错误包装成 origin 错误；
  - 取消/超时必须传播到 origin 和磁盘 I/O，但不得让一个请求的取消影响其他等待者。

### 3.3 架构分层评价

| 层 | 是否必要 | 评价 |
| --- | --- | --- |
| `Engine` | 必要 | 唯一接入点；进程级单例；应保持薄，只做编排 |
| `Policy`（请求/响应准入、freshness） | 必要 | 但建议以纯函数 + 表驱动测试实现，不必先抽象成接口 |
| `Key` / `Vary` | 必要 | 当前设计缺少候选变体查找；见 H-02 |
| `CacheControl` 解析 | 必要 | 不能用逗号切分；自定义解析合理，但必须有 RFC 级测试 |
| `Store` / `Index` / `Lease` | 必要 | D4 决策合理；复杂度主要在并发/恢复，不在文件 API |
| `FlightGroup` / `tee` | 必要但高风险 | tee-to-disk + 等待者读已提交对象确实不能用 `x/sync/singleflight` 直接表达；自研有理由，但必须保持小而可证明 |
| `Revalidate` / `Stale` / `Refresh` | v1 需要，但可分期 | `no-cache`/ETag 是 GTS 主场景；背景刷新可先关闭 |
| `Probe` / `Scheduler` | **v1 不需要** | PROBE Deferred；不应在 v1 代码中引入 `Scheduler` 接口或 EDF 运行时 |
| `Admin` / `Metrics` | v1 后期 | 默认关闭；不要为了“字段已存在”提前实现 |
| `ConfigLayer` | D43 已批准 | 反射合并可行但脆弱；必须用同步测试和严格解析兜底 |

### 3.4 复杂度与重复实现

1. **`architecture.md` 规划 19 个文件，超过必要粒度**。建议 v1 合并：
   - `key.go` + `vary.go`（变体是键的一部分）；
   - `stale.go` + `refresh.go`（同一状态机）；
   - `store.go` + `index.go` + `lease.go` 可保留拆分，但必须先证明并发边界；
   - `scheduler.go` / `probe.go` 不进入 v1。
2. **`Scheduler` 接口是为 Deferred PROBE 预留的抽象**，v1 不应出现在代码中。删除可减少状态和接口。
3. **`Policy`/`Store` 接口**在当前规模下可以先不用接口，直接用具体类型 + 纯函数；等测试需要替身时再抽象。接口不是错误，但会增加无收益的间接层。
4. **两套 YAML 解析和两套合并逻辑**是明确的重复：
   - `cache/yaml.go` 的 `yamlRoot/yamlCache/yamlRule`；
   - `cache/layer.go` 的 `ConfigLayer` + `Rule.UnmarshalYAML` 复用 `yamlRule`；
   - `cache/env.go` 的逐字段 env 覆盖。
   D43 接线后应只保留 `ConfigLayer` 一条路径；否则同一个配置在不同来源下语义不同。
5. **`Rule` 模型对 v1 偏大**：`allow_cookie_public`、`assume_public_media`、`cloudflare_ttl`、`probe` 都是未实现或 Deferred 字段。建议从 v1 schema 删除，或明确拒绝非零/true 值；不要让配置表面大于实现能力。
6. **反射合并**：`applyLayer` 依赖字段名匹配和 `Optional` 形状识别，`leafStructs` 硬编码 `Rate`；这对新增字段是脆弱的。D43 已批准该机制，但建议：
   - 保留 `TestLayerConfigFieldSync`；
   - 为每个嵌套结构增加显式 merge 测试；
   - 考虑用显式 `Apply` 方法或代码生成替代反射，减少“字段漂移时静默丢设置”的风险。
7. **`host.go` 的主机校验**是小型纯函数，合理；但 `normalizeHosts` 不去端口、不处理尾点，校验与匹配/键可能不一致，需统一。

### 3.5 一个值得认真考虑的简化方案

**v1 只支持隐式 `Accept-Encoding` 变体；遇到除 `Accept-Encoding` 之外的 `Vary` 整体旁路。** 具体边界必须写成：

| 响应 `Vary` | 存储 | 查找/命中 | 说明 |
| --- | --- | --- | --- |
| 无 `Vary` | 可存储（仍受 D13 隐式 AE 变体约束） | 按隐式 AE 变体查找 | 不能把“无 Vary”解释成“无变体”，除非同时修改 D13 |
| `Vary: Accept-Encoding` | 可存储 | 按 D42b 的 AE 契约查找 | 隐式 AE 与显式 AE 必须去重，使用同一规范化函数 |
| `Vary` 含其他字段（单独或与 AE 同时） | 不存储 | 不命中 | 整体旁路；不能只忽略不支持的字段 |
| `Vary: *` | 不存储 | 不命中 | RFC 9111 §4.1 |

- 收益：避免“baseKey→候选变体/Vary 名称”的索引和 `Vary` 逐头规范化，消除 H-02/H-03 的大部分复杂度；对 GoToSocial `/assets`、`/fileserver` 这类静态资源，通常没有其他 `Vary`，影响很小。
- 代价：不支持 `Vary: Accept-Language` 等；违反当前 `CACHE-003` 的“支持 Vary”字面要求，需要维护者明确收窄需求。
- **存储与查找必须使用同一支持范围**：不能在写入时拒绝其他 Vary，却在 HIT 查找时允许旧元数据命中；启动恢复时必须隔离“包含不支持 Vary”的旧对象。
- 结论：如果维护者愿意把 v1 定位为“静态文件/指定目录 + AE 变体”，这是比“现在设计一个不完整的 Vary 索引”更可靠的路径。若不收窄，则必须补 H-02/H-03 的完整设计。

---

## 四、HTTP 标准和 Transport 审查

### 4.1 逐项矩阵

> 判定口径：RFC 9111/9110 的 MUST/SHOULD/MAY；项目额外策略单独标注。当前“实现”列若为“无”，表示代码还没有该逻辑，不代表设计一定错误。

| # | 主题 | RFC | 规范性质 | 当前项目策略 | 当前实现 | 判定 | v1 建议/风险 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 请求方法资格 | 9110 §9 | GET/HEAD 可缓存；其他方法不缓存 | 只 GET/HEAD 读写；其他旁路 | 无 | 符合（设计） | 需补不安全方法失效，见 #3 |
| 2 | 请求 Cache-Control | 9111 §5.2.1 | 多数 advisory；`no-store` 是 MUST NOT 存储 | 未处理 | 无 | **不符合 no-store（存储）** | 请求 `no-store`：指令语义 MUST NOT store（请求指令整体 advisory，项目选择实现）；读旁路为项目策略；`no-cache`/`max-age` 可选 |
| 3 | 不安全方法失效 | 9111 §4.4 | 收到 2xx/3xx 的非安全请求必须使目标 URI 失效 | 只旁路，不失效 | 无 | **不符合 MUST** | 目标 URI MUST；同源 `Location`/`Content-Location` MAY；跨源 MUST NOT；见 H-04 |
| 4 | 响应 Cache-Control | 9111 §5.2.2 | 共享缓存必须遵守 no-store/private/no-cache/must-revalidate/s-maxage 等；未知指令 MUST 被忽略（§5.2.3） | 设计遵守 | 无 | 部分符合 | `s-maxage` 未隐含 proxy-revalidate；非法/冲突旁路是项目策略，不能与“未知指令”混为一谈；见 M-01/E-13 |
| 5 | Expires | 9111 §5.3 | 无 max-age 时使用；非法/过去视为 stale | 设计使用 | 无 | 部分符合 | 需定义非法/缺失 Date 回退；见 M-02 |
| 6 | Date | 9110 §6.6.1 | 用于 Age/Expires 计算 | 设计使用 | 无 | 部分符合 | 缺失/非法时用接收时间；单调时钟 |
| 7 | Age | 9111 §5.1 | 缓存必须计算 current age | 设计公式正确 | 无 | 部分符合 | 多值/非法/缺失回退；HIT 重算 |
| 8 | ETag | 9110 §8.8.3 | 不透明 validator | 设计存储/回传 | 无 | 符合（设计） | 304 更新 ETag；弱比较由 origin 处理 |
| 9 | Last-Modified | 9110 §8.8.2 | 可作为 validator | 设计使用 | 无 | 符合（设计） | 无 ETag 时才用 IMS |
| 10 | If-None-Match | 9110 §13.1.2 | 条件请求 | 设计再验证 | 无 | 符合（设计） | 客户端条件请求语义需定义 |
| 11 | If-Modified-Since | 9110 §13.1.3 | 条件请求 | 设计再验证 | 无 | 符合（设计） | 非法日期忽略 |
| 12 | 304 处理 | 9111 §4.3.2/§4.3.4/§3.2 | 先按 validator 选择存储响应；再按 §3.2 添加/替换头，例外包括 Content-Length 等 | 设计“合并允许头” | 无 | **不完整** | 按 §3.2 添加/替换+例外；按 §4.3.4 选 validator；无匹配不得更新；见 H-07 |
| 13 | Vary | 9111 §4.1 | 只有 Vary 指定头匹配才能复用；缺失只能匹配缺失 | 设计支持 | 无 | **不符合/设计缺口** | absent vs empty、逐头规范化、候选查找；见 H-02/H-03 |
| 14 | Authorization | 9111 §3.5 | 默认不共享；public/must-revalidate/s-maxage 可共享 | 一律旁路 | 无 | 比标准更严格，安全 | 保持 |
| 15 | Cookie | 9111/6265 | 共享缓存不能跨用户 | 一律旁路 | 无 | 比标准更严格，安全 | 保持 |
| 16 | Set-Cookie | 6265 | 不禁止缓存；共享缓存通常不存 | 不存储 | 无 | 安全（项目策略） | 不持久化是项目策略；304 中是否向本次客户端转发必须单独定义；见 E-05 |
| 17 | private | 9111 §5.2.2.7 | 共享缓存不得存储 | 不存储 | 无 | 符合 | 保持 |
| 18 | no-store | 9111 §5.2.1.5/§5.2.2.5 | 请求/响应不得存储任何部分 | 不存储 | 无 | 符合（设计） | 请求侧 no-store：指令语义 MUST NOT store（整体 advisory）；读旁路为项目策略 |
| 19 | no-cache | 9111 §5.2.2.4 | 可存储但每次使用前验证 | 设计验证 | 无 | 符合（设计） | qualified 形式按 unqualified 处理并记录 |
| 20 | must-revalidate | 9111 §5.2.2.2 | 过期后不得复用 | 设计遵守 | 无 | 符合（设计） | `s-maxage` 隐含 proxy-revalidate |
| 21 | s-maxage | 9111 §5.2.2.10 | 覆盖 max-age；隐含 proxy-revalidate | 设计覆盖 max-age | 无 | 部分符合 | 补隐含 proxy-revalidate |
| 22 | stale-if-error | 5861 | 扩展；不理解可忽略 | 自定义 Grace/Keep | 无 | 非强制；需记录限制 | 不要伪装支持 RFC 5861 |
| 23 | stale-while-revalidate | 5861 | 扩展 | 自定义 Grace + 刷新 | 无 | 非强制；语义需定义 | `STATIC-003` 的 background update 未细化 |
| 24 | 请求/响应缓存资格 | 9111 §3 | 只有可缓存响应才能存储 | 设计状态码/头白名单 | 无 | 设计合理 | 404/410 负缓存缺少配置字段 |
| 25 | 新鲜度计算 | 9111 §4.2 | 优先级 s-maxage > max-age > Expires - Date > 规则回退 | 设计正确 | 无 | 部分符合 | 缺 Date/Expires 回退和非法值策略 |
| 26 | Range/206/416 | 9110 §14 | 项目 v1 可旁路 | 一律旁路 | 无 | 安全 | v2 再从完整对象提供 |
| 27 | HEAD | 9110 §9.3.2 / 9111 §4.3.5 | 无 Body；可复用 GET 头 | 只读 GET 元数据 | 无 | 设计合理 | 需明确 200 更新/失效（SHOULD） |
| 28 | 负缓存 | 9111 §4 | 404/410 可缓存但非默认 | CACHE-005 说“仅显式负缓存”，但 Config/Rule 无字段 | 无 | **需求与 schema 不一致** | 要么删需求，要么加显式字段 |
| 29 | 不完整响应 | 9111 §3.3 | 不完整响应不得作为完整对象 | 设计 EOF 提交/中断放弃 | 无 | 符合（设计） | 必须测试写入中途中断 |
| 30 | 变体隔离/再验证 | 9111 §4.1/§4.3 | 变体不能串；validator 不跨 variant | 设计 | 无 | 部分符合 | 304 改变 Vary 需重建索引 |
| 31 | Content-Length | 9110 §8.6 | 204/1xx 不得发送；值与 Body 一致 | 设计 CL>=0 | 无 | **HIT/204 未明确** | cloudflared 接入契约：非 204 HIT 写 Header CL；204 不写 CL；见 H-11/E-06 |
| 32 | Transfer-Encoding/逐跳头 | 9110 §7.6.1 / 9112 §6.1 | 中间件必须移除 Connection 及其点名字段 | 设计过滤 | 无 | 符合（设计） | 存储和回放都要过滤 |
| 33 | 101/Upgrade | 9110 §7.8 | 101 不能缓存 | 旁路 | 无 | 符合 | 必须测试 |
| 34 | SSE/流式 | 9110 | 未知长度/流式不宜缓存 | 旁路 | 无 | 安全 | 用 `mime.ParseMediaType` 判定 |
| 35 | Trailer | 9110 §6.5 | Trailer 语义特殊 | 不缓存 | 无 | 安全 | 必须检查 Header 和 resp.Trailer |
| 36 | 传输语义/连接复用 | 9112 §9 | 缓存不得改变连接语义 | 设计不改 Transport | 无 | 符合（设计） | 关闭/BYPASS 必须原样调用 origin |
| 37 | 客户端条件请求 | 9111 §4.3.2 | 缓存应评估条件；304 的 ETag 不在客户端列表时 MUST 生成 200 | 未定义 | 无 | 不完整 | 按 §4.3.2 评估；不等于“始终 200”或“始终 304” |
| 38 | Cache-Status | 9211 | 可选 | 使用 X-Cache | 无 | 非强制 | 不要声称 RFC 9211 |
| 39 | immutable | 8246 | 新鲜期内不验证 | 设计遵守 | 无 | 符合（设计） | 仅新鲜期内 |
| 40 | GET 带 Body | 9110 §9.3.1 | 语义未定义 | 未旁路 | 无 | **风险** | 建议非空 Body 的 GET/HEAD 旁路 |

> 补充（复核二）：本矩阵未单列 `must-understand`（§5.2.2.3）与 `no-transform`（§5.2.1.6/§5.2.2.6）；qualified `no-cache`/`private` 的字段级语义 v1 不实现，按无参数处理。完整指令覆盖率见 `dsf-errata.md` E-14。

### 4.2 D42a 事实复核（独立实验）

我在 `/tmp/aeprobe` 用 Go 1.24.4 默认 `http.Transport` + `httptest` 独立复现了 D42a，不依赖项目文件。结果如下（`gz-payload-0123456789` 的 gzip 为 45 B，解压后 21 B；identity 为 24 B）：

| 请求 AE | 源站响应 | 源站线上 AE | 响应 CE 头 | 响应 CL 头 | `ContentLength` | `Uncompressed` | 缓存层 Body |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 缺失 | gzip | `gzip`（自动补） | 删除 | 删除 | -1 | true | 解压后明文 21 B |
| `""`（显式空值） | gzip | `,gzip` | 删除 | 删除 | -1 | true | 解压后明文 |
| `gzip` | gzip | `gzip` | `gzip` | 45 | 45 | false | gzip 原样 |
| `identity` | gzip（违规） | `identity` | `gzip` | 45 | 45 | false | gzip 原样，不可回放给该客户端 |
| `gzip;q=0` | gzip（违规） | `gzip;q=0` | `gzip` | 45 | 45 | false | 同上 |
| `br, gzip` | gzip | `br, gzip` | `gzip` | 45 | 45 | false | gzip 原样 |
| 缺失 | identity | `gzip` | 无 | 24 | 24 | false | identity |
| `""` | identity | `,gzip` | 无 | 24 | 24 | false | identity |
| 任一显式 AE | identity | 同请求值 | 无 | 24 | 24 | false | identity |
| 缺失（HEAD） | gzip | **不补** | `gzip` | 45 | 45 | false | HEAD 无 Body |

证据：

- Go `src/net/http/transport.go`（go1.24.4）第 2755–2773 行：仅当 `!DisableCompression`、`Header.Get("Accept-Encoding") == ""`、`Range == ""`、`Method != "HEAD"` 时自动补 `Accept-Encoding: gzip`。
- 同文件第 2380–2387 行：仅当 `addedGzip` 且响应 `Content-Encoding: gzip` 时，删除 `Content-Encoding`、`Content-Length`，设 `ContentLength=-1`、`Uncompressed=true`。
- cloudflared `ingress/origin_service.go` 的 `newHTTPTransport` 未设置 `DisableCompression`，因此上述默认行为成立。

**结论：D42a 的核心事实成立。** 补充三点 D42a 文档未覆盖的观察：

1. **HEAD 缺失 AE 不会自动补 gzip**，所以“缺失 AE 一律旁路”的 D42b 请求准入是必要的，不能把 HEAD 与 GET 混为一谈。
2. 未自动解压的响应，`resp.Header` **确实包含 `Content-Length`**（HTTP/1 和 HTTP/2 都验证过）；因此 HIT 回放只要保存/重建 Header 就能满足 `WriteRespHeaders` 的 CL 需求。但“只设 `resp.ContentLength` 不设 Header”仍会出错。
3. 自动解压响应不仅 CL=-1，连 `Content-Length` 头也被删除；因此任何“只检查 CL 头”或“只检查 ContentLength 字段”的准入都不完整，D42b 的请求准入必须独立存在。

**证据缺口：**

- D42a 表声称 “2 源站模式 × 6 AE 输入 = 12 例”，但表中只列 9 行（部分行把 4 个显式 AE 合并为“任一显式 AE”）。HEAD 未列入。建议补全表格或明确“合并行代表多例”。
- **没有测量 Cloudflare Edge→cloudflared 的入站 `Accept-Encoding`**。D42a 只测 cloudflared Transport→origin。若 Edge 在到达 cloudflared 前剥离或改写 AE，D42b “缺失/空 AE 一律 BYPASS”会让绝大多数请求旁路，GTS `/assets` 的收益可能接近 0。这是**产品可行性**问题，不是协议正确性问题，但必须在 M0 前实测。见 H-13。
- 没有测试多行 `Accept-Encoding`、`gzip ; q=0.5`、非法 q、`identity;q=0` 等语法边界。

### 4.3 D42b 缓存表示契约逐项审查

> 结论先行：**方向正确，保守且可审计；但还不足以直接实现。** 需要补 q 值语法、wildcard 具体性、CE allowlist、Vary 去重、representation schema、HIT 响应头重建的精确规则。

| 问题 | 裁决/现状 | 审计判断 |
| --- | --- | --- |
| A. 缺失/空 AE 是否旁路 | 裁决：一律 BYPASS | **安全但低命中**。需要 Edge 入站 AE 实测；否则可能白做。若 Edge 不转发 AE，建议重新评估是否把缺失/空值规范化为 identity 表示并只存 identity 响应（需新决策）。 |
| B. 非空 AE 合法性 | 裁决：严格解析，无法解析旁路 | 方向正确。但“严格”未定义 q 值语法（`q=1.0`/`q=0.50`/`q=.5`/`q=1.001`）、OWS、参数、空元素、多行合并。必须写 RFC 9110 §12.5.3 级表驱动测试。 |
| C. Key 保存原始头还是规范化集合 | 裁决：规范化完整协商指令，保留 q/wildcard | 符合 RFC 对 q 值偏好的语义；比“集合归并”更安全。代价是键碎片化，需量化命中率。 |
| D. 是否保留 q 值与优先级 | 裁决：保留 | 正确。`gzip;q=1, br;q=0.5` 与 `gzip;q=0.5, br;q=1` 不同 Key。 |
| E. identity vs `gzip;q=0` | 裁决：不同变体 | 正确。`identity` 显式接受 identity；`gzip;q=0` 只拒绝 gzip，identity 仍默认接受。两者可共享表示但不可共享偏好；分开是安全的。 |
| F. wildcard | 裁决：保留 `*` | 正确。需要明确“具体 token 优先于 `*`”：`gzip;q=0, *;q=1` 中 gzip 不可接受；`*;q=0` 排除 identity 除非显式 identity。当前裁决只写了 identity 的特例，未写通用 token 的具体性规则。 |
| G. 多个 Content-Encoding | 裁决：完整检查编码链 | 正确。需要按 HTTP 字段列表规则解析多个 CE 字段和多值，并拒绝非法/空元素。 |
| H. 重复/冲突 q | 裁决：旁路 | 安全、简单。需测试重复 token、重复 q、大小写重复。 |
| I. 非法语法 | 裁决：旁路 | 正确。需定义“非法”的完整语法。 |
| J. 源站返回客户端不接受的编码 | 裁决：响应准入拒绝存储 | 正确。但 origin 的响应仍会透传给客户端（origin 违规）；缓存不加重问题。 |
| K. HIT 是否再次校验 CE | 裁决：是 | 正确，虽然是冗余防守。必须用与存储时相同的纯函数。 |
| L. HIT 校验失败 | 裁决：按 MISS 回源，含正常存储规则 | 正确。注意不能把“回源”实现成直接 `origin.RoundTrip` 而绕过请求准入/日志/指标；必须走 Engine 的正常 MISS 路径。 |
| M. representation 元数据 | 裁决：schema 版本的一部分 | 正确。需要写明 schema 字段、版本号、迁移/隔离策略；`"wire"` 指 Transport 交付字节。 |
| N. 存 Transport 交付的原样 Body | 裁决：是 | 正确；不做 gzip/gunzip。与 Varnish 的“统一 gunzip”模型不同，不能照搬。 |
| O. 解压/压缩/重新编码 | 裁决：否 | 正确。避免改变表示和 CL。 |

**仍需补充的 D42b 规则（建议写入 `decisions.md`/`architecture.md` 的契约）：**

1. **q 值规范形式**：例如统一输出三位小数或去尾零；明确 `q=1` ≡ `q=1.0` ≡ `q=1.00` ≡ `q=1.000`；`q=0` ≡ `q=0.0`；拒绝 `q=.5`、`q=1.001`、`q=2`、负数、非数字、空 q。
2. **wildcard 具体性**：显式 token 优先于 `*`；`*;q=0` 排除 identity，除非有显式 identity 指令；`identity;q=0` 排除 identity；无 CE 按 identity 处理。
3. **多字段/多行 AE**：按 RFC 9110 字段列表合并；空元素非法；重复 token 按裁决旁路。
4. **CE allowlist**：明确 v1 允许的编码集合（至少 `identity`、`gzip`；是否允许 `br`/`zstd`/`deflate` 必须写清）。裁决说“必须单独维护显式编码 allowlist”，但当前没有任何清单。
5. **Vary 去重**：隐式 AE 与响应 `Vary: Accept-Encoding` 必须使用同一个规范化函数，且不能重复计入 variantHash。
6. **HIT 响应头重建**：必须从存储元数据重建 `Content-Length`（非 204）、`Content-Encoding` 链、`Vary`、`ETag`、`Last-Modified`、`Cache-Control`、`Date`、`Age`；不得把存储时的 `Connection`/`Transfer-Encoding`/`Trailer` 回放。
7. **响应表示与请求协商**：响应准入检查的是“该响应能否返回给当前请求的客户端”，不是“该响应能否与另一个请求共享”；两个判断不能合并。
8. **Content-Length 与实际字节**：存盘后必须校验；不一致拒绝存储；HIT 回放时 Header 与 Body 必须一致。
9. **`ContentLength < 0` 不能替代表示安全校验**：D42b 已写明；实现时不要用 CL 作为唯一门。
10. **HEAD**：HEAD 不写缓存；HEAD 读取 GET 元数据时，必须按 HEAD 请求的 AE 计算变体，不匹配则 MISS；不能返回 GET 的 Body。

### 4.4 关键协议问题（按严重度）

1. **不安全方法失效（H-04）**：RFC 9111 §4.4 是 MUST。项目只写“POST 等永不读写缓存”，旁路不等于失效。若 POST/PUT/DELETE 成功修改了 `/assets` 或 `/fileserver` 的资源，后续 GET 仍可能命中旧对象。必须在 Engine 入口观察所有方法，收到 2xx/3xx 后使目标 URI 失效（删除所有匹配对象，或标记为 invalid 并要求后续请求必须验证）；同源 `Location`/`Content-Location` 是 MAY，跨源 MUST NOT；需定义目标 URI 规范化，并处理与在途 MISS/refresh 的竞态。
2. **请求 `Cache-Control: no-store`（H-05）**：RFC 9111 §5.2.1.5 的 MUST NOT 是“不存储该请求及其响应”；“读旁路”是项目策略（RFC 明确说请求由缓存满足时 no-store 不适用于已存储响应）。实现上至少必须保证不写盘、不参与共享填充；读旁路可按项目策略采用。
3. **304 回放（H-07）**：源站 304 是给缓存的验证结果，不是给客户端的最终响应。对于没有客户端条件的 GET，缓存必须在 304 后返回 **200 + 存储的 Body**（按 §3.2 更新头，并处理 §4.3.2 的客户端条件）；对于客户端带 `If-None-Match`/`If-Modified-Since` 且匹配的请求，可以返回 304。当前文档只写“304 保留 Body 合并头”，没有写“返回 200 还是 304”，这是 GTS `/assets` 主路径的致命歧义。
4. **304 合并（H-07）**：按 RFC 9111 §3.2，默认是“把 304 的每个头添加/替换到存储响应”，例外包括 §3.1 不存储字段、存储响应依赖的字段、接收方自动处理字段、`Content-Length`；不是简单黑名单。还必须先按 §4.3.4 用强/弱 validator 选择要更新的存储响应，无匹配则 MUST NOT 更新。`Set-Cookie` 不是 §3.2 的通用例外；项目可以选择不持久化，但“是否向本次客户端转发”必须单独定义（E-05）。304 中的 `Vary` 若改变，必须重建变体索引。
5. **204（H-11）**：RFC 9110 §8.6 MUST NOT 发送 `Content-Length`；HIT 204 不得设置 CL/TE，Body 用 `http.NoBody`。
6. **HIT `Content-Length`（H-11）**：这是 cloudflared 接入契约，不是 HTTP 通用要求。`proxyHTTPRequest` 只复制 `resp.Header`；HIT 若只设 `resp.ContentLength`，`WriteRespHeaders` 看不到 CL，`shouldFlush` 会按流式处理。因此非 204 HIT 应在 Header 中设置 CL；204 不设。
7. **`s-maxage` 隐含 proxy-revalidate（M-01）**：RFC 9111 §5.2.2.10。只有显式检查 `must-revalidate`/`proxy-revalidate` 不够；`s-maxage` 过期后不得返回 stale。
8. **Date/Expires/Age 回退（M-02）**：无 `Date` 用接收时间；非法 `Expires` 视为 stale；非法/多值 `Age` 按 RFC 处理；用单调时钟计算 `request_time`/`response_time`/`now`。
9. **GET 带 Body（M-07）**：HTTP 未定义 GET Body 的通用语义，键也不含 Body；建议 `req.Body != nil && req.ContentLength != 0` 的 GET/HEAD 一律旁路。
10. **`Location`/`Content-Location` 内部地址（M-05）**：这是代理/源站安全边界问题，不是缓存独有的泄漏起因：未修改的 cloudflared 也可能透传源站的内部 `Location`。缓存改变的是留存时间与复用范围。建议对指向非公网 Host 的响应旁路（项目策略），或在文档中明确接受。

### 4.5 Transport 专项结论

- **保留 Transport 默认行为**（D42 方案 B）是正确的：修改 `DisableCompression` 需要扩展补丁白名单到 `ingress/origin_service.go`，且只消除自动补头，不解决显式 AE 协商。当前不修改是合理的。
- **缓存不能假设入口头等于源站线上头**：D42a 已证明。实现时必须在调用 origin 前快照 key 输入，不能调用后用 `req` 反推。
- **缓存不能假设响应头等于存储表示**：自动解压会删除 CE/CL；显式 AE 时保留。D42b 的 representation 元数据是必要的。
- **缓存不能改变连接/超时/TLS/HTTP2 行为**：当前骨架不碰 Transport；未来 refresh/再验证必须仍调用同一个未包裹的 `httpService`，由它完成 origin URL 改写、hostHeader、SNI。
- **缓存不能改变 `req` 的关闭/取消语义**：BYPASS 不得消费 Body；MISS tee 必须在 EOF 后提交，客户端断开则放弃；HIT 的文件 Body 必须响应 `Close`。

---

## 五、参考项目与通用库比较

> 参考仓库是本地浅克隆的最新版，不是项目依赖，也不参与构建。Caddy/Souin 的 `go.mod` 分别要求 Go 1.26/1.27，本地 Go 1.24.4 不能直接构建它们；只用于源码对照。

### 5.1 具体源码依据

| 项目 | 文件/结构 | 事实 | 对本项目的借鉴 | 不应照搬 |
| --- | --- | --- | --- | --- |
| Nginx | `src/http/ngx_http_file_cache.c` `ngx_http_file_cache_vary_header()` | 只对 `Accept-Charset`、`Accept-Encoding`、`Accept-Language` 做规范化，其他头按原值哈希 | 变体头按字段语义白名单规范化，不要对所有头统一小写/去空白 | nginx 的 location/变量模型、`proxy_ignore_headers` |
| Nginx | `src/http/ngx_http_file_cache.c` `ngx_http_file_cache_reopen()` | 先按主键找，再按二次键打开变体 | **必须有 baseKey→候选变体的索引**；这正是本项目缺失的 | 主键/二次键的文件命名细节 |
| Nginx | `src/http/ngx_http_cache.h` `NGX_HTTP_CACHE_VARY_LEN 128` | Vary 总长度有上限 | 项目 8 KiB 上限合理，但需在存储/查找两侧一致 | 128 字节硬上限（对本项目过小） |
| Varnish | `bin/varnishd/cache/cache_vary.c` `vry_cmp()` | 启用 gzip 支持时故意忽略 `Accept-Encoding` 的 Vary 差异，由 Varnish 统一 gunzip | Grace/Keep、请求合并、PURGE 语义 | **不能照搬**“忽略 AE / 统一 gunzip”；本项目存储 wire 表示，D42b 已明确 |
| Varnish | `bin/varnishd/builtin.vcl` `vcl_builtin_hash()` | 默认只哈希 URL + Host | 默认键简单、可审计 | 不照搬完整 VCL/hit-for-pass |
| Caddy | `modules/caddyhttp/encode/encode.go` | 编码模块补 `Vary: Accept-Encoding`，处理 304 的 Vary 记账 | 304 与 Vary 的记账、Go 模块化 | Caddy 核心无通用缓存，不能当缓存实现参考 |
| Souin | `pkg/rfc/vary.go` `GetVariedCacheKey()` | `TrimSpace` + 特殊字符转义，`VarySeparator` 连接；不做通用小写 | 变体值转义、base key + Vary 分隔 | 整个 Souin 依赖、存储抽象、框架适配 |
| Souin | `plugins/*/override/storage/abstractProvider.go` `varyVoter()` | 按 base key 前缀扫描候选键，再比较 Vary 值 | 候选变体扫描的实现思路 | 全量扫描在高基数下不可接受；需要索引/上限 |
| Go stdlib | `net/http` | `http.ParseTime` 解析 HTTP-date；`Header`/`textproto` 处理字段；`Transport` 自动压缩 | 优先用标准库，不重写 HTTP 协议 | 不依赖标准库的自动压缩假设 |
| Go stdlib | `os`/`io`/`sync`/`context` | 临时文件、rename、流、锁、取消 | 足够实现 D4 文件存储和 FlightGroup | 不引入 bbolt/Badger/Redis |
| `golang.org/x/sync/singleflight` | 通用请求合并 | 共享一个函数结果，不能表达“leader 边转发边落盘、等待者提交后读文件” | 了解其语义即可 | **不适合直接替代 FlightGroup** |
| `golang.org/x/time/rate` | 限速 | 上游未包含 | PROBE Deferred；v1 不需要 | 不为限速新增依赖 |
| `pquerna/cachecontrol` | Cache-Control 解析/新鲜度 | 可作为减少解析代码的候选 | 先做覆盖矩阵（s-maxage、qualified no-cache、重复/非法值、stale-*），再决定 | 不要未经评估直接引入 |
| `benbjohnson/clock` | 可注入时钟 | 标准库 `time` + 小接口即可 | 自己定义 2 方法 `Clock` 接口足够 | 不为一个接口新增依赖 |
| `bartventer/httpcache` | 客户端私有 RoundTripper 缓存 | 私有缓存语义 | 仅参考接口/测试 | **不适用于共享代理缓存** |

### 5.2 标准库/已有依赖是否足够

- **足够**：v1 不需要新增第三方依赖；`net/http`、`net/url`、`net/textproto`、`mime`、`http.ParseTime`、`crypto/sha256`、`hash/fnv`、`os.CreateTemp`/`Rename`、`io/fs`、`sync`、`context`、`container/heap`（仅未来 PROBE）、`zerolog`、`prometheus/client_golang`、`gopkg.in/yaml.v3`。
- 但“足够”不等于“所有功能都必须自研”：
  - Cache-Control/freshness 解析：标准库无解析器；自定义解析合理，但必须有 RFC 级表驱动测试；`pquerna/cachecontrol` 可先做覆盖矩阵，不急于引入。
  - 文件原子提交/临时文件：标准库足够，不需要库。
  - 并发等待/FlightGroup：`x/sync/singleflight` 不能表达 tee-to-disk 语义，自研合理；但应尽量小。
  - HTTP 日期/媒体类型/头字段：用 `http.ParseTime`、`mime.ParseMediaType`、`http.Header`/`textproto`，不要手写。
- 上游 `go.mod` 已包含 `yaml.v3 v3.0.1`、`zerolog v1.20.0`、`prometheus/client_golang v1.22.0`、`x/sync v0.14.0`；`x/sync` 仍不应直接 import，除非维护者批准并更新依赖白名单。
- **不要引入**：Souin、bbolt/Badger/Pebble/Redis、通用 HTTP cache 库、testify/mock 框架、限速库（PROBE Deferred）。
- **可以评估但不急**：`pquerna/cachecontrol`。当前自定义解析器是合理的，只要按 RFC 写表驱动测试；库不能替代“保守旁路”策略。

### 5.3 参考结论

1. **Nginx 的 Vary 白名单 + 主键/二次键查找**是最值得借鉴的；本项目当前缺的正是这两点。
2. **Varnish 的 Grace/Keep 和请求合并**值得借鉴；**AE/gunzip 模型不能照搬**。
3. **Souin 的候选扫描**说明变体查找是独立步骤；但全量扫描不适合本项目的高基数/性能目标。
4. **Caddy 的 304/Vary 记账**值得参考；Caddy 没有共享缓存核心，不能作为完整实现参照。
5. **标准库足够完成 v1 主体**；但“足够”不等于“所有功能都必须自研”：自定义 FlightGroup 有明确必要性；自定义 Cache-Control 解析有理由，但必须测试先行；`pquerna/cachecontrol` 可先做覆盖评估。

---

## 六、D42 / D43 / D44 决策审查

### 6.1 D42（Accepted，含 D42b 契约）

**仓库状态：**

- `decisions.md` 表 1：Accepted（2026-12-06）。
- `decisions.md` §D42：批准保留 Transport 默认行为；变体 Key 保留 q 值与 wildcard；五项契约已裁决。
- `docs/README.md` v0.25：D42 Accepted。
- **但** `decisions.md` §D42 内部仍写“存储表示问题（D42b 待决）”（L295）、“第二层（D42b，待做）”（L320）、“M0 优先建议仍是方案 B”（L322），与“已 Accepted”矛盾/过期。
- **根 `README.md` L116/L118 仍称 D42/D43 Proposed**，并要求“用真实 Transport 测试确认 D42”。
- `architecture.md` L206 仍写 AE 规范化“小写、去空格、按 token 排序”，并称 D42 未确认；这与 D42b “保留 q 值/wildcard、完整协商指令”直接冲突。
- `implementation-plan.md` L329 仍称 D42 待确认。
- `schedule.md` L116 仍写“若 D42 未决”。
- `phase0-recon.md` L120 仍写 D42 Proposed。
- `testing.md` 已有 D42b 契约矩阵，但 `phase0` 的旧结论仍可能误导。

**依据是否充分：**

- D42a 的 Transport 事实充分，且我已独立复现。
- D42b 的“保留 q 值/wildcard”方向有 RFC 9110 §12.5.3 依据；拒绝“集合归并”的理由成立。
- 但 D42b 的可实现性还缺少 q 值语法、wildcard 具体性、CE allowlist、Vary 去重、HIT 头重建等细节；这些不是推翻决策，而是实现契约必须补齐。

**是否需要补充实验：**

- **必须**：Edge→cloudflared 入站 AE 观测；HEAD/多行 AE/非法 q 的表驱动测试；HIT 回放给不同 AE 客户端的真实 Transport 测试；CL 与 Body 一致性测试。
- **建议**：对浏览器/Cloudflare Edge 常见 AE 字符串采样，量化“完整协商指令 Key”的碎片化程度；如果碎片化严重，再用数据讨论是否引入新的共享策略（不得回退到未证明的集合归并）。

**建议：**

- 不改 ADR 状态（保持 Accepted）。
- 修正所有过期表述；把 D42b 的五项契约 + 补充规则写入 `architecture.md` 的“请求/响应/存储/回放”章节，作为唯一实现依据。
- 在 `requirements.md` CACHE-003/CACHE-004 中增加 D42b 的验收编号或引用，避免 AI 只读需求时漏掉。

### 6.2 D43（Accepted）

**仓库状态：**

- `decisions.md` 表 1：Accepted（2026-12-06）。
- 机制：`Optional[T]` + `ConfigLayer` + 前置严格校验 + 独立合并；字段级覆盖，rules 整体替换；NULL/重复 JSON 键/非规范键名拒绝；空缓存配置文件视为 `{}`；CLI 仅显式 flag；反射同步测试。
- 代码：`cache/layer.go` 阶段 A 已实现，`layer_test.go` 覆盖字段同步、单字段覆盖、显式 false、rules 四态、YAML 矩阵、规则元素、端到端。
- **问题**：
  1. D43 机制**未接线**：`FromEnv` 仍先解析 YAML（`ParseYAMLConfig`）再逐字段 env 覆盖；CLI/主配置未实现。
  2. **两套 YAML 解析**：`ParseYAMLConfig` 与 `ParseYAMLLayer` 语义不同（空文件、null、别名、顶层未知键、严格模式）。
  3. **JSON 严格性缺失**：`TUNNEL_CACHE_RULES` 仍使用 `encoding/json` 默认行为；重复键 last-wins、大小写不敏感回退、`null` 被当作未设置。`enabled: null` 会回退到默认 `true`，这是安全策略可被静默改变的实例。
  4. **主配置字段类型冲突**：`architecture.md` L67 和 `patches/README.md` 的 0002 预留写 `Cache *cache.Config`；D43 要求各来源解析为 `ConfigLayer` 并保留 Set 状态。`*cache.Config` 无法区分“未设置”和“显式零值”，与 Accepted D43 冲突。应改为 `*cache.ConfigLayer`（或等价 Optional 结构）。
  5. **空缓存配置文件**：D43 说视为 `{}`；`ParseYAMLConfig` 对空文件返回 EOF 错误；`ParseYAMLLayer` 视为空层。活跃路径与 D43 不一致。
  6. **独立缓存文件的顶层未知键**：`ParseYAMLLayer` 只识别 `cache:` 子树，忽略其他顶层键；如果独立缓存文件写错 `cahce:`，会静默得到空层而不是启动失败。对独立缓存文件应严格，对主配置才应忽略非 cache 键。
  7. **锚点**：`validateCacheNode` 只拒绝 `AliasNode`，不检查未使用的 `Anchor`；D43 注释说“no anchors/aliases”，测试只覆盖“anchor + alias”。低风险，但语义不一致。
  8. **未实现字段的校验**：`Config.Validate` 校验 `Probe`/`Admin` 全部字段，即使 PROBE/Admin 未实现或 cache disabled；可能让 disabled cache 启动失败。见 M-15。

**需要维护者裁决：**

- 主配置 `cache:` 字段用 `*cache.ConfigLayer` 还是 `*cache.Config`？建议前者。
- 独立缓存文件是否要求只能有 `cache:` 顶层键（建议是）。
- JSON 严格性是否立即补到 `ParseRulesJSON`（建议是；这是 Accepted D43 的一部分，不应无限期留到 T1b）。
- 未实现功能（probe/admin/allow_cookie_public/assume_public_media/cloudflare_ttl/metrics）显式启用是否统一 fail-fast？建议：统一启动失败（见 `dsf-errata.md` MD-07 复核二）；默认 false/空。

### 6.3 D44（Accepted）

**仓库状态：**

- `decisions.md` 表 1：Accepted（2026-12-06）。
- 规则匹配只使用请求阶段属性：Host、路径前缀、精确路径、方法、请求头；响应头条件延期 v2；JSON/YAML 均支持 `request_headers`。
- 代码：`rules.go` JSON 已解析 `request_headers`；YAML `yamlMatch` 已有；运行时匹配未实现。

**问题：**

1. **匹配语义未定义**：头名大小写不敏感可推断；值比较“大小写不敏感精确比较”已在 `config-reference` 写出；但多值头（`Header.Get` 只取第一个）、重复头、缺失 vs 空值、逗号合并未定义。T2 必须先写契约。
2. **YAML/JSON 能力不对等**：`yamlRulePolicy` 有 `AllowCookiePublic`，`jsonRule` 没有；虽然 v1 不实现该字段，但解析层应一致（拒绝或都接受后忽略）。
3. **过期文档**：`implementation-plan.md` L821 仍说 YAML 支持 `response_headers`；`cloudflared-cache-ai-agent-spec-v0.1.0.md` L338 仍写“响应头条件”。这与 D44 冲突。
4. **规则顺序**：D33 第一条匹配；JSON/YAML 都应保持数组顺序。代码解析保持顺序，未发现问题。
5. **无 host 默认 `*`**：代码 `toRule` 在 `Hosts` 为空时填 `["*"]`；`config-reference` 没有为 JSON/YAML 规则写明这个默认。若用户忘记 host，规则会匹配所有 host，并且由于第一条匹配，可能遮蔽后续 host 规则。**建议**：v1 要求 JSON/YAML 规则显式提供 hosts，或至少文档醒目标注并提供测试。见 M-13。

**建议：**

- 在 T2 前补 `request_headers` 匹配契约（缺失/空/多值/重复/大小写）和表驱动测试。
- 删除 `response_headers` 的过期描述；D44 是 Accepted，v1 schema 不应有该字段。
- 统一 JSON/YAML 规则字段集；未实现字段要么拒绝，要么完全一致地接受并忽略（安全字段建议拒绝）。

---

## 七、测试与可靠性审查

### 7.1 当前测试实际覆盖

| 测试文件 | 覆盖 | 评价 |
| --- | --- | --- |
| `config_test.go` | 默认配置、enabled 需 rules、max_object_size、admin loopback/token、probe scheduler、重复规则名、规则需 path、host 校验、method、durability、assume_public_media、token 权限、loopback 判断 | 配置校验覆盖较好；missing `RequestHeaders`/`Paths`/`Extensions` 校验 |
| `env_test.go` | 默认关闭、YAML-only 门控、显式 false、invalid enable、JSON/file 来源、env 覆盖 YAML、simple mode、conflict、invalid bool/size、JSON 未知字段、YAML 规则、YAML 冲突、durability、admin、inline warning、多来源、YAML 过大 | 覆盖较好；缺 JSON 重复键/大小写/null、空 YAML、simple vars 门控、D43 合并 |
| `layer_test.go` | 字段同步、单字段覆盖、显式 false、rules 四态、层链、YAML 矩阵、规则元素、端到端 | D43 阶段 A 覆盖较好；缺 JSON 严格性、anchors-only、顶层未知键、`cache: null` |
| `rules_test.go` | JSON 基本解析、request_headers、未知字段、单规则/数量/内联/文件上限 | 缺 D43 严格性、allow_cookie_public parity、null、大小写 |
| `yaml_test.go` | 完整 YAML、未知字段、非法 size、过大 | 缺空文件、null、重复键、别名、数字 size、rules 空列表 |
| `size_test.go` | ByteSize/Duration/Rate 基本 | 需检查边界（负数、溢出、`q=.5` 无关） |
| `engine_test.go` | 关闭透传、启用骨架、无效配置、关闭无日志、固定日志字段、路径不泄漏 | 对当前骨架有意义；不能证明任何缓存语义 |

**覆盖率：未运行**；`verification.md` 也没有 `go test -cover` 记录。DoD 要求核心包 >70%、关键路径 >80%，当前无法验证。即便配置骨架覆盖率高，也不代表缓存需求完成；文档已说明这一点。

### 7.2 测试缺口（按场景）

| 场景 | 当前测试 | 风险 |
| --- | --- | --- |
| A. 缓存关闭 | `TestEngineDisabledPassthrough`（单元） | 缺真实 `proxyHTTPRequest`/Transport 逐字段对照 |
| B. BYPASS | 无 | 方法、Cookie/Authorization/Signature、Range、Upgrade、未匹配、no-store、Vary*、CL<0、SSE、206 全无 |
| C. MISS | 无 | 无 |
| D. HIT | 无 | 无 |
| E. 读失败 | 无 | 无 |
| F. 写失败 | 无 | 无 |
| G. 源站错误 | 无 | 无 |
| H. 取消/超时 | 无 | 无 |
| I. 并发 MISS | 无 | 无 |
| J. 缓存损坏/重启 | 无 | 无 |
| K. AE 组合 | 只有观测夹具，无断言 | 无 D42b 纯函数测试 |
| L. Vary | 无 | 无 |
| M. Cache-Control | 无 | 无 |
| N. 304 | 无 | 无 |
| O. Range/HEAD | 无 | 无 |
| P. 配置覆盖/无效 | 部分单元 | 缺真实启动集成 |
| Q. 规则匹配 | 无 | 无 |
| R. 身份隔离 | 无 | 无 |
| S. 透明性 | 只有指针身份 | 缺 Header/Body/Trailer/错误对照 |
| T. Edge 行为 | 无 | 无 |

### 7.3 测试质量判断

- 配置测试大多有独立预期，能检测解析错误；`TestEngineDisabledPassthrough` 对“关闭不修改请求指针”是有效的透明性锁。
- 但 `TestEngineEnabledPassthroughSkeleton` 只断言 origin 被调用一次，不能检测引擎是否修改请求/响应；`TestEngineLogFixedFields` 只检查字段白名单，不检查必须字段是否存在。
- **没有独立 oracle**：所有缓存语义测试都不存在；D42a 是观测日志，不是失败即报错的测试。
- **过度 Mock 的风险**：`fakeOrigin` 只返回固定 200，不覆盖 Header/Body/Trailer/ContentLength/错误；未来若用它测 HIT/MISS，会掩盖真实问题。
- **测试数据代表性**：没有 GoToSocial 真实头、没有 gzip 真实 Body、没有 304、没有 Range、没有 HTTP/2 请求形态。
- **测试无法检测错误实现**：例如，一个把 Vary 缺失和空值合并的实现，当前没有测试会失败；一个把源站 304 直接转给客户端的实现，当前没有测试会失败；一个把 POST 后旧对象保留的实现，当前没有测试会失败。
- **结论**：当前测试是“配置骨架回归”，不是“缓存功能验收”。这与文档声明一致，但必须在进入 T2/T3 前建立可证伪的测试基线。

### 7.4 可靠性/故障隔离审查（设计层）

| 失败 | 设计行为 | 审计判断 |
| --- | --- | --- |
| 磁盘满 | 停止写入，继续转发，旧对象不损坏 | 设计合理；实现必须保证 tee 写失败不截断客户端响应 |
| 权限错误 | 初始化失败 → 禁用缓存，Tunnel 继续 | 设计合理；当前无存储初始化，无法验证 |
| 元数据损坏 | 隔离/删除对象，回源 | 设计合理；需测试 |
| Body 损坏/大小不符 | 删除元数据/对象，回源 | 设计合理；需测试 |
| 读失败（HIT 中途） | 设计未写 | **缺口**：Headers 已发送后无法回退；需定义“预打开+校验+失败返回错误”或“截断”策略 |
| 写失败（MISS 中途） | 设计未写细节 | **缺口**：必须继续把 origin Body 完整转发给客户端 |
| 慢盘 | 设计未写 | **缺口**：不得无限阻塞请求；需上限/放弃落盘 |
| 并发写同一 Key | generation/lease + 单 leader | 设计合理；需测试 |
| leader 取消/失败 | 等待者各自回源 | 设计合理；与 CONC-001 验收矛盾，需澄清 |
| 进程崩溃 | 临时文件/孤儿清理，不命中半成品 | 设计合理；需测试 |
| panic | 设计未写 | **缺口**：缓存 panic 会传播到代理 goroutine，可能导致连接/进程异常；需明确 recover 策略或“不 recover 但保证不 panic”的代码规范 |
| Admin 故障 | 默认关闭 | 设计合理；未实现 |
| 配置错误 | 启动失败 | 设计合理；但 disabled cache 的未实现字段校验可能误伤 |

### 7.5 并发设计审查

- **同 Key 并发 MISS**：D17 的 leader tee + 等待者读已提交对象是合理的，但复杂度高。必须证明：
  - leader 在 EOF 前失败 → 等待者不读半成品；
  - leader 在 commit 前被取消 → 等待者不永久等待；
  - waiter 上限 32，超限行为必须与 CONC-003 一致（直接回源，而不是 503）；
  - 一个 waiter 取消不影响 leader/其他 waiter；
  - 错误结果不共享（不可缓存响应 → 各自回源）；
  - 不存在非法共享身份相关结果（身份请求根本不进入 flight）。
- **不同 Key 并发**：应互不影响；索引分片/锁不能成为全局热点。
- **FlightGroup 生命周期**：必须有超时/清理；不能因为 leader 崩溃留下永久 flight。
- **singleflight vs 自研**：现有 review 说 `x/sync/singleflight` 不适合 tee 语义；我同意。自研是必要的，但应尽量小：一个 `flight` 结构 + `done chan` + 引用计数，避免通用化。
- **Context 生命周期**：刷新/再验证不能用客户端请求的 Context（客户端断开会取消刷新）；必须用引擎级 Context + 单次任务超时。设计未明确。**建议加入契约**。

---

## 八、问题清单

> 级别定义：Critical = 严重数据错误/安全/核心代理不可用；High = 核心协议、数据完整性、故障隔离或重要架构约束实质风险；Medium = 明确缺陷/维护成本但有绕过；Low = 文档/可维护性；Info = 记录性。

### 8.1 Critical

**无已证实的 Critical 问题。** 当前运行时仍是透传骨架；没有缓存数据写入/HIT，因此不存在已发生的跨用户泄漏或数据损坏。若在未来实现中保留本报告的 High 项，则其中若干（身份隔离、304、再验证请求重建）可能升级为 Critical。

### 8.2 High

#### H-01 文档状态与 Accepted 决策大面积冲突，AI 会实现被否决的方案

- 证据：
  - 根 `README.md` L116：“D42 ... 和 D43 ... 仍为 Proposed”；L118：“D43 确认后再接多源 merge；用真实 Transport 测试确认 D42”。
  - `docs/architecture.md` L206：AE 规范化“小写、去空格、按 token 排序”，并称 D42 未确认；这与 D42b “保留 q 值/wildcard”冲突。
  - `docs/implementation-plan.md` L329：“当前待确认项为 D34-D36、D42、D43”。
  - `docs/schedule.md` L116：“若 D42 未决”。
  - `docs/phase0-recon.md` L120：“D42 Proposed”。
  - `docs/testing.md` §3.12 标题“D43（Proposed）”，正文“D43 尚未确定”。
  - `docs/decisions.md` L295“D42b 待决”、L320“第二层（D42b，待做）”、L361“维护者确认前”（D43）。
- 影响：AI 只要读根 README 或 architecture，就可能实现“按 token 排序/集合归并”的 AE Key，或认为 D43 未决而拒绝合并；这与维护者裁决相反。
- 建议：一次文档真值修订；以 `decisions.md` 为唯一状态源；在 `architecture.md` 写入 D42b 最终契约；把所有“Proposed/待确认”改为“Accepted + 实现状态”。
- 测试：无代码测试；可在文档 DoD 中加入“状态词扫描”（Accepted/Proposed/已实现/未实现/待补）与链接检查。
- 复杂度/副作用：纯文档，低风险；但必须一次改全，否则新旧状态混合更危险。

#### H-02 `Vary` 变体查找模型缺失

- 证据：`architecture.md` §5.1 “最终对象键：`baseKey || variantHash`”；没有定义 baseKey→候选变体/Vary 名称的索引、候选上限、Vary 变化处理。`docs/architecture-review/01` S2 已指出。
- 影响：请求到达时，缓存不知道响应曾经使用哪些 Vary 头，无法计算 `variantHash`；只能对所有可能的头组合猜测，或错误命中。没有该模型，Vary 支持不可实现。
- 建议（二选一）：
  1. 实现 baseKey→变体元数据记录（Vary 名称列表 + 变体列表 + 上限），查找时先取候选，再逐头比较；304 改变 Vary 时重建索引。
  2. v1 收窄：只支持隐式 AE 变体；响应 `Vary` 含非 `Accept-Encoding` 时旁路。见 3.5。
- 测试：`TestVaryCandidateIndex`、`TestVaryNamesChangeOn304`、`TestVaryCandidateLimit`、重启恢复。
- 复杂度：方案 1 增加索引/元数据/重建；方案 2 降低功能但显著简化。需要维护者裁决。

#### H-03 `Vary` 缺失/空值与逐头规范化未定义

- 证据：`architecture.md` §5.1 “缺失用空标记”；RFC 9111 §4.1 要求 absent 只能匹配 absent。现有 review AR-01。
- 影响：缺失与显式空值共用标记会错误命中；对所有 Vary 头统一小写/去空白可能错误合并语义不同的值（如 `Accept-Language` 的 q 值、`Cookie` 的 `;`）。
- 建议：定义 `varyFieldValue(name, header) (present bool, canonical string)`：
  - 缺失与空值使用不同标记；
  - 多行按 RFC 9110 §5.2/§5.3 合并；
  - 仅白名单头（至少 `Accept-Encoding`，可选 `Accept-Charset`/`Accept-Language`）做规范定义内的规范化；
  - 其他头保留原值（去首尾 OWS）。
- 测试：缺失 vs 空、多行、大小写敏感/不敏感、含逗号/分号、AE q 值。
- **若采用 AE-only（见 3.5）**：H-03 缩小为“AE 缺失/空值/非法语法旁路 + 其他 Vary 整体旁路”；完整的 `varyFieldValue` 逐头规范化只在完整 Vary 方案中需要。
- 复杂度：纯函数，中等；必须与 Key 的 AE 规范化共用同一函数。

#### H-04 未实现 RFC 9111 §4.4 不安全方法失效（MUST）

- 证据：`requirements.md` CACHE-001 只写“POST 等永不读写缓存”；`architecture.md` §17 无失效路径；现有 review S3/AR-03。
- 影响：POST/PUT/DELETE 成功修改资源后，后续 GET 仍可能命中旧对象；对 `/fileserver`（若开启）尤其危险。
- 建议：所有方法都经过 Engine；非 GET/HEAD 直接 origin，但在 2xx/3xx（RFC 9111 §4.4 的“非错误响应”）后使目标 URI 失效（删除或标记 invalid/mandatory validation）；同源 `Location`/`Content-Location` 是 MAY，跨源 MUST NOT 触发失效；定义目标 URI 规范化（scheme/host/port/path/query）并处理在途 MISS/refresh 竞态。
- 测试：POST 200 后 GET 不命中；POST 500 不失效；跨源 Location 不失效；在途刷新不复活；目标 URI 规范化用例。
- 复杂度：中等；需要索引删除 API 和 generation 协调。

#### H-05 未处理请求 `Cache-Control: no-store`：存储语义 MUST NOT，读旁路是项目策略（请求指令整体 advisory）

- 证据：`requirements.md` CACHE-004 只列响应指令；`architecture.md` §6.1 请求准入无 no-store；现有 review S8/AR-06。
- 影响：客户端明确要求不存储的请求，其响应可能被写入共享缓存。
- 建议：
  - **指令语义（RFC）+ 项目实现**：请求含 `no-store` 时，不存储该请求或该响应、不参与共享填充；RFC 9111 §5.2.1 将请求指令整体定为 advisory，本项目主动选择实现该指令并遵守其 MUST NOT store 语义；
  - **项目策略**：v1 可额外采用读写全部旁路（更严格、易测试），但必须在 requirements/ADR 标注为项目策略；
  - 解析器与响应 Cache-Control 共用。
- 测试：`TestRequestNoStoreDoesNotStore`（MUST）；`TestRequestNoStoreReadBypassPolicy`（若采用项目策略）。
- 复杂度：低。

#### H-06 再验证/刷新请求重建契约缺失

- 证据：`ingress/origin_proxy.go` 原地改写 `req.URL.Host/Scheme`、可能改写 `req.Host`/`X-Forwarded-Host`、设置 `DialTLSContext`；`proxy/proxy.go` 在调用前设置 `Connection: keep-alive`、空 UA、`Cf-Warp-Tag-*`，并可能设置 `TransferEncoding`/`ContentLength`（disableChunkedEncoding）。`architecture.md` §10 只写“构造新请求保留原始 Host/URL/Context”，未列这些头。
- 影响：再验证/刷新如果复用被改写的 `req`，或漏掉空 UA/Connection/tag 头，origin 看到的请求与首次 MISS 不同；可能返回不同内容、触发不同压缩、甚至把结果写进同一 Key，造成缓存污染。
- 建议：定义 `buildOriginRequest(snapshot, ctx)`：
  - 在调用 origin **之前**快照 key 输入（host/scheme/path/query/headers/method）；
  - 每次 origin 调用都从快照构造新请求；
  - 保留原始公网 Host、URL、Header（含空 UA、Connection、Cf-Warp-Tag-*、disableChunkedEncoding 的 TransferEncoding/CL）；
  - 不保留被 origin 改写后的 URL/Host；
  - 让 `httpService.RoundTrip` 重新执行 hostHeader/SNI 改写；
  - 用引擎级 Context（不是客户端 Context）做后台刷新，单任务超时。
- 测试：`TestRevalidationRequestFidelity`：捕获第二次 origin 请求的 URL/Host/Header，与首次对照；覆盖 hostHeader、matchSNI、disableChunkedEncoding、tag 头。
- 复杂度：中等；但这是正确性前提。

#### H-07 304 回放与合并语义不清，GTS `/assets` 主路径可能返回错误响应

- 证据：`requirements.md` GTS-001 验收“默认返回 304 验证路径”；`architecture.md` §10 “304：保留旧 Body，按 RFC 合并允许更新的头”；`implementation-plan.md` T7 “304 保留 Body 并合并”；`gotosocial.md` GTS-A2 “带正确 If-None-Match → 304”。没有写“无客户端条件请求时返回 200 + Body”。
- 影响：
  - 若把源站 304 直接转给无客户端条件的 GET，客户端可能没有该对象，却收到 304；
  - 若 304 合并了 `Content-Length`，存储 Body 长度与 Header 不一致；
  - 若 304 合并了 `Content-Encoding`，Body 表示与 Header 不一致；
  - 若 304 的 `Set-Cookie` 处理未定义，可能写入共享对象或错误丢弃；
  - 若 304 改了 `Vary`，变体索引不更新；
  - 若未按 §4.3.4 选择 validator，可能用错误的 304 更新对象。
- 建议：
  - 明确：304 只用于更新存储；对无客户端条件的请求返回 **200 + 存储 Body**；对客户端条件匹配的请求可返回 304；
  - 先按 RFC 9111 §4.3.4 用强/弱 validator 选择要更新的存储响应；无匹配则 MUST NOT 更新；
  - 按 RFC 9111 §3.2 执行“添加/替换 + 例外”，不使用简单黑名单：例外包括 §3.1 不存储字段、存储响应依赖字段、接收方自动处理字段、`Content-Length`；`Content-Encoding` 属于 wire 表示依赖字段，不得随意更新；
  - `Set-Cookie` 不是 §3.2 通用例外：项目可选择不持久化，但“本次客户端是否收到”必须单独定义（E-05）；
  - 304 中的 `Vary` 若改变，必须重建变体索引；
  - 304 后存储 Body 缺失/损坏 → 视为 MISS，回源完整 GET，不得返回 304；
  - v1 先限定 ETag / Last-Modified 两条验证路径，并为 304 写独立纯函数。
- 测试：`Test304UnconditionalReturns200`、`Test304ConditionalReturns304`、`Test304StrongValidatorMatch`、`Test304NoMatchingValidatorDoesNotUpdate`、`Test304DoesNotMergeContentLength`、`Test304DoesNotChangeWireContentEncoding`、`Test304SetCookieClientPolicy`、`Test304VaryChangeReindex`。
- 复杂度：中等；但这是 GTS 主场景，必须先行。

#### H-08 D43 严格校验未落到活跃 JSON/YAML 路径，安全策略可被静默改变

- 证据：
  - `cache/rules.go` `jsonRule.Enabled *bool`：`enabled: null` → nil → `boolValue(nil, true)` → true；`{"enabled":false,"enabled":true}` → last-wins true；`{"Enabled":false}` → 大小写回退，被接受。
  - `cache/rules.go` `ParseRulesJSON` 顶层 `null` → nil rules，无错误。
  - `cache/yaml.go` `ParseYAMLConfig` 使用 `yaml.Decoder`，`enabled: null`/`rules: null` 被当作未设置；空文件返回 EOF 错误；锚点允许。
  - D43 明确要求：JSON 重复键拒绝、严格小写键名、null 拒绝、空缓存配置文件视为 `{}`。
- 影响：同一份规则在 YAML 与 JSON 下语义不同；`enabled: null` 可能把本应关闭的路径打开；重复键/大小写错误不会被发现。虽然当前引擎透传，一旦数据路径实现，这就是安全策略漏洞。
- 建议：
  - 立即为 `TUNNEL_CACHE_RULES`/`TUNNEL_CACHE_RULES_FILE` 增加前置 JSON token 扫描：重复键、非小写键、null 全位置拒绝；
  - `ParseYAMLConfig` 统一走 `ParseYAMLLayer`，删除旧结构；
  - 空缓存配置文件返回空层；
  - 独立缓存文件严格拒绝顶层未知键；主配置 `cache:` 子树用 layer 解析；
  - 为 `enabled`/`rules`/`probe` 等关键字段加显式 null 测试。
- 测试：`TestJSONRulesDuplicateKey`、`TestJSONRulesCaseKey`、`TestJSONRulesNull`、`TestYAMLEmptyConfig`、`TestYAMLTopLevelUnknown`。
- 复杂度：中等；但属于 Accepted D43 的补课，不是新功能。

#### H-09 未实现功能被配置静默接受，运维会误以为已生效

- 证据：
  - `Config.Validate` 校验 `Probe`/`Admin` 全部字段；`probe.enabled`/`admin.enabled` 可配置，但运行时完全没有调度器/管理服务。
  - `Rule.AllowCookiePublic` 被 YAML 解析，v1 明确不实现；`AssumePublicMedia` 只参与校验，运行时不使用。
  - `CloudflareTTL` 被解析/校验，但没有注入逻辑。
  - `Metrics` 默认 true，但没有指标。
  - `docs/schedule.md` L36 明确要求“M0 不支持的显式功能配置不得静默忽略”。
- 影响：用户可能配置 `probe.enabled=true`、`admin.enabled=true`、`allow_cookie_public=true`、`assume_public_media=true`，以为安全/功能已开启；实际没有。安全相关配置尤其危险。
- 建议（按 `dsf-errata.md` MD-07 复核二）：v1 统一 **fail-fast**——显式启用尚未实现的功能即启动失败（CFG-005），不能让用户误以为配置生效；默认值可为 false/空：
  - `probe.enabled=true` → 启动失败；
  - `admin.enabled=true` → 启动失败；如果保留，不能校验未使用字段；
  - `allow_cookie_public=true` → 启动失败（安全）；
  - `assume_public_media=true` → 启动失败（未实现）；
  - `cloudflare_ttl` 非空 → 暂时启动失败，实现头注入后开放；
  - `metrics.enabled=true` → 启动失败，`metrics` 默认 false，实现指标后再开放。
- 例外：维护者若选择 warning 而非失败，须写成明确决策并打印高亮警告；安全相关项不建议 warning。
- 测试：`TestUnimplementedFeaturesRejected`。
- 复杂度：低。

#### H-10 主配置 `cache:` 字段类型与 D43 冲突

- 证据：`architecture.md` L67 “`config/configuration.go` 增加 `Cache *cache.Config` 字段”；`patches/README.md` 0002 预留“增加 `Cache *cache.Config` 字段”；D43 要求各来源解析为 `ConfigLayer`，保留 Set 状态。`*Config` 无法区分未设置和显式零值。
- 影响：主配置来源无法正确参与 D43 字段级合并；`enabled: false`、`max_size: 0`、空 `rules` 等会丢失“显式设置”信息，合并结果可能与来源顺序不一致。
- 建议：主配置字段改为 `*cache.ConfigLayer`（或 `cache.ConfigLayer` + 指针/存在标志）；`config -> cache` 依赖不变；在 T1b 前修正 patch 0002 设计。
- 测试：`TestMainConfigLayerPresence`、`TestMainConfigExplicitZero`、`TestMainConfigRulesReplace`。
- 复杂度：低-中；但必须在接线前定。

#### H-11 HIT 响应重建契约不完整（cloudflared 接入契约）

- 证据：`proxy/proxy.go` 只复制 `resp.Header` 给 `WriteRespHeaders`；`http2RespWriter.WriteRespHeaders` 只在 Header 有 `content-length` 时写 H2 CL；`shouldFlush` 无 CL → 流式。`architecture.md` §10 未写 HIT 必须设置 Header CL、204 不设 CL、Status/Proto/Request。
- 影响：HIT 若只设 `resp.ContentLength`，客户端可能收到无长度/流式响应；204 HIT 若设 CL 违反 RFC 9110 §8.6；`resp.Status` 空会影响 `logOriginHTTPResponse`；`resp.Request` 空可能影响 tracing。
- 说明：这不是“所有 HTTP 响应都必须有 CL”的通用要求；HTTP/2 允许在知道长度时省略 CL。本条是 cloudflared `WriteRespHeaders`/`shouldFlush` 的接入契约。
- 建议：定义 HIT 合成响应契约：
  - 非 204：`Header["Content-Length"] = stored size` 且 `ContentLength = size`；
  - 204：不设 CL/TE，`Body = http.NoBody`，`ContentLength = 0`；
  - 设置 `StatusCode`、`Status`、`Proto`/`ProtoMajor`/`ProtoMinor`、`Request = req`；
  - 深拷贝 Header，剥离 hop-by-hop；
  - 不设置 `TLS`/`Uncompressed` 等无关字段；
  - `Body` 是文件 Reader，Close 释放租约。
- 测试：`TestHITContentLengthHeader`、`TestNoContentResponse`、`TestHITHopByHopStripped`、`TestHITBodyCloseReleasesLease`。
- 复杂度：低；但必须在 T6 前写死。

#### H-12 验证证据未绑定 commit、当前不可复现

- 证据：`verification.md` 多轮记录写“验证执行时尚无 .git 元数据”或“未提交工作区”；最新记录未绑定 HEAD `4f6a1c9`；`.build` 为空；工作树有未提交修改；`docs/README.md` L120 仍写初始提交 `955f077`。
- 影响：无法证明当前 HEAD 能组装、构建、通过测试/race/vet/补丁边界；DoD 要求“验证后再声称完成”，当前不满足。
- 建议：在**仓库外的临时 worktree 或副本**中检出目标 commit，执行 `assemble.sh`、`go build ./...`、相关 `go test`、`-race`、`vet`、文件门禁、补丁边界；保存 commit、Go 版本、命令、退出码和关键输出；不污染被审计工作区；把结果绑定到明确 commit 写入 `verification.md`。
- 测试：无；流程项。
- 复杂度：低，但需要网络/时间。

#### H-13 Edge→cloudflared 入站 `Accept-Encoding` 未测量（产品可行性实验）

- 证据：D42a 只测 cloudflared Transport→origin；没有测 Edge 到达 cloudflared 时的 AE。D42b 规定缺失/空 AE 一律 BYPASS。
- 影响：若 Cloudflare Edge 在转发到 tunnel 时剥离/改写 AE 为空，绝大多数请求旁路，`/assets` 的缓存收益可能接近 0；若 Edge 发送非空 AE，才可能命中。这决定收益大小和是否值得承担变体复杂度，但不推翻 D42b 的协议方向。
- 建议：在 `ProxyHTTP` 入口临时观测（脱敏、只记录 AE 是否存在/长度/是否 gzip，不记录完整头）或使用 GoToSocial 日志/测试；在冻结 AE 策略前得出“Edge 入站 AE 分布”结论。不要用猜测替代实测。
- 测试：部署级探针；不属于单元测试。
- 复杂度：低-中；属于产品/部署决策（见 `dsf-errata.md` MD-14）。

#### H-14 CONC-001 验收与 D17 失败/不可缓存语义矛盾

- 证据：`requirements.md` CONC-001 “同 Key 同时 MISS 只允许一个回源；等待者可取消；leader 失败后等待者可重试”；验收“100 并发同 Key 源站只收到一次”。D17：“leader 失败/响应不可缓存时，等待者各自回源”。`architecture.md` §9：“等待者上限 32；超过后直接回源或返回 503”，而 CONC-003 说“队列满时请求仍可回源”。
- 影响：验收“只收到一次”不成立（失败/不可缓存时必然多次）；实现者可能为了通过验收而错误共享不可缓存/身份相关结果，或返回 503 改变行为。
- 建议：把验收拆成：
  - “成功且可缓存的 100 并发同 Key，origin 恰好一次”；
  - “leader 失败/不可缓存时，等待者各自回源，origin 次数 = 等待者数（有界）”；
  - “队列满时等待者直接回源，不返回 503（或明确可选 503 策略）”。
- 测试：`TestConcurrentMissSingleOrigin`（可缓存）、`TestLeaderUncacheableWaitersRetry`、`TestWaiterLimitBypass`。
- 复杂度：低（文档）；但会改变测试断言。

#### H-15 `allow_cookie_public` 被接受但未实现，存在跨用户泄漏隐患

- 证据：`Rule.AllowCookiePublic` 在 YAML `yamlRulePolicy` 中解析；`Config.Validate` 只在它和 `AssumePublicMedia` 同时 true 时报错，不拒绝单独 true；v1 明确“不实现该例外”（D12、config-reference）。JSON 则因字段缺失直接报 unknown field，YAML/JSON 行为不一致。
- 影响：用户写 `allow_cookie_public: true` 认为允许带 Cookie 的公开缓存，但运行时不生效；更糟的是，未来实现时若没有 Cookie 参与 Key 的设计，可能跨用户共享。当前透传无数据风险，但配置契约具有误导性。
- 建议：v1 `Validate` 直接拒绝 `allow_cookie_public: true`（CFG-005），并在 config-reference 写明“v1 不支持，设置即失败”；JSON/YAML 一致。
- 测试：`TestAllowCookiePublicRejected`。
- 复杂度：低。

#### H-16 核心 HTTP 语义没有任何可证伪测试（分阶段质量门禁）

- 证据：见 7.1/7.2；没有 HIT/MISS/Vary/304/revalidation/unsafe invalidation/no-store 测试；D42a 是观测夹具，不是断言测试。
- 影响：即使实现完成，也无法证明正确；测试会变成实现者假设的复述。对一个“AI 驱动、协议敏感”的项目，这是 High 质量风险。
- 建议：**先建立测试矩阵**（场景、输入、观察点、需求编号、已有/目标），再按功能逐项“先写失败测试”；不要求在写任何数据路径代码之前完成全部测试。
  - 阶段 C：AE 解析/规范化/CE、Vary、Cache-Control/freshness、再验证请求、304、unsafe invalidation；
  - 阶段 D：MISS/HIT、tee 失败、并发/取消、崩溃恢复、磁盘满、E2E；
  - 未实现功能的测试标 N/A/Deferred，不标通过。
- 复杂度：高（工作量），但必须按阶段推进，不能把“测试缺失”变成无限扩大的前置任务。

### 8.3 Medium

#### M-01 `s-maxage` 未隐含 `proxy-revalidate`

- 证据：`architecture.md` §7 只检查显式 `must-revalidate`/`proxy-revalidate`；RFC 9111 §5.2.2.10。
- 影响：带 `s-maxage` 的对象过期后可能被 Grace 路径返回 stale，违反共享缓存 MUST NOT。
- 建议：freshness 判定把 `s-maxage` 当作隐含 `proxy-revalidate`；测试 `s-maxage + Grace`。

#### M-02 Date/Expires/Age 回退与非法值未定义

- 证据：`architecture.md` §7 公式使用 `Date`，未写缺失/非法回退；RFC 9111 §4.2.1/§4.2.3/§5.1。
- 建议：无 Date 用接收时间；非法 Expires 视为 stale；非法/多值 Age 按 RFC；用 `http.ParseTime`；单调时钟；表驱动测试。

#### M-03 204 与 `Content-Length`（如 H-11 未覆盖）

- 证据：RFC 9110 §8.6/§15.3.5；`architecture.md` §6.2 允许 204。
- 建议：204 HIT 不设 CL/TE，Body `http.NoBody`；测试。

#### M-04 `Content-Length` 一致性与合成

- 证据：D42b 要求 CL 与实际字节一致；`resp.Header` 在普通响应含 CL，但 HTTP/2/代理可能省略；HIT 需要合成。
- 建议：存储时记录 size，回放时用 size 生成 CL；源站声明不符拒存；测试。

#### M-05 `Location`/`Content-Location` 内部地址（代理安全边界，非缓存独有）

- 证据：现有 review U5/AR-12；`security.md` 未覆盖响应头内部地址。
- 修正：未修改的 cloudflared 也可能透传源站的内部 `Location`；缓存不是泄漏起因，改变的是留存时间与复用范围。
- 建议：作为代理/源站安全边界单独判断；默认对指向非公网 Host 的响应旁路（项目策略），或在文档中明确接受；不要把“重写所有内部地址”当成缓存层默认职责。

#### M-06 `X-Forwarded-Proto` 信任边界未证明

- 证据：`architecture.md` §5 优先使用 XFP；`security.md` §2.2 只说“不信任其他转发头”；无 Edge 实测。
- 建议：实测 Edge 是否覆盖/剥离客户端 XFP；无法证明时固定 `https` 或改用连接信息；测试。

#### M-07 GET/HEAD 带 Body 未旁路

- 证据：现有 review S10/AR-15；键不含 Body。
- 建议：非空 Body 的 GET/HEAD 旁路；测试。

#### M-08 请求 `no-cache`/`max-age` 未处理（advisory）

- 证据：RFC 9111 §5.2.1；浏览器硬刷新可能发 `max-age=0`。
- 建议：至少 `no-cache` 强制验证；`max-age` 限制可接受年龄；标记为项目增强。

#### M-09 404/410 负缓存缺少配置字段

- 证据：CACHE-005 “仅显式负缓存”；`Config`/`Rule` 无 negative cache 字段；D9 的 404/410 确认属于 PROBE。
- 建议：v1 要么删除“显式负缓存”承诺，要么增加 `negative_ttl`/`negative_cache` 字段并定义确认规则；不要留一个不可配置的需求。

#### M-10 后台刷新/`use_stale`/`STATIC-003` 未细化

- 证据：`requirements.md` §2.1 目标含“Grace/Keep 与后台刷新”；`STATIC-003` 含“后台更新、use_stale”；`architecture.md` §11 只有一句“Grace 允许 stale”，没有刷新触发、并发、队列、Context、失败策略。
- 建议：定义 v1 是否包含 background refresh；若包含，写清触发条件（Grace 内、没有 must-revalidate/no-cache）、单对象一个 refresh、引擎 Context、超时、失败保留旧对象、指标；若不包含，修改 requirements/STATIC。

#### M-11 两套 YAML 解析/两套合并逻辑

- 证据：`cache/yaml.go` vs `cache/layer.go`；`cache/env.go` 逐字段覆盖。现有 review AR-16。
- 建议：D43 接线时统一到 `ConfigLayer`；删除旧 `yamlCache`/`yamlProbe` 或改为薄 adapter；用测试锁等价性。

#### M-12 数字尺寸的文档/测试覆盖不足（非确认缺陷）

- 证据：`config-reference.md` §4.3 说尺寸支持数字（如 `1.5GiB`，也可能理解为 `1024`）。我单独验证了 yaml.v3：`node.Decode(&string)` 会把 `!!int 1024` 强制转换为字符串 `"1024"`，因此 `max_size: 1024` 在当前 `FlexByteSize` 路径下不会失败。
- 结论：**这不是已确认缺陷**；当前实现很可能接受数字尺寸。但代码和文档都没有测试这一行为，且 `ParseByteSize` 对 `1.5GiB` 的小数截断也需固化。
- 建议：补 `TestParseByteSizeNumericScalar`/`TestFlexByteSizeYAML`，在文档中明确“数字标量按字符串解析”；若未来改用 `yaml.Node` 自行检查类型，需保持一致。

#### M-13 JSON/YAML 规则缺省 `hosts: ["*"]` 未文档化，存在遮蔽风险

- 证据：`cache/rules.go` L123-125、`cache/yaml.go` L304-306；`config-reference.md` §4.1 未写默认。
- 建议：文档醒目标注；或 v1 要求显式 hosts；测试“无 host 规则匹配所有 host”和“第一条匹配遮蔽后续”。

#### M-14 `request_headers` 匹配语义未定义

- 证据：`config-reference.md` §4.1 “值做大小写不敏感的精确比较”；未定义多值/重复/缺失/空值。
- 建议：定义 `Header.Values` 合并、`Get` 语义、缺失 vs 空；测试表。

#### M-15 disabled cache 仍校验未实现字段，可能启动失败

- 证据：`Config.Validate` 校验 probe/admin token，即使 `Enabled=false`；`cache.New` 只在门控触发时调用。
- 建议：只校验“已启用/已实现”的字段；未实现字段显式启用即 fail-fast（见 `dsf-errata.md` MD-07）；测试 `enabled=false + 坏 admin token`。

#### M-16 `Requested` 门控不对称

- 证据：`cache/env.go` `Requested` 只看 `TUNNEL_CACHE_ENABLED`/rules/file，不看 simple vars；`FromEnv` 在 rules 来源存在但未 enable 时仍解析/校验；`ENABLED=false` 时完全跳过，非法 rules 不报错。
- 建议：明确“disabled 优先”的语义并文档化；simple vars 是否应触发加载需决定；加测试。

#### M-17 淘汰/max_size/访问时间/锁竞争未定义

- 证据：`architecture.md` §8.3 只说“先失效/超 Keep，再 LRU”；未写 max_size 超限时写入前/后淘汰、访问时间是否持久化、淘汰是否阻塞请求、锁粒度。
- 建议：先定义**容量账本与安全上限**（max_size/max_object_size、写入前/后记账、超限拒绝写入或先淘汰、低磁盘水位、租约）；**不要**在 v1 先设计 64 分片索引、后台淘汰器或复杂访问时间持久化。简单 LRU/近似 LRU 足够时，不引入更复杂结构；复杂方案由性能数据和实际对象规模驱动。

#### M-18 tee/磁盘失败/HIT 读失败/panic 策略缺失

- 证据：`architecture.md` §9/§17 未写详细错误路径；现有 review U4/AR-11。
- 建议：写失败继续转发；HIT 先打开+校验再发 Header；中途读失败返回错误/关闭；明确 panic recover 策略；故障注入。

#### M-19 CE allowlist/q 规范化/wildcard 具体性/Vary 去重

- 证据：D42b 说“必须维护 allowlist”，但没有清单；q 规范形式未定义；wildcard 只写 identity 特例；隐式 AE 与 `Vary: Accept-Encoding` 未说去重。
- 建议：补规则和表驱动测试；至少 `identity`、`gzip`，明确 `br`/`zstd` 是否允许。
- **未知 Cache-Control 指令**：按 RFC 9111 §5.2.3 忽略，不能与“非法/重复冲突旁路”（项目策略）混同；CFG 解析器应区分“未知但语法合法”和“语法非法/冲突”。

#### M-20 `CloudflareTTL` 头格式未定义

- 证据：`config-reference.md` 只写“非空时注入 `Cloudflare-CDN-Cache-Control`”；没有 `max-age=` 格式/示例。
- 建议：定义格式（例如 `max-age=<seconds>`）、是否允许 `s-maxage`、非法值处理；测试。

#### M-21 JSON/YAML 规则字段不对等与过期 `response_headers`

- 证据：`jsonRule` 无 `AllowCookiePublic`；`implementation-plan.md` L821 说 YAML 支持 `response_headers`；`cloudflared-cache-ai-agent-spec` L338 说响应头条件。
- 建议：统一字段集；删除 D44 不允许的字段；测试 parity。

#### M-22 指标默认 true 但未实现；OBS 字段不全

- 证据：`DefaultConfig.Metrics=true`；`cache/log.go` 只有 event/result/reason/host/hash；OBS-003 要求 status/duration/bytes/generation/probe_attempt。
- 建议：M0 默认关闭 metrics；实现时补字段；日志扫描测试。

#### M-23 文档细节过期/错误

- 证据：
  - `references/README.md` Nginx 提交日期写 2026-11-27，实际 `2026-10-20`（commit 一致）。
  - `docs/README.md` L120 仍写初始提交 `955f077`。
  - `docs/ai-development.md` L81 日志字段含 `method`，与 OBS-003/`TestEngineLogFixedFields` 冲突。
  - `cloudflared-cache-ai-agent-spec` L338 响应头条件。
- 建议：逐项修正；文档 DoD 加状态/链接检查。

#### M-24 `Config.Warnings` 只用于内联大小

- 证据：`cache/env.go` 只在 ParseRulesJSON inline 时 append warnings；未实现功能、未使用字段没有 warning。
- 建议：为未实现/被忽略的配置产生 warning；或拒绝。

#### M-25 `ParseYAMLLayer` 忽略顶层未知键/允许未使用锚点；空文件语义与独立文件严格性冲突

- 证据：`layer.go` L243-256 只找 `cache`，忽略其他顶层键；`validateCacheNode` 不检查 `Anchor`；`ParseYAMLConfig` 空文件 EOF 错误。
- 建议（复核三）：
  - 独立缓存 YAML 文件采用严格顶层结构，只允许 `cache` 顶层键；空文件按空配置层处理，与独立文件严格性保持一致。
  - Anchor、Alias 和 YAML merge key 必须分别定义接受策略，不得将三者混为一谈。
  - 未被 Alias 引用的 Anchor 不应仅因为未使用而报错。
  - 对 Alias 和 merge key，必须明确是否支持；若不支持，应在解析阶段明确拒绝，不能静默忽略或产生不完整配置。
  - 最终策略以当前 YAML 解析库实际节点模型与解析行为为准；测试分别覆盖：定义但未使用的 Anchor、正常 Alias、merge key（`<<`）、重复 Anchor、未定义 Alias、非法/循环引用。

#### M-26 `Config.Validate` 未校验 `RequestHeaders`/`Paths` 前缀/`Extensions` 点号

- 证据：`config.go` 校验规则仅 path 存在、host、method、ttl/grace/keep、assume/cookie、cloudflare_ttl；未校验 header 名/值、path 是否以 `/` 开头、extension 是否以 `.` 开头（手工构造 Config 可绕过 normalize）。
- 建议：补校验；或明确只接受 normalize 后结果。

#### M-27 `validRuleHost` 尾点/端口与 key/matcher 不一致

- 证据：`host.go` 校验时 trim 尾点；`normalizeHosts` 不 trim；key 构造用 `req.Host` 去端口。匹配语义未实现。
- 建议：统一 host 规范化函数（小写、去尾点、端口分离）；测试 `example.com.` vs `example.com`。

#### M-28 规则 TTL 与 `no-cache`/`ignore_origin_no_cache` 交互未定义

- 证据：D11/D24；`architecture.md` §7 说规则 TTL 只在无显式新鲜度时回退；`ignore_origin_no_cache` 覆盖 no-cache，但与 `must-revalidate`/`private`/`no-store` 的交互未写。
- 建议：明确 `ignore_origin_no_cache` 只忽略 `no-cache`，不忽略 `private`/`no-store`/`must-revalidate`；测试组合。

#### M-29 HEAD 元数据更新/客户端条件请求未定义

- 证据：RFC 9111 §4.3.5 HEAD SHOULD 更新/失效 GET；§4.3.2 客户端条件；`architecture.md` §10 未写。
- 建议：v1 可选择不实现 HEAD 更新，但必须在文档写明；客户端条件请求至少不能返回矛盾响应。

#### M-30 性能未测量

- 证据：无 benchmark/pprof/内存数据；D26 128MB 目标未验证。
- 建议：按 `testing.md` §6 采集；不要在没有数据时增加 worker/分片/缓存。

### 8.4 Low

- L-01 D42a 表 12 例 vs 9 行、HEAD 未列；建议补全或注明合并行。
- L-02 `cache_key_hash` 是 method|host|path 的 8 字节 SHA-256，不是实际对象键；建议改名 `diagnostic_hash` 或使用完整键哈希（现有 review AR-22）。
- L-03 `patch 0005` 中 `cache.Requested(os.Getenv)` 与 `cache.Load()` 两次读环境，存在 TOCTOU/测试不可注入；建议 `LoadFrom(getenv)`。
- L-04 Windows 上 token 文件权限检查/删除打开文件语义不同；admin 默认关闭，低风险。
- L-05 `verify.sh` 未包含 `gofmt -l`、`staticcheck`、`govulncheck`、`go test ./...`；可按阶段补。
- L-06 `check-patch-boundary.sh` ALLOW 含未使用文件（`config/configuration.go`、`cmd/cloudflared/tunnel/cmd.go`）；无害，但可收紧。
- L-07 日志默认记录完整 host；`RedactHost` 可选；公共 host 通常不敏感，但建议在生产默认脱敏或文档强调。
- L-08 `Age`/`Cache-Status` 输出可选；不要同时输出冲突头。
- L-09 `DurabilityNone` 的崩溃语义需写清（可能丢对象，不得命中半成品）。
- L-10 `metrics` 标签需低基数；当前无实现。
- L-11 HIT 合成响应 `Status`/`Proto` 未定义（与 H-11 重叠）。
- L-12 `Probe` 字段在 disabled 时校验（与 M-15 重叠）。
- L-13 `ConfigError` 仅包装；未来存储错误分类需扩展。
- L-14 `references/` 不入库；CI 无参考源码，审查记录无法在 CI 复现；这是设计选择，记录即可。
- L-15 `docs/README.md` 文档编号仍写 D1-D43（未含 D44）；建议更新。

### 8.5 Informational

- I-01 项目定位（静态文件/指定目录缓存、默认旁路、GTS 预设）清晰，方向正确。
- I-02 上游 `2026.3.0` 是刻意选择（Go 1.24），不是过期疏忽；升级需 Go toolchain。
- I-03 4 个补丁边界小、可审查；未发现越界修改。
- I-04 现有独立审查记录（`docs/architecture-review/`）质量较高，但其 High 项尚未并入权威文档；建议合并，否则 AI 看不到。
- I-05 参考项目源码完整、版本与 README 基本一致；Nginx 日期小错。
- I-06 D42b 的“保留 q 值/wildcard”裁决有 RFC 依据；不应回退到集合归并。
- I-07 `s-maxage`/304/unsafe invalidation 是 RFC MUST，不能以“v1 不实现”长期忽略；若不实现，应明确“不声称 RFC 9111 完全合规”。

---

## 九、改进建议和优先级

### P0：继续开发前必须解决

> P0 不是同一种任务：P0-1/P0-6/P0-11 偏设计裁决/实验，P0-2/P0-3/P0-8/P0-10 偏配置与验证基线，P0-4/P0-5/P0-7 偏协议基础，P0-9/P0-12 偏数据路径。阶段归属见 [`dsf-errata.md`](dsf-errata.md) 第五节。

| 编号 | 建议 | 解决什么问题 | 是否改变架构 | 外部行为 | 依赖 | 复杂度 | 更简单替代 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| P0-1 | 文档真值修订：统一 D42/D43/D44 状态；把 D42b 五契约 + Vary/304/再验证/HIT 契约写入 architecture；删除所有“Proposed/待确认”过期表述 | H-01 | 否 | 否 | 无 | 低 | 无 |
| P0-2 | D43 活跃路径严格化：JSON 重复键/大小写/null 拒绝；YAML 统一 ConfigLayer；空文件 `{}`；独立文件顶层严格 | H-08、M-11、M-25 | 是（配置路径） | 配置错误会启动失败 | 无 | 中 | 删除旧 `ParseYAMLConfig`，只留 layer |
| P0-3 | 主配置 `cache:` 改为 `*cache.ConfigLayer`（或等价 presence 结构） | H-10 | 是（字段类型） | 否 | 无 | 低-中 | 不用 `*Config` |
| P0-4 | 再验证/刷新请求重建契约 + 测试 | H-06 | 是（新增请求构造） | 保持 origin 请求一致 | 无 | 中 | 快照 + 每次新请求 |
| P0-5 | 304 回放/合并契约：按 RFC 9111 §3.2 添加/替换+例外；按 §4.3.4 选 validator；无客户端条件返回 200+Body；明确 Set-Cookie 策略；Vary 重建 | H-07 | 是（响应路径） | 修正 304 语义 | 无 | 中 | 先只支持 ETag/Last-Modified 的 200/304 两条路径 |
| P0-6 | Vary 查找模型：候选索引或 v1 收窄为 AE-only + 其他 Vary 旁路 | H-02/H-03 | 是 | 影响命中率/功能 | 维护者裁决 | 中-高 | **推荐先收窄 v1** |
| P0-7 | 不安全方法失效 + 请求 no-store：目标 URI MUST；同源 Location/CL MAY；跨源 MUST NOT；请求 no-store 存储 MUST NOT，读旁路为项目策略 | H-04/H-05 | 是（请求路径） | 修正 RFC MUST + 项目策略 | 无 | 中 | 先实现目标 URI 失效和不存储 |
| P0-8 | 未实现功能统一 fail-fast：probe/admin/allow_cookie_public/assume_public_media/cloudflare_ttl/metrics 显式启用即启动失败（MD-07 复核二） | H-09/H-15 | 否 | 配置错误会启动失败 | 无（已裁决 fail-fast） | 低 | 默认 false/空；仅显式启用未实现功能才拒绝 |
| P0-9 | HIT 响应重建契约：CL/204/hop-by-hop/Status/Proto/Request | H-11 | 是（HIT 路径） | 修正响应头 | 无 | 低 | 无 |
| P0-10 | 在仓库外临时 worktree/副本重跑 verify/组装/门禁，记录 commit | H-12 | 否 | 否 | 网络/时间 | 低 | 无 |
| P0-11 | Edge 入站 AE 实测（产品可行性实验） | H-13 | 否 | 否 | 部署环境 | 低-中 | 入口日志/探针 |
| P0-12 | 澄清 CONC-001 验收与 D17/队列满语义 | H-14 | 否 | 否 | 维护者 | 低 | 无 |

### P1：进入下一阶段前建议解决

- P1-1 `s-maxage` 隐含 proxy-revalidate（M-01）。
- P1-2 Date/Expires/Age 回退/非法/多值/单调时钟（M-02）。
- P1-3 204/HIT Content-Length 测试（M-03/M-04/H-11）。
- P1-4 Location/Content-Location 内部地址（代理安全边界，M-05）。
- P1-5 X-Forwarded-Proto 实测/固定 https（M-06）。
- P1-6 GET/HEAD 带 Body 旁路（M-07）。
- P1-7 请求 no-cache/max-age（M-08）。
- P1-8 404/410 负缓存字段或删除承诺（M-09）。
- P1-9 后台刷新/use_stale 契约或明确延后（M-10）。
- P1-10 测试矩阵：先建矩阵，再按阶段补 HIT/MISS/Vary/304/再验证/并发/故障注入（H-16）。
- P1-11 性能基线：HIT/MISS 延迟、分配、goroutine、恢复（M-30）。
- P1-12 未实现功能配置文档/默认值收紧（M-22）。

### P2：可以后续解决

- P2-1 评估 `pquerna/cachecontrol`（先覆盖矩阵，不急于替换）。
- P2-2 合并模块/删除 Scheduler 接口/简化 Rule 字段（3.4）。
- P2-3 Admin/metrics/CF 头注入（v1 后期）。
- P2-4 配置热更新/规则 API（D36，Proposed）。
- P2-5 自定义 cache key 白名单（D35，Proposed）。
- P2-6 TTL 模式（D34，Proposed）。
- P2-7 Range v2（D30）。

### P3：暂不值得解决

- P3-1 主动 PROBE/EDF/SHA-256（Deferred from v1）。
- P3-2 多节点分布式缓存。
- P3-3 WAF/负载均衡/TLS 终止。
- P3-4 图形管理界面。

> 详细的维护者裁决项（MD-01～MD-20）见 [`dsf-errata.md`](dsf-errata.md) 第四节；本报告只保留 P0/P1 级建议。

---

## 十、文档修订建议

> 只列修改内容，不直接改文档。

### 10.1 状态与真值（最高优先）

| 文档 | 位置 | 修改 |
| --- | --- | --- |
| `README.md` | L116/L118 | 把 D42/D43 改为 Accepted（2026-12-06），删除“仍为 Proposed”“D43 确认后再接”“用真实 Transport 测试确认 D42”；改为“D42/D43 已 Accepted，T1b/T2 按契约实现；D42b 第二层测试仍待做”。 |
| `docs/architecture.md` | L206 | 删除“小写、去空格、按 token 排序”的旧 AE 规范化；改为引用 D42b“保留 q 值/wildcard 的完整协商指令、缺失/空 AE 旁路、CE 整链校验、HIT 二次校验”。 |
| `docs/architecture.md` | L67 | 把 `Cache *cache.Config` 改为 `Cache *cache.ConfigLayer`（或 presence 结构），与 D43 一致。 |
| `docs/implementation-plan.md` | L329 | 删除 D42/D43 待确认；改为 D34-D36 仍 Proposed，D42/D43/D44 Accepted。 |
| `docs/implementation-plan.md` | L821 | 删除 `response_headers`；D44 明确响应头规则条件 v2。 |
| `docs/schedule.md` | L116 | 删除“若 D42 未决”；改为 D42/D43 已 Accepted，按契约实现。 |
| `docs/testing.md` | §3.12 标题/正文 | 把“D43（Proposed）/尚未确定”改为“D43 Accepted；以下为实现/验收状态”。 |
| `docs/phase0-recon.md` | L118-120 | 把 D42 Proposed/待确认改为 D42 Accepted；保留 D42a 事实；补 HEAD/多行/Edge 缺口。 |
| `docs/decisions.md` | L295/L320/L322/L361 | 删除“D42b 待决”“M0 优先建议仍是方案 B”“维护者确认前”等过期表述；D42b 只保留“第二层测试待做”；D43 只保留“机制已实现、待接线”；补 q 语法/CE allowlist/Vary 去重、304 客户端 200/304 与 Set-Cookie、请求 no-store 的 RFC/项目策略区分、不安全方法的 Location/Content-Location 范围。 |
| `docs/README.md` | L120 | 更新验证状态：当前 HEAD 未复跑；不要写初始提交 `955f077` 作为当前。 |
| `docs/ai-development.md` | L81 | 删除 `method` 日志字段（OBS-003 不允许），或把“允许字段”改为引用 OBS-003。 |
| `docs/cloudflared-cache-ai-agent-spec-v0.1.0.md` | L338 | 删除响应头条件；D44 已收窄。 |
| `docs/README.md` | L21 | `decisions.md` 说明改为 D1-D44。 |

### 10.2 契约补充

| 文档 | 建议新增 |
| --- | --- |
| `docs/requirements.md` | CACHE-001 增加“不安全方法 2xx/3xx 失效（目标 URI MUST；同源 Location/CL MAY；跨源 MUST NOT）”；CACHE-004 增加请求 `no-store`（不存储 MUST；读旁路为项目策略）；CACHE-003 引用 D42b 五契约；CONC-001 拆分“可缓存成功/失败不可缓存/队列满”；CACHE-005 删除或实现负缓存字段。 |
| `docs/architecture.md` | 新增“Vary 查找模型”“再验证请求构建”“304 回放/合并”“HIT 响应重建”“错误分类/fail-open”“panic/取消/刷新 Context”小节；补充 `Vary` absent/empty、逐头规范化、候选上限；304 按 RFC 9111 §3.2/§4.3.4 写清 validator 选择、添加/替换例外、客户端 200/304 与 Set-Cookie 策略。 |
| `docs/config-reference.md` | 写明 JSON/YAML 规则缺省 `hosts: ["*"]`；写明未实现功能（probe/admin/allow_cookie_public/assume_public_media/cloudflare_ttl/metrics）v1 行为；明确 `cloudflare_ttl` 头格式；明确尺寸标量（数字/字符串）语义并加测试；明确 304/204 语义；明确 `allow_cookie_public: true` 启动失败。 |
| `docs/security.md` | 增加 X-Forwarded-Proto 信任验证；Location/Content-Location 内部地址；签名 query 缓存风险；未实现安全配置的拒绝策略。 |
| `docs/gotosocial.md` | 把 GTS-001 “默认返回 304 验证路径”改为“无客户端条件时返回 200+Body；客户端条件匹配时可 304”；明确 `/assets` `no-cache` 的缓存/验证流程。 |
| `docs/testing.md` | 增加 H-02/H-03/H-04/H-05/H-06/H-07/H-11/H-14/H-16 对应用例；删除 D43 Proposed；增加 Edge AE 探针记录；304 用例按 §3.2/§4.3.4 拆分 validator/合并/客户端 200/304/Set-Cookie。 |
| `docs/operations.md` | 明确未实现功能不能配置；M0 配置模板关闭 metrics/probe/admin；增加“启动失败 vs 禁用缓存”的排障。 |
| `docs/file-size-gate.md` | 已修改（未提交）排除 `references/`；提交时同步 `docs/README.md` 与 `scripts/README.md`。 |

### 10.3 参考与验证

- `references/README.md`：Nginx 提交日期 2026-11-27 → 2026-10-20；确认分支/浅克隆信息。
- `docs/verification.md`：增加“当前 HEAD 未复跑”的明确状态；不要把历史结果描述为当前通过。
- `docs/architecture-review/`：建议把 High 项合并进 `architecture.md`/`requirements.md`；审查记录本身保持只读。

---

## 十一、下一阶段实施建议

> 只列经过审计后真正必要的下一步；不是所有改进都进入计划。

### 第一步：文档与配置契约收口（1–2 天）

1. 完成第十节的 P0 文档修订（H-01/H-10/M-21/M-23）。
2. D43 活跃路径严格化（H-08）：JSON 重复键/大小写/null；YAML 统一 layer；空文件 `{}`；独立文件顶层严格。
3. 未实现功能策略（H-09/H-15，MD-07 复核二）：显式启用未实现功能统一 fail-fast；`allow_cookie_public=true`/`assume_public_media=true`/`probe.enabled=true`/`admin.enabled=true`/`metrics.enabled=true`/`cloudflare_ttl` 非空均启动失败。
4. 澄清 CONC-001 验收（H-14）。

**验收：** 文档状态扫描无矛盾；`go test ./cache/...`（组装后）覆盖新增严格性；跨来源 ConfigLayer 组合（主配置/独立文件/ENV/CLI/显式零值）与 JSON/YAML 语义一致；无代码数据路径。

### 第二步：可复现基线（0.5–1 天）

1. 在**仓库外临时 worktree/副本**中检出目标 commit，跑 `assemble.sh`/`go build`/`go test`/`-race`/`vet`/补丁边界（见 `dsf-errata.md` E-08）；不污染被审计工作区。
2. 记录 commit、Go 版本、命令、退出码、结果；网络不可用时明确记录“未验证”，不要写通过。
3. 跑 `go test -cover ./cache/...`、`go vet ./cache/...`，记录覆盖率范围。

**验收：** `verification.md` 可追溯到 commit；`.build` 可重建；patch boundary 通过。

### 第三步：D42b 纯函数 + Edge AE 实测（1–2 天）

1. 实现/测试 `parseAcceptEncoding`、`canonicalAcceptEncoding`、`ceAcceptable` 纯函数；表驱动覆盖 q 值/wildcard/identity/多字段/非法语法。
2. 实现 Vary 的 `varyFieldValue`（或决定 v1 收窄）。
3. 部署探针观察 Edge 入站 AE；决定是否继续完整 AE 变体方案。

**验收：** D42b 契约矩阵全行通过；Edge AE 有数据；不接磁盘缓存。

### 第四步：Vary 查找模型或收窄（1–2 天）

- 若收窄：响应 `Vary` 含非 AE 头 → BYPASS；实现简单、安全。
- 若完整：baseKey→候选变体元数据 + 查找 + 上限 + 304 变化重建。
- **维护者裁决后再做。**

### 第五步：T2 请求准入 + T3 响应准入（3–5 天）

- 方法、Cookie/Authorization/Signature、Range、Upgrade、no-store、GET Body、未匹配、AE 缺失/非法、Vary*；
- 响应状态/头/CL/TE/Trailer/SSE/CE/Vary；
- 先写失败测试，再实现。

### 第六步：T4/T5 存储 + MISS tee（4–7 天）

- 临时文件、原子 rename、fsync、恢复、max_size、故障注入；
- tee 写失败继续转发；HIT 预打开/校验；
- 不在 T4 前接 HIT。

### 第七步：T6 HIT/并发 + T7 再验证（3–5 天）

- HIT Header/CL/204/Close；
- FlightGroup 单 leader、等待者取消、上限、失败重试；
- 再验证请求重建、304 回放/合并、GTS `/assets` 冒烟。

**验收：** 每个阶段对应需求编号和测试；race/vet/门禁；独立只读 review；High 项清零。

### 不建议现在做的事

- 不要实现 PROBE/EDF/SHA-256（Deferred）。
- 不要实现 Admin/metrics/CF 头注入（v1 后期）。
- 不要引入新依赖（`x/sync`/`pquerna`/rate/clock）除非有覆盖评估和 ADR。
- 不要为了“完整 Vary”先写一个没有候选索引的半成品。
- 不要在没有 Edge AE 数据前承诺 `/assets` 命中率。

---

## 十二、审计可信度与未决问题

### 12.1 已经证实的问题

1. D42a Transport 事实：缺失/空 AE 自动补 gzip 并透明解压、删除 CE/CL、CL=-1；显式 AE 透传；HEAD 不自动补。证据：Go 1.24.4 源码 + 我的独立 `/tmp` 探针 + 锁定版 `newHTTPTransport`。
2. `httpService.RoundTrip` 原地改写 URL/Host；`proxyHTTPRequest` 复用 `tr.Request`、设置 Connection/空 UA；响应 Body 关闭责任在 proxy。证据：上游源码。
3. `proxyHTTPRequest` 只把 `resp.Header` 交给 `WriteRespHeaders`；HTTP/2 只对 Header 中的 `content-length` 特殊处理；`shouldFlush` 无 CL 视为流式。证据：上游源码。
4. 当前 `Engine.RoundTrip` 只有透传骨架；没有缓存数据路径。证据：`cache/engine.go`。
5. 当前 JSON/YAML 活跃解析路径不满足 D43 严格性（重复键/大小写/null、空文件）。证据：`cache/rules.go`、`cache/yaml.go`、`encoding/json`/`yaml.v3` 行为 + D43 文档。
6. 文档状态过期/矛盾（根 README、architecture、implementation-plan、schedule、testing、phase0、decisions 内部）。证据：具体行号。
7. 文件规模门禁通过（0 warning）。证据：实际执行。
8. 参考仓库 commit 与 README 一致；Nginx 日期不一致。证据：`git log`。

### 12.2 有证据支持的设计建议

1. Vary 候选查找必须补，或 v1 收窄为 AE-only。
2. 304 必须区分“更新存储”和“返回客户端”；无客户端条件返回 200+Body。
3. 再验证必须从快照构造新请求，保留 proxy 设置的头部与 hostHeader/SNI 行为。
4. 不安全方法失效的目标 URI 是 RFC MUST；同源 Location/Content-Location 是 MAY；请求 no-store 的“不存储”是 RFC MUST，读旁路是项目策略。
5. cloudflared 接入契约要求非 204 HIT 在 Header 中写 CL；204 不写 CL（RFC 9110 §8.6）。
6. 未实现功能不应被配置静默接受；安全字段应拒绝。
7. 主配置 `cache:` 应用 `ConfigLayer`/presence 结构，而不是 `*Config`。
8. 现有测试不能证明缓存语义；需要独立测试矩阵。

### 12.3 仍需实验验证的问题

1. Cloudflare Edge→cloudflared 入站 `Accept-Encoding` 分布；决定 D42b 的收益/是否重新评估缺失 AE 策略。
2. Edge 是否覆盖/剥离客户端 `X-Forwarded-Proto`。
3. 真实 GoToSocial `/assets`、`/fileserver`、S3 302 的响应头和端到端行为。
4. 组装后补丁应用、build、test、race、vet、覆盖率。
5. 性能：HIT/MISS 延迟、分配、goroutine、索引内存、恢复时间、磁盘满退化。
6. HTTP/2/QUIC 真实请求形态下 key 构造和 HIT 响应头。
7. `os.Rename`/fsync/删除打开文件在目标平台（Linux/Windows）的语义。
8. `Vary` 完整实现的候选索引在高基数下的性能。

### 12.4 需要维护者作出产品或架构选择的问题

1. v1 是否支持完整 `Vary`，还是只支持 AE 变体并旁路其他 Vary。
2. 304 对无客户端条件请求返回 200+Body 的策略是否确认（我建议是）。
3. 未实现功能（probe/admin/allow_cookie_public/assume_public_media/cloudflare_ttl/metrics）显式启用是否统一 fail-fast（审计建议是；见 `dsf-errata.md` MD-07）。
4. 主配置 `cache:` 字段类型（`*ConfigLayer` 推荐）。
5. 不安全方法失效：目标 URI MUST；同源 Location/Content-Location MAY；跨源 MUST NOT。请求 no-store：不存储 MUST；读旁路是否采用（项目策略）。
6. 是否把 `hosts` 设为 JSON/YAML 规则必填（建议 v1 必填，或至少文档醒目标注）。
7. 是否在 v1 包含 background refresh/use_stale，还是延后。
8. 是否评估/引入 `pquerna/cachecontrol`（建议先不引入）。
9. 是否保留 `Durability`/`MemoryIndexBudget` 等未实现配置项。
10. 304 中 `Set-Cookie` 的客户端策略：不持久化后是否转发给本次客户端。

### 12.5 因资料缺失无法判断的问题

- 真实 Edge 行为（AE/XFP）。
- 真实 GoToSocial E2E。
- 组装后测试/race/vet/覆盖率。
- 性能/内存/恢复。
- CI/Release 实际运行。
- 参考项目之外的产品行为。

### 12.6 审计声明

- 本次审计未修改任何代码、测试、配置、ADR 状态或补丁；除本报告 `dsf.md` 与 `dsf-errata.md` 外未保留项目文件改动。
- 审计过程中误写 `docs/fixtures/ingress-ae-probe_test.go.txt`，已从 HEAD 恢复；当前该文件干净。
- 本报告中的“已实现”仅指代码存在；“已验证”仅指我实际运行的检查。未运行的测试/门禁不得视为通过。
- 本报告不把“测试通过”等同于“设计正确”，也不把“AI 能实现”等同于“项目应该实现”。

---

## 附录 A：本次独立 AE 探针的 Go 源码依据（关键片段）

Go 1.24.4 `src/net/http/transport.go`：

```go
// 2755-2773
requestedGzip := false
if !pc.t.DisableCompression &&
    req.Header.Get("Accept-Encoding") == "" &&
    req.Header.Get("Range") == "" &&
    req.Method != "HEAD" {
    requestedGzip = true
    req.extraHeaders().Set("Accept-Encoding", "gzip")
}
```

```go
// 2380-2387
if rc.addedGzip && ascii.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
    resp.Body = &gzipReader{body: body}
    resp.Header.Del("Content-Encoding")
    resp.Header.Del("Content-Length")
    resp.ContentLength = -1
    resp.Uncompressed = true
}
```

cloudflared `ingress/origin_service.go` `newHTTPTransport`（锁定 commit）：

```go
httpTransport := http.Transport{
    Proxy:                 http.ProxyFromEnvironment,
    MaxIdleConns:          cfg.KeepAliveConnections,
    MaxIdleConnsPerHost:   cfg.KeepAliveConnections,
    IdleConnTimeout:       cfg.KeepAliveTimeout.Duration,
    TLSHandshakeTimeout:   cfg.TLSTimeout.Duration,
    ExpectContinueTimeout: 1 * time.Second,
    TLSClientConfig:       &tls.Config{RootCAs: originCertPool, InsecureSkipVerify: cfg.NoTLSVerify},
    ForceAttemptHTTP2:     cfg.Http2Origin,
}
```

未设置 `DisableCompression`，故默认 false。

---

## 附录 B：上游关键调用链证据（锁定 commit）

`proxy/proxy.go`：

```go
roundTripReq := tr.Request
if isWebsocket {
    roundTripReq = tr.Clone(tr.Request.Context())
    ...
} else {
    if disableChunkedEncoding { ... }
    roundTripReq.Header.Set("Connection", "keep-alive")
}
if roundTripReq.Header.Get("User-Agent") == "" {
    roundTripReq.Header.Set("User-Agent", "")
}
...
resp, err := httpService.RoundTrip(roundTripReq)
...
defer resp.Body.Close()
headers := make(http.Header, len(resp.Header))
for k, v := range resp.Header { headers[k] = v }
...
w.WriteRespHeaders(resp.StatusCode, headers)
...
cfio.Copy(w, resp.Body)
copyTrailers(w, resp)
```

`ingress/origin_proxy.go`：

```go
func (o *httpService) RoundTrip(req *http.Request) (*http.Response, error) {
    req.URL.Host = o.url.Host
    switch o.url.Scheme { ... req.URL.Scheme = ... }
    if o.hostHeader != "" {
        req.Header.Set("X-Forwarded-Host", req.Host)
        req.Host = o.hostHeader
    }
    if o.matchSNIToHost { o.SetOriginServerName(req) }
    return o.transport.RoundTrip(req)
}
```

`connection/http2.go`：

```go
if h2name == "content-length" {
    // This header has meaning in HTTP/2 and will be used by the edge,
    // so it should be sent *also* as an HTTP/2 response header.
    dest[name] = values
}
```

`connection/connection.go`：

```go
if contentLength := headers.Get(contentLengthHeader); contentLength == "" {
    return true // stream
}
```

这些证据共同说明：非 204 HIT 应在 `resp.Header` 中写入 `Content-Length`（cloudflared 接入契约，不是 HTTP 通用要求）；204 不写 CL；再验证必须避免复用被改写的 `req`；缓存不能在调用 origin 之后用 `req` 反推 key。
