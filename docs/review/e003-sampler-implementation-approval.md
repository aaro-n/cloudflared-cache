# E-003 采样器扩展实现批准记录（proposed，未授权实现）

> **性质：实现批准记录 / 提案。** 状态 `proposed`。本文**不授权实现**，
> 不修改冻结文件、决策登记或任何状态，不提前实现 T3 响应准入。
> 只有在"正式裁决"一节记录明确的批准结论后，本记录才转为 `accepted`。

## 1. 裁决对象

本记录裁决**是否批准**将采样器候选扩展（方案 A）进入实现，以及批准的**范围与边界**。
它不是对 PD-01 的裁决，不是对 E-003 取证有效性的认定，也不代表任何决策状态改变。

- 实现依据：`docs/review/e003-sampler-candidate-extension-review.md`（已通过设计文本审查）。
- 证据口径依据：`docs/review/e003-general-evidence-plan-review.md`（已通过设计文本审查）。
- 两者共同构成实现与取证的文本基线。

## 2. 批准的工件与实现范围

获批时**仅**允许实现以下内容：

| 范围 | 对应章节 | 内容 |
| --- | --- | --- |
| 新增观察字段 | 扩展方案 §3 | Set-Cookie（有/无）、Cache-Control（4 类 + undecidable）、ContentLength（4 类）、Trailer（有/无/undecidable）、Content-Type（SSE/非 SSE/undecidable） |
| 逐响应候选判定 | §4.1–§4.8 | 逐响应合取、三态优先级、不短路诊断 |
| 双计数与候选唯一集合 | §5 | 观察总体 / 候选子集分离；候选唯一 host-path 加盐哈希 |
| 快照兼容 | §6 | `schema_version`、`classifier_version`、`max_object_size`、构建/commit 记录 |

候选判定**仅用于离线分析投影，不是运行时门控**。

**不在批准范围**（见 §8）：T3 响应准入、`other` 桶改类、冻结 runbook 改写。

## 3. 必须遵守的硬约束（实现不得偏离）

1. `Body` 是否为 nil **仅作诊断**，不是准入条件；零长度 200 不排除。
2. `Cache-Control` **复用 `cachecontrol.go`** 指令解析；不得 `strings.Split`；解析失败 → `undecidable`。
3. 8 KiB 预算**复用现有 T2 预算规则**；超限 → 非候选、独立计数，不另写预算逻辑。
4. `Vary: *`、非法 Vary 成员、预算超限**分别计数**，不合并。
5. 三态优先级：确定排除 > 不可判定；**不得短路诊断**（逐响应完成所有可执行检查，各原因独立计数，最终只归一个三态）。
6. `ContentLength`：`-1` → 非候选；`< -1` → 不可判定；`0 ≤ CL ≤ max_object_size` → 通过；`> max_object_size` → 非候选。
7. `Content-Type` 用标准媒体类型解析；缺失/普通 → 非 SSE；合法 `text/event-stream`（含参数）→ SSE；非法/多值 → 不可判定。
8. `max_object_size` **必须来自 Engine 传入的、已校验的实际配置值**；取不到有效值 → 涉 CL 判定为 `undecidable`，不得默认未超限。
9. 隐私：不存原始 URL/Host/Query、Cookie、Body；唯一性用每进程加盐截断哈希；快照不输出哈希集合或原始标识。

## 4. 前置探针（实现批准前必须完成）

- 用当前固定 Go 版本的 `net/http.Transport`，通过 `httptest` 检查**响应 Trailer 在 `origin.RoundTrip` 返回时的可观察状态**。
- **HTTP/1.1 与 HTTP/2 分别记录**，不得因 HTTP/1.1 成功推断 HTTP/2。
- 不得为取得 Trailer 最终值而读取/消费 Body，不得改变响应转发行为。
- 探针结果用于确认 §4.4 检测逻辑；不能可靠判断时判为 `undecidable`，不得默认无 Trailer。
- 探针是**实现前置**，不是普通单元测试的替代；结果须回写本记录（§4.1）并经复审。

### 4.1 探针结果记录（待填）

| 项目 | HTTP/1.1 | HTTP/2 |
| --- | --- | --- |
| 测试环境与 Go 版本 | 待填 | 待填 |
| Trailer 声明方式 | 待填 | 待填 |
| RoundTrip 返回时 Trailer 状态 | 待填 | 待填 |
| 是否需要读取 Body | 待填 | 待填 |
| 是否能够可靠判定 | 待填 | 待填 |
| 对应测试与证据位置 | 待填 | 待填 |

**结论：** 待探针完成后填写。

**复审状态：** pending。

> 若 HTTP/2 不受支持或测试环境无法建立，应记录实际限制，**不得**将其写成 HTTP/2 探针通过。

## 5. 兼容边界

- 新快照使用**新的 `schema_version` 与 `classifier_version`**，并使用**新 `run_id`**，不延续旧窗口。
- 旧快照缺失字段不得解释为 `false`/`0`/"无条件限制"。
- 不同 `schema_version`、`classifier_version` 或 `max_object_size` 的快照**不得合并**候选统计。
- 不同源码 commit 的快照，即使两版本号相同，也须有明确判定语义兼容依据才允许合并。

## 6. 验证门槛（进入正式取证前）

**阶段一：本地定向测试与项目级门禁**

1. `go build ./...`、`go test ./cache/...`、`go test -race ./cache/...`、`go vet ./cache/...` 通过。
2. `filesize` 与 `check-patch-boundary.sh` 通过。
3. 必须执行当前上游基线对应的项目验证门禁 `./scripts/verify.sh <tag>`（`tag` 省略时默认取 `upstream.lock` 的 `upstream_tag`）。该门禁涵盖：文件大小、组装上游、补丁边界、`go build ./...`、跨包测试（按脚本排除 `TestConcurrentRequestsToSameDst`）、`cache` race、`cache` vet、二进制构建与版本输出。
4. 记录实际使用的 `tag`、上游 commit、项目源码 commit。
5. 项目门禁失败**不得**以局部测试通过替代；**不得**将尚未通过本地门禁的构建部署到测试 Tunnel。

**阶段二：测试 Tunnel 功能验证**

6. 在**测试 Tunnel** 上完成功能验证：挂载、逐响应三态、双计数、隐私、快照一致、新 schema/version/run_id。

**阶段三：正式取证**

7. 上述全部通过后，才按部署分别以 `5m`、新 `run_id` 启动正式 E-003 取证。
8. 门槛：候选子集 `≥200` 有效源站 200、`≥50` 不同 host-path、连续 `≥24h`；不继承 E-002 的 `≥10,000`。

## 7. 回滚方案

**关闭采样（不改变 Engine 创建路径、不改变生产缓存行为）：**

1. 首先关闭 `TUNNEL_CACHE_SAMPLE`，重启容器。
2. 保持 `TUNNEL_CACHE_ENABLED=false`。
3. 只替换或重启 **Tunnel 服务**，**不执行**可能连带重建 GoToSocial 的整个 Compose 项目操作；操作前确认目标服务与依赖行为，操作后确认 GoToSocial 容器未被意外重建。
4. 确认不再生成新快照，且请求恢复原始透传。
5. 是否移除规则文件挂载与快照目录挂载**单独判断**，不作为关闭采样的必要步骤。注意：规则文件挂载同时承担创建 Engine 的作用，**不得**与采样开关一并移除，以免改变 Engine 的创建路径与生产缓存行为。

**镜像回退：**

6. 必须使用预先记录的**完整镜像 digest 或 image ID**，不得依赖可变的 `:test` 标签。
7. 回滚后验证单 connector 恢复正常。

**拓扑回退：**

8. 如替换了单 connector，按预置步骤恢复原 connector。
9. 采样与 `TUNNEL_CACHE_ENABLED` 不得同时开启；任何回滚动作不得改动生产缓存路径行为。

**回滚前后须记录（用于确认未引入部署副作用）：**

10. 回滚前：镜像 digest / image ID、当前 Compose 配置、Tunnel connector 状态。
11. 回滚后：Tunnel connector 状态、GoToSocial 服务状态（确认未被意外重建）。

## 8. 明确不批准的

- **不**实现 T3 响应准入（候选判据仅用于离线分析投影，不是运行时门控）。
- **不**把 `other` 桶改造成合格候选类别。
- **不**修改 `architecture.md`、`requirements.md`、`decisions.md`、`decision-register.md`、`evidence.md` 或冻结 runbook。
- **不**改变 E-002/E-003/PD-01/Gate 0/T2b/F-101–F-104 状态。
- **不**声称 E-003 已取得充分证据。

## 9. 遗留跟踪项（实现期要求，不得默默遗漏）

| ID | 内容 | 来源 |
| --- | --- | --- |
| IA-01 | 候选筛选比例分母定义为 `candidate / 观察总体有效源站 200`，并单独报告 `undecidable` 数 | 通用证据计划复审建议 1 |
| IA-02 | 8 KiB 预算保留独立诊断计数（不只输出最终三态） | 通用证据计划复审建议 2 |

## 10. 执行顺序

1. 起草本记录（`proposed`）。
2. 执行 Trailer 前置探针（HTTP/1.1、HTTP/2 分别记录），结果回填 §4.1。
3. 依据探针结果修订/确认实现规格。
4. **正式裁决**：记录批准范围与未批准事项，状态转 `accepted`。
5. 获批后才开始实现 → 测试 Tunnel 功能验证 → 正式 E-003 取证。

## 11. 与冻结设计/决策的关系

- 本记录获批后，**只授权本记录 §2 所列范围的实现**，**不自动授权修改冻结文件**。
- 实现与功能验证完成后，如确有必要更新 `evidence.md`、`e002-e003-sampler-design.md` 或
  `e002-e003-runbook.md`，**必须另行提出受控修订方案**，明确：原冻结版本、变更原因、
  影响范围及新版本的冻结方式，并取得独立批准。
- 不得覆盖原冻结基线，不得改变既有决策状态。
- 本记录本身不构成任何冻结文件或决策状态的变更。

## 12. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-10 | 初稿（`proposed`）：裁决对象、实现范围、硬约束、前置探针、兼容边界、验证门槛、回滚、未批准事项、遗留跟踪、执行顺序、与冻结设计关系 |
| 2026-12-10 | 复审修订：§6 验证顺序调整为"本地门禁 → 测试 Tunnel → 正式取证"，纳入 `./scripts/verify.sh <tag>` 并禁止未过门禁的构建上测试 Tunnel；§7 增加"只重启 Tunnel、不连带重建 GoToSocial"及回滚前后记录；§4 增 §4.1 探针结果回填位；§2 明确候选判定仅离线分析 |
