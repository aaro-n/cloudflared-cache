# R-01 / PD-01：Variant 元数据持久化方案（决策材料）

- 状态：**决策材料 / 选项分析**，不是决策，也不构成编码授权。
- **2026-12-12 状态：** PD-01 B 已 Accepted；D52 已采纳“每 Variant 独立 metadata + variant-aware Body 路径”并冻结。本文件保留分析历史，不再作为未决项。
- 基线：`cf55a72d1a414d03c46c296703402f161406e163`（`Implement D50 fixed scheme identity`）。
- 关联：`docs/review/t4-implementation-plan.md` §3.2（R-01）、`docs/review/decision-register.md` PD-01、`docs/architecture.md` §5.1/§8、`docs/requirements.md` STORE-001..004 / CACHE-003。
- 本轮边界：**不修改决策登记册、不改变 PD-01 状态、不修改三份 T4 文档、不写代码、不提交、不推送。**

> 本文件只把 R-01 拆成“PD-01 必须决定的 HTTP/Vary 语义”和“纯存储实现选择”两部分，并给出条件性推荐。最终变体持久化协议以 PD-01 正式裁决为准，实施者不得自选。

## 1. 事实依据（来自当前仓库）

1. **最终对象键**：`baseKey || variantHash`（`architecture.md` §5.1）。
2. **索引键**：`key || variantHash`，64 片 map（`architecture.md` §8.3）。
3. **磁盘布局**（`architecture.md` §8.1）：
   ```text
   bodies/<key[0:2]>/<key[2:4]>/<key>/<generation>.body
   meta/<key[0:2]>/<key[2:4]>/<key>.json
   ```
   注意：`meta` 与 `bodies` 路径都**只有一个 Base Key 维度**，没有 variant 维度。
4. **变体身份已包含隐式 Accept-Encoding**：无论响应是否声明 `Vary`，T2b 始终把 `accept-encoding` 作为一个隐式维度写入 `variantHash`（`vary.go:122-147`、`variant_runtime.go:68`）。因此同一 `baseKey` 在不同 `Accept-Encoding` 下天然产生多个 `variantHash`。
5. **PD-01 当前状态**：`proposed`，`gate-0(decision, evidence)`；选项为 A 完整 Vary / B AE-only + 非 AE Vary 旁路；`next` 明确“正式 Accepted 前不得进入 lookup/store/HIT”（`decision-register.md` PD-01）。
6. **D42 事实**：D42/D42b 已批准 AE 变体 Key 与表示契约（PD-01 条目“事实”段）。

## 2. 核心判断：多 Variant 不是 PD-01 独占的问题

关键结论：**即使 PD-01 选择 B（AE-only），同一 `baseKey` 仍然存在多个变体**，因为 `Accept-Encoding` 是已批准的隐式变体维度（D42）。PD-01 决定的是“是否把非 AE 的 `Vary` 也纳入身份”，而不是“是否存在多变体”。

因此 R-01 必须解决的多变体持久化问题，至少由**已批准的 AE 变体身份**驱动；PD-01 只决定变体身份的*范围上限*（维度集合），不改变“一个 Base Key 可能对应多个对象”这一事实。

同时，当前 `§8.1` 中 `meta/<key>.json` 与 `bodies/<key>/<generation>.body` 都缺少 variant 维度，这与 `baseKey || variantHash` 对象键不一致。R-01 的范围应覆盖 **meta 与 body 两条路径**，而非仅 meta 文件。

## 3. 决策分层

### 3.1 必须由 PD-01 决定（HTTP/Vary 语义）

- v1 变体维度范围：完整 `Vary`（选项 A）还是 AE-only + 非 AE `Vary` 旁路（选项 B）。
- 非 AE `Vary` 无法安全处理时的旁路策略。
- 候选上限、304 重建是否纳入变体身份。
- 变体身份的最终 schema 版本（现有 `variantHashVersion = "v1"` 是否随 PD-01 变更）。

这些属于 HTTP 缓存语义，不能由存储设计替代决定。

### 3.2 纯存储实现选择（PD-01 不直接决定）

- 元数据文件基数：每个 Variant 独立文件（方案 A）还是每个 Base Key 一个文件含多条目（方案 B）。
- Body 文件名是否包含 `variantHash`（variant-aware 路径）。
- last-access 持久化方式（显式字段 vs 文件 mtime）。
- 分片深度、trash 命名、generation 计数器归属。
- 读写租约粒度（`baseKey` 级 vs `baseKey||variantHash` 级）。

这些是存储实现选择，只要与 PD-01 确定的变体身份模型（`baseKey || variantHash`）一致即可。

> 结论：**R-01 的“A/B 方案选择”属于 §3.2 的存储选择**；其前置是 PD-01 先固定变体身份模型（§3.1），但只要 PD-01 保持在 `baseKey || variantHash` 的已批准框架内，存储方案 A/B 的评估可以先做，不能先“冻结”。

## 4. 方案 A：每个 Variant 独立元数据文件

### 4.1 布局

```text
<root>/v1/
  meta/<k0:2>/<k2:4>/<key>/<variantHash>.json
  bodies/<k0:2>/<k2:4>/<key>/<variantHash>/<generation>.body
  tmp/<random>.body
  tmp/<random>.meta
  trash/<random>
```

- `meta` 与 `bodies` 都显式带 variant 维度，与对象键 `baseKey || variantHash` 一一对应。
- `meta` 文件名只用 hash，不暴露 URL/Path/Query。

### 4.2 逐项分析

| 维度 | 评估 |
| --- | --- |
| 原子替换 | 每个 Variant 独立 `temp→rename`，互不影响；崩溃窗口只涉及单个变体。**优** |
| 并发更新 | 不同 Variant 可用 `baseKey||variantHash` 级写租约并行提交；无共享文件写冲突。**优** |
| 崩溃恢复 | 每个 meta 与自己的 body generation 配对，孤儿/缺失判定局部化；恢复逻辑简单。**优** |
| 读写租约 | 租约天然按 `baseKey||variantHash`；淘汰单个变体不影响其他变体。**优** |
| 索引恢复 | 扫描 meta 目录，一篇文件对应一个索引项，直接重建 `key||variantHash`。**优** |
| 文件规模 | meta 文件数 ≈ 变体数，目录扇出增大；inode 压力高于方案 B。**劣** |
| 按 Base Key 枚举/清除 | 需要遍历 `<key>/` 目录；单 Key 变体数受预算约束（变体预算 8 KiB），规模可控。**中** |
| last-access 持久化 | 可写入各自 meta，或直接用该 meta 文件 mtime，避免跨变体写放大。**优** |

## 5. 方案 B：单 Base Key 元数据文件含多 Variant 条目

### 5.1 布局

```text
<root>/v1/
  meta/<k0:2>/<k2:4>/<key>.json        # 内含 variants: [ {variantHash, generation, ...}, ... ]
  bodies/<k0:2>/<k2:4>/<key>/<generation>.body   # generation 需全局唯一
```

### 5.2 逐项分析

| 维度 | 评估 |
| --- | --- |
| 原子替换 | 更新任一 Variant 都要重写整个 meta 文件（读-改-写 + temp→rename）；写放大与崩溃窗口随变体数增长。**劣** |
| 并发更新 | 不同 Variant 的提交在同一文件上竞争，必须用 **Base Key 级**写租约串行化；耦合本可独立的对象。**劣** |
| 崩溃恢复 | 一次 torn rewrite 可能丢失该 Base Key 的**全部**变体；恢复需逐条目校验 body generation，逻辑更复杂。**劣** |
| 读写租约 | 租约仍可按变体，但写租约被迫粗化为 Base Key 级。**中/劣** |
| 索引恢复 | 一个文件产出多个索引项，需解析条目集合；损坏即失去多条目。**中** |
| 文件规模 | meta 文件数最少（≈ Base Key 数），inode 压力低；但单文件更大且随变体增长。**优/中** |
| 按 Base Key 枚举/清除 | 单文件即可枚举/清除一个 Base Key 的所有变体。**优** |
| last-access 持久化 | 若 last-access 需持久化，每次读取都改写共享文件 → 严重写放大；只能退化用 mtime 或另设 per-variant 访问文件。**劣** |

## 6. 对比汇总

| 维度 | 方案 A（每 Variant 独立） | 方案 B（单 Base Key 多条目） |
| --- | --- | --- |
| 原子性/崩溃窗口 | 局部、小 | 全局、随变体增长 |
| 并发提交 | 变体级并行 | Base Key 级串行 |
| 恢复复杂度 | 低 | 高 |
| last-access 持久化 | 自然 | 严重写放大 / 需额外机制 |
| inode / 目录扇出 | 较高 | 较低 |
| 按 Base Key 枚举/清除 | 需目录遍历（规模受预算约束） | 单文件 |
| 与 `baseKey||variantHash` 对齐 | 直接 | 需文件内映射 |

## 7. 推荐（条件性）

**推荐方案 A（每个 Variant 独立元数据 + variant-aware body 路径）**，作为存储层设计默认，条件如下：

1. **PD-01 先固定变体身份模型**（保持 `baseKey || variantHash` 与已批准的隐式 AE 维度）；本推荐不预设 PD-01 选 A 还是 B。
2. **PD-02 明确 `Content-Encoding` 支持集合**：存储的表示需与 `Content-Encoding` 语义一致，variant 元数据应记录该信息。
3. **last-access 策略二选一并记录**：显式 per-variant 字段，或 meta 文件 mtime；若选显式字段，方案 A 仍无写放大。
4. **按 Base Key 清除**采用受控目录遍历（单 Key 变体数受 8 KiB 变体预算约束），不假设全盘扫描。

**理由**：方案 A 天然对齐 `baseKey || variantHash`，原子性与恢复最局部，避免方案 B 的共享文件写放大与 Base Key 级写租约耦合（该耦合正是 T4 计划 H2 指出的写租约粒度问题）。方案 B 仅在“按 Base Key 枚举/清除优先且可接受 Base Key 级串行与 mtime last-access”时才值得考虑。

### 7.1 正式接受前必须补充的约束

即使选择方案 A，正式批准前仍需明确以下约束：

1. **Variant 身份稳定性**：`variantHashVersion` 必须显式定版；PD-01 后续调整不得静默复用旧身份，需要版本升级或显式不兼容策略。
2. **Base Key 级管理**：文件按 Variant 分开后，仍必须定义按 Base Key 的清理、统计、淘汰和恢复行为，不能因物理分文件而丢失聚合管理能力。
3. **并发与旧 generation**：同一 Variant 更新期间，旧 generation 的读租约如何保护其 Body 必须明确，避免 metadata 已替换而旧读者仍在访问的文件被提前删除。

**last-access 与布局解耦**：last-access 持久化方式不应被 A/B 文件布局绑死；应分别评估“显式 metadata 字段更新”“文件 mtime”“独立访问记录”三种方式在写放大、恢复正确性和并发上的代价，再单独决定（对应 Q-4）。

## 8. 风险与待确认事项

| ID | 事项 | 影响 |
| --- | --- | --- |
| Q-1 | PD-01 最终选 A（完整 Vary）还是 B（AE-only） | 决定变体维度上限；两种都需多变体布局 |
| Q-2 | 变体身份 schema 版本是否随 PD-01 变更 | 影响 `variantHashVersion` 与磁盘对象可读性 |
| Q-3 | `Content-Encoding` 支持集合（PD-02） | 存储表示能否正确回放 |
| Q-4 | last-access 持久化方式（显式 vs mtime） | 写放大与恢复正确性 |
| Q-5 | 单 Key 变体上限与目录扇出对 inode 的影响 | 容量规划 |
| Q-6 | 按 Base Key 清除/管理的复杂度 | Admin（未来）与 GC |
| Q-7 | 是否允许未来在同一 Base Key 下出现大量变体（完整 Vary） | 方案 A 文件数增长 |
| Q-8 | 同一 Variant 更新时旧 generation 的读租约保护 | metadata 替换后提前删除旧 Body 的正确性 |
| Q-9 | Base Key 级清理/统计/淘汰/恢复能力 | 物理分文件后是否丢失聚合管理 |

## 9. 明确不做（本轮）

- 不修改 `docs/review/decision-register.md`，不改变 PD-01/PD-02/PD-12/PD-17 状态。
- 不修改 `t4-implementation-plan.md` / `t4-test-matrix.md` / `t4-implementation-plan-independent-review.md`。
- 不修改 `docs/architecture.md` §8.1（variant-aware 路径的修订应在 PD-01 裁决后由决策文档更新，而非本材料）。
- 不写 Go 源码/测试/补丁，不提交、不推送。

## 10. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版决策材料：记录多 Variant 由已批准隐式 AE 维度驱动（非 PD-01 独占）、meta/body 路径均缺 variant 维度；比较方案 A/B 的原子性、并发、恢复、租约、索引、规模；给出条件性推荐 A（未裁决，未编码） |
| 2026-12-11 | 补充正式接受前约束：Variant 身份稳定性、Base Key 级管理、旧 generation 读租约保护；明确 last-access 与文件布局解耦、单独评估（Q-8/Q-9） |
