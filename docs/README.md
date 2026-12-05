# cloudflared-cache 文档索引

本目录是项目的执行文档集。目标不是描述“一个想法”，而是让 AI 编程代理和人类维护者都能按同一套约束实现、测试和发布。

## 状态图例

| 状态 | 含义 |
| --- | --- |
| Accepted | 已确定，可以直接实现 |
| Proposed | 有推荐方案，但需要用户/维护者确认 |
| Deferred | 明确不在第一版实现 |
| Superseded | 被新决策取代，仅保留历史 |

## 文档地图

| 文档 | 作用 | 权威性 |
| --- | --- | --- |
| `ai-development.md` | AI 协作方法与边界：TDD、详细日志、多 agent review、风险分级、验证和 DoD | 方法基线 |
| `cloudflared-cache-ai-agent-spec-v0.1.0.md` | 缓存功能的汇总执行草案；与 Accepted 决策冲突时不具权威性 | 补充草案，待一致性核对 |
| `requirements.md` | 合并规范 v0.1.0、讨论增量和 GTS 实测后的需求目录 | 需求基线 |
| `decisions.md` | 架构决策记录（D1-D41），含状态和理由 | 决策基线 |
| `architecture.md` | 组件、数据流、状态机、接口、存储、并发、依赖白名单 | 设计基线 |
| `static-cache.md` | 静态文件/目录缓存定位、设计参考、与 cloudflared 的结合、与 nginx 的差异 | 产品定位基线 |
| `rule-model.md` | Cloudflare Cache Rules、CloudFront cache policies/behaviors 的对比与规则模型 | 规则设计参考 |
| `config-reference.md` | 完整配置字段、环境变量、默认值、校验、示例 | 配置基线 |
| `gotosocial.md` | GoToSocial 真实响应头、隐私语义、预设、待确认问题 | GTS 适配基线 |
| `security.md` | 威胁模型、跨用户泄漏、键污染、探测 SSRF、管理接口、存储安全 | 安全基线 |
| `phase0-recon.md` | cloudflared 2026.3.0 的实测调用链和接入点 | 勘察证据 |
| `implementation-plan.md` | 分阶段任务、文件清单、当前准备度、逐步实施与验证手册 | 执行计划 |
| `testing.md` | 单元/集成/故障注入/性能测试与验收矩阵 | 测试基线 |
| `verification.md` | 有日期的本地基线验证记录；不替代 CI/PR 证据 | 验证记录 |
| `operations.md` | Docker 部署、管理 API、指标、日志、升级、排障 | 运维基线 |
| `upstream-maintenance.md` | 上游跟踪、补丁白名单、CI、分支、AI 边界 | 维护基线 |
| `file-size-gate.md` | 单文件规模门禁（`cache/`、`scripts/`、`.github/` 等自有代码），阈值、例外、CI 接入；接入方式为 patches + CI 组装 | 工程约束基线 |

## 完成度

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
- v0.13.0：同步当前实现阶段和已确认决策；区分目标测试矩阵与现有可执行用例；补齐组装测试命令、覆盖率范围及文档-only DoD。独立只读 review 未发现 High/Medium；未完成的集成测试与 CI 项明确标为待补。
- v0.14.0：将播客中的 AI 经验抽象为通用方法与约束，覆盖风险分级、上下文、编码与数据审计反馈循环、遗留系统、人工责任和成本/质量试点；明确通用风险分级不得放宽仓库既有门槛。
- v0.15.0：加入 `cloudflared-cache-ai-agent-spec-v0.1.0.md` 汇总草案；标明它与现有 Accepted 决策的冲突，避免成为第二套隐式权威规范。
- v0.16.0：在架构文档中加入依赖白名单与候选库评估规则；明确 D4 存储边界、现有日志/指标依赖和未经批准不得 `cache/` 直接依赖。
- v0.17.0（2026-12-06）：按当前代码和 Accepted 决策更新 `implementation-plan.md`，加入就绪度快照、逐步实施/验收顺序、故障定位方法和依赖选择理由；将 PROBE 排除在 v1 路径之外，并调整 T3/T5/T6/T7 的依赖顺序。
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

## 当前状态

- 已完成：Phase 0 代码勘察、GoToSocial 响应头核实、文档集整理；配置解析/引擎骨架和 4 个接入补丁已存在于代码树。
- 未完成：实际缓存路径（规则匹配、键、新鲜度、存储、命中/写入、再验证、stale、Admin、指标）及其发布验收；周期性主动 PROBE 已明确 Deferred from v1，属后续可选增强。
- AI 执行规范：`cloudflared-cache-ai-agent-spec-v0.1.0.md` 是补充汇总草案；状态码、Cookie 公开例外、HEAD 探测和配置优先级等事项须逐项遵守 `decisions.md`、`requirements.md` 和 `config-reference.md`。
- 验证状态（2026-12-06）：本仓库不含上游源码或 `go.mod`；Go 测试必须在 `.build/<tag>/` 组装后运行。本次本地会话 `go version` 为 `go1.24.4 linux/amd64`，`./scripts/verify.sh 2026.3.0` 成功，校验锁定 commit `d2a87e9b93456ad7f82417400f4209d513668487`、组装补丁、文件规模、补丁边界、`go build ./...`、相关上游包测试（按约定跳过已知 ICMPv6 用例）、`go test -race ./cache/...`、`go vet ./cache/...` 和二进制构建。详细命令与结果见 `docs/verification.md`。当前工作区无 `.git` 元数据，记录没有项目提交 hash，也不是 CI artifact；合并前须在真实 Git checkout 重跑并关联 PR/CI 记录。该验证不包含 GoToSocial E2E、性能测试或发布 workflow。缓存核心功能仍未实现；当前可执行测试主要覆盖配置解析/校验和透传骨架，不代表缓存需求通过。
- 上游 CI/每日同步、自动 PR、漏洞扫描和发布工作流尚未落地；相关文档是设计/草案，不代表已有自动化。
- 已确认（2026-12-05，按推荐）：
  - D8 探测 SLA：预算允许时尽力覆盖，暴露风险指标，不承诺绝对时限；PROBE 本身 Deferred from v1。
  - D9 404/410：若未来启用 PROBE，连续 2 次、间隔 ≥1m 才失效。
  - D10 301/308：第一版不缓存。
  - D20 `/fileserver`：默认关闭，显式 opt-in 才匿名只读缓存。
  - D21 `Cloudflare-CDN-Cache-Control` 注入：默认关闭。
  - D24 覆盖 `/assets` 的 `no-cache`：默认关闭，只做 304 验证。
- 仍为 Proposed（后续版本）：D34 TTL clamp、D35 cache key 白名单、D36 本地 Admin 规则接口。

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
