# 需求基线

> 本文合并：原始规范 v0.1.0、讨论对话增量、GoToSocial 源码实测。
> 决策细节见 `decisions.md`；实现细节见 `architecture.md`；配置见 `config-reference.md`。
>
> **范围收敛（2026-12-17）：** 当前实际功能、验收状态与 `Abandoned` 清单以 [`feature-status.md`](feature-status.md) 为准。本文包含的历史目标中尚未实现的部分（Grace/Keep/后台刷新、PROBE/EDF、PURGE/BAN、Admin/完整指标、Cloudflare 响应头、多架构、ACC-2B-4/ACC-2C/ACC-2D、SBOM/cosign/SLSA 等）已 `Abandoned`，不再作为 0.1.0 需求或发布门禁；需求正文保留作为历史基线。

## 1. 不可违反的原则

1. 缓存默认关闭；关闭时完全走原请求路径，不改变请求、响应、错误和连接行为。
2. 只在 HTTP `RoundTripper` 层处理可识别的 HTTP 请求；不改造 Tunnel、TCP 字节流或 TLS 隧道。
3. 不缓存 WebSocket Upgrade、CONNECT、非 GET/HEAD、Range、流式/未知长度响应和不安全响应。
4. 默认不缓存带 `Cookie`、`Authorization`、`Signature` 的请求；不得跨用户共享私有响应。
5. 遵守 RFC 9111/9110；若未来实现可选 PROBE，探测不得覆盖 HTTP 明确禁止缓存的响应。
6. 若未来实现后台 PROBE，探测请求必须绕过本地缓存、直达原始 origin，且不得递归进入缓存层。
7. 所有后台任务必须有并发、速率、超时、队列和带宽上限。
8. 缓存写入必须原子化；崩溃不得留下被误认为完整对象的缓存。
9. 仅在可选 PROBE 获批实现时，无 Validator 资源使用受限 GET + SHA-256；不得用 Content-Length 相同证明内容未变。该能力 Deferred from v1 并已于 2026-12-17 标记 Abandoned，不再计划实现。
10. 日志、指标、调试接口不得泄漏 Cookie、Authorization、签名 URL 参数或 Body。
11. 若实现可选 PROBE，临时探测失败不得解释为资源已删除或内容已变化。
12. 新增功能必须有单元测试；协议行为必须有集成测试；核心状态转换必须有故障注入测试。

## 2. 范围

### 2.1 目标

- **静态文件 / 指定目录缓存**；参考 nginx `proxy_cache` 等实现，但不追求 nginx 兼容；未匹配任何规则默认旁路；
- HTTP GET/HEAD 缓存；
- 规则与安全绕过；
- 磁盘 Body + 内存元数据索引；
- TTL、新鲜度、ETag/Last-Modified 验证；
- Grace/Keep 与后台刷新；
- 无 Validator 的 SHA-256 周期性主动变化检测：原 Deferred from v1，2026-12-17 标记 **Abandoned**；
- singleflight、限速、退避等并发控制属于缓存核心；PROBE 专用 EDF 调度和后台探测限速延后到该增强实现；
- PURGE/BAN；
- 指标、日志、健康检查；
- 可关闭、可恢复、可测试；
- 单个组装后的 cloudflared 二进制/单容器部署。

v1 范围说明：缓存过期后，正常用户请求仍可回源并获取完整响应；无 Validator 资源的周期性后台扫描、同长度内容变化主动发现、EDF PROBE scheduler 均不属于 v1，且已于 2026-12-17 标记 Abandoned（不再计划实现）。未实现 PROBE 时不得声称可在 15--60 分钟内发现无 Validator 资源变化。

### 2.2 非目标

- 缓存任意 TCP 流量、SSH/RDP/SMB；
- 缓存 WebSocket；
- 修改 GoToSocial；
- 要求源站增加 API/Agent/插件；
- 挂载或监听 GoToSocial 媒体目录；
- 依赖 Redis、PostgreSQL、Nginx、Traefik、Souin；
- 多节点分布式一致性；
- 第一版缓存 Range/206、301/308；
- 图形管理界面。

## 3. 请求流程与状态机

```text
Incoming HTTP request
  |
  +-- cache disabled ----------------------> original RoundTripper
  +-- ineligible request ------------------> original RoundTripper
  +-- build normalized cache key
  +-- lookup
        +-- FRESH --------------------------> cached response
        +-- STALE + grace ------------------> stale + background refresh
        +-- STALE + must validate ----------> conditional/origin fetch
        +-- MISS ---------------------------> singleflight origin fetch
                                               +-- eligible -> atomic store
                                               +-- ineligible -> pass through
```

```text
ABSENT -> FRESH -> STALE -> UPDATING -> COMMITTING -> FRESH
STALE -- confirmed 404/410 --> INVALID
STALE -- transient error ---> STALE (backoff)
UPDATING -- timeout/error --> STALE
ANY -- explicit purge ------> INVALID
```

状态必须由时间、验证状态、任务锁和 Generation 一致推导，不能只靠字符串字段。

## 4. 需求目录

### 4.1 HTTP 缓存引擎（CACHE）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| CACHE-001 | 只允许 GET/HEAD 进入缓存；HEAD 可读 GET 元数据但不能覆盖 Body；其他方法旁路且不读写缓存对象；非安全方法收到 2xx/3xx 后按 RFC 9111 §4.4 失效 target URI 的全部变体（PD-06A），4xx/5xx/网络错误不失效，不跨源/跨 URI 扩展（PD-06B 未实现） | GET 可缓存；HEAD 不清空 GET；POST 等永不读写缓存；POST/PUT/DELETE/PATCH 2xx/3xx 后 GET 全部变体 MISS；4xx/5xx 不失效；在途 MISS/再验证不复活 |
| CACHE-002 | 键包含 scheme/host/path/query；query 不排序不删除；host 小写；fragment 不参与；使用安全哈希存储 | 不同 host/query 不碰撞；签名参数不丢失；等价规范化有固定测试 |
| CACHE-003 | v1 仅支持 `Accept-Encoding` 变体；响应 `Vary` 含任何非 `Accept-Encoding` 字段（含 `Host`）时一律不存储；`Vary: *` 不存储；非法 Vary 不存储；不建立完整 Vary 候选索引 | 非 AE Vary 响应不存储；`Vary: *` 永不写入；`Vary: Host` 不存储；AE 变体相互独立；重启后 AE 变体仍正确；304 合并后 Vary 超出 AE-only 时旧对象不继续服务 |
| CACHE-004 | 遵守 `s-maxage`/`max-age`/`Expires`/`Date`/`Age`；处理 `no-cache`/`no-store`/`private`/`must-revalidate`/`immutable`；正确计算 current age | 优先级测试通过；Age 计算正确；no-store 不落盘；no-cache 每次验证 |
| CACHE-005 | 默认只缓存 200/203/204；404/410 仅显式负缓存；401/403/429/5xx 不缓存 | 500 不覆盖 200；404/410 默认不缓存；状态码集合有测试 |

### 4.2 规则与安全（RULE）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| RULE-001 | v1 规则匹配只使用请求阶段属性：Host、路径前缀、精确路径、方法、请求头条件；响应头规则匹配条件延期至 v2（D44 Accepted），响应头安全检查由响应准入独立执行、不因收窄减少；按顺序第一匹配生效；未匹配默认旁路 | 冲突结果确定；Host 大小写不敏感；`/media` 不匹配 `/mediator`；YAML 与 JSON 规则均支持 `request_headers` 且语义一致 |
| RULE-002 | 默认 Authorization/Cookie/Signature 请求读写旁路；Set-Cookie 不存储；不得缓存私有响应 | 不同认证用户不共享对象；Cookie 请求默认旁路；Set-Cookie 不写入 |
| RULE-003 | 分离 `bypass_read`、`bypass_write`、`bypass_all`；bypass reason 可观测 | read bypass 仍可按规则写；write bypass 不污染旧对象 |
| RULE-004 | 规则模型参考 Cloudflare Cache Rules / CloudFront cache policies，但采用第一条匹配；v1 只支持结构化子集；表达式/正则/UA/Geo/Bot 不进入 v1 | 规则顺序确定；未匹配旁路；不存在表达式注入 |

### 4.3 存储（STORE）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| STORE-001 | Body 独立文件；元数据独立文件或 KV；哈希路径分片；schema version；临时文件同文件系统 | 启动扫描可识别所有对象；目录规模可控 |
| STORE-002 | 临时文件流式写入并计算大小/哈希；校验大小、完整性、取消；原子 rename；禁止注册半成品 | 任意阶段中断重启不命中半成品；磁盘满不损坏旧对象；同 Key 并发只有一个提交者 |
| STORE-003 | 支持 max_size/max_object_size；失效/超 Keep 优先淘汰，再 LRU；读取/更新中的对象有租约；磁盘不足停止写入 | 容量最终回到预算；并发读取不报文件句柄错误；淘汰可重试 |
| STORE-004 | 启动校验 schema、清理孤儿 Body、删除缺 Body 元数据、验证大小、按需校验 hash、恢复访问时间；仅在未来 PROBE 纳入版本时恢复探测时间；过期对象恢复为 stale | 正常/异常重启可恢复；损坏元数据不崩溃；不兼容 schema 有明确策略；PROBE 时间恢复仅在该增强纳入范围后验收 |

### 4.4 Validator 再验证（FRESH）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| FRESH-001 | 有 ETag 用 `If-None-Match`，否则 Last-Modified 用 `If-Modified-Since`；304 保留 Body 合并头；200 原子替换；404/410 按确认规则；5xx/超时保留旧对象 | 304 不丢 Body；200 替换后 hash/size 一致；5xx 不覆盖；validator 不跨 variant |

### 4.5 无 Validator 主动探测（PROBE）

> **状态：Abandoned（2026-12-17 范围收敛；原 Deferred from v1）。** D18 约束未来实现的探测方法，但该能力已不纳入项目范围，不再计划实现；v1 对无 Validator 的对象依靠 TTL；对象过期后由正常请求回源获取完整响应，不承诺在 TTL 内主动发现变化。实现前不得宣称具备 15--60 分钟变化发现能力。

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| PROBE-001 | 无 Validator 时用 GET + SHA-256；流式读取；受 max_download_bytes 限制；探测绕过缓存；失败不删除 | 同长度内容变化可检测；内容相同不重写；超限不提交部分结果 |
| PROBE-002 | EDF 调度；记录 LastProbeAt/NextProbeAt/Deadline/InFlight/Failures/Generation；可从持久化元数据重建；全局 rate/concurrency/带宽生效 | 执行顺序符合 EDF；重启不丢任务；超预算产生 `probe_sla_at_risk`；冷门对象不饿死 |
| PROBE-003 | 确定性自适应间隔：失败指数退避并封顶；频繁变化缩短到 min；长期稳定延长到 max；不得突破 min/max | 失败次数增加时下次探测单调后移并封顶；成功后计数清零/衰减 |
| PROBE-004 | 任务启动记录 Generation=g；只有当前仍为 g 且 lease 有效才能提交；提交后 g+1；PURGE/刷新使旧 lease 失效 | 延迟旧探测不能覆盖新响应；PURGE 后不能复活；并发刷新只有一个提交 |

### 4.6 Grace、Keep、源站错误（STALE）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| STALE-001 | FreshUntil 前正常返回；GraceUntil 前可 stale-while-refresh；HTTP 指令优先于 Grace；需验证的请求不得绕过 | 普通过期可 stale；must-revalidate 不直接 stale；Grace 到期必须验证/回源 |
| STALE-002 | Keep 只表示保留用于验证，不表示可继续提供；超 Keep 可清理 | Keep 内 stale 可用于 304；Keep 不延长可见新鲜度 |
| STALE-003 | 只对允许错误使用 stale（连接错误、超时、502/503/504；500 可配置）；401/403/404/410 永不 stale；受 max_stale 限制 | 503 按策略 stale；404/410 按删除；超 max_stale 不再提供；认证错误不被隐藏 |

### 4.7 并发与资源控制（CONC）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| CONC-001 | 同 Key 同时 MISS 只允许一个回源；等待者可取消；leader 失败后等待者可重试；不共享身份相关结果 | 100 并发同 Key 源站只收到一次 |
| CONC-002 | 同一对象最多一个 refresh；未来实现 PROBE 时同样需单任务 lease | refresh 为 v1 目标；PROBE 部分仅在可选增强纳入版本后验收 |
| CONC-003 | 队列有上限；低优先级可延后/丢弃；用户同步请求不被后台无限阻塞；指标暴露队列长度和丢弃数 | 慢源站下内存/goroutine 有界；队列满时请求仍可回源 |

### 4.8 HTTP 特殊行为（HTTP）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| HTTP-001 | 第一版 Range/206/If-Range 一律旁路；206 不存储 | Range 原样回源；206 不污染完整对象 |
| HTTP-002 | Upgrade/Connection: upgrade 旁路；101 不缓存；不改变 WebSocket 转发 | WebSocket 握手和双向帧与原版一致 |
| HTTP-003 | SSE、未知长度、长时间流式 Body 旁路；不得无界 `io.ReadAll`；允许缓存的有限 Body 流式落盘；断开时取消 | 大响应内存有界；SSE 不被缓存；中断不提交半成品 |
| HTTP-004 | 正确处理逐跳头；不保存/重放连接专属头；不篡改必要端到端头 | Connection/Transfer-Encoding 测试通过 |
| HTTP-005 | HEAD 可复用 GET 头；只更新允许的元数据；不得用空 Body 覆盖 GET；Vary/Cache-Control 语义一致 | 先 GET 后 HEAD、先 HEAD 后 GET、HEAD 头变化均有测试 |

### 4.9 管理（ADMIN）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| ADMIN-001 | 默认不启用远程监听；默认 loopback；远程必须认证；token 不写日志；PURGE/BAN 递增 Generation | 未授权 401/403；purge 后下次 MISS；在途刷新不能复活对象（PROBE 任务若未来实现也适用）；前缀 purge 只影响匹配对象 |
| ADMIN-002 | BAN 只支持 Host、路径前缀、规则标签等可索引字段；不得每次全盘扫描阻塞请求 | BAN 范围正确；大量对象时响应有上限 |

### 4.10 可观测性（OBS）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| OBS-001 | 可选 `X-Cache` 和 `Age`；状态命名参考 nginx：HIT/MISS/BYPASS/EXPIRED/STALE/UPDATING/REVALIDATED；默认关闭 X-Cache；不暴露路径/IP/源站 URL；不篡改源站 Cache-Control；不覆盖同名诊断头 | 开关正确；隐私字段不泄漏 |
| OBS-002 | 提供规范列出的 Prometheus 指标；标签低基数；禁止 URL/用户 ID/token | 关闭缓存时不影响原服务；计数与测试请求相符 |
| OBS-003 | JSON 日志包含 event、key hash、host（可脱敏）、result/reason、status、duration、bytes、generation、probe_attempt；不记录 Body/Cookie/Authorization/完整 query | 自动扫描日志测试通过 |

> **2026-12-18 实现补充（D58）：** 0.1.0 提供已实现的诊断响应头 `X-Cloudflared-Cache: HIT|MISS|BYPASS`（`observability.status_header` / `TUNNEL_CACHE_STATUS_HEADER`，默认 `true`）与静态结构化生命周期/存储/请求级日志，详见 `config-reference.md` §4.4。旧 T10 `X-Cache`/Admin/完整 metrics 仍为 `Abandoned`，不得混同；本补充不恢复其他已放弃范围。

### 4.11 生命周期与兼容（LIFE）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| LIFE-001 | 关闭时不 lookup、不写入、不启动探测、不启动 admin；直接使用原 RoundTripper | 与原版代理行为逐字段一致 |
| LIFE-002 | 目录不可用/元数据损坏/恢复失败时默认禁用缓存并记录错误，Tunnel 继续；不得半初始化（配置/规则类错误由 LIFE-005 覆盖） | 只读目录、磁盘满、损坏元数据故障注入通过 |
| LIFE-003 | 优雅关闭：停止新任务、有界等待写入、清理临时文件、不无限等待探测；重启可恢复 | SIGTERM 退出时间有上限；重启无半成品命中 |
| LIFE-004 | 缓存实现隔离在独立 package；上游接入最小化；记录上游 commit；关闭时不影响上游 | 上游升级后通过固定代理回归测试 |
| LIFE-005 | Cache 专属配置/规则/Engine/Store 初始化错误一律禁用 Cache 并记录静态 Warn，Tunnel 继续启动；不保留 fail-fast 例外；解析器保持严格；Cloudflared 自身配置错误不受影响（D55） | 每类错误均可启动 Tunnel；Warn 含 `component=cache event=cache_disabled reason=<枚举>` 且无敏感值；三态（未请求/有效但关闭/初始化失败）行为正确；CF 自身配置错误仍启动失败；Close 超时有界；日志 writer 失败不影响请求 |

### 4.12 GoToSocial 适配（GTS）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| GTS-001 | `/assets/*` 可缓存；默认尊重 `no-cache`，每次验证；只有显式 `ignore_origin_no_cache` 才用 TTL 直接命中 | 默认返回 304 验证路径；显式覆盖后 TTL 生效；覆盖仅限该规则 |
| GTS-002 | `/fileserver/*` 第一版默认 `enabled: false`，不产生任何读写 | 默认配置下 `/fileserver` 请求完全透传，指标显示 BYPASS |
| GTS-003 | 显式开启 `/fileserver/*` 时只对匿名请求读写；短 TTL/Keep；支持 PURGE；残留时间有界。主动探测失效属于可选 PROBE 增强，不是 v1 要求 | 带 Cookie/Authorization/Signature 的请求不读不写；TTL 到期后正常回源；残留不超过配置上限；PROBE 实现后另测 404/410 确认失效 |
| GTS-004 | S3 模式 302 + 预签名 URL + `private` 一律旁路 | 302 不写入；不跟随重定向；不缓存预签名 URL |
| GTS-005 | `/api/`、`/users/`、`/objects/`、`/.well-known/`、`/admin/` 默认绕过 | 默认配置下这些路径不产生缓存读写 |
| GTS-006 | 删除后的缓存残留时间必须可配置、可观测；v1 由 TTL/Grace/Keep 约束，未来启用 PROBE 时再纳入探测周期 | 删除测试中残留不超过配置上限；不得把未实现的主动探测计入 v1 保证 |

### 4.13 Cloudflare 响应头（CF）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| CF-001 | 仅对显式配置 `cloudflare_ttl` 的规则注入 `Cloudflare-CDN-Cache-Control`；不覆盖源站同名头；不修改源站 `Cache-Control` | 未配置规则不注入；private/no-store/Set-Cookie 不注入；源站已有同名头不覆盖 |
| CF-002 | 响应头不得影响本地 TTL；默认关闭；记录注入指标；文档说明它不能改变 Cloudflare 缓存资格 | 关闭时无该头；开启后仅目标响应出现；`CF-Cache-Status` 实测文档完整 |

### 4.14 上游跟踪（UPSTREAM）

| 编号 | 要求 |
| --- | --- |
| UPSTREAM-001 | 自动跟踪 Cloudflare 官方仓库（每日） |
| UPSTREAM-002 | 缓存引擎与上游代码隔离；`cache/` 不 import cloudflared 内部包 |
| UPSTREAM-003 | 上游变更自动创建同步 PR，不直接覆盖 main |
| UPSTREAM-004 | 自动构建和测试（含 `-race`） |
| UPSTREAM-005 | 自动检测接入点冲突和补丁扩散 |
| UPSTREAM-006 | 生成上游变更影响分析报告 |
| UPSTREAM-007 | 生成版本兼容性报告 |
| UPSTREAM-008 | AI 辅助分析和修复，但受权限边界约束 |
| UPSTREAM-009 | 依赖漏洞自动检查 |
| UPSTREAM-010 | 自动生成更新日志 |
| UPSTREAM-011 | 失败时阻止自动发布 |
| UPSTREAM-012 | 可追溯上游 commit 和补丁版本 |

### 4.15 静态缓存模型（STATIC）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| STATIC-001 | 默认只缓存显式配置的目录/路径/精确路径；未匹配默认 BYPASS；默认不缓存 HTML/JSON/API | 未配置路径零读写；显式目录可命中 |
| STATIC-002 | `X-Cache` 状态命名参考 nginx（HIT/MISS/BYPASS/EXPIRED/STALE/UPDATING/REVALIDATED），但不是兼容承诺 | 各状态有测试；默认关闭头部 |
| STATIC-003 | 支持缓存锁（singleflight）、后台更新、`use_stale`、条件再验证 | 并发只回源一次；stale/refresh 符合策略 |
| STATIC-004 | 不提供 `proxy_ignore_headers` 等价开关；不得仅凭文件扩展名决定缓存 | 不存在绕过源站 `private`/`no-store` 的配置；扩展名不单独构成规则 |
| STATIC-005 | Range/206 第一版旁路；v2 从已缓存完整对象提供 Range | v1 Range 原样回源；v2 206 正确 |
| STATIC-006 | 设计参考、与 cloudflared 的结合方式、与 nginx 的差异记录在 `static-cache.md` | 文档与实现一致 |

### 4.16 配置（CFG）

| 编号 | 要求 | 验收 |
| --- | --- | --- |
| CFG-001 | 所有静态缓存选项可通过环境变量配置，不依赖 YAML | 只用环境变量可完成目录缓存 |
| CFG-002 | 简单目录模式：`TUNNEL_CACHE_HOSTS`/`PATH_PREFIXES`/`PATHS`/`EXTENSIONS`/`TTL`/`GRACE`/`KEEP` 生成一条 `env-static` 规则 | 设置目录变量即可命中；未配置路径旁路 |
| CFG-003 | 复杂规则用 `TUNNEL_CACHE_RULES` JSON；严格解析、未知字段返回错误、规则数量/大小有上限（解析器保持严格） | 多规则生效；非法 JSON 时 Tunnel 启动、Cache 禁用，Warn `reason=config_invalid`（D55） |
| CFG-004 | 规则来源互斥，按来源存在判定（与文件内容无关）：simple 规则变量与 `TUNNEL_CACHE_RULES`、`TUNNEL_CACHE_RULES_FILE` 互斥；`TUNNEL_CACHE_RULES` 与 `TUNNEL_CACHE_RULES_FILE` 互斥；独立缓存文件来源（无论是否含 `rules`）与上述三种 env 规则来源互斥；`TUNNEL_CACHE_TTL`/`GRACE`/`KEEP` 维持 simple 规则变量身份；全局存储/观测变量对两者都生效 | 冲突时 Tunnel 启动、Cache 禁用，Warn `reason=config_conflict`（D55）；独立文件 + 标量 env 不报冲突且 env 覆盖；全局变量在两种模式下生效 |
| CFG-005 | 校验：简单模式至少提供路径前缀或精确路径；主机/时长/大小格式正确；`PATH_PREFIXES` 按边界匹配（校验逻辑不变，仍返回字段级错误） | 缺失/非法值时 Tunnel 启动、Cache 禁用，Warn `reason=config_invalid` 并指出字段名（不输出值）（D55） |
| CFG-006 | 配置来源分两层描述（D56）。文件选择优先级：`--cache-config` > `CLOUDFLARED_CACHE_CONFIG` > 不加载独立文件；CLI 只选择文件，不是字段层。字段合并优先级（低到高）：Default < 主配置 `cache:` < 独立缓存文件 < `TUNNEL_CACHE_*` 字段。D43 的 CLI 字段层保留：当前无逐字段 cache flag，该层为空；未来若新增逐字段 CLI flag，仍位于最高优先级。合并粒度按 D43：标量字段级覆盖（含 `enabled`）、rules 整体替换（显式空=清空）、合并后统一校验；配置非法按 D55 禁用 Cache 并 Warn，不阻断 Tunnel；不得记录敏感值 | 两层优先级分别测试通过（含独立文件 `enabled: false` + 环境变量 `true` → 开启）；日志无敏感值 |
| CFG-007 | 支持文件配置：`TUNNEL_CACHE_RULES_FILE`（JSON）和 `CLOUDFLARED_CACHE_CONFIG`（YAML），用于 10+ 站点或复杂规则 | 挂载文件可启动；文件变更重启后生效；文件缺失/不可读/解析失败按 D55 禁用 Cache 并 Warn（不阻止启动） |
| CFG-008 | 配置大小保护：内联 JSON 硬上限 64 KiB、警告 8 KiB；配置文件 4 MiB；规则数 1000；单规则 8 KiB | 超限时 Tunnel 启动、Cache 禁用，Warn `reason=config_too_large` 并提示改用文件；警告日志存在（D55） |
| CFG-009 | 可选的本地规则查看/校验/reload API，默认关闭；不接受远程配置下发 | 关闭时无端点；开启时只能读取本地文件；非法文件不切换；显式启用未实现能力按 D55 `config_unsupported` 禁用 Cache 并 Warn |
| CFG-010 | Cache 独立日志配置：`cache.logging` 的 `level`/`output`/`file`/`format` 四字段，YAML 与 `CLOUDFLARED_CACHE_LOG_LEVEL/OUTPUT/FILE/FORMAT` 逐字段覆盖；默认全继承（即注入的 cloudflared logger）；日志变量不构成 Cache 请求来源；脱敏策略与输出通道无关（金丝雀验收，见 docs/review/log-sites-config-design.md §7） | 默认继承行为不变；仅 level/output/format 单独覆盖均生效且不互相影响；Default<主配置<独立文件<env 逐字段优先级正确；非法值按 D55 禁用 Cache 并 Warn（reason=config_invalid，field=logging.*）；`format` 显式 + 输出继承报错；`output=file` 缺路径报错；文件不可打开回退继承并静态 WARN；Engine.Close 关闭日志文件；DEBUG 级金丝雀哨兵在全部输出通道不出现 |
| CFG-011 | 站点规则目录：`cache.sites_directory`（仅 YAML，绝对路径）；目录内直接子 `*.yaml`/`*.yml` 按 ASCII 序加载，不递归、拒绝符号链接、空目录/空文件合法、单文件 4 MiB 上限、站点规则追加在主/独立/env 规则之后（first-match 最低优先级）；仅启动加载，无热加载 | 加载顺序稳定；站点文件仅接受顶层 `rules` + 扁平规则 schema（与 TUNNEL_CACHE_RULES 一致），未知字段/非小写键/null 拒绝；重复规则名被统一校验拒绝；目录缺失按 D55 禁用 Cache 并 Warn（reason=config_unreadable）；主配置规则保持优先；原有 JSON/简单模式不受影响 |

## 5. 发布验收门槛

1. Cache disabled 回归测试通过。
2. 不同用户的私有响应不存在跨用户命中。
3. 304、200、404、410、5xx 语义正确。
4. 有 Validator 的对象按 HTTP 语义重新验证；无 Validator 对象在过期后由正常请求回源获取。周期性无 Validator 主动探测和同长度变化提前发现属于 Deferred PROBE，不是 v1 发布门槛。
5. 发布范围内实际实现的后台任务资源有界；PROBE 专用预算与队列验收仅在该增强纳入发布范围时执行。
6. Generation 防止旧任务覆盖新结果。
7. 崩溃恢复不会命中半成品。
8. WebSocket、SSE、Range 默认旁路且行为不变。
9. 日志和指标无敏感信息泄漏。
10. 配置文档和运维文档完整。
11. 上游补丁未扩散到白名单之外。
12. GoToSocial `/assets` 端到端验证通过；`/fileserver` 若未开启则确认零读写。
13. 静态缓存模型验收项通过：未匹配旁路、X-Cache 状态、cache lock、后台更新、use_stale、revalidate。
14. 环境变量简单目录模式和 `TUNNEL_CACHE_RULES` JSON 模式都通过集成测试，冲突配置被拒绝。

## 6. 变更控制

- 新增需求必须分配编号，并写入本文档。
- 与 `decisions.md` 冲突时，先更新决策状态。
- 任何安全原则的放松都必须经过维护者确认，并补充测试。
- 不得为了通过测试删除安全规则或测试用例。
