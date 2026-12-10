# D50 决策文档独立只读一致性审查

- 日期：2026-12-11
- 范围：D50（PD-15 方案 C1）批准后的决策文档同步：`docs/decisions.md`、`docs/review/decision-register.md`、`pending-decisions.md`、`pd15-adr-proposal.md`、`pd15-xfp-trust-evidence.md`、`architecture.md` §5、`security.md` §2.2、`testing.md` §3.13/§3.19、`implementation-plan.md`、`config-reference.md`、`operations.md`、`README.md`、`findings.md`、`assumptions.md`、`evidence.md`、`decision-management.md`、`decision-test-cases.md`、`adjudication.md`。
- 方式：独立子代理只读审查；未修改工作区。审查时 `./scripts/check-decisions.sh` 为 PASS，`git diff --check` 为 clean。
- 初始结论：**NOT READY**——2 项 High、8 项 Medium。全部 High/Medium 已修复；Low 已修复或记录。
- 最终结论：**READY**（决策文档层面）。D50 实现仍未开始，HIT 保持关闭，T4 未启动。

## 1. 发现与处置

### High

| 编号 | 位置 | 问题 | 处置 |
| --- | --- | --- | --- |
| H1 | `docs/implementation-plan.md` §4.1 Base Key 公式 | 仍写 `"v1"` + `effectiveScheme`，与 D50 的 `v2` + `keySchemeToken` 冲突 | **已修复**：改为 `"v2"` + `keySchemeToken` |
| H2 | `docs/implementation-plan.md` §23.2 范围冻结 | 仍写“按 D16/architecture 形成键”，会让实现者保留 XFP 行为 | **已修复**：改为 D50/architecture，并写明固定 token、`keyDefaultPort=443`、`v2` |

### Medium

| 编号 | 位置 | 问题 | 处置 |
| --- | --- | --- | --- |
| M1 | `docs/implementation-plan.md` §5.1 规则匹配 | 仍写“scheme 默认端口” | **已修复**：改为固定 `keyDefaultPort=443`；`host:80` 只匹配显式 `:80` |
| M2 | `docs/config-reference.md` §4.1 | 同上，运维可见文档仍写 scheme 默认端口 | **已修复**：改为固定 443，并说明 `host:80` 限制 |
| M3 | `docs/implementation-plan.md` T2“已实现”测试列表 | 把 D50 的 XFP/URL.Scheme/端口行为写成已实现测试 | **已修复**：从已实现列表移除，单列为“D50 待实现”说明，并注明当前代码仍 D16/v1 |
| M4 | `docs/review/findings.md` §11 | XFP 仍在“待维护者批准”，F-046 仍在“待实验” | **已修复**：移除 XFP；F-046 标注 Adjudicated，E-001 为信息性 |
| M5 | `docs/review/pd15-xfp-trust-evidence.md` §1 | architecture/security 行仍描述 D50 之前的状态 | **已修复**：改为 D50 固定 token、`keyDefaultPort=443`、已同步 |
| M6 | `docs/review/e002-e003-runbook.md` | 称 `pending-evidence`“当前由 PD-15 使用” | **已修复**：改为历史示例，当前无 PD 使用 |
| M7 | `docs/review/decision-test-cases.md` | E-001 判定与 `TC-GATE0-04` 仍要求 D16/E-001 前置 | **已修复**：D50 已解决，E-001 降为信息性；Gate 条件更新为 D50 Accepted |
| M8 | `docs/review/adjudication.md` | ADJ-16 与未决表仍写“待 PD-15/待实验” | **已修复**：改为 D50 Accepted（2026-12-11） |

### Low

| 编号 | 位置 | 问题 | 处置 |
| --- | --- | --- | --- |
| L1 | `docs/review/decision-management.md` §14 | “approver/approval_date 当前全部为空” | **已修复**：注明 PD-15 已填写，其余开放项未填 |
| L2 | `docs/review/pd15-adr-proposal.md` §8 | 仍写“不修改 decisions/D16 状态” | **已修复**：限定为初稿阶段，批准后迁移已记录 |
| L3 | 阶段实施/复审记录（t2b/t3a/t3b/t3c/t3d） | 日期为 2026-12-10，但“仍 pending-evidence”读起来像现状 | **已在 `docs/review/README.md` 使用规则 9 说明**：带日期的阶段记录是历史快照，当前状态只看登记册 |
| L4 | `docs/review/decision-management.md` §8.2/§8.3 示例 | 示例仍用 D16/unverified | **已更新**：`adr: [D16, D50]`、A-01 `retired`、`informs: [PD-15, D50]` |
| L5 | `docs/architecture.md` §8.1 | `<root>/v1/` 与 `baseKeyVersion=v2` 易混淆 | **已加注**：前者是磁盘 schema 版本，独立于 Base Key 版本 |

## 2. 审查确认项

- D50 Accepted；D16 Superseded by D50；PD-15 accepted（`not-required`、gate 仅 `potential-supersede`）；F-046 Adjudicated；A-01 retired；E-001 planned 且明确为信息性。
- D50 内容一致：固定 `keySchemeToken`、不读 XFP/URL.Scheme 决定身份、URL.Scheme 空值允许且不裁剪空白、非 http/https 旁路、`keyDefaultPort=443`、`baseKeyVersion=v2`、H1 假设与部署限制、XFP 原样转发/Header 不变。
- 端口/规则匹配一致：`keyDefaultPort` 同时用于 `normalizedPort` 与 `effectivePort`；`host` 与 `host:443` 同键；`:80`/`:8080` 独立；`host:80` 只匹配显式 `:80`。
- 测试规格：`docs/testing.md` §3.19 存在且明确“未实现、不计通过”；`pd15-adr-proposal.md` §5.4 准确列出需更新的现有测试。
- 计数一致：16 开放（16 proposed + 0 pending-evidence）、1 accepted（PD-15）、1 deferred（PD-10）；登记册总表与 YAML 一致，`pending-decisions.md` 与登记册一致。
- 无文档声称 D50 已实现、HIT 已开放或 T4 已开始；当前代码仍为 D16/v1。

## 3. 复审后验证

| 检查 | 结果 |
| --- | --- |
| `./scripts/check-decisions.sh` | PASS |
| `git diff --check` | clean |
| 代码改动 | 无；`cache/` 仍为 D16/v1 |
| HIT / T4 | 关闭 / 未启动 |

## 4. 遗留

- D50 实现是独立里程碑：修改 `cache/key.go`、`matcher.go`、`policy.go` 与测试；不开放 HIT。
- 当前代码与已接受的 D50 仍不一致（属预期）；实现前不得把 D50 描述为已生效行为。
- 历史阶段记录保留当时状态；以 `decision-register.md` 为当前唯一事实来源。
