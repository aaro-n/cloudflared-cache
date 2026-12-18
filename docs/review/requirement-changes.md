# 需求与验收变更提案（RCP）

- 建立日期：2026-12-08
- 规范：`docs/review/decision-management.md` §8.4
- 说明：RCP 是**提案**，不代表需求已经修改。`rcp_status=accepted` 只表示文字变更被批准，不表示已实现。
- 约束：批准前不得修改 `requirements.md`、`architecture.md`、`config-reference.md`、`testing.md`；`proposed_text` 保持 `null`。

## 总表

| ID | 标题 | rcp_status | kind | targets | owner_decision |
| --- | --- | --- | --- | --- | --- |
| RCP-01 | 收窄 Vary 范围为 AE-only（条件性，不推进） | deferred | substantive | CACHE-003, architecture §5.1, D35 | PD-01 |
| RCP-02 | 明确 background refresh 的 v1 范围 | draft | substantive | requirements §2.1, STATIC-003, CONC-002 | PD-09 |
| RCP-03 | 关闭窗口后清理恢复对象（方案 a） | draft | substantive | STORE-004 | PD-11 |
| RCP-04 | 按 D17 修正 CONC-001 验收 | proposed | substantive | CONC-001, testing.md | PD-16 |
| RCP-05 | 删除或调整负缓存承诺 | draft | substantive | CACHE-005, config-reference.md | PD-19 |

## RCP-01 收窄 Vary 范围（条件性）

```yaml
id: RCP-01
title: 若 PD-01 选 B，将 Vary 支持范围收窄为 AE-only（当前不推进）
rcp_status: deferred
kind: substantive
targets: [requirements.md#CACHE-003, architecture.md#5.1, decisions.md#D35]
reason: PD-01 已选定 A（完整 Vary）；AE-only 仅在维护者未来改选 B 时才需要
proposed_text: null
owner_decision: [PD-01]
relations: { changes: [] }
```

- **现状**：PD-01 已选定完整 Vary，本 RCP 不推进（`deferred`）。
- **恢复条件**：仅当维护者未来改选 AE-only 时，才重新提交并收窄 `CACHE-003`。
- **禁止**：把本 RCP 当作已批准；D42/D42b 不受影响。

## RCP-02 明确 background refresh 的 v1 范围

```yaml
id: RCP-02
title: 明确 background refresh / use_stale 的 v1 范围
rcp_status: draft
kind: substantive
targets: [requirements.md#2.1, requirements.md#STATIC-003, requirements.md#CONC-002]
reason: M0 关闭不等于完整 v1 取消；现有需求把后台刷新列为 v1 目标
proposed_text: null
owner_decision: [PD-09]
relations: { changes: [] }
```

- **前置条件**：维护者已选定保留完整 v1 需求、M0 关闭；仍需正式批准后修改需求。
- **若保留**：需先定义触发条件、单对象 lease、引擎级 Context/超时、失败退避、指标。
- **若取消**：修订需求，移除未实现承诺。

## RCP-03 关闭窗口后清理恢复对象（方案 a）

```yaml
id: RCP-03
title: 关闭窗口后清理恢复对象（方案 a）
rcp_status: draft
kind: substantive
targets: [requirements.md#STORE-004]
reason: STORE-004 需明确关闭后不复用关闭前对象；清理后按 MISS 回源
proposed_text: null
owner_decision: [PD-11]
relations: { changes: [] }
```

- **已选方案**：PD-11 选 a；关闭期间不读写缓存，再次启用时清理关闭前对象。
- **必须同时定义**：清理完成后正常 MISS 回源；清理失败或状态不确定时 BYPASS；不复用未经验证的旧对象。
- **注意**：不走方案 c，不需要为恢复对象建立强制验证状态机。

## RCP-04 按 D17 修正 CONC-001 验收

```yaml
id: RCP-04
title: 按 D17 修正 CONC-001 并发验收
rcp_status: proposed
kind: substantive
targets: [requirements.md#CONC-001, testing.md]
reason: CONC-001 的“100 并发只回源一次”与 D17 的失败/不可缓存语义冲突
proposed_text: null
owner_decision: [PD-16]
relations: { changes: [] }
```

- **语义**：拆分为三条验收：
  1. 成功且可缓存的 100 并发同 Key → origin 恰好一次；
  2. leader 失败/不可缓存 → 等待者各自回源（有界）；
  3. 队列满 → 直接回源，或明确可选 503。
- **性质**：按 D17 修正文字，不创建新 ADR，不修改 D17。

## RCP-05 删除或调整负缓存承诺

```yaml
id: RCP-05
title: 删除或调整 CACHE-005 的负缓存承诺
rcp_status: draft
kind: substantive
targets: [requirements.md#CACHE-005, config-reference.md]
reason: CACHE-005 承诺“404/410 仅显式负缓存”，但 Config/Rule 无对应字段
proposed_text: null
owner_decision: [PD-19]
relations: { changes: [] }
```

- **选项一**：删除承诺或标 Deferred。
- **选项二**：增加 `negative_ttl` / `negative_cache` 并定义确认规则；需同步 config-reference 与测试。
- **已选方向**：v1 `Deferred`，按选项一修订 CACHE-005；本阶段不引入负缓存配置。
- **2026-12-15 M0-DEC-1（D57）**：行为已冻结为方案 A：重新验证收到 404/410 时立即逻辑注销旧对象，不采用 D9 两次确认，不做负缓存。本轮 **未修改** `requirements.md`、`CACHE-005` 或 `config-reference.md`；RCP-05 仍为 `draft`，需求文字修订（选项一：v1 Deferred 或删除承诺）留待后续独立审查决定。不得把本提案视为已批准。
- **状态口径**：上文“已选方向：v1 `Deferred`”及变更历史中的“2026-12-08 维护者裁决：RCP-05 选定 Deferred”**仅表示行为方向选择**，不等于需求文本变更已批准；RCP-05 仍是 `draft`，需求文字尚未修改。

## 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：登记 RCP-01～RCP-05；仅 RCP-04 为 proposed |
| 2026-12-08 | 维护者裁决：RCP-01 转 deferred；RCP-03 改为方案 a（清理恢复对象）；RCP-05 选定 Deferred |
| 2026-12-15 | M0-DEC-1（D57）：RCP-05 行为面冻结为方案 A（404/410 立即逻辑注销、无负缓存）；RCP-05 保持 `draft`；`requirements.md` / `config-reference.md` 本轮未修改 |
