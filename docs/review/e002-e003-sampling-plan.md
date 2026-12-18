# E-002 / E-003 采样计划与记录模板（PD-01 路径一）

> **执行状态：不在 0.1.0 工作范围（非产品功能、非交付阻断）。** E-002/E-003 采样不再执行；本文保留为历史计划记录。原下文的 `planned` 与 PD 状态为历史快照（缺失证据未取得，不得声称已取得），当前功能范围见 [`docs/feature-status.md`](../feature-status.md)。

- 日期：2026-12-09
- 目的：为 PD-01（完整 Vary）取得实际证据，按路径一“补采样后批准”执行。
- 性质：采样计划与记录模板，不是证据结论，也不是 PD-01 裁决。
- 当前状态：E-002 `planned`、E-003 `planned`、PD-01 `proposed / needed / n/a`、Gate 0 未关闭。

## 1. 范围

| 证据 | 本轮采样范围 | 明确不包含 |
| --- | --- | --- |
| E-002 | Edge 到 cloudflared 的入站 `Accept-Encoding` 分布 | 不关闭 PD-02，不改变 D42/D42b，不据此调整 CE 支持集合 |
| E-003 | GoToSocial 响应中的非 AE `Vary` 字段及相关取值 | CE 集合归 PD-02；304 与 Set-Cookie 归 PD-04 |

E-003 若顺带采集到 CE 或 304 数据，只作为对应决策的后续输入，不参与 PD-01 的证据判定。

## 2. 共同规则

### 2.1 隐私与日志

禁止记录：Body、Cookie、Authorization、Signature、完整 query、IP、token、租户标识。

允许记录：

- 分类计数与比例；
- 字段名（如 `Vary` 中的 header name）；
- 请求字段存在性、字段行数、长度分桶；
- AE 的语法分类与 q 分桶，不记录原始值。

AE 原始值只允许在本机内存中分类，采样产物不得包含可还原的原始头值。

### 2.2 环境记录

每次采样必须记录：

- cloudflared 版本与 commit；
- 上游 tag（当前 `2026.3.0`）；
- Edge 模式（本地/测试域/生产前置）；
- GoToSocial 版本（E-003）；
- 时间范围与时区；
- 采样工具与命令；
- 样本总量与覆盖率说明。

### 2.3 状态变更边界

采样计划本身不改变任何登记状态。开始采样、完成采样、判定无效或证据不足时，分别通过独立登记回合更新 `evidence.md` 与 `decision-register.md`，不得在本文件内静默改状态。

### 2.4 已确认的采样约束（2026-12-09）

- 采用临时只读观测，不以现有日志作为唯一证据来源。
- 样本门槛是最低门槛，不是统计学充分性保证。
- 采样期间出现流量异常、服务重启或观测缺失时，必须记录，不得把不完整数据当作正常样本。
- E-003 必须按路径记录覆盖率；某个路径未达门槛时，不能用其他路径样本补足。
- 即使达到数量门槛，只要发现与完整 Vary 方案不兼容的反例，仍不得判定证据足够。

## 3. E-002：入站 Accept-Encoding 分布

### 3.1 要回答的问题

1. 入站 AE 的主要形态：缺失、空值、单字段行、多字段行。
2. 合法单行中 token 组合与 q 分布。
3. 非法或超出当前处理条件的比例（重复 token、未知参数、越界 q、非 tchar）。
4. 按当前策略的预估 BYPASS 比例与可能命中比例。
5. 是否存在 Edge 改写/剥离 AE 的证据。

### 3.2 采样方法

- 位置：`ProxyHTTP` 入口的只读分类器，或等价的本地代理采样；不改变请求。
- 方式：流式分类计数，不落地原始头。
- 时间窗：至少连续 24 小时，覆盖峰谷；最低样本 10,000 请求（已确认，2026-12-09）。
- 分桶：
  - 存在性：缺失 / 空 / 非空；
  - 字段行数：1 / 2 / 3+；
  - token 集合：gzip / br / zstd / deflate / identity / 其他 / 混合；
  - q：无 q / q=1 / 0<q<1 / q=0 / 非法；
  - 语法：合法 / 重复 token / 未知参数 / 非法 q / 非 tchar / 其他。

### 3.3 判定为“可用于 PD-01”的条件

- 样本量与时窗达到确认后的最低要求；
- 分类覆盖全部上述分桶，计数总和与入口请求数一致；
- 能给出 BYPASS 比例的区间估计或明确的计数比例；
- 未发现 Edge 将 AE 改写成无法分类的形态，或已记录该形态及比例；
- 记录局限性与未覆盖场景。

E-002 不是完整 Vary 的正确性前提，但必须足以说明运营影响与 BYPASS 规模。

### 3.4 失败与不足

| 情况 | 处理 |
| --- | --- |
| 无法部署采样或环境不可用 | E-002 保持 `planned`；PD-01 保持 `needed`；不得批准 |
| 样本量不足或时间窗不完整 | E-002 可标 `invalid` 或保持 `planned`；PD-01 不得标 `sufficient`；补采样 |
| 分类器错误或计数不一致 | 记录原因，E-002 `invalid`；修复后重采 |
| 结果无法解释（如大量未知形态） | E-002 可标 `completed` 并写明“不确定”；PD-01 继续 `needed`，不得批准 |

## 4. E-003：GoToSocial 非 AE Vary 采样

### 4.1 要回答的问题

1. 目标响应是否存在非 AE 的 `Vary` 字段。
2. 若存在，字段名、字段行结构、取值形态与变化范围。
3. 请求侧对应字段的 presence（缺失/存在）与字段行数。
4. 当前 T2a 契约（presence、字段行边界、排序、预算）是否覆盖这些形态。
5. 是否存在超出 8 KiB 变体预算的真实组合。

### 4.2 采样矩阵

| 维度 | 取值 |
| --- | --- |
| 路径 | `/assets` 下的代表性静态资源；`/fileserver` 下的代表性对象 |
| 方法 | GET（HEAD 可选，仅记录，不用于 PD-01 判定） |
| 请求字段 | 每个被 `Vary` 提名的字段，分别构造缺失、空值、单值、多字段行 |
| 响应 | 仅 200；304 归 PD-04，不参与 PD-01 |
| 重复 | 每个路径与请求组合至少 3 次，确认稳定性 |

建议每个路径至少 50 个不同资源，总计不少于 200 个 200 响应（已确认，2026-12-09）。

### 4.3 记录内容

- 响应 `Vary` 的原始字段行（只含字段名，安全）；
- 每个非 AE 字段的请求侧 presence、字段行数、长度分桶；
- 响应状态、Content-Type、Content-Length 是否存在；
- 变体预算估算（按冻结公式，仅估算，不写缓存）；
- 是否出现非 tchar、空成员、`*`、超大取值。

### 4.4 判定为“可用于 PD-01”的条件

- 覆盖矩阵中的路径与请求形态；
- 明确回答“是否存在非 AE Vary”；
- 若存在，列出全部字段名与取值形态，并逐项说明 T2a 契约是否覆盖；
- 若不存在，记录采样范围与反例边界，避免过度概括；
- 记录局限性与未覆盖资源。

### 4.5 失败与不足

| 情况 | 处理 |
| --- | --- |
| 无法访问 GTS 或测试环境 | E-003 保持 `planned`；PD-01 保持 `needed`；不得批准 |
| 样本不足或路径覆盖不全 | E-003 不得 `completed` 为有效证据；PD-01 不得 `sufficient`；补采样 |
| 出现非 AE Vary 但取值无法归类 | 记录原始字段名与形态；PD-01 证据标“不确定”，不得批准 |
| 出现预算超限的真实组合 | 记录组合与长度；作为 PD-01 的运营影响输入，不自行改预算 |
| 结果与 A-02 假设矛盾 | 记录反例；A-02 更新为 refuted；PD-01 重新评估，不得沿用旧假设 |

## 5. 采样后的状态规则

| 采样结果 | E 状态 | PD-01 `evidence_status` | 下一步 |
| --- | --- | --- | --- |
| 未执行 | `planned` | `needed` | 不批准 |
| 执行中 | `running` | `in-progress` | 等待完成 |
| 执行无效 | `invalid` | `needed` | 修复并重采 |
| 完成但样本不足 | `completed` 且结论写明不足 | `needed` | 补采样或另行裁决 |
| 完成且结果不确定 | `completed` 且结论写明不确定 | `needed` | 补采样；或按管理规范另行处理 |
| 完成且支持完整 Vary | `completed` | `sufficient` | 进入 PD-01 正式裁决 |
| 完成且与假设矛盾 | `completed` | `needed` | 重新评估方案与假设 |

`sufficient` 只能由实际结果支撑，不能因为“采样执行过”而标记。

## 6. 记录模板

### 6.1 E-002

```yaml
id: E-002
title: Edge 到 cloudflared 的入站 Accept-Encoding 分布
status: planned          # planned | running | completed | invalid
method: traffic-sample
environment:
  cloudflared: "2026.3.0"
  commit: "<commit>"
  edge_mode: "<local|test-domain|production-fronted>"
window:
  start: "<ISO-8601>"
  end: "<ISO-8601>"
  timezone: "<tz>"
sample_size: 0
coverage:
  requests: 0
  classification_total: 0
privacy:
  raw_values_recorded: false
  excluded: [body, cookie, authorization, signature, query, ip, token]
results:
  presence: {missing: 0, empty: 0, non_empty: 0}
  field_lines: {"1": 0, "2": 0, "3+": 0}
  tokens: {gzip: 0, br: 0, zstd: 0, deflate: 0, identity: 0, other: 0, mixed: 0}
  q: {none: 0, full: 0, fractional: 0, zero: 0, invalid: 0}
  syntax: {valid: 0, duplicate: 0, unknown_param: 0, invalid_q: 0, non_tchar: 0, other: 0}
  estimated_bypass_ratio: "<value or range>"
limitations:
  - "<未覆盖场景>"
conclusion: "<支持/不支持/不确定；说明理由>"
informs: [PD-01]
relations: {validates: [A-03]}
links: {findings: [F-010, F-012], adr: [D42]}
```

### 6.2 E-003

```yaml
id: E-003
title: GoToSocial /assets、/fileserver 非 AE Vary 采样
status: planned          # planned | running | completed | invalid
method: traffic-sample
environment:
  gotosocial: "<version>"
  cloudflared: "2026.3.0"
  commit: "<commit>"
window:
  start: "<ISO-8601>"
  end: "<ISO-8601>"
  timezone: "<tz>"
sample_size: 0
coverage:
  paths: []
  responses_200: 0
  distinct_resources: 0
privacy:
  raw_request_values_recorded: false
  excluded: [body, cookie, authorization, signature, ip, token]
results:
  non_ae_vary: "<none|present|unknown>"
  vary_fields: []
  field_line_shapes: []
  request_presence: []
  budget_estimate: "<max observed, bytes>"
  t2a_coverage: "<covered|gap|unknown>"
limitations:
  - "<未覆盖资源或请求形态>"
conclusion: "<支持/不支持/不确定；说明理由>"
informs: [PD-01, PD-02, PD-04]
relations: {validates: [A-02]}
links: {findings: [F-010, F-013, F-032]}
```

说明：E-003 模板中 `informs` 保留 PD-02/PD-04 是登记关系；CE 与 304 的裁决仍只由对应决策处理，不进入 PD-01 判定。

## 7. PD-01 批准前检查清单

- [ ] E-002 达到确认后的样本与时窗要求，结论明确。
- [ ] E-003 覆盖矩阵完成，明确非 AE Vary 的有无与形态。
- [ ] E-002/E-003 状态与结论写入 `evidence.md`。
- [ ] PD-01 `evidence_status` 按结果更新；不得未取得证据即标 `sufficient`。
- [ ] PD-01 `decision_status: accepted` 由维护者批准，填写 `approver` 与 `approval_date`。
- [ ] `TC-GATE0-01` 记录证据引用、裁决结果与 Gate 0 退出依据。
- [ ] Base Key 仍为独立决策，不在 PD-01 中顺带冻结。
- [ ] T2b 仍保持 `not-started`，直到 PD-01 与 Base Key 均满足。

## 8. 非目标

- 不修改 D42/D42b、D35、Accepted ADR、requirements、architecture。
- 不修改 PD-01、E-002、E-003、F-101/F-102/F-103/F-104 状态。
- 不关闭 PD-02/PD-04。
- 不实现采样器、缓存代码、Engine 接线或 patches。
- 不启动 T2b。

## 9. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-09 | 初版：PD-01 路径一的 E-002/E-003 采样计划、状态规则与记录模板；限定范围，不含 CE/304 裁决与 Base Key |
| 2026-12-09 | 确认：接受最低样本门槛；采用临时只读观测，不以现有日志作为唯一证据来源；补充异常、路径覆盖率与反例规则 |
