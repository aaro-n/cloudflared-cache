# T5 单请求 MISS 写入实施计划（已冻结，D53）

- 状态：**已实现并验收（2026-12-12，T5 关闭）；未开放 HIT/MISS；生产 Store 生命周期集成仍为独立待办任务。**
- 设计基线：`cf55a72` + D50/D51/D52；构建基线 D51：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。
- 关联：`docs/implementation-plan.md` §13 T5、§23.3 第 6 项；`docs/review/implementation-order.md` T-D2；`docs/review/decision-test-cases.md` §4.2；测试矩阵 `docs/review/t5-test-matrix.md`。
- 边界：本阶段只做**单请求 MISS 写路径**与响应接入。不做 HIT/lookup、不做 singleflight、不做 304/stale/失效、不做 Range/206、不改上游补丁边界、不写 Admin/指标。

## 0. 冻结结论与边界

### 0.1 本阶段做什么

1. `Engine.RoundTrip` 在 eligible 请求、可存储响应上，把 origin Body **边转发边写**到 T4 Store 的临时 Body。
2. 仅在 **EOF + 长度校验 + Trailer 复查**通过后，按 D52 顺序原子提交（Body 先、metadata 后）。
3. 客户端中止、读错、超限、长度不符、Trailer 出现、Store 写失败：**放弃缓存写入**，但**不得改变客户端收到的响应**。
4. Engine 仍不返回 HIT；`openObject` 不接入请求路径。

### 0.2 本阶段不做什么（非目标）

| 项 | 归属 |
| --- | --- |
| HIT、lookup、`openObject` 接入请求路径 | T6 |
| MISS singleflight、等待者上限/取消 | T6 |
| 条件再验证、304、200 替换 | T7 |
| stale/Grace/Keep 运行时策略 | T8 |
| 非安全方法失效、PURGE/refresh | T9 |
| Range/206、HEAD 缓存命中、Admin、指标 | 后续 |
| metadata 关闭期快照写入 / SIGTERM 接线 | T5+ 生命周期（见 T4f 已知限制） |

### 0.3 维护者确认（2026-12-12，D53）

- **durability 映射**：`none→none`、`meta→sync`、`full→sync`；`meta` 可能比最低要求更强，但不削弱配置承诺；不在 T5 扩展 T4 durability。
- **HEAD / 204**：T5 不写 HEAD、不写 204、不创建空 Body 对象；GET 按既有准入；200/203 在满足准入时可写。
- **验收边界**：缓存写失败不得影响客户端响应；只有 EOF+长度+Trailer 校验通过才提交；不提前提交；不改响应语义；不开放 HIT/MISS；不增加读取路径。

## 1. 输入与复用

- **T4 Store**：`newStoreWithLimits`、`acquireWrite`/`commitObject`、`reserveCommitCapacity`、`publishObject`、`storeLimits`、`durabilityNone`/`durabilitySync`、`errStoreClosed`/`errStoreNotReady`/`errWriteLeaseBusy`/`errCapacityExceeded`。
- **T3 纯函数**：`evaluateResponsePipeline`（请求准入 + 响应准入 + freshness + variant）、`responseSnapshot`（含 `trailerPending`）、`storageEligibilityFor`、`metadataFromSnapshot`、`variantRuntime` 产出的 `objectIdentity`。
- **配置**：`Config.Enabled`、`Config.Durability`、`Config.MaxObjectSize`、`Config.MaxSize`、`Config.MinFreeBytes`。
- **补丁边界**：只在 `cache/` 内实现；Engine 已通过补丁 0001 接入 `proxy.proxyHTTPRequest`，T5 不新增上游补丁。

## 2. 新上游基线协议事实复验（D42a，2026.12.0）

在 `.build/2026.12.0/ingress` 用真实 `newHTTPTransport` + `httptest` 复跑 D42a 矩阵（临时夹具，运行后删除，未提交）：

| origin | 请求 AE | origin 实际收到 | 响应 CE | CL 头 | ContentLength | Uncompressed | 结果 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| gzip | 缺失 | `gzip` | 移除 | 移除 | -1 | true | 透明解压为明文 |
| gzip | 空串 | `,gzip` | 移除 | 移除 | -1 | true | 透明解压为明文 |
| gzip | `gzip` | `gzip` | 保留 | 保留 46 | 46 | false | 保持压缩 |
| gzip | `identity` | `identity` | 保留 | 保留 46 | 46 | false | 保持压缩 |
| gzip | `gzip;q=0` | `gzip;q=0` | 保留 | 保留 46 | 46 | false | 保持压缩 |
| gzip | `br, gzip` | `br, gzip` | 保留 | 保留 46 | 46 | false | 保持压缩 |
| identity | 缺失/空/任意 | 同上 | 无 | 保留 24 | 24 | false | 明文 |

结论（与 D42a 一致）：

- 缺省/空 AE 时 Transport 自动追加 gzip 并透明解压；此时 `resp.ContentLength=-1`、无 `Content-Length` 头、`Uncompressed=true`、无 `Content-Encoding`。
- 显式 AE 时原样透传，不做透明解压。
- 因此：**只有显式、可解析的 AE 变体才可能进入写路径**；缺省/空/多行冲突/非 AE Vary 仍按 PD-01 B 与 D42b 旁路。`responseSnapshot` 对 `Content-Encoding`/`Uncompressed` 的拒绝保持不变，T5 不放松。

## 3. 设计

### 3.1 Store 新原语：推送式流写入（`cache/store_stream.go`）

T4 的 `publishObject` 是拉取式（读完整 Reader 再发布），不适合同步转发。新增推送式原语，复用 T4 原子发布与账本：

```go
type streamWriter struct {
    store  *store
    lease  *writeLease
    id     objectIdentity
    key    indexKey
    fence  uint64
    meta   storedMetadata
    file   storeFile
    tmp    string
    hasher hash.Hash
    n      int64
    max    int64
    reserved int64
    durability durabilityMode
    failed bool   // 缓存侧失败：停止写入，但继续转发客户端
    done   bool
}

func (s *store) beginStream(ctx context.Context, id objectIdentity, meta storedMetadata, maxObjectSize int64, durability durabilityMode) (*streamWriter, error)
```

`beginStream`：
1. 取得写租约（`acquireWrite`）：同一 `baseKey||variant` 同时只允许一个提交者；忙则返回 `errWriteLeaseBusy`（Engine 不缓存，继续转发）。
2. 读取 limits，计算 `effective` 与 metadata 上界，`reserveCommitCapacity`（含 `MaxSize`/`MinFreeBytes`）。
3. 在 `tmp/` 创建临时 Body 文件；失败则释放租约并返回错误。
4. 记录 `fence = lease.fence`，用于提交时 generation fencing。

`(*streamWriter).Write(p)`：
- 若 `failed`/`done`：返回 `len(p), nil`（**吞掉缓存错误，保证客户端响应完整**）。
- 若 `n+len(p) > effective`：标记失败、删除临时文件，返回 `len(p), nil`（超 `max_object_size` 不缓存，但继续转发）。
- 写入临时文件；写失败：标记失败、删除临时文件、返回 `len(p), nil`。
- 成功：`hasher.Write`、`n += len(p)`。

`(*streamWriter).finish(ctx, expectedLength int64, trailerOK bool)`：
- `failed`/`done` → 释放租约，返回对应错误。
- 校验：`expectedLength >= 0 && n != expectedLength` → abort。
- `!trailerOK` → abort。
- 关闭文件；按 durability 决定 `fsync`。
- `meta.BodyLength = n`、`meta.BodySHA256 = hex(hasher.Sum)`、`meta.Generation = fence+1`。
- 复用 T4 顺序：rename Body 到最终路径 → 写 metadata 临时文件 →（可选 fsync）→ rename metadata → 校验 `generations[key] == fence` → 注册索引并记账。
- generation 已变化（并发 invalidate/evict）/Store 未就绪/关闭：删除已发布文件，返回 stale/not-ready。
- 释放租约（幂等）。

`(*streamWriter).abort()`：删除临时/已发布文件、放弃预留、释放租约（幂等）。`Close` 在未 `finish` 时调用 `abort`。

**不变量**：`Write` 永不把缓存错误返回给客户端读取链；只有 `finish` 在 EOF 后决定是否提交。

### 3.2 Engine 接线（`cache/engine.go`，最小改动）

在 `roundTrip` 的 existing pipeline 之后：

1. 仅当 `req.Method == http.MethodGet` 且 `decision.eligible` 时尝试写路径（HEAD/其余方法 T5 不写）。
2. 用 T3 管线得到 `responsePipeline`：`admission`、`freshness`、`snapshot`、`variant`。
3. `storageEligibilityFor(admission, freshness).Storable == false` → 不写，原样返回。
4. `snapshot.ready()` 且 `snapshot.bodyLength >= 0`（T3c 已拒绝未知长度）→ 构造 `objectIdentity`（T2b variant）与 `metadataFromSnapshot`（body hash 由流式计算，先占位）。
5. `beginStream` 失败（busy/容量/未就绪/关闭）→ 不写，原样返回 `resp` 与 `resp.Body`。
6. 成功 → 用 `teeBody{origin: resp.Body, stream: sw, snapshot: snapshot}` 替换 `resp.Body`：
   - `Read`：`n, err := origin.Read(p)`；`n > 0` → `sw.Write(p[:n])`；`err == io.EOF` → 复查 Trailer 后 `sw.finish(ctx, snapshot.bodyLength, trailerOK)`；返回原始 `n, err`（缓存错误不影响返回值）。
   - `Close`：若未 finish → `sw.abort()`；再 `origin.Close()`；幂等。
7. **不修改** `resp.StatusCode`、`resp.Header`、`resp.ContentLength`、`resp.Trailer`；不预读/不重复读 Body。

### 3.3 Trailer 复查（EOF 时）

- `snapshot.trailerPending`（HTTP/2）为 true 时，EOF 后必须复查：`len(resp.Trailer) > 0` 或响应头出现 `Trailer` → `trailerOK=false`，abort。
- Trailer 语义本身仍由 T3a/T3c 定义；T5 只按同一规则复查，不新裁决（T4-040 保持）。

### 3.4 长度与编码

- `snapshot.bodyLength` 来自 T3c 的 `Content-Length` 校验；未知长度已被 T3c 拒绝。
- 透明解压响应（`Uncompressed`/`Content-Encoding`）已被 T3c 拒绝写入，T5 不缓存“解压后表示”。
- 写入长度必须等于 `snapshot.bodyLength`；不等则 abort，不提交。

### 3.5 HEAD / 204（已冻结，D53）

- HEAD：T5 **不写**（不把无 Body 响应当作 GET 对象）。
- 204：T5 **不写**，也不创建空 Body 对象；不为 204 增加新的 Store 状态或特殊处理。
- GET：继续由现有准入逻辑判断；200/203 在满足既有准入与其他缓存条件时可进入写入流程。
- D14/D15 状态不变；若 v1 最终需要缓存 204，必须另行排期实现。

### 3.6 durability 映射（已冻结，D53）

`Config.Durability` 映射按 D53 执行：

| Config.Durability | Store 模式 | 含义 |
| --- | --- | --- |
| `none` | `durabilityNone` | 只保证 rename 可见性 |
| `meta`（默认） | `durabilitySync` | 使用 T4 完整同步流程，保证不弱于配置要求 |
| `full` | `durabilitySync` | Body、metadata 及父目录 fsync |

- `meta` 可能执行比最低要求更强的同步；这是有意保守，避免配置承诺高于实际保证。
- 不在 T5 扩展 T4 durability 实现；将来有性能证据再拆分 metadata-only 与 full。

### 3.7 错误隔离与容量

- Store 写失败/超限/容量不足/关闭：**只影响缓存**，客户端响应完整转发（Nginx/Varnish 证据见 `project-implementation-audit.md` §5.2）。
- 客户端断开：`Close` 早于 EOF → abort，不提交。
- 在途写入计入 `reserved`，提交后转 `usage`（T4e 账本）。
- 不启动后台 goroutine，不 `io.ReadAll`，内存不随 Body 增长（固定 32 KiB 缓冲）。

## 4. 文件与 TDD 步骤

1. **先写失败测试**（见 `t5-test-matrix.md`），至少覆盖：EOF 提交、客户端中断不提交、读错不提交、长度不符不提交、超 `max_object_size` 不缓存但完整转发、Store 写失败仍完整转发、容量不足不写、Trailer 出现不提交、HEAD/204 不写、generation 变化回滚、`-race`。
2. 新增 `cache/store_stream.go`：`beginStream`/`Write`/`finish`/`abort`。
3. 新增 `cache/tee.go`：`teeBody` io.ReadCloser。
4. 修改 `cache/engine.go`：在既有 pipeline 后接入写路径（最小改动，保持 header/status/body 不变）。
5. 更新 scope guard：允许 Engine 的 MISS 写路径；仍禁止 HIT/lookup/singleflight 符号（`TestT4ANoHITMISSWiring` 调整范围，保留 HIT 禁入）。
6. `gofmt`、组装、`go test`/`-race`/`vet`/`cover`、`verify.sh`、`check-decisions.sh`、`file-size`、`git diff --check`。

## 5. 完成条件

- 单请求 GET MISS 在真实/`fakeOrigin` 下边转发边写，EOF 后原子提交；重启可恢复到 T4 索引。
- **缓存写入失败不影响客户端响应**：磁盘写失败、容量不足、超限、缓存侧取消均不得截断或替换 origin Body。
- **只有完整读到 EOF 才提交**：客户端提前关闭、origin 读错、长度不符、Trailer 复查失败均 abort。
- **不提前提交**：Body 长度校验与 Trailer 检查完成后才调用 T4 提交原语。
- **不改变响应语义**：Status、Header、Content-Length、Body 内容不变。
- 无 HIT、无 lookup、无 singleflight、无 304/stale；HEAD/204 不写（D53）。
- `go test -count=1 ./cache/...`、`-race`、`vet`、`cover`（≥70%）、`verify.sh`、`check-decisions.sh`、`file-size`、`git diff --check` 全部通过。
- 交付阶段报告（HEAD、文件、命令、结果、已知限制）后停止，等待验收。

### 5.1 实现结果（2026-12-12，已验收）

- 新增 `cache/store_stream.go`（`beginStream`/`Write`/`finish`/`abort`，缓存侧错误吞掉）、`cache/store_staged.go`（`publishStagedBody`）、`cache/tee.go`（`teeBody`）、`cache/t5_test.go` + `cache/t5_edge_test.go`。
- 修改 `cache/engine.go`：`store` seam、`attachStore`、`maybeTee`、`storeDurability`（`none→none`、`meta/full→sync`）、`applyAbsoluteFreshness`。
- 修改 `cache/store_scope_test.go`：T5 允许 MISS 写路径，仍禁止 `openObject`/`lookupObject`/`serveHit`/`flightGroup`/`singleflight`。
- 独立 review：无 High；已修正三项：流式 ENOSPC/EDQUOT 现在调用 `recordPublishErrorLocked`（T5-008）、panic 时 abort 已开始的流（避免租约泄漏）、`FreshUntil` 改为基于 `Now`。
- **已知限制**：`New` 不创建 Store；需单独的进程生命周期（open/recover/shutdown）接入后，真实部署才会写入。T5 的写路径通过 `attachStore` 在测试和后续生命周期中驱动。提交（fsync/rename）在最后一次 `Read` 内同步完成，慢盘会推迟该次读返回；这是“边转发边写”的已接受取舍，不改变返回的字节或错误。
- 验证：`go test`/`-race`/`vet`/`cover`（84.4%）、`verify.sh`、`check-decisions.sh`、`file-size`（仅 2 个既有 warning）、`git diff --check` 均通过。
- **后续集成任务（不属 T5，需单独授权）**：Store 生产生命周期——`New`/orchestrator 创建 layout 与 limits、执行 `recover`、Ready 前不服务、SIGTERM 时 `shutdown` 有界排空与临时文件清理、失败时 passthrough 验证；可能涉及补丁 0005。

## 6. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-12 | 初版 T5 设计冻结包：单请求 MISS 推送式流写入、Engine 最小接线、EOF/Trailer/长度校验、错误隔离；附 2026.12.0 D42a 复验；待维护者确认 durability 与 HEAD/204 语义后进入实现。 |
| 2026-12-12 | 维护者批准并冻结（D53）：`none→none`、`meta/full→sync`；HEAD/204 不写；状态改为已冻结。仅文档，不写生产代码。 |
