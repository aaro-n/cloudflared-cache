# cloudflared-cache 文档索引

本目录是项目的执行文档集。目标不是描述“一个想法”，而是让 AI 编程代理和人类维护者都能按同一套约束实现、测试和发布。

## 状态图例

| 状态 | 含义 |
| --- | --- |
| Accepted | 已确定，可以直接实现 |
| Proposed | 有推荐方案，但需要用户/维护者确认 |
| Deferred | 明确不在第一版实现 |
| Abandoned | 已放弃，不纳入项目范围，保留历史记录 |
| Pending | 已规划的验收/发布验证工作尚未执行（不是未实现产品功能） |
| `Superseded` | 被新决策取代，仅保留历史 |

## 文档地图

| 文档 | 作用 | 权威性 |
| --- | --- | --- |
| `feature-status.md` | **当前功能状态总表、Abandoned 范围收敛与 0.1.0 阻断（含证据清单）** | **状态汇总（当前权威）** |
| `ai-development.md` | AI 协作方法与边界：TDD、详细日志、多 agent review、风险分级、验证和 DoD | 方法基线 |
| `cloudflared-cache-ai-agent-spec-v0.1.0.md` | 缓存功能的汇总执行草案；与 Accepted 决策冲突时不具权威性 | 补充草案，待一致性核对 |
| `requirements.md` | 合并规范 v0.1.0、讨论增量和 GTS 实测后的需求目录 | 需求基线 |
| `decisions.md` | 架构决策记录（D1-D65），含状态和理由 | 决策基线 |
| `architecture.md` | 组件、数据流、状态机、接口、存储、并发、依赖白名单 | 设计基线 |
| `static-cache.md` | 静态文件/目录缓存定位、设计参考、与 cloudflared 的结合、与 nginx 的差异 | 产品定位基线 |
| `rule-model.md` | Cloudflare Cache Rules、CloudFront cache policies/behaviors 的对比与规则模型 | 规则设计参考 |
| `config-reference.md` | 完整配置字段、环境变量、默认值、校验、示例 | 配置基线 |
| `gotosocial.md` | GoToSocial 真实响应头、隐私语义、预设、待确认问题 | GTS 适配基线 |
| `security.md` | 威胁模型、跨用户泄漏、键污染、探测 SSRF、管理接口、存储安全 | 安全基线 |
| `phase0-recon.md` | cloudflared 2026.3.0 的实测调用链和接入点 | 勘察证据 |
| `implementation-plan.md` | 分阶段任务、文件清单、当前准备度、逐步实施与验证手册 | 执行计划 |
| `schedule.md` | MVP/发布版范围、人员假设、person-day 排期、测试门禁与文件预算 | 排期计划 |
| `testing.md` | 单元/集成/故障注入/性能测试与验收矩阵 | 测试基线 |
| `verification.md` | 有日期的本地基线验证记录；不替代 CI/PR 证据 | 验证记录 |
| `operations.md` | Docker 部署、管理 API、指标、日志、升级、排障 | 运维基线 |
| `upstream-maintenance.md` | 上游跟踪、补丁白名单、CI、分支、AI 边界 | 维护基线 |
| `architecture-review/README.md` | 只读架构审查：RFC 标准、参考实现、标准库/库、cloudflared 接入与最小实现；不改决策 | 审查记录 |
| `../references/README.md` | 只读参考源码（Nginx、Varnish、Caddy、Souin）清单与浅克隆同步方式；不参与构建 | 参考清单 |
| `file-size-gate.md` | 单文件规模门禁（`cache/`、`scripts/`、`.github/` 等自有代码），阈值、例外、CI 接入；接入方式为 patches + CI 组装 | 工程约束基线 |

## 完成度

- 2026-12-12：D51 基线切换为 cloudflared `2026.12.0` / commit `735442ba...` / Go `1.27.4`；D52 冻结 T4 存储设计；PD-01 B 与 PD-18 已 Accepted；T4 测试矩阵冻结。
- 2026-12-19：D59 发布系统契约冻结（0.1.0 上游基线 `2026.12.2` / commit `73fc76df...` / Go `1.27.5`，项目版本与上游版本分离，候选记录与同 digest 人工审批晋升）；详 `review/release-system-freeze.md`。
- 2026-12-20：阶段 2C-0 发布设计修订（待独立复审）：D59 修订正式发布顺序为 `formal_tag_created → formal_tag_digest_verified → release_created → latest_updated`，新增 `publication-progress-v2` 并保留 v1 历史只读语义；采用方向 A 分离 Release 发布前快照与最终 `published`/全 completed progress，区分 GHCR OCI image tag 与 Git project tag，明确 `release_created` 失败分类与 finalization 重试；详 `review/phase-2c-design-freeze.md`。
- 2026-12-24：D58 诊断可观测性（`X-Cloudflared-Cache` 三态标头与关键结构化日志）实现并通过独立复审/定点修复（`Implemented / VPS Validation Pending`）；D60/D61 发布流程收敛后，统一 `.github/workflows/pipeline.yml` 于 2026-12-24 完成远程验证；历史记录称 v0.1.0 正式发布、GHCR/Digest、Candidate → Promote → Immutable Release 已于 2026-12-23 完成首次远程验证，但 2026-12-25 发布状态对账发现远端无 Release/无 tag，该组声明降级为 `Blocked（待核实）`（详见 `feature-status.md` §4.2a）。2026-12-25 D63 修正统一 pipeline 边界（移除 `publish-latest`/`mode=latest`），D64 进一步确定正式发布入口与定时更新边界：正式镜像以 tag 为标准且必须已有正式 Release，`release: published` 触发 Candidate 并经 Promote 审批；移除手动 `mode=candidate`；`schedule` 解析最新正式 Release，在 `latest` 镜像存在且上游 stable 变化且 verify+AI gate 通过后直接发布跟随上游的 `latest` 与 `v<CF>-<PROJECT>`/时间戳标签（不碰正式项目 tag/Release，不经过 Environment）。当前残余 `Pending`：T13 最小真实环境验证、D58 VPS 验证、漏洞扫描、T11 完整 v1 强化/性能门禁、D64 远程复验；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。
- 2026-12-25（Phase D 修复）：PD-06A 失效完整性加固（reader 屏障 + 持久化失效意图 journal + 互斥 must-revalidate 标记 + 双失败 body 营救，修复删除失败后旧对象 HIT、重启复活与三重 I/O 失败+崩溃的重启边界，见 `cache/store_invalidation_journal.go`、`cache/pd06a_fault_test.go`、`cache/pd06a_journal_test.go`）；实现请求 `Cache-Control: no-cache` 强制再验证（RFC 9111 §5.2.1.4 advisory，复用 T7，见 `cache/f022_request_no_cache_test.go`）；修正 decision-register PD-01 过时状态、findings F-022/F-028 分类与 AGENTS.md/testing.md §7 版本基线（统一为 2026.12.2 / Go 1.27.5 / commit `73fc76df`）；发布状态对账见上。
- v0.2.0 文档初稿已完成：需求、决策、架构、配置、GTS、安全、测试、运维、上游维护。
- v0.3.0 增补：静态缓存模型与设计参考，明确项目是静态文件/指定目录缓存，不追求 nginx 兼容。
- v0.4.0 增补：环境变量简单目录模式（`TUNNEL_CACHE_HOSTS`/`PATH_PREFIXES`/`EXTENSIONS`/`TTL`），与 JSON 规则模式互斥。
- v0.5.0 增补：环境变量/文件配置的 OS 限制、配置大小保护、10+ 站点建议。
- v0.6.0 增补：Cloudflare Cache Rules 与 CloudFront 规则模型对比，明确规则顺序、TTL 和 cache key 取舍。
- v0.7.0 增补：确定上游接入方式为 Fork + 小补丁白名单，否决 `-overlay` 全文件副本；单文件门禁定稿。
- v0.8.0 增补：文档路径统一到 Fork 模块内 `upstream-cloudflared/cache/`；单文件门禁新增 `include_dirs`，确保 `upstream-cloudflared/cache/` 不被误排除；清理 `hook/`、overlay 残留。
- v0.9.0 增补：确定发布形态（Fork 单仓库 + GitHub Releases + 官方镜像固定 digest + COPY 二进制），记录 D39。
- v0.10.0 增补：改为“仓库不保留上游代码”的组装模型（D40）：CI 按 tag+commit 拉取上游、复制 `cache/`、应用 `patches/`；发布仍到 GitHub Releases（D41）；D37/D39 标记 Superseded。
- v0.11.0：配置解析/引擎骨架和 4 个上游接入补丁进入代码树；单文件门禁、组装脚本可用。旧记录中的“T2”指接入集成，不是 `implementation-plan.md` 的 T2（键、规则匹配与请求准入）。缓存数据路径仍未实现。
- v0.12.0：新增 `ai-development.md` 与仓库级 `AGENTS.md`，把播客方法（TDD、详细日志、多 agent review、plan/goal、DoD）固化。
- v0.13.0（2026-12-10）：实现计划 T2 的 Base Key、第一条规则匹配与请求安全准入（`key.go`、`matcher.go`、`policy.go`）；enabled 时只记录准入决定并透传，仍无 lookup/store/HIT。
- v0.13.1（2026-12-10）：T2b Vary 运行时身份计算（`variant_runtime.go`）；复用 T2a 预算/Hash 与 T2 的规范化 AE，结果暂不消费、不新增生产日志，Engine 仍纯透传。
- v0.13.2（2026-12-10）：T3a 响应准入纯函数（`response_admission.go`、`parseCacheControlPolicy`）；三态判定、CE 保守 undecidable、Trailer pending、`no-cache` 与 `no-store` 分离；不接 Engine、不读写缓存、不开放 HIT，无生产日志。独立只读复审无 High，Medium 已修复。
- v0.13.3（2026-12-10）：T3b Freshness/Age 纯函数（`freshness.go`）；`s-maxage > max-age > Expires-Date > RuleTTL`、禁用启发式、Age 取首/非法忽略/`2^31` 饱和、复用资格与 T3a 非放宽契约；不接 Engine、不读写缓存、不开放 HIT，无生产日志。独立只读复审无 High/Medium。
- v0.13.4（2026-12-10）：T3c 响应头过滤与可缓存快照（`response_headers.go`、`response_snapshot.go`）；过滤固定/动态 hop-by-hop 与代理专属头、校验 `resp.TransferEncoding`/协议/CL、Trailer 区分声明/条目/pending、Set-Cookie/CE/Uncompressed 过滤前拒绝；深拷贝且不读 Body。不接 Engine、不读写缓存、不开放 HIT。独立只读复审无 High，Medium 已补测。
- v0.13.5（2026-12-10）：T3d Engine 响应管线接线（`pipeline.go`、`engine.go`）；eligible 请求按 T2b→T3a→T3b→T3c 形成候选并丢弃，注入时钟采样与 panic fail-open；逐字段证明 enabled 与原始 passthrough 等价；无写入、无 HIT、无新日志。独立只读复审无 High，Medium/Low 已处理。
- v0.13.6（2026-12-11）：D50 Accepted（PD-15 方案 C1）：v1 缓存身份使用固定 scheme token，XFP/URL.Scheme 不决定身份；`keyDefaultPort=443`；`baseKeyVersion=v2`；D16 Superseded，PD-15 accepted，E-001 降为信息性，A-01 retired。D50 已实现（提交 `cf55a72`）；HIT 仍关闭。
- v0.13.0：同步当前实现阶段和已确认决策；区分目标测试矩阵与现有可执行用例；补齐组装测试命令、覆盖率范围及文档-only DoD。独立只读 review 未发现 High/Medium；未完成的集成测试与 CI 项明确标为待补。
- v0.14.0：将播客中的 AI 经验抽象为通用方法与约束，覆盖风险分级、上下文、编码与数据审计反馈循环、遗留系统、人工责任和成本/质量试点；明确通用风险分级不得放宽仓库既有门槛。
- v0.15.0：加入 `cloudflared-cache-ai-agent-spec-v0.1.0.md` 汇总草案；标明它与现有 Accepted 决策的冲突，避免成为第二套隐式权威规范。
- v0.16.0：在架构文档中加入依赖白名单与候选库评估规则；明确 D4 存储边界、现有日志/指标依赖和未经批准不得 `cache/` 直接依赖。
- v0.17.0（2026-12-06）：按当前代码和 Accepted 决策更新 `implementation-plan.md`，加入就绪度快照、逐步实施/验收顺序、故障定位方法和依赖选择理由；将 PROBE 排除在 v1 路径之外，并调整 T3/T5/T6/T7 的依赖顺序。
- v0.18.0（2026-12-06）：记录 D42 Proposed：先实测锁定上游 Transport 的 Accept-Encoding 线上语义，再确认 variant 策略；补充 Cache-Control 严格解析、hop-by-hop 响应头过滤和标准库优先映射/测试规格。
- v0.19.0（2026-12-06）：新增 `schedule.md`，区分不可发布的最小 MVP 试点和完整 v1，列出单人假设下的 person-day 区间、里程碑、测试/库/文件规模与阻塞条件。
- v0.20.0（2026-12-06）：新增 D43 Proposed，明确 CFG-006 来源优先级尚未定义字段级/整对象合并和规则列表语义；将其列为 T1 启动配置接线前置门。
- v0.21.0（2026-12-06）：文档-代码对齐：回填 `config-reference.md` 校验表（所有规则需 path、token 0600 强制、enabled 需规则、空 host listen、scheduler 枚举）与实际尺寸/时长解析语法；修正 D34 与 Proposed 状态矛盾的措辞；T1 补丁清单与组装目录示例改为“0002 预留未应用”；架构章节号消除跳号。代码侧新增 `probe.scheduler` 枚举校验（CFG-005）并从决策日志移除白名单外 `method` 字段（OBS-003）；新增 disabled 透传无日志回归锁。
- v0.22.0（2026-12-06）：RULE-001 范围修正：v1 规则匹配仅限请求阶段属性，响应头规则匹配条件延期至 v2，新增 D44 并经维护者当日确认 Accepted；JSON 规则补齐 `request_headers` 解析（与 YAML 语义一致）；同步 requirements/testing/config-reference/implementation-plan/schedule。响应头安全准入不变，由响应准入（T3）独立执行。
- v0.23.0（2026-12-06）：按维护者评审细化 D42/D43：D42 拆分为 D42a（Transport 事实调查，已于当日用真实 `newHTTPTransport` + `httptest` 完成并记录于 `phase0-recon.md` §4.4）与 D42b（缓存契约决策）；加入表示边界三协商点、存储表示/响应头重建问题与分层测试要求。D43 加入 ConfigLayer 方向（不指针化运行时 Config）与未决问题（CLI 覆盖范围、null/空值语义、字段同步防漂移）。D34–D36 补充延期与专项安全评审要求。
- v0.24.0（2026-12-06）：D42b 契约结构定稿：五项契约（请求准入/变体 Key/响应准入/存储表示/HIT 回放）必须整体评审；登记保守候选基线（缺失/空 AE 先旁路）；区分响应编码校验与变体 Key 两个独立判断；要求 CE 可接受性为独立纯函数 + 表驱动测试。D43 解析器探针完成（YAML/JSON 字段显式状态/null/重复键/大小写行为实测，见 verification.md），探针不修改正式 Config。
- v0.25.0（2026-12-06）：维护者裁决入库：D42 Accepted（含 D42b 缓存表示契约；变体 Key 修正为保留 q 值与 wildcard 的规范化完整协商指令，集合归并方案否决；CE 可接受性按 RFC 9110 §12.5.3 并区分协议可接受性与实现支持范围；HIT 二次校验失败回源；CL 一致性检查；representation 属 schema 版本）；D43 Accepted（ConfigLayer + 前置严格校验：JSON 重复键/严格小写键名/null 拒绝、严格校验限定在缓存配置子树、空缓存配置文件视为 {}、CLI 仅显式 flag、反射同步测试）。当前待决仅剩 D34-D36（后续增强）。
- v0.26.0（2026-12-13）：D55 Accepted（Cache Best-Effort 失败策略）：所有 Cache 专属配置/规则/Engine/Store 初始化错误改为“禁用 Cache + Warn，Tunnel 继续”，不保留 fail-fast 例外；解析器保持严格，Cloudflared 自身配置校验不变；`Metrics` 采用显式设置标记，不改默认值。同步 requirements（CFG-003/004/005/007/008/009、LIFE-002 补注、新增 LIFE-005）、implementation-plan、architecture-review/03、config-reference、operations/security/static-cache/architecture/testing。
- 待代码实现后回填：真实指标名、错误码、测试文件路径、性能实测数据。
- 已确认：`decisions.md` 第 3 节的 6 项决策于 2026-12-05 按推荐改为 Accepted。
- `file-size-gate.md` 已定稿：单文件门禁 Accepted；接入方式采用 patches + CI 组装（D40），`-overlay` 全文件副本方案已否决。

## 建议阅读顺序

### AI 编程代理

先读 `ai-development.md`（工作方法与完成定义），再按下面顺序：

1. `requirements.md`：确认不可违反的原则和验收条件。
2. `static-cache.md`：确认“静态文件/指定目录缓存”的核心定位和项目结合方式。
3. `rule-model.md`：确认规则匹配、TTL、cache key 的设计取舍。
4. `decisions.md`：确认哪些已经定案，哪些不能自行猜测。
5. `security.md`：确认安全边界和禁止事项。
6. `phase0-recon.md` + `architecture.md`：确认真实代码接入点。
7. `config-reference.md`：实现配置和校验。
8. `implementation-plan.md`：按任务顺序实现，先测试后代码。
9. `cloudflared-cache-ai-agent-spec-v0.1.0.md`：作为汇总草案阅读；逐项核对正式需求和决策，不能替代 Accepted 基线。
10. `testing.md`：补齐测试和验收。
11. `upstream-maintenance.md`：不要破坏补丁边界。
12. `file-size-gate.md`：门禁覆盖 `cache/`、`scripts/`、`.github/` 等自有代码，排除 `.build/`；新增自有目录默认受检。

### 人类维护者

1. 根目录 `README.md`：项目定位和当前状态。
2. `gotosocial.md`：先决定 `/fileserver` 是否值得缓存。
3. `decisions.md`：确认待定决策。
4. `operations.md`：部署和运维。
5. `upstream-maintenance.md`：长期维护方式。

## 来源与冲突处理

需求来源按优先级：

1. `requirements.md` 中的安全原则和验收条件。
2. `decisions.md` 中状态为 Accepted 的决策。
3. 原始规范 v0.1.0（聊天中提供）。
4. 讨论对话中的增量要求。
5. `gotosocial.md` 中的源码实测事实。

原始规范 v0.1.0 的原文未单独入库；`requirements.md` 是其合并后的执行版本，保留了需求编号和验收条件。

冲突处理规则：

- 安全原则优先于命中率和性能。
- 实测事实优先于讨论中的假设。
- 未确认的决策不得由 AI 代理自行拍板；必须标记为 Proposed 并请求确认。
- 如果上游代码与勘察报告不符，先更新 `phase0-recon.md`，再改实现。

## 当前状态（2026-12-25，范围收敛与首次发布验证后；D64 正式发布入口与定时更新边界）

- **功能状态与能否交付以 [`feature-status.md`](feature-status.md) 为准**。项目已完成范围收敛：只保留已实现功能及其验收证据，未实现的计划功能全部标记 `Abandoned`，不再作为 Pending / Planned / Required 工作。
- 已实现/已验收：配置与引擎骨架、T2/T2b、T3a–T3d、D50、T4a–T4f、T5、T5b、T6、T7、F8、D55/F1、CFG-006；其中 T5b/T6/T7/F8/D55-F1/CFG-006 已 `Accepted`（2026-12-17 独立复审/最终独立复审）；D58 诊断可观测性已实现（`Implemented / VPS Validation Pending`）；身份链 ACC-2A（仅方案）/ACC-2B-1/2/3 已 Accepted。
- 本地测试（`go test ./cache/...`、buildmanifest/imageidentity 测试、`scripts/test-ci-scripts.sh`、`check-decisions.sh`、file-size）已于 2026-12-17 验证通过；真实 GitHub Actions、GHCR 镜像构建/推送/Digest、Candidate → Promote → Immutable Release 与只读 upstream-check 历史记录为于 2026-12-23 完成首次 `v0.1.0` 远程验证（2026-12-25 对账待核实，见 `feature-status.md` §4.2a）；统一 pipeline 于 2026-12-24 完成远程验证；2026-12-25 D63→D64 修正正式发布入口与定时更新边界（`release: published` 触发 Candidate、移除 `mode=candidate`、`schedule` 验证通过后直接发布跟随上游的镜像标签），D64 仅为本地实现与离线测试，尚未远程复验。
- 已放弃（`Abandoned`，详见 `feature-status.md` §4）：ACC-2B-4 运行时容器身份验证（保留 v1–v16 历史设计，不冻结、不实施、不采集 fixture、不解决 §5.4）；ACC-2C/ACC-2D；T8（Grace/Keep/stale/后台刷新）、T9（PROBE/EDF）、T10（Admin/PURGE/BAN/完整指标/X-Cache）、T14（Cloudflare-CDN-Cache-Control 注入）、T15/D30/D34–D36；SBOM 自动生成、cosign、SLSA、多架构。显式配置这些字段会按 D55 触发 `config_unsupported` 并禁用 Cache（见 `feature-status.md` §4）。
- 尚待执行的验收/发布验证工作（`Pending`，非产品功能，不标 Abandoned）：T11 完整 v1 强化/性能门禁（完整 v1 阶段，不是 0.1.0 准入条件）、T13 最小真实环境验证（GoToSocial `/assets` smoke、`/fileserver` 零读写；完整 T13 E2E 属后续范围）、D58 VPS 真实环境验证、漏洞扫描；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除。
- E-003 / PD-02 / PD-04：PD-02/PD-04 决策保持 `Accepted`，`evidence_status` 历史事实仍为 `needed`（未取得，不得声称已取得）；E-002/E-003 外部采样执行不再属于 0.1.0 工作范围，不作为 0.1.0 交付阻断。
- 0.1.0（M0 受控试点）准入仍为 `Blocked`：功能验收与首次发布流程验证已完成；仍待 T13 最小真实环境验证与 D58 VPS 验证等 `Pending` 项；不将已 Abandoned 项或未执行的验证当作已完成门禁。
- 以下 2026-12-17 / 2026-12-15 / 2026-12-12 “当前状态”段为历史快照，保留原文；若与本节或 `feature-status.md` 冲突，以本节与 `feature-status.md` 为准。

## 当前状态（2026-12-15，历史快照）

- 配置接入（T-CFG6-1..7-LG 已验收）：`SetupWithSources` 接入主配置 `cache:`、CLI `--cache-config`/env 文件选择、独立文件与环境变量来源；实现跨来源 `CFG-004`、派生显式 Set 标记与 `TUNNEL_CACHE_*` 日志脱敏；独立文件空内容按 D43 视为 `{}`；`patches/0002-config.patch` 已生成并应用。
- 配置接入完成不代表缓存运行时已开放：真实 `ReadConfigFile → Configuration.Cache → SetupWithSources` 与 `prepareTunnelConfig` 端到端集成测试仍待 M0 集成验证；C6-MC-10 等集成证据待补；HIT/MISS 仍关闭。
- 日志脱敏按 B-4 边界验收：纯函数测试、委托代码审查与现有 tunnel 测试；未新增真实 `zerolog` 输出端到端回归测试。

## 当前状态（2026-12-12，历史快照）

- 基线（D51）：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`；本机默认 Go 1.24.4，使用 `GOTOOLCHAIN=go1.27.4`。
- 已完成（代码）：配置/引擎骨架、D43 配置层机制（未接线）、T2 请求 Base Key/规则/请求准入、T2b Vary 运行时身份、T3a 响应准入、T3b Freshness/Age、T3c 响应头过滤与快照、T3d Engine 管线接线（纯 passthrough）、D50 固定 scheme 身份。
- 已完成（设计）：D52 冻结 T4 存储布局、metadata allowlist、原子发布、`none`/`sync` durability、单进程恢复与租约、Linux v1；D53 冻结 T5 单请求 MISS 写入；**D54 冻结 T6 HIT + MISS singleflight**（只服务新鲜对象、HEAD 不读缓存、按完整 objectIdentity 合并、HIT 重算 Age、等待者上限内部常量；HIT 复用请求准入、必释放读引用、singleflight 不承担正确性）。T6 已实现（待验收）。
- 已完成（代码）：T4a 对象身份、AE-only Variant `v2`、磁盘 schema/metadata allowlist、每 Variant 独立布局；T4b 临时文件、Body/metadata 原子发布、`none`/`sync` durability 与运行期失败回滚；T4c 启动扫描、metadata/Body 配对、长度与 SHA-256、孤儿/临时/旧 generation 清理、索引重建与 Ready 契约；T4d 写租约/generation fencing、读引用、Close/读错误释放、Invalidate/Evict 交错保护；T4e 容量账本、Keep/LRU 淘汰、trash/删除重试、`MinFreeBytes` 与 ENOSPC/EDQUOT/EMFILE 恢复；T6 HIT + MISS singleflight 读取路径已实现（待验收）。
- 未完成：T7 再验证、T8 stale、T10 Admin/指标、T13 GoToSocial E2E、T14 Cloudflare 头。T5b（Store 生产生命周期集成）已实现并验收；T6 HIT/MISS（D54）已实现待验收。
- 验证（2026-12-12）：在 `2026.12.0` / commit `735442ba...` / Go 1.27.4 上执行 `./scripts/verify.sh 2026.12.0` 通过（覆盖 T4a–T4f + T5 测试）；另执行 `GOTOOLCHAIN=go1.27.4 go test -count=1 ./cache/...`、`GOTOOLCHAIN=go1.27.4 go test -race -count=1 ./cache/...`、`GOTOOLCHAIN=go1.27.4 go vet ./cache/...`。当前工作区 HEAD `cf55a72` 且包含本冻结包文档改动，未提交，不是 CI artifact；合并前须在目标提交上重跑。详见 `docs/verification.md`。
- 历史文档说明：`architecture-review/`、`phase0-recon.md`、`docs/audits/`、带日期的验证/实施记录保留其原始基线，不回写；当前验收基线以 D51 和 `upstream.lock` 为准。
- 仍为 Proposed：D34 TTL clamp、D35 cache key 白名单、D36 本地 Admin 规则接口；PD-02/12/17 等在对应后续阶段决定。T9 PROBE Deferred。
- 上游 CI/每日同步 PR、漏洞扫描和完整发布流程尚未落地；当前统一 workflow 为 `.github/workflows/pipeline.yml`（D64；legacy `release-image.yml` 已于 2026-12-25 删除，历史 runs 保留）。

## 文档变更记录

| 版本 | 变更 |
| --- | --- |
| 0.1.0 | 原始 AI 编程代理执行规范 |
| 0.2.0 | 合并讨论增量、GoToSocial 实测、决策记录、配置/测试/运维/上游维护文档 |
| 0.3.0 | 明确静态文件/指定目录缓存定位，增加设计参考、项目结合方式和与 nginx 的差异说明 |
| 0.4.0 | 增加环境变量简单目录模式，明确与 JSON 规则模式的优先级和冲突处理 |
| 0.5.0 | 增加配置规模与 OS 限制、大小保护、多站点文件配置建议 |
| 0.6.0 | 增加 Cloudflare Cache Rules / CloudFront 规则模型对比与规则设计 |
| 0.7.0 | 确定 Fork + 小补丁白名单接入方式，定稿单文件门禁 |
| 0.8.0 | 路径统一为 Fork 模块内 `upstream-cloudflared/cache/`；门禁新增 `include_dirs`；清理 `hook/`、overlay 残留 |
| 0.9.0 | 确定发布形态：发布仓库为 Fork 本身、产物发布到 GitHub Releases、可选容器镜像（D39） |
| 0.10.0 | 改为组装模型：仓库不保留上游代码，CI 按 tag+commit 拉取 + `cache/` + `patches/`（D40/D41） |
| 0.11.0 | 配置解析/引擎骨架、4 个接入补丁和本地门禁；缓存数据路径未实现 |
| 0.12.0 | 新增 `ai-development.md` 与 `AGENTS.md`，固化 AI 辅助开发方法 |
