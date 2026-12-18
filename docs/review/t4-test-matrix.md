# T4 测试矩阵（已冻结，未执行）

- 状态：**已冻结（2026-12-12，D52）；T4a–T4f 已执行并通过（2026-12-12）。** 本文件只描述 T4a–T4f 实现阶段应补充的测试，不代表 T4f 已经实现或通过。
- 范围：T4 存储层（T4a–T4f）。**不包含** T5–T14 的 HTTP 准入、304、stale、后台刷新、singleflight、Admin、指标测试。
- 设计基线：`cf55a72` + D52；构建基线：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。
- 关联：实施计划 `docs/review/t4-implementation-plan.md`；决策 `docs/decisions.md` D51/D52。

> T4-040、T4-045、T4-046 是 scope guard：它们验证 T4 阶段**不得**提前解决 T5 的 Trailer 语义、不得接线 Engine、不得开放 HIT/MISS。

## 1. 测试用例

| ID | 测试领域 | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- | --- |
| T4-001 | Schema | 磁盘 schema v1 | 正确识别 | P0 |
| T4-002 | Schema | 不兼容 schema | 隔离/清理，不崩溃 | P0 |
| T4-003 | Identity | Base Key v2 | 按 D50 身份规则计算 | P0 |
| T4-004 | Identity | Base Key v1 对象 | 不可被 v2 读取 | P0 |
| T4-005 | Layout | hash 路径分片 | 不暴露原始 URL/Query | P0 |
| T4-006 | Layout | 临时文件 | 与目标位于同一文件系统 | P0 |
| T4-007 | Atomic | Body 临时写入中断 | 不注册对象 | P0 |
| T4-008 | Atomic | Body rename 后中断 | 恢复识别孤儿 | P0 |
| T4-009 | Atomic | metadata 写入中断 | 不注册半成品 | P0 |
| T4-010 | Atomic | metadata rename 后中断 | 校验 Body/metadata 配对 | P0 |
| T4-011 | Atomic | 目录 fsync 失败（sync 模式） | 按 durability 策略失败关闭 | P0 |
| T4-012 | Atomic | 磁盘满 | 不损坏旧 generation | P0 |
| T4-013 | Integrity | Body 长度不符 | 不注册索引 | P0 |
| T4-014 | Integrity | SHA-256 不符 | 不注册索引 | P0 |
| T4-015 | Integrity | metadata JSON 损坏 | 隔离，不崩溃 | P0 |
| T4-016 | Integrity | generation 不匹配 | 不注册索引 | P0 |
| T4-017 | Recovery | 孤儿 Body | 安全清理 | P0 |
| T4-018 | Recovery | 缺失 Body 的 metadata | 删除或隔离 | P0 |
| T4-019 | Recovery | 临时文件残留 | 不作为有效对象 | P0 |
| T4-020 | Recovery | 旧 generation | 按引用关系清理 | P0 |
| T4-021 | Recovery | stale 对象 | 恢复为 stale | P0 |
| T4-022 | Index | 启动扫描 | 重建一致索引 | P0 |
| T4-023 | Index | 重复扫描 | 结果幂等 | P1 |
| T4-024 | Index | 并发索引更新 | 无数据竞争 | P0 |
| T4-025 | Lease | 并发读取与淘汰 | 活跃读取不受破坏 | P0 |
| T4-026 | Lease | 同身份并发写入 | 单一提交者 | P0 |
| T4-027 | Lease | Close 重复调用 | 安全释放一次 | P0 |
| T4-028 | Lease | 读取异常 | 租约最终释放 | P0 |
| T4-029 | Eviction | 失效对象优先 | 按规则淘汰 | P1 |
| T4-030 | Eviction | Keep 超限 | 先于 LRU 淘汰 | P1 |
| T4-031 | Eviction | LRU | 最久未访问对象优先 | P1 |
| T4-032 | Eviction | trash 删除失败 | 可重试，不重新暴露对象 | P0 |
| T4-033 | Capacity | max_object_size | 超限对象不提交 | P0 |
| T4-034 | Capacity | max_size | 容量最终回到预算 | P1 |
| T4-035 | Capacity | inode exhaustion | 停止写入，Tunnel 继续 | P0 |
| T4-036 | Admission | notAdmissible | 存储层拒绝 | P0 |
| T4-037 | Admission | undecidable | 存储层拒绝 | P0 |
| T4-038 | Admission | candidate | 不自动等同提交许可 | P0 |
| T4-039 | Admission | no-cache/stale | 不自动成为可服务对象 | P0 |
| T4-040 | Trailer | 空 Trailer map 差异 | 保留 T3a/T3c 阻断条件；T4 不裁决 | P0 |
| T4-041 | Variant | 多 Variant 独立 metadata/body 路径 | 与 `baseHash||variantHash` 一一对应；不读取 v1 | P0 |
| T4-042 | Dependency | 禁止的 KV 引擎 | 不引入 bbolt/Badger/Pebble/Redis | P0 |
| T4-043 | Concurrency | 并发读写/淘汰 | race detector 通过 | P0 |
| T4-044 | Regression | Tunnel passthrough | 与 T3d 行为一致 | P0 |
| T4-045 | Scope | Engine 接线 | T4 阶段不得发生 | P0 |
| T4-046 | Scope | HIT/MISS/singleflight | T4 阶段不得发生 | P0 |
| T4-047 | Recovery | cache root 只读/不可用 | 禁用缓存并记录错误，Tunnel 继续（LIFE-002） | P0 |
| T4-048 | Lifecycle | 优雅关闭：停止新任务、有界等待写入、清理临时文件 | 有界退出，重启无半成品命中（LIFE-003） | P0 |
| T4-049 | Atomic | 临时写入期间取消/中断 | 中止且不注册对象（STORE-002 取消） | P0 |
| T4-050 | Headers | 持久化 metadata/回放不含 hop-by-hop 头 | 不存储/重放连接专属字段（HTTP-004） | P0 |
| T4-051 | Recovery | last access time 持久化与恢复 | STORE-004 访问时间可恢复；损坏时有 mtime 回退 | P0 |
| T4-052 | Layout | 按需 hash 校验与目录规模边界 | 大规模目录可扫描、按需校验（STORE-001/004） | P1 |
| T4-053 | Config | `MinFreeBytes` 默认/非法值 | 默认 `0` 不启用；负数按 D55 禁用 Cache + Warn（CFG-005 错误） | P0 |
| T4-054 | Capacity | `MinFreeBytes > 0` 且空间充足 | 正常允许写入 | P0 |
| T4-055 | Capacity | `MinFreeBytes = 0` | 不执行主动剩余空间检查 | P0 |
| T4-056 | Capacity | 可用空间低于阈值 | 拒绝新写入，不发布对象 | P0 |
| T4-057 | Capacity | 可用空间恢复 | `maintain` 后允许写入 | P0 |
| T4-058 | Capacity | 并发预留 + 主动阈值 | 预留后不突破预算/阈值 | P0 |
| T4-059 | Capacity | `Statfs` 检查失败 | 拒绝本次写入，不发布半成品 | P0 |
| T4-060 | Capacity | 所有拒写场景 | 已有对象读取不受影响 | P0 |
| T4-061 | Capacity | `ENOSPC`/`EDQUOT` | 停止新写入，`maintain` 可恢复 | P0 |
| T4-062 | Capacity | `EMFILE` | 仅当前操作失败，不永久停止写入 | P0 |
| T4-063 | Capacity | `ENOSPC` 恢复 | 清理后空间/阈值满足才恢复；否则保持不可写 | P0 |
| T4-064 | Capacity | `EDQUOT` 恢复（探测成功） | 临时写探测成功且探测文件清理成功才恢复 | P0 |
| T4-065 | Capacity | `EDQUOT` 探测失败 | 保持不可写 | P0 |
| T4-066 | Capacity | 探测文件清理失败 | 不得视为探测成功，保持不可写 | P0 |
| T4-067 | Capacity | `Statfs` 看似充足但配额未恢复 | 不得仅凭 `Statfs` 恢复 `EDQUOT` | P0 |
| T4-068 | Capacity | 恢复后实际写入失败 | 回滚并重新进入不可写状态 | P0 |
| T4-069 | Capacity | 极小 `MaxSize` 下的 metadata 记账 | 实际 metadata 字节数计入 usage；不得用固定预留代替 | P0 |
| T4-070 | Capacity | 极小 `MaxSize` 下 metadata 溢出 | 预算不足时写前拒绝（`errCapacityExceeded`），无 metadata/Body 文件 | P0 |
| T4-071 | Capacity | 提交后总用量 | usage 永不超过 `MaxSize`，无法容纳时不淘汰刚提交对象而应拒绝 | P0 |
| T4-072 | Capacity | 并发提交与 metadata 预算 | 并发提交不能因关闭预留而突破 `MaxSize` | P0 |

## 2. T4a–T4f 覆盖映射

| 子阶段 | 主要测试 | 说明 |
| --- | --- | --- |
| T4a | T4-001..006、T4-033、T4-036..039、T4-041、T4-042、T4-045、T4-046 | 已执行并通过（2026-12-12）：身份、schema、布局、metadata allowlist、scope guard |
| T4b | T4-007..012、T4-049 | 已执行并通过（2026-12-12）：临时文件、rename、none/sync、失败回滚、取消 |
| T4c | T4-013..023、T4-047、T4-051、T4-052 | 已执行并通过（2026-12-12）：完整性、启动扫描、索引重建、恢复、私有目录/符号链接/清理失败/深度限制。维护者已批准启动期 SHA-256 校验；惰性按需校验不作为 v1 要求 |
| T4d | T4-024..028、T4-043 | 已执行并通过（2026-12-12）：写租约/generation fencing、读引用、Double Close、读错误释放、Open/Evict 与 Invalidate/Commit 交错、并发索引与读写 race |
| T4e | T4-029..035、T4-053..072 | 已执行并通过（2026-12-12）：账本、Keep/LRU、trash/重试、MinFreeBytes、ENOSPC/EDQUOT/EMFILE 恢复、metadata 预留上界 |
| T4f | T4-040、T4-043、T4-044、T4-048、T4-050 | 已执行并通过（2026-12-12）：`store_crash_test.go` 崩溃点→磁盘残留→重启恢复矩阵、旧 generation 保留、恢复失败禁用、并发+恢复 race；`store_lifecycle_test.go` shutdown 有界排空/临时文件清理/重启；`store_t4f_scope_test.go` hop-by-hop 与 Trailer scope guard；T4-044 由既有 T3d passthrough 回归证明 |

一个测试可以覆盖多个子阶段；上表是主要归属，不表示排他。

## 3. 崩溃注入点

至少在以下位置注入进程中断：

1. Body 临时文件创建后；
2. Body 写入过程中；
3. Body 写入完成但尚未 fsync（sync 模式）；
4. Body fsync 后（sync 模式）；
5. Body rename 后；
6. metadata 临时文件创建后；
7. metadata 写入过程中；
8. metadata fsync 后（sync 模式）；
9. metadata rename 后；
10. 索引更新前；
11. 索引更新后；
12. 旧 generation 清理前；
13. trash rename 后；
14. trash 删除过程中。

每个注入点都要验证：

- 重启后不会将半成品注册为有效对象；
- 旧 generation 不会被提前删除；
- Body 与 metadata 不会错误配对；
- 恢复过程可以重复执行；
- 恢复失败时缓存禁用但 Tunnel 继续。

## 4. 测试执行门禁（T4 实现阶段）

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
./scripts/check-decisions.sh
git diff --check
```

> 上述命令属于 T4 实现阶段的测试计划，本文件编写期间没有执行这些测试。
