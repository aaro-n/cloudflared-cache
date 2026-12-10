# T2b 实施计划与结果：Vary 运行时身份计算

- 日期：2026-12-10
- 性质：**scoped implementation authorization**。仅授权 T2b 运行时变体身份计算，不代表 PD-01 Accepted，不授权缓存查找、存储、HIT/MISS、singleflight 或重新验证。
- 状态：`implemented`，待独立只读复审。

## 1. 范围

实现：

- T2 eligible 请求 + P3 已规范化的 `Accept-Encoding` → Vary 运行时身份。
- 从响应 `Vary` 解析显式维度。
- 复用 T2a 的预算、presence、字段行边界与 Hash 算法。
- 处理 `Vary: *`、非法成员、预算超限、缺失/空值/多字段行。
- Engine 对 eligible 响应计算身份，但结果暂不消费、不记录生产日志。

不做：

- 候选索引、查找、上限策略
- 响应准入（状态码、Cache-Control、Set-Cookie、CE、Date/Expires）
- Store / HIT / MISS / singleflight / 304 / stale
- 磁盘写入、指标、Admin

## 2. 编码前四项核对

| 项 | 结论 | 依据 |
| --- | --- | --- |
| A. 无 Vary 时的隐式 AE | 已有明确决策：必须保留隐式 AE | D13；D42；`variantKeyFor` 始终加入一次 AE；`TestTCC2BudgetCanonicalAE` 以 `names=nil` 验证预算含 AE |
| A. `Vary: Accept-Encoding` | 与隐式 AE 完全一致，只计一次 | `parseVaryNames` 移除显式 AE；`TestTCC2VaryExplicitAEDedup` |
| B. 缺失 vs 显式空 vs 多字段行 | 已保留 | `headerField` 使用 map presence，不使用 `Header.Get`；`TestTCC2VaryMissingVsEmpty`、`FieldLineBoundary`、`FieldLineOrder`、`BudgetMissingEmpty` |
| C. 8192 预算 | 复用既有常量与算法，不新增预算 | `acceptencoding.go` 的 `maxVariantSize`；`variantBudget` 先全量预算、后 Hash；`addBudget` 加法前检查 |
| D. 生产诊断日志 | 不新增 | 纯函数测试验证 `variantDecision`；Engine 测试只验证原样透传 |

结论：四项均有明确既有决策或实现依据，未发现规格缺口。

## 3. 接口

```go
type variantDecision struct {
    computed bool
    reason   variantReason
    names    []string
    key      variantKey
}

func evaluateResponseVariant(
    req *http.Request,
    decision requestDecision,
    resp *http.Response,
) variantDecision
```

约束：

- `decision.eligible` 是必要前提；bypass 请求返回 `variantRequestBypass`。
- `req`/`resp` 为 nil → `variantInvalidInput`。
- `decision.aeCanonical` 为空 → `variantAEInvalid`（防御性；T2 eligible 已保证非空）。
- `Vary: *` → `variantVaryStar`。
- 非法 Vary 成员 → `variantVaryInvalid`。
- 预算/Hash 失败 → 静态 reason，零 key，不返回部分结果。
- 只读 Header；不读/不关/不替换 Body；不修改状态码。
- 响应 `Vary` 不反向改变 T2 请求准入结论。

## 4. 复用与最小重构

- `variantKeyFor` 保留 T2a 行为：解析请求 AE 后调用共享实现。
- 新增内部 `variantKeyForCanonicalAE`：接收 T2 已规范化的 `aeCanonical`，避免再次解析请求头。
- 预算与 Hash 仍只有一份实现（`variantBudget` + `walkDimensions`）。
- T2a 现有测试全部保持通过。

## 5. Engine 接线

`Engine.RoundTrip` 在 origin 返回后，仅当：

- `err == nil`
- `resp != nil`
- `decision.eligible == true`

调用 `safeEvaluateResponseVariant`。结果当前**不记录日志、不存储、不 lookup**；T3b/T4 再接消费方。`safeEvaluateResponseVariant` 使用 recover，保证缓存内部异常不影响代理路径。

## 6. 测试

新增 `cache/variant_runtime_test.go`，覆盖：

- 无 Vary：仅隐式 AE。
- `Vary: Accept-Encoding`：与隐式 AE 相同，只计一次。
- 不同 AE：不同身份。
- `Vary: Accept-Language`：不同值不同身份；相同值相同身份。
- 缺失 vs 显式空：预算相同、Hash 不同。
- 单行 `a,b` vs 两行；字段行顺序变化。
- `Vary: *`、非法 Vary、预算超限：零 key。
- bypass 请求：不计算。
- nil 输入：保守旁路。
- 不修改请求/响应，不读/不关 Body。
- `variantKeyFor` 与 `variantKeyForCanonicalAE` 结果一致。
- Engine：eligible 响应原样透传，origin 只调用一次，Body 未被消费。

## 7. 状态与遗留

- PD-01 保持 `proposed`；本轮是 scoped implementation authorization。
- PD-15 / XFP 保持 `pending-evidence`；T2b 不改变 XFP 语义，不开放 HIT。
- F-103 保持 Open；未新增长度魔数。
- 候选索引、查找、上限和响应准入未实现。
- 不存在生产 `cache_variant` 日志。

## 8. 独立复审结果（2026-12-10）

- 结论：无 High。
- M1：`parseVaryNames` 在运行时 Vary 路径上的成员数量分配属于 F-103；按维护者要求不新增预算，继续 Open。
- L1：`Vary: Host` 因 net/http 的 Host 提升而始终 missing；Base Key 已包含 host，接受为已知限制。
- L2：新增 `variantDecision.usableKey()`，只有 `computed=true` 才返回 key；已补测试。
- L3：Engine 的 Header 快照和 recover 为 fail-open 设计；结果在 T3b/T4 才消费。
- 复审记录见 `docs/review/t2b-independent-review.md`。
