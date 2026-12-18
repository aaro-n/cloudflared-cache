# T4 存储、索引与租约实施计划（设计已冻结）

- 状态：**设计已冻结（2026-12-12，D52）；T4a–T4f 已实现（2026-12-12）。**
- 设计基线：`cf55a72` + D52；当前构建基线为 D51：cloudflared `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。
- 范围：T4a–T4f 的存储层设计与实施分解。
- 关联：测试矩阵 `docs/review/t4-test-matrix.md`；决策 `docs/decisions.md` D50/D51/D52；架构 `docs/architecture.md` §8；需求 `docs/requirements.md` STORE-001..004。
- 决策依赖：D50 `Accepted`；D51 `Accepted`；D52 `Accepted`；PD-01 `accepted`（B：AE-only）。
- 边界：本文件冻结设计；T4a–T4f 已实现。Engine 接线、HIT/MISS、T5+ 仍需单独授权。

## 0. 冻结结论与边界

### 0.1 已关闭的 T4 前置问题

| ID | 原问题 | 关闭方式 |
| --- | --- | --- |
| R-01 | Variant 元数据路径与对象键不一致 | D52：每个 Variant 独立 metadata + variant-aware Body 路径；`variantHashVersion=v2` |
| R-02 | durability/目录 fsync 平台语义 | D52：默认 `none`，可选 `sync`；只承诺 Linux，Windows 禁用缓存 |
| R-04 | 元数据敏感字段与隐私 | D52：metadata allowlist；不存原始 URL/Path/Query/请求头/Cookie/Authorization/原始 AE |
| PD-11 | 缓存关闭窗口恢复 | D52 冻结 T4 最小恢复规则：Recover 完成前不 Ready；损坏/不配对/临时/孤儿不注册；失败禁用缓存并 passthrough。RCP-03 的关闭窗口清理策略仍待生命周期阶段，不阻断 T4a–T4e |
| PD-18 | 平台范围 | D52：v1 只承诺 Linux（含 WSL2 ext4） |
| R-07 | PD-01/02/12/17 未决 | PD-01 已 Accepted B；PD-02/12/17 不属于 T4 阻断项。T4 只预留 `Content-Encoding` 表示字段 |

### 0.2 仍然不属于 T4 的事项

| 项 | 归属 |
| --- | --- |
| PD-02 CE 支持集合 | T5/T6 前决定；T4 只存表示字段 |
| PD-12 qualified private | 后续 HTTP 准入 |
| PD-17 Date 细节 | 后续 HTTP Freshness |
| PD-05 请求 `no-store` | T5 写路径 |
| PD-19 负缓存 | 后续需求/协议阶段 |
| T4-040 空 Trailer 差异 | **T5** 最终提交阻断，不是 T4 阻断 |
| Engine 接线、HIT/MISS、singleflight | T5/T6，禁止在 T4 发生 |

### 0.3 T4 正确性不变量

1. 临时文件永不成为有效对象。
2. 索引只在 Body/metadata 配对、长度、SHA-256、generation 校验通过后注册。
3. 崩溃允许丢对象，不允许命中半成品。
4. 读取中的文件在租约归零前不得被淘汰/删除。
5. 存储错误不得导致 Tunnel 请求失败；恢复失败按 LIFE-002 禁用缓存并 passthrough。
6. T3a/T3b/T3c 的拒绝结果不得被存储层放宽。

### 0.4 2026-12-12 维护者确认（T4c 验收）

- 启动恢复对通过结构检查的候选 Body 执行长度与 SHA-256 校验，通过后才注册索引；惰性/首次读取校验不作为 v1 要求。只有真实性能证据表明启动成本过高时才调整。
- 清理分为两类：临时文件、孤儿 Body、缺 Body metadata、旧 generation 等必需清理失败时保持 Store 未 Ready；trash 清理为尽力而为，删除失败不阻断恢复，重试与淘汰语义归 T4e。
- 进程只对新建目录应用 `0700`，不自动修正既有目录；目录权限要求已写入 `docs/operations.md` §6，Store 初始化时需继续遵守。

### 0.5 2026-12-12 T4d 实现约定

- 写入租约按 `baseKey||variantHash` 排他，获取失败立即返回 busy；不排队、不合并请求，不引入 singleflight。
- 每 key 维护单调 generation 计数；提交前与发布后都校验 fence。失效/淘汰推进 fence，旧提交必须回滚文件，不得覆盖或删除更新对象。
- 读引用按 generation 计数；`Open` 在查找同一临界区先增引用再打开文件，`Close`/EOF/读错误只释放一次；替换或失效时引用归零后才删除 Body。
- `invalidate` 与 `evict` 在 T4d 共用同一机制（T4e 再加策略与 trash/重试）；元数据在 `s.mu` 内移除，避免与提交的元数据 rename 交错。
- `recover` 串行化；存在活跃读写租约时返回 busy，不清空租约状态。

## 1. 目标与非目标

### 1.1 目标

T4 定义缓存存储层的持久化对象模型、索引生命周期、读写租约、容量管理、崩溃恢复和错误隔离机制。

### 1.2 非目标

本阶段不实现：

- Engine 存储接线。
- HIT/MISS 路径。
- T5 Body tee、EOF 验证和完整对象提交。
- T6 singleflight 或请求合并。
- T7 条件请求和再验证。
- T9 主动探测。
- 外部 KV 数据库或第三方索引引擎（bbolt/Badger/Pebble/Redis 等，D4 禁止）。

## 2. 版本与对象身份

### 2.1 三个独立版本空间

- `<root>/v1/`：磁盘存储 schema 版本。
- Base Key `baseKeyVersion = "v2"`：D50 的缓存身份算法版本。
- Variant `variantHashVersion = "v2"`：D52 的 AE-only 变体身份版本。

三者不得共用版本判断、迁移逻辑或兼容性判断。旧 `variantHashVersion=v1` 对象不读取、不迁移；启动时隔离或清理。

### 2.2 Base Key 身份（沿用 D50）

- 固定 `keySchemeToken = "https"`；
- 固定 `keyDefaultPort = "443"`；
- Base Key version 为 `v2`；
- 不从 `X-Forwarded-Proto` 生成存储身份；
- 不重新引入请求协议分区。

对象文件名只使用经过验证的 hash，不使用原始 URL、Path 或 Query。

## 3. 磁盘布局与元数据

### 3.1 布局（D52）

```text
<root>/v1/
  meta/<k0:2>/<k2:4>/<baseHash>/<variantHash>.json
  bodies/<k0:2>/<k2:4>/<baseHash>/<variantHash>/<generation>.body
  tmp/<random>.body
  tmp/<random>.meta
  trash/<random>
```

- 每个 Variant 独立元数据与独立 Body 路径。
- 临时文件与最终文件位于同一文件系统。
- 不做跨 Key 内容去重。
- 路径只使用 hash，不暴露原始 URL/Path/Query。

### 3.2 Metadata allowlist（D52）

允许字段：

- disk schema version；
- base key version / base key hash；
- variant hash / variant hash version；
- generation / revision；
- HTTP status；
- 允许持久化的响应头（明确 allowlist）；
- body length；body SHA-256；
- Content-Encoding；
- ETag、Last-Modified；
- freshness 所需时间信息（request/response/origin date/origin age/fresh/grace/keep）；
- last access snapshot。

禁止字段：

- 原始 URL、Path、Query；
- Cookie、Authorization、Signature、token；
- 完整请求头；
- 原始 `Accept-Encoding`；
- 未在 allowlist 中的响应头。

last access 以内存索引为主；metadata 只在提交/淘汰/优雅关闭等有界时机写快照，不为每次读取改写 metadata。恢复缺失/损坏时回退到 metadata mtime。

## 4. 存储状态与准入边界

存储层必须区分：

1. 对象文件存在；
2. 对象元数据完整；
3. 对象索引可见；
4. 对象通过完整性检查；
5. 对象具备未来服务资格。

这些状态不得合并为单一的 `exists` 判断。

T3a/T3b/T3c 的结果具有更高优先级：

- `notAdmissible`：不得存储；
- `undecidable`：不得存储；
- `candidate`：仅表示内部候选，不表示允许提交；
- freshness `stale` 或 `no-cache`：不得因此被转换为可直接服务对象。

`responsePipeline.cacheCandidate()` 不是 T5 的提交许可，也不是 HIT 条件。T5 必须在 Body EOF 后完成长度、哈希、Trailer 和其他完整性检查，之后才可以请求存储层执行最终提交。

## 5. 原子提交与 durability

### 5.1 提交顺序（D52）

1. 写 Body 临时文件，流式计算大小/SHA-256；
2. 超过 `max_object_size` → 中止并删除临时文件；
3. 按 durability 模式决定是否 `fsync` Body 临时文件；
4. rename Body 到最终 generation 路径；
5. 写元数据临时文件；按 durability 模式决定是否 `fsync`；
6. rename 元数据到最终 `<variantHash>.json`；
7. 校验 generation、长度、SHA-256 配对通过后注册索引；
8. 旧 generation Body 在引用归零后删除。

### 5.2 Durability 模式（D52）

- `none`（默认）：只保证同一文件系统内 rename 的可见性原子；**不承诺断电后的文件持久性**；启动必须校验配对、长度和 SHA-256。
- `sync`：显式承担文件与父目录 `fsync` 的持久性保证。

不得把 `none` 描述成具备断电持久性。崩溃允许丢缓存对象，不允许命中半成品。

### 5.3 崩溃窗口

| 崩溃点 | 结果 | 恢复处理 |
| --- | --- | --- |
| Body 临时写入中断 | 无最终 Body，无 metadata | 删临时文件 |
| Body 已 rename，metadata 未 rename | 孤儿 Body | 启动删除孤儿 Body |
| metadata 临时写入中断 | 旧 metadata 完好；新 Body 成孤儿 | 保留旧对象，删孤儿 Body |
| 两个 rename 都已执行 | 可能都在/丢失其一 | 启动按长度/SHA-256/配对校验 |
| metadata 先于 Body（禁止） | metadata 指向缺失 Body | 不允许该顺序；出现即隔离/删除 metadata |

## 6. 索引与租约

### 6.1 内存索引

- 索引项：Base Key hash、Variant hash、generation、body size、last access、freshness/expiry、引用计数。
- 索引必须能够从磁盘对象恢复；索引不是权威持久化数据源。
- 磁盘元数据和 Body 的一致性校验必须先于索引注册。
- 分片是实现细节，不作为验收合同；先单 map，只有基准显示竞争时才分片。

### 6.2 读租约

- 打开 Body 时取得租约；
- 关闭 Body 时释放租约；
- 淘汰、替换和清理不得删除仍有有效读租约的 generation；
- Close 重复调用安全释放一次；
- 读取异常/提前退出必须最终释放租约；
- 进程退出时租约状态不影响重启恢复。

### 6.3 写租约

- 同一 `baseKey||variantHash` 同一时刻最多允许一个提交者。
- 写租约只用于提交排他，不代表 T6 请求合并。
- 不得借助写租约提前引入 singleflight 或等待同一 MISS 的请求复用上游响应。

## 7. 启动恢复

| 情况 | 预期处理 |
| --- | --- |
| Body 已提交、元数据不存在 | 识别并清理孤儿 Body |
| 元数据存在、Body 不存在 | 删除或隔离元数据 |
| Body 长度不匹配 | 不注册索引，隔离或清理 |
| Body hash 不匹配 | 不注册索引，隔离或清理 |
| 元数据 JSON 损坏 | 不崩溃，按恢复策略隔离 |
| schema/版本不兼容 | 隔离或清理，不猜测迁移 |
| 临时文件残留 | 不视为有效对象，按安全条件清理 |
| 旧 generation 存在 | 根据元数据引用关系和租约安全清理 |
| freshness 已过期 | 恢复为 `stale`，不得恢复成 `fresh` |
| last access 缺失/损坏 | 回退到 metadata mtime 并记录；不影响对象可用性判定 |

恢复失败时必须遵守 LIFE-002：默认禁用缓存并记录错误，Tunnel 继续运行，不允许半初始化状态。Store 在 Recover 完成前不 Ready。

## 8. 容量与淘汰

按现有架构顺序：

1. 清理失效对象；
2. 清理超过 Keep 的对象；
3. 再执行 LRU。

淘汰必须先从可见索引中移除对象，再等待读租约归零，之后移入 trash 并删除。

磁盘剩余空间低于配置阈值时停止写入，读取路径不因此被破坏。容量管理必须覆盖：`max_size`、`max_object_size`、并发提交预留空间、临时文件占用、trash 占用、inode 不足、磁盘写入失败、淘汰失败和重试。不得仅通过索引中的对象大小估算临时文件和 trash 所占空间。

## 9. T4 / T5 / T6 边界

| 阶段 | 职责 |
| --- | --- |
| T4 | 存储布局、索引、租约、容量、恢复、原子文件操作原语 |
| T5 | MISS Body tee、EOF 检查、Trailer 完成验证、最终提交 |
| T6 | HIT 读取、请求合并、singleflight |

T4 可以定义供 T5 使用的存储提交接口，但不得把 T3d 的 candidate 直接作为提交许可。T3a 与 T3c 对空 Trailer map 的判断差异必须继续保留为 T5 阻断条件，不得在 T4 自行裁决。

## 10. 实施拆分

| 子阶段 | 内容 | 完成条件 |
| --- | --- | --- |
| T4a | 对象身份、AE-only Vary 缩减（PD-01 B）、磁盘 schema、metadata allowlist、布局 | **已实现（2026-12-12）**：D52 布局落地；`variantHashVersion=v2`；identity/schema/layout 测试通过 |
| T4b | 临时文件、原子 rename、durability 与失败回滚 | **已实现（2026-12-12）**：none/sync 语义、body/metadata 原子发布、回滚与失败注入测试通过 |
| T4c | 内存索引、启动扫描和恢复 | **已实现（2026-12-12）**：扫描/配对/长度/SHA-256、孤儿与临时清理、索引重建、Ready 契约与失败禁用通过 |
| T4d | 读写租约与 generation 生命周期 | **已实现（2026-12-12）**：写租约/fencing、读引用、Double Close、Open/Evict 与 Invalidate/Commit 交错、并发 race 测试通过 |
| T4e | 容量预算、淘汰与 trash 清理 | **已实现（2026-12-12）**：账本、Keep/LRU、trash/重试、MinFreeBytes、ENOSPC/EDQUOT/EMFILE 恢复测试通过 |
| T4f | 崩溃注入、损坏对象和并发测试 | **已实现（2026-12-12）**：崩溃点→磁盘残留→重启恢复矩阵、旧 generation 保留、恢复失败禁用、并发+恢复 race、`shutdown` 有界排空与临时文件清理、hop-by-hop/Trailer scope guard |

### 10.1 T4f 实现摘要（崩溃注入与综合验证）

- 新增 `cache/store_lifecycle.go`：`store.shutdown(ctx)` 先拒绝新写入/打开，按 ctx 有界等待在途写入与删除排空，排空后清理 `tmp/` 并将 Store 置为未就绪；不重写 metadata（last access 仍回退 mtime，快照写入留给 T5）。`acquireWrite`/`openObject`/`removeObject` 在关闭期间返回 `errStoreClosed`。
- 新增 `cache/store_crash_test.go`：按 §3 崩溃点构造磁盘残留（临时 Body/metadata、孤儿 Body、缺 Body metadata、完整配对、旧 generation、trash），断言重启不注册半成品、控制对象不丢、恢复幂等、旧 generation 保留到新对象确认后。
- 新增 `cache/store_lifecycle_test.go`：排空在途写入后才完成、ctx 超时有界返回且写入回滚、临时文件清理、关闭后可重新恢复。
- 新增 `cache/store_t4f_scope_test.go`：metadata/回放不含 hop-by-hop（T4-050）；空/`nil` Trailer 与 HTTP/2 pending 交由 T5，T4 不载体 Trailer 决策（T4-040）。
- 覆盖：T4-040、T4-043、T4-044（既有 T3d passthrough 回归）、T4-048、T4-050；T4-044 由既有 `TestEngineT3dPassthroughEquivalence`/`TestT4ANoEngineStorageWiring` 证明（T4 不接线 Engine）。

每个子阶段均需独立审查和验证。T4 完成不等于 HIT 开放；T5/T6 仍需单独授权。

## 11. 测试门禁

必须覆盖（详见 `docs/review/t4-test-matrix.md`）：原子提交每一步崩溃注入、Body/metadata 配对不一致、metadata JSON 损坏、长度/SHA-256 不一致、schema/版本不兼容、磁盘满与 inode 不足、并发提交、读租约与淘汰竞争、Close 重复调用、临时文件清理、启动索引重建、stale 恢复、Base Key/variant 版本隔离、race detector、coverage、上游 patch boundary、Tunnel passthrough 回归。

T4 测试只在 T4a–T4f 范围内冻结；T5–T14 的 HTTP/304/stale/后台刷新测试留在各自阶段。

命令（在仓库根或 `.build/2026.12.0/`）：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
./scripts/check-decisions.sh
```

## 12. 回滚与安全边界

- T4 必须能在缓存目录不可用时禁用缓存，而不影响 Tunnel 代理。
- 不得在 schema 不兼容时静默覆盖旧对象。
- 不得在恢复失败时注册部分索引。
- 不得在 T4 阶段启用 Engine 存储读写。
- 本计划不授权任何 Go 源码、测试或上游补丁修改。

**最终门禁：T4 完成不等于允许 HIT/MISS；后续阶段仍需单独审查和授权。**

## 13. T4e 执行指令（容量、淘汰与 Trash；已实现）

- 状态：T4d 已验收（2026-12-12）；T4e 已实现（2026-12-12）；T4f 已实现并验收（2026-12-12，见 §10.1）。
- 实现：`store_capacity.go`、`store_evict.go`、`store_disk_linux.go`/`store_disk_other.go`；`store_lease.go` 提交预检/记账与 trash 删除；`store_reader.go` touch；`store_recover.go` 账本初始化与恢复隔离；`config.go`/`layer.go`/`yaml.go`/`env.go` 的 `MinFreeBytes`；测试覆盖 T4-029..068。
- 非目标：不重设 T4d 租约/fencing；不接 Engine；不开放 HIT/MISS；不做 T4f 崩溃注入全矩阵；不新增 HTTP 语义。

### 13.1 输入与复用

- D52 §8；测试矩阵 T4-029..035、T4-053..068（T4-032/T4-034 归 T4e）；配置 `Config.MaxSize`/`MaxObjectSize`/`MinFreeBytes` 及默认值。
- 复用 `store.mu`、`storeIndex`、`readRefs`/`pendingBodies`、`removeObject`、`publishedObject`、`store.now`。
- T4e 增加 `Config.MinFreeBytes` 的解析与校验；Store 仍只接收解析后的限额参数，不直接读取配置文件。生产值由 T5 从 Config 传入。

### 13.2 冻结实现约定

1. **配置、限额与账本**
   - `Config.MinFreeBytes int64`：单位 bytes，默认 `0`（不启用主动阈值），`< 0` 返回 CFG-005 错误，集成层按 D55 禁用 Cache + Warn。解析入口：`TUNNEL_CACHE_MIN_FREE_BYTES`、YAML `min_free_bytes`、`ConfigLayer` 与 legacy `yamlCache`；D43 字段同步测试必须覆盖；`docs/config-reference.md` 同步。
   - 增加 `storeLimits{MaxSize, MaxObjectSize, MinFreeBytes}` 与 `newStoreWithLimits`；`newStore` 保持无限额以兼容 T4a–T4d 测试。有效对象上限取 `limits.MaxObjectSize` 与 `commitObject` 参数的较小非零值。
   - `usage` = 索引 Body 长度 + metadata 文件大小 + trash 实测字节；`reserved` = 在途提交预留。`publishedObject` 增加 metadata 字节数。
   - recover 成功后重算 usage（metadata `stat` + trash 遍历；tmp 已被清理）。
   - commit 前 `reserve(effective + estimateMetadataLength)`：`effective` 为有效对象上限（`limits.MaxObjectSize` 与参数取较小非零值，仅在无限额组合下退回 `MaxSize`），`estimateMetadataLength` 用 `BodyLength=effective`、64 个 0 的 `BodySHA256` 序列化取 metadata 上界（实际 body ≤ effective，SHA-256 恒 64 字符），不再使用固定 8 KiB 预留；不足先 `enforceCapacity`，仍不足返回 `errCapacityExceeded` 且不写文件；成功后 reserved 转实际 usage；删除/trash 删除后扣减。提交后若 usage 超预算，再次 enforce；全部挂起无法立即释放时保持超预算，待 release/maintain 再试。
2. **淘汰顺序**
   - 先淘汰 `KeepUntil` 已到期对象；stale 但仍在 Keep 内的对象保留给 T7/T8，不提前淘汰。
   - 再按 LRU：`LastAccess` 升序，平局按 baseHash/variantHash。
   - `openObject` 成功时在索引中 touch `LastAccess`（仅内存，不写 metadata）。
3. **Trash 与重试**
   - `evict` 先从索引移除并推进 fence（复用 T4d），再把 Body rename 到 `trash/<baseHash>-<variantHash>-<generation>.trash`；有读引用时挂起，归零后 rename。
   - rename 成功后立即删除；删除失败进入内存重试队列，对象不得重新注册。
   - `maintain(ctx)` 执行容量 enforcement 与 trash 重试；无后台定时器，启动后/提交后/测试显式调用。
   - `invalidate` 保持直接删除；`evict` 走 trash。
4. **主动剩余空间检查（MinFreeBytes）**
   - 新增 `storeFS.freeBytes(path) (uint64, error)` seam；生产实现用 Linux `syscall.Statfs` 的 `Bavail * Bsize`；测试注入可控值。
   - `MinFreeBytes > 0` 时，在 `store.mu` 内的预留阶段检查：先取缓存根所在文件系统的可用空间；`reserved` 尚未落盘，需从可用空间中扣除；要求 `free >= MinFreeBytes + reserved + needed`（`reserved` 为本次之前的在途预留，`needed` 为本次请求）。
   - 空间低于阈值 → 返回 `errFreeSpaceLow`，不写文件、不改变 reserved；`Statfs` 失败 → 返回 `errDiskCheckFailed`，拒绝本次写入，不得绕过检查继续发布。
   - 每次写入都重新检查；不启动后台磁盘监控。
5. **资源错误分类与恢复**
   - `ENOSPC`：回滚本次文件，返回 `errStorageUnavailable`，置 `writable=false`；`maintain` 先完成淘汰/trash 清理，再重新检查 `Statfs` 可用空间与 `MinFreeBytes + reserved` 要求；满足后才恢复 `writable`。
   - `EDQUOT`：回滚本次文件，返回 `errStorageUnavailable`，置 `writable=false`；不能仅凭 `Statfs` 恢复。`maintain` 必须在缓存目录执行受控的临时写入探测，验证配额是否允许写入；探测失败继续保持不可写，成功后才恢复 `writable`。
   - 探测文件必须在同一文件系统创建并删除；删除失败不得视为探测成功，继续不可写。
   - `writable=true` 只表示允许重新尝试写入，不保证后续提交一定成功；实际写入再次遇到 `ENOSPC`/`EDQUOT` 时仍须回滚并重新置 `writable=false`。
   - `EMFILE`（及可选的 `ENFILE`）：仅当前操作失败，不置 `writable=false`，不永久停止写入。
   - 其他错误：只失败当前操作；只有明确分类的资源错误才改变全局写入状态。
   - 所有拒绝/失败路径都不得影响已有对象读取。
6. **并发**
   - 账本/队列/写入状态全部由 `store.mu` 保护；选择候选用索引快照；删除复用 T4d 读引用/挂起机制；不重设计租约或 fencing。

### 13.3 文件与 TDD 步骤

- 新增 `cache/store_capacity.go`：limits、usage/reserved、reserve/recount、writable、maintain、容量错误。
- 新增 `cache/store_evict.go`：候选选择、trash rename/删除/重试、touch。
- 新增 `cache/store_disk.go`：`freeBytes` 生产实现、`ENOSPC`/`EDQUOT`/`EMFILE` 分类。
- 修改：`config.go`/`layer.go`/`yaml.go`/`env.go`（`MinFreeBytes` 字段、默认、解析、校验）、`store_recover.go`（limits/usage 初始化）、`store_reader.go`（touch）、`store_lease.go`（commit 预检/记账、evict 模式）、`store_fs.go`（`freeBytes` seam、`publishedObject.MetadataLength`）。
- 测试：`store_capacity_test.go`、`store_evict_test.go`、`store_disk_test.go`；配置测试覆盖默认/负数/环境变量/YAML/ConfigLayer；存储测试覆盖 T4-029..035、T4-053..068、并发/race、重启不复活、ENOSPC 仅空间恢复、EDQUOT 探测成功/失败/清理失败、恢复后再次失败重新停写、EMFILE 不永久停写。
- 顺序：配置字段/校验 → 磁盘 seam/错误分类 → 账本/限额 → 选择顺序 → trash/重试 → 写关闭/阈值 → 并发/恢复 → 文档（含 `config-reference.md`）。
- 每个新 Go 文件先写失败测试；完成后 `gofmt`、重新组装、`go test`/`-race`/`vet`/`-cover`、`verify.sh`、`check-decisions.sh`、`git diff --check`、filesize。

### 13.4 已确认决策（2026-12-12）

- 保留 D52 的主动剩余空间阈值：新增 `MinFreeBytes`，默认 `0` 关闭；正数启用，低于阈值拒绝新写入，不影响读取。
- `ENOSPC`/`EDQUOT` 停止新写入；`ENOSPC` 在清理后按空间/阈值恢复；`EDQUOT` 必须通过受控临时写探测验证配额恢复，不能仅凭 `Statfs`。
- 探测文件必须清理；清理失败不算探测成功。恢复 `writable` 只表示允许重试，实际写入失败仍回滚并重新停写。
- `EMFILE` 只失败当前操作。
- `Statfs` 检查失败时拒绝本次写入，不发布不完整对象。
- Trash 无保留期：rename 成功后立即删除；失败保留并重试。

### 13.5 验收

- T4-029..035、T4-053..068 通过；容量回到预算；trash 失败不复活；ENOSPC 后读可用、写失败；EMFILE 不永久停写；race/vet/cover/verify/check-decisions/diff check 通过。
- 阈值关闭不执行主动空间限制；低于阈值拒绝写入；空间恢复后允许写入；并发预留不突破预算；检查失败不发布对象；所有拒写不影响已有读取。
- ENOSPC 仅在清理后空间/阈值满足时恢复；EDQUOT 仅在临时写探测成功且探测文件清理成功时恢复；`Statfs` 看似充足不能恢复 EDQUOT；恢复后实际写入失败会重新停写。
- 不改 T4d 租约/fencing；不接 Engine；不开放 HIT/MISS；不提前做 T4f。
- 交付阶段报告（HEAD、文件、命令、结果、已知限制）后停止，等待验收。

## 14. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版草案：基于 `cf55a72`、需求（STORE-001..004）与决策登记册起草；记录 R-01/R-02/R-04 等未决项。 |
| 2026-12-12 | 按 D52 冻结：确定每 Variant 独立 metadata/Body、metadata allowlist、none/sync durability、Linux v1、单进程恢复与租约；PD-01 B 已 Accepted；T4a–T4f 测试范围收敛。 |
| 2026-12-12 | T4d 验收通过；新增 §13 T4e 执行指令（容量/淘汰/trash），等待启动授权；变更历史顺延为 §14。 |
| 2026-12-12 | 按维护者决定补充 `MinFreeBytes` 主动剩余空间阈值（默认 0、正数启用、Statfs 检查、资源错误分类）及 T4-053..062；仅文档，不启动 T4e。 |
| 2026-12-12 | 补充 EDQUOT 恢复语义：ENOSPC 按空间/阈值恢复，EDQUOT 必须临时写探测且清理成功；新增 T4-063..068；仅文档，不启动 T4e。 |
| 2026-12-12 | T4e 实现通过：账本、Keep/LRU、trash/重试、MinFreeBytes、ENOSPC/EDQUOT/EMFILE 恢复；T4f 未开始。 |
| 2026-12-12 | 维护者容量边界复核：移除固定 8 KiB metadata 预留，改为按实际 metadata 上界 `estimateMetadataLength` 预留，极小 `MaxSize` 下也不会因 metadata 使 `usage > MaxSize`；补 T4-069..072；仅文档同步。 |
| 2026-12-12 | T4f 实现通过：崩溃点→磁盘残留→重启恢复矩阵、旧 generation 保留、恢复失败禁用、并发+恢复 race、`store.shutdown` 有界排空/临时文件清理、hop-by-hop 与 Trailer scope guard（T4-040/043/044/048/050）。 |
