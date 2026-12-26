# 统一问题台账（Findings Ledger）

- 建立日期：2026-12-08
- 项目基线：`main` / HEAD `4f6a1c996c1e867353a22720604fc56baa918c22`；上游 `2026.3.0` / `d2a87e9b93456ad7f82417400f4209d513668487`
- 输入：`docs/audits/` 下 5 份原始报告；`docs/architecture-review/` 既有只读审查；当前代码、文档与 RFC
- 性质：**问题台账，不是需求、不是 ADR、不是实施授权。** 裁决依据见 `adjudication.md`；未决事项见 `pending-decisions.md`；实施顺序见 `implementation-order.md`
- 原则：一个独立问题一个 ID；保留全部来源编号；不因描述相似而强行合并；所有条目可追溯到原始报告或具体代码/规范证据

**当前统计（2026-12-11）**：76 项。优先级 P0 23 / P1 20 / P2 22 / P3 11；状态 `Verified` 39 / `Adjudicated` 21 / `Specified` 1 / `Deferred` 9 / `Needs-Evidence` 6。无 `Implemented`/`Accepted` 项——缓存数据路径尚未实现或尚未独立验收。

## 1. 口径

### 1.1 优先级

| 级别 | 定义 |
| --- | --- |
| P0 | v1 声明范围内的 RFC MUST/MUST NOT，或实现这些 MUST 不可绕过的结构性前置（如 Vary 查找模型）。进入对应实现阶段前必须先有失败测试与冻结契约 |
| P1 | RFC SHOULD、项目策略（D）、cloudflared 实现约束（E）、非 MUST 的正确性/一致性缺口 |
| P2 | 健壮性、安全加固、未验证风险、可维护性；可在核心闭环后处理 |
| P3 | RFC MAY/可选增强、文档/命名/低风险改进，或明确 Deferred |

> P0 不代表“已经发生线上故障”。当前缓存数据路径仍是透传骨架，绝大多数协议项是**设计缺口/待办**，不是运行时缺陷。

### 1.2 状态机

| 状态 | 含义 |
| --- | --- |
| `Verified` | 证据已核实，问题成立；尚未形成最终实施裁决 |
| `Adjudicated` | 已裁决（可能仍待维护者批准某个方案选择） |
| `Specified` | 已写入 Accepted ADR/正式规范，剩余为实现 |
| `Implemented` | 代码已实现，尚未独立验收 |
| `Accepted` | 独立测试/复审通过 |
| `Rejected` | 审计结论不成立，或已被证据/规范推翻 |
| `Deferred` | 确认存在，但明确不在 v1 处理 |
| `Needs-Evidence` | 缺少实验/外部数据，暂不能裁决 |
| `Superseded` | 已被新的裁决/设计取代 |

### 1.3 分类标记

`A` = RFC MUST/MUST NOT；`B` = RFC SHOULD/SHOULD NOT；`C` = RFC MAY；`D` = 项目主动策略（可更严格）；`E` = cloudflared 版本特定实现约束；`F` = 尚未证实的推测。审计报告中的分级不直接等同于本台账优先级。

---

## 2. 过程、证据与文档真值

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-001 | P1 | 文档真值 | 多份现行文档仍把 D42/D43/D44 写成 Proposed/待确认，且 `architecture.md` §5.1 仍写旧 AE 规范化（按 token 排序），与 D42b 冲突。证据：`README.md` L116-118、`docs/architecture.md` L206、`docs/implementation-plan.md` L329、`docs/schedule.md` L116、`docs/phase0-recon.md` L120、`docs/testing.md` §3.12、`docs/decisions.md` L295/L320/L322/L361、`docs/gotosocial.md` 的“默认返回 304”表述 | dsf H-01/M-23/L-15；kimi AUD-M07；sub A-19/A-20/A-21/A-22；dp 第五节 | Verified | 阶段 A 一次性修订；`decisions.md` 为唯一状态源；不得改变 Accepted 状态本身。见 ADJ-15 | 状态词扫描无矛盾；D1-D44 编号一致；AE/Vary/304 表述与 D42b/D44 一致；链接有效 |
| F-002 | P1 | 过程/验证 | 验证记录未绑定 commit、未从干净副本重跑；`docs/verification.md` 描述的是历史会话，不能证明当前 HEAD。`docs/review/baseline-verification.md` 本次虽在既有 `.build` 跑通 build/test/race/vet，但未做干净组装 | dsf H-12；errata E-08/MD-13；dsf L-05 | Verified | 用仓库外临时 worktree/副本检出目标 commit，跑组装/构建/测试/race/vet/门禁，记录 commit、命令、退出码、关键输出；不污染审计对象。见 ADJ-14 | `verification.md` 绑定明确 commit；干净副本可复现；`.build` 可重建 |
| F-003 | P0 | 测试方法 | 当前测试只覆盖配置解析/校验和透传骨架，没有 HIT/MISS/Vary/304/unsafe invalidation/no-store 等可证伪协议测试；覆盖率 77.5% 不是协议正确性证明 | dsf H-16；errata E-07；kimi AUD-H09；sub 第七节 | Verified | 阶段 A/B 先建测试矩阵（场景、输入、观察点、需求编号、已有/目标），每个功能实现前补失败测试；未实现项标 N/A/Deferred，不标通过。见 ADJ-14 | 矩阵存在且每行有需求编号；阶段 C/D 的 P0 项均有先失败后通过的测试记录 |
| F-004 | P2 | 证据/文档 | 参考项目 commit 不可验证（`references/*` 无 `.git`）；Nginx 日期与 README 不一致；参考源码不在 CI，审查记录不可在 CI 复现 | dsf L-01/L-14；sub A-18；kimi AUD-L02 | Adjudicated | 记录同步脚本、日期与可验证校验和；不得把 commit 声明当作供应链保证；保持参考目录不参与构建 | `references/README.md` 日期/来源准确；同步方式可复现或明确标注“仅本地参考” |
| F-005 | P3 | 命名 | `representation:"wire"` 易被误解为 TCP 原始字节；D42b 已解释为 Transport 交付字节 | kimi AUD-L03 | Adjudicated | 保留名称时在 schema 注释固定含义，或改名为 `transport_body`/`origin_delivered`；不得改变存储语义 | schema/字段注释无歧义；实现者不会据此重算 CE/ETag/Range |
| F-006 | P3 | 工程约束 | `check-patch-boundary.sh` 的 ALLOW 包含当前未使用文件，属无害但可收紧 | dsf L-06 | Deferred | 等补丁 0002/CLI 接线时再收紧；当前不改 | 白名单与实际补丁一致，无未使用项 |
| F-007 | P3 | 审查材料 | `docs/architecture-review/` 未跟踪，不能作为已批准设计依据；其结论与本次审计有重叠 | kimi Informational；sub Informational | Adjudicated | 保持只读审查记录地位；正式结论只进 `docs/decisions.md`/`docs/review/`；不把该目录当需求 | 文档引用明确其为审查记录；不出现“架构审查已批准”的表述 |

---

## 3. 变体与表示协商（Vary / Accept-Encoding）

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-010 | P0 | 架构缺口 | 对象键为 baseKey 与 variantHash 拼接，但没有 baseKey→候选变体/Vary 名称的索引、候选上限、Vary 变化处理；请求到达时不知道响应曾用哪些 Vary 头，无法计算 variantHash，退化为猜测或全盘扫描。证据：`docs/architecture.md` §5.1/§8.1 | dsf H-02；sub A-01；kimi AUD-H01；architecture-review AR-02；errata E-03/MD-01 | Adjudicated | §4.1 的匹配是 A；候选索引结构是 D，非 RFC MUST。v1 可选：完整索引，或收窄为 AE-only + 其他 Vary 旁路。范围待 PD-01。见 ADJ-06 | 同 baseKey 可存多个变体；查找不使用无界扫描；Vary 名称变化/304/重启后仍正确；候选上限有测试；或 AE-only 下其他 Vary 整体不存不命中 |
| F-011 | P0 | 协议/设计 | Vary 提名请求头的 absent 与显式空值未区分；`architecture.md` §5.1 用“缺失用空标记”，违反 RFC 9111 §4.1“absent 只能匹配 absent”；逐头规范化未定义，旧 AE“按 token 排序”与 D42b 冲突 | dsf H-03；sub A-09；architecture-review AR-01；errata E-03；dp A4 | Verified | A：absent 与空值不同标记；`Vary:*` 必失败；仅对 D42b 已定义头做规范化，其他头保留原值/去 OWS；存储与查找使用同一支持范围。见 ADJ-06 | `TestVaryAbsentVsEmpty`、`TestVaryMultiLineAndCase`、`TestVaryStarNeverStored`；多行/重复/大小写按字段语义处理 |
| F-012 | P0 | 协议/契约 | 多行 `Accept-Encoding` 首值为空（如 `["", "identity"]`）时，Go Transport 会追加 `gzip` 并透明解压；若按后续 `identity` 建 Key，会把解压表示错误归入 identity 变体。D42b 未明确“字段行数”约束 | kimi AUD-H02；dsf D42a 缺口/errata 第六节 | Needs-Evidence | 该行为来自审计探针，本审计未重跑。建议 v1 只接受恰好一个非空 AE 字段行，其他 BYPASS；需真实 Transport 断言固化。范围待 PD-13。见 ADJ-06 | 多行/首空/重复字段行的真实 Transport 测试；Key 与实际源站协商一致；不兼容输入一律 BYPASS |
| F-013 | P1 | 契约/实现策略 | D42b 要求 CE 可接受性为独立纯函数、固定支持范围、未知编码 BYPASS；但未列出 v1 具体允许的 CE，q 规范形式、wildcard 具体性、隐式 AE 与 `Vary: Accept-Encoding` 去重未完全定义 | dsf M-19；dp C6；errata MD-02/MD-03 | Adjudicated | D42 已定：固定内部支持范围（非用户可配置 allowlist），未知编码 BYPASS 属 D；q 值保留、不集合归并；隐性 AE 与显式 Vary 去重。具体集合待 PD-02。见 ADJ-09 | 表驱动覆盖 identity/gzip/其他已知/未知 token/wildcard/q=0/重复冲突；存储 Key 与 HIT 二次校验使用同一函数 |
| F-014 | P1 | 实验/验收 | D42b 第二层实验（MISS 存储表示、HIT 回放给不同 AE 客户端、不兼容客户端处理）尚未执行；契约文字已定但无实测证据 | dsf 12.3；dp 第六节 E | Needs-Evidence | 按 D42b 五项契约做真实 httptest + Transport 实验；失败按 MISS 回源；不得只凭契约文字宣称通过。见 ADJ-09 | 实验记录覆盖五契约；不兼容客户端旁路/回源；存储 Body 与 CE/CL 一致 |
| F-015 | P1 | 产品实验 | Edge→cloudflared 入站 `Accept-Encoding` 分布未测量；若 Edge 剥离/改写为空，绝大多数请求按 D42b 旁路，缓存收益可能接近 0 | dsf H-13；errata E-09/MD-14 | Needs-Evidence | 在 `ProxyHTTP` 入口做脱敏分类观测（缺失/空/合法/非法、q 分布、多行、重复），只记分类计数，不记原值；先测量再决定是否调整缺失 AE 策略。见 ADJ-17 | 有可复现的分布报告；基于数据决定是否维持 D42b 或提出新决策；不以猜测替代实测 |
| F-104 | P1 | 实现/输入边界 | 服务端 Go `net/http` 将 `Host` 提升到 `Request.Host` 并从 `Request.Header` 移除；响应 `Vary: Host` 是合法维度，但 T2a 的 `variantKeyFor` 只查 `http.Header`，可能把 Host 当作 missing，导致不同 Host 共享变体。证据：`pd01-adjudication-proposal.md` §2.1；`cache/vary.go` 的 `headerField` | PD-01 草案 R1 复审（2026-12-09） | Verified | **Open。** 未获批准的 Host 取值路径与 Key 归属裁决前，遇到 `Vary: Host` 必须在候选查找前 BYPASS，不得按缺失字段参与 Hash；不得通过 Base Key 隐含解决。见 `pd01-adjudication-proposal.md` §2.1 | 有批准的 Host 取值路径与 Key 归属；有 BYPASS/回归测试；独立复审通过 |

---

## 4. 请求准入、不安全方法与再验证

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-020 | P0 | 协议 | 未实现 RFC 9111 §4.4：非安全方法收到 2xx/3xx 后未失效目标 URI；现有 `CACHE-001` 只写“其他方法旁路”，`architecture.md` §17 无失效路径。所有方法都经过 `p.roundTrip`→`Engine.RoundTrip`，引擎必然看到 unsafe 方法 | dsf H-04；sub A-02；kimi AUD-H03；architecture-review AR-03；errata E-02；dp C5/A5；MD-06 | Verified | A：目标 URI MUST 失效，且覆盖该 URI 下全部 Vary 变体；非错误=2xx/3xx；跨源 MUST NOT；同源 `Location`/`Content-Location` 是 MAY，是否实现待 PD-06；失效必须 bump generation，使在途提交放弃。见 ADJ-07 | POST/PUT/DELETE 2xx/3xx 后 GET 不命中；4xx/5xx 不失效；跨源 Location 不失效；同源变体全部失效；在途 MISS 不复活 |
| F-021 | P0 | 协议/策略 | 请求 `Cache-Control: no-store` 未在请求准入检查；MISS 响应可能落盘或参与共享填充。RFC 9111 §5.2.1.5 的 MUST 是“不存储该请求及其响应”，并明确保留“已有缓存响应可满足当前请求”；请求指令整体是 advisory | dsf H-05；sub A-03；kimi AUD-H04；architecture-review AR-06；errata E-01；dp C1/N3；MD-05 | Adjudicated | 建议 v1 实现写侧 MUST（不新建、不用 304 更新已有对象、不参与共享填充）；读旁路是 D，不是 RFC MUST。写侧是否实现、读侧是否旁路统一由 PD-05 批准。审计中“读写均旁路是 RFC MUST”的结论被驳回。见 ADJ-02 | `TestRequestNoStoreDoesNotStore`（写侧 MUST）与 `TestRequestNoStoreReadBypassPolicy`（项目策略）分开；304 更新路径也拒绝写入 |
| F-022 | P3 | 协议/范围 | 请求 `no-cache`、`max-age`、`max-stale`、`min-fresh`、`only-if-cached` 未定义；请求指令整体是 advisory（§5.2.1，RFC 原文 "They are advisory; caches MAY implement them"），若实现须按 §5.2.1.4 语义执行（未验证不得复用） | dsf M-08；sub A-03/A-25；architecture-review AR-18；dp N5 | Partially-Verified | 2026-12-25 起实现请求 no-cache（advisory 指令，v1 选择按语义执行）：跳过新鲜 HIT 路径，复用 T7 同步条件再验证（ETag 优先，LM 次之，无 validator 则无条件 MISS）；max-age/max-stale/min-fresh/only-if-cached 仍不支持并在标准差异表文档化。见 ADJ-08 | `TestF022RequestNoCacheForcesRevalidation`/`Combinations`/`EdgeMatrix`（cache/f022_request_no_cache_test.go）；其余请求指令范围已写入 architecture.md §6.1 与 feature-status 标准差异表 |
| F-023 | P1 | 生命周期 | 缓存关闭窗口无失效簿记；重启后 STORE-004 恢复的旧对象可能包含关闭期间已被源站 invalidate 的内容。D32 规定配置变更需重启，LIFE-001 规定关闭时零 lookup/写入 | dp A6 | Adjudicated | 不改 STORE-004/LIFE-001；三个候选：a 启动清理全部旧对象、b 关闭期最小追踪、c 恢复对象一律先验证/视为 stale。建议 c，待 PD-11。见 ADJ-07 | 选定方案写入文档；重启恢复测试证明不会直接命中无法证明有效的旧对象；不违背 LIFE-001 |
| F-024 | P1 | 协议/解析策略 | 未知 `Cache-Control` 指令与非法/重复冲突被混为“保守旁路”。RFC 9111 §5.2.3 要求 MUST ignore unrecognized directives；非法语法/重复冲突的旁路是项目策略 | errata E-13；dsf M-19 | Adjudicated | 解析器分三类：可识别且可安全解释→应用；未知但语法合法→忽略，不影响已知指令；语法非法/重复冲突/参数无法确定→保守旁路（D）。见 ADJ-08 | 未知指令不影响已知指令；非法语法旁路；重复冲突旁路；三者分别有测试 |
| F-025 | P1 | 上游兼容性 | 响应 `Cache-Control: no-transform` 与 Go Transport 自动 gzip/透明解压的关系未审查。RFC 9111 §5.2.2.6 要求中间件不得转换响应表示；`ingress/origin_service.go` 未设 `DisableCompression`，缺失 AE 时 Transport 会补 gzip 并解压。缓存层自身不重编码，但整条代理链可能已转换 | sub A-24；errata E-14/MD-17 | Needs-Evidence | 区分“缓存层主动转换”与“Transport 已转换”；先做显式/缺失 AE、GET/HEAD、Range、源站 gzip/identity 的可重复实验；未获批准不得设置 `DisableCompression`（会扩大补丁边界）。见 ADJ-08 | 实验矩阵有记录；响应 no-cache/no-transform 的链路行为明确；不得宣称“缓存不重编码=整链符合 no-transform” |
| F-026 | P0 | 接入正确性 | 再验证/刷新若复用被 origin 原地改写的 `req`，会改变第二次源站请求的 URL/Host/Header；`ingress/origin_proxy.go` 会改写 `URL.Host/Scheme`、`Host`、`X-Forwarded-Host` 并设置 `DialTLSContext`；`proxyHTTPRequest` 还设置 `Connection`、空 UA、`Cf-Warp-Tag-*`、可能的 `TransferEncoding`/`ContentLength` | dsf H-06；sub A-05；architecture-review AR-07 | Verified | E：调用 origin 前快照 key 输入；每次 origin 调用从快照构造新请求；保留原始公网 Host/URL/Header 与 proxy 设置的字段；不保留被改写后的 URL/Host；让 `httpService.RoundTrip` 重新执行 hostHeader/SNI；后台刷新用引擎级 Context。见 ADJ-11 | `TestRevalidationRequestFidelity` 捕获第二次请求 URL/Host/Header，与首次一致；覆盖 hostHeader、matchSNI、disableChunkedEncoding、tag 头 |
| F-027 | P2 | 协议/范围 | 客户端条件请求（`If-None-Match`/`If-Modified-Since`）与缓存自发验证的关系未定义；若直接转发源站 304 给无客户端条件的请求，客户端可能没有该对象 | dsf H-07 部分；kimi AUD-H05；dsf M-29；architecture-review AR-19；MD-04 | Deferred | v1 可选择客户端条件请求整体 BYPASS，仅实现缓存自发验证；若服务客户端条件，必须按 RFC 9111 §4.3.2：无匹配/无条件的客户端返回 200+Body，条件匹配才可 304。待 PD-14。见 ADJ-03 | 文档明确 v1 策略；若 BYPASS，有透明性测试；若实现，条件/非条件/不匹配 ETag 三类测试 |
| F-028 | P2 | 协议/范围 | HEAD 200 更新/失效 GET 的 SHOULD（RFC 9111 §4.3.5，原文 "the cache SHOULD update or invalidate each of its stored GET responses"）未实现 | dsf M-29；architecture-review AR-19 | Verified（不实现） | v1 有意不实现 HEAD 更新（SHOULD 级，非 MUST）：HEAD 不读不写不修改 GET 对象；后续 GET 继续用原对象直至正常失效/再验证。已写入标准差异表（Intentionally Unsupported）。见 ADJ-03 | `TestHeadDoesNotAlterStoredGETMetadata`（cache/head_semantics_test.go）钉死不更新语义；`TestT6HeadIsNotServedFromCache`、`TestT5HeadAnd204NotWritten` 钉不读不写 |

---

## 5. 304、HIT、新鲜度与响应头

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-030 | P0 | 协议 | 304 更新前未按 RFC 9111 §4.3.4 选择存储响应：强 validator 必须匹配；弱 validator 取最近匹配；无 validator 仅限单对象且双方无；无匹配 MUST NOT 更新 | dsf H-07；sub A-06；kimi AUD-H05；errata E-04；dp N2；MD-04 | Verified | A：按三支规则选择目标；不得用不相关 304 覆盖正确对象；v1 先限定 ETag/Last-Modified 两条路径。见 ADJ-03 | `Test304StrongValidatorMatch`、`Test304WeakValidatorMatch`、`Test304NoMatchingValidatorDoesNotUpdate`；多候选/不匹配对象有测试 |
| F-031 | P0 | 协议 | 304 客户端响应形态未定义：无客户端条件时应返回 200+存储 Body；客户端条件匹配时才可 304；不能把源站 304 无条件转发 | dsf H-07；errata E-04；MD-04 | Verified | A（RFC 9111 §4.3.2 方向）：无客户端条件→200+Body；条件匹配→304；ETag 不在客户端 `If-None-Match` 列表→200。见 ADJ-03 | `Test304UnconditionalReturns200`、`Test304ConditionalReturns304`、`Test304ClientETagMismatchReturns200` |
| F-032 | P1 | 项目策略 | 304 的 `Set-Cookie`：RFC 9111 §3.2 未列为通用例外；D12“不持久化”是项目策略；“不写入存储”与“本次客户端是否收到”是两件事 | errata E-05/MD-19；dp C2 | Adjudicated | 不持久化；本次客户端按 origin 304 头处理（不得写入共享对象）为建议默认；若选择丢弃，必须在安全文档明确并测试。待 PD-04。见 ADJ-03 | `Test304SetCookieNotPersisted`；`Test304SetCookieClientPolicy` 按裁决断言转发/丢弃；不进入共享元数据 |
| F-033 | P0 | 协议 | 304 合并未按 RFC 9111 §3.2“添加/替换+例外”处理：例外包括 §3.1 不存储字段、存储响应依赖字段、接收方自动处理字段、`Content-Length`；`Content-Encoding` 属于 wire 表示依赖字段，不得随意更新；Vary 变化需重建索引；存储 Body 缺失/损坏应视为 MISS | dsf H-07；sub A-06；errata E-04；dp C2/A1；dsf M-04 | Verified | A：默认添加/替换；CL 不更新；CE/表示相关头不盲目更新；304 的 CL 发送规则另见 RFC 9110 §8.6（MAY，但须等于同请求 200 的表示长度）。见 ADJ-03 | `Test304DoesNotMergeContentLength`、`Test304DoesNotChangeWireContentEncoding`、`Test304VaryChangeReindex`、`Test304MissingBodyFallsBackToMiss` |
| F-034 | P1 | 接入契约 | HIT 响应重建不完整：`proxyHTTPRequest` 只把 `resp.Header` 交给 `WriteRespHeaders`；HTTP/2 只对 Header 中的 `content-length` 特殊处理；`shouldFlush` 无 CL 视为流式。只设 `resp.ContentLength` 客户端可能收不到 CL；`Status`/`Proto`/`Request` 未定义 | dsf H-11；sub A-04；kimi AUD-H06；architecture-review AR-08/AR-21；errata E-06；dp C3/A4 | Verified | E：非 204 HIT 在 `Header["Content-Length"]` 写存储字节数，并同步 `ContentLength`；设置 `StatusCode`/`Status`/`Proto`/`Request`；深拷贝 Header、剥离 hop-by-hop；Body Close 释放租约。不是“所有 HTTP 响应都必须有 CL”。见 ADJ-04 | `TestHITContentLengthHeader`、`TestHITBodyCloseReleasesLease`、`TestHITHopByHopStripped`；客户端实际收到 CL；Body 长度一致 |
| F-035 | P0 | 协议 | 204/1xx 可能发送 `Content-Length`；RFC 9110 §8.6 明确 1xx/204 MUST NOT 发送 CL，204 无 Body | dsf M-03；sub A-07；architecture-review AR-05；dp C3/A4 | Verified | A：204 使用 `http.NoBody`，不设 CL/TE，`ContentLength=0`；1xx 同理。见 ADJ-04 | `TestNoContentResponse`：204 MISS/HIT 均无 CL/TE/Body；1xx 不被缓存 |
| F-036 | P0 | 协议 | 无验证复用存储响应时必须生成 `Age`（RFC 9111 §4）；`requirements.md` OBS-001 把 Age 与 X-Cache 并列标“可选”是错误的；`architecture.md` §7 有公式但未写 MUST | dp C4/N1；kimi AUD-H06；dsf 标准矩阵； | Verified | A：HIT（无验证复用）必须生成 Age，值=current_age；X-Cache 仍可选；不得复用存储 Age。见 ADJ-05 | `TestHITGeneratesAge`：无验证 HIT 含正确 Age；Age 随驻留时间增长；OBS-001 措辞已修正 |
| F-037 | P0 | 协议 | Date/Expires/Age 的缺失、非法、多值、溢出与单调时钟未定义：RFC 9110 §6.6.1 无 Date 用接收时间（A）；非法 Date 可替换/视作 stale（C/B）；RFC 9111 §5.3 非法 Expires 视为过去（A）；§5.1 Age 多值取首/非法忽略（B） | dsf M-02；kimi AUD-M01；architecture-review AR-10；dp A3；MD-18 | Adjudicated | 分别定义测试：缺失 Date→接收时间并追加 Date；非法 Date→项目选定替换或 stale（待 PD-17）；非法 Expires→过去；Age 多值取首、非法忽略；用 `http.ParseTime`、单调时钟算 resident time。见 ADJ-05 | `TestDateMissingUsesReceiptTime`、`TestDateExpiresInvalid`、`TestAgeMultiValueAndInvalid`、`TestAgeSaturatingArithmetic` |
| F-038 | P0 | 协议 | `s-maxage` 未隐含 `proxy-revalidate`；`must-revalidate`/`proxy-revalidate` 过期后仍可能走 Grace stale。RFC 9111 §5.2.2.10/§5.2.2.2 | dsf M-01；kimi AUD-M01；architecture-review AR-09 | Verified | A：`s-maxage` 过期后不得 stale（隐含 proxy-revalidate）；`must-revalidate`/`proxy-revalidate` 过期后不得 stale；freshness/stale 判定统一处理，不能散落字符串检查。见 ADJ-05 | `TestSMaxAgeImpliesProxyRevalidate`、`TestMustRevalidateNoStale`；Grace 存在也不得返回 stale |
| F-039 | P0 | 协议 | 响应头存储未完整覆盖 RFC 9111 §3.1：MUST 存全量接收头（含未识别）；Proxy-Authenticate/Proxy-Authorization/Proxy-Authentication-Info 不得存（除非代理身份纳入 key）；Connection 点名字段可先删；qualified private 字段级限制；Trailer 不与 header 合并 | dp N4/A7/A2 | Verified | A：存全量头+排除代理专属；hop-by-hop 先删；当前不实现 qualified 字段级剥离时，qualified private 整条不存（保守路径）。见 ADJ-08 | 存储对象含未识别端到端头；Proxy-* 不落盘；Connection 动态字段不落盘；Trailer 不合并 |
| F-040 | P0 | 代理安全/头过滤 | 固定 hop-by-hop/代理专属清单不完整：缺 `Proxy-Connection`、`Proxy-Authentication-Info`；动态 Connection 思路正确但不能用固定清单替代 | kimi AUD-M05 | Verified | A（RFC 9110 §7.6.1）+ D：补清单；动态 Connection 点名始终过滤；保留所有未知端到端头。见 ADJ-08 | 异常头矩阵测试；`Proxy-Connection`/`Proxy-Authentication-Info` 不存储/不回放；未知端到端头保留 |
| F-041 | P1 | 协议/策略 | qualified `private="f"`/`no-cache="f"` 与 `must-understand` 未定义。RFC 9111 §5.2.2.7 对 qualified private 是 MUST NOT store listed fields；qualified no-cache 是 MAY；must-understand 要求理解状态码缓存语义 | dp A2；errata E-14；sub A-25 | Adjudicated | 保守路径：任何 `private`（含 qualified）整条不存，满足 MUST NOT；qualified no-cache 暂按无参数 no-cache（每次验证，C/项目更严格）；must-understand 需要状态码能力表，不理解的状态码不得存；待 PD-12。见 ADJ-08 | `TestPrivateQualifiedNotStored`、`TestNoCacheQualifiedTreatedAsNoCache`、`TestMustUnderstandStatusCapability` |
| F-042 | P1 | 协议/解析 | `Cache-Control` 已知指令覆盖与方向未系统化：请求指令 advisory、响应指令 MUST；缺 `must-understand`、`no-transform`、qualified 形式、`immutable`（RFC 8246，非 9111 §5.2.2）；解析器不能用逗号简单切分 | errata E-14/MD-17；sub A-25；dsf M-19 | Adjudicated | 建立“方向+指令+RFC 性质+v1 策略”矩阵；请求/响应分开解析；`immutable` 仅新鲜期跳过验证，过期仍再验证；未知指令忽略；非法/冲突旁路。见 ADJ-08 | 表驱动测试覆盖请求/响应方向、qualified、unknown、invalid、immutable fresh/expired |
| F-043 | P0 | 协议 | 响应 unqualified `no-store`/`private` 的准入未在代码中实现（骨架）；D12 的 Set-Cookie 更严格策略需与 RFC 区分 | dp P0 表；requirements CACHE-004；architecture §6.2 | Verified | A：响应 no-store 不得存；unqualified private 共享缓存不得存；Set-Cookie 不存是 D（更严格）；不得用“项目策略”替代 RFC MUST。见 ADJ-08 | `TestResponseNoStoreNotStored`、`TestPrivateNotStored`、`TestSetCookieNotStored`；401/403 等不被缓存 |
| F-044 | P2 | 安全边界 | `Location`/`Content-Location` 可能指向内部地址；未修改的 cloudflared 也可能透传，缓存改变的是留存时间与复用范围，不是泄漏起因 | dsf M-05；architecture-review AR-12；errata E-10 | Adjudicated | 作为代理/源站安全边界单独判断；默认对指向非公网 Host 的响应旁路（D，建议）；不把“重写所有内部地址”当缓存层默认职责。见 ADJ-16 | 记录源站真实行为；内部 Location 不缓存/不回放；公网 Location 不受影响 |
| F-045 | P2 | 键健壮性 | GET/HEAD 带非空 Body 未旁路；键不含 Body，可能错误命中 | dsf M-07；architecture-review AR-15 | Adjudicated | D：非空 Body 的 GET/HEAD 一律 BYPASS；不改变原代理对 GET Body 的转发。见 ADJ-16 | `TestGetWithBodyBypass`；Body 原样回源；不写缓存 |
| F-046 | P2 | 安全/未验证 | `X-Forwarded-Proto` 参与 scheme/key，但 Edge 是否覆盖/剥离客户端 XFP 未实测；多值/非法值/大小写未定义 | dsf M-06；kimi AUD-M06；architecture-review AR-14 | Adjudicated | D50/PD-15 Accepted（2026-12-11，C1）：固定 scheme token，XFP 不参与准入/Key/Vary；`URL.Scheme` 仅有效性检查（空值允许，非空非 http/https 旁路）；`keyDefaultPort=443`；`baseKeyVersion=v2`；E-001 降为信息性，A-01 retired。见 ADJ-16 | XFP 等价性/重复/非法/空；`URL.Scheme` 空白/大小写/异常结构；端口/规则匹配；Header 不变性；v2 版本。实现待后续里程碑 |
| F-047 | P2 | 需求一致性 | CACHE-005 承诺“404/410 仅显式负缓存”，但 Config/Rule 没有 negative cache 字段；D9 的 404/410 确认属于 PROBE | dsf M-09 | Adjudicated | v1 要么删除“显式负缓存”承诺，要么加 `negative_ttl`/`negative_cache` 字段并定义确认规则；不能留不可配置的需求。待 PD-19。见 ADJ-15 | 文档与配置一致；若删除承诺，requirements 不再写“显式负缓存”；若实现，有字段与验收 |
| F-048 | P2 | 范围 | 后台刷新/`use_stale`/STATIC-003 未细化：触发条件、单对象一个 refresh、引擎 Context、超时、失败保留旧对象、指标均未定义 | dsf M-10；MD-10 | Deferred | M0 明确关闭；完整 v1 若包含，必须先定义上述契约；否则修改 requirements/STATIC。待 PD-09。见 ADJ-12 | 文档明确 v1 是否包含；若包含，有并发/超时/失败测试；若不包含，需求不再承诺 |
| F-049 | P2 | 配置/规则 | 规则 TTL 与 `no-cache`/`ignore_origin_no_cache` 交互未定义；`ignore_origin_no_cache` 是否影响 `must-revalidate`/`private`/`no-store` 不清 | dsf M-28 | Adjudicated | `ignore_origin_no_cache` 只忽略 `no-cache`，不得绕过 `private`/`no-store`/`must-revalidate`；规则 TTL 只在无显式新鲜度时回退。见 ADJ-08 | 组合测试：no-cache+override、must-revalidate+override、private+override；安全项不被覆盖 |

---

## 6. 配置与 D43

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-050 | P0 | 配置契约 | D43 的 JSON 严格校验未落到活跃路径：`cache/rules.go` 先 `json.Unmarshal` 到 `[]json.RawMessage`，再解码到结构体；重复键 last-wins、大小写不敏感回退、顶层/嵌套 null 被接受；D43 要求重复键拒绝、严格小写键名、null 拒绝 | dsf H-08；sub A-08；kimi AUD-H10；errata MD-12 | Verified | D43 Accepted：前置 token 扫描 + 严格结构解码；不得只做结构体解码；JSON 与 YAML 语义一致。见 ADJ-10 | `TestJSONRulesDuplicateKey`、`TestJSONRulesCaseKey`、`TestJSONRulesNull`、`TestJSONRulesTopLevelNull` |
| F-051 | P0 | 配置契约 | 两套 YAML 解析/合并路径并存：运行时 `FromEnv` 调 `ParseYAMLConfig`，而非 `ParseYAMLLayer`；`ParseYAMLLayer` 忽略顶层未知键、允许未使用 Anchor、只取首文档、无 4 MiB 检查；空文件语义不一致；Anchor/Alias/merge key 策略未分别定义 | dsf M-11/M-25；kimi AUD-M04；sub A-08/A-20；errata MD-12 | Verified | D43 Accepted：统一到 ConfigLayer/ParseYAMLLayer；独立缓存 YAML 只允许 `cache` 顶层键；空文件按 `{}`；单文档；大小限制；Anchor/Alias/merge key 按 yaml.v3 实际行为分别测试与裁决（待 PD-20）。见 ADJ-10 | `TestYAMLEmptyConfig`、`TestYAMLTopLevelUnknown`、`TestYAMLMultiDocumentRejected`、`TestYAMLAnchorUnusedOK`、`TestYAMLAliasPolicy`、`TestYAMLMergeKeyPolicy` |
| F-052 | P0 | 配置架构 | 主配置 `cache:` 字段类型与 D43 冲突：`architecture.md` L67 与 `patches/README.md` 0002 写 `*cache.Config`，无法区分未设置与显式零值；当前 0002 仍预留未应用 | dsf H-10；MD-08 | Specified | D43 Accepted：改为 `*cache.ConfigLayer`（或等价 presence 结构）；`config → cache` 依赖不变；在 CLI/主配置接线前修正 0002 设计。见 ADJ-10 | `TestMainConfigLayerPresence`、`TestMainConfigExplicitZero`、`TestMainConfigRulesReplace`；跨来源组合测试通过 |
| F-053 | P0 | 配置/安全 | 未实现功能被配置静默接受：`probe.enabled`、`admin.enabled`、`metrics`（默认 true）、`cloudflare_ttl`、`assume_public_media`、`allow_cookie_public` 可解析/校验但运行时不生效；运维可能误以为已开启 | dsf H-09/M-15/M-22；kimi AUD-M03；sub A-11；architecture-review AR-13；errata MD-07 | Adjudicated | D55 Accepted（2026-12-13）：所有 Cache 专属配置错误禁用 Cache + Warn，Tunnel 继续；不保留 fail-fast 例外；`metrics` 采用显式设置标记，不改默认值；生产代码待授权。见 ADJ-10 | `TestD55SetupCacheConfigUnsupportedExplicit`；显式启用未实现能力 → Cache 禁用 + Warn；默认配置可启动 |
| F-054 | P1 | 安全配置 | `allow_cookie_public` 被 YAML 接受但 v1 不实现；JSON 因字段缺失报 unknown，YAML/JSON 不一致；单独 true 未被拒绝，存在未来跨用户共享隐患 | dsf H-15；kimi AUD-M03；architecture-review AR-17 | Adjudicated | D55：显式 `allow_cookie_public: true` 归类 `config_unsupported`，禁用 Cache + Warn；JSON/YAML 一致；文档写明“v1 不支持”。见 ADJ-10 | `TestD55SetupCacheConfigUnsupportedExplicit`；JSON/YAML 均降级；Warn 含 reason |
| F-055 | P2 | 配置语义 | 环境变量显式空值（`TUNNEL_CACHE_ENABLED=""` 等）被 `get` 当作未设置；与 D43“未设置/显式零值”区分冲突 | sub A-10 | Verified | 使用 `os.LookupEnv` 语义区分存在性；空值按非法或显式空列表处理并文档化；CLI 同理。见 ADJ-10 | `TestEnvExplicitEmpty`；未设置/空值/显式 false 三态可区分 |
| F-056 | P2 | 配置纯净性 | `Config.Validate` 对 `Admin.TokenFile` 执行 `os.Stat`/`os.Open`，校验不纯、依赖主机状态、可能重复执行 | sub A-13 | Verified | `Validate` 只做纯值校验；token 文件检查移到 Engine 初始化/启动阶段；错误分类仍按 CFG-005。见 ADJ-10 | `TestValidateNoFilesystemIO`；文件错误在初始化阶段报出 |
| F-057 | P1 | 配置安全 | JSON/YAML 规则缺省 `hosts: ["*"]` 未文档化，存在“第一条匹配遮蔽后续”的风险 | dsf M-13；errata MD-09；kimi AUD-M02 | Adjudicated | v1 要求显式 `hosts`（首选），或至少文档醒目标注并提供遮蔽测试；待 PD-08。见 ADJ-10 | `TestHostsDefaultShadowing`；若要求显式，缺失 hosts 按 D55 禁用 Cache + Warn；文档与实现一致 |
| F-058 | P1 | 规则语义 | `request_headers` 匹配语义未定义：缺失 vs 空值、多行/多值任一或全部、头名规范、value 大小写不敏感特例、空 map/非法字段 | dsf M-14；kimi AUD-M02 | Verified | 定义确定性函数：头名大小写不敏感、值精确比较（大小写策略明确）、多值合并/任一匹配的规则固定、缺失≠空值；YAML/JSON 端到端一致。见 ADJ-10 | 表驱动测试覆盖缺失/空/多值/重复/非法；YAML 与 JSON 结果一致 |
| F-059 | P2 | 配置校验 | `Config.Validate` 未校验 `RequestHeaders` 名/值、`Paths` 是否以 `/` 开头、`Extensions` 是否以 `.` 开头；`validRuleHost` 尾点/端口与 key/matcher 不一致；未校验 `DiskPath` 非空 | dsf M-26/M-27；sub A-23 | Verified | 补校验；统一 host 规范化（小写、去尾点、端口分离）；key 与 matcher 使用同一函数。见 ADJ-10 | `TestValidateRuleFields`、`TestHostNormalizationConsistency`；`example.com.` 与 `example.com` 行为一致 |
| F-060 | P2 | 配置/进程 | `Requested` 只看 `TUNNEL_CACHE_ENABLED`/rules/file，不看 simple vars；`FromEnv` 在 rules 来源存在但未 enable 时仍解析/校验；`ENABLED=false` 时完全跳过，非法 rules 不报错；`patch 0005` 两次读环境（TOCTOU/测试不可注入）；`Source` 在 env 覆盖 YAML 后仍标 `yaml` | dsf M-16/L-03；sub A-22 | Verified | 明确“disabled 优先”语义；单次 getenv 快照/LoadFrom；simple vars 是否触发加载需决定；`Source` 反映最终来源。见 ADJ-10 | `TestRequestedGating`、`TestLoadFromInjectedEnv`、`TestSourceAfterEnvOverride` |
| F-061 | P2 | 配置诊断 | `Config.Warnings` 只用于内联规则大小；未实现/被忽略字段没有 warning | dsf M-24 | Verified | 按 D55 为未实现/被忽略配置产生 Warn（禁用 Cache），不得静默接受安全相关配置。见 ADJ-10 | 未实现项产生明确 Warn；测试断言日志/警告 |
| F-062 | P3 | 配置格式 | `CloudflareTTL` 只校验可解析，头格式未定义（`max-age=`？是否允许 `s-maxage`？非法值？） | dsf M-20 | Deferred | 实现头注入前定义格式与测试；v1 若未实现则按 D55 禁用 Cache + Warn。见 ADJ-10 | 文档含格式/示例；非法值有测试；未实现时显式启用 → Cache 禁用 + Warn |
| F-063 | P2 | 配置对等 | JSON/YAML 规则字段不对等（如 `allow_cookie_public`）；旧文档仍有 `response_headers`（D44 已不支持响应头条件） | dsf M-21；architecture-review AR-17 | Verified | 统一字段集；删除 D44 不允许的 `response_headers`；JSON/YAML parity 测试。见 ADJ-10 | `TestRulesJSONYAMLParity`；不存在响应头规则字段；文档无过期字段 |
| F-064 | P3 | 文档/测试 | 数字尺寸（`max_size: 1024`）行为未文档化/测试；yaml.v3 会把 `!!int` 转字符串，当前 `FlexByteSize` 可能接受；`1.5GiB` 小数截断需固化。**不是已确认缺陷** | dsf M-12 | Verified | 补 `TestParseByteSizeNumericScalar`/`TestFlexByteSizeYAML`；文档写明数字标量按字符串解析；不为此改实现 | 数字/字符串/小数尺寸均有测试；文档一致 |

---

## 7. 存储、并发与故障隔离

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-070 | P0 | 并发契约 | FlightGroup leader/waiter 生命周期未定义：leader 绑定首个客户端会导致其断连取消其他等待者；CONC-001 “100 并发只回源一次”与 D17“leader 失败/不可缓存时等待者各自回源”矛盾；队列满时“直接回源或 503”与 CONC-003“请求仍可回源”矛盾 | dsf H-14；sub A-12；errata MD-16 | Verified | leader 使用独立有界 Context；等待者取消不得取消 leader；leader 失败/不可缓存→等待者各自回源（有界）；上限满→直接回源，不默认 503；验收拆三条（成功可缓存/失败不可缓存/上限满）。见 ADJ-12 | `TestConcurrentMissSingleOrigin`、`TestLeaderUncacheableWaitersRetry`、`TestWaiterLimitBypass`；race 通过 |
| F-071 | P0 | 并发/存储 | Generation/CAS 与文件提交的线性化点未定义：Body rename→meta rename→索引更新，未说明在哪个锁内校验 generation/lease、meta 可见与索引更新如何串行；PURGE/刷新与提交竞态可能让旧对象复活 | kimi AUD-H07 | Verified | 定义 per-key commit 锁/状态机：写临时文件不持锁；最终提交在同一关键区复核 generation、安装 meta 可见状态、更新索引；文件失败补偿与 tombstone 明确。见 ADJ-13 | 故障点顺序测试：PURGE 与提交竞态、双提交者、meta/index 部分失败；旧 generation 不复活 |
| F-072 | P1 | 容量 | `max_size` 未覆盖在途临时写入与 trash；同 Key waiter 上限不能限制不同 Key 并发；大量不同 URL 并发 MISS 可在淘汰前写满磁盘 | kimi AUD-H08 | Verified | 容量账本：可见对象+临时文件+trash+在途预留 ≤ `max_size`；写入前原子预留预计字节，完成/失败/取消释放；实际 Body 超声明时更新/中止；全局在途字节与可选写并发上限；预留不足只透传。见 ADJ-13 | 压力测试：多 Key 并发不超预算；磁盘满/取消释放预留；慢盘不阻塞客户端不可控 |
| F-073 | P1 | 故障隔离 | tee/磁盘写失败/慢盘/HIT 读失败/panic 策略未工程化：写失败是否继续转发、rename 失败、客户端断开、HIT 预打开/校验、panic recover 均未写清 | dsf M-18；kimi AUD-M08；architecture-review AR-11 | Verified | 写失败立即放弃临时对象并继续完整转发 origin Body；客户端断开中止缓存写入；HIT 先打开+校验再发 Header；中途读失败返回错误/关闭；明确 panic recover；故障注入。见 ADJ-13 | `TestDiskWriteFailureKeepsClientResponse`、`TestHITReadFailure`、`TestClientAbortNoCommit`、`TestPanicRecovery` |
| F-074 | P2 | 容量/淘汰 | 淘汰、max_size、访问时间持久化、锁粒度未定义；倾向先做 64 分片/后台淘汰器/复杂 LRU | dsf M-17；errata E-11；sub A-14 | Adjudicated | 先定义容量账本与安全上限；简单 LRU/近似 LRU 足够；不预先做 64 分片、后台淘汰器、复杂访问时间；由性能数据驱动。见 ADJ-13 | 容量账本测试；淘汰顺序（失效/超 Keep→LRU）；锁竞争有基准后再优化 |
| F-075 | P2 | 持久性 | rename 后缺目录 fsync；`DurabilityNone` 崩溃语义未写清 | sub A-15；dsf L-09 | Verified | `durability=full` 时对父目录 fsync；`none` 明确“可能丢对象但不得命中半成品”；跨平台语义需验证（待 PD-18）。见 ADJ-13 | 崩溃/断电模拟；full 持久化对象可恢复；none 不命中半成品 |
| F-076 | P2 | 键/匹配 | Key 使用 `EscapedPath`，规则前缀使用另一种路径形式；`%2f`、`..`、大小写未统一 | sub A-16 | Verified | 规定 Key 与规则匹配使用同一规范形式；补 `%2f`、`..`、大小写测试；不得依赖未定义行为。见 ADJ-13 | `TestPathCanonicalization`；Key 与规则匹配一致；安全测试通过 |
| F-077 | P1 | 透明性/测试 | disabled/BYPASS/内部失败/存储故障的原代理行为尚无可执行 A/B 证明；现有测试只证明直接透传路径，未覆盖 tee/文件 I/O/后台任务引入后的超时、取消、连接复用、错误返回 | kimi AUD-H09；sub 第七节；dsf H-16 | Verified | 按实现阶段拆分：数据路径前 disabled/BYPASS A/B；MISS 前 tee 写失败/取消/源站错误；HIT 前 Header/Body/Age/CL/损坏对象；并发前 Generation/FlightGroup。见 ADJ-14 | 每个阶段有对照测试；disabled 与原版逐字段一致；BYPASS 不消费 Body/不改 Transport/不产生后台任务 |

---

## 8. 安全、观测与文档细节

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-080 | P3 | 观测 | 日志字段 `cache_key_hash` 实际只是 method+host+path 的 8 字节 SHA-256，不是对象 key（对象 key 含 scheme/port/query，且不含 method）；排障会误导 | dsf L-02；sub A-17；architecture-review AR-22；kimi AUD-L01 | Verified | 改名为 `request_fingerprint`/`diagnostic_hash`，或使用真实对象 key 哈希；不得记录 query 明文。见 ADJ-16 | 日志字段名与含义一致；扫描测试确认无 query/敏感值 |
| F-081 | P2 | 观测 | 日志字段不全（OBS-003 要求 status/duration/bytes/generation/probe_attempt）；默认记录完整 host；`Age`/`Cache-Status` 可能重复输出冲突头 | dsf M-22/L-07/L-08 | Verified | 实现时补字段；host 脱敏可选但生产建议默认脱敏；不输出冲突的 Age/Cache-Status；日志扫描测试。见 ADJ-16 | 日志字段齐全且低基数；无 Body/Cookie/Authorization/完整 query/token；头冲突测试 |
| F-082 | P3 | 平台 | Windows 上 token 文件权限检查/删除打开文件语义不同；admin 默认关闭，低风险 | dsf L-04 | Deferred | 明确 v1 支持平台；若不承诺 Windows，文档写明；若承诺，补平台测试。待 PD-18。见 ADJ-13 | 平台支持声明清晰；对应测试存在 |
| F-083 | P2 | 范围 | Admin、metrics、CF 头注入运行时未实现（配置字段存在）；属 v1 后期能力 | dsf M-22；P2 建议 | Deferred | 不在第一个 MISS/HIT 闭环内实现；配置显式启用按 D55 禁用 Cache + Warn；实现时按各自需求验收。见 ADJ-12 | 未实现时不产生运行时假象；实现时有独立验收 |
| F-101 | P2 | 安全/文档一致性 | `docs/security.md:39` 把「变体头上限」列为 Vary 串用缓解；`docs/architecture.md:207` 与 `docs/implementation-plan.md:241` 规定变体头总大小/总字节数超过 8 KiB → 不缓存。但 `cache/` 生产代码无任何实现，`Config` 无相关字段，8 KiB 的计量口径（是否含隐式 AE、Vary 名、分隔符、原始值或规范化值）也未定义。该要求目前是设计承诺，不是已生效的安全控制 | P0.2/P0.3 预算与语法审查（2026-12-08）；`docs/security.md:39`、`docs/architecture.md:207`、`docs/implementation-plan.md:241` | Verified | 计量口径已由维护者冻结（2026-12-08，见 `docs/architecture.md` §5.1、`docs/implementation-plan.md` §4.3）；P3 已实现 AE 维度早停（`L_AE = 15 + 1 + len(normalizedAE)`，`>8192` → BYPASS）并有本地测试；完整变体预算（去重、排序、与显式 Vary 合并）仍属 T2，未实现。**F-101 保持 Verified，不得标 resolved，不得将 AE 阶段实现描述为完整安全控制生效。** | 口径写入文档（已完成）；AE 维度有超限 BYPASS 测试（已完成）；完整变体预算与安全文档更新待 T2 |

---

## 9. 性能与待验证实验

| ID | P | 类型 | 问题与证据 | 来源 | 状态 | 裁决/规范 | 验收 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| F-090 | P2 | 性能 | 无 benchmark/pprof/内存/恢复数据；D26 128MB 目标未验证；不能在无数据时增加 worker/分片/异步优化 | dsf M-30 | Needs-Evidence | 按 `testing.md` §6 采集 HIT/MISS 延迟、分配、goroutine、索引内存、恢复时间、磁盘满退化；先数据后优化。见 ADJ-17 | 有可复现基准与阈值；优化决策附数据 |
| F-091 | P3 | 优化 | 64 分片索引是未测量的优化；v1 可用单锁/单 map | sub A-14 | Deferred | 先用单锁/简单结构；profile 后再分片；不因风格替换现有结构。见 ADJ-13 | 有锁竞争数据后再决定；决策记录在案 |
| F-100 | P1 | 产品实验 | GoToSocial `/assets`、`/fileserver`、S3 302 的真实响应头与条件请求行为未采样；304 证据不能由普通 GET 代替 | errata MD-15 | Needs-Evidence | 拆两个实验：普通响应采样（状态码/Cache-Control/ETag/Last-Modified/Vary/CE/CL/Location）；条件请求验证（普通 GET/带 If-None-Match/带 If-Modified-Since/HEAD/302 链，重点记录 304 本身的头）。见 ADJ-17 | 采样报告存在；据此确认/修正 MD-01/MD-02/MD-04；不把普通 GET 当 304 证据 |
| F-102 | P3 | 测试覆盖 | P6 复审 `cache/acceptencoding.go`：`qSuffixLen` 与 `appendCanonicalQ` 只抽样 8 个 q 值验证一致性；预算边界未叠加 q 后缀、多指令、大小写与 OWS；未覆盖大小写重复 token、控制字符、`0.0000`/`1.0000`。实现本身未发现缺陷 | P6 AE 复审（2026-12-08）；`docs/review/p6-ae-review.md`；`cache/acceptencoding_test.go` | Verified | **Open，暂不关闭。** 关闭检查清单：(1) 原缺口：q 仅抽样 8 值、无预算组合、大小写重复、控制字符、全零超精度；(2) 新增测试：AE-20 q 全量 0..1000、AE-19 q 后缀/OWS 组合、AE-14 大小写重复、AE-18 控制字符、AE-12 全零超精度；(3) 覆盖：F-102 列出的全部项已覆盖；(4) 独立复审确认：**尚未对新增测试做独立复核**。完成 (4) 后再关闭。 | 穷举与组合测试存在并通过（已完成）；独立复核待做；关闭裁决待做 |
| F-103 | P3 | 资源边界 | 预算拒绝前仍需线性扫描 token 才能确定长度；HTTP/2 入站头列表约 1 MiB，QUIC capnp 单消息可达 64 MiB；最坏为线性 CPU、无额外分配；Edge 侧实际上限未证实 | P6 AE 复审；P0.1 勘察；`connection/http2.go`、`connection/quic_connection.go`；T2a 复审 | Verified | **保持 Open，不标 resolved，不批准风险豁免。** T2 设计修订稿 §8 已给出量化分析（最坏字节数、扫描量、分配、并发、Edge 上限缺口），但未实测；需补基准与传输层证据后再决定接受或增加总量准入。T2a 复审追加：`parseVaryNames` 处理的是**响应 Vary**，当前没有独立的字段值总字节数或成员数量上限，且响应头入站上限未核实；不得用请求侧 QUIC 64 MiB 结论推断其安全，T2a 也不新增预算常量；T2b 已使 `parseVaryNames` 进入运行时热路径，风险仍 Open。 | 有实测基准与传输层上限证据；或明确的有限风险接受记录 |

---

## 10. 来源覆盖索引

> 用于证明原始报告条目未被静默丢弃。一个来源可映射到多个 F；`—` 表示该条为 Informational/已被合并说明，不再单独立项。

### 10.1 DeepSeek 全面审计（`2026-12-07-deepseek-full.md`）

| 来源 | 映射 |
| --- | --- |
| H-01 | F-001 |
| H-02 | F-010 |
| H-03 | F-011 |
| H-04 | F-020 |
| H-05 | F-021 |
| H-06 | F-026 |
| H-07 | F-027/F-030/F-031/F-032/F-033 |
| H-08 | F-050 |
| H-09 | F-053 |
| H-10 | F-052 |
| H-11 | F-034 |
| H-12 | F-002 |
| H-13 | F-015 |
| H-14 | F-070 |
| H-15 | F-054 |
| H-16 | F-003/F-077 |
| M-01 | F-038 |
| M-02 | F-037 |
| M-03 | F-035 |
| M-04 | F-033/F-034 |
| M-05 | F-044 |
| M-06 | F-046 |
| M-07 | F-045 |
| M-08 | F-022 |
| M-09 | F-047 |
| M-10 | F-048 |
| M-11 | F-051 |
| M-12 | F-064 |
| M-13 | F-057 |
| M-14 | F-058 |
| M-15 | F-053 |
| M-16 | F-060 |
| M-17 | F-074 |
| M-18 | F-073 |
| M-19 | F-013/F-024/F-042 |
| M-20 | F-062 |
| M-21 | F-063 |
| M-22 | F-053/F-081/F-083 |
| M-23 | F-001 |
| M-24 | F-061 |
| M-25 | F-051 |
| M-26 | F-059 |
| M-27 | F-059 |
| M-28 | F-049 |
| M-29 | F-027/F-028 |
| M-30 | F-090 |
| L-01 | F-004 |
| L-02 | F-080 |
| L-03 | F-060 |
| L-04 | F-082 |
| L-05 | F-002 |
| L-06 | F-006 |
| L-07 | F-081 |
| L-08 | F-036/F-081 |
| L-09 | F-075 |
| L-10 | F-081/F-083 |
| L-11 | F-034 |
| L-12 | F-053 |
| L-13 | F-073 |
| L-14 | F-004 |
| L-15 | F-001 |
| I-01～I-05 | —（Informational；已并入 F-004/F-001/总体结论） |

### 10.2 DeepSeek 定点复核（`2026-12-06-deepseek-review.md`）

| 来源 | 映射 |
| --- | --- |
| C1 | F-021 |
| C2 | F-032/F-033 |
| C3 | F-034/F-035 |
| C4 | F-036 |
| C5 | F-020 |
| C6 | F-013 |
| N1 | F-036 |
| N2 | F-030 |
| N3 | F-021 |
| N4 | F-039 |
| N5 | F-022 |
| N6 | F-038（Authorization 效应为 D，未单独立项） |
| A1 | F-033 |
| A2 | F-039/F-041 |
| A3 | F-037 |
| A4 | F-011 |
| A5 | F-020 |
| A6 | F-023 |
| A7 | —（优先级口径；已用于本台账 §1.1，不单独立项） |

### 10.3 DeepSeek 勘误（`2026-12-07-deepseek-errata.md`）

| 来源 | 映射 |
| --- | --- |
| E-01 | F-021 |
| E-02 | F-020 |
| E-03 | F-010/F-011 |
| E-04 | F-030/F-031/F-033 |
| E-05 | F-032 |
| E-06 | F-034/F-035 |
| E-07 | F-003 |
| E-08 | F-002 |
| E-09 | F-015 |
| E-10 | F-044 |
| E-11 | F-074 |
| E-12 | F-013/F-042（“标准库足够≠全部自研”，并入技术选择说明） |
| E-13 | F-024 |
| E-14 | F-041/F-042/F-025 |
| MD-01 | F-010（PD-01） |
| MD-02 | F-013（PD-02） |
| MD-03 | F-013（PD-03） |
| MD-04 | F-030/F-031/F-027（PD-14） |
| MD-05 | F-021（PD-05） |
| MD-06 | F-020（PD-06） |
| MD-07 | F-053/F-054（PD-07） |
| MD-08 | F-052 |
| MD-09 | F-057（PD-08） |
| MD-10 | F-048（PD-09） |
| MD-11 | F-013（PD-10） |
| MD-12 | F-050/F-051（PD-20） |
| MD-13 | F-002 |
| MD-14 | F-015 |
| MD-15 | F-100 |
| MD-16 | F-070（PD-16） |
| MD-17 | F-042/F-025 |
| MD-18 | F-037（PD-17） |
| MD-19 | F-032（PD-04） |
| MD-20 | F-001 |

### 10.4 Kimi 审计（`2026-12-06-kimi.md`）

| 来源 | 映射 |
| --- | --- |
| AUD-H01 | F-010/F-011 |
| AUD-H02 | F-012 |
| AUD-H03 | F-020 |
| AUD-H04 | F-021 |
| AUD-H05 | F-027/F-030/F-031/F-033 |
| AUD-H06 | F-034/F-035/F-036 |
| AUD-H07 | F-071 |
| AUD-H08 | F-072 |
| AUD-H09 | F-003/F-077 |
| AUD-H10 | F-050/F-051 |
| AUD-M01 | F-037/F-038 |
| AUD-M02 | F-057/F-058 |
| AUD-M03 | F-053/F-054 |
| AUD-M04 | F-051 |
| AUD-M05 | F-040 |
| AUD-M06 | F-046 |
| AUD-M07 | F-001 |
| AUD-M08 | F-073 |
| AUD-L01 | F-080 |
| AUD-L02 | F-004 |
| AUD-L03 | F-005 |
| Informational 1～3 | —（覆盖率/参考/无性能结论；并入 F-003/F-004/F-090） |

### 10.5 SubQ Savant 审计（`2026-12-07-subq-savant.md`）

| 来源 | 映射 |
| --- | --- |
| A-01 | F-010 |
| A-02 | F-020 |
| A-03 | F-021/F-022 |
| A-04 | F-034 |
| A-05 | F-026 |
| A-06 | F-030/F-033 |
| A-07 | F-035 |
| A-08 | F-050/F-051 |
| A-09 | F-011 |
| A-10 | F-055 |
| A-11 | F-053 |
| A-12 | F-070 |
| A-13 | F-056 |
| A-14 | F-074/F-091 |
| A-15 | F-075 |
| A-16 | F-076 |
| A-17 | F-080 |
| A-18 | F-004 |
| A-19 | F-001 |
| A-20 | F-001/F-051 |
| A-21 | F-001 |
| A-22 | F-060 |
| A-23 | F-059 |
| A-24 | F-025 |
| A-25 | F-041/F-042 |

### 10.6 既有架构审查（`docs/architecture-review/04-findings-and-actions.md`）

| 来源 | 映射 |
| --- | --- |
| AR-01 | F-011 |
| AR-02 | F-010 |
| AR-03 | F-020 |
| AR-04 | F-030/F-033 |
| AR-05 | F-035 |
| AR-06 | F-021 |
| AR-07 | F-026 |
| AR-08 | F-034 |
| AR-09 | F-038 |
| AR-10 | F-037 |
| AR-11 | F-073 |
| AR-12 | F-044 |
| AR-13 | F-053 |
| AR-14 | F-046 |
| AR-15 | F-045 |
| AR-16 | F-051 |
| AR-17 | F-054/F-063 |
| AR-18 | F-022 |
| AR-19 | F-027/F-028 |
| AR-20 | —（RFC 5861/9211 可选扩展，P3；未单独立项） |
| AR-21 | F-034 |
| AR-22 | F-080 |

---

## 11. 未决与不阻塞 v1 的事项

- **待维护者批准**：见 `docs/review/pending-decisions.md`。涉及 Vary 范围、CE 集合、多行 AE、304 Set-Cookie、请求 no-store 读旁路、unsafe 同源失效、未实现配置按 D55 降级、hosts 必填、后台刷新、缓存关闭窗口、并发验收等（PD-15 已由 D50 解决）。
- **待实验**：F-014/F-015/F-025/F-090/F-100（F-046 已 Adjudicated；E-001 保留为信息性）。
- **明确 Deferred**：F-022/F-028/F-047/F-048/F-062/F-074/F-082/F-083/F-091。
- **不阻塞 v1 但必须文档化**：F-005/F-006/F-007/F-023/F-044/F-047/F-075/F-082。
- **本次审计的验证范围**：见 `docs/review/baseline-verification.md`；未运行的检查不得视为通过。
