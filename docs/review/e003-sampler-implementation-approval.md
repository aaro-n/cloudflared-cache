# E-003 采样器扩展实现批准记录（accepted，已授权实现）

> **性质：实现批准记录。** 状态 `accepted`。本文记录 2026-12-10 正式裁决批准的实现范围与条件。
> 获批范围**仅限 §2**，不代表缓存功能整体上线，也不修改冻结文件、决策登记或任何既有决策状态。
> 裁决记录见 `docs/review/e003-sampler-implementation-adjudication.md`。

## 1. 裁决对象

本记录裁决**是否批准**将采样器候选扩展（方案 A）进入实现，以及批准的**范围与边界**。
它不是对 PD-01 的裁决，不是对 E-003 取证有效性的认定，也不代表任何决策状态改变。

- 实现依据：`docs/review/e003-sampler-candidate-extension-review.md`（已通过设计文本审查）。
- 证据口径依据：`docs/review/e003-general-evidence-plan-review.md`（已通过设计文本审查）。
- 两者共同构成实现与取证的文本基线。

**正式裁决（2026-12-10）：批准 §2 所列范围进入实现**，绑定 §3–§8、§11 条件；IA-01、IA-02、TR-01、TR-02 为实施期要求。批准不代表 PD-01、E-002/E-003 证据充分性、Gate 0、T2b 或缓存整体上线获批。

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

### 4.1 探针结果记录

| 项目 | HTTP/1.1 | HTTP/2 |
| --- | --- | --- |
| 测试环境与 Go 版本 | go1.27.4 linux/amd64, WSL2 | 同左（TLS；h2c 未测） |
| Trailer 声明方式 | `Trailer` 头声明；未声明时：非 chunked（Content-Length）不产生 Trailer Section；chunked 未声明可在 EOF 后出现 Trailer（返回时不可见） | 依赖源站发送 `trailer` 头；真实源站不保证 |
| RoundTrip 返回时 Trailer 状态 | 已声明：非 nil 带键；未声明/无声明：nil | 已宣告：非 nil 带键；未宣告：nil（读完 Body 才可能填充） |
| 是否需要读取 Body | 否（用 `TransferEncoding` 与 `Header`/`Trailer` 判定，不消费 Body） | 否（判定不消费 Body；`nil` 未宣告时不可判定） |
| 是否能够可靠判定 | 分情况（见判定规则）：非 nil → 存在可观察 Trailer 声明/元数据（非候选）；`nil` 时依 `TransferEncoding` 与 `Trailer` 键区分 | 部分：非 nil → 存在可观察 Trailer 声明/元数据（非候选）；`nil` → **不可判定** |
| 对应测试与证据位置 | `docs/review/probes/trailer-observability/`（`main.go` sha256 `6d2a29d5f0f2fc9b16b28ff14d7de49991cb175d466b7f1abb247c1c64b010b0`） | 同左 |

**判定规则（分协议，已修订）：**
- 通用：`resp.Trailer != nil` → Go 已识别 Trailer 声明并建立 Trailer 元数据映射；不消费 Body 无法确认最终是否实际发送 Trailer 字段，按保守策略归为**非候选**（BYPASS）。
- HTTP/1.1：`resp.Trailer == nil` 时：
  - `resp.TransferEncoding` 含 `chunked` → 不能证明 Trailer Section 不存在 → `undecidable`。
  - `resp.TransferEncoding` 不含 `chunked`，且 `resp.Header` **不存在** `Trailer` 键 → 按消息格式无 Trailer（可判定）。
  - `resp.TransferEncoding` 不含 `chunked`，但 `resp.Header` **存在** `Trailer` 键 → 协议格式异常，不能认定为正常无 Trailer → `undecidable`。
- HTTP/2：`resp.Trailer == nil` → `undecidable`（`TransferEncoding` 区分不适用）。
- 不得为判定 Trailer 消费 Body。
- 检查 `resp.Header` 中的 `Trailer` 必须用**键存在性**（如 `_, ok := resp.Header["Trailer"]` 或 `len(resp.Header.Values("Trailer")) > 0`），不能只判断 `Header.Get("Trailer") != ""`（空值字段也可能存在）。

**依据：**
- HTTP/1.1 的 Trailer Section 是 chunked 消息的一部分（RFC 9112 §7.1）。使用 chunked 时，即使未声明 Trailer 字段，`resp.Trailer == nil` 也不能证明 Trailer Section 不存在；不使用 chunked 时，按消息格式不存在 Trailer Section。
- `resp.TransferEncoding` 可观察是否使用 chunked；Go 在 chunked 响应上将其设为 `[]string{"chunked"}`。
- `resp.Trailer != nil` 在 Body 读完前通常只包含已声明的 Trailer 名（值为 nil），不消费 Body 无法确认最终值是否实际发送；因此它是"可观察声明/元数据"，按保守策略排除，而非"已确认实际 Trailer"。
- Go `net/http` 在非 chunked 响应中遇到 `Trailer` 头字段时，会保留该字段于 `Response.Header`，但不填充 `Response.Trailer`（`transfer.go` `fixTrailer`）。该情况属于协议格式异常，不能仅凭非 chunked 判定为正常无 Trailer；应归 `undecidable`。本探针未单独覆盖此场景。
- HTTP/2 的 trailer 是数据后的 HEADERS 帧，`RoundTrip` 返回时不可见；不消费 Body 无法判断。

**当前取证部署判定（仅限当前证据范围）：**
- 根据当前运行容器启动参数、生产 Compose 配置及上游 `newHTTPTransport` 实现，未启用 `http2Origin`，因此 `ForceAttemptHTTP2=false`；在当前锁定的 Go Transport 配置下，源站连接不启用 HTTP/2，使用 HTTP/1.1。该判断不扩展到未来配置变化或其它部署。
- 当前源站为 HTTP/1.1 时：`resp.Trailer != nil`（可观察 Trailer 声明/元数据）按保守策略排除；`resp.Trailer == nil` 且非 chunked 且 `Header` 不存在 `Trailer` 键 → 按消息格式无 Trailer；`resp.Trailer == nil` 且 chunked，或非 chunked 但 `Header` 存在 `Trailer` 键 → `undecidable`。
- 因此，当前部署**不能**把 HTTP/1.1 的 `nil` 一律认定为"无 Trailer"，但**可以**依据 `TransferEncoding` 与 `Trailer` 头，对"非 chunked 且无 `Trailer` 头"的响应作出可判定结论。
- chunked 且 `nil`、以及非 chunked 但异常带 `Trailer` 头的响应仍归 `undecidable`，**候选数量可能下降**；现阶段不估算下降幅度。

**限制与未核实项：**
- h2c（明文 HTTP/2）未单独测试；结论基于 HTTP/2 over TLS。
- 探针的 HTTP/1.1 "未声明" 场景实际以 `Content-Length` 发送（非 chunked，且无 `Trailer` 头），仅覆盖"非 chunked 且无 `Trailer` 头 → 无 Trailer"路径。后续运行时测试（`cache/candidate_test.go` 的 TR-01/TR-02）补充：HTTP/1.1 **chunked 未声明** Trailer 在返回时 `nil`、读 Body 到 EOF 后可见；**非 chunked 但携带 `Trailer` 头**归 `undecidable`。本项目不消费 Body，故 chunked 未声明仍判 `undecidable`。
- 历史记录中的 ingress URL 为 `http://gotosocial:8080`；本次**未直接取得当前生效 ingress URL**。这不影响基于 `http2Origin=false` 得出的协议判断。
- 当前生产容器运行 `ghcr.io/aaro-n/cloudflared-cache:test`；本次**未能判断**这是有意保留的采样部署还是待恢复的临时状态。该事实与 Trailer 探针结论分开处理，本记录不据此宣称任何镜像恢复或生产变更。

**复审状态：** 已针对性复审通过；本记录已 `accepted`（2026-12-10）。2026-12-10 受控事实更正：HTTP/1.1 chunked 未声明 Trailer 在返回时可能为 `nil`、读 Body 到 EOF 后可见；该情形仍判 `undecidable`（不消费 Body）。判定规则未变。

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
4. **正式裁决**：记录批准范围与未批准事项，状态转 `accepted`。（已完成，2026-12-10）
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
| 2026-12-10 | 探针回填：§4.1 记录 Go 1.27.4 探针结果（HTTP/1.1 可靠判定；HTTP/2 `nil → undecidable`）、当前部署基于 `http2Origin=false` 的 HTTP/1.1 判定（限定证据范围）、ingress URL 未直接取证、生产 `:test` 镜像待确认、h2c 未测；探针持久化至 `docs/review/probes/trailer-observability/` |
| 2026-12-10 | 复审修订（判定规则）：因 `nil` 不能证明无 Trailer，HTTP/1.1 与 HTTP/2 统一为 `nil → undecidable`；撤回"HTTP/1.1 可可靠判定所有 Trailer"；当前部署仅确认源站 HTTP/1.1，不将 `nil` 认作无 Trailer；候选量可能下降、不估算；标注探针 HTTP/1.1 未声明场景以 `Content-Length` 发送、未触发 chunked 未声明 trailer 路径 |
| 2026-12-10 | 定向修订：HTTP/1.1 依据 `TransferEncoding` 区分——`nil` + 非 chunked → 无 Trailer；`nil` + chunked → `undecidable`；HTTP/2 维持 `nil → undecidable`；README 同步说明 chunked 未声明场景尚未运行时覆盖 |
| 2026-12-10 | 边界补充：非 chunked 但 `resp.Header` 仍有 `Trailer` 字段 → `undecidable`（Go `fixTrailer` 保留该头部不填充 `resp.Trailer`，属协议格式异常）；探针未覆盖该场景 |
| 2026-12-10 | 术语修正：`resp.Trailer != nil` 改述为"Go 已识别 Trailer 声明/元数据，按保守策略非候选"，不再声称"已确认实际 Trailer"；`Header` 的 `Trailer` 检测改为键存在性（非 `Get != ""`） |
| 2026-12-10 | 正式裁决：**批准**（有边界、有条件的实现授权）；本记录 `proposed → accepted`；批准范围仅限 §2，绑定 §3–§8、§11 与 IA-01/IA-02/TR-01/TR-02 |
