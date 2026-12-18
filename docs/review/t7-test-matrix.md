# T7 条件再验证测试映射与证据记录

- 状态：**T7 基础测试、FIX-1/2/3 测试、M0-ACC-1 锁门禁补证与 2026-12-17 退休生产回收修复补测已实现并记录；T7 已于 2026-12-17 最终独立复审 `Accepted`（阶段 7 TDD 红灯证据缺失保留为过程偏差 P3）。**
- 文档定位：本文件是 **测试映射与证据记录**，不是新的冻结需求或设计基线；设计见 `docs/review/t7-implementation-plan.md` 与 `docs/architecture.md` §10。
- 关联决策：D52、D53、D54、D57；PD-02、PD-04、PD-14、PD-17、PD-19。
- 证据边界：本地单元测试与回归结果不替代 E-003 / GTS 304 真实环境采样；PD-02 / PD-04 的 `Accepted + evidence_status=needed` 为历史事实（缺失证据未取得，不得声称已取得）；E-002/E-003 采样执行不在 0.1.0 范围且非交付阻断；T7 整体最终验收仍未关闭（阶段 7 TDD 红灯证据缺失保留），不得因采样范围收敛而自动关闭。

## 1. 阶段证据状态

| 阶段 | 证据状态 |
| --- | --- |
| T7 阶段 1–6 | 有红灯/绿灯记录 |
| T7 阶段 7 | 测试在实现前编写，但没有保留独立红灯输出；继续作为 TDD 验收偏差保留 |
| FIX-1/2/3 | 有对应红灯与绿灯执行报告；不用于补齐阶段 7 的缺失具体证据 |
| M0-ACC-1 锁门禁补证 | 四个目标测试首次运行 `baseline pass`（未伪造红灯）；场景 A/B/C1/C2 覆盖同步 retirement 与 maintenance retry 的 metadata 删除/复核 I/O 阻塞期间 `s.mu.TryRLock()` 可获取、状态/账目一致及失败 fail-closed；测试位于 `cache/t7_lock_test.go` |
| 最终回归 | 依据实施报告记录：cache 全量测试、race、vet、build、coverage（85.6%）、filesize（OK，13 warnings）、patch boundary（OK）、`.build` 同步一致、`git diff --check` 通过 |

## 2. T7 基础测试映射

### 2.1 请求构造、旁路与再验证编排（`cache/t7_request_test.go`）

| 测试 | 覆盖契约 |
| --- | --- |
| `TestT7ClientConditionalRequestsFullyBypass` | 四个客户端条件头读写全旁路；不合成 304；不更新缓存 |
| `TestT7ValidatorSelection` | ETag 优先、Last-Modified 其次、无 validator 普通 MISS |
| `TestT7RequestSnapshotIsolationAndUnconditionalRebuild` | 原始快照深拷贝、Context 保留、无条件回退移除五类条件头且一次重建 |
| `TestT7Revalidate304SuccessServesStoredStatusAndRefreshes` | 200/203 保留状态、304 合并头与重新准入、CL/Age、Set-Cookie 仅当前响应、后续 HIT 不重现 |
| `TestT7Revalidate200ReplacesOrRetires` | 完整可缓存 200 原子替换；不可缓存/不完整 200 逻辑退休旧对象 |
| `TestT7Revalidate404And410DeregisterOld` | 404/410 立即逻辑注销旧对象；无负缓存 |
| `TestT7Revalidate5xxAndNetworkErrorKeepOld` | 5xx/网络错误保留旧对象、不覆盖 |
| `TestT7Revalidate304FailureFallsBackOnceUnconditionally` | 304 失败分支退休旧对象并执行一次无条件回退，不复用被改写请求 |
| `TestT7RevalidateGenerationStale` | generation stale 重新检查当前对象；可服务则 HIT，否则无条件 MISS |
| `TestT7RevalidateClientCancelKeepsOldObject` | 客户端取消不提交刷新、保留旧对象 |
| `TestT7RevalidateVerifiedCommitFailureServesOldBody` | 完整性校验成功、提交失败、generation 未变化时逻辑退休旧对象并用独立 reader 完成响应；响应完成后清理 |
| `TestT7Revalidate304OldBodyCorruptionRetiresAndFallsBack` | 旧 Body 哈希不符按损坏对象退休并回退 |
| `TestT7RevalidatePreCopyCapacityFailureRetiresAndFallsBack` | 复制前容量失败不使用旧 Body，退休旧对象并回退 |

### 2.2 304 合并、Header 与 Date（`cache/t7_304_test.go`）

| 测试 | 覆盖契约 |
| --- | --- |
| `TestT7Merge304SuccessPreservesStatusAndFields` | 304 合并成功、保留 200/203 状态、允许字段替换 |
| `TestT7Merge304DatePolicy` | D57/PD-17：缺失 Date 用接收时间且不补 Date；非法/多值 Date fail-closed |
| `TestT7Merge304IndependentFailureReasons` | 304 独立失败原因：validator、no-store/private、Vary、CE、CL、Connection、204 排除等 |
| `TestT7Merge304HeaderContractAndSetCookieLifecycle` | Header 白名单合并、hop-by-hop 过滤、CL 旧长度、Age 重算、Set-Cookie 不入 metadata 且后续 HIT 不重现 |
| `TestT7BuildRevalidatedResponseHeaderRejectsUnsupportedStatus` | 最终响应头不接受 204 等非支持状态 |

### 2.3 存储层 ledger、generation 与 retirement（`cache/t7_generation_test.go`）

| 测试 | 覆盖契约 |
| --- | --- |
| `TestT7LedgerRetirementAccountingLifecycle` | 统一 ledger 阶段账目、metadata/body 占用扣减时机 |
| `TestT7LedgerBodyCleanupRetryTokenLifecycle` | Body cleanup retry 的 claim token 生命周期与迟到回调 no-op |
| `TestT7LedgerMetadataRetryClaimAndOverflow` | metadata retry claim、token 溢出 fail-closed |
| `TestT7LedgerRollbackAndBeginGuards` | retire 回滚与 begin 守卫 |
| `TestT7AcquireWriteIfGenerationRequiresMatchingIndexedGeneration` | expected-generation lease 前提 |
| `TestT7AcquireWriteIfGenerationRejectsRetiringBarrierAndAllowsRetiredCleanup` | retiring 屏障与 retired/cleanupPending 不阻塞新 generation |
| `TestT7AcquireWriteIfGenerationConcurrentSingleWinner` | 并发获取只有一个赢家 |
| `TestT7AcquireWriteIfGenerationCommitPublishesExpectedPlusOne` | expected lease 提交 generation 递增 |
| `TestT7AcquireWriteIfGenerationContextAndStoreState` | context/Store 状态错误处理 |
| `TestT7RetireObjectCleansBodyWhenNoReaders` | 退休成功后无 reader 时同步删除 metadata、Body、ledger 并归零 usage |
| `TestT7RetireObjectMetadataNotExistTreatedAsRetired` | metadata 不存在按退休成功，并同步清理无 reader Body/ledger/usage |
| `TestT7RetireObjectMetadataErrorRollsBack` / `...FileGoneTreatedAsRetired` | metadata 删除失败复核、匹配回滚/文件缺失按退休；退休成功路径同步清理无 reader Body |
| `TestT7RetireObjectMetadataUncertainFailsClosedAndMaintainHeals` | metadata 不确定 fail-closed、Store 不 Ready、maintain 复核修复 |
| `TestT7RetireObjectMetadataMismatchOrInvalidNeverDeletes` | 身份/ generation 不匹配或非法 metadata 禁止删除 |
| `TestT7RetireObjectRestartRecoveryCleansOrphanBody` | 重启恢复清理 retired orphan Body；清理失败 Store 不 Ready |
| `TestT7LedgerSameKeyDifferentGenerationsCoexist` | 同 Key 不同 generation ledger 隔离、账目一致 |

### 2.4 双 reader、retry、shutdown、容量与刷新（`cache/t7_error_test.go`）

| 测试 | 覆盖契约 |
| --- | --- |
| `TestT7DualReaderRetirementKeepsBodyUntilLastReader` | copy reader EOF 释放自身 pin；response reader 独立保持 pin；最后释放后清理 |
| `TestT7RetiredCleanupDoesNotAffectNewGeneration` | 旧 generation 清理不影响新 generation 服务与账目 |
| `TestT7RetiredBodyRetryTokenAndStaleItem` | retired Body retry token fencing；旧 token 回调 no-op；清理成功只扣账一次 |
| `TestT7RetiredBodyMaintainCleansWhenNoReaders` | 无 reader 的 retired Body 已由生产退休路径清理，maintain 保持幂等 |
| `TestT7RetiredCleanupFailureRetriedByProductionLifecycle` | 退休清理失败后由下一次生产退休路径重试成功，不依赖手动 maintain |
| `TestT7MetadataRetryFromProductionLifecycle` | uncertain metadata 退休由下一次生产退休路径重试 heal 并清理 Body、恢复 Ready |
| `TestT7ShutdownSkipsQueuedRetryAndNewCleanup` | shutdown 不等待 queued retry；shutdown 后不启动新清理，保留 ledger/占用 |
| `TestT7ShutdownWaitsForActiveCleanup` | shutdown 等待 active removal 完成 |
| `TestT7RefreshPublishesVerifiedGeneration` | 304 复制 Body 校验长度/SHA-256 后发布新 generation |
| `TestT7RefreshMismatchAbortsWithoutPublishing` | 哈希/长度不符中止且不发布半成品 |
| `TestT7RefreshCapacityExcludesCurrentKey` | 刷新容量淘汰排除当前 Key；排除自身后不足拒绝刷新，不自淘汰 |
| `TestT7RefreshGenerationStaleRollsBack` | 刷新提交 generation stale 回滚且不残留临时文件/账目 |

### 2.5 M0-ACC-1 锁门禁补证（`cache/t7_lock_test.go`）

| 测试 | 场景 | 覆盖契约 | 执行记录 |
| --- | --- | --- | --- |
| `TestT7MetadataDeleteLockDoesNotHoldStoreLock` | A：同步 retirement metadata 删除阻塞 | 删除 I/O 阻塞期间 `s.mu.TryRLock()` 成功；index 已移除、ledger `retiring`、generation/usage 不变；writer 被屏障阻止；成功退休后 metadata 仅扣减一次 | 首次运行 baseline pass |
| `TestT7MetadataReverifyLockDoesNotHoldStoreLock` | B：同步 retirement metadata 复核阻塞 | 删除失败后复核 `fs.open` 阻塞期间 `s.mu.TryRLock()` 成功；保持一致的半退休状态；复核完成后完整回滚，index/ledger/generation/usage 恢复一致 | 首次运行 baseline pass |
| `TestT7MaintenanceMetadataDeleteLockDoesNotHoldStoreLock` | C1：maintenance retry metadata 删除阻塞 | retry 删除 I/O 阻塞期间 `s.mu.TryRLock()` 成功；uncertain retiring ledger、claim、generation/usage 保持不变；成功后完成 retirement、清理并恢复 Ready | 首次运行 baseline pass |
| `TestT7MaintenanceMetadataReverifyLockDoesNotHoldStoreLock` | C2：maintenance retry metadata 复核阻塞 | 删除失败后复核阻塞期间 `s.mu.TryRLock()` 成功；复核输入为 metadata 仍存在且 identity/generation 匹配：保持 `retiring`/uncertain/不 Ready，不错误回滚、不扣减 usage、不推进 generation | 首次运行 baseline pass |

范围说明：上述门禁仅覆盖 `retireObjectWithLease` 与 `retryOneLedgerMetadata` 的 metadata 删除/复核路径；普通 `invalidate`/`evict` 的 `removeObjectGeneration` 不在覆盖范围内。门禁关闭不代表 T7 整体最终验收完成或 M0 已具备发布准入。

## 3. FIX-1/2/3 测试映射

### 3.1 FIX-1：200 expected-generation 保护

| 测试 | 位置 | 覆盖契约 | 执行记录 |
| --- | --- | --- | --- |
| `TestT7Fix1Revalidate200DoesNotOverwriteNewerGeneration` | `cache/t7_304_test.go` | 源站 200 到达前已有新 generation：旧请求 200 直接转发、不覆盖新对象、不重新请求源站 | 红灯确认旧 200 覆盖 generation 2；实现后通过 |
| `TestT7Fix1Revalidate200StreamInitFailurePreservesOldObject` | `cache/t7_304_test.go` | stream 初始化容量失败保留旧对象、不退休、不写缓存 | 红灯确认旧对象被退休；实现后通过 |

### 3.2 FIX-2：304 已验证提交失败退休

| 测试 | 位置 | 覆盖契约 | 执行记录 |
| --- | --- | --- | --- |
| `TestT7Fix2VerifiedCommitFailureRetirementRollbackServesOldBody` | `cache/t7_error_test.go` | metadata 删除失败成功回滚：仍使用已验证 reader 完成响应，旧对象恢复索引 | 红灯确认未尝试退休；实现后通过 |
| `TestT7Fix2VerifiedCommitFailureRetirementUncertainServesOldBody` | `cache/t7_error_test.go` | 不确定状态：使用 reader 完成响应、ledger removing 保持 fail-closed、Store 不 Ready | 红灯确认旧对象未移出索引；实现后通过 |
| `TestT7Fix2VerifiedCommitFailureGenerationChangedDoesNotUseOldBody` | `cache/t7_error_test.go` | generation 已变化：不使用旧 Body、不退休新对象、重新检查后无条件 MISS | 回归确认通过 |
| `TestT7RevalidateVerifiedCommitFailureServesOldBody` | `cache/t7_request_test.go` | 退休成功：响应、索引移除、metadata 删除、ledger、reader pin 与最后释放清理完整生命周期 | 调整既有测试；红灯确认旧对象仍在索引；实现后通过 |

### 3.3 FIX-3：304 旧对象损坏分类

| 测试 | 位置 | 覆盖契约 | 执行记录 |
| --- | --- | --- | --- |
| `TestT7Fix3Revalidate304MissingBodyRetiresAndFallsBack` | `cache/t7_304_test.go` | Body 文件缺失：逻辑退休旧 generation、无条件 MISS、后续恢复 HIT | 红灯确认未进入 ledger；实现后通过 |
| `TestT7Fix3Revalidate304BodyLengthMismatchRetiresAndFallsBack` | `cache/t7_error_test.go` | Body 长度与 metadata 不符：逻辑退休、无条件 MISS | 红灯确认未退休；实现后通过 |
| `TestT7Fix3Revalidate304OpenGenerationChangedDoesNotRetireNewObject` | `cache/t7_error_test.go` | 打开期间 generation 被替换：不退休新对象、不误判损坏 | 回归确认通过 |
| `TestT7Fix3Revalidate304ObjectGoneIsNotTreatedAsCorrupt` | `cache/t7_error_test.go` | `errObjectNotFound` 不误判为损坏 | 回归确认通过 |
| `TestT7Fix3CorruptRetirementMetadataFailureFailsClosed` | `cache/t7_error_test.go` | 损坏对象退休 metadata 操作失败：保持 fail-closed | 红灯确认旧对象留下；实现后通过 |

## 4. 三个实现门禁的证据

| 门禁 | 证据与状态 |
| --- | --- |
| 锁与文件 I/O | **已通过测试证据覆盖并关闭**：`cache/t7_lock_test.go` 四项测试覆盖同步 retirement 与 maintenance retry 的 metadata 删除/复核 I/O 阻塞期间 `s.mu.TryRLock()` 成功、状态/账目一致及失败 fail-closed；首次运行 baseline pass。范围仅限 `retireObjectWithLease` / `retryOneLedgerMetadata`，不包含普通 `invalidate`/`evict` 的 `removeObjectGeneration`；Body 清理 activeRemovals/shutdown 有测试覆盖 |
| 双 reader | `TestT7DualReaderRetirementKeepsBodyUntilLastReader`、`TestT7RetiredCleanupDoesNotAffectNewGeneration`、`TestT7Fix2...`、`TestT7RevalidateVerifiedCommitFailureServesOldBody` 覆盖 pin、释放、清理与 generation 变化 |
| 容量账本 | `TestT7LedgerRetirementAccountingLifecycle`、`TestT7RetiredBodyRetryTokenAndStaleItem`、`TestT7RefreshCapacityExcludesCurrentKey`、`TestT7RetiredCleanupDoesNotAffectNewGeneration` 覆盖阶段占用、只扣一次、容量排除与实际文件/usage 一致性 |

## 5. 最终回归记录（依据实施报告）

- `go test ./cache/... -count=1`：通过
- `go test -race ./cache/... -count=1`：通过
- `go vet ./cache/...`：通过
- `go build ./...`：通过
- `go test -cover ./cache/... -count=1`：通过，覆盖率 85.6%
- `go run ./scripts/filesize/main.go`：file-size OK（13 warnings，无 failure）
- `scripts/check-patch-boundary.sh 2026.12.0`：patch boundary OK
- `diff -rq cache .build/2026.12.0/cache`：一致
- `git diff --check`：通过

说明：本节既有 T7/FIX 回归依据实施报告汇总，不表示本测试矩阵文档编写时重新运行了这些命令；T7 阶段 7 的缺失红灯输出不会被最终回归结果覆盖。

#### 5.2 2026-12-17 退休生产回收修复验证（执行记录）

- 修复：`retireObjectWithLease` 成功完成 metadata 退休后同步调用 `retryPendingRetirements`；`releaseRead` 同样触发该生产重试路径（不再依赖无生产调用点的 `maintain`）。
- 验证：`go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...` 通过；643 个顶层测试全量 PASS，包含 `TestT7RetireObjectCleansBodyWhenNoReaders`、`TestT7RetiredCleanupFailureRetriedByProductionLifecycle`、`TestT7MetadataRetryFromProductionLifecycle`。
- `TestT7MetadataDeleteLockDoesNotHoldStoreLock` 已同步为新契约：无 reader 退休后 Body/ledger/usage 同步清理。
- 本记录不改变阶段 7 TDD 红灯证据缺失与 T7 整体最终验收待独立复审的状态。

## 5.1 M0-ACC-1 锁门禁补证验证（执行记录）

- `go test -run 'TestT7.*Metadata.*Lock' -v -count=1 ./cache`：四个测试全部 `PASS`，首次运行 `baseline pass`（未伪造红灯）
- `go test ./cache/... -count=1`：通过
- `go test -race ./cache/... -count=1`：通过
- `go vet ./cache/...`：通过
- `go run ./scripts/filesize/main.go`：file-size OK（13 warnings；`cache/t7_lock_test.go` 585 行无告警）
- `diff -rq cache .build/2026.12.0/cache`：一致；`cmp cache/t7_lock_test.go .build/2026.12.0/cache/t7_lock_test.go`：一致

## 6. 范围守卫与遗留偏差

- `cache/store_scope_test.go` 继续禁止 T8 未来阶段符号（`serveStale`、`staleWhileRefresh`、`useStale`、`probeScheduler`、`serveAdmin`、`emitMetrics`、`X-Cache`、`StatusPartialContent`），并要求 T6/T7 接线符号存在。
- T8 stale / background refresh / `use_stale` 未实现；跨重启 tombstone 未实现；两个 Low 观察项未修改生产代码。
- M0-ACC-1 锁门禁补证已完成：`cache/t7_lock_test.go` 四个测试首次运行 baseline pass，锁与文件 I/O 门禁在冻结 T7 retirement 路径范围内关闭；该结论不涵盖普通 `invalidate`/`evict` 的 `removeObjectGeneration`，也不代表 T7 整体最终验收完成或 M0 已具备发布准入。
- T7 阶段 7 红灯证据缺失继续保留为 TDD 验收偏差（P3）；T7 已于 2026-12-17 最终独立复审 `Accepted`。
- PD-02 / PD-04 保持 `Accepted + evidence_status=needed`；E-003 / GTS 304 真实环境采样尚未完成。

## 7. 验收命令（参考）

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -cover -count=1 ./cache/...
```

仓库根目录：`go run ./scripts/filesize/main.go`、`./scripts/check-patch-boundary.sh 2026.12.0`、`git diff --check`。
