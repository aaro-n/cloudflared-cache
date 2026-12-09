# cloudflared-cache 独立审计报告

- 审计日期：2026-12-07
- 审计分支 / HEAD：`main` / `4f6a1c9`（cache: implement D43 config-layer mechanism (stage A)）
- 工作树：**不干净**。已修改：`.gitignore`、`docs/README.md`、`docs/file-size-gate.md`、`scripts/README.md`、`scripts/file-size.policy`；未跟踪：`docs/architecture-review/`、`references/`。未提交内容不作为已批准设计。
- 上游基线：cloudflared `2026.3.0`，commit `d2a87e9b93456ad7f82417400f4209d513668487`，上游 `go 1.24.0`；本机 `go1.24.4 linux/amd64`。
- 审计模式：只读。除本文件外未修改任何代码、测试、配置、文档、ADR 或补丁。

---

## 一、总体结论

**当前设计整体方向合理，但项目仍处于早期骨架阶段，尚不足以证明任何缓存正确性。**

主要判断：

1. 接入点选择正确：`proxy.proxyHTTPRequest` 中唯一的 `httpService.RoundTrip` 调用被替换为 `Engine.RoundTrip`，WebSocket/Connection/UA 头已就位，且 `origin` 是未包裹的 `httpService`，后台任务可绕过缓存。补丁边界小且可核查。
2. 当前代码只实现配置解析/校验、YAML 层机制和透传骨架。`Engine.RoundTrip` 启用后仍只记录 `bypass/engine_not_implemented` 然后回源；Key、策略、存储、FlightGroup、再验证、stale、Admin、metrics 均**未实现**。
3. **没有发现 Critical 运行时问题**，因为没有缓存数据路径可出错。真正的高风险集中在**已 Accepted 的设计契约尚未闭合**，而不是现有代码缺陷。
4. 是否适合继续进入下一阶段：**可以继续，但进入 T2/T3 前应先解决 High 级设计缺口**（变体查找、非安全方法失效、请求 `Cache-Control`、HIT 头重建、304 合并、D43 运行时路径）。
5. 最大架构风险：`baseKey || variantHash` 的**变体反查算法缺失**；Vary 与 `Accept-Encoding` 语义在多份文档中重复维护。
- 最大协议风险：RFC 9111 §4.4 目标 URI 失效缺失（MUST）；请求缓存指令策略未定（advisory）；304/204/`Content-Length` 回放细节。
7. 最大实现风险：`httpService.RoundTrip` **原地改写请求**，再验证/探测若复用同一请求会使用已被改写的 URL/Host；HIT 必须把 `Content-Length` 写进**响应头**，因为 `WriteRespHeaders` 只读 Header。
8. 最大文档风险：文档体量大且部分已过期（`testing.md` §3.12 仍称 D43 为 Proposed；`docs/README.md` 仍写 D1-D43），AI 代理可能把旧文本当作权威。

**发布判断：不具备发布条件。** 这不只是覆盖率问题，而是核心缓存能力尚不存在。

---

## 二、项目事实与审计范围

### 2.1 项目事实表

| 项目 | 当前事实 | 证据位置 | 状态 |
| --- | --- | --- | --- |
| 上游版本 | `2026.3.0` / `d2a87e9b…` | `upstream.lock` | 已实现且有证据 |
| 接入位置 | `proxyHTTPRequest` → `p.roundTrip` → `Engine.RoundTrip` | `patches/0001-proxy.patch`、`.build/2026.3.0/proxy/proxy.go:236` | 已实现且有证据 |
| 缓存启用条件 | `cache.Requested(os.Getenv)`；显式 `TUNNEL_CACHE_ENABLED=false` 优先；存在规则来源也触发加载 | `cache/env.go`、`patches/0005-tunnel-config.patch` | 部分实现（CLI/主配置未接） |
| 缓存 Key | `SHA-256("v1\n"+host+port+scheme+escapedPath+rawQuery)` + `variantHash` | `docs/architecture.md` §5 | 已设计但未实现 |
| 响应准入 | 200/203/204、无 Set-Cookie、非 private/no-store、无 `Vary: *`、`ContentLength>=0`、无 Trailer、非 SSE、非 206、非 HEAD | `docs/architecture.md` §6.2 | 已设计但未实现 |
| 存储机制 | 标准库文件 + 元数据 JSON + generation + 原子 rename | `docs/architecture.md` §8 | 已设计但未实现 |
| 并发控制 | 自研 FlightGroup（leader/waiter、等待者取消、上限 32） | `docs/architecture.md` §9 | 已设计但未实现 |
| 配置来源 | 环境变量、`TUNNEL_CACHE_RULES`/`_FILE`、`CLOUDFLARED_CACHE_CONFIG` | `cache/env.go`、`cache/rules.go`、`cache/yaml.go` | 部分实现 |
| 配置合并 | D43 Accepted：`Optional[T]` + `ConfigLayer` + 合并后校验；但运行时仍走 `yaml.go` 旧解析器 | `cache/layer.go`、`cache/yaml.go`、`docs/decisions.md` D43 | 文档与实现不一致（阶段 A 未接线） |
| 故障处理 | 设计 fail-open；现有 `Engine.New` 只产生 `ConfigError`，存储初始化尚未存在 | `cache/engine.go`、`cache/config.go`、`docs/architecture.md` §3.2 | 已设计但未实现 |
| 测试门禁 | `scripts/verify.sh`；`cache` 测试通过，覆盖率 77.5%，race/vet 通过 | `scripts/verify.sh`、本次实测 | 已实现且有证据 |
| 主动探测 PROBE | Deferred from v1；配置仍被解析和校验 | `docs/requirements.md` §4.5、`cache/config.go` | 已批准延期但配置面仍开放 |

### 2.2 实际审查范围

- 文档：`AGENTS.md`、`requirements.md`、`decisions.md`、`architecture.md`、`phase0-recon.md`、`testing.md`、`verification.md`、`security.md`、`config-reference.md`（相关章节）、`implementation-plan.md`（前 140 行）、`docs/README.md`、`references/README.md`、`docs/architecture-review/README.md` 与 `04-findings-and-actions.md`（未提交，仅作交叉核对）。
- 代码：`cache/` 全部 9 个源文件与 7 个测试文件、4 个补丁、5 个脚本、`upstream.lock`。
- 上游源码：`.build/2026.3.0` 中 `proxy/proxy.go`、`ingress/origin_proxy.go`、`ingress/origin_service.go` 的相关片段。
- 参考项目：核实 `references/{nginx,varnish-cache,caddy,souin}` 源码树存在；**未做函数级对照**（见 §十二）。
- 实际执行的只读检查：
  - `go version` → `go1.24.4 linux/amd64`
  - `go run ./scripts/filesize/main.go` → `file-size OK, 0 warning`
  - `./scripts/check-patch-boundary.sh 2026.3.0` → `patch boundary OK`
  - `go test -count=1 -cover ./cache/...` → `ok, coverage 77.5%`
  - `go test -count=1 -race ./cache/...` → `ok`
  - `go vet ./cache/...` → 无输出
- 未执行：完整 `verify.sh`（需重新组装）、上游各包测试、GoToSocial E2E、性能/内存测试、`go test -cover` 之外的需求验收。未执行不等于通过。

---

## 三、架构与职责审查

### 3.1 当前调用链

```text
Edge
  → connection/http2.go / quic_connection.go
  → proxy.Proxy.ProxyHTTP
  → proxy.proxyHTTPRequest
       roundTripReq := tr.Request            (非 WebSocket 不克隆)
       roundTripReq.Header.Set("Connection","keep-alive")
       p.roundTrip(httpService, roundTripReq)
         → cache.Engine.RoundTrip(req, origin)
              disabled → origin.RoundTrip(req)
              enabled  → 记录 bypass/engine_not_implemented → origin.RoundTrip(req)
         → ingress.httpService.RoundTrip(req)
              req.URL.Host/Scheme 原地改写
              → http.Transport.RoundTrip
  → WriteRespHeaders(status, headers)   (只读 Header，不读 resp.ContentLength)
  → cfio.Copy(w, resp.Body)
```

### 3.2 合理的部分

- **单点接入 + 默认关闭**：`p.cacheEngine == nil` 与 `!cfg.Enabled` 两条路径都直接调用 `origin.RoundTrip(req)`，不克隆、不改写请求。单元测试 `TestEngineDisabledPassthrough`、`TestEngineDisabledEmitsNoLog` 锁定了这一点。
- **`cache/` 独立包**：不 import cloudflared 内部包，便于独立测试；依赖白名单明确。
- **进程级 Engine**：不随 `Proxy`/`Ingress` 热更新重建，符合 `phase0-recon.md` 的实测结论。
- **存储设计**：临时文件同文件系统、generation 独立 Body、租约、原子 rename、启动恢复，方向正确；租约在 Windows“删除已打开文件失败”的场景下是必要的，不是过度设计。
- **PROBE 明确延期**：v1 不引入 EDF 调度器，避免为未验证需求增加后台 goroutine。

### 3.3 过度或过早复杂的部分

- **64 片索引**：在没有任何锁竞争测量前就是过早优化。建议 v1 先用单锁 + 简单 map/heap，profile 证明热点后再分片。
- **`ConfigLayer` 反射合并**：D43 已 Accepted，机制本身合理；但 `applyValue` 依赖字段名配对与 `leafStructs` 特判，`ConfigLayer.Probe.Interval` 字段带 `yaml:"-"` 永远无法被设置，只为通过反射同步测试而存在。建议保留机制，但增加表驱动 + 属性测试，并删除纯占位字段。
- **两套 YAML 解析器**：`cache/yaml.go`（运行时在用）与 `cache/layer.go`（阶段 A，未接线）严格程度不同。D43 Accepted 后必须收敛为一套，否则严格校验只存在于测试里。

### 3.4 边界不清的部分

- **变体查找**：`architecture.md` §5.1 定义 `最终对象键 = baseKey || variantHash`，但 §8.1 的元数据路径也以完整 key 命名。给定一个请求，缓存只有 `baseKey`，**无法反查该 baseKey 下存在哪些 Vary 名称与变体**。需要 baseKey → 候选元数据列表的索引，或有界的候选扫描算法（含上限），并定义 Vary 名称变化后的行为。
- **请求生命周期**：FlightGroup 的 leader 若使用第一个等待者的 `req.Context()`，该客户端断开会导致所有等待者被取消。必须明确 leader 使用独立、有超时的 context，等待者各自可取消。
- **路径规范化**：Key 使用 `EscapedPath()`，规则匹配通常使用 `URL.Path`（解码后）。两者对 `%2f`、`..`、大小写的处理不同，必须明确规定规则匹配与 Key 使用同一规范形式，否则存在“规则说不缓存、Key 却命中”或相反的边界。

---

## 四、HTTP 标准与 Transport 审查

### 4.1 D42a 事实复核

`ingress/origin_service.go` 的 `newHTTPTransport` 确实未设置 `DisableCompression`（默认 `false`）；`httpService.RoundTrip` 改写 URL 后直接调用该 Transport，未规范化 `Accept-Encoding`。`phase0-recon.md` §4.4.1 的实测矩阵（缺失/空值自动补 gzip 并透明解压、`ContentLength=-1`、显式非空值透传、源站违反协商时 gzip 原样到达）与 Go 1.24 `Transport` 的行为一致。**D42a 的结论可信。**

关键结论仍然成立：`ContentLength >= 0` 只能挡住自动解压响应，不能证明表示安全；HIT 回放必须二次校验客户端可接受性。

### 4.2 D42b 契约评估

五项契约（请求准入/变体 Key/响应准入/存储表示/HIT 回放）方向正确，且“存储 Transport 交付的原样字节 + 元数据”是当前架构下最可审计的选择。需要指出：

- **编码 allowlist 的必要性未被证明。** 缓存不解码、只存不透明字节，且 HIT 仅在规范化 AE 完全一致时命中；此时客户端已声明接受这些编码。对未知编码一律 BYPASS 会损失命中率，却不增加可证明的安全性。若保留 allowlist，应给出具体威胁；否则建议仅做“可解析 + 每个 CE token 可接受 + CL 一致”三项检查。
- **规范化 Key 与响应可接受性是两个独立判断**，文档已明确，这一点正确。
- **`Vary` 与隐式 `Accept-Encoding` 的关系仍需一处权威定义**：目前 `architecture.md` §5.1、D42b、`testing.md` 三处重复描述，存在漂移风险。

### 4.3 逐项标准检查（摘要）

| 项目 | RFC 依据 | 当前策略 | 判定 |
| --- | --- | --- | --- |
| 方法资格 | 9110 §9.2.1 / 9111 §3 | 仅 GET/HEAD；其他旁路 | 符合，但见失效问题 |
| 请求 `no-store` | 9111 §5.2.1（请求指令整体 advisory）；§5.2.1.5（若缓存选择存储则 MUST NOT store；已被缓存满足的响应不受该指令约束） | 未处理 | **项目策略缺口**（非 RFC 强制） |
| 请求 `no-cache` / `max-age` / `min-fresh` | 9111 §5.2.1（advisory）、§5.2.1.4 | 未处理 | 项目策略缺口 |
| 非安全方法失效 | 9111 §4.4（收到 2xx/3xx 后 MUST 失效目标 URI；Location/Content-Location 为 MAY 且跨源 MUST NOT） | 完全旁路，不失效 | **RFC 强制缺口** |
| `s-maxage` | 9111 §5.2.2.10 | 优先级正确；未隐含 `proxy-revalidate` | 部分缺口 |
| `max-age` / `Expires` / `Date` | 9111 §4.2 | 设计有 Age 公式；缺少无 Date/非法值的回退 | 设计不完整 |
| `Age` | 9111 §4.2.3 | 重算，不复用存储值 | 正确 |
| `no-store` / `private` / `Set-Cookie` | 9111 §3.5 / §5.2.2 | 不存储 | 符合（比标准更严格） |
| `no-cache` | 9111 §5.2.2.4 | 可存储，复用前必须验证 | 正确 |
| `must-revalidate` / `proxy-revalidate` | 9111 §5.2.2.2 | 过期后不 stale | 正确 |
| `Vary` | 9111 §4.1 | 尊重；`Vary:*` 不缓存 | 方向正确，匹配语义未定义（缺失 vs 空值） |
| `Vary` 变体查找 | 9111 §4.1 | 未定义 | **缺口** |
| 响应 `no-transform` | 9111 §5.2.2.6；9110 §7.7 | 未评估（Transport 可能在缓存前解压） | **待验证缺口** |
| `must-understand` | 9111 §5.2.2.3 | 未处理 | 需明确策略 |
| qualified `private="field"` | 9111 §5.2.2.7 | 未处理 | 建议保守旁路 |
| qualified `no-cache="field"` | 9111 §5.2.2.4 | 未处理 | 建议按非限定 no-cache 处理 |
| `immutable` | RFC 8246 | 仅文档提及 | 新鲜期内跳过验证；过期仍再验证 |
| `Authorization` | 9111 §3.5 | 默认旁路 | 符合且更严格 |
| `Cookie` | 9111 §3.5 | 默认旁路 | 安全策略 |
| `ETag` / `Last-Modified` / 304 | 9111 §4.3.1–4.3.4 | 设计条件请求；304 合并细节未定 | 部分缺口 |
| `If-None-Match` / `If-Modified-Since` 客户端条件请求 | 9111 §4.3.2 | 未定义 | 可延后，但需记录 |
| `HEAD` | 9111 §4.3.5 | 可读 GET 元数据，不覆盖 Body | 方向正确，未实现 |
| `Range` / 206 / 416 | 9110 §14 | v1 旁路 | 安全 |
| `204` | 9110 §15.3.5 | 可缓存 | 必须不发送 `Content-Length`（缺口） |
| 负缓存 404/410 | 9110 / 项目策略 | 默认不缓存，仅显式 | 安全 |
| `stale-if-error` / `stale-while-revalidate` | 5861 | 仅项目自定义 Grace/Keep | v2，可接受但应记录不支持 |
| `Cache-Status` | 9211 | 未支持 | 可接受，记录为限制 |
| 不完整响应 | 9111 §3.3 | 设计校验大小/哈希 | 未实现 |

### 4.4 Transport 相关必须修正的实现细节

1. **HIT 必须把 `Content-Length` 写入响应 Header。** 已核实 `.build/2026.3.0/proxy/proxy.go:248-257` 只把 `resp.Header` 交给 `WriteRespHeaders`，不读 `resp.ContentLength`。仅设置字段会导致客户端收到无 CL 的响应。
2. **再验证/探测必须构造新请求。** `ingress/origin_proxy.go:35-59` 原地改写 `req.URL.Host/Scheme` 和 `req.Host`；`proxyHTTPRequest` 对非 WebSocket 请求复用 `tr.Request` 而非克隆。MISS 之后复用同一请求会请求错误的 origin。
3. **`204` 不得带 `Content-Length`/`Transfer-Encoding`/Body。**
4. **304 合并不得更新 `Content-Length`**（RFC 9111 §3.2 明确把 Content-Length 列为更新例外），并需明确 `Set-Cookie`、`Vary` 变化时的处理。
5. **响应 `no-transform` 与 Transport 自动解压的兼容性必须实验验证**（见 A-24），不得未经批准关闭自动压缩。

---

## 五、参考项目与通用库比较

- `references/{nginx,varnish-cache,caddy,souin}` 源码树存在，但**没有 `.git` 元数据**，`references/README.md` 记录的 commit 无法从工作树验证。它们也未入库（未跟踪）。
- 本次审计**未做函数级源码对照**，因此不对具体函数下结论。可给出的工程判断（非源码证据）：
  - Nginx 能控制 upstream 与过滤链，其 gzip/gunzip 方案**不能照搬**到 Go Transport 周边（D42 已正确指出）。
  - Varnish/Souin 在 Vary 变体索引、请求合并、Grace 上的状态机值得对照，但需具体源码证据后再引用。
- 通用库：
  - `golang.org/x/sync/singleflight`：上游 `go.mod` 已有该模块。若自研 `FlightGroup` 仅为“等待者取消 + leader 失败后重试”，可先评估 `DoChan` + `ctx.Done` 是否足够；若不足，自研是合理的，但必须保持最小并有并发测试。
  - `pquerna/cachecontrol`：可评估用于 Cache-Control 解析，但项目需要“重复/冲突指令保守旁路”的严格语义，通用库未必暴露足够信息；不得因“有库”就引入。
  - `benbjohnson/clock`：不必新增依赖；定义一个单方法 `Clock` 接口即可。
  - 标准库 `net/http`、`net/textproto`、`mime`、`net/url` 足以完成头解析与规范化。

---

## 六、D42 / D43 / D44 决策审查

| 决策 | 仓库状态 | 审计判断 |
| --- | --- | --- |
| D42a Transport 事实 | Accepted，证据充分 | 可信；应在实现中作为固定背景事实引用 |
| D42b 缓存表示契约 | Accepted | 方向正确；编码 allowlist 的必要性待维护者裁决；Vary/AE 文档需去重 |
| D43 ConfigLayer | Accepted | 机制可行；但运行时仍走旧 YAML/JSON 解析，**尚未满足 Accepted 的全部严格校验**；需在 T1b 收敛 |
| D44 规则仅请求阶段 | Accepted | 合理；响应侧安全准入必须继续独立执行，文档已说明 |

未发现必须推翻 D42/D43/D44 的证据。需要维护者裁决的问题：编码 allowlist、是否在 v1 加入非安全方法失效、请求 `no-store`/`no-cache`、`X-Forwarded-Proto` 信任边界。

---

## 七、测试与可靠性审查

### 7.1 现有测试的实际价值

- 配置解析/校验、YAML 层、大小/时长解析、透传骨架测试质量尚可；`TestLayerConfigFieldSync` 能抓住字段漂移；`TestEngineDisabledEmitsNoLog` 锁定了 LIFE-001。
- 覆盖率 77.5% 只是**已实现代码**的覆盖率，不代表缓存需求被覆盖。核心缓存路径尚未实现。

### 7.2 主要测试缺口

- 真实 `httptest` 源站的 MISS→HIT→再验证；D42b AE 矩阵；Vary 缺失/空值/多值；304 合并；204；HEAD 三种顺序。
- 并发：同 Key 100 并发、等待者取消、leader 失败、leader 客户端断开。
- 故障注入：磁盘满、rename/fsync 失败、元数据损坏、schema 不兼容、进程中断恢复。
- 上游接线：`prepareTunnelConfig` 的 YAML-only 启动、显式 false 覆盖、CLI/主配置优先级。
- 透明性：缓存关闭/BYPASS/内部失败三条路径的对照测试。

### 7.3 可靠性风险

- FlightGroup 的 context 生命周期未定义（见 §3.4）。
- `fsync` 只写了文件，未规定 rename 后对父目录 `fsync`；崩溃可能丢失 rename。
- 临时文件“同文件系统”目前只是约束，需在代码中校验（跨设备 rename 会失败）。
- 磁盘写失败必须继续转发客户端响应；tee 错误路径尚未定义。

---

## 八、问题清单

> 级别：Critical / High / Medium / Low / Informational。所有条目均给出证据；“设计级”表示代码尚未实现。

### High

**A-01 变体反查算法缺失**（架构，设计级）
- 证据：`docs/architecture.md` §5.1、§8.1。
- 现状：对象键为 `baseKey||variantHash`，元数据以完整键命名；给定请求只有 baseKey，无法知道候选变体的 Vary 名称。
- 后果：多变体命中不可实现，或退化为全盘扫描。
- 建议：设计 baseKey → 变体列表索引（含上限）与 Vary 变化策略；补充测试。
- 复杂度：中；不改变外部行为。

**A-02 非安全方法未使目标 URI 失效**（协议，设计级）
- 证据：RFC 9111 §4.4：“A cache MUST invalidate the target URI ... when it receives a non-error status code in response to an unsafe request method (including methods whose safety is unknown)”；“non-error” 定义为 2xx/3xx；Location/Content-Location 失效是 MAY，且跨源时 MUST NOT；“Invalidate” 允许删除或标记 invalid。`requirements.md` CACHE-001 只写“其他方法旁路”。
- 现状：POST/PUT/DELETE 完全旁路，缓存中的 GET 对象不失效。
- 后果：只要缓存存储了目标 URI 的响应，就违反 RFC 9111 的 MUST。
- 建议：
  - 已知安全方法不触发；非安全方法（含安全性未知的方法）在收到 2xx/3xx 后失效目标 URI；4xx/5xx 不触发。
  - 失效必须覆盖该目标 URI 下的**所有 Vary 变体**（§4.4 要求删除或标记所有 target URI 匹配的已存储响应），不能只删当前命中的一个对象。
  - 必须使用请求进入缓存层时保存的**原始目标 URI**；`httpService.RoundTrip` 会原地改写 `req.URL.Host/Scheme`（`ingress/origin_proxy.go:35-59`），失效与再验证（A-05）应作为同一组接入约束设计。
  - 额外 URI 失效可延后。需新增需求编号，但不属于“可选产品功能”。
- 复杂度：低到中；不改变代理响应，只影响缓存状态。

**A-03 请求缓存指令未实现（项目策略缺口，非 RFC 强制）**（协议，设计级）
- 证据：RFC 9111 §5.2.1 明确请求指令为 advisory（“caches MAY implement them, but are not required to”）；§5.2.1.5 的 no-store 语义是“若缓存存储则 MUST NOT store”，并明确“若请求由缓存中的响应满足，no-store 不适用于已存储的响应”；`architecture.md` §6.1 未列任何请求指令。
- 现状：`no-store`、`no-cache`、`max-age`、`min-fresh`、`no-transform` 均被忽略。
- 建议（项目策略，非 RFC 结论）：维护者选择 v1 支持范围；若支持，`no-store` 写入旁路、`no-cache` 强制验证。读旁路比 RFC 更严格，必须标注为项目策略。
- 复杂度：低。

**A-04 HIT 未写 `Content-Length` 响应头**（接入，实现级）
- 证据：`.build/2026.3.0/proxy/proxy.go:248-257` 只读 `resp.Header`。
- 建议：HIT 同时设置 `resp.ContentLength` 与 Header；测试断言客户端收到的头。
- 复杂度：低。

**A-05 再验证/探测复用被改写的请求**（接入，设计级）
- 证据：`ingress/origin_proxy.go:35-59`；`phase0-recon.md` §2.4。
- 建议：快照键输入；每次 origin 调用构造新请求；测试断言第二次请求的 URL/Host/Header。
- 复杂度：中。

**A-06 304 合并规则未定**（协议，设计级）
- 证据：RFC 9111 §3.2 明确把 `Content-Length` 列为更新已存储响应头字段的例外；§4.3.4 定义 304 的更新流程；`architecture.md` §10。
- 歧义澄清：这**不等于** 304 本身不能携带 `Content-Length`。RFC 9110 §8.6 允许 304 携带表示所选响应内容长度的 `Content-Length`；禁止的是把 304 中的该字段复制进已存储响应的元数据。
- 建议：明确更新白名单（不得更新 `Content-Length`），处理 `Set-Cookie`、`Vary` 变化与变体重索引。
- 复杂度：中。

**A-07 204 HIT 可能发送 `Content-Length`**（协议，设计级）
- 证据：RFC 9110 §15.3.5；`architecture.md` §6.2。
- 建议：204 使用 `http.NoBody`，不设置 CL/TE。
- 复杂度：低。

**A-08 D43 运行时路径未满足 Accepted 契约**（配置，实现级）
- 证据：`cache/env.go:80` 调用 `ParseYAMLConfig`（`cache/yaml.go`），而非 `ParseYAMLLayer`（`cache/layer.go`）。
- JSON 证据链（`cache/rules.go`）：
  - 顶层 `json.Unmarshal(data, &raw)`，目标类型是 `[]json.RawMessage`（`rules.go:35-37`），此阶段不检查对象内重复键。
  - 每条规则再 `json.NewDecoder(...).DisallowUnknownFields().Decode(&jr)`，目标类型是结构体 `jsonRule`（`rules.go:47-52`，字段与 tag 见 `rules.go:78-101`）。
  - 用与 `jsonRule` 相同的结构体和解码器做独立探针（`/tmp/jsonprobe`，不写入项目）实测：`{"name":"a","name":"b"}` → `Name="b"`、无错误（重复键 last-wins）；`{"Name":"x"}` 与 `{"LOCAL_TTL":"1h"}` 均被接受（结构体字段匹配大小写不敏感）；`{"request_headers":{"X-A":"1","x-a":"2"}}` → map 保留两个键（map 键大小写敏感）；`{"unknown":1}` → `unknown field` 错误。
  - 结论：大小写问题仅限“解码到结构体字段”的路径；`request_headers` 是 map，不存在大小写合并。两者必须分别测试。
- 现状：YAML `rules: null` 被静默当未设置；JSON 重复键/大小写未被拒绝。
- YAML 语法需分开定义策略（D43 只说“别名”）：Anchor 定义（`&a`）本身不是别名，`cache/layer.go` 的 `validateCacheNode` 只拒绝 `AliasNode`，未使用的 Anchor 会被放行；Alias（`*a`）在 `layer.go` 被拒绝；merge key（`<<: *a`）因值是 Alias 被拒绝；但运行时 `ParseYAMLConfig`（yaml.v3）会静默解析三者。建议分别制定策略与测试。
- 后果：D43 的严格校验只存在于 `layer.go` 测试中，运行时仍宽松。
- 建议：T1b 统一到 ConfigLayer，JSON 增加前置 token 校验；补充端到端测试。
- 复杂度：中。

**A-09 Vary 缺失与显式空值未区分**（协议，设计级）
- 证据：RFC 9111 §4.1；`architecture.md` §5.1 使用“缺失用空标记”。
- 后果：缺失头与 `Header: ""` 会共享变体，可能导致错误命中。
- 建议：定义 `varyFieldValue`，缺失与空值使用不同标记；仅对白名单头规范化（RFC 9111 §4.1：absent 只能匹配 absent）。
- 复杂度：低。

**A-24 响应 `no-transform` 与 Transport 自动解压未关联审查**（上游兼容性，非缓存核心；P1）
- 证据：RFC 9111 §5.2.2.6 要求中间件在响应含 no-transform 时 MUST NOT 转换内容（RFC 9110 §7.7 定义 transformation）。Go 1.24 `net/http/transport.go:2756-2759`：仅当 `!DisableCompression && Accept-Encoding 为空 && 无 Range && 方法 != HEAD` 时才自动请求 gzip 并透明解压；显式 AE、Range、HEAD 不走该分支。`ingress/origin_service.go` 的 `newHTTPTransport` 未设 `DisableCompression`。
- 现状：`phase0-recon.md` §4.4.1 只记录 Transport 行为，未与 no-transform 关联；缓存层对自动解压响应因 `ContentLength=-1` 旁路，但代理链的转换已发生。
- 区分：这是 **cloudflared 既有代理链行为**，即使缓存完全关闭也可能发生；缓存模块没有新增转换（它不重编码）。因此它不是缓存核心的 T2/T3 阻断项，而是上游兼容性问题。
- 后果：源站发送 `Cache-Control: no-transform` 且命中自动压缩分支时，代理链可能违反标准；缓存不能以“自身不重编码”声称整条链路不转换。
- 建议：先做可重复实验（显式 AE / 缺失 AE、GET / HEAD、有无 Range、源站 gzip / identity、响应带 no-transform）；缓存不得再做任何编码转换；不得未经批准设置 `DisableCompression`（会改变既有代理行为并扩大补丁边界）。
- 复杂度：实验为主，代码改动可能为零。

**A-25 Cache-Control 指令覆盖不完整**（协议，设计级；P1）
- 证据：RFC 9111 §5.2.1（请求指令全集）、§5.2.2（响应指令全集）、§5.2.2.3（must-understand）、§5.2.2.4（qualified no-cache）、§5.2.2.7（qualified private）、RFC 8246（immutable）。
- 现状：`architecture.md` §6/§7 未定义多数请求指令，也未定义 must-understand、qualified private、qualified no-cache。
- 请求指令（advisory，项目可选择不支持，但必须明确）：`max-age`、`max-stale`、`min-fresh`、`no-cache`、`no-store`、`no-transform`、`only-if-cached`。特别是 `only-if-cached`：若支持，缺少合适响应时应返回 504，不得静默回源。
- must-understand 不能作为布尔判断：§5.2.2.3 要求缓存“理解并遵守对应状态码的缓存要求”。需要一张状态码能力表：v1 只存储 200/203/204（`architecture.md` §6.2）时，逐项说明是否理解其缓存语义；不理解的状态码在 must-understand 下 MUST NOT 存储；仅把状态码放进准入白名单不等于理解其语义。must-understand 与 no-store 并存时，按 §5.2.2.3 的 SHOULD 处理（理解的缓存忽略 no-store）。
- qualified no-cache：RFC 允许字段级处理；v1 若整条响应强制验证，是更严格的项目策略，不是 RFC MUST。
- qualified private：v1 整条响应旁路是合理的保守策略；不必在 v1 引入字段拆分。
- immutable（RFC 8246）：新鲜期内通常跳过条件验证；**客户端明确要求验证（如请求 `no-cache`）时不得仅凭 immutable 跳过**；已过期仍正常再验证；不得成为绕过其他缓存约束的理由。
- 建议：与 A-03 合并维护一张“方向/指令/RFC 性质/v1 策略”决策表。
- 复杂度：低到中。

### Medium

**A-10 环境变量显式空值被当作未设置**（配置，实现级）
- 证据：`cache/env.go:49-52` 的 `get` 去掉空白后以 `v != ""` 判定存在。
- 后果：`TUNNEL_CACHE_ENABLED=""`、`TUNNEL_CACHE_RULES=""` 无法表达“显式空”，与 D43 的“未设置/显式零值”区分冲突。
- 建议：按 `os.LookupEnv` 语义区分存在性；空值按非法或显式空列表处理并文档化。
- 复杂度：低。

**A-11 PROBE 配置被接受但不生效**（配置，实现级）
- 证据：`cache/config.go` 校验 `probe.*`；`cache/rules.go`/`cache/yaml.go` 解析规则级 `probe`；PROBE 已 Deferred。
- 后果：`probe.enabled=true` 静默无效，误导运维。
- 建议：v1 拒绝 `probe.enabled=true` 或至少记录明确 warning；规则级 `probe` 同样处理。
- 复杂度：低。

**A-12 FlightGroup context 生命周期未定义**（并发，设计级）
- 证据：`architecture.md` §9 的 leader/waiter 伪代码。
- 建议：leader 使用独立有界 context；等待者取消不得取消 leader；leader 失败后等待者重试；测试覆盖。
- 复杂度：中。

**A-13 `config.Validate` 进行文件系统 I/O**（配置，实现级）
- 证据：`cache/config.go:245-268` 对 `TokenFile` 执行 `os.Stat`/`os.Open`。
- 后果：校验不纯、依赖主机状态、可能重复执行。
- 建议：把 token 文件检查移到 Engine 初始化阶段；`Validate` 只做纯值校验。
- 复杂度：低。

**A-14 索引分片是未测量的优化**（架构，设计级）
- 证据：`architecture.md` §8.3 “64 片 map”。
- 建议：v1 用单锁，profile 后再分片。
- 复杂度：降低。

**A-15 rename 后缺少目录 fsync**（存储，设计级）
- 证据：`architecture.md` §8.2 只写文件 fsync。
- 建议：明确 durability=full 时对父目录 fsync；测试崩溃语义。
- 复杂度：低。

**A-16 规则匹配与 Key 的路径形式未统一**（安全/键，设计级）
- 证据：`architecture.md` §5（`EscapedPath`）与 §6.3（路径前缀）。
- 建议：规定两者使用同一规范形式，并补充 `%2f`、`..`、大小写测试。
- 复杂度：低。

**A-17 诊断 hash 不是对象键**（观测，实现级）
- 证据：`cache/log.go:34-37` 使用 `method|host|path`；对象键还含 scheme/port/query，且不含 method。
- 后果：日志中的 `cache_key_hash` 无法与磁盘对象对应。
- 建议：改名为 `request_hash`，或使用真实对象键哈希（不得记录 query 明文）。
- 复杂度：低。

**A-18 参考项目 commit 不可验证**（证据，文档）
- 证据：`references/*` 无 `.git`；`references/README.md` 记录 commit。
- 建议：记录同步方式与可验证的校验和，或删除“commit”声明。
- 复杂度：低。

### Low

- **A-19 文档漂移**：`testing.md` §3.12 仍称 D43 为 Proposed 并多次写“等 D43 确认”；`docs/README.md` 仍写“D1-D43”。D43/D44 已 Accepted。
- **A-20 `ParseYAMLLayer` 对无 `cache:` 包装的文档静默返回空层**（`cache/layer.go:243-256`），可能让用户以为配置生效。
- **A-21 `implementation-plan.md` 的 Config 代码片段与 `cache/config.go` 不一致**（如 `Directory` vs `DiskPath`、yaml tag）。
- **A-22 `Source` 字段在环境变量覆盖 YAML 后仍标为 `yaml`**（`cache/env.go:84-95`）。
- **A-23 `Config.Validate` 未校验 `DiskPath` 非空、规则 `Hosts` 为 `*` 时的匹配语义等。**

### Informational

- `Engine.RoundTrip` 启用后逐请求计算 SHA-256 并记录 Debug 日志；在数据路径实现前可接受，但不得作为发布行为。
- `docs/architecture-review/` 未提交，不能作为已批准设计；本次独立复核确认了其中 AR-08（HIT CL）与 AR-22（诊断 hash）两项。

---

## 九、改进建议与优先级

### P0（继续开发前必须）

1. **闭合变体查找设计（A-01/A-09）**：T3/T4 的前置条件。
2. **RFC 强制项（A-02 目标 URI 失效、A-06 304 不得更新 CL、A-07 204 不得带 CL）**：不是可选产品功能；A-02 只需最小目标 URI 失效，额外 URI 失效可延后。
3. **修正 HIT/再验证接入细节（A-04/A-05）**：已核实的上游行为，不是偏好。
4. **FlightGroup context 生命周期（A-12）**：MISS 合并是核心路径；leader 若绑定首个客户端，客户端断开会连带取消其他等待者。这是并发正确性，不是性能优化。

### P1（进入下一阶段前建议）

5. **请求/响应指令策略表（A-03/A-25）**：RFC 9111 §5.2.1 明确请求指令为 advisory；先由维护者确定 v1 范围。
6. 收敛 D43 解析路径（A-08/A-10），统一 ConfigLayer。
7. **no-transform 实验（A-24）**：属于既有代理链行为，完成实验后再决定是否需要独立修复。
8. 定义 tee 写失败与磁盘满时的 fail-open 行为（A-15 相关）。
9. 补 PROBE 配置的显式拒绝/警告（A-11）。

### P2（可后续）

10. 单锁索引替代 64 分片（A-14）。
11. 路径规范化统一（A-16）。
12. 诊断 hash 命名（A-17）。
13. 文档漂移清理（A-19/A-21/A-22）。

### P3（暂不值得）

14. 参考项目 commit 校验（A-18）在无 `.git` 情况下成本高于收益，可改为记录同步脚本与日期。

---

## 十、文档修订建议（只列，不改）

| 文档 | 建议修改 |
| --- | --- |
| `docs/architecture.md` | §5.1 定义 Vary 缺失/空值/多值与变体查找；§6.1 增加请求 `no-store`/`no-cache`、GET Body；§6.2 明确 204；§7 增加 `s-maxage` 隐含 `proxy-revalidate`、无 Date/非法 Date/Expires；§9 明确 leader context 与 tee 失败；§10 304 合并黑名单 |
| `docs/requirements.md` | 由维护者决定是否新增“非安全方法失效”“请求 no-store”“Vary 匹配”“204 头规则”需求编号；不要直接改 Accepted 决策 |
| `docs/testing.md` | §3.12 从 Proposed 更新为 D43 Accepted 后的状态；补充 A-01/A-02/A-04/A-05/A-06/A-07/A-09 用例 |
| `docs/decisions.md` | **不改状态**；如需新增，只加 Proposed 决策（失效、请求 no-store、编码 allowlist） |
| `docs/config-reference.md` | 说明环境变量空值语义；说明 PROBE 在 v1 的行为；说明 `allow_cookie_public` 在 JSON/YAML 的一致性 |
| `docs/README.md` | 更新决策范围为 D1-D44；更新未提交架构审查与参考源码的状态 |
| `references/README.md` | 删除或修正不可验证的 commit 声明 |

---

## 十一、下一阶段实施建议

只列真正必要的下一步：

1. **T1b：配置来源收敛**。把 `FromEnv`、独立 YAML、JSON 规则统一到 `ConfigLayer` + 前置严格校验；CLI/主配置接线可另行安排。验收：D43-LAYER-004 与 CFG-GATE 端到端测试。
2. **D42b 纯函数 + 表驱动测试**：AE 规范化、响应 CE 可接受性、CL 一致性。先不接线。
3. **Key + 请求准入 + 变体查找**：在写存储前先证明“给定请求能找到正确变体”。
4. **最小 Store + FlightGroup**：只实现一次写入/读取/租约/原子提交，配故障注入；不要先做 64 分片或后台刷新。
5. **HIT 回放接入测试**：用真实 `httptest` 与真实 `WriteRespHeaders` 路径验证 CL、hop-by-hop、204、HEAD。

不建议现在做：PROBE、EDF、Admin、Prometheus 全量指标、磁盘 LRU 之外的淘汰策略。

---

## 十二、审计可信度与未决问题

**已证实（代码/命令/上游源码）**
- 缓存关闭时透传同一请求指针且无决策日志（单元测试）。
- `newHTTPTransport` 未禁用自动压缩。
- `httpService.RoundTrip` 原地改写请求 URL/Host。
- `WriteRespHeaders` 只读 Header，不读 `ContentLength`。
- 当前门禁：文件规模 0 warning、补丁边界 OK、`cache` 测试通过、覆盖率 77.5%、race/vet 通过。
- `cache_key_hash` 与实际对象键不同。

**有证据支持的设计建议**
- 变体反查索引、请求 `no-store`、非安全方法失效、304/204 细节、FlightGroup context、D43 收敛。

**仍需实验验证**
- `X-Forwarded-Proto` 在真实 Edge 下是否可被客户端伪造。
- 变体索引在 1000+ 对象下的查找成本。
- 磁盘满/慢盘时 tee 对客户端延迟的影响。

**需要维护者作出产品或架构选择**
- v1 是否包含非安全方法失效、请求 `no-cache`、编码 allowlist。
- PROBE 配置在 v1 是拒绝还是 warning。
- 是否将 `references` 的 commit 声明改为可验证形式。

**因资料缺失而无法判断**
- 参考项目（Nginx/Varnish/Caddy/Souin）的函数级对照：本次未执行，不能据此下源码级结论。
- 完整 `verify.sh`、上游全量测试、GoToSocial E2E、性能数据：未执行。

**总体可信度**：本报告对现有代码与上游接入点的结论有直接证据；对尚未实现的缓存数据路径，结论属于设计审查，需在实现后用测试与实验验证。
