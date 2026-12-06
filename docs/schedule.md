# MVP 排期与交付安排

> 本文给出基于当前需求、决策和代码状态的相对排期。person-day 是工作量区间，不是对日历日期的承诺。需求/决策优先级及技术细节仍以 `requirements.md`、`decisions.md`、`architecture.md`、`implementation-plan.md` 和 `testing.md` 为准。

## 1. 排期假设与当前准备度

### 人员与估算口径

- 1 名 Go 实现者（可与 AI 协作），每周约 5 个有效开发日；每个阶段由维护者确认决策/产品边界，并安排独立只读 review。
- 估算包含测试和本地验证，不含等待 D42/D43 决策、准备 GoToSocial/CI 环境、远程仓库权限、节假日和跨团队等待。
- 每个阶段按测试结果滚动修正；T4 的跨平台文件系统语义和 D42 是主要不确定项。

### 当前状态

- 本地基线：分支 `main`，初始提交 `955f077`；没有 remote，尚无 GitHub Actions / Release workflow。
- 锁定上游：cloudflared `2026.3.0` / commit `d2a87e9b93456ad7f82417400f4209d513668487` / Go 指令 `1.24.0`；本机 Go `1.24.4`。
- 配置解析和 `Engine` 透传骨架已存在；缓存 key、运行时规则匹配、freshness、持久化、MISS/HIT 和再验证尚未实现。
- `./scripts/verify.sh 2026.3.0` 曾在本地通过，但运行时尚未绑定 `955f077`，详见 `verification.md`。正式开始代码前在当前 `main` 重跑，建立可追溯基线。
- **D42 仍为 Proposed，是 T2/T3 cache data path 的阻塞门，分两阶段**：D42a（Transport 事实调查）已于 2026-12-06 完成，证据见 `phase0-recon.md` §4.4.1；下一步 D42b 按（请求准入/变体 Key/响应准入/存储表示/HIT 回放）五项契约整体评审，基线为保守候选方案（缺失/空 AE 先一律旁路），经维护者确认后才翻 Accepted；未确认前不启用依赖 AE 的缓存写入/HIT。禁用 Transport 压缩需改白名单外的 `ingress/origin_service.go`，不在 M0 擅自做。
- **D43 仍为 Proposed，是 T1 多来源 merge 代码的阻塞门**：CFG-006 来源顺序已定，但字段级覆盖/整对象替换及规则列表语义未定。可以先写各来源独立解析和真实启动门控测试；未确认前不写多来源 merge 代码。实现方向倾向字段级覆盖 + 规则整体替换，采用独立部分配置层（`ConfigLayer`）而非把运行时 `Config` 指针化；机制实现前须确认。
- **D44 已确认 Accepted（2026-12-06）**：v1 规则匹配仅限请求阶段属性，响应头规则匹配条件延期至 v2；JSON 与 YAML 均支持 `request_headers`（JSON 解析已落地）。T2 据此实现；响应头安全准入由 T3 响应准入负责，不受影响。

## 2. 最小实现（M0：本地/受控试点，不是可发布 v1）

目标：仅对显式配置的 GoToSocial `/assets/` 类静态路径提供可验证的磁盘缓存垂直切片；不把试点结果称为 v1 或生产就绪。

### M0 必须包含

- 缓存总开关默认关闭；只在本地显式规则打开的 host/path 生效。M0 部署使用环境变量/独立规则文件；T1 完成真实启动接线、CFG-006/007 文件与 CLI/主配置来源测试。D43 确认前可做来源单独解析和门控测试，但不得写合并实现；请求未匹配默认旁路。
- 只处理 GET/HEAD。带 Cookie、Authorization、Signature、Range/If-Range、Upgrade 的请求旁路；未匹配、API、`/fileserver` 默认关闭。
- 响应安全准入：只存允许的 200/203/204；Set-Cookie、private/no-store、`Vary: *`、未知/超限 Body、SSE、Trailer 等不存；遵守已确认的 D42 表示协商策略。
- 正确解析 Cache-Control、Vary、Age 和响应头；Cache-Control 不能用逗号简单切分；固定/动态 hop-by-hop 字段剥离后不存储、不回放。
- 磁盘 Body + JSON 元数据；原子提交、启动恢复、大小/对象限制和最小故障注入；失败时不得命中半成品。
- 单请求 MISS 流式写入；下一次请求 HIT；同 Key 并发 MISS singleflight，等待者可取消且有上限。
- ETag/Last-Modified 条件再验证：304 保留 Body/过滤后合并头，200 重新准入后替换；失败不覆盖旧对象。
- 为 MVP 明确关闭 stale serving：使用 `TUNNEL_CACHE_DEFAULT_GRACE=0`、简单规则 `TUNNEL_CACHE_GRACE=0`、`TUNNEL_CACHE_SERVE_STALE_ON_ERROR=false`、`TUNNEL_CACHE_ALLOW_STALE_ON_500=false`、`TUNNEL_CACHE_MAX_STALE=0`；失败直接回源/返回 origin 错误，不以 stale 隐藏错误。M0 试点配置同时显式保持 `TUNNEL_CACHE_PROBE_ENABLED=false`、`TUNNEL_CACHE_ADMIN_ENABLED=false`、`TUNNEL_CACHE_METRICS=false`、`TUNNEL_CACHE_X_CACHE_HEADER=false`、`TUNNEL_CACHE_IGNORE_NO_CACHE=false`，不配置 `TUNNEL_CACHE_CLOUDFLARE_TTL`。M0 不支持的显式功能配置不得静默忽略。
- 结构化日志遵守隐私规则；不输出 Body、Cookie、Authorization、Signature、完整 query 或源站内部路径。`X-Cache` 默认关闭。

### M0 明确不交付

- 不开启 `/fileserver`，不做 PROBE/EDF/后台扫描。
- 不提供 Admin/PURGE/BAN、不承诺 stale/Grace/Keep-on-error、不做 D21 Cloudflare 响应头注入；这些不能以“配置字段已存在”宣称支持。
- M0 是试点，不通过发布验收；CFG-006/007、LIFE-001/002 属于 M0 必须通过的配置/启动门槛；完整指标、Admin、LIFE-003/004、T8/T10/T11、T14 和 GitHub workflow 仍须在完整 v1 阶段补齐。

## 3. M0 工作排期（单实现者）

区间单位为 person-day；建议按周检查，不预定具体日期。

| 阶段 | 估时 | 范围与主要文件 | 测试与退出条件 |
| --- | ---: | --- | --- |
| P0：基线 | 0.5–1 天 | 在 `main` 对当前源码重跑 `verify.sh`，记录目标 commit 和现有差异；复核组装与补丁边界。 | 锁定 commit、组装、patch boundary、基线 build/test/race/vet 可复现。 |
| T1a：配置来源测试 | 0.5–1 天 | 补真实 `prepareTunnelConfig` 启动集成和各来源独立解析/加载测试；暂不写多来源合并。 | 默认关闭、YAML/JSON file-only 加载、已 Accepted 的显式 false、非法字段、文件重启生效、CFG-008 边界；不对未决部分 merge 写最终值断言。 |
| D43：配置合并语义门 | 0.5–1 天 + 维护者确认 | 决定高优先级来源按字段覆盖还是整对象替换；明确 rules list 是替换或其他获批语义；确定显式空列表和校验时机。 | 用部分字段、规则列表、缺失/false/零/空值、错误覆盖场景确定最终 Engine `Config`；未确认不接 CLI/main merge。显式 `TUNNEL_CACHE_ENABLED=false` 仍按 CFG-GATE-003 固定覆盖。 |
| T1b：配置来源接线 | 1–2 天 | 按已确认 D43 接 CLI > env > standalone file > main config > default，并保留 CFG-004 冲突检查；若 D43 未确认，此阶段停止在 merge 实现前。 | 来源逐对覆盖、部分来源只给一字段、规则列表语义、显式 false/零/空值、10+ 规则和 CFG-008、最终 Engine Config、配置错误 fail-fast、存储错误按 LIFE-002 降级。 |
| D42：压缩语义决策门 | 1–2 天 + 维护者确认 | 保留 Transport 默认行为，先用 `.build` 中同包临时测试夹具调用实际 `newHTTPTransport`，由 `httptest.Server` 记录源站线上 Header map（检查键存在性和值）；不改 tracked upstream/patch。 | 覆盖缺失、显式空值、gzip、identity、`gzip;q=0`、`br, gzip`；源站 gzip/identity 响应矩阵（gzip 请求→identity 响应、identity 请求→gzip 响应）；Transport 后 Body/headers/CL；断言 MISS/HIT 客户端 Body/CE/CL。M0 推荐保守旁路：只缓存可证明一致的请求；确认前无 AE 相关写入/HIT。 |
| T2：键、匹配、请求准入 | 1–2 天 | 建议 `key.go`、`matcher.go`、`policy.go`；保留 `rules.go` 做配置解析。匹配仅限请求阶段属性（D44 Accepted）；响应头规则条件不在 v1。 | HTTP/2/QUIC 形态、Host/端口/IPv6、escaped path/raw query、路径边界、首条匹配；请求头条件各组合及 YAML/JSON 解析一致；身份头/Range/Upgrade/未匹配旁路。相关纯函数测试通过。 |
| T3：HTTP 表示和响应准入 | 2–3 天 | `cachecontrol.go`、`response_headers.go`、`vary.go`、`freshness.go`；`engine.go` 只负责流程编排。 | Cache-Control 表驱动语法与保守策略；hop-by-hop 固定字段及 Connection 动态字段剥离；Vary/AE、RFC Age/freshness、状态码/长度准入；`go test ./cache/...`。 |
| T4：存储、恢复、索引 | 2–4 天 | `store_fs.go`、`metadata.go`、`store.go`、`recover.go`、`index.go`、`evict.go`、`lease.go`，按职责拆分。 | `t.TempDir` + `StoreFS` failpoints：写/rename/fsync/磁盘满/损坏/中断/重开/符号链接/权限；旧 generation 不损坏；恢复不命中半成品；初始化失败按 LIFE-002 禁用缓存且 Tunnel 继续。新状态逻辑用 `Clock`。 |
| T5：单请求 MISS 写入 | 1–2 天 | `tee.go` + 最小 `engine.go` 接线。 | 首次请求仍流式回源；读至 EOF 才提交；中断、Body 错误、长度不符、超限不提交；内存有界；HEAD/204 语义固定。 |
| T6：HIT + 并发合并 | 1–2 天 | `flight.go`、`engine.go`、必要的 index read API。 | MISS 后第二次 HIT 且 origin 不再调用；100 并发同 Key 只回源一次；等待者取消/上限；leader 失败或不可缓存响应不共享；`go test -race ./cache/...`。 |
| T7：条件再验证 + `/assets` 试点 | 1–2 天 | `revalidate.go`，以及组装二进制的本地 GoToSocial smoke。 | ETag/Last-Modified、304 保留 Body/过滤头、200 替换、5xx 保留、validator 不跨 variant；确认 `/assets` no-cache 行为与 D24 一致。 |
| M0 总验收与 review | 1–2 天 | 更新测试状态；独立只读 review；修复 High 并登记/解决 Medium。 | 目标测试、`go test ./cache/...`、race、vet、覆盖率关键路径、`./scripts/verify.sh 2026.3.0`、GoToSocial `/assets` smoke、门禁通过。结果写入 `verification.md` 并关联当前提交。 |

**M0 估算：约 12.5–24 person-days，即单人约 3–5 周。** T1a/T1b 和 D43 设计工作已计入；D42/D43 维护者决策等待、文件系统平台差异或 GoToSocial 环境准备不计入 person-day，可能延长日历周期。每周末按实际完成和失败原因重新估算，不以截止日期跳过安全/测试门槛。

### 周级安排建议

- **第 1 周：** P0 基线；T1a 各配置来源解析/启动门控测试；维护者确认 D43 合并语义后开始 T1b；并行做 D42 Transport 试验。D43 未确认时不写多源合并，D42 未确认时只做不依赖 AE 的纯函数/旁路测试，不启用相关缓存写入或 HIT。
- **第 2 周：** T2 key/规则/请求准入；T3 Cache-Control、hop-by-hop、Vary、freshness 测试先行。
- **第 3 周：** T4 store/recovery 故障注入；通过后做 T5 MISS tee。
- **第 4 周（必要时第 5 周）：** T6 HIT/singleflight、T7 conditional revalidation、GoToSocial `/assets` smoke、独立 review 和 M0 门禁。

## 4. 完整 v1 的后续排期

M0 通过只允许进入受控试点；**不是发布许可**。下表 R1–R5 合称 M1（完整 v1 发布完成阶段），按 M0 实测再细化估时：

| 阶段 | 主要增量 | 验收 |
| --- | --- | --- |
| R1：T8 stale/refresh | Grace/Keep、允许错误 stale、max_stale、有界刷新。 | fakeClock 边界；401/403/404/410 不 stale；must-revalidate；错误分类、并发刷新和取消。 |
| R2：T10 管理与观测 | Admin/PURGE/BAN、generation、完整 metrics、生命周期与 SIGTERM。 | ADMIN/OBS/LIFE-003/004、race/vet、日志扫描、低基数指标、在途 purge 不复活。 |
| R3：T11 强化与性能 | 故障注入、上游升级回归、资源/恢复基准和运维文档。 | 崩溃恢复、磁盘满、文件损坏、负载下有界；覆盖率按关键需求核对。 |
| R4：T14 与应用验收 | D21 `Cloudflare-CDN-Cache-Control`（默认关闭）；GoToSocial 真实 `/assets`，确认 `/fileserver` 零读写；上游 HTTP/WebSocket/TCP 回归。 | CF-001/002、GTS-001/002/004/005、上游回归；不把未确认的 `/fileserver` 风险纳入默认规则。 |
| R5：发布基础设施 | 配置 remote 后落地 Actions、上游同步、漏洞扫描、Release、产物校验和回滚流程。 | UPSTREAM-001..012；所有发布门槛通过；人工批准后发布。 |

R1–R5（M1）粗估另需 **10–18 person-days**，需要在 M0 结束后依据实际 Store、Transport、平台和 E2E 工作量重估。T9 PROBE、D34–D36 不在本次 v1 计划内；D35/D36 实现前须各自单独安全评审（缓存欺骗 / 管理面暴露），D34 随 T15 评估。D42 或 D43 未确认、或任一适用 v1 发布门槛未过时不得发布。

## 5. 库选择、测试命令与文件规模

### 库与标准库

v1 **不增加直接依赖**。沿用 `docs/architecture.md §2.1` 与 `implementation-plan.md §23.6`：Go 标准库；已有 `zerolog`、`prometheus/client_golang`、`yaml.v3`。不引入 Souin、bbolt、Badger、Otter、Redis、客户端 HTTP cache 库、`testify` 或 mock 框架。T9 若获批才评估 `container/heap`；新增直接依赖须先更新 ADR 并获维护者确认。

### 每个阶段的测试门禁

1. 先加可在缺失/错误实现下失败的测试；用表驱动、`fakeClock`、`StoreFS`、`fakeOrigin` 和 `httptest.Server`。禁止用 `time.Sleep` 测时间边界。
2. 每次修改仓库根 `cache/` 后重组装，再在 `.build/2026.3.0/` 跑目标测试和 `go test ./cache/...`；并发阶段加 `go test -race ./cache/...`，相关包跑 `go vet ./cache/...`。
3. M0/M1 每个里程碑从仓库根运行 `./scripts/verify.sh 2026.3.0`；其后运行 GoToSocial/上游集成验收。已知 ICMPv6 用例只按 `AGENTS.md` 指定 skip，不扩大 skip、不改上游测试。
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

- 现在可进行本地排期、测试设计和 P0 基线复跑；本地 `main` 无 remote 不阻止本地实现，但 PR、Actions 和 Release 无法落地，需维护者配置 remote。
- 第一项工作：在 `main` 对当前源码重跑 `./scripts/verify.sh 2026.3.0`，记录目标 commit；随后做 P0 配置启动链路测试。
- 第二项工作：D42 `httptest` 设计测试；测试只采集证据，不自行决定 Option 1/2/3。维护者确认后，才进入 T2/T3 cache runtime。
- 若 D42 未决，允许继续不依赖 AE 的配置、测试替身和存储设计评估；不得把未经确认的 AE variant 用于可缓存响应 HIT。
- 本排期与本文件、测试矩阵均为工作区文档改动，尚未提交；没有改动运行时代码。