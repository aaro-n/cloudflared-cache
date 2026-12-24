# T7 条件再验证实施与验收记录

- 状态：**`Accepted`（2026-12-17 最终独立只读复审；批次 A/B 修复后未发现 P0/P1）。** T7 基础实现与 FIX-1/2/3 已完成并通过实施后只读审查；M0-ACC-1 锁门禁补证已完成；阶段 7 TDD 红灯证据缺失保留为过程偏差（P3）。
- 2026-12-17 证据复核：实现文件（`cache/revalidate.go` 及 `cache/engine.go`、`store_lease.go`、`store_capacity.go`、`store_stream.go`、`store_reader.go`、`store_evict.go`、`store_recover.go` 配套改动）与 5 个测试文件共 58 个 T7 测试函数存在（2026-12-24 复核更正，原记录为 59）；`go test -count=1 -run '^TestT7' -v ./cache/` 全部通过；阶段 7 TDD 红灯证据仍缺失（保留为过程偏差 P3），整体最终验收已于 2026-12-17 最终独立复审通过（`Accepted`）。
- 文档定位：本文件是 **T7 实施与验收记录**，汇总已 Accepted / Frozen 的设计、实际实现、FIX-1/2/3 最终裁决与未关闭事项；**不取代**既有 `docs/decisions.md`、`docs/architecture.md` 及冻结设计基线。
- 关联测试映射与证据：`docs/review/t7-test-matrix.md`。
- 关联决策：D52、D53、D54、D57；PD-02（方案 A，仅无 CE）、PD-04（304 Set-Cookie）、PD-14（客户端条件请求全旁路）、PD-17（非法 Date fail-closed）、PD-19（404/410 方案 A）。
- 证据边界：本记录中的本地单元测试与回归结果不构成 E-003 / GTS 304 真实环境采样；PD-02 / PD-04 的 `evidence_status` 历史事实仍为 `needed`（缺失证据未取得，不得声称已取得）。E-003 / PD-02 / PD-04 外部采样执行不再属于 0.1.0 范围且不作为 0.1.0 交付阻断；T7 已于 2026-12-17 最终独立复审 `Accepted`（阶段 7 TDD 红灯证据缺失保留为过程偏差 P3）；见 [`docs/feature-status.md`](../feature-status.md)。

## 1. 范围与边界

### 1.1 T7 范围内

1. 仅对 GET、仅对过期或 `Revalidate=true` 的现存 200/203 对象执行同步条件再验证；204 不参与条件再验证。
2. validator 选择：ETag 优先，其次 Last-Modified；都不可用则按普通 MISS 处理。
3. 源站请求从原始 ingress 请求快照重建，不复用已被 `RoundTrip` 修改的请求；无条件回退最多一次。
4. 客户端条件请求（`If-None-Match`、`If-Modified-Since`、`If-Match`、`If-Unmodified-Since`）读写全旁路；`Range`/`If-Range` 由既有请求准入旁路。
5. 源站 304 是内部验证响应，不直接返回客户端；客户端收到缓存对象对应的正常 200/203 响应及 Body。
6. 304 合并后重新执行响应准入、Vary、freshness、完整性及响应头过滤检查。
7. 200/203 重新准入后按 expected-generation lease 原子替换；不可缓存或不完整 Body 退休旧对象。
8. 404/410 立即逻辑注销旧对象，不做负缓存；5xx/网络错误保留旧对象，但不向客户端提供 stale。
9. 并发上不允许旧 generation 的再验证结果覆盖已发布的新 generation；generation stale 绝不使用旧 generation Body 服务客户端。

### 1.2 明确排除

- 后台刷新、stale serving、`use_stale`（T8）。
- metadata-only 更新。
- 新的再验证 singleflight。
- 新的缓存索引或持久化 schema。
- 完整日志、metrics、X-Cache。
- 跨重启持久化 tombstone（独立范围决策，本 T7 未实现）。
- 新的配置字段或 CLI 重构。

## 2. 冻结的 HTTP 行为

| 项目 | 最终行为 |
| --- | --- |
| 再验证范围 | 仅 GET；仅过期或要求再验证的现存 200/203；204 不参与条件再验证 |
| Validator | ETag 优先，其次 Last-Modified；都不可用则普通 MISS |
| 请求构造 | 从原始 ingress 快照深拷贝 URL/Header/Trailer/TransferEncoding 等；保留原 Context；不复制 Body（GET 带 Body 已在请求准入旁路） |
| 客户端条件请求 | 全部读写旁路；不读缓存，也不通过 tee 写入缓存 |
| 无条件回退 | 基于原始 ingress 快照重建，清除 `If-None-Match`、`If-Modified-Since`、`If-Match`、`If-Unmodified-Since`、`If-Range`，最多执行一次 |
| 内部 304 | 不直接返回客户端；保留旧 Body，合并允许字段，重新准入并刷新 freshness |
| 304 Header 合并 | 304 中出现的允许字段替换旧值；未出现字段保留旧值；禁止持久化字段不进入 metadata；`Content-Length` 使用旧 Body 长度；`Age` 重新计算；`Set-Cookie` 仅用于本次最终响应且不进入共享 metadata；hop-by-hop/Connection 动态声明继续过滤 |
| 304 完整性 | 复制旧 Body 时同时计算长度与 SHA-256，必须与旧 metadata 一致；失败按损坏旧对象逻辑退休 |
| Vary 变化 | 304 新增非 AE 的 `Vary` 或超出支持范围：旧对象退出可服务集合（逻辑退休），不创建新 variant，不立即删除 Body |
| 200/203 | 完整接收并重新准入；符合准入且 Body 完整时原子替换；Body 不完整逻辑退休旧对象；HTTP 响应本身不符合准入时逻辑退休旧对象 |
| 404/410 | 立即逻辑注销旧对象（退出可服务集合），不做负缓存，不采用 D9 两次确认 |
| 5xx/网络错误 | 保留旧对象；不删除、不覆盖；不提供 stale（stale 属 T8） |
| 最终响应状态 | 保留原缓存对象的 200/203 状态；源站 304 不使客户端收到 304 |
| 204 对象 | 不参与条件再验证；过期时按普通 MISS；不合成 Body |

## 3. 冻结的存储层实现裁决

### 3.1 Expected-generation lease 与刷新

- 刷新使用 `acquireWriteIfGeneration(ctx, id, expected)`：在同一个 `s.mu` 临界区检查当前索引对象存在、generation 等于预期、同 Key 无 writer、无 `retiring` 屏障；任一步失败不建立 lease。
- lease 不跨源站网络请求持有；仅在响应已收到、准备流式替换/刷新时获取。
- 200/203 刷新同样使用 expected-generation lease；200 流式替换入口为 `beginRevalidate200Stream`。
- 刷新容量预留排除当前 Key（`reserveCommitCapacityExcluding` / `enforceCapacityExcluding`），不允许通过淘汰当前刷新对象制造空间；排除自身后仍不足则刷新失败，不自淘汰当前对象。
- 提交仍受现有 lease/fencing、原子发布和失败回滚保护。

### 3.2 Retired-body ledger 与对象生命周期

- 统一 retired ledger 身份为 `(indexKey, generation)`，阶段为 `retiring` / `retired` / `cleanupPending`。
- 异步操作 claim 使用 `claimKind`（`none` / `metadataRetry` / `bodyCleanup`）与单调 `claimToken`；迟到回调必须匹配 `(key, generation, claimKind, claimToken)`，token 溢出 fail-closed，不回绕。
- 容量账目阶段互斥：正常索引对象、retiring、retired、cleanupPending、trash、pending body、reserved 不重复计数；Body 只有物理删除成功后才扣减占用；清理失败保留 ledger 和占用。
- 逻辑退休时，索引移除与 retiring ledger 登记在同一个 `s.mu` 临界区完成。
- metadata 删除/复核 I/O 在 `s.mu` 外执行；删除失败必须复核 metadata 身份/generation/可读性：不存在按退休成功处理，匹配且完整才允许回滚索引，损坏、非法、身份不匹配或状态不确定一律 fail-closed。
- maintenance 重试 metadata 删除前重新证明归属；禁止删除不可读、非法或不匹配文件；Store 故障状态可观测且不 Ready。
- 退休推进 generation 的时机为 metadata 删除成功或确认不存在之后；退休失败/不确定不提前推进，也不把不确定状态解释为退休成功。
- Body 清理复用 `releaseRead` 作为最后 reader 释放触发点；`readRefs` 是唯一 reader 引用计数来源；`pendingBodies` 与 retired ledger 互斥；不复用 `trashBody`。
- 双 reader 生命周期用于 304 刷新：一个 reader 流式复制并校验长度/SHA-256，另一个独立 reader 保持 pin 供本次客户端响应使用；最后 reader 释放后才允许清理 Body。
- 旧 reader pin 只保证文件生命周期，不保证对象仍具有服务资格；generation stale 后不得使用旧 generation Body 响应客户端。
- shutdown 等待正在执行的 writer/metadata 退休/物理清理操作，不等待已入队 retry；shutdown 后不启动新清理；未完成 ledger/文件/占用由重启后的 orphan recovery 接管，恢复清理失败时 Store 不 Ready。
- 跨重启持久化 tombstone 不在本 T7 实现内，仍为独立范围决策。

## 4. FIX-1/2/3 最终失败分支裁决

### 4.1 FIX-1：200 expected-generation 保护

| 阶段/结果 | 旧对象处理 | 当前响应 |
| --- | --- | --- |
| expected lease 获取失败（stale / busy / 其他存储错误） | 不退休任何 generation | 直接转发已收到的 200/203；不写缓存；不重新请求源站 |
| HTTP 响应不符合缓存准入 | 逻辑退休旧对象 | 转发源站响应 |
| stream 初始化失败（容量、临时文件、metadata 初始化） | 保留旧对象，不退休 | 转发源站响应 |
| Body 复制或传输不完整 | 逻辑退休旧对象 | 按源站传输错误处理 |
| 完整提交成功 | 发布新 generation | 返回源站响应 |

### 4.2 FIX-2：304 已验证提交失败后的对象退休

- 旧 Body 已完成长度和 SHA-256 校验、`responseReader` 仍有效且 generation 未变化时：本次客户端继续使用已验证 `responseReader` 完成响应，不重新请求源站。
- 退休成功：ledger 管理 Body，最后 reader 释放后清理。
- metadata 删除失败并成功 rollback：旧对象恢复完整索引状态，记录退休失败；本次响应仍使用 `responseReader`。
- metadata 状态 uncertain：保持 fail-closed；本次响应仍使用 `responseReader`；不允许把不确定对象作为正常 HIT。
- generation 已变化：不使用旧 `responseReader`；关闭旧 reader，重新检查当前索引对象，按 stale/unavailable 规则处理。
- 退休期间保持 `responseReader` pin，退休失败不会导致旧 Body 在当前响应完成前被物理删除。

### 4.3 FIX-3：304 旧对象打开错误分类

| 检查结果 | 行为 |
| --- | --- |
| generation 不匹配 | stale/unavailable，不退休 |
| `errObjectNotFound` | stale/unavailable，不作为损坏证据 |
| `objectOpenError.Invalidate()==true` 且 generation 仍匹配 | 逻辑退休，再执行一次无条件 MISS |
| 明确 `fs.ErrNotExist` 且 generation 仍匹配、错误确实来自本次旧 Body 打开 | 逻辑退休，再执行一次无条件 MISS |
| metadata 与 BodyLength 不一致且 generation 仍匹配 | 逻辑退休，再执行一次无条件 MISS |
| 无法确认 generation 或错误来源 | fail-closed，不退休其他 generation |

- 分类仅在 `cache/engine.go` 内完成，不修改 `store_reader.go`。
- 不使用错误字符串匹配；不把并发替换的新 generation 误判为损坏。

## 5. 实现文件与范围

### 5.1 生产代码

- 新增 `cache/revalidate.go`（304 合并、请求快照与重建、最终响应头、200 tee Body）。
- 修改 `cache/engine.go`（再验证编排、客户端条件旁路、200 expected-generation、304 退休与损坏分类、无条件回退）。
- 修改 `cache/store_lease.go`（retired ledger、claim token、expected-generation lease、generation/retirement 状态转换）。
- 修改 `cache/store_capacity.go`（逻辑退休、metadata 锁外删除与复核、maintenance metadata retry、容量排除）。
- 修改 `cache/store_stream.go`（304 刷新流 `beginRefreshStream` 与 200 expected-generation 流 `beginRevalidate200Stream`、校验与容量排除）。
- 修改 `cache/store_reader.go`（最后 reader 释放触发 retired Body 清理）。
- 修改 `cache/store_evict.go`（retired Body retry 身份/token 协作、Ledger 统一扣账、容量淘汰排除当前 Key）。
- 修改 `cache/store_recover.go`（retired ledger 状态、Store fault/Ready 与恢复约束）。
- 修改 `cache/store_scope_test.go`（允许 T6/T7 接线，继续禁止 T8 未来阶段符号）。
- 未修改 `cache/store_lifecycle.go`；未修改 `hit.go`、`policy.go`、`store_schema.go`、`store_index.go` 的 T7 范围外逻辑。

### 5.2 测试文件

- 新增 `cache/t7_request_test.go`、`cache/t7_304_test.go`、`cache/t7_error_test.go`、`cache/t7_generation_test.go`。
- M0-ACC-1 新增 `cache/t7_lock_test.go`（585 行，仅测试，未修改生产代码或既有测试），并同步到 `.build/2026.12.0/cache/t7_lock_test.go`。
- 为满足 filesize 门禁，FIX-1 的两个测试与 FIX-3 缺失 Body 测试位于 `cache/t7_304_test.go`；其余 FIX-2/3 测试位于 `cache/t7_error_test.go`；仅移动测试，未删除测试或改变语义。
- `cache/t7_request_test.go` 中仅调整了授权的 `TestT7RevalidateVerifiedCommitFailureServesOldBody`。

## 6. 验证与证据状态

### 6.1 分阶段证据

| 阶段 | 证据状态 |
| --- | --- |
| T7 阶段 1–6 | 有红灯/绿灯记录 |
| T7 阶段 7 | 测试在实现前编写，但没有保留独立红灯输出；继续作为 TDD 验收偏差，不以 FIX 记录补齐或倒推 |
| FIX-1/2/3 | 有对应红灯与绿灯执行报告；FIX-1 两个测试先失败后通过，FIX-2 rollback/uncertain/既有测试先失败后通过，FIX-3 缺失 Body/长度不符/损坏退休失败先失败后通过 |
| M0-ACC-1 锁门禁补证 | `cache/t7_lock_test.go` 四个测试覆盖场景 A/B/C1/C2，首次运行 `baseline pass`（未伪造红灯）；覆盖同步 retirement 与 maintenance retry 的 metadata 删除/复核 I/O 阻塞期间 `s.mu.TryRLock()` 可获取及状态/账目一致 |
| 最终回归 | 依据实施报告记录：`go test ./cache/... -count=1`、`-race`、`go vet ./cache/...`、`go build ./...`、`go test -cover ./cache/... -count=1`（覆盖率 85.6%）、filesize（OK，13 warnings）、patch boundary（OK）、`.build` 同步一致、`git diff --check` 通过 |

### 6.2 三个实现门禁

| 门禁 | 状态 | 说明 |
| --- | --- | --- |
| 锁与文件 I/O | 已通过测试证据覆盖并关闭 | `cache/t7_lock_test.go` 四个测试覆盖同步 retirement 与 maintenance retry 的 metadata 删除/复核 I/O 阻塞期间 `s.mu.TryRLock()` 成功、状态/账目一致及失败 fail-closed；首次运行 baseline pass。范围仅限 `retireObjectWithLease` / `retryOneLedgerMetadata`，不包含普通 `invalidate`/`evict` 的 `removeObjectGeneration` |
| 双 reader | 已通过测试证据覆盖 | 复制 reader EOF 自动释放 pin、独立 response reader 保持 pin、退休不影响已打开响应 reader、generation 变化不使用旧 reader、最后 reader 释放后清理 |
| 容量账本 | 已通过测试证据覆盖 | 各阶段占用互斥、清理失败保留占用、刷新排除当前 Key、排除后不足不自淘汰 |

**最终验收状态：** M0-ACC-1 锁测试补齐后，metadata 删除/复核 I/O 的独立并发锁门禁已关闭；T7 阶段 7 红灯证据缺失仍作为 TDD 验收偏差保留；PD-02/PD-04 外部采样执行不在 0.1.0 范围且不再是 0.1.0 交付阻断（历史证据缺口未取得，不得声称已取得）。T7 整体最终验收仍未完全关闭，也不代表 M0 已具备发布准入；代码复审通过不等于整体验收完成。

## 7. 未关闭事项与保留边界

- M0-ACC-1 锁门禁补证已完成：`cache/t7_lock_test.go` 四个测试覆盖场景 A/B/C1/C2，首次运行 `baseline pass`；范围仅限同步 retirement 与 maintenance retry 的 metadata 删除/复核路径，不包含普通 `invalidate`/`evict` 的 `removeObjectGeneration`，且不表示 T7 整体验收或 M0 发布准入完成。
- T7 阶段 7 红灯证据缺失作为 TDD 验收偏差保留。
- `PD-02` / `PD-04` 保持 `Accepted + evidence_status=needed` 历史事实；E-003 / GTS 304 外部采样执行不在 0.1.0 范围且非交付阻断，未取得证据不得声称已取得。
- T8 stale / background refresh / `use_stale` 未实现，不属于本记录。
- 跨重启 tombstone 为独立范围决策，未纳入本 T7。
- 两个 Low 观察项（fallback 共用请求指针的可达性、metadata retry claim 异常路径的可达性）仅作只读确认记录，未作为生产代码修改交付。
- 历史任务卡 `docs/review/implementation-order.md` 中旧 T-C4/T-D4 的 304/Vary/Body 缺失表述被本记录与最终契约取代；历史冻结记录保持原文。
- `docs/requirements.md` 中 `CACHE-005`、`FRESH-001`、`GTS-001` 等需求文字修订涉及 RCP-05（仍为 `draft`）与独立 RCP 审查，本记录不视为需求文本已批准。

## 8. 关联文档

- `docs/decisions.md` D57（M0-DEC-1 配置与 T7 依赖决策冻结）
- `docs/review/m0-dec-1-decision-freeze.md`
- `docs/architecture.md` §5.1、§7、§8.2–8.4、§10、§11、§15
- `docs/review/t7-test-matrix.md`
- `docs/review/decision-test-cases.md` `TC-C3-DATE-*`、`TC-C4-304-*`、`TC-C2-VARY-06`、`TC-D4-REVAL-*`

## 9. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-16 | 阶段 B 文档同步：汇总 T7 冻结 HTTP/存储契约、FIX-1/2/3 最终裁决、实现文件、测试阶段证据与未关闭门禁；不修改需求文本或冻结决策正文。 |
| 2026-12-16 | M0-ACC-1 文档同步：记录 `cache/t7_lock_test.go` 四个锁门禁测试（A/B/C1/C2）、首次运行 baseline pass 与验证结果，关闭 T7 retirement metadata 删除/复核 I/O 的独立并发锁门禁；保留阶段 7 红灯证据缺失、PD-02/PD-04 证据缺口与 T7 整体验收未关闭状态。 |
| 2026-12-17 | 复审修复：`retireObjectWithLease` 与 `releaseRead` 接入 `retryPendingRetirements` 生产路径（无 reader 退休同步清理 Body/ledger/usage，清理失败在下次生产生命周期重试，uncertain metadata 同步自愈），不新增后台 goroutine；修复 `handleRevalidate200` 把 pipeline internalError 误当不可存储而退休旧对象；请求 Header 规范化为 canonical 并保留非规范条件头旁路；补测并更新 T7 矩阵；批次 A 生产维护闭环后经 2026-12-17 最终独立复审通过（`Accepted`）；阶段 7 TDD 红灯证据缺失保留为过程偏差 P3。 |
