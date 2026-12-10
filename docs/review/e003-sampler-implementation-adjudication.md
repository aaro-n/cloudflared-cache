# E-003 采样器扩展实现批准裁决记录（accepted，已批准）

> **性质：正式裁决记录。** 状态 `accepted`。本记录记录了 2026-12-10 的正式裁决：
> **批准** `docs/review/e003-sampler-implementation-approval.md` §2 所列实现范围进入实现。
> 该批准为有边界、有条件的实现授权，不代表缓存功能整体获批。
> 本记录不修改冻结文件、决策登记或任何既有决策状态。

## 1. 裁决对象与状态

- 裁决对象：是否批准将**采样器候选扩展（方案 A）** 进入实现，以及批准的**范围与条件**。
- 依据文件：`docs/review/e003-sampler-implementation-approval.md`（下称"批准记录"）。
- 前置材料状态：
  - 设计评审稿已通过：`e003-sampler-candidate-extension-review.md`、`e003-general-evidence-plan-review.md`。
  - 批准记录 §4.1 Trailer 探针已回填、针对性复审通过；探针持久化于 `docs/review/probes/trailer-observability/`。
- 当前状态：`accepted`（2026-12-10 正式裁决批准）。批准仅限第 2 节范围，不代表任何既有决策状态改变。

## 2. 批准对象（仅限明确范围）

获批时**仅**授权批准记录 §2 所列内容：

| 范围 | 内容 |
| --- | --- |
| 新增观察字段 | Set-Cookie、Cache-Control、ContentLength、Trailer、Content-Type（均为布尔/类别，不存原值） |
| 逐响应候选判定 | 逐响应合取、三态优先级、不短路诊断 |
| 双计数与候选唯一集合 | 观察总体 / 候选子集分离；候选唯一 host-path 加盐哈希 |
| 快照兼容 | `schema_version`、`classifier_version`、`max_object_size`、构建/commit 记录 |

- 候选判定**仅用于离线分析投影，不是运行时门控**。
- **不在批准范围**：T3 响应准入、`other` 桶改类、冻结 runbook 改写、缓存功能整体上线。

## 3. 绑定条件（完整引用，不弱化、不扩大）

批准必须完整绑定批准记录的以下章节；本节仅为摘要，**如与原文冲突，以批准记录原文为准**。

- **§3 硬约束**：Body 非 nil 仅诊断；复用 `cachecontrol.go`；复用 T2 预算并独立计数；`Vary: *`/非法成员/超限分别计数；三态优先级且不短路；ContentLength 四分类；Content-Type 媒体类型解析；`max_object_size` 由 Engine 传入校验后实际值；隐私不存原始 URL/Host/Query/Cookie/Body。
- **§4 候选判定条件（含 §4.1）**（细节、三态优先级与异常处理以批准记录 §3/§4 原文为准，本节不另创规则）：
  - 请求方法为 GET（HEAD 不计入），且非 WebSocket/Upgrade。
  - 响应状态属于批准记录规定的候选状态范围；E-003 当前只观察源站 200。
  - 不存在 `Set-Cookie`。
  - `Cache-Control` 不含 `no-store`/`private`；解析异常按批准记录规则处理（归 `undecidable`）。
  - `Vary` 不含 `*`、无非法成员；8 KiB 预算超限按规定处理（非候选、独立计数）。
  - `ContentLength`（E-003 仅观察源站 200）：`-1` → 非候选；`< -1` → 不可判定；`0 ≤ CL ≤ max_object_size` → 通过；`> max_object_size` → 非候选。
  - 203/204 不纳入本次 E-003 观察总体与候选门槛。`architecture.md` §6.2 的 204 ContentLength 例外属通用响应准入规则，**不在本次实现批准范围**；仲裁摘要不据此新增实现规则，具体以架构与批准记录原文为准。
  - `Content-Type` 媒体类型不是 `text/event-stream`；缺失/普通 → 非 SSE；非法/多值 → 不可判定。
  - Trailer 按以下保守分支：
    - `resp.Trailer != nil` → 存在可观察声明/元数据 → 非候选。
    - HTTP/1.1 非 chunked + `Header` 存在 `Trailer` 键 → `undecidable`。
    - HTTP/1.1 非 chunked + `Header` 不存在 `Trailer` 键 → 无 Trailer（可判定）。
    - HTTP/1.1 chunked + `resp.Trailer == nil` → `undecidable`。
    - HTTP/2 + `resp.Trailer == nil` → `undecidable`。
  - 不消费 Body；`Header` 的 `Trailer` 用键存在性检测。
  - 三态优先级：确定排除 > 不可判定 > 候选；不得短路诊断。
- **§5 快照兼容边界**：
  - `schema_version` 或 `classifier_version` 不兼容时，不得合并候选统计。
  - 不同 `max_object_size` 的快照不得合并。
  - 不同构建或源码 commit 的快照，只有在存在明确判定语义兼容依据时才允许合并。
  - 不同 `run_id` 必须独立评估，不得合并或拼接其统计数据以满足候选数量、不同 host-path 数量或连续 24 小时门槛；不同运行结果可作为独立样本报告，但不能共同构成一次满足门槛的正式取证。
- **§6 验证门槛**：本地定向测试 + `./scripts/verify.sh <tag>` → 测试 Tunnel 功能验证 → 正式取证；门槛 `≥200` 个候选源站 200 响应、`≥50` 个不同 host-path、连续 `≥24h`，不继承 `≥10,000`。
- **§7 回滚**：关闭 `TUNNEL_CACHE_SAMPLE`、保持 `TUNNEL_CACHE_ENABLED=false`、只重启 Tunnel 不连带重建 GoToSocial、镜像用 digest/image ID、记录回滚前后状态。
- **§8 不批准事项**：见第 5 节。
- **§11 冻结文件边界**：获批只授权 §2 实现，不自动授权修改冻结文件。

## 4. 实施期要求（不得默默遗漏）

获批进入实现后，必须保留以下要求；它们不阻塞本次裁决，但不得遗漏：

| ID | 内容 |
| --- | --- |
| IA-01 | 候选筛选比例分母定义为 `candidate / 观察总体有效源站 200`，并单独报告 `undecidable` 数 |
| IA-02 | 8 KiB 预算保留独立诊断计数（不只输出最终三态） |
| TR-01 | 补充运行时测试：chunked 且未声明 Trailer |
| TR-02 | 补充运行时测试：非 chunked 但携带 `Trailer` 头 |

TR-01、TR-02 当前仅有协议与 Go 实现依据，探针未覆盖，须在实现阶段补齐。

## 5. 明确不自动批准

本裁决即使批准实现，**也不**代表以下任何一项被批准或改变：

- PD-01 的状态或裁决结论；
- E-002 / E-003 的证据充分性（`sufficient`）；
- Gate 0 关闭；
- T2b 或 T3–T7 的完成；
- 缓存功能整体上线；
- `architecture.md`、`requirements.md`、`decisions.md`、`decision-register.md`、`evidence.md` 或冻结 runbook 的任何修改；
- E-002/E-003/PD-01/Gate 0/T2b/F-101–F-104 的状态变更。

## 6. 裁决选项与状态转换

| 选项 | 记录内容 | 状态 |
| --- | --- | --- |
| **批准** | 记录批准范围（第 2 节）、绑定条件（第 3 节）、实施期要求（第 4 节） | 本记录与批准记录均 `proposed → accepted`，方可开始实现 |
| **暂缓** | 记录暂缓原因与待补条件 | 保持 `proposed`，不得开始实现 |

规则：

- 只有本节明确记录"批准"后，本记录与批准记录才可改为 `accepted`。
- 批准仅授权第 2 节实现范围，不触发第 5 节任何事项。
- 任何状态修改须可追溯，不得覆盖原 `proposed` 记录。

### 6.1 裁决结论（2026-12-10）

**结论：批准。** 批准 `e003-sampler-implementation-approval.md` §2 所列实现范围进入实现，并绑定第 3 节条件与第 4 节实施期要求（IA-01、IA-02、TR-01、TR-02）。

- 本记录状态：`accepted`。
- 批准记录状态：`accepted`（同步更新）。
- 不授权第 5 节任何事项；不改变 PD-01、E-002/E-003、Gate 0、T2b、缓存整体上线状态。
- 开始实现前不改变冻结文件；实现与功能验证后如需更新冻结文件，须另行受控修订。

## 7. 与冻结设计/决策的关系

- 本记录及其裁决**不修改**任何冻结文件或决策登记状态。
- 本记录获批后，只授权第 2 节所列实现；实现与功能验证完成后，如需更新
  `evidence.md`、`e002-e003-sampler-design.md` 或 `e002-e003-runbook.md`，
  **必须另行提出受控修订方案**并取得独立批准，不得覆盖原冻结基线。
- 本记录本身不构成任何冻结文件或决策状态的变更。

## 8. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-10 | 初稿（`proposed`）：裁决对象与状态、批准范围（仅 approval §2）、绑定条件（§3/§4/§5/§6/§7/§8/§11）、实施期要求（IA-01、IA-02、TR-01、TR-02）、不自动批准事项、裁决选项与状态转换、冻结设计关系 |
| 2026-12-10 | 复审修订：§3 补全 §4 非 Trailer 候选条件（方法、状态、Set-Cookie、Cache-Control、Vary、ContentLength、Content-Type、三态优先级）及 §5 快照兼容边界（版本、`max_object_size`、构建/commit、`run_id`） |
| 2026-12-10 | 最终复审修订：§3 明确 E-003 仅观察源站 200、203/204 不在本次范围（`architecture.md` §6.2 的 204 例外属通用规则，不在本次批准范围）；`run_id` 改为必须独立评估、不得合并/拼接统计以满足门槛 |
| 2026-12-10 | 文字润色：§3 门槛表述改为"`≥200` 个候选源站 200 响应、`≥50` 个不同 host-path"，不改语义 |
| 2026-12-10 | 正式裁决：**批准**（有边界、有条件的实现授权）；本记录 `proposed → accepted`，批准记录同步 `proposed → accepted`；批准范围仅限 approval §2，绑定 §3–§8、§11 与 IA-01/IA-02/TR-01/TR-02 |
