# PD-01 Gate 0 证据表（只读审查，未裁决）

- 日期：2026-12-09
- 状态：审查记录。PD-01 仍为 `proposed / needed / n/a`，本文件不构成裁决。
- 范围：只读核对登记册、证据、ADR、需求与 architecture。
- 不做：修改 Accepted ADR、升级 PD-01 状态、冻结 Base Key、启动 T2b、修改 Engine 或关闭 Finding。
- 关联：`decision-register.md`、`evidence.md`、`assumptions.md`、`gate-0-recommendations.md`、`decision-consistency-review.md`、`decision-test-cases.md` §7、`t2-key-design.md` §3/§11。

## 1. 审计证据

| 项 | 值 |
| --- | --- |
| `decision-register.md` SHA-256 | `acd4675f4bdf5d2853293511a20a62a5f81aafd037267ed56c7783c8daf95a38` |
| `decision-register.md` mtime | `2026-12-08 20:56:02 +0800` |
| 同期文档 mtime | `findings.md` `2026-12-08 23:57`；`decision-test-cases.md` `2026-12-09 07:12` |
| Git 跟踪状态 | `docs/review/` 为 `??`（未跟踪），无 tracked diff 基线 |

**证据强度说明：** 当前文件哈希及文件时间戳已记录。由于缺少此前基线哈希或 Git 跟踪历史，无法独立证明相对于 T2a 登记前的内容差异为空。哈希只能证明本次检查时的文件指纹，mtime 只能作为时间线旁证。

旁证：`./scripts/check-decisions.sh` 在本轮仍报告 17 项开放决策（16 `proposed` + 1 `pending-evidence`）与 2 个 work item，与本轮之前一致。这支持“登记册未被改动”的判断，但同样不构成内容差异为空的证明。

## 2. 决策记录状态

| 检查项 | 原文证据 | 结论 |
| --- | --- | --- |
| 登记状态 | `decision-register.md` PD-01：`decision_status: proposed`、`evidence_status: needed`、`implementation_status: n/a` | 未闭环 |
| Gate | `gate: { level: gate-0, reasons: [decision, evidence] }` | 两项原因均未处理完 |
| 选项 | A 完整 Vary；B AE-only + 非 AE Vary 整体旁路 | 已登记 |
| 推荐 | `recommendation: A` | 推荐，不是裁决 |
| next | “维护者已选定 A（完整 Vary）；保持 CACHE-003 原需求，无需 RCP；待正式确认后实现” | 方向记录，不是正式确认 |
| 裁决报告 | `gate-0-recommendations.md` §8：已选方向，但“正式 ADR/RCP 仍需批准，登记册保持 `proposed`” | 与登记册一致 |
| Gate 0 退出检查 | `decision-test-cases.md` `TC-GATE0-01`：“PD-01 完整 Vary 已确认”，证据为“登记册 + 维护者记录” | 未满足 |

结论：完整 Vary（方案 A）目前只是**推荐方向**，不是已批准决策。`decision_status` 不得提前升级。

## 3. 证据 E-002 与 E-003

### 3.1 E-002（Edge 入站 Accept-Encoding 分布）

| 项 | 值 |
| --- | --- |
| 状态 | `planned`，`result: null` |
| 关联 | `informs: [PD-01]`；`validates: [A-03]` |
| 用途 | 判断 AE-only（方案 B）是否覆盖真实主路径，以及多行 AE 是否实际出现 |
| 对方案 A 的作用 | 不是正确性前提；只影响对“真实 AE 形态”的事实记录与测试覆盖面 |

### 3.2 E-003（GoToSocial 响应与 304 采样）

E-003 需要拆分理解，避免 PD-01 的证据处理影响其他决策：

| 采样内容 | 服务对象 | 说明 |
| --- | --- | --- |
| 非 AE 的 Vary 是否存在 | PD-01（验证 A-02） | 仅用于评估**方案 B** 的漏变体风险；选择 A 时不构成阻塞 |
| Content-Encoding 集合 | PD-02 | 与 PD-01 裁决分开处理 |
| 304 / Set-Cookie 行为 | PD-04 | 与 PD-01 裁决分开处理 |

### 3.3 假设

| 假设 | 状态 | 与 PD-01 的关系 |
| --- | --- | --- |
| A-02 GoToSocial 不使用非 AE 的 Vary | `unverified` | 仅为 AE-only 方案的关键前提；A 不依赖它 |
| A-03 Edge 入站 AE 足以覆盖主要编码 | `unverified` | 主要作为 AE-only 方案的前提；同时 informs PD-02 与 D42；方案 A 的正确性不依赖它 |

结论：`E-002`、`E-003` 不应成为选择 A 的机械性阻塞条件；但 `evidence` gate 原因关闭前，必须明确记录**为什么不采样、接受了什么证据缺口**，以及哪些采样仍分别服务于 PD-02、PD-04。

## 4. ADR 与需求关系

| 决策/文档 | 状态 | 对 PD-01 的含义 |
| --- | --- | --- |
| D42 / D42b | Accepted | 只批准 AE 变体 Key 与缓存表示契约；**没有**批准完整 Vary |
| D35 | **Proposed** | 原文“第一版：host + path + query + Vary + 隐式 Accept-Encoding”；**不是 Accepted 约束**，且未显式提及 port/scheme |
| D13 | Accepted | 隐式 AE 必须区分编码协商；实现语义交由 D42 |
| CACHE-003 | 需求 | 支持 Vary、`Vary: *` 不缓存、头名大小写不敏感、缺少必要 Vary 不得错误命中；验收含“不同语言不串缓存” |
| architecture §5.1 | 架构 | 完整 Vary、8 KiB 预算、`Vary: *` 不缓存、超限 BYPASS |

说明：D42b 是 D42 内部的缓存表示契约，不是 ADR 总表中的独立编号；登记册 `adr: [D42, D42b, D35]` 在语义上可读，但编号层面存在命名差异。本文件不修改登记册，仅记录该事实。

说明：“无法安全处理则 BYPASS”的兜底建议来自 `gate-0-recommendations.md` §5，不属于 architecture §5.1 原文。

未发现 Accepted 冲突：方案 A 与 CACHE-003、architecture §5.1 一致。D35 的差异是**组成差异**，不是 Accepted 冲突。

## 5. Base Key 组成（独立事项）

| 维度 | architecture §5 | D35（Proposed）原文 | 是否一致 |
| --- | --- | --- | --- |
| host | `lowercase(hostWithoutPort)` | `host` | 需澄清 port 是否属于 host |
| port | `normalizedPort` 单独参与（80/http、443/https 归一，其他保留） | 未单列 | 差异 |
| scheme | `effectiveScheme` 单独参与（XFP > URL.Scheme > https） | 未单列 | 差异 |
| path | `escapedPath`，空则 `/`，不归并 `..` | `path` | 需确认取值形式 |
| query | `rawQuery` 原样，不排序、不解码 | `query` | 一致 |
| Vary | 变体维度，不属于 baseKey | 写在 v1 Key 语句中 | 表述层级不同 |

结论：**Base Key 组成未冻结。** PD-01 选择完整 Vary，不代表 host、port、scheme、path 的归属与编码已经确定。该问题需要独立裁决（新 Proposed ADR，或按流程修订 architecture 并说明与 D35 的关系），不得由 T2b 实现静默选择。

## 6. Gate 0 状态汇总

| 项 | 结论 |
| --- | --- |
| `TC-GATE0-01` PD-01 正式确认 | 未满足（仅推荐方向与 `next` 备注） |
| `evidence` gate 原因 | 未满足（E-002/E-003 均 `planned`；可补采样或记录缺口接受理由） |
| `decision` gate 原因 | 未满足（无正式确认记录） |
| Accepted 冲突 | 未发现 |
| D35 | 不是 Accepted 冲突；组成差异需独立澄清 |
| Base Key | 未冻结，独立事项 |
| PD-09 / PD-11 / PD-15 / PD-16 / PD-19 | 本轮未涉及，状态不变 |

## 7. 建议顺序（不代替裁决）

| 顺序 | 工作 | 允许修改范围 |
| --- | --- | --- |
| 1 | 落盘本证据表 | 新增审查文档 |
| 2 | 只读复核证据表与登记册一致性 | 不修改文件 |
| 3 | 起草 PD-01 正式裁决草案 | 新 ADR / 决策草案，保持 Proposed |
| 4 | 独立审查裁决草案 | 不修改 Accepted ADR |
| 5 | 维护者批准后更新登记状态 | 按批准范围修改 |

当前不应做：开始 T2b、冻结 Base Key 字段、修改 Engine、关闭 F-101/F-102/F-103。

## 8. 本文件不改变的内容

- 不修改 `decision-register.md`、`pending-decisions.md`、D35、D42 或其他 ADR。
- 不修改 requirements、architecture、security、config-reference、配置或 patches。
- 不修改 `cache/` 生产代码、测试或 Engine。
- 不改变 PD-01、F-101、F-102、F-103 状态；不启动 T2b。

## 9. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-09 | 初版：PD-01 Gate 0 只读证据表；记录登记状态、E-002/E-003 缺口、D35 为 Proposed、Base Key 组成未冻结，以及登记册审计证据强度限制 |
