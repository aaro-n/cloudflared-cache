# T6 测试矩阵（HIT + MISS singleflight，待冻结）

- 状态：**已冻结（D54，2026-12-12）；已实现（2026-12-12）并验收（`Accepted`，独立复审 2026-12-17；P3 留档）。**
- 范围：GET 的 HIT 回放与同对象 MISS singleflight。**不含** 304/再验证、stale/grace、失效、Range/206、HEAD 命中、X-Cache/指标/Admin、新配置字段。
- 设计基线：`cf55a72` + D50/D51/D52/D53/D54；上游 `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。
- 对应计划：`docs/review/t6-implementation-plan.md`。

## 1. HIT 路径

| ID | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- |
| T6-001 | 相同 GET 第二次请求 | 命中；origin 总调用一次；Body 逐字节一致 | P0 |
| T6-002 | HIT 响应头 | 设置 `Content-Length` 头且 `resp.ContentLength` = 存储长度 | P0 |
| T6-003 | HIT 响应头过滤 | 回放允许列表端到端头；无 hop-by-hop/Proxy-*/动态 Connection 点名/Set-Cookie | P0 |
| T6-004 | HIT 的 `Age` | 按 §7 重算：`OriginAge + (now-ResponseTime)`，饱和 2^31；不复用存储值；单整数 | P0 |
| T6-005 | CE 可服务性 | 存储 `Content-Encoding` 不被请求 AE 接受（含 `q=0`/未知）→ 不 HIT，转 MISS | P0 |
| T6-006 | 过期对象 | `now >= FreshUntil` → 不服务；回源；读路径不删除对象 | P0 |
| T6-007 | `no-cache`/revalidate 对象 | 不无验证 HIT；回源（T6 不发 304） | P0 |
| T6-008 | stale+grace 对象 | T6 不服务 stale；回源 | P0 |
| T6-009 | 203 对象 | HIT 返回 203，头/Body 正确 | P1 |
| T6-010 | HIT Body 读引用释放 | 正常读到 EOF、提前 Close（未到 EOF）、双重 Close 均释放一次；Evict 随后可删除 | P0 |
| T6-011 | Body 中途读错误（注入） | 短读；读引用释放；有日志；不 panic | P1 |
| T6-012 | lookup 与 open 之间被失效（竞态注入） | 视为 MISS 回源；不发出半截 HIT 头；不 panic | P0 |
| T6-013 | Store 未就绪/关闭 | 不 HIT，passthrough | P0 |
| T6-014 | 重启后命中 | 提交对象经 recover 后可 HIT | P0 |
| T6-015 | 客户端条件请求（If-None-Match/If-Modified-Since） | 不做 HIT，直接回源 | P0 |
| T6-016 | POST/PUT/DELETE | 从不读缓存（不调用 lookup） | P0 |
| T6-017 | HEAD（按 F2） | 不读不写缓存，直接回源 | P0 |

## 2. 变体隔离

| ID | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- |
| T6-020 | 不同 AE 变体 | AE=gzip 不命中 AE=br 对象；各自独立查找/flight | P0 |
| T6-021 | 空/缺省/非法 AE | 不查找（无对应对象）；passthrough | P0 |
| T6-022 | 非 AE Vary / `Vary:*` / 非法 Vary | 无可命中对象（T5 未存储）；不误命中 | P0 |

## 3. MISS singleflight

| ID | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- |
| T6-030 | 100 并发同 `objectIdentity` MISS（可缓存 200） | origin 恰一次；全部响应 Body 一致 | P0 |
| T6-031 | 并发同对象，仅一个 leader 提交 | 只一次写入（租约）；等待者 leader 提交后 HIT | P0 |
| T6-032 | leader origin 错误 | 等待者醒来各自回源；无死锁；不共享错误 Body | P0 |
| T6-033 | leader 返回不可缓存响应 | 等待者不共享该结果；各自回源 | P0 |
| T6-034 | 等待者取消 | 取消只结束自身；leader 不受影响并提交 | P0 |
| T6-035 | 等待者超上限 | 超出者 bypass 直接回源；不返回 503 | P0 |
| T6-036 | 不同变体并发 | 各自 flight，互不阻塞 | P1 |
| T6-037 | 身份相关请求（Cookie/Auth/Signature/no-store） | T2 旁路；不入 flight、不 HIT | P0 |
| T6-038 | leader 提交与并发 invalidate 交错 | 提交成功或被 fencing 回滚；invalidate 后不产生 stale HIT | P0 |

## 4. 正确性与隔离

| ID | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- |
| T6-040 | HIT 不修改存储 | 服务不改 metadata/索引；不改 origin 对象 | P0 |
| T6-041 | 缓存侧错误 | open/lease/合成失败 → 完整 origin 响应；语义不变 | P0 |
| T6-042 | 并发 HIT/MISS/invalidate（`-race`） | 无数据竞争；无死锁 | P0 |
| T6-043 | HIT 响应隐私 | 回放头不含 Cookie/Authorization/源站内部字段（仅允许列表） | P0 |

## 5. 范围守卫

| ID | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- |
| T6-050 | 越界符号守卫 | 存在 HIT/lookup/serveHit/flightGroup；不存在 `revalidate`/`serveStale`/`probe`/`admin`/`metrics` 接线 | P0 |
| T6-051 | 配置面 | 无新增配置字段；等待者上限为内部常量 | P1 |
| T6-052 | 协议边界 | 无 304 生成、无 stale 服务、无 X-Cache 头、无 Range/206 | P0 |

## 6. 验收条件对应

### 6.1 D54 三个实现边界

| 边界 | 验收说明 | 测试 |
| --- | --- | --- |
| HIT 必须复用请求准入 | 仅当 `decision.eligible` 才 lookup/serve；Cookie/Authorization/Signature/no-store/方法/Range/条件请求均不 HIT | T6-015、T6-016、T6-017、T6-037 |
| 读取必释放 T4 读引用 | 正常 EOF、提前 Close、读错误均释放；Evict/Invalidate 不被 HIT 阻塞 | T6-010、T6-011、T6-042 |
| singleflight 不承担正确性 | 等待者必须自行 lookup/回源，不得复用 leader Body；leader 失败/未提交/被取消均不影响正确性 | T6-030、T6-031、T6-032、T6-033、T6-034、T6-035 |

### 6.2 需求验收

| 验收条件 | 测试 |
| --- | --- |
| 第二次请求 HIT 且不调 origin | T6-001、T6-014、T6-030 |
| 100 并发同 Key 只回源一次 | T6-030、T6-031 |
| 等待者取消/上限/leader 失败/不可缓存 | T6-032、T6-033、T6-034、T6-035 |
| 无身份隔离绕过 | T6-037、T6-043 |
| 变体隔离 | T6-020、T6-021、T6-022 |
| HIT 头/CL/Age 正确 | T6-002、T6-003、T6-004 |
| 只服务新鲜对象 | T6-006、T6-007、T6-008 |
| 不越界 T7/T8/T9/T10 | T6-050、T6-051、T6-052 |
| 缓存失败不影响客户端 | T6-011、T6-013、T6-041 |

## 7. 覆盖映射

| 子阶段 | 主要测试 |
| --- | --- |
| T6 HIT + MISS singleflight | T6-001..052（实现于 `cache/t6_test.go`、`cache/t6_unit_test.go`、`cache/t6_edge_test.go`、`cache/t6_matrix_test.go`） |

- T6-034（等待者取消不影响 leader）由 `cache/t6_edge_test.go` 的 `TestT6WaiterCancelDoesNotCancelLeader` 确定性覆盖（channel 屏障，无 Sleep）；读错/双重 Close/fencing 由 T4d/T4f 既有测试覆盖。

### 7.1 2026-12-17 矩阵复核补测

新增 `cache/t6_matrix_test.go`（不新增上游测试文件）：`TestT6HitHeaderFilteringEndToEnd`（T6-003）、`TestT6StaleGraceObjectIsNotServed`（T6-008）、`TestT6NonAuthoritativeHit`（T6-009）、`TestT6HitDoubleCloseReleasesReadRef`（T6-010）、`TestT6RequestInvalidatedBetweenPeekAndOpenFallsBackToOrigin`（T6-012，内部 `hitPeekHook` 注入）、`TestT6StoreNotReadyOrClosedBypassesHit`（T6-013）、`TestT6LeaderOriginErrorWakesWaiterToOwnOrigin`（T6-032）、`TestT6LeaderUncacheableResponseWakesWaiterToOwnOrigin`（T6-033）、`TestT6DifferentVariantsConcurrentFlights`（T6-036）、`TestT6HitDoesNotModifyPersistedObject`（T6-040，断言持久化 metadata/body 字节不变）、`TestT6ConcurrentHitMissInvalidate`（T6-042 `-race`）、`TestT6ConfigSurfaceHasNoFlightFields`（T6-051 内部常量与 Config 字段守卫）、`TestT6LeaderPanicReleasesFlightAndWakesWaiter`（leader panic 完成通知恰好一次、等待者不被阻塞）。

其余条目覆盖证据：T6-004 饱和度未单独断言（本次不扩大范围）；T6-005 由 `TestT6CeAcceptable` + `TestT6NoCacheObjectIsNotServedWithoutValidation`/serveHit 服务性逻辑间接覆盖；T6-006 读路径不删除由过期 MISS 测试与读路径无删除逻辑保证；T6-011 短读日志由 `TestF8ShortReadInvalidationLogsStaticReason` 覆盖；T6-015 四类条件头由 `TestT7ClientConditionalRequestsFullyBypass` 与 `TestT6ClientConditionalBypassesHit` 覆盖；T6-016 仅 POST 直接测，PUT/DELETE 与 HEAD 共用方法旁路守卫（T6-017 已测 HEAD）；T6-037/T6-043 由 T2 policy 与 T3c/T7 隐私断言间接覆盖。T6-052 的“无 304 生成”已被 T7 取代，当前 `store_scope_test.go` 要求 `revalidate` 且仍禁止 T8 未来符号；矩阵原文作为 T6 历史范围保留。

## 8. 验收命令

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
```

外加 `./scripts/verify.sh 2026.12.0`、`./scripts/check-decisions.sh`、`go run ./scripts/filesize/main.go`、`git diff --check`。
