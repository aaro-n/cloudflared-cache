# 决策登记册（PD 唯一事实来源）

- 建立日期：2026-12-08
- 规范：`docs/review/decision-management.md`
- 说明：本文件是 PD 状态的**唯一事实来源**。`pending-decisions.md` 是派生视图；不要在两处分别维护状态。
- 约束：本文件只登记，不批准任何事项。`recommendation` 不等于 `Accepted`。
- 基线：`main` / HEAD `cf55a72`；上游 `2026.12.0` / `735442ba3f83806cb7e9c350d94b1b3904de1638`（D51）

> **范围收敛（2026-12-17）：** 本登记册的 `decision_status`/`evidence_status`/`implementation_status` 字段保留历史机器状态与校验一致性，不因功能放弃而重写 Accepted 决策。未实现且不纳入 0.1.0 的产品功能（含 PD-06B/08/09/10/11/13/20 对应功能、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）已在 [`docs/feature-status.md`](../feature-status.md) 标记 `Abandoned`，不再计划实施。PD-02/PD-04 决策仍 `Accepted`，保守行为不变，`evidence_status=needed` 保留为历史事实（缺失证据未取得，不得声称已取得）；E-002/E-003 外部采样执行已不在 0.1.0 范围且不作为 0.1.0 交付阻断，不修改本登记册 Accepted 决策正文或机器状态。

## 1. 使用规则

1. 修改状态只改本文件，再同步派生视图。
2. 三个状态轴正交：`decision_status`、`evidence_status`、`implementation_status`；RCP 另有 `rcp_status`。
3. Gate 是准入条件，不是状态；`reasons` 是数组。
4. Accepted 决策在 `docs/decisions.md`，本文件只引用；不得就地改写 Accepted。
5. 所有 `ids` 必须可被 `docs/review/` 其他文件解析。
6. 逐项推荐与依据见 `gate-0-recommendations.md`；推荐不等于 Accepted。
7. 维护者已选定推荐方案；`decision_status` 仍为 `proposed`，正式批准前不得标 `accepted`。

## 2. 总表

| ID | 主题 | types | decision_status | evidence_status | impl_status | gate | accepted_conflict |
| --- | --- | --- | --- | --- | --- | --- | --- |
| PD-01 | v1 Vary 范围 | decision | accepted | not-required | implemented | none | none |
| PD-02 | CE 固定支持集合 | decision | accepted | needed | n/a | gate-0（evidence） | none |
| PD-03 | AE 语法子集/q 规范 | work-item | n/a | sufficient | verified | none | none |
| PD-04 | 304 Set-Cookie 客户端策略 | decision | accepted | needed | n/a | gate-0（evidence） | none |
| PD-05 | 请求 no-store v1 范围 | decision | accepted | sufficient | n/a | none | none |
| PD-06A | target URI 失效 | work-item | n/a | sufficient | verified | none | none |
| PD-06B | 同源 Location 失效 | decision | proposed | sufficient | n/a | none | none |
| PD-07 | 未实现功能配置策略 | decision | accepted | sufficient | n/a | none | none |
| PD-08 | 是否要求显式 hosts | decision | proposed | needed | n/a | none | none |
| PD-09 | background refresh 范围 | decision, requirement-change | proposed | sufficient | n/a | gate-0（decision, requirement-change） | requirement-change |
| PD-10 | 引入 pquerna/cachecontrol | decision | deferred | needed | n/a | none | none |
| PD-11 | 缓存关闭窗口 | decision, requirement-change | proposed | needed | n/a | gate-0（decision, requirement-change, evidence） | requirement-change |
| PD-12 | qualified private 路径 | decision | accepted | sufficient | n/a | none | none |
| PD-13 | 多行 AE | decision | proposed | needed | n/a | none | none |
| PD-14 | 客户端条件请求 | decision | accepted | sufficient | n/a | none | none |
| PD-15 | X-Forwarded-Proto 信任 | decision, assumption | accepted | not-required | n/a | gate-0（potential-supersede） | potential-supersede |
| PD-16 | CONC-001 验收 | requirement-change, test-change | n/a | sufficient | n/a | gate-0（correction） | none |
| PD-17 | 非法 Date | decision | accepted | sufficient | n/a | none | none |
| PD-18 | Windows/平台范围 | decision | accepted | not-required | not-started | none | none |
| PD-19 | 404/410 负缓存承诺 | decision, requirement-change | accepted | sufficient | n/a | gate-0（decision, requirement-change） | requirement-change |
| PD-20 | YAML Anchor/Alias/merge key | decision | proposed | needed | n/a | none | none |

> 统计：decision 类型 18（6 开放 + 11 accepted + 1 deferred）；work-item 2；需求/测试修正 1。详见 `decision-management.md` §11。

## 3. 逐项登记

### PD-01 v1 的 Vary 范围

```yaml
id: PD-01
title: v1 的 Vary 范围
types: [decision]
decision_status: accepted
evidence_status: not-required
implementation_status: implemented
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: B  # AE-only + 非 AE Vary 旁路；RCP-01 已批准
options:
  - A 完整 Vary（baseKey 到候选索引、逐头规范化、304 重建、候选上限）
  - B AE-only + 非 AE Vary 整体旁路
relations: { changes: [RCP-01] }
approver: maintainer
approval_date: 2026-12-11
links:
  findings: [F-010, F-011, F-014]
  requirements: [CACHE-003]
  architecture: ["§5.1"]
  adr: [D42, D42b]
  evidence: [E-003]
  assumptions: [A-02]
  source: [MD-01]
next: 已 Accepted（B：AE-only）且已按 B 实现：cache/vary.go 的 parseVaryNamesAEOnly 与 cache/response_admission.go L135-141 对非 AE Vary 一律拒绝（responseReasonVaryInvalid）；HIT 已开放（cache/hit.go）。旧条目的“当前代码仍为完整 Vary、HIT 保持关闭”已过时，勿再引用。D35 不变（仍为 Proposed/v2），不属于本决策范围。
```

**事实**：D42/D42b 没有批准完整 Vary，只批准 AE 变体 Key 与表示契约。选 B 是需求范围收窄，不是 D42 修订。RCP-01 已批准；CACHE-003 与 `architecture.md` §5.1 已按 B 更新；当前代码已按 B 实现（AE-only，非 AE Vary 拒绝存储，见 cache/vary.go、cache/response_admission.go、cache/pd01_variant_test.go、cache/vary_aeonly_test.go）。D35 保持不变。

### PD-02 CE 固定支持集合

```yaml
id: PD-02
title: CE 固定支持集合
types: [decision]
decision_status: accepted
evidence_status: needed
implementation_status: n/a
gate: { level: gate-0, reasons: [evidence] }
accepted_conflict: none
recommendation: M0 方案 A：仅存储无 Content-Encoding 的响应；任何 CE 继续 undecidable/旁路；gzip 延后
approver: maintainer
approval_date: 2026-12-15
evidence_gap_acceptance:
  approver: maintainer
  approval_date: 2026-12-15
  reason: 维护者基于保守策略接受 M0 仅无 CE 可存储；外部 GTS CE 采样（E-003）尚未完成，但不会改变 M0 保守适用范围
  residual_risk: E-003 仍为 planned；M0 仅验证无 CE 路径，gzip/其它 CE 继续旁路；D42b representation/schema 缺口未解决前不扩大支持范围
relations: { depends_on: [E-003] }
links:
  findings: [F-013]
  adr: [D42, D57]
  evidence: [E-003]
  assumptions: [A-03]
  source: [MD-02]
next: M0-DEC-1（2026-12-15）接受方案 A：仅无 CE 可存储；evidence_status 保持 needed（E-003 未完成，不宣称证据充分）；gzip 支持延后至 D42b representation/schema 缺口解决
```

**边界**：不新增用户可配置 allowlist；不把“未知编码”表述为“客户端不接受”。

### PD-03 AE 语法子集/q 规范（work-item）

```yaml
id: PD-03
title: AE 语法子集与 q 规范化
types: [work-item]
decision_status: n/a
evidence_status: sufficient
implementation_status: verified
gate: { level: none, reasons: [] }
implements: [F-013]
links:
  adr: [D42]
  tasks: [T-C1]
  source: [MD-03]
next: P3 已实现 AE parser/canonical/AE 维度预算早停并通过 P6 复审（2026-12-08，范围限定）；**不含 PD-13 多字段合并，也不代表 T2/CE 完成**；T-C1 完整验收仍待 CE、多字段与 T2。
```

**已由 D42 决定**：token 小写、去无意义空白、q 规范化、按 token 排序、保留 `*`/identity/q=0、重复或冲突旁路、解析失败旁路。**不是待批准决策。**

### PD-04 304 Set-Cookie 的客户端策略

```yaml
id: PD-04
title: 304 Set-Cookie 客户端策略
types: [decision]
decision_status: accepted
evidence_status: needed
implementation_status: n/a
gate: { level: gate-0, reasons: [evidence] }
accepted_conflict: none
recommendation: 不持久化 + 本次客户端按 origin 304 头处理
approver: maintainer
approval_date: 2026-12-15
evidence_gap_acceptance:
  approver: maintainer
  approval_date: 2026-12-15
  reason: 维护者以项目安全契约先冻结 Set-Cookie 不持久化与客户端响应边界；GTS 304 采样（E-003）尚未完成
  residual_risk: E-003 仍为 planned；未采集 GTS 304 实测；T7 实现与测试需覆盖 TC-C4-304-06/TC-D4-REVAL-05，不得将项目契约表述为 RFC 9111 强制要求
options:
  - 不持久化，客户端按 origin 304 头处理
  - 不持久化且丢弃（须文档化并测试）
  - 304 带 Set-Cookie 时整体不缓存
relations: { depends_on: [E-003] }
links:
  findings: [F-032]
  adr: [D12, D57]
  evidence: [E-003]
  source: [MD-19]
next: M0-DEC-1（2026-12-15）冻结：Set-Cookie 永不写入共享元数据；内部源站 304 不直接返回客户端，客户端最终收到缓存对象对应的正常响应；源站 304 的 Set-Cookie 仅允许附加到本次触发验证客户端的最终响应（经 hop-by-hop 过滤），后续 HIT 不得重现；evidence_status 保持 needed（未完成 GTS 304 采样）；T7 实现与测试待授权
```

**事实**：`Set-Cookie` 不在 RFC 9111 §3.2 通用例外；D12“不持久化”是项目策略。

### PD-05 请求 no-store 的 v1 范围

```yaml
id: PD-05
title: 请求 no-store 的 v1 范围
types: [decision]
decision_status: accepted
evidence_status: sufficient
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 写侧不存储 + 读全旁路（读旁路是项目策略）
approver: maintainer
approval_date: 2026-12-15
links:
  findings: [F-021]
  adr: [D57]
  source: [MD-05]
next: M0-DEC-1（2026-12-15）接受现有请求 no-store 读写旁路与非法请求 Cache-Control 保守旁路；cache/policy.go 已实现，无需修改；读旁路不表述为 RFC MUST
```

**事实**：RFC 9111 §5.2.1 请求指令整体 advisory；§5.2.1.5 只强制“不存储”，并允许已存响应满足当前请求。

### PD-06A target URI 失效（work-item）

```yaml
id: PD-06A
title: 非安全方法 target URI 失效
types: [work-item]
decision_status: n/a
evidence_status: sufficient
implementation_status: verified
gate: { level: none, reasons: [] }
implements: [F-020]
links:
  requirements: [RFC 9111 §4.4]
  evidence: [E-007]
  source: [MD-06]
next: 2026-12-25 已验证 PD-06A（cache/engine_invalidate.go、cache/store_invalidate.go、cache/store_invalidate_mark.go、cache/store_invalidation_journal.go、cache/engine.go、cache/store_stream.go、cache/store_capacity.go、cache/store_lease.go、cache/store_recover.go；cache/pd06a_*_test.go 含 pd06a_fault_test.go、pd06a_journal_test.go）：非安全方法 2xx/3xx 失效 target URI 全部 AE 变体并推进 generation/按 base-key 失效 fence（含在途 MISS/304 刷新/200 替换/retirement 竞态）；失效在同一临界区内完成 reader 屏障（全部 indexed 变体 index 标记与 fence 同步生效，多 variant 失效进行中并发 GET 不得命中未处理变体，见 Barrier 测试）后，先以原子整体交换（temp+fsync+rename+dirsync，不可能是撕裂记录）持久化失效意图到单一 journal 文件（<root>/v1/invalidations.json，严格校验、损坏即恢复 fail-closed），再逐变体以互斥原子 metadata 重写持久化 must-revalidate 标记（沿用既有 storedFreshness.Revalidate 位，无 schema 变更）后物理删除；标记+删除双 I/O 失败时营救删除 body（重启复活对象首次使用即失效，body 删除失败进既有重试队列，metadata 残留由后续流量自愈）；三重 I/O 失败+崩溃于重试前时，恢复读取 journal 强制匹配 entry 再验证并持久化标记、清除可满足记录（并发发布的新 generation 至多多付一次条件请求，fail-closed 不误内容）；journal 写失败时不退回非持久化行为，store 降级 fail-closed 旁路（D55，Tunnel 继续）；残余窗口仅剩磁盘同时拒绝 journal/标记/删除/body 四类操作（实质为整体磁盘故障，且此时 store 已降级）；4xx/5xx/网络错误不失效；不扩展 Location/Content-Location（PD-06B 仍不实现）；本地 verify/race/vet 通过，独立只读复审发现的 H1/M2 已修复；详见 docs/verification.md
```

### PD-06B 同源 Location/Content-Location 失效

```yaml
id: PD-06B
title: 同源 Location/Content-Location 失效
types: [decision]
decision_status: proposed
evidence_status: sufficient
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: v1 仅做 target URI；同源 MAY 文档化不实现
links:
  findings: [F-020]
  source: [MD-06]
next: 批准后写入需求；实现成本低时可追加，仍不得跨源
```

### PD-07 未实现功能的配置策略

```yaml
id: PD-07
title: 未实现功能的配置策略
types: [decision]
decision_status: accepted
evidence_status: sufficient
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: D55 Best-Effort；所有 Cache 专属配置错误禁用 Cache + Warn，Tunnel 继续；不保留 fail-fast 例外
approver: maintainer
approval_date: 2026-12-13
links:
  findings: [F-053, F-054]
  requirements: [CFG-003, CFG-004, CFG-005, CFG-008, LIFE-005]
  adr: [D55]
  source: [MD-07]
next: D55 Accepted；同步 requirements/config-reference/implementation-plan；Metrics 采用显式设置标记，不改默认值；生产代码实现待授权
```

### PD-08 是否要求显式 hosts

```yaml
id: PD-08
title: JSON/YAML 是否要求显式 hosts
types: [decision]
decision_status: proposed
evidence_status: needed
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 缓存启用时必填 hosts；缓存关闭时允许省略
links:
  findings: [F-057]
  source: [MD-09]
next: 需要实际使用数据再批准；改默认值是配置兼容性变更
```

### PD-09 background refresh / use_stale 范围

```yaml
id: PD-09
title: background refresh / use_stale 范围
types: [decision, requirement-change]
decision_status: proposed
evidence_status: sufficient
implementation_status: n/a
gate: { level: gate-0, reasons: [decision, requirement-change] }
accepted_conflict: requirement-change
recommendation: M0 关闭；完整 v1 保留需先定义触发/并发/Context/超时/失败/指标
relations: { changes: [RCP-02] }
links:
  findings: [F-048]
  requirements: ["§2.1", STATIC-003, CONC-002]
  rcp: [RCP-02]
  source: [MD-10]
next: 区分 M0 关闭与完整 v1；若完整 v1 取消，先由 RCP-02 修订需求
```

**事实**：requirements §2.1、STATIC-003、CONC-002 都把后台刷新列为 v1 目标；M0 关闭不等于 v1 取消。

### PD-10 是否引入 pquerna/cachecontrol（deferred）

```yaml
id: PD-10
title: 是否引入 pquerna/cachecontrol
types: [decision]
decision_status: deferred
evidence_status: needed
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 先不引入；先写 20–30 个 RFC 覆盖用例
links:
  findings: [F-013, F-042]
  source: [MD-11]
next: Deferred；重新评估时改回 proposed，并补覆盖矩阵与依赖评估
```

### PD-11 缓存关闭窗口

```yaml
id: PD-11
title: 缓存关闭窗口的恢复语义
types: [decision, requirement-change]
decision_status: proposed
evidence_status: needed
implementation_status: n/a
gate: { level: gate-0, reasons: [decision, requirement-change, evidence] }
accepted_conflict: requirement-change
recommendation: a  # 关闭窗口后清理恢复对象，不复用关闭前对象
options:
  - a 启动清理全部旧对象
  - b 关闭期最小失效追踪
  - c 恢复对象一律强制验证/视为 stale
relations: { changes: [RCP-03] }
links:
  findings: [F-023]
  requirements: [STORE-004, LIFE-001]
  rcp: [RCP-03]
  source: [dp A6]
next: D52 已冻结 T4 最小恢复规则（Recover 完成前不 Ready；不注册半成品；失败禁用缓存并 passthrough）。RCP-03 的“关闭窗口后清理恢复对象”完整策略仍待生命周期阶段，不阻断 T4a–T4e。
```

**方案 a 语义**：关闭期间不读写缓存；再次启用时不复用关闭前对象；清理完成后正常 MISS 回源；清理状态不确定时 BYPASS。

### PD-12 qualified private 路径

```yaml
id: PD-12
title: qualified private 的合规路径
types: [decision]
decision_status: accepted
evidence_status: sufficient
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 任何 private（含 private="f"）整条不存
approver: maintainer
approval_date: 2026-12-15
links:
  findings: [F-041]
  adr: [D57]
  source: [dp A2]
next: M0-DEC-1（2026-12-15）确认现有保守行为：任何 private（含 qualified）整条不存；不做字段级剥离；无需修改代码
```

### PD-13 多行 AE

```yaml
id: PD-13
title: 多行 Accept-Encoding
types: [decision]
decision_status: proposed
evidence_status: needed
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 按 RFC 9110 §5.3 顺序合并后严格解析；不能安全解析则 BYPASS；先用固定 Go 版本实测
relations: { depends_on: [E-004] }
links:
  findings: [F-012]
  adr: [D42]
  evidence: [E-004]
  source: [AUD-H02]
next: 用项目固定 Go 版本实测 Transport 多行行为（E-004）；必须保持 D42 的 Key 语义
```

**事实**：`["", "identity"]` 会被 Transport 追加 gzip 并透明解压，按后续 identity 建 Key 会错误归属。

### PD-14 客户端条件请求

```yaml
id: PD-14
title: 客户端条件请求
types: [decision]
decision_status: accepted
evidence_status: sufficient
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: v1 客户端条件请求整体 BYPASS，只实现缓存自发验证
approver: maintainer
approval_date: 2026-12-15
links:
  findings: [F-027]
  adr: [D14, D57]
  source: [MD-04]
next: M0-DEC-1（2026-12-15）确认客户端条件请求全旁路；缓存自发验证独立处理；cache/hit.go 已实现，无需修改
```

### PD-15 X-Forwarded-Proto 信任

```yaml
id: PD-15
title: X-Forwarded-Proto 信任边界
types: [decision, assumption]
decision_status: accepted
evidence_status: not-required
implementation_status: n/a
gate: { level: gate-0, reasons: [potential-supersede] }
accepted_conflict: potential-supersede
recommendation: fixed-scheme-token-C1
relations: { depends_on: [], supersedes: [D16], superseded_by: [] }
approver: maintainer
approval_date: 2026-12-11
links:
  findings: [F-046]
  requirements: [CACHE-002]
  adr: [D50]
  evidence: [E-001]
  assumptions: [A-01]
  source: [MD-06, AUD-M06]
next: D50 accepted；实现为独立里程碑；HIT 保持关闭
```

**说明**：D50 取代 D16；固定 scheme token 是缓存身份规范化，不证明 HTTP/HTTPS 响应普遍等价。E-001 保留为信息性证据；A-01 retired。实现规格见 `docs/review/pd15-adr-proposal.md`。

### PD-16 CONC-001 验收（requirement-change）

```yaml
id: PD-16
title: 按 D17 修正 CONC-001 验收
types: [requirement-change, test-change]
decision_status: n/a
evidence_status: sufficient
implementation_status: n/a
gate: { level: gate-0, reasons: [correction] }
accepted_conflict: none
rcp_status: proposed
kind: substantive
recommendation: 拆分三条验收，不创建新 ADR
links:
  findings: [F-070]
  requirements: [CONC-001]
  adr: [D17]
  rcp: [RCP-04]
  source: [MD-16]
next: 由 RCP-04 修改 CONC-001 与 testing；不进入普通开发任务队列
```

**拆分**：成功且可缓存时 origin 恰好一次；leader 失败/不可缓存时等待者各自回源；队列满时直接回源（或明确可选 503）。

### PD-17 非法 Date

```yaml
id: PD-17
title: 非法 Date
types: [decision]
decision_status: accepted
evidence_status: sufficient
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 保留现有 fail-closed：缺失 Date 用接收时间参与 freshness/Age 计算；空、非法、多个 Date 旁路；不自动补 Date 响应头
approver: maintainer
approval_date: 2026-12-15
links:
  findings: [F-037]
  adr: [D57]
  source: [MD-18]
next: M0-DEC-1（2026-12-15）保留 fail-closed；暂不自动生成 Date 响应头；项目保守选择，不宣称符合 RFC 9111，对外声称 RFC 合规前需核对 RFC 9111 文本；T7 分别测试缺失/空/非法/多个 Date
```

### PD-18 Windows/平台范围

```yaml
id: PD-18
title: Windows/平台支持范围
types: [decision]
decision_status: accepted
evidence_status: not-required
implementation_status: not-started
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: v1 只承诺 Linux（含 WSL2 ext4）；Windows 禁用缓存
approver: maintainer
approval_date: 2026-12-12
relations: { changes: [] }
links:
  findings: [F-075, F-082]
  adr: [D52]
  source: [kimi 未决]
next: D52 已冻结 Linux-only 平台范围；Windows 上禁用缓存并 passthrough。macOS/BSD/Windows 需各自验收后才可扩大承诺。
```

### PD-19 404/410 负缓存承诺

```yaml
id: PD-19
title: 404/410 负缓存承诺
types: [decision, requirement-change]
decision_status: accepted
evidence_status: sufficient
implementation_status: n/a
gate: { level: gate-0, reasons: [decision, requirement-change] }
accepted_conflict: requirement-change
recommendation: M0 方案 A：404/410 立即逻辑注销旧对象，不做负缓存；不采用 D9 两次确认
approver: maintainer
approval_date: 2026-12-15
relations: { changes: [RCP-05] }
links:
  findings: [F-047]
  requirements: [CACHE-005]
  adr: [D57]
  rcp: [RCP-05]
  source: [dsf M-09]
next: M0-DEC-1（2026-12-15）接受方案 A：重新验证 404/410 立即逻辑注销旧对象，不做负缓存，不采用 D9 两次确认；RCP-05 保持 draft，requirements.md 本轮未修改，需求文字修订留待独立 RCP 审查
```

**事实**：CACHE-005 承诺“404/410 仅显式负缓存”，但 Config/Rule 无对应字段。

### PD-20 YAML Anchor/Alias/merge key

```yaml
id: PD-20
title: YAML Anchor/Alias/merge key
types: [decision]
decision_status: proposed
evidence_status: needed
implementation_status: n/a
gate: { level: none, reasons: [] }
accepted_conflict: none
recommendation: 用 yaml.v3 语义支持 Anchor/Alias/merge；merge key 属 YAML 1.1 扩展；未定义 Alias 报错；重复键严格拒绝
links:
  findings: [F-051]
  source: [MD-12]
next: 以项目固定 yaml.v3 版本实测；明确 merge key 为 YAML 1.1 扩展
```

## 4. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：迁移 PD-01～PD-20，PD-06 拆为 06A/06B，PD-16 转 RCP-04 |
| 2026-12-11 | PD-01 正式接受 B（AE-only + 非 AE Vary 旁路）；RCP-01 批准；CACHE-003 与 architecture.md §5.1 更新；D35 不变 |
| 2026-12-15 | M0-DEC-1 冻结（D57）：PD-02/04/05/12/14/17/19 转 accepted；PD-02 方案 A（仅无 CE）；PD-17 保留 fail-closed；PD-19 方案 A（404/410 逻辑注销、无负缓存，RCP-05 仍 draft） |
