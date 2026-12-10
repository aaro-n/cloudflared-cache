# PD-15 / U7 / AR-14：X-Forwarded-Proto 信任边界——只读证据审查与决策记录（已裁决：D50）

- 日期：2026-12-11
- 状态：**审查记录 + 决策记录（已裁决）。** 维护者选择 C1；D50 已于 2026-12-11 Accepted，D16 已 Superseded，PD-15 已 accepted。ADR 详细草案见 `docs/review/pd15-adr-proposal.md`；正式记录见 `docs/decisions.md` D50。
- 范围：只读核对登记册、证据、假设、ADR、需求、architecture/security 与 `.build/2026.12.0` 中已组装的上游代码。
- 不做：修改 `cache/` 生产代码或测试；开放缓存查找或 HIT。决策状态迁移已记录在 `decision-register.md`/`decisions.md`（D50）。
- 关联：`decision-register.md` PD-15、`findings.md` F-046、`evidence.md` E-001、`assumptions.md` A-01、`decisions.md` D16、`requirements.md` CACHE-002、`architecture.md` §5、`security.md` §2.2、`architecture-review/03-cloudflared-integration.md` U7、`architecture-review/04-findings-and-actions.md` AR-14。

## 0. 结论摘要

1. **代码级事实（可证明）**：cloudflared 在当前接入点不会剥离或覆盖客户端提供的 `X-Forwarded-Proto`；缓存拿到的是入站请求的克隆，Header 原样保留。缓存因此可能在 XFP 为单个合法值时采用客户端提供的 `http`/`https` 作为 Base Key 的 scheme。
2. **代码级事实（可证明）**：`X-Forwarded-Proto` 不是 ingress 规则匹配维度；origin 的 scheme 来自 ingress 规则 `service` 配置，与 eyeball 的 http/https 无关。因此 scheme 在本架构中**不是**区分资源内容所必需的键维度。
3. **证据缺口（未证明）**：Cloudflare Edge 是否覆盖/剥离客户端 XFP，仓库内没有证据；`E-001` 仍为 `planned`，`A-01` 仍为 `unverified`。
4. **硬阻塞成立**：在信任边界确定前，Base Key 的 scheme 仍可能受客户端控制。按既有约束，**不开放缓存查找/HIT**。
5. **已裁决（D50，2026-12-11）**：维护者选择 **C1**——固定 scheme 字面量，`URL.Scheme` 只做有效性检查（空值允许，非空非 http/https 旁路），XFP 完全不参与准入/Key。新 ADR 以 D50 取代 D16；PD-15 已 `accepted`；E-001 降为信息性证据，A-01 retired。实现仍待独立里程碑，HIT 保持关闭。

## 1. 权威来源与当前状态

| 对象 | 位置 | 状态/内容 | 对本文的含义 |
| --- | --- | --- | --- |
| PD-15 | `decision-register.md` §3 | `accepted / not-required / n/a`；`gate: gate-0 [potential-supersede]`；`recommendation: fixed-scheme-token-C1` | 已裁决（2026-12-11） |
| PD-15 约束 | 同上 | D50 取代 D16，已同步 architecture/security/tests | 固定 scheme 方案已通过新 ADR 记录 |
| F-046 | `findings.md` §5 | `Adjudicated` | 已裁决 |
| E-001 | `evidence.md` | `status: planned`、`result: null` | 未执行；保留为信息性证据 |
| A-01 | `assumptions.md` | `retired`：“Edge 覆盖或剥离客户端 XFP” | D50 不再依赖 |
| D16 | `decisions.md` §1 | Superseded by D50 | 已由 D50 取代 |
| CACHE-002 | `requirements.md` §4.1 | 键包含 scheme/host/path/query | 固定 scheme 需要解释为“仍包含 scheme 维度，但取值不来自请求” |
| architecture §5 | `architecture.md` | D50 固定 scheme token、`keyDefaultPort=443`、URL.Scheme 仅有效性检查 | 已同步 |
| security §2.2 | `security.md` | D50 固定 token；XFP 不参与身份；H1 部署限制 | 已同步 |

## 2. 代码级证据（只读，基于 `.build/2026.12.0`）

> 仓库不保存上游代码。以下行号来自组装目录 `.build/2026.12.0`（上游 `2026.12.0` + `patches/`），仅用于本次只读核对。

### 2.1 缓存接入点保留入站 Header

- `patches/0001-proxy.patch`：`proxyHTTPRequest` 调用由 `httpService.RoundTrip(roundTripReq)` 改为 `p.roundTrip(httpService, roundTripReq)`；`roundTrip` 再转交 `p.cacheEngine.RoundTrip(req, origin)`。
- `proxy/proxy.go`：`roundTripReq := tr.Clone(ctx)`（约 L264），随后只设置 `Connection`/Upgrade/User-Agent 等字段，**没有**删除或改写 `X-Forwarded-Proto`。
- 结论：进入 `cache.Engine.RoundTrip` 的请求是入站请求的克隆，客户端自带的 XFP 若到达 cloudflared，就会到达缓存入口。

### 2.2 cloudflared 不剥离/覆盖 XFP

- `ingress/origin_proxy.go` `httpService.RoundTrip`（约 L35–L59）只改写 `req.URL.Host` 与 `req.URL.Scheme` 为 origin 目标，并按配置处理 `X-Forwarded-Host`；**未修改 XFP**。
- 上游测试 `ingress/origin_proxy_test.go` `TestHTTPServiceUsesIngressRuleScheme`（约 L149–L186）让 origin 回显收到的 XFP，并以 `https`、`http`、`dne` 三个值请求，断言 origin 收到的是客户端原值。这证明 cloudflared 自身不做 XFP 规范化。

### 2.3 入站 `URL.Scheme` 的来源与回退

- `connection/http2.go`：入站请求由 `http2.Server.ServeConn` 处理（约 L86）；`ServeHTTP` 先调用 `handleMissingRequestParts`（约 L107）。
- `handleMissingRequestParts`（约 L395–L405）：TypeHTTP 且 `len(r.URL.Scheme)==0` 时把 scheme 填成 `"http"`。
- `connection/quic_connection.go`：QUIC 路径由 `buildHTTPRequest` 用 `http.NewRequestWithContext(ctx, method, dest, body)` 构造请求（约 L367）；`dest` 可以是相对路径（上游集成测试 `TestServeUDPSession` 使用 `"/second-request"`），此时 `req.URL.Scheme` 为空，且该路径没有 `handleMissingRequestParts` 等价步骤。请求随后经 `ProxyHTTP` → `proxyHTTPRequest` → `Engine.RoundTrip`。
- 因此缓存入口的 `req.URL.Scheme` 可能来自 HTTP/2 `:scheme` 伪头、cloudflared 的 `"http"` 回退，或 QUIC 相对目标导致的空值；**不能假定它等于 eyeball 的真实协议，也不能把空值视为非法**。
- 缓存自身的 `effectiveScheme` 在缺失时回退 `"https"`（`cache/key.go` 约 L170–L181），与连接层的 `"http"` 回退**不一致**。这是现存的第二处不确定性。

### 2.4 origin 选择与 scheme 无关

- `proxy/proxy.go`：ingress 匹配调用 `p.ingressRules.FindMatchingRule(req.Host, req.URL)`（约 L150）。
- `ingress/ingress.go`：`FindMatchingRule(hostname string, requestURL *url.URL)`（L42）；`ingress/rule.go` `Matches` 只比较 hostname 与 path。
- origin 的 scheme 由规则 `service` URL 决定（`httpService.url.Scheme`），在 `origin.RoundTrip` 时才写入请求。
- 结论：对同一 host/path，eyeball 使用 http 还是 https **不会改变 origin 内容**；scheme 不是区分本架构资源内容的必需维度。

### 2.5 当前缓存键实现

- `cache/key.go`：`baseKeyForTarget` 把 `scheme` 写入哈希（约 L138）；`effectiveScheme`（约 L150–L181）优先级为：单个合法 XFP → `URL.Scheme` → `"https"`。
- XFP 的保守规则已存在：多值、空值、含逗号、非 `http`/`https` 一律 `errKeyInvalidForwarded`；`policy.go` 将其映射为 `invalid_forwarded_proto` 并旁路。
- 缺口：**单个合法客户端值**仍被接受并进入键，因此 scheme 分区仍可由客户端选择。

## 3. 证据缺口：E-001 尚未执行

`E-001`（Edge 对 XFP 的处理）仍为 `planned`，需要真实 Cloudflare 隧道/主机名才能验证，当前只读环境无法执行。其判定标准（`evidence.md`）：

> 若 Edge 不覆盖/不剥离客户端 XFP，则 A-01 被否定，D16 存在 Key 污染风险。

本轮未执行 E-001，原因：需要真实 Edge/测试主机与网络凭据；本文不伪造证据。E-001 的设计见 §7。

## 4. 威胁分析

| 编号 | 威胁 | 前提 | 影响 | 说明 |
| --- | --- | --- | --- | --- |
| X1 | scheme 分区注入/碎片化 | 客户端 XFP 到达缓存且 Edge 不覆盖 | 攻击者可用 `http`/`https` 选择不同 scheme 分区，制造重复对象、绕过预期分区、放大存储 | 需要 E-001 确认前提 |
| X2 | scheme 不一致导致命中率/键漂移 | `URL.Scheme` 随连接/伪头变化 | 同一资源被写入多个键；重启或传输变化后命中率下降 | 与 XFP 无关，源于回退不一致 |
| X3 | 跨用户污染 | 合法请求也落入客户端可选的分区 | 若合法用户与攻击者共享同一 scheme 分区，则回到一般缓存投毒面 | 不是 XFP 独有的跨分区读取 |
| X4 | 协议语义混淆 | 下游/源站对 http 与 https 采取不同安全策略 | 缓存复用可能绕过 scheme 级策略（如 HSTS/重定向） | 本架构 origin 由 ingress 决定，风险较低，但应在文档声明 |

**关键判断**：X1/X2 的根因不是“scheme 需要进入键”，而是“scheme 的**取值**来自不可信或不确定的来源”。由于 origin 内容与 eyeball scheme 无关（§2.4），确定性固定 scheme 可同时消除 X1/X2，而不引入正确性损失。

## 5. 决策选项

| 选项 | 内容 | 优点 | 缺点/前置 | 是否需 E-001 |
| --- | --- | --- | --- | --- |
| A（维持 D16） | XFP > URL.Scheme > https（现状） | 不改 Accepted 决策 | scheme 仍受客户端控制；X1 未消除 | **是**，且未完成前不得开放 HIT |
| B（改用传输信号） | 忽略 XFP；仅用 `req.URL.Scheme`（单个 `http`/`https`，否则旁路） | 移除客户端直接控制；仍保留 scheme 分区 | `URL.Scheme` 可能来自 `:scheme` 或 `"http"` 回退，仍可能不一致（X2）；需要证明 `:scheme` 稳定 | 部分（需确认 `:scheme` 行为） |
| C（固定 scheme 字面量，推荐） | Base Key 仍含 scheme 字段，但恒为固定字面量（如 `"https"`）；不使用 XFP/URL.Scheme 决定身份 | 确定性、无客户端控制、消除 X1/X2；与“origin 与 eyeball scheme 无关”一致 | 需新 Proposed ADR 取代 D16；http/https eyeball 共享缓存，需文档声明部署约束 | **否**（E-001 降为信息性） |
| D（有 XFP 即旁路，过渡） | 忽略 XFP 值；只要请求带 XFP 就旁路 | 最保守，攻击者只能触发自身旁路 | 若 Edge 注入 XFP，则全部旁路；不可长期使用 | 是（否则无法判断可用性） |

### 5.1 关键权衡

- **A** 是当前 Accepted 基线，但在 E-001 完成前不能开放 HIT；这会持续阻塞 T4 之后的实际缓存。
- **B** 比 A 安全，但仍把“scheme 是否稳定”寄托在连接层行为上；若 `:scheme` 缺失，所有请求变成 `"http"`，虽一致但语义依赖实现细节。
- **C** 最符合“安全原则优先于命中率”：把不可信输入从身份中移除，并把“同一 host/path 不按 eyeball scheme 区分内容”作为 v1 明确假设写入文档。该假设由 §2.4 的 ingress/origin 结构支持。
- **D** 只适合作为开放 HIT 前的临时保护；不建议作为长期方案。

## 6. 决策方案（D50 Accepted）

维护者已选择 **C1**，新 ADR 以 **D50** 取代 D16；PD-15 已 `accepted`（2026-12-11）。方案 C1 的完整详细记录见 `docs/review/pd15-adr-proposal.md`；正式决策见 `docs/decisions.md` D50。

```text
ADR（D50，Accepted）— v1 缓存身份不从请求派生 scheme

背景：
- X-Forwarded-Proto 可被客户端提供，Edge 是否覆盖/剥离未证明（E-001/A-01）。
- 入站 URL.Scheme 可能来自 :scheme 或连接层 "http" 回退，且与缓存层 "https" 回退不一致。
- cloudflared 的 origin 由 ingress 规则（hostname/path → service URL）选择，
  eyeball 的 http/https 不改变 origin 内容。

决策：
1. v1 Base Key 的 scheme 字段使用固定字面量，不读取 X-Forwarded-Proto、
   也不读取 req.URL.Scheme 决定身份。
2. 不因 XFP 的存在而旁路；XFP 值不参与准入、键或变体。
3. 部署约束：同一 host/path 不得对 http 与 https 提供不同内容；
   若需要 scheme 区分，必须为该 host 禁用缓存或使用不同 hostname。
4. 记录限制：本决策有意不区分 eyeball 的 http/https 缓存分区。

后果：
- 消除客户端控制 scheme 的键污染/碎片化面。
- E-001 不再是否决本方案的前置证据；仍可作为信息性证据记录 Edge 行为。
- 需要同步 architecture §5、security §2.2、testing、decisions 与新 ADR。
- `baseKeyVersion` 提升为 `v2`；端口默认值使用独立常量 `keyDefaultPort = "443"`，不传入 token。
```

### 6.1 与既有约束的一致性

- 已由 D50 正式 supersede D16，并同步 architecture/security/testing/decisions 与登记册。
- 不改变 CACHE-002 的“键包含 scheme”字面要求：scheme 仍是键的一部分，只是取值固定且不可由请求控制。
- 不开放 HIT：无论选择哪个选项，在决策批准与实现验证前，HIT 保持关闭。
- 不新增生产日志、不改采样器、不修改上游补丁。

### 6.2 若维护者更倾向 B

若维护者希望保留 scheme 分区，建议采用 B 并补充：

- 明确 `req.URL.Scheme` 的唯一来源（优先 `:scheme`），并证明其在 HTTP/2/QUIC 路径上的稳定性；
- 统一 cloudflared `"http"` 回退与缓存层的处理，避免 X2；
- 仍禁止 XFP 参与身份；
- E-001 仍应执行或明确接受缺口。

## 7. E-001 实验设计（只读设计，本轮未执行）

若维护者要求先取得 Edge 证据，可按以下方案执行；不得使用生产域名或真实用户流量。

| 项 | 设计 |
| --- | --- |
| 环境 | 专用测试主机名 + 测试隧道；origin 为 echo 服务，回显 `r.URL.Scheme`、`X-Forwarded-Proto` 及全部入站头 |
| 用例 | 客户端发送 `X-Forwarded-Proto`：缺失、`http`、`https`、`ftp`、空值、多值/重复、混合大小写；分别经 http 与 https 入口 |
| 观测 | origin 实际收到的 XFP 是否被覆盖/剥离/原样转发；`r.URL.Scheme` 的实际值 |
| 判定 | 若始终被覆盖为 eyeball scheme → A-01 成立；若原样转发/可伪造 → A-01 否定，D16 存在污染风险 |
| 安全 | 仅测试主机；不采集真实 query/Cookie/Authorization；结果只记录头形状与值 |
| 产物 | 更新 `evidence.md` E-001 的 `result`/`conclusion`；不自动修改 PD-15 状态 |

## 8. Gate 0 状态汇总

| 项 | 结论 |
| --- | --- |
| PD-15 | `accepted`（2026-12-11）；evidence_status `not-required` |
| `evidence` gate | 已从 gate reasons 移除；E-001 保留为信息性记录 |
| `potential-supersede` | 已解决：D50 Accepted，D16 Superseded |
| A-01 | `retired` |
| F-046 | `Adjudicated` |
| D16 | Superseded by D50 |
| HIT | 保持关闭 |
| Base Key | D50 已固定 scheme 处理；实现待独立里程碑 |

## 9. 本文件不改变的内容

- 本文件不修改 `cache/` 生产代码、测试或 `Engine`；决策状态已在 `decision-register.md`/`decisions.md` 记录。
- 不开放缓存查找/HIT；实现待独立里程碑。
- T3d 的时钟采样与饱和处理已按 `docs/review/t3d-independent-review.md` 修复并记录，本轮不再改动。
- T3a/T3c 对空 Trailer map 的语义差异仍是独立事项，本文不处理，也不静默修改 T3a。

## 10. 执行状态

| 顺序 | 工作 | 状态 |
| --- | --- | --- |
| 1 | 只读复核本文与登记册/证据一致性 | 已完成 |
| 2 | 维护者选择 C1 | 已完成（2026-12-11） |
| 3 | 起草 Proposed ADR 并同步文档 | 已完成（D50 Accepted） |
| 4 | 独立只读审查 ADR 与文档同步 | 已完成（`d50-docs-consistency-review.md`） |
| 5 | 实现键变更与测试（独立里程碑） | 未开始；HIT 保持关闭 |
| 6 | T4 存储；E-001 可选执行 | 未开始 |

当前不做：打开缓存查找、开始 T4 存储、把 D50 实现描述为已完成。

## 11. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版：PD-15/U7/AR-14 只读证据审查；记录代码级事实、E-001 缺口、四种决策选项与推荐方案 C（Proposed，未裁决） |
| 2026-12-11 | 维护者批准 C1；D50 Accepted，D16 Superseded，PD-15 accepted；E-001 降为信息性，A-01 retired，F-046 Adjudicated；实现待独立里程碑 |
