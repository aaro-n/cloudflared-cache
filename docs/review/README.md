# 审计问题管理与决策体系

本目录把 `docs/audits/` 中的原始审计报告转化为可追溯的工程决策输入。**原始报告只读；所有修正、裁决、证据与任务都记录在这里。**

管理规范见 `decision-management.md`：对象类型、状态轴、Gate、关系与校验规则。**PD 状态唯一事实来源是 `decision-register.md`。**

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
- 已证实的 P0 缺口集中在：Vary 查找/匹配、unsafe 失效、请求 no-store 写侧、304 校验/合并、HIT CL/204、Age、s-maxage/must-revalidate、§3.1 头存储、D43 活跃路径。
- 当前最重要的不是增加代码，而是：通过 Gate 0 基线决策；再进入阶段 A→D。
- 开放决策 16 项（16 `proposed` + 0 `pending-evidence`）；`PD-15` 已 `accepted`（D50）；`PD-10` 为 `deferred`。
- D50（PD-15 方案 C1）已 Accepted：固定 scheme token，XFP/URL.Scheme 不决定身份；D16 Superseded；E-001 降为信息性，A-01 retired。实现待独立里程碑。
- 推荐裁决见 `gate-0-recommendations.md`：PD-01 推荐完整 Vary + BYPASS 兜底；AE-only 才需 RCP-01。
- 维护者已选定：PD-11 方案 a（清理恢复对象）、PD-07 不改 metrics 默认值、PD-17 补缺失 Date、PD-18 仅承诺 Linux。ADR 草案见 `adr-drafts.md`。
- T-C1 AE 子集（`TC-C1-AE-01..05`、`08..20`）P3 已 `verified`（范围限定：P6 复审通过、cache 包测试通过；未做 RFC 逐字核对、完整回归、fuzz、真实 Transport、Engine 集成）；见 `p6-ae-review.md`。CE、多字段与 T2 完整变体预算未实现。
- T2a 纯函数（Vary 解析、presence、字节预算、Hash）已通过第三轮独立只读复审，登记为 `verified`（范围限定，16/16 测试）；T2b 候选索引与完整变体预算未开始，PD-01 仍 `proposed / needed / n/a`，F-103 仍 Open。
- 未决事项见 `pending-decisions.md`；不要在没有批准的情况下实现 PD 选项。
