# cloudflared-cache：AI 编程代理执行规范

- 文档版本：0.1.0
- 状态：补充设计草案，待与仓库现有需求和决策完成一致性核对
- 目标：在 cloudflared 的 HTTP 源站请求路径中增加可选的本地 HTTP 响应缓存；周期性无 Validator 资源变化检测原为 Deferred from v1，现已标记 `Abandoned`。
- 适用对象：AI 编程代理、维护者、代码审查者、测试人员。

> **范围收敛（2026-12-17）：** 本文是历史设计草案。文中未实现的能力（Grace/Keep 与后台刷新、PROBE/EDF、PURGE/BAN、Admin/完整指标、多架构、SBOM/cosign/SLSA、ACC-2B-4 等）已标记 `Abandoned`，不再纳入 0.1.0 或后续待办；当前实际功能、证据与阻断以 [`docs/feature-status.md`](feature-status.md) 为准。不得据本文实施已 Abandoned 功能。

> 本规范定义目标行为，不代表 cloudflared 上游已经具备这些功能。实现前必须核对所选 cloudflared 版本的真实代码结构、HTTP 代理路径和 Go 版本。
>
> **权威关系：** 在本草案与 `requirements.md`、`decisions.md`、`AGENTS.md` 冲突时，以仓库现行的 Accepted 决策和项目规则为准；冲突须先登记并由维护者确认，不得由代理自行选择。
>
> **实现前核对：** 状态码策略须遵守 D10；Cookie/Authorization 隔离须遵守 D12，Signature 旁路须遵守 `requirements.md` RULE-002 与 `security.md`；无 Validator 探测须遵守 D18；配置来源和优先级须遵守 D3 与 CFG-006。若本文与这些正式基线存在冲突，以 `requirements.md`、`decisions.md` 和 `config-reference.md` 为准；不得按未确认的建议实现。

---

## 0. 执行规则

### 0.1 不可违反的原则

1. 缓存功能默认关闭；关闭时必须走原有请求路径，不改变请求、响应、错误和连接行为。
2. 只在 HTTP `RoundTripper` 层处理可识别的 HTTP 请求；不得改造 Tunnel 协议、TCP 字节流或 TLS 隧道。
3. 不缓存 WebSocket Upgrade、CONNECT、非 GET/HEAD、带 Range 的请求、流式/不确定长度响应及不安全响应。
4. 默认不缓存带 `Authorization`、`Cookie` 或 `Signature` 的请求；不得跨用户共享私有响应。
5. 遵守 HTTP 缓存语义，优先遵循 RFC 9111、RFC 9110；自定义探测不得覆盖 HTTP 明确禁止缓存的响应。
6. 后台探测必须绕过本地缓存，直达源站 RoundTripper，且不得递归进入缓存层。
7. 任何后台任务必须有并发、速率、超时、队列和带宽上限。
8. 缓存写入必须原子化；进程崩溃不得留下被误认为完整对象的缓存。
9. 仅在未来可选 PROBE 获批实现时，对无 Validator 资源使用受限 GET + SHA-256；不得将 Content-Length 相同视为内容未变化的充分证据。PROBE 原 Deferred from v1，现于 2026-12-17 标记 `Abandoned`，不再计划实现。
10. 不得在日志、指标或调试接口中泄漏 Cookie、Authorization、签名 URL 查询参数或缓存 Body。
11. 不得把临时探测失败解释为资源已删除或内容已变化。
12. 所有新增功能必须有单元测试；缓存协议行为必须有集成测试；核心状态转换必须有故障注入测试。

### 0.2 AI 代理工作方式

- 先阅读仓库结构、`go.mod`、目标版本的 `proxy/proxy.go` 和相关 RoundTripper 实现。
- 先提交架构说明和改动计划，再修改代码。
- 每次只实现一个模块；先写测试，再实现。
- 不得为了通过测试而弱化安全规则或删除测试。
- 不得大规模重构 cloudflared 原有代理路径。
- 不得引入 Redis、数据库服务、Nginx、源站 Agent、GoToSocial 插件或文件系统监听依赖。
- 依赖必须符合 `architecture.md` §2.1 白名单；Souin 等仅可先做源码研究，bbolt/Badger 等不得绕过 D4 引入。
- 新依赖必须说明用途、许可证、维护状态、体积和替代方案，并先获得维护者批准。
- 如果上游代码与本文假设不符，先报告差异并更新设计，不得猜测函数名或直接套用补丁。

---

## 1. 项目范围与边界

### 1.1 目标

在 cloudflared 的 HTTP 源站请求路径中实现：

- HTTP GET/HEAD 缓存；
- 可配置规则和安全绕过；
- 磁盘 Body 存储与内存元数据索引；
- TTL、新鲜度计算、ETag/Last-Modified 条件验证；
- Grace/Keep 与后台刷新；
- 无 Validator 时的定期主动变化检测（原可选增强 Deferred from v1，现标记 `Abandoned`；不得作为能力承诺）；
- EDF 到期任务调度（仅在 PROBE 增强获批后实现）；
- singleflight、限速、退避；
- PURGE/BAN 管理能力；
- 指标、日志、健康检查；
- 可关闭、可恢复、可测试。

### 1.2 非目标

- 缓存任意 TCP 流量；
- 缓存 SSH、RDP、SMB；
- 缓存 WebSocket；
- 修改 GoToSocial；
- 要求 GoToSocial 暴露额外 API；
- 挂载或监听 GoToSocial 媒体目录；
- 依赖 Redis、PostgreSQL 或独立服务；
- 多节点分布式缓存一致性；
- 第一版完整缓存 Range/206；
- 第一版提供图形化管理控制台。

### 1.3 请求处理总流程

```text
Incoming HTTP request
  |
  +-- cache disabled ----------------------> original RoundTripper
  |
  +-- ineligible request ------------------> original RoundTripper
  |
  +-- build normalized cache key
  |
  +-- lookup cache
        |
        +-- FRESH --------------------------> return cached response
        |                                      \\-- optional future probe only if approved, implemented and enabled
        |
        +-- STALE and grace allowed --------> return stale response
        |                                      \-- schedule refresh
        |
        +-- STALE, must validate ------------> conditional/origin fetch
        |
        +-- MISS ---------------------------> singleflight origin fetch
                                               |
                                               +-- eligible response -> atomic store
                                               +-- ineligible response -> pass through
```

探测/刷新任务走独立的 `OriginRoundTripper`，不得再次进入 `CacheRoundTripper`。

---

## 2. 术语与统一行为

| 术语 | 定义 |
| --- | --- |
| Fresh | 当前缓存对象在 HTTP 新鲜度期限内 |
| Stale | 缓存对象已过新鲜度期限 |
| Grace | 允许在 Stale 状态继续提供旧响应的时间窗口 |
| Keep | 超出 Grace 后仍保留对象，以便条件验证或恢复 |
| Revalidation | 使用 ETag/Last-Modified 向源站验证缓存对象 |
| Probe | 无 Validator 或按策略执行的主动源站检查 |
| Refresh | 取得源站新响应并更新缓存 |
| Cache bypass | 本次请求完全不从缓存读取，也不写入缓存 |
| Read bypass | 不读取缓存，但可以按规则写入响应 |
| Write bypass | 不写缓存，但可读取已有缓存 |
| Generation | 缓存对象单调递增的更新代次 |
| Cache key | 代表一个可安全共享响应的规范化键 |
| Variant | 同一 URL 根据 Vary 请求头形成的不同缓存变体 |

### 2.1 状态机

```text
ABSENT
  | eligible successful origin response
  v
FRESH
  | freshness expires
  v
STALE
  | background refresh/probe starts
  v
UPDATING
  | 304 / same hash
  +------------------------------> FRESH
  |
  | 200 / changed hash
  v
COMMITTING
  | atomic commit succeeds
  v
FRESH

STALE -- confirmed 404/410 --> INVALID
STALE -- transient error ---> STALE (backoff; grace policy applies)
UPDATING -- timeout/error --> STALE (backoff; old object retained)
ANY -- explicit purge ------> INVALID
```

状态不得只靠一个字符串字段决定。必须由元数据时间、验证状态、任务锁和 Generation 一致推导；持久化状态可用于诊断，但恢复时应重新校验。

---

## 3. 配置规范

### 3.1 配置来源和优先级

以仓库 CFG-006 的正式优先级为准：

1. 显式命令行参数；
2. 环境变量；
3. 独立缓存配置文件；
4. 主配置 `cache:` 段；
5. 默认值。

独立缓存文件和主配置段是不同来源，不得合并成一个未定义的“配置文件”层。当前代码接入状态见 `config-reference.md`；尚未实现的来源必须明确标为未实现，不得假设优先级已生效。每一对有重叠字段的来源都应有覆盖测试。

### 3.2 建议配置结构

> 以下为目标配置结构示例。`probe` 子树属于已 `Abandoned` 的功能（原 Deferred from v1）；示例不代表当前运行时支持主动探测。

```yaml
# 示例为显式 opt-in 配置；省略 enabled 时仍应默认关闭。
cache:
  enabled: true
  directory: /var/cache/cloudflared
  max_size: 2GiB
  max_object_size: 64MiB
  memory_index_budget: 32MiB

  defaults:
    ttl: 1h
    grace: 30m
    keep: 24h

  rules:
    - name: public-media
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/fileserver/", "/media/"]
      cache:
        enabled: true
        ttl: 1h
        grace: 30m
        keep: 24h
        probe:
          enabled: true
          interval: 30m

  probe:
    enabled: true
    scheduler: edf
    scan_interval: 5m
    min_interval: 15m
    max_interval: 60m
    concurrency: 1
    rate: 2/min
    timeout: 30s
    max_download_bytes: 64MiB
    failure_backoff_min: 1m
    failure_backoff_max: 1h

  stale:
    serve_on_origin_error: true
    max_stale: 30m

  admin:
    enabled: false
    listen: 127.0.0.1:8080
    token_file: ""

  observability:
    metrics: true
    x_cache_header: false
```

以上是目标配置结构样例，包含 Deferred PROBE 字段；它不是当前 v1 可直接运行的配置。实现时须确认 cloudflared 当前配置体系是否支持嵌套配置；不能擅自破坏现有 CLI/环境变量兼容。

### 3.3 默认值

| 参数 | 初始建议 | 验收约束 |
| --- | --- | --- |
| enabled | false | 未显式启用不得缓存 |
| max_size | 2 GiB | 超限触发淘汰，不得无限增长 |
| max_object_size | 64 MiB | 超限旁路，不得无界缓冲 |
| memory_index_budget | 32 MiB | 索引预算受限 |
| TTL | 1h | 可按规则覆盖 |
| Grace | 30m | 必须受 HTTP 指令约束 |
| Keep | 24h | 只控制保留，不代表允许提供 |
| probe interval | 30m | 需受 15--60m 目标约束 |
| probe concurrency | 1 | 不得超过配置 |
| probe rate | 2/min | 不得超过配置 |
| probe timeout | 30s | 超时释放任务 |
| scan interval | 5m | 任务扫描可恢复 |
| max download bytes | 64 MiB | 超过上限中止探测且不提交 |

重要：以上 PROBE 参数仅在主动探测获批实施后适用；`2/min` 只是小规模部署的初始值，不保证数千资源在 60 分钟内全部检查。实施时必须根据对象数、目标最大间隔和预算给出可观测的容量警告。不能悄悄宣称满足 SLA。

### 3.4 配置错误处理

> 2026-12-13 更新（D55 Accepted）：本节所有“启动失败”均改为“Cache 禁用 + Warn，Tunnel 继续”；解析器仍返回错误。Cloudflared 自身配置错误仍 fail-fast。

- 未知字段：配置文件严格模式下报错。
- 负数、零值（不允许为零的参数）：Cache 禁用 + Warn，指出字段；Tunnel 继续。
- `min_interval > max_interval`：Cache 禁用 + Warn；Tunnel 继续。
- `max_object_size > max_size`：Cache 禁用 + Warn；Tunnel 继续。
- Probe 启用但 Cache 未启用：显式未实现能力，Cache 禁用 + Warn；Tunnel 继续。
- 管理 API 对公网监听但没有认证：Cache 禁用 + Warn；Tunnel 继续。
- 缓存目录不可写：Cache 禁用 + Warn；Tunnel 继续。

---

## 4. 功能需求与验收标准

### 4.1 HTTP 缓存引擎（CACHE）

#### CACHE-001：方法准入

输入：HTTP Request。输出：`eligible` 与 bypass reason。

规则：
- 只允许 GET 和 HEAD 进入缓存查找。
- 默认拒绝 POST、PUT、PATCH、DELETE、OPTIONS、CONNECT。
- HEAD 可查找 GET 对象的元数据，但不能用空 Body 覆盖 GET Body。
- 不合格请求直接走原始 RoundTripper。

错误处理：判断失败时 fail-open，即旁路缓存，不阻断源站请求。

验收：GET 可按规则缓存；HEAD 不会清空 GET Body；POST 等方法永不读写缓存；缓存模块异常时请求仍可走原始路径。

#### CACHE-002：Cache Key

输入：Request URL、Host、规则指定的额外维度。输出：稳定的 Key 和可诊断的 Key components。

要求：
- Scheme、Host、EscapedPath、RawQuery 默认参与键。
- Host 规范化大小写；默认端口可按 URL 规范处理，但必须测试。
- Query 参数顺序默认不重排；不得擅自删除参数。
- Fragment 不参与 HTTP 请求键。
- 不记录原始敏感查询值到普通日志。
- 不同 Host、Scheme、Path、Query 不得碰撞。
- Key 存储使用安全哈希（例如 SHA-256），元数据可保留脱敏后的可诊断 URL。

验收：Query、Host 不同得到不同 Key；URL 等价规范化行为有固定测试；签名 URL 参数不得被丢弃或重排。

#### CACHE-003：Vary 变体

输入：源站 Response 的 Vary 与 Request headers。输出：variant key。

要求：
- 支持 `Vary` 指定的请求头。
- `Vary: *` 不缓存。
- Vary 请求头名称大小写不敏感；值按 HTTP 语义处理，不做不安全的合并。
- 缓存响应时记录实际参与变体计算的请求头值。
- 缺少必要 Vary 信息时不得错误命中其他变体。

验收：`Vary: Accept-Language` 的不同语言请求不串缓存；`Vary: *` 永不写入；重启后变体仍能正确命中。

#### CACHE-004：HTTP 新鲜度

输入：Request、Response headers、当前时间、缓存元数据。输出：Freshness lifetime、current age、fresh/stale。

要求：
- 遵守 `s-maxage`、`max-age`、`Expires`、`Date`、`Age` 的优先关系。
- 处理 `no-cache`、`no-store`、`private`、`must-revalidate`、`proxy-revalidate`、`immutable` 等指令。
- 计算 corrected initial age/current age，不能简单使用本地写入时间当作源站 Date。
- 不得把配置 TTL 用来覆盖明确的 `no-store` 或 `private`。
- 管理员强制覆盖策略必须显式、按规则配置，并且不得绕过用户隔离安全规则。

验收：max-age/s-maxage 优先级、Date/Age 计算正确；no-store 不写磁盘；no-cache 对每次复用都执行验证；must-revalidate 对象过期后不允许无条件返回 stale。

#### CACHE-005：缓存状态码

默认只缓存明确允许且实现了语义的状态码。初版建议允许 200、203、204（仅当实现能正确处理无 Body 对象）。301、308 是否缓存必须遵守仓库当前决策，不得由代理自行启用。404/410 只在显式配置负缓存且有短 TTL 时允许。401、403、429、5xx 默认不缓存。

验收：500 不覆盖先前有效的 200；404/410 默认不缓存；重定向 Location 不丢失；缓存状态码集合有单元测试。

---

### 4.2 规则与安全（RULE）

#### RULE-001：规则匹配

支持 Host、路径前缀、精确路径、方法、请求头和响应头条件。规则按配置顺序匹配，第一条匹配规则生效；如采用优先级数值，必须另行定义稳定排序。不匹配任何规则时默认 bypass。

验收：多条规则冲突时结果确定；Host 匹配不受大小写影响；路径前缀必须按路径边界语义匹配，避免 `/media` 意外匹配 `/mediator`（除非显式如此配置）。

#### RULE-002：Authorization/Cookie

默认行为：
- 请求带 Authorization：bypass read/write。
- 请求带 Cookie 或 Signature：bypass read/write。
- 响应带 Set-Cookie：不存储。
- Cookie 请求公开缓存例外只有在仓库决策明确允许、Cookie key 语义经过设计并完成安全审核后才可实现；当前 D12 未接受该例外，默认不得开启。
- 不允许缓存认证 API 或用户私有响应。

验收：不同 Authorization/Cookie/Signature 请求不得错误共享对象；带上述身份信息的请求默认 BYPASS；Set-Cookie 响应不写入缓存；任何未来公开例外的安全测试必须覆盖。

#### RULE-003：读绕过和写绕过

必须分离 `bypass_read`、`bypass_write` 和 `bypass_all`。

验收：read bypass 请求仍可按 write policy 存储（若配置允许）；write bypass 不会污染现有对象；bypass reason 可观测。

---

### 4.3 存储（STORE）

#### STORE-001：对象布局

Body 使用独立文件；元数据使用独立 JSON 文件和内存索引，不使用嵌入式 KV（按 D4）；Key 使用哈希路径分片；元数据有 schema version；临时文件与正式文件在同一文件系统，以支持原子 Rename。

#### STORE-002：原子写入

1. 在目标目录创建唯一临时文件；
2. 流式写入 Body，同时计算大小和 SHA-256；
3. 检查 max object size、响应完整性和上下文取消；
4. 按 durability 配置 Sync 文件；
5. 写元数据临时文件；
6. 按已定义的提交顺序原子提交 Body 和 metadata；
7. 更新内存索引；
8. 清理临时文件。

禁止先把不完整文件注册为有效缓存。

验收：写入任意阶段模拟进程中断，重启后不命中半成品；磁盘满时不损坏旧对象；同 Key 并发写入只有一个提交者；临时文件可被启动清理程序安全识别。

#### STORE-003：容量淘汰

- 支持 max_size 和 max_object_size。
- 淘汰优先级：已失效/超过 Keep 的对象优先；然后按 LRU 清理。
- 正在被读取或更新的对象不可被物理删除，需引用计数/租约或等价保护。
- 淘汰不得阻塞整个请求路径。
- 磁盘可用空间低于安全阈值时停止写入。

#### STORE-004：恢复

启动时校验元数据 schema；删除孤儿 Body 和缺失 Body 的元数据；验证文件大小；对必要对象按需校验 hash；恢复对象访问时间；只有 PROBE 纳入目标版本后才恢复探测时间；过期对象进入 stale 状态，不得直接标 Fresh。

验收：正常/异常重启可恢复；损坏元数据不会导致进程崩溃；不兼容 schema 有明确迁移或清空策略。

---

### 4.4 Validator 再验证与资源探测（FRESH/PROBE）

#### FRESH-001：条件验证

若有 ETag，发送 `If-None-Match`；若无 ETag 但有 Last-Modified，发送 `If-Modified-Since`；若两者均无，v1 在缓存过期请求到达时执行完整源站 GET；周期性主动 PROBE 属于 Deferred from v1 的可选增强。

处理：
- 304：保留旧 Body，按 HTTP 规则合并更新响应头和新鲜度信息。
- 200：完整接收新响应，校验可缓存性，原子替换。
- 404/410：标记资源失效；不得因一次超时或 5xx 删除旧对象。
- 其他状态：按错误策略处理，不覆盖旧对象。

#### PROBE-001：无 Validator 的主动探测（Abandoned，2026-12-17；原 Deferred from v1）

目标：若维护者后续批准实施，在用户指定的 15--60 分钟变化发现窗口内，尽可能完成对已缓存资源的检测；不承诺网络故障或预算不足时的绝对保证。此功能不属于 v1 发布范围或门槛。

方法：
- `auto`：无 Validator 时使用 GET + SHA-256。
- HEAD 只有在仓库决策允许并被证明安全时才能作为线索；不得仅凭 Content-Length 相同认定未变化。
- 探测请求必须绕过缓存。
- 探测下载使用流式读取，最大字节数受限。
- Body 超过探测上限时中止，不得把部分 hash 当作完整 hash。
- 内容相同：更新 LastProbeAt/NextProbeAt，不必重写 Body。
- 内容不同：以 Generation CAS 提交新 Body。
- 404/410：按 D9 连续确认后失效（默认 2 次、间隔至少 1 分钟）；单次探测结果不得立即删除旧对象。
- 5xx、超时、DNS、连接失败：保留旧对象，记录失败并退避。

验收：同长度内容变化可检测；内容未变时不重复替换 Body；探测不会命中本地缓存；探测失败不删除缓存；超限不提交部分结果；探测不会无限并发或无限排队。

#### PROBE-002：EDF 调度

每个可探测对象至少记录 LastProbeAt、NextProbeAt、ProbeDeadline、LastAccessAt、ProbeInFlight、ProbeFailures、Generation 和 LastKnownHash。

调度按最早 ProbeDeadline 优先；过期任务优先；同截止时间按公平规则打散；不允许热门对象无限挤压冷门对象；队列应可从持久化元数据重建；全局 rate/concurrency/bandwidth 同时生效。

预算：N 个对象要求在 T 秒内全部检查，平均至少需 N/T 次成功探测每秒。启动和运行时计算 backlog 与可用预算；若预计无法满足目标，暴露 `probe_sla_at_risk` 指标并记录告警。

#### PROBE-003：自适应间隔

第一版不做复杂机器学习。使用确定性策略：正常资源采用配置 interval；连续探测失败指数退避并封顶；资源频繁变化可缩短到 min_interval；长期稳定可逐步延长但不得超过 max_interval；若承诺所有资源在 60 分钟内检查，则不得因低访问量暂停检查。

#### PROBE-004：Generation CAS

任务启动时读取 Generation=g。完成时只有当前 Generation 仍等于 g，且任务仍是有效 lease holder，才能提交。成功提交时 Generation=g+1。PURGE、用户请求刷新、其他后台刷新都必须递增 Generation 或使旧 lease 失效。

---

### 4.5 Grace、Keep 与后台更新（STALE）

#### STALE-001：Grace

对象 FreshUntil 之前正常返回。FreshUntil 之后、GraceUntil 之前，允许按规则返回 stale，同时排队刷新。`must-revalidate`、`proxy-revalidate`、`no-cache` 等约束必须优先于自定义 Grace。需要验证的请求不得因为 Grace 被无条件绕过验证。

#### STALE-002：Keep

Keep 仅表示对象保留用于条件验证/恢复，不表示可以继续向客户端提供。超过 Keep 可清理，但容量压力可提前淘汰。

#### STALE-003：源站错误

只对明确允许的错误类型使用 stale。默认允许连接错误、超时、502、503、504；是否允许 500 由配置决定。不允许把 401/403/404/410 当作临时错误后无条件返回 stale。stale 最大年龄受 max_stale 限制，不得将源站错误响应保存为正常对象。

---

### 4.6 并发和资源控制（CONC）

#### CONC-001：MISS singleflight

同一 Cache Key 同时 MISS 时仅一个请求访问源站；其他请求等待同一结果；等待者可取消等待；leader 失败后等待者收到可处理错误或重新竞争；不共享带用户身份的请求结果。

#### CONC-002：刷新/探测合并

同一对象最多一个有效 refresh；只有未来 PROBE 获批实现时，探测任务才纳入同一 lease 去重与超时机制。必须有 lease 超时，防止进程或任务异常后永久卡住。

#### CONC-003：背压

队列达到上限时不得无限接收后台任务；低优先级任务可延后或丢弃并由扫描器重新发现；用户同步请求不得被后台任务队列无限阻塞；指标暴露队列长度和丢弃/延迟任务数。

---

### 4.7 HTTP 特殊行为（HTTP）

#### HTTP-001：Range/206

第一版带 Range 请求绕过缓存；206 响应不存储；不得把 206 当作完整 200 缓存；If-Range 请求绕过缓存。

#### HTTP-002：WebSocket/Upgrade

请求包含 Upgrade 或 Connection: upgrade 时旁路；101 响应不得缓存；不改变现有 WebSocket 转发。

#### HTTP-003：流式响应

对 SSE、未知长度、长时间流式 Body 旁路；不得 `io.ReadAll` 无界读入内存；对允许缓存的有限 Body，使用 max object size 限制并流式落盘；客户端断开时正确取消/停止不必要的读取。

#### HTTP-004：Hop-by-hop headers

遵守 HTTP 逐跳头处理规则。缓存不得错误保存或重放连接专属头，例如 Connection 指定的 hop-by-hop 字段；不得删除或篡改必要的端到端语义头。

#### HTTP-005：HEAD

HEAD 可以复用 GET 缓存的响应头；对 HEAD 源站响应只更新允许更新的元数据；不得以 HEAD 的空 Body 替换 GET Body；HEAD 和 GET 的 Vary/Cache-Control 语义必须一致。

---

### 4.8 PURGE/BAN 管理（ADMIN）

#### ADMIN-001：管理接口

第一版可提供本地管理 API 或 CLI：`GET /cache/status`、`GET /cache/objects?limit=...`、精确 URL purge、路径前缀 purge、Host purge、BAN、全量清理。

要求：默认不启用远程监听；默认只绑定 loopback 或 Unix socket；远程监听必须认证；Token 不得写入日志；PURGE/BAN 必须更新 Generation，取消旧任务提交权。

#### ADMIN-002：BAN

BAN 条件第一版只支持 Host、Path Prefix、规则标签等可索引字段；不实现任意脚本表达式。BAN 应将对象标记为失效或维护 ban generation，避免每次全盘同步扫描阻塞请求。

---

### 4.9 可观测性（OBS）

#### OBS-001：缓存状态响应头

可选输出 `X-Cache: HIT|MISS|BYPASS|STALE|REVALIDATED|UPDATING` 和 `Age: n`。默认建议关闭 X-Cache 暴露；不暴露本地路径、内部 IP、源站 URL；不篡改源站 Cache-Control；不覆盖源站已有同名诊断头，除非明确配置。

#### OBS-002：指标

至少提供 Prometheus 风格指标或等价内部指标：请求结果、命中/未命中、bypass reason、对象数/容量、淘汰、回源/探测请求与字节数、探测时长/队列/SLA 风险、刷新结果、存储和写入错误。

标签必须低基数；不得把完整 URL、用户 ID、Token 放入 Prometheus label。

#### OBS-003：日志

JSON 日志至少包含 event、cache_key_hash、host（可配置脱敏）、result/reason、status、duration、bytes、generation、probe_attempt。不得记录 Body、Cookie、Authorization、完整签名 Query。

---

### 4.10 生命周期与兼容（LIFE）

#### LIFE-001：缓存总开关

关闭时不执行缓存 lookup、写入、scheduler 或管理 API；请求直接使用原始 RoundTripper。验收时对比原版代理行为。

#### LIFE-002：启动失败隔离

缓存目录不可用、元数据损坏、索引恢复失败时，默认禁用缓存并记录错误；推荐 Tunnel 继续提供原始代理服务；不允许静默进入半初始化缓存状态。

> 2026-12-13 更新（D55 Accepted）：新增 LIFE-005，规定所有 Cache 专属配置/规则/Engine/Store 初始化错误一律禁用 Cache + Warn，Tunnel 继续；LIFE-002 继续专注存储类故障。

#### LIFE-003：优雅关闭

停止接收新后台任务；对在途写入执行有界等待；超时后清理临时文件；不等待无限期源站探测；关闭后缓存可恢复。

#### LIFE-004：上游兼容

缓存实现尽量隔离在独立 package；对 cloudflared 核心代理代码只做最小接入；每次上游升级运行兼容测试；记录基于哪个 cloudflared commit；缓存功能关闭时不改变上游行为。

---

## 5. 推荐内部接口边界

以下是概念接口，AI 代理需根据仓库风格调整，不得机械照抄；任何 PROBE scheduler 接口都属于 Deferred 增强，v1 不要求实现：

```go
type Cache interface {
    Get(ctx context.Context, key CacheKey) (*Entry, error)
    Put(ctx context.Context, key CacheKey, entry *Entry) error
    Delete(ctx context.Context, key CacheKey) error
    Purge(ctx context.Context, selector Selector) error
}

type Origin interface {
    RoundTrip(req *http.Request) (*http.Response, error)
}
```

缓存适配器不得持有 cloudflared 私有 Tunnel 状态；Origin 必须是明确的未缓存源站传输层；Storage 接口不得暴露本地路径给 HTTP 层；所有 I/O 接受 context；返回的 Body 必须有明确关闭责任；错误类型应区分 cache miss、storage unavailable、corrupt object、origin error、policy bypass。

---

## 6. 测试计划与验收门槛

### 6.1 单元测试

v1 必须覆盖 Cache Key 规范化、Vary、Cache-Control、Age/Freshness、条件请求、304 合并、状态码准入、Grace/Keep、缓存提交 Generation CAS、LRU、原子写入恢复、Range/WebSocket bypass 和敏感请求隔离。EDF 排序、PROBE 失败退避和探测 Generation CAS 属于 Deferred PROBE 测试，不是 v1 门槛。

### 6.2 集成测试

使用可编程测试源站模拟 200 + ETag、200 + Last-Modified、200 无 Validator、304、404/410、500/503、延迟响应、连接重置、Chunked/未知长度、SSE、WebSocket Upgrade、Vary、Set-Cookie、Authorization/Cookie/Signature。同长度无 Validator Body 变化的周期探测测试仅在 PROBE 纳入目标版本时执行。

### 6.3 故障注入

v1 模拟写入过程中进程退出、磁盘满、文件损坏、元数据版本不兼容、刷新竞态、源站 5xx、队列满和客户端中途断开。探测超时、探测期间 PURGE 等 PROBE 专属故障仅在该增强纳入目标版本后执行。

### 6.4 性能测试

v1 报告 HIT/MISS P50/P95/P99、缓存读写吞吐、不同对象数量下内存占用、不同并发下 goroutine 数、2 GiB 容量下启动恢复时间及磁盘满时退化行为。变化探测带宽和探测队列积压仅在 PROBE 纳入目标版本后测量。性能目标须在实际硬件上测量后确定。

### 6.5 发布验收门槛

v1 发布前必须满足：缓存关闭回归通过；无跨用户私有响应命中；304/200/404/410/5xx 语义正确；已实现的后台任务资源有界；缓存提交/刷新 Generation 防旧任务覆盖；崩溃恢复不命中半成品；WebSocket/SSE/Range 默认旁路；日志和指标无敏感泄漏；配置和运维文档完整。无 Validator 的周期性主动探测、EDF、同长度内容变化提前发现属于 Deferred PROBE 增强，不是 v1 门槛；若后续纳入版本，再执行 PROBE-001..004 的完整验收。

---

## 7. 分阶段实施计划

### Phase 0：代码勘察与设计冻结

交付目标 cloudflared commit、RoundTripper 实际调用链、可插入点、Go 版本与依赖审查、代理回归测试基线、本规范与真实代码差异清单。不允许在本阶段大规模写缓存代码。

### Phase 1：安全旁路与最小缓存

总开关、请求准入、Cache Key、基本规则、GET/HEAD、磁盘 Body、元数据、TTL、LRU、singleflight、可选 X-Cache 诊断。

### Phase 2：标准 HTTP 再验证

ETag、Last-Modified、304、Vary、Age、Cache-Control 策略、Grace/Keep、后台刷新、源站错误降级。

### Phase 3：无 Validator 变化检测（Abandoned，2026-12-17；原 v1 deferred）

只有维护者重新批准纳入版本后才实施：SHA-256 流式探测、EDF、持久化任务恢复、Generation CAS、限速/并发/退避、15--60 分钟目标预算告警。不得把该阶段作为 v1 发布前置条件。

### Phase 4：管理与观测

PURGE/BAN、状态 API/CLI、Prometheus 指标、JSON 日志、健康检查、缓存诊断。

### Phase 5：强化与发布

故障注入、压力测试、恢复测试、上游版本兼容测试、Docker 镜像、部署与升级文档。

---

## 8. AI 编程代理每个任务的交付模板

```text
任务编号：
目标：
涉及文件：
接口变化：
状态/数据变化：
错误处理：
安全影响：
新增测试：
执行的测试命令：
测试结果：
未完成事项：
与上游 cloudflared 的兼容性影响：
```

每项功能完成定义（Definition of Done）：实现符合规范；正常、错误及适用的并发/取消路径有测试；日志不泄漏敏感信息；文档更新；相关 `go test`、race、vet 通过；变更范围可审查；没有未解释的 TODO 或忽略错误。

---

## 9. 决策基线与代码勘察清单

### 9.1 已确认的项目决策

以下决策以仓库 `docs/decisions.md` 为准，不属于每个实现任务都要重新拍板的开放问题：

- D3/CFG-006：配置来源和优先级按 `config-reference.md` 与 `requirements.md` 执行；不同配置来源不得合并成模糊的优先级层。
- D4/D5/D6：标准库文件存储、跨重启恢复、原子提交与 Generation CAS。
- D7：管理接口默认关闭，loopback；非 loopback 必须认证。
- D8/D9：探测 SLA 按预算尽力覆盖；404/410 默认连续两次、间隔至少一分钟后确认失效。
- D10：第一版不缓存 301/308。
- D12：带 Cookie/Authorization 的请求默认读写旁路；不得跨用户共享私有响应。Signature 请求默认旁路另见 `requirements.md` RULE-002 与 `security.md`。
- D18：无 Validator 探测采用 GET + SHA-256，不依赖 HEAD。
- D20：GoToSocial `/fileserver` 默认关闭；opt-in 需遵守匿名请求和隐私边界。

改变这些行为必须先更新 ADR 和验收测试；AI 代理不得仅为实现方便自行放宽。

### 9.2 每次目标版本升级必须核实的代码事实

以下是随上游版本变化、必须在所选 commit 上实测的事实，不得根据旧版本或本规范猜测：

1. `proxyHTTPRequest` 中真实的 HTTP RoundTripper 调用点及请求/响应修改顺序。
2. `httpService.RoundTrip` 对 URL、Host、Scheme 的修改行为，以及响应 Body 的所有权和关闭责任。
3. 缓存适配层如何持有未缓存的 Origin、传播 context 取消，并保证探测不递归进入缓存。
4. 配置接入点、上游 Go 版本、构建依赖和补丁白名单是否仍与 `upstream.lock` 一致。
5. 缓存关闭时的代理回归测试基线，以及 WebSocket/TCP 等旁路路径是否保持不变。

代码事实若与既有勘察文档不同，先更新 `phase0-recon.md` 和差异说明，再实现；Accepted 决策则按 9.1 处理，不把已确认事项重新标成未决。

---

## 10. 当前设计的关键限制声明

- 没有源站事件、可靠 Validator 或版本清单时，任何代理都无法在不访问源站内容的情况下知道资源是否变化。
- GET + SHA-256 能可靠比较本次完整取得的 Body，但会消耗与资源大小相关的源站流量。
- 15--60 分钟是调度目标，不是网络故障期间的绝对保证。
- 仅在未来 PROBE 获批并启用时，被缓存且纳入扫描集合的对象才有主动探测记录；已淘汰对象不会被后台探测。
- Grace 是可用性策略，不是新鲜度保证。
- cloudflared-cache 只能缓存到达 HTTP 代理层的请求；Cloudflare Edge 命中时，cloudflared 看不到该请求，也不会为它建立本地缓存对象。

**本规范的最终目标：**在不修改 GoToSocial、不增加源站程序、不引入独立反向代理的前提下，为 cloudflared 增加一个默认关闭、安全优先、资源有界、可恢复、遵守 HTTP 缓存语义，并具备无 Validator 资源变化检测能力的本地 HTTP 缓存层。
