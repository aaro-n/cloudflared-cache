# T2 完整变体 Key 与预算：设计方案（修订稿 v2，待审查，未批准实施）

- 日期：2026-12-08
- 性质：**设计提案，不是实现授权。** 本轮不修改生产代码、测试、Accepted ADR、Engine、配置或 patches。
- 本修订处理维护者 2026-12-08 的逐项裁决：缺失/空值区分、非法 Vary、字段行边界、Base Key 核对、候选索引、F-103 量化分析、PD-01 状态。
- 前置条件：PD-01 仍为 `proposed`，Gate 0 未关闭。**实现前必须先完成 PD-01 正式裁决与 Gate 0 记录。** 本设计不改变 PD-01 状态。

## 0. 未冻结事项摘要

| # | 事项 | 本轮状态 | 本稿处理 |
| --- | --- | --- | --- |
| 1 | 非 AE 值的字段行边界与 Hash 编码 | **已批准** | presence + 长度前缀，保留字段行顺序 |
| 2 | 候选上限数值与策略 | 未冻结 | 只给策略分析，不写死 8 |
| 3 | Base Key 编码 | 未冻结（长度前缀为候选） | 逐维列出待确认问题 |
| 4 | 显式 AE 去重 | **已批准** | 保留 |
| 5 | 非法 Vary 成员 | **已修正** | 整个响应不存储 |
| 6 | 缺失/空 Vary 响应头 | 有条件批准 | 先做语法验证；空列表 = 无显式维度 |
| 7 | 请求缺失字段 | **已修正** | 预算按 `name=`；Hash 区分三态 |
| 8 | F-103 风险 | 部分接受（分析非实测） | 保持 Open，补证据计划 |
| 9 | PD-01 | Gate 0 未关闭 | 保持 `proposed` |

## 1. 决策映射

| 决策/文档 | 本设计如何遵守 | 是否改变语义 |
| --- | --- | --- |
| D35 | base key 组成沿用既有定义；编码细节需单独确认 | 否（但见 §3 差异项） |
| D42/D42b | AE 维度值使用 P3 `canonicalAcceptEncoding`；不实现 CE 策略 | 否 |
| CACHE-003 | 支持 Vary、头名大小写不敏感、`Vary: *` 永不写入、不跨变体命中 | 否 |
| PD-01 | 目标为完整 Vary；状态仍 `proposed`，实现前需正式裁决 | 否 |
| PD-13 | 多字段 AE 未决定；T2 只接受单字段 | 否 |
| 8 KiB 预算冻结 | 按冻结公式计算预算；Hash 编码可不同（见 §5） | 否 |
| F-010 | baseKey → 有界候选；不做全盘扫描 | 否 |
| F-101 | T2 实现完整预算后仍需独立验收 | 否 |
| F-103 | 量化分析，保持 Open；不批准风险豁免 | 否 |

## 2. 缺失字段、显式空字段与字段行边界（修订）

RFC 9111 §4.1 的选择语义要求：请求字段缺失时，只有另一个请求同样缺失才可能匹配。因此 **Key 必须区分 presence**，不能只看规范化后的空字符串。

### 2.1 四种状态

```text
missing              name=<absent>
present-empty        name=<present, zero bytes>
present-one-value    name=<present, one non-empty value>
present-multiple     name=<present, multiple field lines, order preserved>
```

- 预算：四种状态都按冻结公式计算。缺失与显式空都贡献 `len(name) + 1 + 0`；预算不因 presence 改变。
- Hash：必须编码 presence 与字段行边界，不能依赖逗号连接。
- **预算长度与 Hash 编码长度可以不同**；不为「让两者相等」牺牲匹配语义。

### 2.2 非 AE 字段的规范化

保守规则：

- 字段名称先规范化为小写 ASCII；非法名称不做猜测。
- 字段值保留原始字节，不擅自改变大小写、空白或顺序。
- 字段行数量与每行长度都必须进入 Hash 编码。
- 不允许通过排序字段行改变请求语义；字段行顺序原样保留。
- Hash 的维度顺序固定为「规范化字段名称排序」；维度内部的值顺序是请求字段行顺序。
- 不做跨行的无条件 `join` 后再哈希；字段行边界进入 Hash 编码。
- 若某个字段需要 RFC 允许的字段行合并，必须按该字段的规范单独论证，不在本设计默认开启。
- 无法安全处理的字段 → 整个请求不参与缓存（BYPASS），不猜测。
- 预算表示（逗号连接的逻辑值）不得重新用于 Hash。

### 2.3 非 AE 字段的预算值

逐维预算公式（与冻结公式等价，但不先创建 join 字符串）：

```text
missing:        L_i = len(lowercase(name)) + 1
present(n_i>0): L_i = len(lowercase(name)) + 1 + Σ_j len(value_ij) + (n_i - 1)
```

- `n_i` 是存在的字段行数；`(n_i - 1)` 就是行间逗号。
- 必须在分配 join 字符串之前完成长度预检；直接扫描原始字段行累加。
- 单行值 `a,b` 与两行 `a`、`b` 的预算可能相同，但 Hash 不同；这是刻意设计。

## 3. Base Key 核对（未冻结）

### 3.1 现有定义

`docs/architecture.md` §5：

```text
baseKey = SHA-256(
  "v1\n" + lowercase(hostWithoutPort) + "\n" + normalizedPort + "\n" +
  effectiveScheme + "\n" + escapedPath + "\n" + rawQuery
)
```

D35 的表述是：host + path + query + Vary + 隐式 Accept-Encoding。

### 3.2 核对结果

| 维度 | 必须确认的问题 | 当前 architecture §5 | 处理 |
| --- | --- | --- | --- |
| host | 是否包含端口？是否小写规范化？ | `hostWithoutPort`，小写 | 需确认 D35 的 “host” 是否包含 scheme/port |
| port | 默认端口是否省略？是否单独参与 Key？ | 80/http、443/https 归一，其他保留；单独参与 | 需确认是否属于 D35 组成 |
| scheme | 是否区分 HTTP/HTTPS？来源优先级？ | `X-Forwarded-Proto` > `URL.Scheme` > `https` | 需确认是否属于 D35 组成 |
| path | 使用原始 RequestURI 还是 `EscapedPath()`？空路径？ | `EscapedPath()`，空则 `/`，不做 `..` 归并 | 需确认与 D35 的 “path” 一致 |
| query | 是否保留参数顺序、重复参数、原始转义？ | `RawQuery` 原样，不排序、不解码 | 已与 architecture 一致；不得改语义 |

结论：**组成未冻结。** 如果 D35 的 Accepted 语义与 architecture §5 冲突，应修订 architecture 文档（经 RCR/ADR 流程），而不是让新设计静默覆盖旧决策。

### 3.3 候选编码（待确认）

推荐使用长度前缀，避免分隔符歧义；**不作为已批准决策**：

```text
LP(x) = uvarint(len(x)) || x

baseCanonical = "v1" || LP(host) || LP(port) || LP(scheme) || LP(path) || LP(query)
baseKey       = SHA-256(baseCanonical)
```

- 版本前缀 `"v1"` 用于 schema 隔离。
- 是否保留 scheme/port、以及长度前缀是否替换 architecture 现有编码，需维护者确认；本稿不修改 architecture。

## 4. 显式 Vary 处理（修订）

### 4.1 解析

1. 按顺序读取响应所有 `Vary` 字段行。
2. 每行按 `,` 分割；每个成员只去 SP/HTAB OWS。
3. 空成员按 list rule 忽略（`Vary: ,` 合法，表示无维度）。
4. 每个非空成员必须是合法 token（ASCII tchar），转小写后去重、排序。
5. **去 OWS 后恰好等于 `*` 的成员是通配符 → 永不存储**；包含 `*` 但不等于 `*` 的合法 token（如 `x*a`、`a*b`）仍按普通字段名处理。
6. **任何非法非空成员（含非法字符、非 ASCII）→ 整个响应不存储（BYPASS store），不得忽略后继续缓存。**

### 4.1.1 `*` 的成员判定

必须检查解析后的**完整成员**是否等于 `*`，不能扫描字段行中是否出现过 `*` 字符。

| Vary 成员（去 OWS 后） | 处理 |
| --- | --- |
| `*` | 通配符：整个响应永不存储 |
| `accept-encoding` | 合法字段名 |
| `x*a` | 合法普通字段名 |
| `a*b` | 合法普通字段名 |
| `a/b` | 非法字段名 → 整个响应不存储 |
| `a:b` | 非法字段名 → 整个响应不存储 |

空成员按 HTTP list rule 忽略；但不得因为忽略空成员而忽略非法的非空成员。

### 4.2 空 Vary 与缺失

- 缺失 `Vary`：无显式维度。
- 显式空 `Vary:` 或仅空成员：**先做语法验证**；合法空列表 → 无显式维度。
- 非法语法 → 整个响应不存储（见 4.1）。
- 两种情况都仍包含隐式 AE。

### 4.3 非法/遗留元数据

- 查找时若候选记录的 names 含 `*`、非法 token 或未知 schema：视为不匹配，并标记为待清理；不得据此返回 HIT。

### 4.4 显式 Accept-Encoding 去重（已批准）

- 显式 Vary 含 `accept-encoding`（大小写不敏感）时，从显式集合移除，由隐式 AE 统一提供一次。
- 预算与 Hash 都只计一次。

## 5. Key 编码（修订）

### 5.1 维度编码

```text
presence = 0 (missing) | 1 (present)
dim = LP(lowercase(name)) || presence || uvarint(len(values)) || Σ LP(value_i)

variantCanonical = "v1" || uvarint(len(dims)) || Σ dim
variantHash      = SHA-256(variantCanonical)
```

- `missing`：presence=0，`count=0`，不写任何值。
- `present-empty`：presence=1，`count=1`，写 `LP("")`。
- `present-one-value`：presence=1，`count=1`，写 `LP(value)`。
- `present-multiple-values`：presence=1，`count=k`，按**原字段行顺序**逐个写 `LP(value_i)`；不得排序。
- present 但接口给出零个值：归一为 `present-empty`（count=1，`LP("")`）；正式接口不应产生该状态。
- 单行 `a,b`（count=1）与两行 `a`、`b`（count=2）必然不同。
- AE：presence=1，单值 = `canonicalAcceptEncoding(ae)`；多字段由 P3 拒绝。
- 版本前缀与长度前缀均为候选编码，需确认后才冻结。

### 5.2 预算与 Hash 分离

- 预算仍按冻结公式，使用 `budgetValue`（逗号连接）计算。
- Hash 使用长度前缀与 presence；两者长度不要求相等。
- 先预算、后哈希；超限不产生 Key。

## 6. 预算算法（伪代码）

```text
func variantSizeAndHash(req, names) (hash, ok):
    h := sha256("v1")
    size := 0
    for i, name in names:                    # 排序、去重、含隐式 AE
        values, present := requestField(req, name)
        size += len(name) + 1
        if present and len(values) > 0:
            for j, v in values: size += len(v)
            size += len(values) - 1          # 行间逗号
        if size > 8192:
            return zero, false               # BYPASS：不 join、不哈希、不写索引
        writeDim(h, name, present, values)   # 长度前缀 + presence + 字段行数
    return h.Sum(), true
```

- 不因 presence 改变预算。
- 缺失字段仍计 `name=`。
- 去重后的 AE 只出现一次。
- 超限只旁路缓存，不影响原始请求转发。

## 7. 候选索引（修订）

### 7.1 逻辑模型

```text
variantMeta {
    names      []string   // 排序、小写、含 accept-encoding
    hash       [32]byte
    schema     string
    generation uint64
    expiresAt  time.Time  // 可选，供替换过期候选用
}

index[baseKey] -> bounded []variantMeta
```

- **不持久化请求头值**；查找时从当前请求重算。
- 减少敏感数据留存，也避免值与 Hash 不一致。

元数据校验（不得因为不存 values 就只比 hash）：

- `names` 必须完整、小写、排序、合法 token，且 `accept-encoding` 恰出现一次。
- `schema` 必须等于当前版本。
- `generation` 必须有效（未失效、未被更新的 generation 取代）。
- Hash 必须使用**候选自己的 names** 重算，不得用请求侧推断的名称集合替代。
- 元数据损坏、字段缺失、长度异常 → 按不匹配处理，并标记待清理，不得误命中。
- 候选数量限制在重启恢复路径也必须执行。

### 7.2 查找

```text
candidates := index[baseKey]
for c in candidates:
    if !validMeta(c): skip            # schema/generation/names 校验
    hash, ok := variantSizeAndHash(req, c.names)
    if !ok: BYPASS
    if hash == c.hash: HIT candidate
return MISS
```

### 7.3 上限策略（未冻结）

不把 8 写入决策；先列出需要评估的策略：

| 策略 | 优点 | 缺点 | 待测问题 |
| --- | --- | --- | --- |
| 拒绝新变体 | 不淘汰可能有效的变体；实现简单 | 达到上限后新变体持续 MISS/BYPASS | 上限后是否长期不可缓存 |
| 优先替换过期候选 | 保留新鲜变体，清除无效占位 | 需要可靠过期元数据 | 过期判定与并发 |
| LRU 淘汰 | 适应新变体 | 需要访问跟踪与原子删除；可能抖动 | 热变体保护、并发删除 |
| 按 generation 替换 | 与 304/重启一致 | 需要 T3 原子性支持 | 旧请求引用 |

- 本稿建议：**优先替换过期/非法候选，否则拒绝新变体**；数值与是否可配置需测量后决定。
- 上限作用域：每个 baseKey（不是全局）。
- 重启恢复：只加载合法 schema；超过上限时按 generation/新鲜度保留有界子集，其余标记待清理，不做无界加载。
- 304 改变 Vary 名称：独立工作项，要求原子替换与失败回滚；不与普通 Key 计算混在一起。

## 8. F-103 资源风险分析（未批准豁免）

以下为**量级估算，不是实测性能结论**；一次字节检查不等于一次机器指令，且解析可能对部分字节多次检查。不得把本节当作 CPU 上界或性能验收依据。设输入字节数 N。

### 8.1 最坏输入与扫描

| 路径 | 输入上界 | AE 最坏扫描 | 分配 |
| --- | --- | --- | --- |
| HTTP/2 | `MAX_HEADER_LIST_SIZE ≈ 1,048,896 B` | 约 1.05M 次字节检查（单巨型 token） | 无按输入比例的分配 |
| QUIC | capnp 单消息 `64 MiB` | 约 67.1M 次字节检查 | 同上；Edge 侧实际上限未证实 |

### 8.2 单巨型 token 与多 token

- 单巨型 token：`isTChar` 扫描 N 字节，随后预算拒绝；无 token 复制。
- 多 token：总扫描仍为 O(N)，另加每条指令的 map/预算开销；AE 预算在累计 canonical >8192 后停止，但全为空元素（大量逗号）时仍需扫完 N 字节。
- 空元素：每个逗号 O(1)，无分配。

### 8.3 分配与并发

- AE：token 为子串；预算先于 `ToLower`；canonical ≤8176；指令切片受预算约束（约 4K 条量级）。
- T2：非 AE 值不 join 到 Hash；预算先于哈希；Hash 流式写入。
- 并发：CPU 随并发大请求线性增长；每请求内存近似常数；QUIC `MaxIncomingStreams = 1<<60`，流数量不构成限制。
- 因此风险主要是 CPU 抢占，不是内存放大。

### 8.4 后续证据计划

1. 单个巨型 token 的 benchmark。
2. 大量短 token 与空元素的 benchmark。
3. 低并发与高并发下的 CPU、延迟对比。
4. 确认 QUIC 实际可到达 AE parser 的最大输入规模。
5. 根据结果决定是否需要独立的传输层 Header 总量限制。

结论：F-103 保持 Open；本节的量级估算不作为性能验收或风险豁免依据，P3 不需要回退，也不现在新增长度魔数。

## 9. 工作拆分（避免混成一个任务）

| 工作项 | 内容 | 独立性 |
| --- | --- | --- |
| T2a 纯函数 | Vary 解析、维度编码、presence、预算、Key | 无 I/O；单元测试 |
| T2b 候选模型 | 有界候选、查找、上限策略、schema 校验 | 使用内存/假存储；不冻结磁盘格式 |
| T3a 持久化与原子性 | 元数据 schema、304 Vary 变化、重启迁移、generation/CAS | 独立失败路径与原子性测试 |
| T3b 数据路径 | HIT/MISS、Engine 接线、转发保证 | 独立 A/B 与回归测试 |

> 2026-12-10 范围修订：维护者授权的 **T2b 仅指运行时变体身份计算**（T2 eligible + 规范化 AE + 响应 Vary → `variantDecision`），不包含本节的候选索引、查找或上限策略。候选模型仍归 T3b/T4；T2b 结果暂不消费、不开放 HIT。

每个工作项需要单独的原子性与失败测试；不得把 304、候选替换、schema 迁移并入普通 Key 计算。

## 10. T2a 测试分组（已物化，verified）

### 10.1 第一组：语义明确，可在 seam 批准后物化

| 组 | 用例 | 重点 |
| --- | --- | --- |
| Presence | TC-C2-VARY-14..16 | 缺失 vs 显式空 vs 有值；预算相同、Hash 不同；多行顺序保留 |
| `*` 成员 | TC-C2-VARY-17 | `*` 成员不存储；`x*a`、`a*b` 仍是普通合法字段名 |
| 非法 Vary | TC-C2-VARY-18 | 非法非空成员 → 整个响应不存储；空成员按 list rule 忽略 |
| AE 去重 | TC-C2-VARY-19 | 隐式与显式 AE 只计一次 |
| 响应 Vary 空值 | TC-C2-VARY-20 | 缺失与合法空列表 = 无显式维度；非法语法不存储 |
| 编码分离 | TC-C2-VARY-21 | Hash 不复用预算的逗号连接表示 |
| 预算 | TC-C2-BUDGET-01..05 | 8192/8193、presence、逗号、缺失、超限不写索引且转发 |
| 资源 | TC-C2-RES-01..02 | 大值预检先于 join；分配比例与扫描线性度尚未测量 |

### 10.2 第二组：等待 Gate 0 / 设计冻结，不写固定预期

- TC-C2-KEY-01..06：Base Key 最终字段组成、scheme/port、query 编码。
- TC-C2-IDX-01..05：候选上限与替换策略、304 原子更新、重启恢复。
- T3 持久化 schema 迁移与失败路径。

这些只保留设计建议，不先写成带固定预期的实现测试。

### 10.3 实施状态

最小 seam 已由 `cache/vary.go` 的正式实现替换（临时哨兵已移除）；第一组 16 条测试已物化并通过第三轮独立只读复审，T2a 标为 `verified`（范围限定）。T2b/T3 未开始；PD-01 仍 `proposed`；F-103 仍 Open。

## 11. PD-01 Gate 0 未完成事项

PD-01 保持 `proposed`（实际登记：`evidence_status: needed`，`implementation_status: n/a`）。实现前至少需要：

1. 维护者正式记录“完整 Vary（方案 A）”的裁决。
2. E-002（Edge AE 分布）与 E-003（响应 Vary/CE 采样）的结果，或明确记录证据缺口与接受理由。
3. D35 与 architecture baseKey 的差异澄清（scheme/port 是否属于 host 组成）。
4. Gate 0 退出记录。

## 12. 本稿不改变的内容

- 不修改 D35、D42、任何 Accepted ADR。
- 不修改生产代码、测试、Engine、配置、patches。
- 不把 8 KiB 预算、presence 编码或候选上限写成 Accepted。
