# PD-01 正式裁决草案（方案 A：完整 Vary）

```yaml
proposal: PD-01-A
target: PD-01
decision_status: proposed
evidence_status: needed
implementation_status: n/a
gate: gate-0
date: 2026-12-09
```

> 本文件是**草案**，不是裁决。它不修改 `decision-register.md`，不关闭 Gate 0，不改变 PD-01、E-002、E-003 的状态，也不启动 T2b。维护者正式批准并更新登记册后，才产生约束力。

## 1. 提案摘要

| 项目 | 提案内容 | 当前状态 |
| --- | --- | --- |
| 方案 | A：完整 Vary | 推荐，未批准 |
| 显式维度 | 所有语法合法的显式 Vary 字段名 | 依据 T2a 已验证契约 |
| 隐式维度 | `Accept-Encoding` 恰好一次 | D42/D42b 已批准；PD-01 不重新裁决 |
| `Vary: *` | 不存储 | 与 CACHE-003 一致 |
| 非法或无法安全处理 | 整个响应 BYPASS，不存储 | 与 gate-0 推荐一致 |
| 预算 | 8 KiB，作用域见 §3 | 已冻结；T2a 已验证 AE 与显式维度预算 |
| 字段语义 | 区分缺失、显式空、单值、多字段行及顺序 | T2a 已验证 |
| 需求 | 保持 CACHE-003，不新增 RCP | 与 gate-0-recommendations 一致 |

## 2. 裁决内容（拟）

### 2.1 变体维度

- 响应 `Vary` 中出现、且语法为合法 HTTP field-name token 的每个字段，都是显式变体维度；能否实际成为维度还取决于取值路径（见下一条）。
- 合法字段名不等于 `http.Header` 一定能提供其请求值。对于不在 `http.Header` 中、且没有经过批准的专门取值路径的字段（至少包括 `Host`：Go `net/http` 在服务端会将其提升到 `Request.Host` 并从 `Request.Header` 移除），必须 BYPASS，直到该字段的取值来源与 Key 归属得到独立裁决。本草案不通过 Base Key 隐含解决 `Host` 维度。
- 说明：T2a 的 `variantKeyFor` 只接收 `http.Header`，当前没有 `Host` 的专门取值路径。上述要求若被批准，需要新增实现与测试；本草案不声称该要求已经实现，也不改变 T2a 现有测试结论。
- 隐式 `Accept-Encoding` 维度始终加入，且与显式 `Vary: Accept-Encoding` 去重，只参与一次。
- 字段名小写后去重、排序；排序只用于维度顺序，不改变请求字段行的顺序语义。
- 响应 `Vary` 可跨多个字段行；成员按 list rule 逐行解析后合并为名称集合，空成员忽略。
- 值的来源是实际参与变体 Key 的表示，不是同一字段所有原始拼接文本。

### 2.2 `Vary: *` 与非法成员

- 仅当某个成员在去除允许的 OWS 后**恰好等于** `*` 时，视为通配符：该响应不存储。
- `a*b`、`x*a` 等含 `*` 的合法 token 是普通字段名，不是通配符。
- 任一非空成员不是合法 token 时，整个响应 BYPASS，不存储；空成员按 HTTP list rule 忽略。
- 非法成员与 `*` 同时存在时，非法成员优先，结果为不可存储。

### 2.3 字段语义

- 请求字段缺失与字段存在但值为空必须区分。
- 多字段行保留原顺序；单行内逗号与多个字段行不得被视为等价。
- 非 AE 字段值按实际参与 Key 的原始字节处理，不折叠大小写、不重排字段行。
- 字段行边界保留是本项目当前阶段的保守 Key 编码策略，不表示 RFC 9111 要求缓存必须将不同字段行布局视为不匹配；该策略可能降低命中率，但不扩大请求匹配范围。
- AE 字段值使用 D42/D42b 已批准的规范化表示；PD-01 不改变其语义。

### 2.4 多字段 `Accept-Encoding`

- 本草案**不裁决** PD-13。
- 当前阶段维持既有策略：请求 `Accept-Encoding` 字段行数不为 1 时 BYPASS；不得把该策略写成 PD-13 的最终合并语义。
- 多字段 AE 的合并、顺序与规范化仍由 PD-13 单独决定。

## 3. 8 KiB 预算（作用域）

采用 `docs/architecture.md` §5.1 已冻结的公式，不新增、不减少计量项：

```text
variant_size = sum(
  len(lowercase_header_name)
  + 1
  + len(normalized_value)
)
```

对于存在多个字段行的维度，`normalized_value` 在预算计算中表示按原字段行顺序连接后的值，字段行之间使用一个逗号作为预算分隔符；该分隔符计入预算。字段行顺序不改变，且单行值内部的逗号属于原字段值，不额外处理。该连接表示仅用于预算长度计算，不用于变体 Hash；Hash 仍按 presence、字段行数量与每行边界编码。

说明：`architecture.md` §5.1 只给出聚合公式与“多值之间的逗号计入”规则，未展开多字段行的实现细节；上述分隔符语义来自 T2a 已冻结并验证的预算契约（`TC-C2-BUDGET-01..05`），本草案按该契约执行，不扩大或缩小它。

单位 UTF-8 字节。作用域与边界：

| 项 | 是否计入 | 说明 |
| --- | --- | --- |
| 显式 Vary 维度 | 计入 | 每个维度计 `name + '=' + value` |
| 隐式 `Accept-Encoding` | 计入 | 恰好一次 |
| header name | 计入 | 小写后的字节数 |
| `=` | 计入 | 每维 1 字节 |
| 多字段行之间的分隔逗号 | 计入 | 按实际参与 Key 的字段行数 |
| 缺失字段 | 计入 `name=` | 与显式空字段预算相同 |
| 重复的 AE 维度 | 只计一次 | 去重后 |
| 单行值内部的逗号 | 计入值长度 | 属于该字段值字节 |
| HTTP framing 字节 | 不计入 | 如 CRLF、字段行前缀 |
| Base Key 的 host/port/scheme/path/query | 不计入 | Base Key 是独立问题，见 §5 |

超限行为：`variant_size > 8192` 时 BYPASS，不创建缓存对象、不写索引，原始请求仍正常转发。8192 本身允许。

已实现且已验证的部分：T2a 的显式维度 + 隐式 AE 预算（`TC-C2-BUDGET-01..05`）与 AE 自身早停（`TC-C1-AE-19/20`）。本草案不扩大这些契约，也不把 T2b 候选索引计入。

## 4. E-002 / E-003 缺口处理（提案）

### 4.1 E-002（Edge 入站 AE 分布）

- 现状：`planned`，未采样。
- 为什么方案 A 不阻塞：方案 A 不依赖 Edge 仅发送 gzip 或其他特定编码的假设。隐式 `Accept-Encoding` 维度沿用 D42/D42b 与 P3 已批准的解析和规范化契约；不满足现行处理条件的请求（包括缺失、空值或多字段 AE）按现行策略 BYPASS。E-002 未采样不影响完整 Vary 方案的变体隔离正确性，但会留下真实流量分布和 BYPASS 比例未知的证据缺口。
- 接受缺口的内容：缺少真实流量分布，可能低估 BYPASS 比例与长尾 AE 形态；测试只覆盖构造用例。
- 残余风险方向：在 D42/D42b 与 P3 的解析、规范化和 BYPASS 契约正确执行的前提下，E-002 未采样主要造成真实流量分布与 BYPASS 比例未知；其直接预期影响是命中率可能下降，而不是不同表示被错误共享。实现契约的正确性仍由相应测试与独立审查负责证明。

### 4.2 E-003（GoToSocial 响应与 304 采样）

| 部分 | 现状 | 与 PD-01 的关系 | 后续 |
| --- | --- | --- | --- |
| 非 AE 的 Vary | `planned` | 方案 A 对任意合法字段名通用处理，正确性不依赖该采样；缺口是缺少真实样例与回归夹具 | 可补采样，或在批准记录中写明接受理由 |
| Content-Encoding 集合 | `planned` | 属于 PD-02，不由 PD-01 关闭 | 保持 PD-02 |
| 304 / Set-Cookie | `planned` | 属于 PD-04，不由 PD-01 关闭 | 保持 PD-04 |

**不得**因本草案把 E-003 整体标为完成，或把 PD-02、PD-04 标记为已裁决。

### 4.3 证据状态与批准路径

- 在维护者接受上述缺口说明之前，`evidence_status` 保持 `needed`。
- 本草案不把 `evidence_status` 改为 `sufficient`。
- 批准路径一（补采样）：完成 E-002，以及 E-003 中与 PD-01 有关的非 AE Vary 采样，记录结果与结论；E-003 的 CE 集合与 304/Set-Cookie 分别由 PD-02、PD-04 处理，不作为 PD-01 的前置条件。按结果将 `evidence_status` 更新为 `sufficient`，再进入裁决。
- 批准路径二（接受已知缺口、不补采样）：按 `decision-management.md` §8.1/§10 的 `evidence_gap_acceptance` 例外，`evidence_status` 保持 `needed`，登记项必须提供完整的 `approver`、`approval_date`、`reason`、`residual_risk`；该记录解除 Gate 0 的 `evidence` reason，但不表示证据已取得。部分填写会被校验器拒绝。
- 两条路径都不改变 PD-02、PD-04 或 E-003 的整体状态。
- `TC-GATE0-01` 的记录必须写明采用哪条路径：路径一引用 E-002 与 E-003 非 AE Vary 的结果；路径二引用 `evidence_gap_acceptance` 记录。

## 5. Base Key 明确排除

本草案**不裁决**以下内容：

- host、port、scheme、path、query 的最终组成与编码。
- `architecture.md` §5 的 Base Key 组成是否代表已批准决策。
- D35 的状态；D35 仍是 `Proposed`，不得写成 Accepted。
- Base Key 是否使用长度前缀、是否包含 scheme/port。

Base Key 由独立决策处理，不作为 PD-01 的隐含结果。PD-01 批准完整 Vary，不代表 Base Key 已冻结。

## 6. 与现有决策的对应关系

| 来源 | 关系 | 本草案如何处理 |
| --- | --- | --- |
| CACHE-003 | 需求基线：支持 Vary、`Vary: *` 不缓存、头名大小写不敏感、缺少必要 Vary 不得错误命中 | 保持不变，不新增 RCP |
| D42 / D42b（Accepted） | AE 变体 Key 与缓存表示契约 | 直接沿用，不重新裁决 |
| D13（Accepted） | 隐式 AE 必须区分编码协商 | 沿用，语义仍由 D42 定义 |
| D35（Proposed） | v1 Key 组成文字；状态为 Proposed | 不视为 Accepted；Base Key 不在本草案范围 |
| architecture §5.1 | 完整 Vary、8 KiB 预算、超限 BYPASS | 采用其预算公式与作用域 |
| gate-0-recommendations §5 | 完整 Vary + 无法安全处理则 BYPASS | 采纳为提案内容，不归因为 architecture 原文 |
| T2a（verified） | 维度解析、Presence、字段行边界、预算、Hash、AE 错误映射 | 作为已实现契约引用，不扩大 |
| PD-13 | 多字段 AE 处理 | 明确排除，不由本草案决定 |
| F-103 | 响应 Vary 资源预算与 QUIC 输入成本 | 保持 Open，不因 PD-01 批准而关闭 |

## 7. 若批准的落地步骤（拟）

1. 维护者签署本裁决，形成可追溯的批准记录，并注明采用 §4.3 的哪条证据路径。
2. 更新 `decision-register.md`：PD-01 `decision_status: accepted`；`evidence_status` 按 §4.3 路径填写（路径一为 `sufficient`；路径二保持 `needed` 并附完整 `evidence_gap_acceptance`）；`implementation_status` 保持未完成或按实际阶段填写。
3. 在 Gate 0 退出检查中记录 `TC-GATE0-01` 的完成证据，并注明所用证据路径（采样结果或缺口接受记录）。
4. Base Key 另行走独立决策；不得由本裁决顺带冻结。
5. T2b 需同时满足 PD-01 与 Base Key 两个条件后才启动。

本文件不执行以上任何一步。

## 8. 本草案明确不做

- 不修改 `decision-register.md`、`pending-decisions.md`、`decisions.md`、`requirements.md`、`architecture.md`。
- 不改变 PD-01、E-002、E-003、F-101、F-102、F-103 状态。
- 不修改 PD-02、PD-04、PD-13 的归属或状态。
- 不修改 `cache/` 生产代码、测试、配置、patches 或 Engine。
- 不关闭 Gate 0，不启动 T2b。

## 9. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-09 | 初版草案：方案 A 的维度、`Vary: *`、非法成员、字段语义、8 KiB 作用域、E-002/E-003 缺口提案、Base Key 排除；保持 `proposed / needed / n/a` |
| 2026-12-09 | 审查修订 R1–R4：对不在 `http.Header` 中且无已批准取值路径的字段（至少 `Host`）要求 BYPASS；明确字段行边界是项目保守 Key 策略而非 RFC 强制规则；限定 E-002 残余风险的前提；定义补采样与接受缺口两条批准路径及 Gate 0 记录要求 |
| 2026-12-09 | R4 修订：路径一收窄为 E-002 与 E-003 非 AE Vary 部分；路径二改用 `decision-management.md` 新增的 `evidence_gap_acceptance` 例外，要求四个字段完整且证据状态保持 `needed` |
