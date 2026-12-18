# T6 HIT + MISS singleflight 实施计划（待冻结）

- 状态：**已实现（2026-12-12）并验收（`Accepted`，独立复审 2026-12-17；P3 留档）。** 依据 D54 冻结实现；T4/T5 未改动。
- 设计基线：`cf55a72` + D50/D51/D52/D53/D54；构建基线 D51：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。
- 关联：`docs/implementation-plan.md` §13 T6、§23.4 第 7 项；`docs/requirements.md` CACHE-001、CONC-001、OBS-001、STATIC-002/003；`docs/architecture.md` §3、§5、§7、§10；`docs/review/implementation-order.md` T-D3；测试矩阵 `docs/review/t6-test-matrix.md`。
- 前置：T4（存储层）、T5（单请求 MISS 写入）、T5b（生产 Store 生命周期）均已关闭并验收。

## 0. 冻结结论与边界

### 0.1 本阶段做什么

1. 对已通过 T2 请求准入的 **GET** 请求，按 `objectIdentity`（BaseKey + AE-only Variant）在 Store 中查找已存对象。
2. 仅对**新鲜可服务对象**（`serviceable(now)`）合成 HIT 响应：回放允许列表内的端到端响应头，设置 `Content-Length`、按架构 §7 **重算 `Age`**，Body 用 T4 的 `openObject` 读引用（读到 EOF/Close 释放）。
3. 对 MISS 用 **singleflight** 合并同 `objectIdentity` 的并发回源：同一对象同一时间只允许一个 leader 回源；等待者在 leader 提交后直接 HIT，否则各自回源。
4. HIT/MISS/singleflight 的所有失败都 **降级为 passthrough**（回源），不得改变客户端可得到的 origin 响应语义；不得返回 503。

### 0.2 本阶段不做什么（非目标）

| 项 | 归属 |
| --- | --- |
| 条件再验证（If-None-Match/If-Modified-Since 对源站）、304 合并、200 替换 | T7 |
| stale / grace / stale-while-refresh / `use_stale` | T8 |
| 非安全方法失效、unsafe invalidation、PURGE/refresh | T9 |
| 主动探测、后台刷新调度 | T9（Deferred） |
| 客户端条件请求返回 304（§10 三份输出） | T7 |
| Range/206、HEAD 由缓存提供 | 后续 / 见 F2 |
| `X-Cache` 头、Prometheus 指标、Admin、结构化 HIT 指标 | T10 |
| 新增配置字段（等待者上限用内部常量） | 不在 T6 |

### 0.3 已确认的决策（D54 冻结）

| 编号 | 决策 | 冻结结论 |
| --- | --- | --- |
| F1 | HIT 服务范围 | **只服务新鲜对象**（`serviceable(now)`）；过期、`no-cache`/revalidate、stale+grace 均视为 MISS 回源 |
| F2 | HEAD 是否命中 | **T6 不读缓存**：HEAD 直接回源，不 lookup 也不写 |
| F3 | singleflight 分组键 | **完整 `objectIdentity`（BaseKey + Variant）** |
| F4 | HIT 的 `Age`/`X-Cache` | **HIT 重算 `Age`**（架构 §7）；`X-Cache` 保持默认关闭，T6 不新增 |
| F5 | 等待者上限 | **内部常量**（`maxFlightWaiters`）；超上限直接回源，不返回 503 |

### 0.4 三个实现边界（D54 冻结）

1. **HIT 必须再次检查请求准入**：仅凭 BaseKey+Variant 匹配不得返回缓存对象；必须复用现有请求准入结果，Authorization、Cookie、方法及其他既有 bypass 条件仍然有效。
2. **读取必须正确释放 T4 读引用**：正常读完、提前 Close、读取出错都必须释放；不得因 HIT 被客户端中断而阻塞后续 Evict/Invalidate。
3. **singleflight 不承担缓存正确性**：仅减少同 Variant 重复回源；leader 提交后等待者重新 lookup，leader 失败/未提交时等待者自行回源，等待者取消不影响 leader，超上限 bypass 不返回 503，**不允许等待者直接复用 leader 的响应 Body**。

> 以上三点为验收说明，不扩大功能范围。

## 1. 输入与复用

- **T2 请求决策**：`Engine.evaluateRequest` 已产出 `decision.eligible`、`decision.cacheKey()`（BaseKey hash）、`decision.aeCanonical`；已旁路 Cookie/Authorization/Signature/no-store/Range/If-Range/请求体/非 GET-HEAD。
- **T2b/T4a 变体身份**：AE-only 下 `variantKeyForCanonicalAE(h, explicitNames, aeCanonical)` 且 `explicitNames` 恒为空，故 Variant hash 仅取决于规范化的请求 `Accept-Encoding`；`newObjectIdentity(base.hash, variant.hash)` 生成存储身份。
- **T4 Store**：`openObject`（读引用 + fd，`objectReader` 幂等 Close 释放）、`storeIndex.lookup`、`indexEntry.serviceable(now)`、`errObjectNotFound`、`errStoreNotReady`、`errStoreClosed`。
- **T3 纯函数**：`evaluateResponsePipeline`（MISS 后判定是否可写，T5 已接线）、`freshnessDecision`（Age 计算输入）、`filterResponseHeaders`（回放过滤）。
- **T5 写路径**：`maybeTee` 边转发边写；T6 不修改其提交语义，只在 MISS 前后加查找/合并。
- **补丁边界**：仅在 `cache/` 内实现；不改上游补丁（Engine 已由补丁 0001 接入 `proxy.proxyHTTPRequest`）。

## 2. 设计

### 2.1 查找键与变体一致性

- 查找前计算 `variantKey := variantKeyForCanonicalAE(req.Header, nil, decision.aeCanonical)`；`decision.aeCanonical == ""`（缺省/空/非法 AE）时 **不查找**（没有对应对象，且 T5 从不写入空 AE 变体）。
- `id := newObjectIdentity(base.hash, variant.hash)`；查找键 `indexKeyFor(id)`。
- 不引入 BaseKey/Variant 之外的查找维度；非 AE Vary 响应在 T5 已不存储，因此不会有可命中的对象。

### 2.2 HIT 合成（`cache/hit.go`）

`serveHit(req, decision, entry, reader) *http.Response`：

1. **再次校验请求准入**：调用方必须已确认 `decision.eligible`（T2）；HIT 不得绕过 Authorization/Cookie/方法/其他 bypass。
2. `entry.serviceable(now)` 为假 → 不是 HIT（由调用方转 MISS）。
3. 深拷贝已存允许列表头，再经 `filterResponseHeaders` 二次过滤（纵深防御，剔除 hop-by-hop/Proxy-* 与动态 Connection 点名）。
3. 设置 `Content-Length` 头 = `entry.BodyLength`，且 `resp.ContentLength = entry.BodyLength`（状态 200/203）。
4. **重算 `Age`**（架构 §7）：`age = OriginAge + floor((now - ResponseTime)/s)`，饱和到 `2^31`；写 `Age` 头；不复用存储旧值。
5. `StatusCode = entry.Status`；`Status`、`Proto/ProtoMajor/ProtoMinor` 取自请求。
6. `Body = reader`（`objectReader`，读到 EOF/Close 释放读引用）；`Request = req`。
7. `Content-Encoding` 可服务性二次校验：若存储的 `Content-Encoding` 不被请求 `Accept-Encoding` 接受（含 `q=0`、未知编码），放弃 HIT → MISS（`ceAcceptable` 纯函数）。
8. 不写 `X-Cache`；不添加 304/HEAD 相关字段（T7）。

### 2.3 新鲜度与可服务性（F1）

- HIT 仅当 `indexEntry.serviceable(now)` 为真：`!Revalidate && !FreshUntil.IsZero() && now < FreshUntil`。
- 过期、`revalidate`、stale+grace → 视为 MISS 回源；读路径 **不删除** 对象（删除属 T4e 淘汰/KeepUntil）。
- `now` 使用 Engine 注入时钟（`e.nowTime()`），保证与 T3/T5 同一时钟源。

### 2.4 客户端条件请求旁路

- 请求带 `If-None-Match`、`If-Modified-Since`、`If-Match`、`If-Unmodified-Since`（`If-Range` 已由 Range 旁路）→ **不做 HIT**，直接回源，由源站决定 304/200。
- 客户端条件 304 的三份输出属架构 §10 / T7，不在 T6 提前实现。
- 这类请求仍可走 MISS 写入（若源站返回 200/203 且满足准入），但读取不命中缓存。

### 2.5 MISS singleflight（`cache/flight.go`）

```go
type flightGroup struct { mu sync.Mutex; flights map[objectIdentity]*flight }
type flight struct { done chan struct{}; leader bool; waiters int }
```

- `begin(id) (leader bool, wait <-chan struct{}, bypass bool)`：
  - 无进行中 flight：登记，返回 leader=true。
  - 已存在 flight 且 `waiters < maxFlightWaiters`：`waiters++`，返回 wait 通道。
  - waiter 超上限：返回 `bypass=true`（调用方直接回源，不阻塞、不返回 503）。
- leader：执行 origin 回源 + T5 tee；在 tee `finish`（提交成功/失败）或 `abort`（中断/不可缓存/错误）时调用 `complete(id)`：`close(done)` 并从 map 删除。
- 等待者：`select { <-wait; <-ctx.Done(); <-time.After(flyWaitCap) }`。
  - 唤醒后 **重新 lookup**：命中则 `serveHit`；未命中则**自行回源**（不再登记为 leader，避免递归/饥饿）。
  - 等待者取消只结束自己，**不取消 leader**。
- leader 失败（origin error）同样 `complete`，让等待者醒来各自回源。
- 不可缓存响应：leader 提交失败 → 等待者 lookup 未命中 → 各自回源（“不共享不可缓存结果”）。
- `flyWaitCap` 为内部常量，防止 leader 客户端迟迟不读完导致等待者无限阻塞；超过即自行回源（可接受：正常 fast reader 下仍只回源一次）。

### 2.6 Engine 接线（`cache/engine.go` 最小改动）

在 `roundTrip` 中、`origin.RoundTrip` 之前：

1. 仅当 `req.Method == GET`、`decision.eligible`、Store 就绪、非客户端条件请求时尝试 HIT。
2. HIT 命中 → 记录结果并直接返回合成响应（`resp`），不再回源。
3. 未命中 → `flightGroup.begin(id)`：
   - leader → 进入既有 origin + `maybeTee` 流程，并在 tee 结束回调 `complete`。
   - 等待者 → 等待后重试 lookup；未命中则绕过 flight 自行 origin + tee。
   - bypass → 直接 origin + tee。
4. 任何缓存侧错误（open/lease/合成失败）→ 视为 MISS，回源；不改变 origin 响应。
5. `maybeTee` 保持 T5 语义不变；T6 不新增写路径。

### 2.7 错误隔离与资源

- `openObject` 在读前建立 fd + 读引用：文件缺失/被淘汰 → 在写响应头前发现 → MISS（不会发出半截 HIT 头）。
- Body 中途读错误：已发头无法回滚 → 客户端得到短读（记录日志）；`objectReader.Close` 释放读引用；不 panic。
- 每个 HIT 只占用一个 fd + 读引用；`Close` 幂等，只释放一次。
- 无后台 goroutine 常驻；flight map 在 flight 完成时删除，`-race` 下无泄漏。

### 2.8 日志（OBS-003 约束）

- 记录 `result`（hit/miss/bypass）、`reason`、key hash（不可逆）、`host`（可脱敏）。
- 禁止记录 Body、Cookie、Authorization、Signature、完整 query、源站内部路径。
- `status`/`duration`/`bytes`/`generation` 不在 T6 小幅扩展 `logDecision`；结构化 HIT/MISS 指标与字段属 T10（OBS）。

## 3. 文件与 TDD 步骤

1. **先写失败测试**（见 `t6-test-matrix.md`）：HIT 命中/过期/变体隔离/Age/CE/lease/重启/条件旁路，以及 singleflight 合并/失败/取消/上限/不可缓存/竞态。
2. 新增 `cache/hit.go`：`lookupObject`（组合 lookup + open，返回 entry+reader）、`serveHit`、`ceAcceptable`。
3. 新增 `cache/flight.go`：`flightGroup`、`begin`/`complete`、等待者上限与 `flyWaitCap`。
4. 修改 `cache/engine.go`：在 origin 前接入 HIT 尝试与 flight 分派；tee 结束回调 `complete`。
5. 更新 `cache/store_scope_test.go`：T6 允许 HIT/lookup/serveHit/flightGroup；仍禁止 `revalidate`/`serveStale`/`probe`/`admin`/`metrics` 等未来阶段符号。
6. `gofmt`、`assemble.sh`、`go test`/`-race`/`vet`/`cover`、`verify.sh`、`check-decisions.sh`、`file-size`、`git diff --check`。

## 5. 完成条件

- 第二次相同 GET 命中缓存，**不调用 origin**；Body 逐字节与首次一致。
- HIT 响应正确回放允许列表头、`Content-Length`、重算 `Age`；不泄露 hop-by-hop/Proxy-*/Set-Cookie。
- 仅新鲜对象命中；过期/`revalidate`/stale → MISS 回源（不 304、不 stale）。
- AE 变体相互隔离，不同 AE 不串命中。
- 100 并发同 `objectIdentity` 只回源一次；等待者可取消、超上限直接回源、leader 失败/不可缓存时各自回源。
- 缓存侧任何失败不改变 origin 响应语义；不返回 503。
- 重启后对象仍可 HIT（T4 recover）。
- 无 T7/T8/T9 越界：无 304、无 stale、无探测、无 X-Cache/指标/Admin、无新配置字段。
- `go test -count=1 ./cache/...`、`-race`、`vet`、`cover`（≥70%）、`verify.sh`、`check-decisions.sh`、`file-size`、`git diff --check` 全部通过。
- 交付阶段报告（HEAD、文件、命令、结果、已知限制）后停止，等待验收。

### 5.1 实现结果（2026-12-12；2026-12-17 独立复审 `Accepted`）

- 新增 `cache/hit.go`（`lookupIdentity`/`serveHit`/`cacheCurrentAge`/`ceAcceptable`/`hasClientConditional`）、`cache/flight.go`（`flightGroup`：`enter`/`leaderDone`/`waiterDone`、`defaultMaxFlightWaiters`、`flightWaitCap`）。
- 修改 `cache/engine.go`：`roundTrip` 接入 HIT 与 `flightMiss`/`forwardMiss`；`maybeTee` 返回 bool 并携带 leader `onDone`；`Engine.flight`。`cache/tee.go`：`onDone` 在 commit/abort/读错/关闭时恰好触发一次。`cache/store_reader.go`：`openObjectEntry`、`readMetadata`、`peekEntry`。`cache/policy.go`：`reasonHit`/`reasonMiss`。
- 测试：`cache/t6_test.go`、`cache/t6_unit_test.go`、`cache/t6_edge_test.go`；更新 `cache/store_scope_test.go`（改为禁未来阶段符号）、`cache/engine_test.go`。
- 独立 review：无 High；已修正 Medium：`waiterDone` 按 flight 实例计数；补充 T6-032/033/035/012 等集成测试（2026-12-17 已在 `cache/t6_matrix_test.go` 核实/补齐，见 T6 测试矩阵 §7.1）。Low：`peekEntry` 先过滤；`time.NewTimer` 停止计时器。
- 已知限制：T3c 拒绝任何 `Content-Encoding`（PD-02 未决），v1 仅存 identity 表示；`ceAcceptable` 为防御性纯函数。HIT/MISS 结构化日志的 `status/duration/bytes/generation` 留给 T10。
- 验证：`go test`/`-race`/`vet`/`cover`（84.7%）、`verify.sh`、`check-decisions.sh`、`file-size`（2 个既有 warning）、`git diff --check`、`gofmt` 均通过。

## 6. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-12 | 初版 T6 冻结包（Proposed）：HIT 合成、Age 重算、新鲜度门控、客户端条件旁路、MISS singleflight、等待者上限；列 F1–F5 待维护者确认。仅文档，不写生产代码。 |
| 2026-12-12 | 维护者批准并冻结（D54）：F1–F5 Accepted；新增三个实现边界（HIT 复用请求准入、必释放读引用、singleflight 不承担正确性）。仅文档，实现待授权。 |
| 2026-12-12 | 按 D54 实现 `cache/hit.go`、`cache/flight.go`、Engine 最小接线与 T6 测试；独立只读审查无 High，已修正 waiterDone 实例计数与若干 Low。T3c 拒绝 `Content-Encoding`（PD-02）使 v1 仅存 identity 表示，`ceAcceptable` 为防御性。 |
