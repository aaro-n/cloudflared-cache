# E-003 采样器候选扩展评审方案（方案 A：扩展采样器，提案，未授权实现）

> **性质：独立评审方案 / 提案。** 本方案**不授权实现**，不修改冻结的采样器设计、隐私数据模型、`architecture.md`、决策登记册或任何状态。落地需单独的实现批准。
> 本轮只形成评审方案，不含代码，不提交、不推送。

## 1. 目的与范围

- E-003 的目标：回答"**符合缓存响应准入条件的源站 200 响应中，非 AE `Vary` 分布是什么**"。
- 方案 A：扩展采样器，**逐响应**判定候选资格，再累计候选统计；拒绝方案 B（用观察总体做上近似）。
- **范围限制（必须写入证据结论）：**
  > 本次 E-003 仅研究源站 200 响应，不代表 `architecture.md` §6.2 所允许的 200/203/204 完整响应候选集合。203/204 不纳入本次观察总体及候选门槛。
- 不替代 T2 候选索引/候选上限；不裁决 D42/D42b、PD-13、PD-02、PD-04、D35/Base Key、F-104。

## 2. 现状与缺口

现有快照（`sample_observe.go`）可判定：状态 200 与其他码（`other_status`）、`Vary: *` 聚合计数、206、GET/HEAD、`body_nil`。

**不可判定（本次要补的 5 项）**：无 Set-Cookie、Cache-Control 是否含 `no-store/private`、ContentLength 是否已知/非负/超限、无 Trailer、Content-Type 是否 `text/event-stream`。

## 3. 新增字段与隐私模型

新增 5 项，只持久化**布尔/类别**，不存原值：

| 项 | 持久化内容 |
| --- | --- |
| Set-Cookie | 有 / 无 |
| Cache-Control | 含 `no-store`、含 `private`、两者都有、两者都无、`undecidable`（解析失败/冲突） |
| ContentLength | 未知（`-1`）/ 非法负值（`< -1`）/ 范围内 / 超限 |
| Trailer | 有 / 无 / `undecidable` |
| Content-Type | SSE / 非 SSE / `undecidable` |

隐私：不存原始头值、Cookie、Body；不存原始 URL/Host/Query；唯一性仍用每进程加盐截断哈希；快照只输出**计数与完整性状态**（如 `salt_ok`、`overflow`），**不输出哈希集合或任何原始标识**。

`undecidable` 与其他原因计数独立记录；仅为布尔/类别持久化，**不新增原始数据采集，不改变隐私原则**。

**日志同样不输出**原始头值、Cookie、Body、URL、Host、Query；错误/告警只输出分类与计数。

## 4. 逐响应候选判定（顺序与三态）

对**每个响应**在观察时按顺序判定，**不得**用独立聚合总数反推候选数量（多个条件可能同时出现在同一响应，独立聚合无法还原交集）。`Vary` 解析也必须**逐响应**完成。

### 4.1 观察总体

GET、源站 200、非 Upgrade。无论是否候选都计入观察总体。

### 4.2 候选条件（逐项叠加）

1. 状态码 200（E-003 范围；203/204 不在本次总体内）；
2. 无 Set-Cookie；
3. Cache-Control 不含 `no-store`/`private`（**复用 `cachecontrol.go` 的指令解析**；不得 `strings.Split(v, ",")`；不得另写仅服务采样器的宽松解析器；解析错误/冲突 → **不可判定**，不得默认"无 `no-store/private`"）；
4. `Vary` 逐响应解析：不含 `*`，且无非法成员（`*`、非法成员各自单独计数，均**非候选**）；
5. ContentLength 分类见 §4.3；
6. 无 Trailer（检测来源与时点见 §4.4）；
7. Content-Type 媒体类型不是 `text/event-stream`（解析见 §4.5）；
8. 非 206、非 HEAD（由 200-only 与 GET-only 已隐含）。

### 4.3 ContentLength 分类

| `ContentLength` | 分类 | 结果 |
| --- | --- | --- |
| `-1` | 未知 | `non-candidate`（已知不满足，**不是**不可判定） |
| `< -1` | 非法负值 | `undecidable`（单独计数） |
| `0 ≤ CL ≤ max_object_size` | 范围内 | 通过 |
| `> max_object_size` | 超限 | `non-candidate` |

`max_object_size` 由 **Engine 传入校验后的实际值**；取不到有效值 → 涉 CL 判定为 `undecidable`（不得默认未超限）。

### 4.4 Trailer 检测边界

分两个阶段，且是**实现批准前的前置验证**：

1. **实现前验证**：使用当前固定 Go 版本的 `net/http.Transport`，通过 `httptest` 检查 HTTP/1.1 与 HTTP/2（若测试环境支持）响应 Trailer 在 `origin.RoundTrip` 返回时的可观察状态。
2. **实现规则**：依据探针结果确定唯一的检测逻辑；若不能可靠判断，标记为 `undecidable`，**不得默认无 Trailer**。

约束：
- 区分"无 Trailer"与"Trailer 信息不可判定"；
- **不得为了得到 Trailer 最终值而读取或消费 Body**，不得改变原始响应转发行为。

### 4.5 Content-Type 媒体类型解析

采用标准媒体类型解析（如 Go `mime.ParseMediaType`），按以下分类：

| Content-Type 情况 | 分类 |
| --- | --- |
| 缺失 | 非 SSE（缺失**不是**解析错误） |
| 合法普通媒体类型 | 非 SSE |
| 合法 `text/event-stream`（含参数，大小写不敏感） | SSE |
| 存在但格式非法 | `undecidable` |
| 多个值导致无法确定有效媒体类型 | `undecidable` |

- 不得用字符串完全相等判断；解析失败 → `undecidable` + 单独计数，不得默认非 SSE；
- 缺失字段按"非 SSE"处理，不归入 `undecidable`。

### 4.6 三态合取与优先级

| 条件结果 | 最终分类 |
| --- | --- |
| 至少一项**确定不满足** | `non-candidate` |
| 无确定不满足，但至少一项不可判定 | `undecidable` |
| 全部满足 | `candidate` |

即：**确定的排除条件优先于不可判定条件**。诊断计数独立记录，允许同一响应贡献多个排除原因计数，但最终只归一个三态类别。

**不得短路诊断**：每个观察总体内的响应均完成所有可执行的独立条件检查；各原因计数独立更新；最终三态分类按上述优先级确定，**不因某一条件已排除而跳过其他诊断**。

### 4.7 8 KiB 预算的层级

- 预算超限**不是** `architecture.md` §6.2 的响应条件，而是 **T2 的 Vary 处理约束**；
- 变体预算 `> 8192` → **非候选**，独立计数，不得与 `Vary: *` 或非法成员合并；
- 不得因其他条件通过而让超限响应进入候选；
- **使用现有 T2 预算计算规则**，不得为采样器另建一套预算计算逻辑。

### 4.8 补充

- **`Body` 非 nil 仅作诊断**（`body_nil`），**不是准入条件**；零长度 200 不排除（与 §6.2 的 `CL ≥ 0` 一致）。
- `Vary: *`、非法 Vary 成员、预算超限：**分别记录**，均为非候选，不合并成一个模糊类别。

## 5. 观察/候选双计数与候选唯一集合

- **观察计数**：观察总体的全部响应（含 non-candidate / undecidable），单独报告，**不用于补足候选门槛**。
- **候选计数**：仅 `candidate` 响应；门槛只看候选计数。
- **候选唯一 host-path 集合**：仅对 `candidate` 响应累积；键为加盐截断哈希的 `host + path`（不含 query），原始值不落盘；快照只输出数量与完整性。
- 报告必须同时给出观察总体数量与候选子集筛选比例，便于判断筛选是否过严或存在偏差。

## 6. 快照 schema 变更与兼容

- 新增显式 `schema_version`，标识**快照结构**版本。
- 另设 `classifier_version`，标识**候选判定语义**版本。
- 快照记录实际生效的 `max_object_size`（非敏感配置值），供复核候选判定依据。
- **不同 `max_object_size` 的快照不得直接合并**候选计数或候选唯一 host-path 数量（同一响应在不同配置下候选资格可能不同，例如 5 MiB 响应在 4 MiB 配置下超限、在 8 MiB 配置下通过）；正式取证窗口内该配置值必须保持一致，若发生变化，应结束当前 run 并以新 `run_id` 开始新的采样窗口。
- 快照保留**构建版本或源码 commit** 标识，供事后追溯（相同版本号不得代表两套实现）。
- 旧快照缺少新字段时，**不得**解释为 `false`/`0`/"无条件限制"。
- **不同 `schema_version` 或不同 `classifier_version` 均不得合并**计算 E-003 门槛/候选统计。
- 新版采样必须使用**新的 `run_id`**，不延续旧版窗口。
- 旧快照可保留为历史观察证据，但**不得**与新版候选统计拼接。
- 唯一集合仍只保留加盐哈希；快照不输出哈希集合或原始标识。

**版本升级规则：**
- 改变字段结构、字段含义或序列化方式 → 升级 `schema_version`。
- 改变候选条件、解析规则、三态分类或预算判定语义 → 升级 `classifier_version`。
- 仅修复不改变外部语义的内部实现缺陷 → 不一定升级判定版本，但**必须记录对应构建版本或源码 commit**。
- 影响候选资格结果的配置语义或解析行为变化，必须通过 `classifier_version` 或其他明确的兼容性边界体现，**不得仅依赖构建版本记录**。

## 7. 测试（实现时）

| 测试 | 覆盖 |
| --- | --- |
| 逐响应合取 | 多项条件同响应的交集正确；独立聚合反推会出错的反例 |
| 三态优先级 | 确定排除优先于不可判定；同一响应最终只归一个三态类别 |
| 多原因同响应 | 多项排除原因同时出现时，最终三态只计一次，各原因计数均正确 |
| 新增字段 | Set-Cookie、Cache-Control、CL、Trailer、Content-Type(SSE) 分类正确 |
| ContentLength 分类 | `-1`→non-candidate、`< -1`→undecidable、范围内→通过、超限→non-candidate |
| Content-Type 分类 | 缺失/普通→非 SSE；合法 `text/event-stream`（含参数）→SSE；非法/多值→undecidable |
| Cache-Control | 复用 `cachecontrol.go`；解析失败→undecidable；不得逗号切分 |
| undecidable 持久化 | Cache-Control、Trailer、Content-Type 的 `undecidable` 正确持久化并单独计数 |
| max_object_size | Engine 传入生效值；无效值→undecidable；快照记录该值 |
| Vary 逐响应 | `*`、非法成员、预算超限分别计数且均为非候选 |
| T2 预算一致 | 使用与 T2 相同的 Vary 预算规则（不另写预算逻辑） |
| Trailer 探针 | `RoundTrip` 返回时 Trailer 可观察性探针（HTTP/1.1、HTTP/2）；不消费 Body |
| 双计数 | 观察/候选分离；观察不进入门槛 |
| 隐私 | 快照与日志无原始头值/Cookie/Body/URL/Host/Query；候选唯一集合不外泄 |
| 快照兼容 | `schema_version` 与 `classifier_version` 隔离；旧快照不误合并 |
| 配置变化隔离 | 同一 `classifier_version` 下改变 `max_object_size`，旧/新快照不得合并候选统计 |
| 构建标识追溯 | 不同构建版本/源码 commit 的快照可追溯、不误合并 |
| 构建语义兼容 | 同一规则版本、不同源码 commit 的快照可追溯；仅在判定语义兼容时才允许合并 |
| 并发/原子 | `-race` 下计数无丢失；临时文件+rename 原子写 |
| 透传不变 | 采样开关前后响应状态/头/Body 不被修改；`Engine.Enabled` 不被修改 |
| 零长度 | 零长度 200 不被排除；`body_nil` 仅诊断 |

## 8. 功能验证重跑与正式取证前置

1. 实现后，先在测试 Tunnel 上重跑**功能验证**（新 schema、新 `classifier_version`、新 `run_id`），确认挂载、逐响应三态、双计数、隐私、快照一致。
2. 功能验证通过后，才以 `5m`、新 `run_id`、按部署**分别**开始正式 E-003 取证。
3. 门槛：候选子集 `≥200` 有效源站 200、`≥50` 不同 host-path；连续 `≥24h`；**不继承 ≥10,000**；按单部署单 `run_id` 独立判定；不合并未达标 run。

**连续性判定依据**（引用既有 §7.4 原则，不修改冻结 runbook）：
- 同一个 `run_id`；
- `started_at` 到最终有效快照至少 24 小时；
- `snapshot_seq` 连续；
- `missing_intervals == 0`；
- `counters_reset == false`；
- `engine_enabled == false`；
- `schema_version` 与 `classifier_version` 在窗口内始终一致；
- `max_object_size` 在整个正式取证窗口内保持一致（若发生变化，即使其余指标连续，窗口也不再视为同一候选判定口径，须结束当前 run 并以新 `run_id` 重开）。

> **连续 24 小时是本次评审新增的 E-003 要求**；旧 runbook §9.2 并未规定 24 小时，不得写成旧规则的延续。

## 9. 与冻结设计/决策的关系

- 本方案改变已冻结的**采样器设计与隐私数据模型**，因此**必须独立评审并单独批准实现**；本评审稿**不是**实现授权。
- 不修改 `architecture.md`、`requirements.md`、`decisions.md`、决策登记册或任何状态。
- 批准 + 实现 + 功能验证后，才更新 `evidence.md`(E-003)、`e002-e003-sampler-design.md`、`e002-e003-runbook.md`，并**保留原冻结方案为修订历史**。

## 10. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-09 | 初版评审方案：方案 A 的 5 项新增观察、逐响应三态候选判定、双计数与候选唯一集合、schema_version 兼容、测试项、功能验证与取证前置、与冻结设计的关系 |
| 2026-12-09 | 评审修订：§4 增三态优先级、ContentLength 分类、Content-Type 媒体类型解析、Trailer 检测边界、8 KiB 层级；§3 增日志隐私约束并统一 CL 分类；§6 增 `classifier_version` 与记录 `max_object_size`；§7 补 CL/SSE/Trailer/三态优先级测试；§8 标注 24h 为本次新增要求 |
| 2026-12-09 | 复审修订：§3 为 Cache-Control / Trailer / Content-Type 增加 `undecidable` 持久化分类；§4.4 Trailer 拆为"实现前验证 + 实现规则"两阶段；§4.5 Content-Type 区分缺失与非法；§4.6 明确不短路诊断；§4.7 复用 T2 预算规则；§6 增版本升级规则与构建/commit 追溯；§7 补多原因/缺失vs非法/undecidable持久化/Trailer探针/T2预算/构建追溯测试；§8 增连续性判定依据 |
| 2026-12-09 | 配置兼容补充：§6 增"不同 `max_object_size` 不得合并候选统计、窗口内需保持一致、变化则结束 run 换新 `run_id`"及"配置/解析语义变化须经 `classifier_version` 或明确兼容边界体现"；§7 增配置变化隔离与构建语义兼容测试；§8 连续性判据增 `max_object_size` 窗口一致性 |
