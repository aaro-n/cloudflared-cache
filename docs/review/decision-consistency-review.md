# 决策一致性审查（Gate 0 前置）

- 审查日期：2026-12-08
- 基线：`main` / HEAD `4f6a1c996c1e867353a22720604fc56baa918c22`；上游 `2026.3.0` / `d2a87e9b93456ad7f82417400f4209d513668487`
- 输入：`docs/review/pending-decisions.md`、`docs/review/findings.md`、`docs/review/adjudication.md`、`docs/decisions.md`、`docs/requirements.md`、`docs/architecture.md`、`docs/security.md`、`docs/config-reference.md`
- 性质：**只读一致性审查记录，不是 ADR，不批准任何 PD。** 本轮文档整理只修改 `docs/review/decision-consistency-review.md` 与 `docs/review/pending-decisions.md`
- 结论：20 项 PD 不是同一类事项。**当前没有一项被批准**；其中 PD-03、PD-06 的 target URI 部分、PD-16 应转为执行/需求修正；PD-01、PD-09、PD-11、PD-15、PD-16、PD-19 构成 Gate 0 基线问题。
- 后续模型：本文件是历史审查记录，不再单独维护状态。三轴状态与 Gate 以 `decision-register.md` 为准，定义见 `decision-management.md`。

## 1. 审查结论摘要

| 类别 | PD | 处理方式 |
| --- | --- | --- |
| 真正需要维护者选择的决策 | PD-01、PD-02、PD-04、PD-05、PD-06B、PD-07、PD-08、PD-10、PD-11、PD-12、PD-13、PD-14、PD-15、PD-17、PD-18、PD-20 | 逐项批准；不得把 `Recommended` 写成 `Accepted` |
| 执行任务 / 需求修正 | PD-03（D42 符合性）、PD-06A（target URI RFC MUST）、PD-16（按 D17 修正 CONC-001 验收） | 不创建新决策；进入实施/需求任务 |
| 需求基线修订 | PD-09（M0/v1 范围）、PD-19（负缓存承诺）；PD-11（STORE-004 恢复语义） | 先改需求/验收，再批准实现范围 |
| 必须先实验 | PD-15（Edge XFP 信任边界） | 实验完成前不得改 D16 |
| Gate 0 基线问题 | PD-01、PD-09、PD-11、PD-15、PD-16、PD-19 | 通过前不实施依赖项 |

**关键结论：**

1. **PD-01 不直接冲突 D42/D42b**，但 AE-only 会收窄 `CACHE-003` 和 `architecture.md` §5.1 的完整 Vary 设计；若选 B，必须提出新的 Proposed 决策，而不是把“AE-only”当作普通 PD 选项直接生效。
2. **PD-03 不是新决策**：D42 已接受 q 值、wildcard、排序、重复/冲突旁路、解析失败旁路；PD-03 的残余（多行/首空/未知参数）应并入 PD-13，已接受部分转为实现和测试任务。
3. **PD-11 方案 c 不自动覆盖关闭期间的失效**：它依赖“所有恢复对象都强制验证”等条件，并会修改 STORE-004 的恢复语义；需要先修订需求，或选择方案 a。
4. **PD-15 直接冲突 D16**：D16 已 Accepted 为 `X-Forwarded-Proto > URL.Scheme > https`；固定 https 是修改 D16，必须先做 Edge 实验并走新 Proposed 决策。
5. **PD-16 是需求/测试修正**：CONC-001 的“100 并发只回源一次”与 D17 的“leader 失败/不可缓存时等待者各自回源”矛盾；按 D17 修正验收文字，不创建新决策。
6. **PD-06 的 target URI 失效是 RFC MUST**，不是可选项；只有“额外失效同源 Location/Content-Location”是 MAY 待决。
7. **PD-09 与 requirements §2.1/STATIC-003/CONC-002 的 v1 后台刷新目标冲突**；M0 关闭必须与完整 v1 范围区分。
8. **PD-19 与 CACHE-005“显式负缓存”承诺冲突**；当前没有配置字段和实现，必须删除承诺或明确 Deferred，并修订需求。
9. **PD-15 的 D16 是未验证的信任假设**：即使暂不修改 D16，也必须把该风险记录在案，并在生产启用前完成实验。

## 2. 20 项逐项审查

| PD | Accepted 冲突检查 | 证据状态 | 类型/处理方式 | 批准状态 |
| --- | --- | --- | --- | --- |
| PD-01 Vary 范围 | **不直接冲突 D42/D42b**；AE-only 与 `CACHE-003` 验收“不同语言不串缓存”、`architecture.md` §5.1 完整 Vary 冲突；与 D35 Proposed 方向不一致 | D42/D42b、CACHE-003、architecture 已核对；缺 GTS/Edge 数据 | 范围决策；若选 B 需新 Proposed 决策 + 改需求/架构 | 未批准；Gate 0；B 需新 Proposed |
| PD-02 CE 集合 | 无；D42 只定“固定范围”，未列具体集合 | D42 已核对；缺 GTS CE 采样 | 范围决策 | 待批准（附证据） |
| PD-03 AE 语法子集 | 无直接冲突；但不得改变 D42 已接受的 q/wildcard/排序语义 | D42、RFC 9110 已核对；多行 AE 探针未重跑 | **执行任务（D42 符合性）；残余并入 PD-13** | 执行任务（D42 符合性）；残余并入 PD-13；不单独批准 |
| PD-04 304 Set-Cookie | 无；D12 只规定“不持久化”，未规定本次客户端是否转发 | RFC 9111、D12 已核对；缺 GTS 304 采样 | 协议策略 | 待批准（需独立测试） |
| PD-05 请求 no-store | 无；请求指令整体 advisory，D12 不涉及 | RFC 9111 已核对 | 项目策略 | 待批准 |
| PD-06 URI 失效 | 无；但 **target URI 是 MUST，不是选项** | RFC 9111 §4.4 已核对 | **拆分：PD-06A target 执行项 + PD-06B 同源 MAY 决策** | 06A 执行任务，无需批准；06B 待批准 |
| PD-07 未实现功能 | 无 ADR 冲突；会改变 `config-reference.md` 的配置行为 | 代码/文档已核对 | 配置策略 | 待批准（附迁移说明） |
| PD-08 hosts 必填 | 无 ADR 冲突；会改变当前默认 `*` 的兼容性 | 代码/文档已核对；缺使用数据 | 配置兼容性 | 待批准或 Deferred |
| PD-09 background refresh | **与 requirements §2.1、STATIC-003、CONC-002 的 v1 目标冲突** | 文本已核对 | **需求修订/阶段澄清** | 未批准；Gate 0；需求修订/阶段澄清 |
| PD-10 pquerna | 无；E-12 只是建议 | 无覆盖矩阵/依赖评估 | 技术选型 | Deferred/待评估 |
| PD-11 关闭窗口 | **与 STORE-004“仅过期对象恢复为 stale”冲突**；LIFE-001 不直接冲突 | 文本已核对；无实验 | **需求修订 + 方案选择** | 未批准；Gate 0；需求修订 + 方案选择 |
| PD-12 qualified private | 无；与 D12 的保守方向一致 | RFC 已核对 | 协议策略 | 待批准 |
| PD-13 多行 AE | 无直接 D42 冲突；但必须保持 D42 Key 语义 | kimi 探针未重跑 | 协议澄清/项目策略 | 待批准（附真实 Transport 测试） |
| PD-14 客户端条件请求 | 无；D14 只规定 HEAD | RFC 已核对；缺 GTS | 范围决策 | 待批准或 Deferred |
| PD-15 XFP | **直接冲突 D16 Accepted**：D16 是 `XFP > URL.Scheme > https`；固定 https 是改 D16 | D16/security 已核对；缺 Edge 实验 | **安全边界 + ADR 修订/实验** | 未批准；Gate 0；需实验/新 Proposed |
| PD-16 并发验收 | **CONC-001 验收与 D17 冲突** | 文本已核对 | **需求/测试修正，按 D17** | 需求/测试修正（按 D17），不创建新决策；Gate 0 |
| PD-17 非法 Date | 无 | RFC 已核对 | 协议细节 | 待批准（分开 stale 与转发） |
| PD-18 Windows | 无 | 无平台测试 | 平台范围 | 待批准或 Deferred |
| PD-19 负缓存 | **CACHE-005 承诺“显式负缓存”但无配置字段** | 文本/代码已核对 | **需求范围（删除承诺 / Deferred / 增加字段）** | 未批准；Gate 0；需求范围 |
| PD-20 YAML 特性 | 无；D43 未定义 Anchor/Alias/merge key | yaml.v3 行为未重跑 | 解析策略 | 待批准（附测试） |

## 3. 重点问题详述

### 3.1 PD-01：不冲突 D42，但会改 `CACHE-003`

**已核对的文本：**

- D42/D42b（`docs/decisions.md` 273–337）只批准了 AE 变体 Key 和表示契约，没有批准“完整 Vary”。
- D13（`docs/decisions.md` 114–118）只要求隐式 `Accept-Encoding` 参与 variant。
- `CACHE-003`（`docs/requirements.md` 87）要求“支持 Vary”，验收包含“不同语言不串缓存”；这是完整 Vary 语义。
- `architecture.md` §5.1（201–209）按完整 Vary 设计：解析 Vary、逐头规范化、`Vary:*` 不缓存、8 KiB 上限。
- D35（Proposed）写“第一版 key 含 Vary”。

**裁决方向：**

- 选 A（完整 Vary）：与 D42 无冲突；需要候选索引、逐头规范化、304 Vary 重建。
- 选 B（AE-only）：不修改 D42/D42b 的 AE 契约，但必须：
  1. 新增 Proposed 决策，明确收窄 `CACHE-003`；
  2. 修改 `CACHE-003` 验收，不再承诺“不同语言不串缓存”；
  3. 修改 `architecture.md` §5.1 和 D35（Proposed）的方向；
  4. 明确“非 AE Vary 不存不命中”，并隔离旧对象。
- 在批准前，PD-01 的 B 只能标 `Recommended`，不能写成项目已决定 AE-only。

### 3.2 PD-03：D42 符合性，不是新决策

D42 已接受的关键语义（`docs/decisions.md` 309）：

- 编码 token 小写、去无意义空白；
- q 值解析为规范数值（缺省 1）；
- 按 token 排序；
- 保留 `*`、显式 `identity`、`q=0`；
- 同一 token 重复或冲突指令 → 旁路；
- 解析失败 → 旁路；
- 不做可接受编码集合归并。

因此：

- **已由 D42 决定**的部分，转为实现和表驱动测试任务，不再作为 PD 批准项。
- **仍待定义**的部分：多行字段行、首空值、空元素、未知参数、q 精度/范围；这些并入 PD-13。
- 任何“严格子集”都必须通过 D42 的 Key 等价示例，不能改变已接受的等价关系。

### 3.3 PD-06：拆成 RFC MUST 与 RFC MAY

- **PD-06A（执行项，无需维护者批准）**：RFC 9111 §4.4 规定非安全方法收到 2xx/3xx 后 MUST invalidate target URI；必须覆盖该 URI 下所有 Vary 变体，并用 generation bump 防止在途提交复活对象。
- **PD-06B（待决项）**：同源 `Location`/`Content-Location` 失效是 MAY；v1 是否实现需要维护者选择。跨源 MUST NOT 失效，不是选项。
- 文档中不得再把“是否失效 target URI”写成待决问题。

### 3.4 PD-09：M0 关闭 ≠ 完整 v1 取消

- `requirements.md` §2.1（30）把“Grace/Keep 与后台刷新”列为目标。
- `STATIC-003`（217）写“后台更新、use_stale”。
- `CONC-002`（139）写“refresh 为 v1 目标”。

因此 PD-09 的正确表述是：

- **M0/最小垂直闭环**明确不包含后台刷新；
- **完整 v1**是否保留后台刷新，需要维护者决定；
- 若决定完整 v1 也关闭，必须修改 `requirements.md`、`STATIC-003`、`CONC-002` 和发布验收，不是只改实现范围。

### 3.5 PD-11：方案 c 不自动覆盖关闭期间失效

PD-11 的 c（恢复对象一律先验证/视为 stale）只有在以下条件全部成立时才覆盖关闭期间的失效：

1. 所有恢复对象都标 stale，不只是已过期对象；
2. stale 对象在验证成功前不得因 Grace 被直接返回；
3. 无 validator 的对象恢复后必须按 MISS/完整 GET，不得直接回放；
4. `must-revalidate`/`s-maxage` 等规则不被绕过；
5. 重启后没有旧 generation 的在途提交复活对象。

它**不是通过记录失效来覆盖，而是通过强制验证来覆盖**。如果 origin 的 ETag/Last-Modified 正确，POST 改变资源后条件请求会返回 200，不会返回 304；无 validator 对象必须完整回源。

此外，STORE-004 目前只写“过期对象恢复为 stale”，c 把它扩展到“所有恢复对象先验证”，这是**需求修订**，不是纯实现选择。

建议：

- 方案 a（启动清理全部旧对象）：最简单、确定覆盖，但丢失缓存收益；
- 方案 c + 修订 STORE-004 + 明确无 validator 行为 + 测试 POST 关闭窗口场景；
- 方案 b 与 LIFE-001 的“关闭时零读写”冲突，不建议。

### 3.6 PD-15：直接冲突 D16，必须先实验

> 2026-12-11 更新：维护者选择 C1；D50 已 Accepted（固定 scheme token），D16 已 Superseded，PD-15 已 accepted。以下为当时的分析与流程记录。

D16 已 Accepted：

> scheme 解析顺序：`X-Forwarded-Proto` > `URL.Scheme` > `https`

`security.md`（35）和 `architecture.md`（196）也按此实现。PD-15 的“无法证明时固定 https”是**修改 D16**，不是普通待决项。

正确流程：

1. 先做 Edge 实验：客户端伪造 XFP、Edge 覆盖/剥离、多值、大小写、http/https 入口。
2. 若 Edge 可靠覆盖/剥离客户端 XFP：维持 D16，补充测试和文档。
3. 若无法证明：提出新的 Proposed 决策修改 D16，选项至少包括：
   - 固定 `https`（仅适用于全 HTTPS 部署）；
   - 增加可信配置项（如 `trusted_proxy_scheme`）；
   - 使用连接信息，不信任客户端头。
4. 在新决策批准前，实现仍按 D16；同时把“XFP 是未验证信任假设”登记为风险，不得静默改成固定 https。

### 3.7 PD-16：按 D17 修正验收，不是新决策

- `CONC-001`（`requirements.md` 138）写“100 并发同 Key 源站只收到一次”。
- D17 已 Accepted：leader 失败/响应不可缓存时，等待者各自回源。
- `architecture.md` §9 又写等待者上限满“直接回源或返回 503”，与 `CONC-003`“请求仍可回源”不一致。

正确做法：

- 把验收拆成：
  1. 成功且可缓存的 100 并发 → origin 恰好一次；
  2. leader 失败/不可缓存 → 等待者各自回源（有界）；
  3. 队列满 → 直接回源，不默认 503（或明确可选 503 策略）。
- 这是对 requirements/testing 的修正，符合 D17；不创建新的技术决策。除非维护者要改 D17，否则不需要批准 PD-16。

### 3.8 PD-19：负缓存承诺与配置/实现不一致

- `CACHE-005`（`requirements.md` 89）承诺“404/410 仅显式负缓存”。
- `Config`/`Rule` 没有 `negative_ttl`/`negative_cache` 字段；D9 的 404/410 确认属于 PROBE（Deferred）。
- 因此必须明确选择：
  1. 删除“显式负缓存”承诺并标 Deferred；
  2. 增加配置字段并定义确认规则（工作量更大）；
  3. 明确 v1 不缓存 404/410，但保留未来扩展。
- 无论哪种，都需要修订 `requirements.md`/`config-reference.md`，不能只写“建议”。

## 4. Gate 0：开发准入门槛

**Gate 0 未通过前，不实施依赖以下决策的代码：**

| Gate 0 项 | 问题 | 通过条件 |
| --- | --- | --- |
| PD-01 | Vary 范围 | 维持完整 Vary，或新增 Proposed 决策收窄 `CACHE-003`/architecture/D35；明确不存不命中的旧对象隔离 |
| PD-09 | M0 vs v1 后台刷新 | 明确 M0 不含；完整 v1 保留或正式修订 requirements/STATIC/CONC |
| PD-11 | 关闭窗口恢复语义 | 选择 a/b/c；若选 c，修订 STORE-004 并定义“所有恢复对象强制验证、无 validator 按 MISS” |
| PD-15 | XFP 信任边界 | 完成 Edge 实验；维持 D16 或提出 D16 修订；不得静默固定 https |
| PD-16 | 并发验收 | 按 D17 修正 CONC-001 验收文字；不创建新决策 |
| PD-19 | 负缓存承诺 | 删除承诺/Deferred，或增加字段并定义确认规则；同步 requirements/config-reference |

**Gate 0 不意味着整个项目停止：**

- 可以继续、且不依赖上述决策的工作：T-B1 JSON 严格化、T-B5 的纯校验部分、T-C5 再验证请求构造、T-C6 HIT 响应纯函数、T-C3 的 Age/s-maxage/must-revalidate 部分、T-A1 文档真值（除 Gate 0 涉及的段落需等待）。
- 必须等待：Vary 候选索引（PD-01）、缓存恢复（PD-11）、XFP Key（PD-15）、后台刷新（PD-09）、负缓存字段（PD-19）、并发验收断言（PD-16 修正后）。

## 5. 建议的审批批次

| 批次 | 事项 | 目的 |
| --- | --- | --- |
| **Gate 0** | PD-01、PD-09、PD-11、PD-15、PD-16、PD-19 | 先解决 Accepted/需求基线冲突；其中 PD-16 是修正项，不是批准项 |
| 第一批：架构与安全边界 | PD-02、PD-07、PD-08、PD-12、PD-18 | 不触及 Accepted 的配置/安全范围 |
| 第二批：HTTP 协议策略 | PD-04、PD-05、PD-06B、PD-13、PD-14、PD-17 | 对照 RFC 补测试；PD-03 已转执行 |
| 第三批：实现范围与验收 | PD-10、PD-20；PD-03 残余并入 PD-13 后跟踪 | 库选型、YAML 策略、执行项收尾 |

## 6. 本次一致性检查

| 检查 | 结果 |
| --- | --- |
| D42/D42b 是否批准完整 Vary | **否**；只批准 AE 变体 Key/表示契约。完整 Vary 来自 `CACHE-003`/architecture，不是 D42 |
| AE-only 是否与 D42 冲突 | **无直接冲突**；若选 B，需改 `CACHE-003`/architecture/D35，属于需求范围变更 |
| PD-03 是否改变 D42 q/wildcard | **不得改变**；已接受部分转执行，残余并入 PD-13 |
| D16 与 PD-15 | **直接冲突**；固定 https 需新 Proposed 决策 |
| STORE-004 与 PD-11 c | **冲突**；c 扩展恢复语义，需修订需求 |
| CONC-001 与 D17 | **冲突**；按 D17 修正验收 |
| CACHE-005 与负缓存配置 | **不一致**；删除承诺或增加字段 |
| requirements 后台刷新与 PD-09 | **冲突**；M0 关闭需与完整 v1 区分 |
| PD-06 target URI | **RFC MUST**；不是待决项 |
| 审批状态词 | 本审查未把任何 `Recommended` 改为 `Accepted` |
| Accepted ADR | 未修改 D42/D43/D44 或其他 Accepted 决策 |
| 本次修改范围 | 仅 `docs/review/decision-consistency-review.md` 与 `docs/review/pending-decisions.md` |

## 7. 证据与限制

- 本审查以文档/代码静态核对为主；**未重跑** JSON/YAML 探针、多行 AE 探针、Edge AE、XFP、GTS E2E 或性能基准。
- 未声称任何测试通过；代码基线验证见 `docs/review/baseline-verification.md`。
- 本审查不新增 ADR；正式决策仍需维护者批准后写入 `docs/decisions.md`。
- 本审查不修改 `requirements.md`、`architecture.md`、`security.md`、`config-reference.md`、`testing.md` 或代码；这些修改必须在 Gate 0 决策批准后单独进行。

## 8. 下一步

1. 审阅本文件与 `pending-decisions.md` 的新增字段。
2. 单独完成 PD-15 的 Edge 信任边界实验。
3. 单独裁决 PD-01（完整 Vary vs AE-only）与 PD-11（a/b/c）。
4. 修订 PD-09、PD-16、PD-19 对应的需求和验收基线。
5. Gate 0 通过后，再进入正式实施任务拆分。
