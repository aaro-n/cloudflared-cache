# 决策与变更管理规范

- 建立日期：2026-12-08
- 适用范围：`docs/review/` 下的审计裁决、待决事项、证据、假设与需求变更
- 性质：**管理规范，不是 ADR，不批准任何事项。** 正式技术决策仍只在 `docs/decisions.md` 以 Accepted 形式生效
- 唯一事实来源：`docs/review/decision-register.md`（PD 状态）；其他文件通过 ID 引用，不重复维护同一状态

## 1. 目的

本规范解决 AI 辅助开发中的一类系统性错误：**把“提出方案、完成实验、写完代码、维护者批准”混成一个状态**。我们把它们拆成互相正交的轴，任何结论都必须能回答三个独立问题：

1. 这个事项是否已经由维护者作出选择？（决策轴）
2. 支撑它的证据是否充分？（证据轴）
3. 它是否已经实现并验证？（实现轴）

约束：

- 不能因为一个事项尚未实现，就把它重新标记为“未决策”。
- 不能因为一个事项需要维护者批准，就跳过它所依赖的证据。
- Gate 是**准入条件**，不是状态；Gate 通过也不等于决策 Accepted。

## 2. 借鉴的既有机制

| 机制 | 关键做法 | 本规范采纳 |
| --- | --- | --- |
| Kubernetes KEP | `provisional / implementable / implemented / deferred / rejected / withdrawn / replaced`；决策与实现分离；Gate 是准入条件 | 三轴分离；Gate 不是状态；保留 `deferred / rejected / superseded` |
| ADR / AWS Prescriptive Guidance | Accepted 后不可变；变更通过新 ADR `Supersedes`；维护决策日志 | Accepted 不可变；`supersedes / superseded_by` 关系 |
| IETF RFC 6410 | 标准成熟度与实现、部署经验、errata 分开记录 | `Accepted ≠ 已验证/已实现`；实现状态独立 |
| W3C Process | Candidate Recommendation 专门收集实现经验；at-risk 特性；实质变更与编辑变更区分 | `pending-evidence` 阶段；`at-risk` 标记；RCP 区分实质/编辑 |
| TC39 | Stage 0–4；Stage 2.7 专段做 validation；Stage 4 要求两实现 + 测试 | 证据不足时停在 `pending-evidence`；`verified` 必须有证据 |
| Python PEP 1 | `Draft / Provisional / Accepted / Final / Deferred / Rejected / Withdrawn / Superseded`；Open Issues、Rejected Ideas 单列 | 状态枚举；保留被拒方案与理由 |

### 2.1 默认决策原则

推荐与裁决按以下优先级执行（详见 `gate-0-recommendations.md`）：

| 优先级 | 原则 |
| --- | --- |
| 1 | RFC 的 **MUST**：必须遵守，除非明确不属于适用范围 |
| 2 | RFC 的 **SHOULD**：原则上遵守，偏离必须说明理由 |
| 3 | RFC 的 **MAY**：选择最简单、安全、可测试的实现 |
| 4 | 成熟项目通行做法：优先复用已验证的设计 |
| 5 | 多种方案都合规：优先保守、少依赖、少状态、易恢复 |
| 6 | 已有 Accepted 决策：不得静默改变，必须提出新 ADR |
| 7 | 已有需求承诺：不得为了实现方便擅自删减，必须走 RCP |

推荐方必须给出唯一首选方案、依据、风险与替代方案；不得把推荐伪装成 RFC 强制要求，也不得代替维护者完成正式批准。

### 2.2 默认安全退路：BYPASS

缓存系统默认选择“不缓存/回源”，而不是猜测意图或返回可能错误的缓存响应：

- 不认识的 `Content-Encoding`：BYPASS。
- 无法安全解析或规范化的 `Vary`：BYPASS。
- 无法安全解析的请求字段：BYPASS。
- 缓存状态不一致或校验失败：BYPASS 或 MISS。
- 持久化数据无法验证：BYPASS 或重新获取。
- 配置显式启用了未实现功能：D55 下禁用 Cache + Warn，Tunnel 继续（不是 BYPASS，也不 fail-fast）。

### 2.3 测试先于实现（TDD seam）

缺少测试 seam 时，可以批准最小、真实的生产接口，但不得为了制造红灯引入虚假的生产实现。

TDD 红灯必须同时满足：

- 测试能够编译；
- 测试实际调用生产接口；
- 测试因功能行为尚未实现而失败；
- 失败信息能指出预期与实际差异。

禁止：`panic("not implemented")`、`t.Skip`、返回硬编码值让测试通过、空实现伪红、为通过测试删除安全断言。

顺序：确定最小类型与签名 → 写可编译测试 → 确认行为红灯 → 再实现逻辑。生产接口只满足当前批次，不提前设计完整 Key、CE 处理器或未来扩展框架。

参考：`docs/review/tc-c1-blocker.md`、`docs/review/decision-test-cases.md`。

## 3. 对象类型

| 类型 | ID 前缀 | 职责 | 计入“开放决策” | 权威文件 |
| --- | --- | --- | --- | --- |
| `decision` | `PD-` | 需要维护者在多个方案间作选择的技术事项 | 是（`proposed` / `pending-evidence`） | `decision-register.md` |
| `requirement-change` | `RCP-` | 需求、验收或架构基线的变更提案（不代表已批准） | 否（用自身 `rcp_status`） | `requirement-changes.md` |
| `test-change` | 无独立前缀，挂在 RCP/T 下 | 测试矩阵或验收条件修订 | 否 | `docs/testing.md` |
| `work-item` | `T-` / `W-` | 已由 RFC/ADR 决定、只待实现的任务 | 否 | `docs/review/implementation-order.md` |
| `evidence` | `E-` | 实验、采样、基准 | 否 | `evidence.md` |
| `assumption` | `A-` | 尚未验证的工程假设 | 否 | `assumptions.md` |
| `finding` | `F-` | 审计发现（已裁决或待裁决） | 否 | `findings.md` |
| `adr` | `D` | 正式决策记录，Accepted 不可变 | 否 | `docs/decisions.md` |

要点：

- `types` 是数组。一个事项可以同时是 `decision` 和 `requirement-change`（例如 PD-01、PD-09、PD-11、PD-19）。
- `test-change` 不单独建 ID 空间，挂在对应 RCP 或 work-item 下，避免状态分裂。
- `finding` 与 `adr` 只被引用，不在登记册内重新定义其状态。

## 4. 状态轴（正交）

### 4.1 `decision_status`（决策轴）

| 值 | 含义 | 进入开放视图 |
| --- | --- | --- |
| `draft` | 内部草稿，尚未形成可提交的选项 | 否 |
| `proposed` | 已有明确选项与建议，可提交维护者选择 | 是 |
| `pending-evidence` | 尚不能形成最终提案，等待实验/采样/数据 | 是（单列“待证据”） |
| `accepted` | 维护者已批准，且已写入 `docs/decisions.md` | 否 |
| `rejected` | 维护者明确否决 | 否 |
| `deferred` | 确认存在，明确不在当前版本处理 | 否 |
| `superseded` | 被新决策取代 | 否 |
| `n/a` | 非 `decision` 类型对象 | 否 |

- `proposed` 与 `pending-evidence` 的区别是**能否形成提案**，不是优先级。
- PD-15 曾用 `pending-evidence`；2026-12-11 已由 D50 解决（固定 scheme token），此例保留为状态轴说明。

### 4.2 `evidence_status`（证据轴）

| 值 | 含义 |
| --- | --- |
| `not-required` | 该事项不依赖实验或外部数据 |
| `needed` | 缺少证据，尚未开始 |
| `in-progress` | 实验/采样/基准进行中 |
| `sufficient` | 证据已足以支撑判断（不表示结论一定支持建议） |
| `n/a` | 与证据无关 |

`evidence_status` 只描述证据获取状态。维护者接受证据缺口时，不新增状态值、也不把状态改为 `sufficient`；通过 §8.1 的 `evidence_gap_acceptance` 记录表达，并仅在 §10 规则 5/9 的严格条件下允许 `accepted`。

### 4.3 `implementation_status`（实现轴）

| 值 | 含义 |
| --- | --- |
| `n/a` | 不适用（纯决策/证据/假设） |
| `not-started` | 已进入任务，未开始 |
| `in-progress` | 实现中 |
| `implemented` | 代码/配置已合并，未独立验收 |
| `verified` | 有测试或验收证据证明行为符合决策 |
| `released` | 已随发布交付 |

- `implemented` 不等于 `verified`；`verified` 不等于 `released`。
- 关闭 F/PD 前必须到达 `verified`，并保留测试命令与结果链接。

### 4.4 `rcp_status`（需求变更轴）

仅用于 `requirement-change` 对象：

`draft → proposed → accepted`，另有 `rejected / deferred / superseded`。

- RCP `accepted` 只表示**需求文字变更被批准**，不表示已实现。
- 实现由关联 `work-item` 的 `implementation_status` 跟踪。
- RCP 本身也是提案，不等于已批准；不得因为 RCP 存在就把对应需求当作已改。

### 4.5 正交性约束

- 三个轴不得互相推导。`decision_status=accepted` 不要求 `implementation_status` 是任何值；`implementation_status=implemented` 不允许回写 `decision_status=accepted`。
- 禁止用单一“批准状态”字段混合“待批准 / 待实验 / Gate 0 / 执行任务”。

## 5. 对象类型与状态轴适用性

| 对象类型 | `decision_status` | `evidence_status` | `implementation_status` | `rcp_status` |
| --- | --- | --- | --- | --- |
| `decision` | 适用 | 适用或 `n/a` | 通常 `n/a` | `n/a` |
| `requirement-change` | `n/a` | 可适用 | `n/a`（由 work-item 跟踪） | 适用 |
| `test-change` | `n/a` | 可适用 | 适用（测试实施） | `n/a` |
| `work-item` | `n/a` | 可适用 | 适用 | `n/a` |
| `evidence` | `n/a` | 用对象自身 `status`（见 §8.2） | `n/a` | `n/a` |
| `assumption` | `n/a` | 用对象自身 `status`（见 §8.3） | `n/a` | `n/a` |

**硬约束**：`work-item` 不得填写 `decision_status`（必须是 `n/a`）；`requirement-change` 不得出现在开放决策视图。

## 6. Gate

Gate 是开发准入门槛，独立于三个状态轴。

```yaml
gate:
  level: gate-0        # gate-0 | gate-1 | none
  reasons:             # 至少一项；可多项，不互相覆盖
    - decision         # 需维护者先作选择
    - requirement-change  # 需先修订需求/验收基线
    - evidence         # 需先取得证据
    - correction       # 属于按既有决策修正，不是新决策
    - potential-supersede  # 可能取代既有 Accepted 决策
```

规则：

- `reasons` 是数组。新增阻塞原因只追加，不覆盖旧原因。
- Gate 通过 ≠ 决策 Accepted；Gate 通过只表示“可以开始依赖它的实现”。
- Gate 0 分两类：
  - **A 类（先取立场）**：PD-01、PD-09、PD-11、PD-19，直接触及需求或 Accepted 语义。
  - **B 类（先取证据）**：PD-15 已由 D50 解决（固定 scheme token）；E-001 保留为信息性记录，不再是阻塞项。
  - PD-16 是 `correction`，不是批准项。
- 某个 Gate 未通过**不表示整个项目停工**；不依赖该 Gate 的工作可隔离推进，但必须在任务卡写明隔离理由。
- `evidence` reason 有两种解除方式：取得足够证据（`sufficient`），或存在完整的 `evidence_gap_acceptance` 记录（显式接受缺口）。后者不改变证据轴，也不表示证据已取得。

## 7. 关系

```yaml
relations:
  depends_on: []      # 指向 PD / E / RCP
  validates: []       # evidence → assumption
  validated_by: []    # assumption → evidence
  implements: []      # work-item → F / D
  changes: []         # decision → RCP
  supersedes: []      # 新决策 → 旧 D/PD
  superseded_by: []   # 旧 D/PD → 新决策
  blocked_by: []      # 指向 PD / E / RCP
links:
  findings: []        # F-
  requirements: []    # CACHE- / STORE- / CONC- / ...
  architecture: []    # 章节号
  adr: []             # D42 / D42b / D16 ...
  evidence: []        # E-
  assumptions: []     # A-
  rcp: []             # RCP-
  tasks: []           # T-
  source: []          # 原始审计编号，如 MD-01 / AUD-H02
```

允许关系：

| 关系 | 源类型 | 目标类型 |
| --- | --- | --- |
| `depends_on / blocked_by` | 任意 | PD、E、RCP |
| `validates` | evidence | assumption |
| `validated_by` | assumption | evidence |
| `implements` | work-item | F、D |
| `changes` | decision | RCP |
| `supersedes / superseded_by` | decision | D、PD |

## 8. 记录格式

### 8.1 decision 登记项

```yaml
id: PD-15
title: X-Forwarded-Proto 信任边界
types: [decision, assumption]
decision_status: accepted
evidence_status: not-required
implementation_status: n/a
gate: { level: gate-0, reasons: [potential-supersede] }
accepted_conflict: potential-supersede   # none | new-adr | requirement-change | potential-supersede
recommendation: fixed-scheme-token-C1
options: []
relations: { depends_on: [], validates: [], supersedes: [D16], superseded_by: [] }
approver: maintainer
approval_date: 2026-12-11
links:
  findings: [F-046]
  requirements: [CACHE-002]
  adr: [D50]
  evidence: [E-001]
  assumptions: [A-01]
  rcp: []
  source: [MD-06, AUD-M06]
```

上例为 PD-15 当前 Accepted 记录；字段格式同样适用于 `proposed`/`pending-evidence`（届时将 `approver`/`approval_date` 换成对应证据与推荐字段）。

可选块（仅在显式接受证据缺口时）：

```yaml
evidence_gap_acceptance:
  approver: <maintainer>
  approval_date: <date>
  reason: <为何接受缺口>
  residual_risk: <可追溯的残余风险>
```

四个字段去除首尾空白后必须全部非空；该记录要求 `evidence_status: needed`，且只在 `gate` 的 `evidence` reason 下生效。它不改变证据轴，也不把证据标为已取得。

### 8.2 evidence 记录项

```yaml
id: E-001
title: Cloudflare Edge X-Forwarded-Proto 行为
status: planned          # planned | running | completed | invalid
method: integration-test
environment: { cloudflared: "2026.3.0", upstream: "d2a87e9b" }
cases: [client-supplied-xfp, edge-overwrite, edge-strip, multiple-values, http-entry, https-entry]
result: null
conclusion: null
informs: [PD-15]
relations: { validates: [A-01] }
links: { findings: [F-046], adr: [D16, D50] }
```

实验完成后不要只把 `needed` 改成 `sufficient`，必须记录：实验是否有效、结果、支持或否定了哪个假设、是否足以支撑决策。

### 8.3 assumption 记录项

```yaml
id: A-01
title: Edge 覆盖客户端 X-Forwarded-Proto
status: retired       # unverified | validated | refuted | retired
impact_if_false: D16 的 scheme 解析可能被客户端伪造污染缓存 Key（历史）
validated_by: [E-001]
informs: [PD-15, D50]
```

### 8.4 requirement-change 记录项

```yaml
id: RCP-04
title: 按 D17 修正 CONC-001 验收
rcp_status: proposed     # draft | proposed | accepted | rejected | deferred | superseded
kind: substantive        # substantive | editorial
targets: [requirements.md#CONC-001, testing.md]
reason: CONC-001 的“只回源一次”与 D17 的失败/不可缓存语义冲突
proposed_text: null      # 批准前不写入需求
owner_decision: [PD-16]
relations: { changes: [], implements: [] }
```

## 9. 字段约束

### 9.1 通用

- ID 唯一且符合前缀模式：`PD-\d\d`、`RCP-\d\d`、`E-\d{3}`、`A-\d\d`、`F-\d{3}`、`D\d+[a-z]?`、`T-[A-Z]\d+`。
- `PD-06` 已拆分，登记为 `PD-06A`、`PD-06B`，不得再出现裸 `PD-06`。
- `types` 非空，取值必须在 §3 枚举内。
- `links.source` 必须能追溯到 `docs/audits/` 中的原始编号。
- 所有引用的 ID 必须存在（跨文件解析）。

### 9.2 各类型必填

| 类型 | 必填字段 |
| --- | --- |
| decision | `decision_status`、`evidence_status`、`gate`、`accepted_conflict`、`links.findings` |
| requirement-change | `rcp_status`、`kind`、`targets`、`owner_decision` |
| work-item | `implementation_status`、`implements`、`links.findings` |
| evidence | `status`、`method`、`cases`、`informs` |
| assumption | `status`、`impact_if_false`、`validated_by` 或 `informs` |

### 9.3 状态转换

```text
decision_status:
  draft ──► proposed ──► accepted
    │          │  ▲
    │          ▼  │
    │      pending-evidence
    │          │
    └──────────┴──► rejected / deferred / superseded

rcp_status:
  draft ──► proposed ──► accepted
                      └► rejected / deferred / superseded

evidence.status:
  planned ──► running ──► completed
                    └───► invalid

implementation_status:
  not-started ──► in-progress ──► implemented ──► verified ──► released
```

例外：`accepted` + `needed` 只有在存在完整 `evidence_gap_acceptance` 时允许；它不改变证据轴，只解除 Gate 0 的 `evidence` reason。其余非 `sufficient` 状态不允许该例外。

### 9.4 不可变性

- `docs/decisions.md` 中 Accepted 的 ADR 不得就地改写。需要改变时：新增 Proposed 决策，批准后以 `supersedes` 指向旧 ADR。
- 原始审计报告只读；修正只写入 `adjudication.md`。
- 登记册中 `accepted` 条目不得被静默改回 `proposed`；需保留变更历史。

### 9.5 引用完整性

- `superseded` 必须有 `superseded_by`，且目标存在。
- `validates` 与 `validated_by` 必须双向一致。
- `changes` 指向的 RCP 必须存在，且 `owner_decision` 回指该 decision。

## 10. 校验规则（供只读脚本）

脚本只读，不自动批准、不改 ADR、不改需求。

1. ID 唯一且符合模式。
2. `types` ⊆ 枚举且非空。
3. 状态字段与对象类型匹配（§5）。
4. `decision_status=accepted` ⇒ 有 `approver`、`approval_date`、`links.adr`。
5. `decision_status=accepted` 且 `evidence_status=needed` ⇒ 错误，除非存在完整的 `evidence_gap_acceptance`（`approver`、`approval_date`、`reason`、`residual_risk` 去除首尾空白后均非空）。
6. `implementation_status=verified` ⇒ 有测试或证据链接。
7. `superseded` ⇒ `superseded_by` 存在且目标存在。
8. 所有引用的 D/F/E/A/RCP/PD/T ID 必须存在。
9. `gate.level=gate-0` 且 `reasons` 含 `evidence` 且 `evidence_status != sufficient` ⇒ 禁止 `accepted` 与 `implemented`，除非 `evidence_status=needed` 且存在完整的 `evidence_gap_acceptance`。
10. 开放决策数量 == 登记册中 `types∋decision` 且 `decision_status∈{proposed,pending-evidence}` 的数量。
11. `pending-decisions.md` 视图不得出现非 `decision` 类型。
12. `work-item` 的 `decision_status` 必须是 `n/a`。
13. `requirement-change` 不得出现在开放决策视图。
14. `rcp_status=accepted` 不要求 `implementation_status=verified`（两者正交）。

## 11. 视图与统计口径

### 11.1 `pending-decisions.md` 是视图

定义：`types` 包含 `decision` 且 `decision_status ∈ {proposed, pending-evidence}`。

- 它是 `decision-register.md` 的派生视图，不是第二份状态源。
- 修改状态只能改登记册，再重新生成视图。

### 11.2 当前口径（2026-12-11）

| 统计项 | 数量 | 定义 |
| --- | --- | --- |
| 原始 PD | 20 | PD-01～PD-20 |
| decision 类型事项 | 18 | 含 PD-10（`deferred`）与 PD-15（`accepted`）；PD-06 计为 06B |
| **开放决策** | **16** | `proposed` 16 + `pending-evidence` 0 |
| `accepted` 决策 | 1 | PD-15（D50） |
| `pending-evidence` | 0 | — |
| `deferred` 决策 | 1 | PD-10 |
| 非决策：work-item | 2 | PD-03、PD-06A |
| 非决策：需求/测试修正 | 1 | PD-16（RCP-04） |
| 需求变更提案 RCP | 5 | RCP-01～RCP-05 |
| 证据 E | 6 | E-001～E-006 |
| 假设 A | 3 | A-01～A-03（A-01 retired） |

> “18 个仍需维护者选择的 PD”应表述为：**18 个 decision 类型事项，其中 16 个开放（16 proposed + 0 pending-evidence），1 个 accepted（PD-15），1 个 deferred。**
>
> 条目数说明：原始 PD 编号为 20 个；PD-06 拆为 PD-06A/PD-06B 后，登记册共 21 条（18 decision + 2 work-item + 1 requirement-change）。

## 12. 与现有文件的关系

| 文件 | 职责 | 状态源 |
| --- | --- | --- |
| `docs/audits/` | 原始审计报告 | 只读 |
| `findings.md` | 审计发现与 F-ID | F 状态源 |
| `adjudication.md` | 核实与裁决记录 | 裁决事实 |
| `decision-consistency-review.md` | 与 Accepted/需求/RFC 的冲突审查 | 审查记录 |
| `decision-register.md` | PD 主登记册（类型、三轴、Gate、关系） | **PD 状态唯一事实来源** |
| `gate-0-recommendations.md` | 开放决策的推荐方案、依据、替代与审批路径 | 推荐（非 Accepted） |
| `adr-drafts.md` | 拟 D45～D49 的 ADR 草案 | 草案（Proposed） |
| `evidence.md` | 实验/采样/基准 | E 状态源 |
| `assumptions.md` | 未验证假设 | A 状态源 |
| `requirement-changes.md` | RCP 提案 | RCP 状态源 |
| `pending-decisions.md` | 开放决策视图 | 由登记册派生 |
| `implementation-order.md` | 已决定待实现的任务卡 | work-item 来源 |
| `docs/decisions.md` | 正式 Accepted 决策 | ADR 唯一来源 |
| `docs/testing.md` | 测试矩阵与验收证据 | 验收来源 |

## 13. 迁移映射（20 项）

> 以下是**分类**，不是批准。`recommendation` 只表示建议，不等于 Accepted。
> 本表是 2026-12-08 的迁移快照；当前状态只看 `decision-register.md`。PD-01 已 Accepted B（AE-only）；PD-18 已 Accepted（D52：Linux-only）。

| PD | types | decision_status | evidence_status | impl_status | gate（reasons） | accepted_conflict | 去向 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PD-01 | decision | proposed | needed | n/a | gate-0（decision, evidence） | none | 完整 Vary；无需 RCP |
| PD-02 | decision | proposed | needed | n/a | none | none | 需 GTS CE 采样 |
| PD-03 | work-item | n/a | sufficient | not-started | none | none | Implementation/Testing |
| PD-04 | decision | proposed | needed | n/a | none | none | 需 GTS 304 采样 |
| PD-05 | decision | proposed | sufficient | n/a | none | none | 批准后写需求 |
| PD-06A | work-item | n/a | sufficient | not-started | none | none | RFC MUST 实施 |
| PD-06B | decision | proposed | sufficient | n/a | none | none | RFC MAY 待决 |
| PD-07 | decision | proposed | sufficient | n/a | none | none | 配置行为变更 |
| PD-08 | decision | proposed | needed | n/a | none | none | 配置兼容性 |
| PD-09 | decision, requirement-change | proposed | sufficient | n/a | gate-0（decision, requirement-change） | requirement-change | RCP-02 |
| PD-10 | decision | deferred | needed | n/a | none | none | 待重新评估 |
| PD-11 | decision, requirement-change | proposed | needed | n/a | gate-0（decision, requirement-change, evidence） | requirement-change | RCP-03 |
| PD-12 | decision | proposed | sufficient | n/a | none | none | 批准后写需求 |
| PD-13 | decision | proposed | needed | n/a | none | none | 需真实 Transport 测试 |
| PD-14 | decision | proposed | sufficient | n/a | none | none | v1 范围选择 |
| PD-15 | decision, assumption | accepted | not-required | n/a | gate-0（potential-supersede） | potential-supersede | D50（固定 scheme token，2026-12-11） |
| PD-16 | requirement-change, test-change | n/a | sufficient | n/a | gate-0（correction） | none（CONC-001 与 D17 冲突） | RCP-04 + testing |
| PD-17 | decision | proposed | sufficient | n/a | none | none | 分开 stale 与转发 |
| PD-18 | decision | proposed | needed | n/a | none | none | 平台声明 |
| PD-19 | decision, requirement-change | proposed | sufficient | n/a | gate-0（decision, requirement-change） | requirement-change | RCP-05 |
| PD-20 | decision | proposed | needed | n/a | none | none | 需 yaml.v3 测试 |

## 14. 已知开放问题

- `decision-register.md` 的 `approver` / `approval_date` 字段需要维护者批准时填写；PD-15（D50）已填写（`maintainer` / `2026-12-11`），其余开放项尚未填写。
- 校验脚本已实现 §10 规则；证据缺口例外的四个字段必须全部非空，部分填写会被拒绝。
- RCP 的 `proposed_text` 在批准前保持 `null`，避免把提案误当需求。

## 15. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：三轴模型、Gate 数组、证据/假设/RCP 记录格式、校验规则、迁移映射 |
| 2026-12-09 | 证据缺口例外：新增可选 `evidence_gap_acceptance`（approver、approval_date、reason、residual_risk），修订 §10 规则 5/9；接受缺口不改变 `evidence_status`，只解除 Gate 0 的 `evidence` reason。校验器与测试同步 |
