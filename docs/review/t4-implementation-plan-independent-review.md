# T4 实施计划独立审查

- 审查对象：`docs/review/t4-implementation-plan.md`、`docs/review/t4-test-matrix.md`
- **2026-12-12 历史说明：** 本文是 2026-12-11 的审查记录。PD-01 已 Accepted B；R-01/R-02/R-04 已由 D52 关闭；当前 T4 计划已冻结。本文件保留历史结论，不代表当前阻断项。
- 基线：`cf55a72d1a414d03c46c296703402f161406e163`（`Implement D50 fixed scheme identity`）
- 审查性质：**文档级独立只读设计审查**（非代码审查；未修改工作区、未运行测试/组装、未提交）
- 审查方式：由独立子代理在新上下文中执行；对照 `docs/architecture.md` §8–§9、`docs/requirements.md`（STORE/HTTP/LIFE/invariant #8）、`docs/review/decision-register.md`、`docs/decisions.md`，以及 `cache/pipeline.go`、`cache/engine.go`、`cache/key.go`、`cache/response_admission.go`、`cache/response_snapshot.go`。

## 1. 结论

- 计划是可靠的草案，且**自我阻断正确**（计划明确不构成编码授权）。
- 审查发现若干必须修正的问题；High/Medium 已在计划与测试矩阵中处置（见 §3）。
- **R-01 无法在 PD-01 Accepted 前关闭**，因此即使完成文档修订，**仍不构成 T4 编码授权**。
- 判定：**设计层面 CONDITIONALLY READY；T4 编码授权：未授予。**

## 2. 已核实的关键事实

- **R-01 真实存在**：`docs/architecture.md` §8.1 每个 Base Key 只有一个 `meta/<key>.json`，而 §8.3 索引键为 `key || variantHash`。计划 §3.2 正确将其保留为未决，**未选定方案 A/B**。
- `responsePipeline.cacheCandidate()` 与 `stale`/`no-cache` **未被**当作提交或服务许可（计划 §4 与 `pipeline.go` 一致）。
- 文件 `fsync` 与目录 `fsync`、rename 原子性假设、单进程租约假设**已在计划中陈述**。
- 基线 hash 正确；计划与测试矩阵**均声明未执行测试**，未冒充已完成。
- 决策状态表示：D50 `Accepted`、D16 `Superseded by D50`、PD-01/02/12/17 `proposed` 与登记册一致。

## 3. 发现与处置

### High

| ID | 发现 | 处置 |
| --- | --- | --- |
| H1 | STORE-004 要求“恢复访问时间”，但元数据字段与恢复表未持久化/恢复 last-access；索引中的 last-access 非权威。 | **已修复**：§3.3 增加持久化 `last access time`；§7 增加 last-access 缺失/损坏回退行；测试矩阵新增 `T4-051`（P0）。 |
| H2 | §6.3 写租约“每存储身份一个提交者”未定义粒度（Base Key vs `baseKey||variantHash`）；方案 B 下单 Base Key 元数据需 Base Key 级排他。 | **已修复**：§6.3 明确写租约粒度**依赖 R-01**，不在此冻结，实现前随 R-01 裁决。 |

### Medium

| ID | 发现 | 处置 |
| --- | --- | --- |
| M1 | R-06（空 Trailer map 差异）被列在“阻断实施”，但其本身只阻断 T5 最终提交。 | **已修复**：§0 重排为“阻断 T4 / 已由既有决策约束 / T5 阻断”，R-06 归入 **T5 阻断，非 T4 阻断**。 |
| M2 | 测试矩阵缺 LIFE-002（缓存 root 不可用→禁用+Tunnel 继续）、LIFE-003（优雅关闭清理）、STORE-002 写入取消、HTTP-004（不持久化 hop-by-hop）。 | **已修复**：新增 `T4-047`、`T4-048`、`T4-049`、`T4-050`（P0）。 |
| M3 | 计划决策依赖列表缺 PD-15 `accepted`，而固定 scheme token 依据 PD-15。 | **已修复**：头部决策依赖与 §2.2 明确 PD-15 `accepted`。 |

### Low

| ID | 发现 | 处置 |
| --- | --- | --- |
| L1 | R-05 只是复述已 Accepted 的 LIFE-002，并非新未决。 | **已记录**：§0 标注“已由 LIFE-002 约束”，移出未决。 |
| L2 | R-03 实际是“决定单进程假设”，而非开放问题。 | **已记录**：§0 标注为假设，v1 不支持多进程共享同一 root。 |
| L3 | 缺“按需 hash 校验 / 目录规模边界”测试。 | **已添加**：`T4-052`（P1）。 |

## 4. 决策状态保护（与登记册对照）

| 项 | 计划表示 | 登记册 | 一致 |
| --- | --- | --- | --- |
| D50 | Accepted | Accepted | ✓ |
| D16 | Superseded by D50 | Superseded by D50 | ✓ |
| PD-15 | accepted（本次已补） | accepted | ✓ |
| PD-01 | proposed | proposed | ✓ |
| PD-02 | proposed | proposed | ✓ |
| PD-12 | proposed | proposed | ✓ |
| PD-17 | proposed | proposed | ✓ |

## 5. 实施前仍需关闭的阻断项

- **R-01**（Variant 元数据布局）：必须由 PD-01 裁决；实施者不得自选方案 A/B。→ 阻断 T4a 最终布局。
- **R-02**（durability/目录 fsync 平台语义）：阻断 T4b。
- **R-04**（元数据隐私）：阻断 T4a 元数据 schema。
- **R-07**（PD-01/02/12/17）：阻断对应协议字段与行为。

> R-06 属 **T5** 最终提交阻断，不影响 T4 设计定稿。

## 6. 最终判定

- **文档设计：有条件通过**（High/Medium 已处置；Low 已记录）。
- **T4 编码授权：未授予。**
- **Engine 接线：禁止。**
- **HIT/MISS：保持关闭。**
- **T6 singleflight：未启动。**

在上述阻断项获得明确裁决、计划完成修订并经维护者复审之前，不应开始 T4 编码。
