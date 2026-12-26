# MVP 排期与交付安排

> 本文给出基于当前需求、决策和代码状态的相对排期。person-day 是工作量区间，不是对日历日期的承诺。需求/决策优先级及技术细节仍以 `requirements.md`、`decisions.md`、`architecture.md`、`implementation-plan.md` 和 `testing.md` 为准。
>
> **范围收敛（2026-12-17；状态更新 2026-12-25）：** 当前功能状态以 `docs/feature-status.md` 为准。本文件中尚未实现的计划产品功能（T8/T9/T10/T14/T15、D30、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）已标记 **Abandoned**；真实 GitHub Actions、GHCR 镜像构建/推送/Digest、Candidate → Promote → Immutable Release 历史记录为已于 2026-12-23 完成首次 `v0.1.0` 远程验证（2026-12-25 对账发现远端无 Release/tag，降级为待核实，见 feature-status.md §4.2a），D62 统一 pipeline 于 2026-12-24 完成远程验证（不再为 Pending；2026-12-25 D63 移除 `publish-latest`/`mode=latest`，D64 修正正式发布入口与定时更新：`release: published` 触发 Candidate 并经 Promote 审批；`schedule` 在正式 Release 与 `latest` 镜像存在且上游变化且 verify+AI gate 通过后直接发布跟随上游的 `latest` 与 `v<CF>-<PROJECT>`/时间戳标签，不碰正式项目 tag/Release，不经过 Environment）；仍为 **Pending** 的是 T11 完整 v1 强化/性能门禁（完整 v1 阶段，不是 0.1.0 准入条件）、T13 最小真实环境验证（GoToSocial `/assets` smoke、`/fileserver` 零读写，属于 0.1.0 准入）、D58 VPS 真实环境验证与漏洞扫描；legacy `release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。E-002/E-003 外部采样执行不在 0.1.0 范围且非交付阻断；PD-02/PD-04 保持 `Accepted + evidence_status=needed` 历史事实。0.1.0 准入当前为 `Blocked`，功能验收已完成；发布交付验证历史记录为 2026-12-23，2026-12-25 对账待核实（见 feature-status.md §4.2a），待执行 T13 最小环境与 D58 VPS 验证等剩余 Pending 项。

## 1. 排期假设与当前准备度

### 人员与估算口径

- 1 名 Go 实现者（可与 AI 协作），每周约 5 个有效开发日；每个阶段由维护者确认决策/产品边界，并安排独立只读 review。
- 估算包含测试和本地验证，不含等待 D42/D43 决策、准备 GoToSocial/CI 环境、远程仓库权限、节假日和跨团队等待。
- 每个阶段按测试结果滚动修正；T4 的跨平台文件系统语义和 D42 是主要不确定项。

### 当前状态

- 本地/仓库基线：当前分支 `t6-integration`（2026-12-24 批次 5–7 本地提交；当前 HEAD 以 `git rev-parse HEAD` 为准，历史文档同步基线为 `ad8848a`）；已配置 `origin`。当前统一 workflow 为 `.github/workflows/pipeline.yml`（D64），取代原 test-image/candidate-image/promote-release/upstream-check/ai-gate-check；legacy `release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）；自动上游同步 PR 为 `Abandoned`；真实 GitHub Actions/GHCR/Release 验证历史记录为 2026-12-23/24 完成（2026-12-25 对账待核实，见 feature-status.md §4.2a；D64 流程待远程复验）；漏洞扫描、T13 最小环境与 D58 VPS 验证为 `Pending`。
- 锁定上游（D51）：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`；本机默认 Go `1.24.4`，通过 `GOTOOLCHAIN=go1.27.4` 实际构建和测试。
- 配置解析、引擎骨架、T2、T2b、T3a–T3d、D50、T4a–T4f、T5（单请求 MISS 写入）、T5b（Store 生产生命周期集成）、T6（HIT + singleflight）、T7（条件再验证）、F8、D55/F1、CFG-006 均已实现；其中 T5b/T6/T7/F8/D55-F1/CFG-006 已 `Accepted`（T7/D55-F1 为 2026-12-17 最终独立复审）；D58 诊断可观测性已实现（`Implemented / VPS Validation Pending`）。HIT/MISS/再验证代码已接入；0.1.0 准入仍为 `Blocked`（功能验收与首次发布验证已完成，待 T13 最小真实环境验证与 D58 VPS 验证；T11 完整 v1 强化/性能不是 0.1.0 准入条件）。
- `GOTOOLCHAIN=go1.27.4 ./scripts/verify.sh 2026.12.0` 已于 2026-12-12 在当前工作区通过，详见 `verification.md`；合并或发布前须在目标提交上重跑。
- **D42 已 Accepted（2026-12-06，含 D42b 缓存表示契约）**：缺失/空 AE 旁路；变体 Key 为保留 q 值与 wildcard 的规范化完整协商指令（集合归并方案已否决）；响应 CE 整链可接受性检查；存储原样字节并记录 representation；HIT 二次校验失败回源。实施顺序：AE 解析/规范化/ceAcceptable 纯函数与表驱动测试先行，暂不接入磁盘缓存，纯函数与真实 Transport 回归通过后才进 MISS/HIT 路径。
- **D43 已 Accepted（2026-12-06）**：字段级覆盖 + rules 整体替换；泛型 `Optional[T]` + `ConfigLayer` + 前置严格校验（JSON 重复键、严格小写键名、null、嵌套/数组/别名边界），严格校验限定在缓存配置子树；空缓存配置文件视为 `{}`；CLI 仅显式 flag；合并后统一 Validate；反射同步测试防漂移。实施顺序：解析器测试 → 来源合并 → 真实启动接线，分阶段独立提交。
- **D44 已确认 Accepted（2026-12-06）**：v1 规则匹配仅限请求阶段属性，响应头规则匹配条件延期至 v2；JSON 与 YAML 均支持 `request_headers`（JSON 解析已落地）。T2 据此实现；响应头安全准入由 T3 响应准入负责，不受影响。

## 2. 最小实现（M0：本地/受控试点，不是可发布 v1）

目标：仅对显式配置的 GoToSocial `/assets/` 类静态路径提供可验证的磁盘缓存垂直切片；不把试点结果称为 v1 或生产就绪。

### M0 必须包含

- 缓存总开关默认关闭；只在本地显式规则打开的 host/path 生效。M0 部署使用环境变量/独立规则文件；T-CFG6-1..7-LG 已实现 CLI/主配置/独立文件/env 来源接线；组装二进制已验证非法主配置/重复 `cache:` fail-fast 与配置加载，in-process 启动集成测试受 B-4 边界保留为 P3；未匹配路径仍默认旁路。D43 已 Accepted，按 ConfigLayer 实现来源合并。
- 只处理 GET/HEAD。带 Cookie、Authorization、Signature、Range/If-Range、Upgrade 的请求旁路；未匹配、API、`/fileserver` 默认关闭。
- 响应安全准入：只存允许的 200/203/204；Set-Cookie、private/no-store、`Vary: *`、未知/超限 Body、SSE、Trailer 等不存；遵守已确认的 D42 表示协商策略。
- 正确解析 Cache-Control、Vary、Age 和响应头；Cache-Control 不能用逗号简单切分；固定/动态 hop-by-hop 字段剥离后不存储、不回放。
- 磁盘 Body + JSON 元数据；原子提交、启动恢复、大小/对象限制和最小故障注入；失败时不得命中半成品。
- 单请求 MISS 流式写入；下一次请求 HIT；同 Key 并发 MISS singleflight，等待者可取消且有上限。
- ETag/Last-Modified 条件再验证：304 保留 Body/过滤后合并头，200 重新准入后替换；失败不覆盖旧对象。
- 为 MVP 明确关闭 stale serving：使用 `TUNNEL_CACHE_DEFAULT_GRACE=0`、简单规则 `TUNNEL_CACHE_GRACE=0`、`TUNNEL_CACHE_SERVE_STALE_ON_ERROR=false`、`TUNNEL_CACHE_ALLOW_STALE_ON_500=false`；**不要显式设置 `TUNNEL_CACHE_MAX_STALE`**（任何显式值包括 `0` 按 D55 / PD-07 触发 `config_unsupported`；默认 `30m` 不代表 stale serving 已启用或已实现），也不要显式设置 `TUNNEL_CACHE_MEMORY_INDEX_BUDGET`。失败直接回源/返回 origin 错误，不以 stale 隐藏错误。M0 试点配置同时显式保持 `TUNNEL_CACHE_PROBE_ENABLED=false`、`TUNNEL_CACHE_ADMIN_ENABLED=false`、`TUNNEL_CACHE_METRICS=false`、`TUNNEL_CACHE_X_CACHE_HEADER=false`、`TUNNEL_CACHE_IGNORE_NO_CACHE=false`，不配置 `TUNNEL_CACHE_CLOUDFLARE_TTL`。M0 不支持的显式功能配置不得静默忽略（详见 `docs/review/m0-dec-1-decision-freeze.md`）。
- 结构化日志遵守隐私规则；不输出 Body、Cookie、Authorization、Signature、完整 query 或源站内部路径。`X-Cache` 默认关闭。

### M0 明确不交付

- 不开启 `/fileserver`，不做 PROBE/EDF/后台扫描。
- 不提供 Admin/PURGE/BAN、不承诺 stale/Grace/Keep-on-error、不做 D21 Cloudflare 响应头注入；这些不能以“配置字段已存在”宣称支持。
- M0 是试点，不通过发布验收；CFG-006/007、LIFE-001/002 属于 M0 必须通过的配置/启动门槛；完整指标、Admin、LIFE-003/004、T8/T10/T11、T14 和 GitHub workflow 仍须在完整 v1 阶段补齐。
- 不交付 T8 stale/refresh、T9 PROBE、T10 Admin/完整指标、T14 与后台更新/`use_stale`；完整 v1 功能不因 M0 试点通过而自动交付。
- 这些 Abandoned 字段（包括 `assume_public_media`、`allow_cookie_public`、`cloudflare_ttl`、`memory_index_budget`、`admin.enabled=true`、`metrics=true` 显式、`x_cache_header=true`、`probe.enabled=true` 与部分显式 `stale.*`）当前显式配置会触发 `config_unsupported` 并禁用整个 Cache，不得在 M0 配置中出现。

### M0 专用门禁（0.1.0 受控试点）

- 0.1.0 是 **Experimental / Pilot** 受控试点，不是完整 v1；M0 通过不等于公开发布许可；完整 v1 发布门禁仍在后续阶段。
- 配置/启动：真实 `ReadConfigFile` → `Configuration.Cache` → `SetupWithSources` 与 `prepareTunnelConfig` 集成证据；M0 配置不得显式设置不应配置的变量（见 `m0-dec-1-decision-freeze.md` §3）。
- T7 条件再验证：ETag/Last-Modified、304 合并后重跑响应准入/完整性/freshness、内部源站 304 不直接返回客户端（客户端收到缓存对象对应正常响应）、`Set-Cookie` 仅随触发验证客户端最终响应可见且不持久化且后续 HIT 不得重现、200 重新准入替换、5xx 保留旧对象、404/410 立即逻辑注销且无负缓存、非 AE `Vary` 变化旧对象退出服务、validator 不跨 variant。
- 真实环境：GoToSocial `/assets` smoke；`/fileserver` 默认零读写验证。
- 发布准备：文档同步、Experimental/Pilot 标识、项目版本映射与发布门禁/人工审批流程；这些属于发布工程工作，不混入 T7 代码实现。
- 证据边界：E-002 / E-003 的采样执行不再属于 0.1.0 工作范围（非产品功能、非交付阻断），不得作为 0.1.0 阻断；PD-02/PD-04 保持 `Accepted + evidence_status=needed` 历史事实，缺失证据不得声称已取得。未执行的集成证据不得描述为已完成。D57 仅冻结决策与文档，不授权 T7 编码（T7 已另行实现，见 feature-status）。

## 3. M0 工作排期（单实现者）

区间单位为 person-day；建议按周检查，不预定具体日期。

| 阶段 | 估时 | 范围与主要文件 | 测试与退出条件 |
| --- | ---: | --- | --- |
| P0：基线 | 0.5–1 天 | 在 `main` 对当前源码重跑 `verify.sh`，记录目标 commit 和现有差异；复核组装与补丁边界。 | 锁定 commit、组装、patch boundary、基线 build/test/race/vet 可复现。 |
| T1a：配置来源测试 | 0.5–1 天 | 补真实 `prepareTunnelConfig` 启动集成和各来源独立解析/加载测试；暂不写多来源合并。 | 默认关闭、YAML/JSON file-only 加载、已 Accepted 的显式 false、非法字段、文件重启生效、CFG-008 边界；不对未决部分 merge 写最终值断言。 |
| D43：配置合并语义门 | 已完成（2026-12-06 裁决 Accepted） | 字段级覆盖 + rules 整体替换 + Optional 层已定；实现工作并入下方 T1b。 | 决策记录见 `decisions.md` D43；测试规格见 `testing.md` D43-LAYER-001..006。 |
| T1b：配置来源接线 | 已完成（T-CFG6-1..7-LG 已验收）；M0 集成验证待补 | D56 接线设计已实现：按已 Accepted 的 D43 接字段层优先级（CLI 当前无字段 flag，层为空）→ env → standalone file → main config → default；文件选择取 `--cache-config` > `CLOUDFLARED_CACHE_CONFIG`；保留 CFG-004 来源级互斥检查；日志使用静态 `sources` 并脱敏 `TUNNEL_CACHE_*`。 | 来源逐对覆盖、部分来源只给一字段、规则列表语义、显式 false/零/空值、10+ 规则和 CFG-008、最终 Engine Config、Cache 配置错误按 D55 禁用 Cache + Warn（Tunnel 继续）、存储错误按 LIFE-002 降级。真实 `ReadConfigFile`/`prepareTunnelConfig` 集成证据待补。 |
| D42：AE 语义决策与实现 | 决策已完成（2026-12-06 Accepted，含 D42b 契约）；实现 1–2 天 | D42a 证据已采集（`phase0-recon.md` §4.4.1）；按 D42b 契约实现 AE 解析、规范化变体 Key（保留 q 值/wildcard）与 ceAcceptable 纯函数，表驱动测试先行，暂不接入磁盘缓存。 | 覆盖 testing.md CACHE-003 契约矩阵全部行；纯函数与真实 Transport 回归通过后才进 MISS/HIT 路径。 |
| T2：键、匹配、请求准入 | 1–2 天 | 建议 `key.go`、`matcher.go`、`policy.go`；保留 `rules.go` 做配置解析。匹配仅限请求阶段属性（D44 Accepted）；响应头规则条件不在 v1。 | HTTP/2/QUIC 形态、Host/端口/IPv6、escaped path/raw query、路径边界、首条匹配；请求头条件各组合及 YAML/JSON 解析一致；身份头/Range/Upgrade/未匹配旁路。相关纯函数测试通过。 |
| T3：HTTP 表示和响应准入 | 2–3 天 | `cachecontrol.go`、`response_headers.go`、`vary.go`、`freshness.go`；`engine.go` 只负责流程编排。 | Cache-Control 表驱动语法与保守策略；hop-by-hop 固定字段及 Connection 动态字段剥离；Vary/AE、RFC Age/freshness、状态码/长度准入；`go test ./cache/...`。 |
| T4：存储、恢复、索引 | 2–4 天 | 设计已冻结（D52）；按 `t4-implementation-plan.md` 实现 T4a–T4f；T4a–T4f 已实现。 | 见 `t4-test-matrix.md`；D52 布局/metadata、原子提交、none/sync、崩溃注入、租约与恢复。 |
| T5：单请求 MISS 写入 | 1–2 天 | `tee.go` + 最小 `engine.go` 接线。 | 首次请求仍流式回源；读至 EOF 才提交；中断、Body 错误、长度不符、超限不提交；内存有界；HEAD/204 语义固定。 |
| T6：HIT + 并发合并 | 1–2 天 | `flight.go`、`engine.go`、必要的 index read API。 | MISS 后第二次 HIT 且 origin 不再调用；100 并发同 Key 只回源一次；等待者取消/上限；leader 失败或不可缓存响应不共享；`go test -race ./cache/...`。 |
| T7：条件再验证 + `/assets` 试点 | 1–2 天 | `revalidate.go`，以及组装二进制的本地 GoToSocial smoke。 | ETag/Last-Modified、304 保留 Body/过滤头、304 合并后重跑响应准入/完整性/freshness、内部源站 304 不直接返回客户端且 `Set-Cookie` 仅随触发验证客户端最终响应可见、不持久化、后续 HIT 不重现、200 替换、5xx 保留、404/410 立即逻辑注销、非 AE `Vary` 变化旧对象退出服务、validator 不跨 variant；确认 `/assets` no-cache 行为与 D24 一致。 |
| M0 总验收与 review | 1–2 天 | 更新测试状态；独立只读 review；修复 High 并登记/解决 Medium。 | 目标测试、`go test ./cache/...`、race、vet、覆盖率关键路径、`GOTOOLCHAIN=go1.27.4 ./scripts/verify.sh 2026.12.0`、GoToSocial `/assets` smoke、门禁通过。结果写入 `verification.md` 并关联当前提交。 |

**M0 估算：约 12.5–24 person-days，即单人约 3–5 周。** T1a/T1b 和 D43 设计工作已计入；D42/D43 维护者决策等待、文件系统平台差异或 GoToSocial 环境准备不计入 person-day，可能延长日历周期。每周末按实际完成和失败原因重新估算，不以截止日期跳过安全/测试门槛。

### 周级安排建议

- **第 1 周：** P0 基线；T1a 各配置来源解析/启动门控测试；按已 Accepted 的 D43 开始 T1b；并行在新基线上复验 D42 Transport 行为。
- **第 2 周：** T2 key/规则/请求准入；T3 Cache-Control、hop-by-hop、Vary、freshness 测试先行。
- **第 3 周：** T4 store/recovery 故障注入；通过后做 T5 MISS tee。
- **第 4 周（必要时第 5 周）：** T6 HIT/singleflight、T7 conditional revalidation、GoToSocial `/assets` smoke、独立 review 和 M0 门禁。

## 4. 完整 v1 的后续排期（历史计划；全部 Abandoned）

> 2026-12-17 范围收敛（2026-12-24 状态更新）：产品功能 R1（T8）、R2（Admin/完整指标/X-Cache 等）与 R4 中的 T14 已 `Abandoned`；R3（T11 质量/性能门禁）、R4 真实 GoToSocial E2E（最小 T13 验证为 0.1.0 准入）、R5 漏洞扫描与 legacy workflow 删除为 `Pending`（验证/发布工作，不标 Abandoned）；真实 GitHub Actions/GHCR/Release 验证历史记录为已完成（2026-12-23/24；2026-12-25 对账待核实，见 feature-status.md §4.2a）；R5 自动上游同步 PR 继续为 `Abandoned`。保留表格作为历史计划记录。已实现能力与证据见 `docs/feature-status.md`。

M0 通过只允许进入受控试点；**不是发布许可**。下表 R1–R5 合称 M1（完整 v1 发布完成阶段），原计划按 M0 实测再细化估时：

| 阶段 | 状态 | 主要增量 | 验收 |
| --- | --- | --- | --- |
| R1：T8 stale/refresh | **Abandoned** | Grace/Keep、允许错误 stale、max_stale、有界刷新。 | fakeClock 边界；401/403/404/410 不 stale；must-revalidate；错误分类、并发刷新和取消。 |
| R2：T10 管理与观测 | **Abandoned** | Admin/PURGE/BAN、generation、完整 metrics、生命周期与 SIGTERM。 | ADMIN/OBS/LIFE-003/004、race/vet、日志扫描、低基数指标、在途 purge 不复活。 |
| R3：T11 强化与性能 | **Pending**（质量/性能门禁） | 故障注入、上游升级回归、资源/恢复基准和运维文档。 | 崩溃恢复、磁盘满、文件损坏、负载下有界；覆盖率按关键需求核对。 |
| R4：T14 与应用验收 | 产品功能 **Abandoned**；GTS 真实 E2E **Pending**（验证证据） | D21 `Cloudflare-CDN-Cache-Control`（默认关闭）；GoToSocial 真实 `/assets`，确认 `/fileserver` 零读写；上游 HTTP/WebSocket/TCP 回归。 | CF-001/002、GTS-001/002/004/005、上游回归；不把未确认的 `/fileserver` 风险纳入默认规则。 |
| R5：发布基础设施 | 自动上游同步 PR **Abandoned**；真实 Actions/GHCR/Release **已完成首次验证**；漏洞扫描 **Pending** | 落地统一 pipeline、上游选择、AI gate、漏洞扫描、Release、产物校验和回滚流程。 | UPSTREAM-001..012；所有发布门槛通过；人工批准后发布。 |

R1–R5（M1）粗估另需 **10–18 person-days**，需要在 M0 结束后依据实际 Store、Transport、平台和 E2E 工作量重估。T9 PROBE、D34–D36 不在本次 v1 计划内；D35/D36 实现前须各自单独安全评审（缓存欺骗 / 管理面暴露），D34 随 T15 评估。D42/D43 已 Accepted；若未来修订或任一适用 v1 发布门槛未过，不得发布。

## 5. 库选择、测试命令与文件规模

### 库与标准库

v1 **不增加直接依赖**。沿用 `docs/architecture.md §2.1` 与 `implementation-plan.md §23.6`：Go 标准库；已有 `zerolog`、`prometheus/client_golang`、`yaml.v3`。不引入 Souin、bbolt、Badger、Otter、Redis、客户端 HTTP cache 库、`testify` 或 mock 框架。T9 若获批才评估 `container/heap`；新增直接依赖须先更新 ADR 并获维护者确认。

### 每个阶段的测试门禁

1. 先加可在缺失/错误实现下失败的测试；用表驱动、`fakeClock`、`StoreFS`、`fakeOrigin` 和 `httptest.Server`。禁止用 `time.Sleep` 测时间边界。
2. 每次修改仓库根 `cache/` 后重组装，再在 `.build/2026.12.0/` 跑目标测试和 `go test ./cache/...`；并发阶段加 `go test -race ./cache/...`，相关包跑 `go vet ./cache/...`。
3. M0/M1 每个里程碑从仓库根运行 `GOTOOLCHAIN=go1.27.4 ./scripts/verify.sh 2026.12.0`；其后运行 GoToSocial/上游集成验收。已知 ICMPv6 用例只按 `AGENTS.md` 指定 skip，不扩大 skip、不改上游测试。
4. 失败时按 `implementation-plan.md §23.5` 保存复现命令、需求号、期望/实际、脱敏证据和根因；独立 review 未处理 High 时不进入下一阶段。
5. 覆盖率门槛按当前真实实现范围核对：核心包 >70%，关键路径（配置/准入/Store commit）>80%；不能用 skeleton 的总体覆盖率宣称缓存完成。

### 文件行数和拆分预算

按 D38 / `scripts/file-size.policy`：

| 文件类型 | 告警 | 硬上限 | 本计划的工作目标 |
| --- | ---: | ---: | ---: |
| `.go`/`.sh` 源文件 | >400 行 | >800 行 | 尽量在 300–350 行内；接近 400 行先按职责拆分。 |
| `_test.go` | >600 行 | >1200 行 | 尽量在 450–550 行内；分 unit、integration、fault-injection，不将所有场景堆进 `engine_test.go`。 |

不设任意“文件个数上限”，以单一职责、可审阅和故障定位为拆分依据；不为满足行数门禁拆无意义的小文件。新测试可按 key/policy、Cache-Control/headers、store/recovery、engine/flight、integration 分文件；新增目录同样受门禁。每个里程碑在根目录运行 `go run ./scripts/filesize/main.go`。

## 6. 开工条件与当前下一步

- 2026-12-17 范围收敛：不再新增已 `Abandoned` 功能的实现；范围与证据以 `docs/feature-status.md` 为准。
- 当前只处理剩余 0.1.0 验证证据：T5b/T6/T7/F8/D55-F1/CFG-006 均已 Accepted（T7/D55-F1 为 2026-12-17 最终独立复审）；D58 为 `Implemented / VPS Validation Pending`；真实 GitHub Actions/GHCR/Release 与统一 pipeline 验证历史记录为已完成（2026-12-23/24；2026-12-25 对账待核实，见 feature-status.md §4.2a；D64 边界修正未远程验证）；T13 最小真实环境验证（`/assets` smoke、`/fileserver` 零读写）、D58 VPS 验证与漏洞扫描仍为 `Pending`；T11 完整 v1 强化/性能属于完整 v1 阶段，不是 0.1.0 准入条件。
- 0.1.0 准入为 `Blocked`；在维护者另行授权前，不启动已 `Abandoned` 产品功能（T8/T9/T10/T14/T15、D30、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）；显式配置相关字段按 D55 `config_unsupported` 禁用 Cache；待执行验证（T13 最小真实环境、D58 VPS、漏洞扫描等）不得冒充完成；T11 完整 v1 强化/性能与完整 T13 E2E 属于完整 v1/后续阶段，不因 0.1.0 恢复。
- 真实环境验证（T13/D58 VPS）尚未执行，不得把本地测试、历史计划或远程 CI 验证表述为这些环境已验证；E-002/E-003 采样不在 0.1.0 范围且非交付阻断。