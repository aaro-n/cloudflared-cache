# 审计问题管理与决策体系

本目录把 `docs/audits/` 中的原始审计报告转化为可追溯的工程决策输入。**原始报告只读；所有修正、裁决、证据与任务都记录在这里。**

管理规范见 `decision-management.md`：对象类型、状态轴、Gate、关系与校验规则。**PD 状态唯一事实来源是 `decision-register.md`。**

> 2026-12-13：D55 Accepted（Cache Best-Effort）。本目录中所有针对 **Cache 专属配置错误** 的 fail-fast 建议/裁决（PD-07、F-053、F-054、F-061、ADJ-10 等）由 D55 取代：改为“禁用 Cache + Warn，Tunnel 继续”；历史条目保留为记录。Cloudflared 自身配置错误仍 fail-fast。
>
> **2026-12-17 范围收敛：** `docs/feature-status.md` 是当前功能状态的权威汇总。已 `Abandoned` 的未实现产品功能包括 ACC-2B-4、ACC-2C/ACC-2D、T8/T9/T10/T14 等；E-002/E-003 采样执行不在 0.1.0 范围且非交付阻断；T11/T13、真实 CI/GHCR/Release 验证、漏洞扫描等验收/发布验证工作为 `Pending`（不标 Abandoned）。T5b/T6/T7/F8/D55-F1/CFG-006 均已 `Accepted`（T7/D55-F1 为 2026-12-17 最终独立复审）；对应文件保留历史设计/评审记录。

## 1. 文件

| 文件 | 作用 | 状态源 |
| --- | --- | --- |
| `decision-management.md` | 管理规范：对象类型、三轴状态、证据/假设/RCP 格式、校验规则 | 规范 |
| `decision-register.md` | PD 主登记册：类型、三轴、Gate、关系 | **PD 唯一事实来源** |
| `gate-0-recommendations.md` | 17 项开放决策的推荐裁决：标准/成熟实现/约束/推荐/替代/测试/审批 | 推荐（非 Accepted） |
| `adr-drafts.md` | 拟 D45～D49 的 ADR 草案（PD-04/05/12/14/17） | 草案（Proposed） |
| `decision-test-cases.md` | 按裁决生成的 TDD 测试案例；状态见文件（AE 子集 `implemented`，其余 `planned`） | 测试规格 |
| `tc-c1-blocker.md` | TC-C1 第一批物化的编译 seam 阻塞报告 | 阻塞记录 |
| `p6-ae-review.md` | P3 AE 实现的独立只读复审（A–F 六组、F-102/F-103） | 审查记录 |
| `t2-key-design.md` | T2 完整变体 Key、预算、候选索引设计与 F-103 处理建议（待审查，未批准实施） | 设计草案 |
| `t2a-blocker.md` | T2a 第一组测试物化的 seam 阻塞与最小声明方案 | 阻塞记录 |
| `t2a-api-design.md` | T2a API/seam 设计：输入模型、presence、错误与旁路语义、覆盖矩阵 | 设计草案 |
| `t2a-implementation-plan.md` | T2a 实现计划与结果：P3 错误映射、函数职责、调用顺序、编码不变量、验收步骤（verified，范围限定） | 实现计划 |
| `t3a-implementation-plan.md` | T3a 响应准入纯函数：范围、安全边界、接口、测试与遗留（implemented，范围限定） | 实现计划 |
| `t3a-independent-review.md` | T3a 独立只读复审：无 High，两项 Medium 已修复，Low 记录处置 | 审查记录 |
| `t3b-implementation-plan.md` | T3b Freshness/Age 纯函数：优先级、Age 规则、接口、测试与遗留（implemented，范围限定） | 实现计划 |
| `t3b-independent-review.md` | T3b 独立只读复审：无 High/Medium，Low 已修复/补测/记录 | 审查记录 |
| `t3c-implementation-plan.md` | T3c 响应头过滤与可缓存快照：字段策略、帧格式、Trailer、接口与测试（implemented，范围限定） | 实现计划 |
| `t3c-independent-review.md` | T3c 独立只读复审：无 High，两项 Medium 已补测，Low 已修复/记录 | 审查记录 |
| `t3d-implementation-plan.md` | T3d Engine 响应管线接线：范围、接口、时间采样、测试与遗留（implemented，范围限定） | 实现计划 |
| `t3d-independent-review.md` | T3d 独立只读复审：无 High，三项 Medium 已补测，七项 Low 已修复/记录 | 审查记录 |
| `t4-implementation-plan.md` | T4 存储层实施计划：D52 冻结的布局、metadata allowlist、原子发布、none/sync、恢复/租约、T4a–T4f（设计已冻结；T4a–T4f 已实现） | 实施计划 |
| `t4-test-matrix.md` | T4a–T4f 测试矩阵（已冻结；T4a–T4f 已执行并通过） | 测试规格 |
| `t4-implementation-plan-independent-review.md` | T4 计划独立审查（2026-12-11 历史记录；R-01/R-02/R-04 已由 D52 关闭） | 审查记录 |
| `t5-implementation-plan.md` | T5 单请求 MISS 写入实施计划：推送式流写入、Engine 最小接线、EOF/Trailer/长度校验、错误隔离；含 2026.12.0 D42a 复验（已实现并验收 2026-12-12；D53；生产生命周期集成待办） | 实施计划 |
| `t5-test-matrix.md` | T5 单请求 MISS 写入测试矩阵（已执行并通过并验收 2026-12-12） | 测试规格 |
| `t6-implementation-plan.md` | T6 HIT + MISS singleflight 实施计划：HIT 合成/Age 重算/新鲜度门控/客户端条件旁路/singleflight（D54 冻结；`Accepted`，独立复审 2026-12-17；P3 留档） | 实施计划 |
| `t6-test-matrix.md` | T6 HIT + MISS singleflight 测试矩阵（D54 冻结；`Accepted`，独立复审 2026-12-17；P3 留档） | 测试规格 |
| `r01-pd01-variant-metadata-options.md` | Variant 持久化方案分析（历史；D52 已采纳每 Variant 独立布局） | 决策材料 |
| `r02-fsync-rename-durability-options.md` | fsync/rename durability 分析（历史；D52 已冻结 none/sync、Linux-only） | 决策材料 |
| `d55-requirements-reference-revision.md` | D55 需求与引用修订记录（已应用：CFG-003/004/005/007/008/009、LIFE-002 补注、新增 LIFE-005） | 修订记录 |
| `d55-f1-test-design.md` | D55 / F1 Best-Effort 集成层测试设计（`Accepted`，最终独立复审 2026-12-17；Orchestrator 关闭集成测试受 B-4 约束保留为 P3 证据边界） | 测试规格 |
| `project-implementation-audit.md` | 项目级技术审查（2026-12-11，只读；不改变决策状态） | 审查记录 |
| `cfg006-design.md` | CFG-006 配置接线设计（D56 Accepted 2026-12-15）：两阶段来源、空内容边界、来源级 CFG-004、日志脱敏 | 设计（Accepted） |
| `cfg006-decisions.md` | CFG6-01～CFG6-13 决策记录（Accepted 2026-12-15，含批准记录与链接） | 决策记录 |
| `cfg006-test-plan.md` | CFG-006 测试矩阵（`C6-*`）与实施任务拆分 T-CFG6-1..8；B-1～B-4 已裁决（实现与 `cfg6_*_test.go` 存在，真实启动链路集成证据待补） | 测试规格 |
| `t7-implementation-plan.md` | T7 条件再验证实施与验收记录（`Accepted`，最终独立复审 2026-12-17；批次 A/B 生产维护与 sampler 修复已验收；阶段 7 TDD 红灯证据缺失保留为过程偏差 P3） | 实施记录 |
| `t7-test-matrix.md` | T7 测试映射与证据记录（`Accepted`，最终独立复审 2026-12-17；阶段 7 红灯证据缺失保留为过程偏差 P3） | 测试规格 |
| `acc-2b-4-runtime-identity-design.md` | ACC-2B-4 运行实例身份验证设计（**Abandoned（2026-12-17）**；含 v1–v16 历史草案与设计阻断，不冻结/不实施/不采集 fixture） | 历史设计（Abandoned） |
| `e003-pd02-pd04-sampling-plan.md` | E-003 PD-02/PD-04 采样方案（方案 Accepted 历史记录；**执行不在 0.1.0 范围，非产品功能/非交付阻断**，不采样/不部署） | 历史方案（采样范围外） |
| `e003-test-tunnel-verification-plan.md` | E-003 Test Tunnel 验证计划（**执行不在 0.1.0 范围，非交付阻断**；历史计划） | 历史计划（采样范围外） |
| `e002-e003-sampling-plan.md` | E-002/E-003 采样计划与记录模板（**执行不在 0.1.0 范围，非交付阻断**；历史计划，`planned` 状态为当时快照） | 历史计划（采样范围外） |
| `e002-e003-sampler-design.md` | E-002/E-003 临时只读采样器设计（**未实现、不在 0.1.0 范围**；历史设计稿） | 历史设计（范围外） |
| `e002-e003-runbook.md` | E-002/E-003 采样运行手册（**不再用于部署或采样、不在 0.1.0 范围**；历史记录） | 历史手册（范围外） |
| `pd01-pd02-variant-lookup-review.md` | PD-01/PD-02/Variant Lookup 只读专项架构审查（历史审查记录，不改变决策状态） | 历史审查记录 |
| `image-test-memo.md` | 测试镜像部署与实机验证操作说明（当前测试候选 2026.12.0；隔离测试环境，不发布 0.1.0） | 操作说明（当前） |
| `release-system-freeze.md` | 发布系统契约冻结（D59 阶段 0，含 2026-12-20 2C-0 修订）：版本身份分离、上游稳定版选择、统一构建验证、`candidate-record-v1`、测试/RC/Stable 隔离、人工审批与同 digest 晋升、失败回滚 | 契约冻结（Accepted 2026-12-19；2026-12-20 修订） |
| `phase-2c-design-freeze.md` | 阶段 2C-0 发布设计修订：D59 顺序修订（正式 Release 先于 latest）、`publication-progress-v2` 与 v1 历史兼容、方向 A（Release 发布前快照与最终 published/全 completed progress 分离）、OCI image tag 与 Git project tag 区分、`release_created` 失败分类、finalization 重试、七项 2C 决策与未解决阻塞项 | 设计修订待独立复审（2026-12-20；阶段 2C 未实施） |
| `pending-decisions.md` | 开放决策视图（仅 `proposed` / `pending-evidence`） | 由登记册派生 |
| `findings.md` | 统一问题台账；稳定 F-ID；保留全部来源编号 | F 状态源 |
| `adjudication.md` | 问题裁决记录；RFC A/B/C/D/E/F 分类；被驳回的审计结论 | 裁决事实 |
| `decision-consistency-review.md` | 与 Accepted 决策、需求、RFC 的一致性审查 | 审查记录 |
| `pd01-gate0-evidence.md` | PD-01 Gate 0 证据审查记录：登记状态、E-002/E-003 缺口、D35 状态、Base Key 差异（只读，未裁决） | 审查记录 |
| `pd15-xfp-trust-evidence.md` | PD-15/U7/AR-14 XFP 信任边界：代码级证据、E-001 缺口、A/B/C/D 方案（已裁决：D50） | 审查记录 |
| `pd15-adr-proposal.md` | D50（PD-15 方案 C1）：固定 scheme token、替代 D16、版本兼容与测试规格（Accepted 2026-12-11） | 实现计划 |
| `d50-docs-consistency-review.md` | D50 决策文档独立只读一致性审查：2 High/8 Medium 已修复，最终 READY（决策文档层面） | 审查记录 |
| `d50-implementation-plan.md` | D50 实现计划与测试矩阵：key/matcher/policy 变更、测试清单、阶段与回滚（已实现，见 `testing.md` §3.19） | 实现计划 |
| `d50-implementation-plan-independent-review.md` | D50 实现计划独立只读审查：无 High，3 Medium 已修复，6 Low 已处理/记录；含计划验收映射复核 | 审查记录 |
| `evidence.md` | 实验/采样/基准登记 | E 状态源 |
| `assumptions.md` | 未验证工程假设 | A 状态源 |
| `requirement-changes.md` | 需求/验收/架构基线变更提案（RCP） | RCP 状态源 |
| `implementation-order.md` | 阶段 A–D 任务卡；允许文件、失败测试、验收命令 | work-item 来源 |
| `baseline-verification.md` | 本次审计实际执行的命令、结果、未执行事项 | 记录 |
| `../audits/README.md` | 原始报告索引、哈希、权威性与冲突规则 | 只读 |

## 2. 工作流

```text
原始审计报告（docs/audits，只读）
        │
        ▼
统一问题台账（findings.md：F-ID、来源、证据、类型、优先级）
        │
        ▼
证据核实与裁决（adjudication.md：RFC / 项目策略 / 实现约束分开）
        │
        ├── 逐项推荐与依据 → gate-0-recommendations.md（推荐，非 Accepted）
        ├── 已由 RFC/ADR 决定 → work-item（implementation-order.md）
        ├── 需要维护者选择 → decision-register.md（PD）
        ├── 需要修订需求 → requirement-changes.md（RCP）
        └── 证据不足 → evidence.md（E） / assumptions.md（A）
        │
        ▼
开放决策视图（pending-decisions.md，由登记册派生）
        │
        ▼
实施任务（implementation-order.md）
        │
        ▼
测试与独立复审（未见运行记录不得标通过）
```

## 3. 状态模型

三个正交轴（详见 `decision-management.md`）：

- `decision_status`：`draft / proposed / pending-evidence / accepted / rejected / deferred / superseded / n/a`
- `evidence_status`：`not-required / needed / in-progress / sufficient / n/a`
- `implementation_status`：`n/a / not-started / in-progress / implemented / verified / released`

RCP 另有 `rcp_status`：`draft / proposed / accepted / rejected / deferred / superseded`。

**Gate 是准入条件，不是状态。** 当前 Gate 0 见 `pending-decisions.md` §4。

## 4. 使用规则

1. **审计报告不是需求文档。** 报告中的 High/Medium/Low 不直接进入开发计划；必须先有 F-ID 和裁决。
2. **ADR 才是正式决策依据。** 新审计发现与 `docs/decisions.md` 冲突时，先评估是否需要 Proposed 新决策；不得直接改 Accepted 决策。
3. **决策、证据、实现三轴分离。** 不能因为未实现就标为未决策，也不能因为待批准就跳过证据。
4. **RCP 不等于已批准。** `rcp_status=accepted` 只表示需求文字变更被批准，不表示已实现。
5. **测试结果才是实现验收依据。** `verified` 需要测试/证据链接；不能因为 AI 说“修好了”就关闭问题。
6. **一个任务一个可验证增量。** 任务卡必须列出允许修改的文件和禁止事项；不得顺带重构。
7. **未运行不声称通过。** 验证记录必须绑定 commit、命令、退出码；`baseline-verification.md` 只记录实际运行。
8. **原始报告不可编辑。** 修正记录在 `adjudication.md`；不要复制/合并原始报告。
9. **带日期的阶段记录是历史快照。** `t2b-*`/`t3a-*`/`t3b-*`/`t3c-*`/`t3d-*` 实施/复审记录中的 PD 状态以当时为准；当前状态只看 `decision-register.md`，不得把历史记录里的 `pending-evidence` 当作现状。

## 5. 校验脚本（只读）

`scripts/decisioncheck/` 把 `decision-management.md` 的约束变成可机器检查的规则。它只读取文档，不修改任何文件，不自动批准、不自动修复。

```sh
# 运行校验（在仓库根）
./scripts/check-decisions.sh

# 运行测试
go test -race scripts/decisioncheck/main.go scripts/decisioncheck/model.go scripts/decisioncheck/parse.go scripts/decisioncheck/markdown.go scripts/decisioncheck/validate.go scripts/decisioncheck/checks.go scripts/decisioncheck/main_test.go
```

退出码：`0` 通过，`1` 存在 ERROR，`2` 文件读取/解析失败。

检查项：ID 唯一、状态枚举、类型/状态兼容、交叉引用、ADR Superseded 后继、verified 证据、Gate 0 约束、`pending-decisions.md` 与登记册一致、登记册总表与 YAML 一致、RCP 批准记录。统计数量由定义实时计算，不写死预期值。

## 6. 当前结论

- 缓存数据路径仍是透传骨架；没有已证实的运行时 Critical。
- 已证实的 P0 缺口集中在：AE-only Vary 缩减实现、unsafe 失效、请求 no-store 写侧、304 校验/合并、HIT CL/204、Age、s-maxage/must-revalidate、§3.1 头存储、D43 活跃路径。
- 当前最重要的是：完成 T4 前的有限设计冻结（基线、存储布局、durability、元数据、恢复），而不是继续整体审计。
- 开放决策 14 项（14 `proposed` + 0 `pending-evidence`）；`PD-01` 已 `accepted`（B：AE-only）；`PD-18` 已 `accepted`（D52：Linux-only）；`PD-15` 已 `accepted`（D50）；`PD-10` 为 `deferred`。
- D50（PD-15 方案 C1）已 Accepted：固定 scheme token，XFP/URL.Scheme 不决定身份；D16 Superseded；E-001 降为信息性，A-01 retired。D50 已实现（提交 `cf55a72`）；HIT 仍关闭。
- `PD-01` 已 Accepted B（AE-only + 非 AE Vary 旁路），RCP-01 已批准；不再作为开放决策。
- 维护者已选定：PD-11 方案 a（清理恢复对象）、PD-07 不改 metrics 默认值、PD-17 补缺失 Date、PD-18 仅承诺 Linux。ADR 草案见 `adr-drafts.md`。
- T-C1 AE 子集（`TC-C1-AE-01..05`、`08..20`）P3 已 `verified`（范围限定：P6 复审通过、cache 包测试通过；未做 RFC 逐字核对、完整回归、fuzz、真实 Transport、Engine 集成）；见 `p6-ae-review.md`。CE、多字段与 T2 完整变体预算未实现。
- T2a 纯函数（Vary 解析、presence、字节预算、Hash）已通过第三轮独立只读复审，登记为 `verified`（范围限定）；T2b 运行时身份已实现（范围限定）；PD-01 已 Accepted B，完整 Vary 候选索引不属于 v1；F-103 仍 Open。
- T4 存储设计已由 D52 冻结；T4a（身份/schema/metadata/layout/AE-only Vary）、T4b（临时文件/原子发布/durability）、T4c（启动扫描/配对校验/索引重建/Ready）、T4d（写租约/generation fencing/读引用）、T4e（容量/淘汰/trash/MinFreeBytes）与 T4f（崩溃注入/综合验证/优雅关闭）已实现。
- 未决事项见 `pending-decisions.md`；不要在没有批准的情况下实现 PD 选项。
