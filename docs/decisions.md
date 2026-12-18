# 架构决策记录（ADR）

> 状态图例见 `README.md`。任何实现不得绕过 Accepted 决策；Proposed 决策在确认前不得作为默认行为。
>
> **范围收敛（2026-12-17）：** 本文件保留全部 ADR 及其 Accepted/Proposed/Superseded 历史状态，不重写决策正文。未实现且不再纳入 0.1.0 的能力对应功能已标记 `Abandoned`（包括 D7/D8/D9/D18/D21/D22/D27 等描述的 Admin/探测/Cloudflare 头/自动同步中未实现部分，以及 ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）；不得据这些历史决策继续实施已 Abandoned 功能。当前功能状态见 [`feature-status.md`](feature-status.md)。

## 1. 决策总表

| 编号 | 决策 | 状态 |
| --- | --- | --- |
| D1 | 上游基线锁定 cloudflared 2026.3.0 | Superseded by D51 |
| D2 | 缓存接入点在 `proxyHTTPRequest` 的 `RoundTrip` 调用处 | Accepted |
| D3 | 配置以 Docker 环境变量 + JSON 规则为主，YAML 为兼容 | Accepted |
| D4 | 使用标准库文件存储，不引入嵌入式 KV | Accepted |
| D5 | 磁盘缓存跨重启恢复 | Accepted |
| D6 | Body 先提交、元数据后提交，Generation CAS | Accepted |
| D7 | 管理接口默认关闭，只监听 loopback，非 loopback 必须 token | Accepted |
| D8 | 探测 SLA 为“预算允许时尽力覆盖”，不承诺故障期保证 | Accepted |
| D9 | 404/410 连续 2 次确认后才失效 | Accepted |
| D10 | 301/308 第一版不缓存 | Accepted |
| D11 | 规则 TTL 只作为无显式新鲜度时的回退 | Accepted |
| D12 | 带 Cookie/Authorization 的请求默认读写旁路 | Accepted |
| D13 | `Accept-Encoding` 隐式参与缓存键 | Accepted |
| D14 | HEAD 只读 GET 缓存，不写入空 Body | Accepted |
| D15 | 第一版缓存 200/203/204；206/3xx 不缓存 | Accepted |
| D16 | scheme 解析顺序：`X-Forwarded-Proto` > `URL.Scheme` > `https` | Superseded by D50 |
| D17 | MISS 使用 leader 边转发边落盘、等待者提交后读文件的 singleflight | Accepted |
| D18 | 无 Validator 探测只用 GET + SHA-256，不依赖 HEAD | Accepted |
| D19 | 配置热更新后，探测通过 Orchestrator 解析当前 origin | Accepted |
| D20 | `/fileserver` 第一版默认关闭；显式 opt-in 才做匿名只读缓存 | Accepted |
| D21 | `Cloudflare-CDN-Cache-Control` 注入默认关闭、仅显式规则 | Accepted |
| D22 | 从第一天建立上游跟踪与自动同步 PR 机制 | Accepted |
| D23 | 单个组装后的 cloudflared 二进制/单容器，不引入旁路代理 | Accepted |
| D24 | `/assets` 可用 `ignore_origin_no_cache` 显式覆盖 `no-cache` | Accepted |
| D25 | S3 模式的 302 + 预签名 URL 一律旁路 | Accepted |
| D26 | 资源预算先按 128 MB 总 RSS 设计，32 MB 不作为稳定目标 | Accepted |
| D27 | 有 ETag/Last-Modified 时优先条件验证，无 Validator 才主动探测 | Accepted |
| D28 | 第一版 Range/206 一律旁路 | Accepted |
| D29 | 核心定位为静态文件/指定目录缓存；参考 nginx 等实现但不追求兼容；未匹配默认旁路 | Accepted |
| D30 | 第二版从已缓存完整对象提供 Range/206 | Deferred |
| D31 | 缓存规则独立于可远程下发的 ingress，但复用 host/path 匹配与 origin 解析 | Accepted |
| D32 | 配置规模策略：小规模用环境变量，10+ 站点用挂载文件；内联 JSON 64 KiB 上限 | Accepted |
| D33 | 规则顺序采用第一条匹配生效，不照搬 Cloudflare 的叠加/最后匹配胜出 | Accepted |
| D34 | TTL 模式（respect_origin/override_origin/clamp/status_ttl）整体作为后续增强；v1 规则 TTL 仅作无显式新鲜度时的回退（D11） | Proposed |
| D35 | cache key 的自定义 query/header/cookie 白名单作为后续增强；v1 保持安全默认 | Proposed |
| D36 | 不做云端规则控制台；可选本地 Admin 规则查看/校验/reload，默认关闭 | Proposed |
| D37 | 接入方式采用 Fork + 小补丁白名单；不使用 `-overlay` 全文件副本 | Superseded by D40 |
| D38 | 单文件规模门禁：源码 400/800 行，测试 600/1200 行；排除 `.build/`、`.git/`、生成文件；`cache/`、`scripts/` 等自有代码受检 | Accepted |
| D39 | 发布形态：发布仓库为 cloudflared Fork 本身（`cache/` 在仓库根）；产物发布到 GitHub Releases；镜像基于官方镜像固定 digest + COPY 自编译二进制 | Superseded by D41 |
| D40 | 仓库不保留上游代码；CI/发布时按 tag + commit 拉取上游，复制 `cache/`，应用 `patches/` 组装 | Accepted |
| D41 | 发布形态：独立组装仓库 + GitHub Releases + 官方镜像固定 digest + COPY 二进制 | Accepted |
| D42 | 缓存层与上游 Transport 的 Accept-Encoding 有效语义（含 D42b 缓存表示契约） | Accepted（2026-12-06） |
| D43 | 配置来源优先级的合并粒度（字段级覆盖 + ConfigLayer） | Accepted（2026-12-06） |
| D44 | v1 规则匹配仅限请求阶段属性；响应头规则匹配条件延期至 v2，响应侧安全检查由响应准入独立负责 | Accepted（2026-12-06） |
| D50 | v1 缓存身份使用固定 scheme 字面量（C1）；`X-Forwarded-Proto`/`URL.Scheme` 不决定 scheme；`keyDefaultPort=443`；`baseKeyVersion=v2` | Accepted（2026-12-11） |
| D51 | 上游基线切换为 cloudflared `2026.12.0` / commit `735442ba...` / Go `1.27.4`，取代 D1 | Accepted（2026-12-12） |
| D52 | T4 存储层设计冻结：Variant 独立文件、Metadata allowlist、原子发布、none/sync durability、单进程恢复与租约、Linux v1 | Accepted（2026-12-12） |
| D53 | T5 单请求 MISS 写入契约：`none→none`、`meta/full→sync`；HEAD/204 不写；EOF+长度+Trailer 校验后提交 | Accepted（2026-12-12） |
| D54 | T6 HIT + MISS singleflight 契约：只服务新鲜对象、HEAD 不读缓存、按完整 objectIdentity 合并、HIT 重算 Age、等待者上限为内部常量；HIT 复用请求准入、必释放读引用、singleflight 不承担正确性 | Accepted（2026-12-12） |
| D55 | Cache Best-Effort 失败策略：所有 Cache 专属配置/规则/Engine/Store 初始化错误只禁用 Cache 并 WARN，不阻止 Tunnel 启动；不保留 fail-fast 例外；解析器保持严格；Cloudflared 自身校验不变 | Accepted（2026-12-13） |
| D56 | CFG-006 配置来源接线：两阶段（文件选择 / 字段合并）；CLI 仅为文件选择器，D43 的 CLI 字段层保留但当前为空；空内容按 D43 第 4 条视为 `{}`（修实现偏差，不改 D43）；保留来源级 CFG-004 互斥；D55 错误边界不变 | Accepted（2026-12-15） |
| D57 | M0-DEC-1 配置与 T7 依赖决策冻结：MAX_STALE 方案 A；0.1.0 = M0 受控试点；PD-02 A（仅无 CE）；PD-04 Set-Cookie 不持久化；PD-05/PD-12/PD-14 确认既有保守行为；PD-17 fail-closed 不补 Date；PD-19 A（404/410 立即逻辑注销、无负缓存）；U-06/U-12 与 304 重新准入不变量 | Accepted（2026-12-15） |
| D58 | 诊断可观测性：`X-Cloudflared-Cache` 三态（HIT/MISS/BYPASS）默认开启、`status_header`/`TUNNEL_CACHE_STATUS_HEADER` 独立控制；清理源站伪造同名头且不入 metadata；旧 `x_cache_header`/T10 保持 `Abandoned`；补齐静态结构化日志（DEBUG 请求/再验证/写入/未存储，INFO 生命周期/恢复，WARN 存储只读/损坏/关闭未完成）且无敏感字段 | Accepted（2026-12-18） |

> 范围说明：D8/D9/D18/D19/D27 定义的是可选探测子系统将来实现时必须遵守的行为。它们的 Accepted 状态不代表主动探测属于 v1 发布要求；PROBE 延后至 v1 之后，除非维护者另行确认调整范围。

## 2. 关键决策说明

### D1 上游基线（Superseded by D51）

- 选择 `2026.3.0`（commit `d2a87e9`，`go 1.24.0`）。
- 原因：本机 Go 1.24.4；master 和 2026.12.0 都要求 Go 1.27.4。
- 后果：升级到 2026.5+ 需要先升级 Go toolchain；升级前必须跑代理回归测试。
- **2026-12-12：由 D51 取代。** 当前基线为 `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。

### D2 接入点

- 位置：`proxy/proxy.go` 的 `proxyHTTPRequest`，把 `httpService.RoundTrip(roundTripReq)` 改为 `p.roundTrip(httpService, roundTripReq)`。
- 原因：
  - 此时 WebSocket/Connection/UA 头已经设置，缓存能可靠识别 Upgrade；
  - 传入的 origin 是未包裹的 `HTTPOriginProxy`，探测不会递归进入缓存；
  - 不需要改 `ingress`、`connection`、Tunnel 协议。
- 禁止：在 `httpService.RoundTrip` 内部做缓存（URL 已被改写，键会失真）。

### D3 配置载体

- 首选环境变量；其次 `--cache-config` YAML；再次主配置 `cache:` 段。
- 简单静态目录模式使用独立变量：`TUNNEL_CACHE_HOSTS`、`TUNNEL_CACHE_PATH_PREFIXES`、`TUNNEL_CACHE_PATHS`、`TUNNEL_CACHE_EXTENSIONS`、`TUNNEL_CACHE_TTL/GRACE/KEEP`。
- 多规则/复杂条件使用 `TUNNEL_CACHE_RULES` JSON。
- 两套规则来源同时设置时启动失败；全局存储/观测变量对两者都生效。
- 原因：纯 token 部署通常没有 config.yml；Docker 单容器部署更适合环境变量。
- 后果：三种来源必须映射到同一个内部 `cache.Config`，并有一致的校验和优先级测试。

### D4 存储

- Body：独立磁盘文件。
- 元数据：独立 JSON 文件 + 内存索引。
- 不引入 bbolt/badger/Redis。
- 原因：单实例、对象数量几百到几千，标准库足够；减少依赖和许可审查。

### D6 原子提交与 Generation

1. 写 Body 临时文件并计算大小/哈希；
2. rename 到最终 Body 路径；
3. 写元数据临时文件；
4. rename 元数据；
5. 更新索引。
- Body 在元数据之前提交；崩溃只会留下可清理的孤儿 Body。
- 提交必须校验 `generation == expected` 且 lease 仍有效。
- PURGE、刷新、探测、用户触发更新都会递增 generation。

### D7 管理接口

- 默认 `enabled: false`。
- 默认只监听 loopback；非 loopback 必须配置 token 文件。
- token 常量时间比较，不写日志。
- PURGE/BAN 递增 generation，阻止在途任务复活对象。

### D12 Cookie/Authorization

- 默认请求带 Cookie、Authorization、Signature 时读写都旁路。
- 响应带 `Set-Cookie` 不存储。
- 只有显式 `allow_cookie_public` 规则才可能改变，且第一版不实现该例外。
- 原因：cloudflared 是共享入口，不能假设同一 URL 对不同用户返回相同内容。

### D13 隐式 `Accept-Encoding`

- 即使源站没有 `Vary: Accept-Encoding`，缓存 variant 也必须区分有效的编码协商，以避免不同表示串用。
- “有效值”不能未经验证地等同于缓存入口的原始请求头：锁定上游 `http.Transport` 在请求缺少该头时可能自动发送 gzip，并对自动请求的 gzip 响应透明解压。
- 实现语义由 D42（含 D42b 缓存表示契约，已 Accepted）定义：缺失/空 AE 旁路，非空 AE 按规范化完整协商指令构造变体。

### D17 singleflight

- leader 立即返回 tee Body，边转发边落盘；提交完成后唤醒等待者。
- 等待者从已提交对象读取；leader 失败/响应不可缓存时，等待者各自回源。
- 等待者数量有上限，避免无界排队。
- 不得把带用户身份的结果共享给其他用户。

### D19 热更新时的探测 origin

- 远程配置更新会重建 `httpService`、`transport` 和 `Proxy`。
- 缓存引擎不持有旧 origin；探测执行时通过 `Orchestrator.ResolveHTTPOrigin(host, path)` 取当前匹配规则的 origin。
- 原因：避免探测长期打到旧 origin 或已关闭的 transport。

### D20 `/fileserver` 缓存

- GoToSocial 本地媒体没有 Cache-Control/ETag/Last-Modified；官方文档又建议按 `private` 处理。
- 第一版默认 `enabled: false`，不产生任何读写。
- 若用户显式开启：
  - 只对无 Cookie/Authorization/Signature 的匿名请求读写；
  - 短 TTL（建议 5～15 分钟）、短 Keep；
  - v1 通过 TTL 和 PURGE 限制删除后残留；周期性主动 PROBE Deferred from v1；
  - 未来若实现 PROBE，404/410 按 D9 连续确认后失效，而非一次探测即删除；
  - 必须接受“删除后可能在 TTL 窗口内残留”的风险。
- 详细分析见 `gotosocial.md`。

### D21 Cloudflare 响应头

- 仅当规则显式配置 `cloudflare_ttl`、响应本身可公开缓存、且源站没有同名头时注入。
- 不修改源站 `Cache-Control`，不影响本地 TTL。
- 响应头不能改变 Cloudflare 的缓存资格；必须用 `CF-Cache-Status` 实测。

### D22 上游跟踪

- `cache/` 不 import cloudflared 内部包；接入代码只允许出现在白名单文件。
- 每日 CI 检查上游、尝试同步、构建、测试、race、白名单 diff，通过后创建 PR。
- 不自动合并、不自动发布。
- 详细流程见 `upstream-maintenance.md`。

### D24 `ignore_origin_no_cache`

- GoToSocial `/assets` 返回 `Cache-Control: no-cache` + ETag。
- 默认必须每次验证；只有规则显式设置 `ignore_origin_no_cache: true` 时才允许用 TTL 直接命中。
- 仅建议用于公开静态资源，并设置短 TTL。

### D25 S3 302

- `/fileserver` 的 S3 模式返回 302 + `private` + 预签名 URL。
- 第一版状态码白名单不含 302，且 `private` 禁止共享缓存，因此一律旁路。
- 要支持 S3 内容缓存，需要后续设计“重定向代理”，不在第一版范围。

### D29 核心定位

- 项目是静态文件/指定目录缓存，参考 nginx、Varnish、ATS、Souin、Trickster 等实现，但不追求 nginx 兼容；具体设计以 cloudflared 的 RoundTripper、ingress、配置和生命周期为准。
- 默认只缓存显式配置的目录/路径；未匹配规则一律旁路。
- HTML、JSON、API、登录/管理后台默认不缓存。
- 无 Validator 的 SHA-256 探测是可选扩展，默认关闭。
- 完整对照见 `static-cache.md`。

### D30 Range 规划

- 第一版：Range/If-Range 请求旁路，206 不存储。
- 第二版：缓存完整 200 对象后，从缓存对象提供单段/多段 Range，并校验 If-Range。
- 原因：Range 服务涉及边界、IF-Range、压缩和分片正确性，第一版先保证不返回错误内容。

### D31 与 ingress 的结合方式

- 缓存规则独立于 ingress，但复用同一套 host/path 匹配语义和 origin 解析。
- 不把 `cache` 字段放进可被 Cloudflare 远程配置覆盖的 ingress 规则，因为缓存策略属于本地安全/容量策略。
- 探测执行时通过 `Orchestrator.ResolveHTTPOrigin(host, path)` 取当前 origin。
- 第一版不实现 `ingress[].cache` 便捷写法；如果未来增加，它只作为本地配置糖，最终编译成同一套 `cache.rules`。

### D32 配置规模

- 1～3 个目录/站点：环境变量简单模式。
- 4～10 个站点：可用 `TUNNEL_CACHE_RULES`，注意转义。
- 10+ 个站点或每站点多条规则：用 `TUNNEL_CACHE_RULES_FILE` 或 `CLOUDFLARED_CACHE_CONFIG` 挂载文件。
- 内联 JSON 硬上限 64 KiB，8 KiB 警告；配置文件 4 MiB；规则数 1000；单规则 8 KiB。
- 原因：Linux 单个环境变量约 128 KiB、总量约 2 MiB，容量不是主要问题；可维护性、转义、环境可见性和更新方式才是。
- 第一版修改文件后需要重启，不做缓存配置热加载。

### D33 规则顺序

- 采用第一条匹配生效；未匹配默认 BYPASS。
- 不照搬 Cloudflare 的“可叠加、最后匹配胜出”，因为它会让最终生效值难以审计，安全旁路也可能被后续规则覆盖。
- 与 CloudFront 的 behavior 顺序、nginx 的“更具体优先”心智更接近。
- 如果未来确实需要叠加，可增加显式 `continue`，但不作为第一版。

### D34 TTL 模式（Proposed，后续增强）

- **v1 不实现 `ttl_mode` 字段**；规则 TTL 只在源站无显式新鲜度时作回退（D11），无 override/clamp 语义。随 T15（规则模型增强）评估，不阻塞 v1。
- 后续增强（实现前需先确认本决策为 Accepted）：`respect_origin`（默认，等价 v1 行为）、`override_origin`、`clamp`（min/default/max，参考 CloudFront）和 `status_ttl`（参考 Cloudflare）。
- 不照搬 CloudFront 的“min TTL > 0 可以覆盖 private/no-store”；本项目永远不覆盖 `private`/`no-store`。
- `no-cache` 只有显式 `ignore_origin_no_cache` 才可覆盖。

### D35 Cache key 自定义

- 第一版：host + path + query + Vary + 隐式 Accept-Encoding。
- 后续可选：query `ignore/allowlist/except`、额外 header 白名单、cookie 白名单、sort query。
- 任何放宽都必须显式配置，并记录高基数和缓存欺骗风险。
- 实现前必须单独做安全评审：自定义 key 直接影响共享缓存隔离与缓存欺骗面，不得为灵活性提前加入 v1。

### D36 在线规则配置

- 不做 Cloudflare 风格的云端控制台，也不接受远程配置下发。
- 第一版：环境变量/文件 + 重启。
- 可选 v1.1：`GET /cache/rules`、`POST /cache/rules/validate`、`POST /cache/reload`，只读取本地挂载文件并原子切换，默认关闭。
- 可选 v2：带 token 的规则 CRUD API、版本号和审计日志。
- 实现前必须单独做管理面安全评审：API 暴露面、认证、原子切换与回滚。

### D37 上游接入方式（Superseded）

> 已被 D40 取代：仓库不保留上游代码，改为 CI/发布时按 tag + commit 拉取并组装。以下为历史记录。

- 采用 Fork + 小补丁白名单。
- 需要改的上游文件约 5 个，实际 diff 预计 40-80 行；`cache/` 放在 Fork 模块内。
- 上游同步用 merge/rebase；CI 用 `git diff --name-only upstream/<tag>...HEAD` 检查白名单。
- 不使用 `-overlay` 全文件副本：5 个文件约 1723 行，副本重复、漂移、包发现/工具链/调试/构建复杂度都更高。
- 如果要求上游目录完全只读：用 `git worktree` + 同一组小补丁（patch 文件可放工作区根 `patches/`），仍然是补丁流程。
- 详细对比见 `file-size-gate.md` 第 6 节和 `upstream-maintenance.md`。

### D38 单文件规模门禁

- 源码 `.go`/`.sh`：>400 行警告，>800 行失败。
- 测试 `_test.go`：>600 行警告，>1200 行失败。
- 排除 `.build/`、`.git/` 和生成文件；`cache/`、`scripts/`、`.github/` 是自有代码，必须受检。
- 文件前 3 行 `filesize:allow <理由>` 可例外，但必须登记。
- 门禁只解决文件过大，不替代架构审查、测试和资源测量。

### D39 发布形态（Superseded）

> 已被 D41 取代：仓库改为独立组装仓库，不再是 Fork。以下为历史记录。

- 发布仓库就是 cloudflared Fork 本身，`cache/` 位于仓库根（`github.com/cloudflare/cloudflared/cache`）；本地布局 `upstream-cloudflared/` 对应这个仓库。
- 发布产物发布到 **GitHub Releases**：多架构二进制、`SHA256SUMS`、SBOM；发布说明含上游版本、缓存 schema 版本、配置变更、已知限制、回滚方式。
- 容器镜像可选：`FROM cloudflare/cloudflared:<tag>@sha256:<digest>` + `COPY` 自编译二进制，复用官方运行时（CA、非 root、ENTRYPOINT）。
- 不使用 submodule/umbrella 仓库，保证一次 checkout 即可复现构建与发布。
- 版本命名：`v<上游tag>-cache.<n>`，例如 `v2026.3.0-cache.1`。

### D40 上游组装模型

- 本仓库**不保存上游代码**，只保存 `cache/`、`patches/`、`scripts/`、`.github/`、`docs/`、`upstream.lock`。
- CI/发布时按 `upstream.lock` 的 tag + commit 拉取上游到 `.build/`（git 忽略），复制 `cache/` 到模块内，应用 `patches/*.patch`。
- 组装后校验 commit、白名单 diff、构建/测试；失败则停止并生成兼容性报告，不自动合并。
- 补丁应用失败是主要维护成本；补丁保持最少（5 个文件，40-80 行 diff），只做接入。
- 本地开发用 `scripts/assemble.sh <tag>` 生成组装目录；`cache/` 修改后重新组装即可测试。

### D41 发布形态

- 发布仓库是本项目的**独立组装仓库**（非 Fork），其中不含上游代码。
- 产物发布到 **GitHub Releases**：多架构二进制、`SHA256SUMS`、SBOM。
- 容器镜像可选：`FROM cloudflare/cloudflared:<tag>@sha256:<digest>` + `COPY` 自编译二进制，复用官方运行时。
- 版本命名：`v<上游tag>-cache.<n>`，例如 `v2026.12.0-cache.1`。

### D42 Accept-Encoding 与上游 Transport（Accepted，含 D42b 缓存表示契约）

状态：**Accepted（2026-12-06，维护者裁决）。** D42a 事实调查已完成（见下）；D42b 缓存表示契约按本节执行，是 T2/T3 实现的唯一 AE 语义依据。

事实（cloudflared `2026.3.0` + Go `1.24.4` stdlib；2026-12-06 D42a 实测，数据与夹具见 `phase0-recon.md` §4.4）：

> 基线提醒：以上事实采集于旧基线。D51 已把构建基线切到 `2026.12.0` + Go `1.27.4`；T5/T6 任何依赖 Transport 自动压缩/解压语义的实现前，必须在新基线上复验同一矩阵，不得直接沿用旧结论。

- `ingress/origin_service.go` 的 `newHTTPTransport` 未设置 `DisableCompression`（默认 `false`）。
- 请求缺失 `Accept-Encoding` 时，Transport 自动补 `gzip` 并对 gzip 响应透明解压：缓存层收到的响应被**删除 `Content-Encoding` 与 `Content-Length` 头**、`ContentLength=-1`、Body 为解压后明文（`resp.Uncompressed=true`）。
- 显式空值 `Accept-Encoding: ""` 与缺失等价：源站线上值变为 `",gzip"`，同样透明解压；空值不构成“显式声明”。
- 显式非空值（`gzip`、`identity`、`gzip;q=0`、`br, gzip`）不走自动解压分支：响应按线上表示原样交付，`Content-Encoding`/`Content-Length` 保留、`ContentLength` 为确切字节数——**包括源站违反协商**（`identity`/`gzip;q=0` 请求却返回 gzip）的情况，Body 原样是 gzip。
- 因此缓存入口的原始请求头 ≠ 源站线上请求头；仅把原始头加进 key 不足以证明 Vary 正确。

表示边界（D42b 必须回答的契约输入）：

缓存链路存在三个不同的表示协商点，Key、存储与回放必须基于同一套明确语义：

1. 客户端 → cloudflared 的请求表示协商（缓存入口看到的原始头）；
2. Go Transport → 源站的实际请求表示协商（缺失/空值会被自动补 gzip）；
3. Transport → 缓存层的响应表示（自动解压时 Body/`Content-Encoding`/`Content-Length` 已非源站原始表示）。

不能假设：入口头相同 ⇒ 源站请求相同；源站响应头相同 ⇒ 缓存 Body 相同；缓存 Body 相同 ⇒ 可安全回放。特别是透明解压后，缓存层拿到的响应头与 Body 已不处于源站原始表示状态。

存储表示问题（D42b 待决）：缓存是否只存储 Transport 最终交付的（可能已解压的）表示？若是，存储/回放时必须删除或重建 `Content-Encoding`、`Content-Length` 等表示相关响应头；若否，必须证明 Transport 自动解压不会破坏原始表示。命中判定不能仅由 Key 决定，还取决于存储表示、响应头与客户端协商能力（例：已存 gzip 表示、HIT 请求 `Accept-Encoding: identity` 是否可返回）。

维护者裁决（2026-12-06）：批准总体方案（保留 Transport 默认行为），**变体 Key 修正为保留 q 值与 wildcard 的规范化完整协商指令；此前评审中"按可接受编码集合归并"的建议废弃**。理由：RFC 9110 将 q 值定义为偏好权重而非仅接受/拒绝（`gzip;q=1, br;q=0.5` 与 `gzip;q=0.5, br;q=1` 非零可接受集合相同但偏好不同）；wildcard 不能展开为有限集合；仅按集合合并会丢失偏好并承担未经证明的共享假设。v1 主动接受命中率损失，换取简单可审计的变体隔离；未来如需共享优化，须以独立决策并附证据。

五项契约（最终裁决）：

| 契约 | 裁决 |
| --- | --- |
| 请求准入 | 缺失/空 AE 一律 BYPASS；非空 AE 严格解析，无法解析则旁路 |
| 变体 Key | 规范化完整协商指令，保留 q 值与 wildcard，不做跨指令集合合并 |
| 响应准入 | 独立检查完整 `Content-Encoding` 链 |
| 存储表示 | 存储 Transport 交付的原样字节，记录表示类型与响应表示元数据 |
| HIT 回放 | 按存储元数据重建，并二次检查可接受性；失败按 MISS 回源（含正常存储规则），不得直接绕过 Engine 其他职责，也不得返回不兼容对象 |

变体 Key 规范化规则：编码 token 转小写；去除无意义空白；q 值解析为规范数值（缺省 q=1）；按 token 排序；保留 `*`；保留显式 `identity`；保留 `q=0` 指令；同一 token 重复或冲突指令 → 旁路；解析失败 → 旁路。Key 关系示例：`gzip, identity` ≡ `identity, gzip`；`gzip` ≡ `gzip;q=1`；`gzip;q=1, br;q=0.5` ≠ `gzip;q=0.5, br;q=1`；`identity` ≠ `gzip;q=0`；缺失/空不生成 Key。

响应 CE 可接受性判定（RFC 9110 §12.5.3）：无 `Content-Encoding` 按 identity 处理；identity 默认可接受；`identity;q=0` 排除 identity；`*;q=0` 也排除 identity（除非有更具体的 identity 指令覆盖）；显式列出的编码仅 q>0 可接受；`Content-Encoding` 多字段值按 HTTP 字段列表规则解析并完整检查编码链。**区分两个判断**：协议可接受性（是否被请求 AE 或 wildcard 接受）≠ 实现支持范围（缓存愿意处理哪些编码）。客户端显式列出的未知合法 token 属于其声明接受的编码，不得以“未知”断言客户端不接受；v1 选择对未知编码一律 BYPASS 属于实现策略而非 RFC 结论，必须单独维护显式编码 allowlist，并测试 wildcard 与 allowlist 的交互。响应头非法、重复冲突或无法解析 → 拒绝存储；`Content-Length` 必须与实际存储字节数一致，源站声明值与实际 Body 不符 → 拒绝存储，不得盲目回放。

元数据中的 `representation` 是存储格式版本的一部分：未来改变 Body 表示必须有 schema 迁移或版本隔离，不得让旧对象被新代码误读。`representation: "wire"` 指 Transport 交付给缓存的 HTTP 响应 Body 字节（未经缓存层转码），不是 TCP 层原始字节；Transport 对自动请求 gzip 与透明解压的行为是本契约的固定背景事实，不由缓存代码自行推断。

D42b 契约必须作为整体实现与验收（五项不得拆开分批批准）：两个独立判断不得混淆——响应 CE 可接受性回答“该响应能否返回给当前请求的客户端”；变体 Key 回答“该响应能否与另一个请求共享”。响应编码校验是必要条件，但不能单独证明变体键正确。`ContentLength < 0` 只能挡住自动解压响应，不能替代表示安全校验。

实验分两层，不得混成一个大测试（失败可归因）：

- **第一层（D42a，已于 2026-12-06 完成）**：只验证锁定版本的真实 Transport——请求头实际变化、源站线上值、Body 是否解压、表示头的保留/删除、`ContentLength` 变化、gzip/identity/协议违规响应的实际结果。结果见 `phase0-recon.md` §4.4。
- **第二层（D42b，待做）**：用第一层的真实行为验证缓存契约——MISS 存储的表示、Key 能否区分表示、HIT 回放给不同 AE 客户端的正确性、不兼容客户端的处理、不确定时旁路。

M0 优先建议仍是**方案 B（保留 Transport 默认行为 + 保守旁路）**：只缓存能证明源站请求表示、缓存对象与客户端回放一致的请求；缺少证据时旁路。这不等于按原始 Header 字符串猜测。D42b 契约至少写明：

- 哪些请求允许缓存、哪些必须旁路；
- 缺失/空值/`identity` 等是否归入同一有效变体，Key 如何构造；
- 存储的 Body 属于什么表示，是否/如何重建表示相关响应头；
- HIT 如何构造响应头、如何校验客户端接受能力；
- 源站违反内容协商时旁路、拒存还是报错；
- 哪些不确定情况必须拒绝缓存。

未采纳的候选方案（记录）：

- **方案 A：** 缓存边界显式控制有效 `Accept-Encoding`；必须证明不把编码后的响应发给不接受该编码的客户端，且不会不当改变源站语义。当前不建议直接把 `identity` 写成默认请求头。
- **方案 C：** 禁用上游 Transport 自动压缩；这需要修改当前补丁白名单外的 `ingress/origin_service.go`，属于未来架构选项，必须先获准扩展补丁边界并做代理回归，不得作为 M0 的私自改动；且它只消除自动补头，显式 AE 协商的复杂性依然存在。
- **按可接受编码集合归并变体**（评审中曾建议）：因丢失 q 值偏好与 wildcard 语义被裁决否决（见上）。

未经测试修改请求头或上游 Transport 仍被禁止；AE 相关行为一律按本契约实现。

### D43 配置来源合并粒度（Accepted）

状态：**Accepted（2026-12-06，维护者裁决）。** CFG-006 来源顺序与合并粒度按本节执行。

合并粒度裁决：**字段级覆盖 + 规则列表整体替换**（整对象替换方案未采纳；追加/拼接默认禁止，避免改变 D33 第一条匹配结果）。

实现机制（2026-12-06 批准）：

- 采用**泛型 `Optional[T]{Set, Value}` + `ConfigLayer` + 前置严格校验 + 独立合并器**；不采用并行 set 位图，也不把最终运行时 `Config` 指针化。各来源解析为 `ConfigLayer`，按 CFG-006 优先级合并（CLI → env → 独立缓存配置文件 → 主配置 `cache:` 段 → 默认值），合并后统一 `Validate()`。
- 严格校验规则（**限定在缓存配置对象及其子树**，不得借机改变 cloudflared 主配置其他部分的解析行为）：
  1. JSON 重复键严格拒绝（不兼容 last-wins；前置校验与结构解码不得对同一输入采用不同解释）。
  2. 配置键严格匹配规范（小写）键名；JSON 的大小写不敏感回退匹配不得使用（`Max_Size` 应报错而非猜测）。
  3. null 在缓存配置子树内全局拒绝：`rules: null` 非法、`rules: [null]` 非法、`enabled: false` 合法显式设置、`rules: []` 合法清空；未提供字段表示继承低优先级。
  4. 空缓存配置文件视为 `{}`（仅针对缓存配置文件的约定，不代表主配置改变空文件处理行为）。
  5. 前置校验必须处理嵌套对象、数组、重复键和别名等边界，不得只扫描顶层字段。
- CLI 只有在 flag 被用户显式传入时才置 Set=true，内置默认值不得覆盖文件。
- ConfigLayer 与 Config 必须有反射同步测试，新增字段时防止漏掉解析和合并。

解析器探针结果（2026-12-06 证据，详见 `verification.md`；夹具 `docs/fixtures/cache-config-layer-probe_test.go.txt`）：Optional/`{Set,Value}` 机制可行——两侧解析器均能正确识别显式 false/0/空串与显式空列表。但三处必须纳入 D43 机制设计：(1) yaml.v3 对 `rules: null` 不调用 UnmarshalYAML、静默当未设置，YAML 路径拒绝 null 需先解码 Node 或其他层校验（JSON 路径可正确报错）；(2) JSON 重复键静默 last-wins（YAML 报错）；(3) JSON 键名大小写不敏感回退匹配（YAML 严格），需统一语义。另 `rules: [null]` 元素：YAML 静默丢弃、JSON 产生零值规则（被现有空名校验拦截），两侧解析层均不报错。

无论选哪种，都必须区分“未设置”“显式 false/零/空值”和“非法值”；尤其 `TUNNEL_CACHE_ENABLED=false` 覆盖低优先级 YAML `enabled: true` 已由 CFG-GATE-003 确认，D43 不得重新打开这项决定。规则来源之间仍遵守 CFG-004 的冲突规则，不得悄悄把两组规则拼接。规则数组是否整体替换或追加也须明确；追加会改变 D33 的第一条匹配结果，不得默认为 append。

2026-12-15 澄清：D56 接受 CFG-006 接线设计，**不改变**本节的字段层顺序（L356）、CLI 仅显式 flag 生效（L363）与空缓存配置文件视为 `{}`（L361）；CFG6-13 是修复实现与第 4 条的偏差，不是修改本决策。

验收测试须检查解析函数结果和真实 `prepareTunnelConfig` 最终交给 Engine 的 `Config`：逐对同字段优先级、部分来源只给一字段、规则来源选择、字段缺失/显式 false/零/空列表和非法值、校验发生在合并前还是合并后。维护者确认前可以写各来源独立解析/加载测试、门控路径测试，以及已 Accepted 的显式 false 测试；不得给未定义的跨来源部分配置写最终合并断言，也不得实现多来源 merge。

### D44 规则匹配仅限请求阶段（Accepted）

状态：**Accepted（2026-12-06，维护者确认）。** T2 运行时规则匹配按此实现。

背景：RULE-001 原文同时描述请求头和响应头条件，但 D33 规定规则在请求阶段按第一条匹配只执行一次；响应头在回源后才可知，无法参与该阶段的规则选择。若在响应阶段重新匹配，会破坏 D33 的确定性和可审计性，也使“未匹配默认旁路”的安全边界变模糊。

决策：

- **v1 的规则选择只使用请求阶段可用属性**：Host、路径前缀、精确路径、方法、请求头条件。规则匹配时机为请求阶段仅一次；第一条匹配（D33）与未匹配默认旁路不变。
- **响应头规则匹配条件不支持，延期至 v2**。不支持响应头规则匹配不等于不检查响应头：`Set-Cookie`、`private`/`no-store`、`Vary: *`、SSE、Trailer 等仍由统一响应准入（architecture §6.2，实现于 T3）独立执行，不因本收窄减少。
- **JSON 与 YAML 规则模式均支持 `request_headers`**，字段名与比较语义一致，保证所有正式配置入口能力对等（JSON 为 Docker 环境变量的主要入口）。匹配语义（大小写不敏感精确比较、多值处理）以仓库现有模型为准，运行时在 T2 实现。
- **v2 候选**：响应头附加写准入条件（如 `no_cache_if_response` 类字段，语义类似 nginx `proxy_no_cache`，只能收紧写入、不得绕过既有安全准入）。该字段**不进入 v1 schema**，仅在此记录设计方向；实现前必须另行决策并更新 `config-reference.md`。

### D50 v1 缓存身份使用固定 scheme 字面量（C1，Accepted）

状态：**Accepted（2026-12-11，维护者批准）。** 取代 D16。

背景：`X-Forwarded-Proto` 可被客户端提供，Edge 是否覆盖/剥离未证明（E-001/A-01）；入站 `URL.Scheme` 可能来自 HTTP/2 `:scheme`、连接层 `"http"` 回退或 QUIC 相对目标导致的空值。为避免不可信/不确定输入参与缓存身份，v1 采用固定 scheme 命名空间 token。

决策：

- Base Key 的 scheme 字段使用固定字面量 `keySchemeToken = "https"`；它是命名空间 token，不是请求真实协议。不读取 `X-Forwarded-Proto` 或 `req.URL.Scheme` 决定该字段；http 与 https 请求共享同一 token。
- `URL.Scheme` 仅做有效性检查：空值允许（QUIC 相对目标）；非空须大小写不敏感等于 `http`/`https`；其他非空值（含前后空白）旁路。不做空白裁剪。
- `X-Forwarded-Proto` 不参与请求准入、Base Key 或 Vary；任何值（缺失、合法、非法、空、重复、多值、未知）都不再触发旁路；仍按原代理行为原样转发给 origin。缓存层不修改请求/响应 Header。
- 端口默认值使用独立常量 `keyDefaultPort = "443"`，不把 `keySchemeToken` 传给 `defaultPortForScheme`。无端口与显式 `:443` 同键；`:80`/`:8080` 等保留为独立键。规则匹配的 `effectivePort` 同样使用 443；规则 `host:80` 只匹配显式 `:80`。
- `baseKeyVersion` 提升为 `v2`；v1 对象不可读取（当前无持久化对象，无迁移）。
- 假设 H1：同一 host/path 的 origin 表示不依赖 eyeball 的 http/https（origin 由 ingress hostname/path 选择）。本决策不证明 HTTP/HTTPS 响应普遍等价；需要 scheme 区分的部署必须禁用该 host 缓存或使用不同 hostname。
- 适用范围：cloudflared 进程内、由 ingress hostname/path 选择单一 origin 的 v1 缓存；不适用于旁路代理、多租户共享缓存或按外部 scheme 区分内容的部署。

影响：删除 `errKeyInvalidForwarded`/`reasonInvalidForwardedProto` 及相关旁路测试；更新端口归一化/规则匹配测试；新增 XFP/URL.Scheme 等价性与 Header 不变性测试。详细测试规格见 `docs/review/pd15-adr-proposal.md` §5。E-001 保留为信息性证据；A-01 retired。

### D51 上游基线切换为 cloudflared 2026.12.0（Accepted）

状态：**Accepted（2026-12-12，维护者批准）。** 取代 D1。

决策：

- 上游 tag：`2026.12.0`；annotated tag 对象 `cf9568565b199c1b9ad1d37422778837fed28886`；解引用 commit `735442ba3f83806cb7e9c350d94b1b3904de1638`。
- Go：`1.27.4`；本机默认 Go 1.24.4 时使用 `GOTOOLCHAIN=go1.27.4`（或安装同版本工具链）。
- `upstream.lock` 是该基线的唯一机器可读来源；组装脚本必须校验组装 HEAD 等于锁文件 commit。
- 所有当前操作文档、脚本、CI 使用该基线；带日期的历史审计/验证记录保留其原始基线，不回写。
- 实际验证：2026-12-12 在 `2026.12.0` / commit `735442ba...` / Go 1.27.4 上执行 `./scripts/verify.sh 2026.12.0` 通过，详见 `verification.md`。
- D42a 的 AE/Transport 事实采集于 `2026.3.0` + Go 1.24.4；不得把该事实直接当作 `2026.12.0` + Go 1.27.4 的运行时证明。T5/T6 任何依赖 AE 自动压缩/解压语义的实现前，必须在新基线上复验。

### D52 T4 存储层设计冻结（Accepted）

状态：**Accepted（2026-12-12，维护者批准）。** 仅冻结 T4 存储层，不授权 Engine 接线、HIT/MISS 或 T5+。

适用范围：单进程、Linux（含 WSL2 ext4）；Windows 上禁用缓存并 passthrough。多进程共享同一 cache root 不在 v1。

**1. 对象身份与布局**

- 对象键 = Base Key hash + Variant hash；Base Key 版本沿用 D50 `v2`；`variantHashVersion` 是独立版本空间，AE-only 冻结为 `v2`。
- 每个 Variant 独立元数据文件与独立 Body 路径：
  - `<root>/v1/meta/<k0:2>/<k2:4>/<baseHash>/<variantHash>.json`
  - `<root>/v1/bodies/<k0:2>/<k2:4>/<baseHash>/<variantHash>/<generation>.body`
- 路径只使用 hash，不暴露 URL/Path/Query。
- 旧完整 Vary 格式（`variantHashVersion=v1`）不读取、不迁移；启动时隔离或清理。

**2. Metadata allowlist**

- 允许：disk schema version、base key version/hash、variant hash/version、generation、revision、HTTP status、允许持久化的响应头、body length、body SHA-256、Content-Encoding、ETag、Last-Modified、freshness 所需时间、last access snapshot。
- 禁止：原始 URL/Path/Query、Cookie、Authorization、Signature、完整请求头、原始 Accept-Encoding、token。
- 响应头使用允许列表，不无差别持久化所有源站头。
- last access 以内存索引为主；metadata 只在提交/淘汰/优雅关闭等有界时机写快照，不为每次读取改写 metadata。恢复缺失/损坏时回退到 metadata mtime。

**3. 原子发布**

- 临时文件与目标同一文件系统；Body 临时写入 → 可选 fsync → rename；metadata 临时写入 → 可选 fsync → rename；索引只在 Body/metadata 长度、SHA-256、generation 配对校验通过后注册。
- Body 先发布，metadata 后发布；临时文件永不视为有效对象。
- 崩溃后允许丢对象，不允许命中半成品。

**4. Durability**

- 默认 `none`：只保证同文件系统 rename 的可见性原子；不承诺断电后的文件持久性；启动必须校验配对、长度和 SHA-256。
- 可选 `sync`：显式承担文件与父目录 fsync 的持久性保证。
- 不得把 `none` 描述为具备断电持久性。

**5. Recover / lease / index**

- Store 在 Recover 完成前不 Ready。
- 启动扫描：临时文件、孤儿 Body、缺 Body 的 metadata、损坏 JSON、长度/hash 不符、schema 不兼容 → 隔离或清理，不注册。
- 旧对象若已过期，恢复为 stale，不得恢复为 fresh。
- 恢复失败按 LIFE-002：禁用缓存、记录错误、Tunnel 继续 passthrough。
- 单一写租约按 `baseKey||variantHash`；读租约通过打开 fd 保持，淘汰/替换/删除必须等待租约归零。
- 内存索引不是权威数据源，必须可从磁盘重建；分片是实现细节，不作为验收合同。

**6. 非目标**

- 不解决 PD-02/PD-12/PD-17/PD-05/PD-19；T4 只预留 `Content-Encoding` 表示字段，CE 支持集合由后续阶段决定。
- 不实现 HTTP 准入、304、stale、singleflight、Admin、指标、Engine 接线、HIT/MISS。

### D54 T6 HIT + MISS singleflight 契约（Accepted）

状态：**Accepted（2026-12-12，维护者批准）。** 仅冻结 T6 的读取路径与并发合并契约，不授权 304/再验证、stale、失效、Range、Admin/指标/X-Cache 或新增配置字段；实现为后续 TDD 任务。

适用范围：`cache/` 内 GET 的 Store lookup、新鲜 HIT 回放与同 Variant MISS 合并；不改变 D14/D15/D17/D53 的状态。

**1. 服务范围（F1）**

- 只服务新鲜对象：`serviceable(now) = !Revalidate && !FreshUntil.IsZero() && now < FreshUntil`。
- 过期、`no-cache`/需 revalidate、stale（含 grace）→ 视为 MISS 回源；读路径不删除对象。
- 不发 304、不做 stale-while-refresh（属 T7/T8）。

**2. HEAD（F2）**

- T6 不读缓存：HEAD 直接回源，不 lookup、不写。
- 如需 HEAD 由 GET 元数据提供，列入后续独立任务。

**3. 合并键（F3）**

- singleflight 分组键为完整 `objectIdentity`（BaseKey + Variant），不是 BaseKey。
- AE-only 下 Variant hash 仅取决于规范化请求 `Accept-Encoding`。

**4. HIT 合成（F4）**

- 回放 metadata allowlist 内的端到端响应头，并经 `filterResponseHeaders` 二次过滤。
- 设置 `Content-Length` 头与 `resp.ContentLength`；按架构 §7 重算 `Age`，不复用存储值。
- `X-Cache` 保持默认关闭（属 T10）。

**5. 等待者上限（F5）**

- 等待者上限为内部常量（不新增配置字段）；超上限直接 bypass 回源，不返回 503。

**6. 三个实现边界**

1. **HIT 必须再次检查请求准入**：不能仅凭 BaseKey+Variant 命中就返回；Authorization、Cookie、方法及其他既有 bypass 条件仍然有效（复用 T2 请求准入结果）。
2. **读取必须正确释放 T4 读引用**：正常读完、提前关闭、读取出错都必须释放，不得因 HIT 被客户端中断而阻塞 Evict/Invalidate。
3. **singleflight 不承担缓存正确性**：仅减少同 Variant 重复回源；leader 提交后等待者重新 lookup，leader 失败/未提交时等待者自行回源，等待者取消不影响 leader，超上限 bypass 不返回 503，**不允许等待者复用 leader 的响应 Body**。

**7. 非目标**

- 不实现客户端条件请求与 304、stale serving、Range、失效、Admin/指标/X-Cache、新配置字段。

### D53 T5 单请求 MISS 写入契约（Accepted）

状态：**Accepted（2026-12-12，维护者批准）。** 仅冻结 T5 单请求写路径，不授权 HIT/MISS、lookup、singleflight、304、stale、Range 或失效；Engine 对读取仍是 passthrough。

适用范围：`cache/` 内的单请求 MISS 写入；不改变 D14/D15 的状态。

**1. durability 映射**

`Config.Durability` 到 T4 Store `durabilityMode` 的映射冻结为：

| Config.Durability | Store durability | 语义 |
| --- | --- | --- |
| `none` | `none` | 只保证同文件系统 rename 可见性，不承诺断电持久性 |
| `meta` | `sync` | 使用 T4 已实现的完整同步流程，保证不弱于配置要求 |
| `full` | `sync` | Body、Metadata 及相关目录同步 |

- 0.1.0 中 `meta` 可能执行比最低要求更强的同步；这是为了避免配置承诺高于实际保证。
- 不在 T5 扩展 T4 durability 实现；将来有性能证据再拆分 metadata-only 与 full。

**2. HEAD / 204**

- T5 不缓存 HEAD：不写入 Store。
- T5 不缓存 204：不写入 Store，也不创建空 Body 对象。
- GET 继续由既有准入判断；200/203 在满足既有准入与其他缓存条件时可进入写入流程。
- 不为支持 204 空对象增加新的 Store 状态或特殊处理。D14/D15 的状态不变；若 v1 最终需要缓存 204，必须另行排期实现。

**3. 提交与错误隔离**

- 只有完整读到 EOF、写入长度等于 `Content-Length`、Trailer 复查通过后，才调用 T4 提交原语。
- 客户端提前关闭、origin 读错、长度不符、Trailer 复查失败、超 `max_object_size`：abort，不提交。
- 缓存侧写失败、容量不足、关闭/取消不得截断、替换或修改 origin 的 Status/Header/Content-Length/Body。
- 不改变响应语义；不开放 HIT/MISS；不增加缓存读取路径。

### D55 Cache Best-Effort 失败策略（Accepted）

状态：**Accepted（2026-12-13，维护者批准）。** 已同步修订 `requirements.md`（CFG-003/004/005/008，新增 LIFE-005）、`implementation-plan.md`、`architecture-review/03-cloudflared-integration.md`、`config-reference.md` 与审查登记册。**生产代码实现尚未授权**，另行安排。

**1. 背景与原则**

Cloudflared First / Cache Best-Effort：Cache 是可选功能，任何 Cache 专属故障都不得成为 Cloudflared 的单点故障。此前 CFG-003/004/005/008 要求“配置错误启动失败”，与本原则冲突；本决策显式取代这些条款中 **Cache 专属** 的启动失败语义。

**2. 决策**

所有 Cache 专属配置错误——无论来自配置文件、JSON/YAML、环境变量、来源冲突、参数校验、超出限制，还是显式请求尚未实现/不受支持的 Cache 功能——一律：**记录 WARN、禁用 Cache、Tunnel 继续正常启动**。不得 fail-fast，不得静默。

解析器保持严格：`cache.FromEnv` / `cache.Load` / `Config.Validate` 仍返回错误；由 Tunnel 集成层识别为 Cache 专属错误后降级。**“保留严格校验”不等于“必须启动失败”。**

**3. 不变量**

- Cloudflared 自身配置错误仍按原规则 fail-fast；D55 不扩大也不缩小其校验范围。
- 运行时故障（读写失败、HIT 打开失败、panic）继续 bypass/回源（LIFE-002）。
- LIFE-001/003/004 不变。
- 不改变 Cloudflared 日志基础设施与全局过滤；D55 只新增启动期 WARN。

**4. 失败分类（全部降级）**

| 类别 | 示例 | `reason` |
| --- | --- | --- |
| 配置不可读 | 规则/YAML 文件缺失、不可读 | `config_unreadable` |
| 配置非法 | JSON/YAML 解析失败、`Validate` 失败、参数格式错误 | `config_invalid` |
| 来源冲突 | 同时设置 `TUNNEL_CACHE_RULES` 与文件等 | `config_conflict` |
| 超出限制 | 内联 64 KiB、规则数 1000、单规则 8 KiB、文件 4 MiB | `config_too_large` |
| 显式请求未实现/不受支持能力 | `probe.enabled=true`、`admin.enabled=true`、`allow_cookie_public=true`、`assume_public_media=true`、非空 `cloudflare_ttl`、显式 `metrics=true` | `config_unsupported` |
| Store 初始化/恢复失败 | 目录不可写、磁盘满、权限、损坏 | `store_init_failed` |

`reason` 为静态枚举，不包含配置值、路径、URL 或任何敏感内容。

**5. 三种运行状态（必须区分，不得合并）**

| 状态 | Engine | Proxy 行为 |
| --- | --- | --- |
| 未请求 Cache | 不创建 | 原版 passthrough |
| 有效配置但 Cache 关闭 | **保留 Engine**（sampler 需要） | 不缓存 |
| Cache 初始化失败（含配置/Store） | 不创建，不注入半初始化 Engine | 原版 passthrough |

“有效但关闭”是用户显式关闭，sampler 仍依赖 Engine（`cache/engine.go:80-92`），不得与“初始化失败”合并处理。

**6. 显式性判定（实现约束）**

`config_unsupported` 只能由**用户显式设置**触发，不能由默认值触发。已确定采用**显式设置标记**，**不改变现有默认值**：

- 解析层必须记录每个可触发 `config_unsupported` 的字段是否被显式设置（环境变量、YAML、JSON 及其他来源统一记录）；
- 只有显式设置为“请求未实现能力”的值才归类为 `config_unsupported`；
- 未设置时使用现有默认值，不触发降级。

不得因默认值导致所有缓存被禁用。

**7. 日志契约**

启动期一次性：`component=cache event=cache_disabled reason=<枚举> source=<env|json|file|yaml>`，可选 `enabled_requested=<bool>`。禁止输出配置值、完整路径、URL、Cookie/Authorization、Body、token。运行时决策日志保持 Debug + 静态 reason。

**8. 验收（AC-F1）**

1. 每类 Cache 配置错误 → Tunnel 启动、Cache 禁用、WARN 含静态 `reason`、无敏感值。
2. Store 初始化失败 → 同上，且不注入半初始化 Engine。
3. Cloudflared 自身配置错误仍启动失败（回归）。
4. 三种状态的 Proxy 行为分别正确（passthrough / 不缓存 / passthrough）。
5. 运行时读/写失败回源，客户端正文不截断。
6. Close 超时有界，Orchestrator 关闭完成（最小 `cacheCloser` 测试接缝，仅用于测试隔离）。
7. 日志 writer 失败不影响请求与 CF 日志。

测试设计见 `docs/review/d55-f1-test-design.md`。

**9. 明确不在本决策范围**

- 读取完整性（HIT 时 `BodyLength` 与实际文件大小不一致可能短读）：独立登记为 **F8**，后续 T 阶段处理，不并入 F1。
- Cache 独立日志级别 / 独立 Logger：T7b。
- 未实现能力本身：不因本决策而实现。

**10. 与既有文档/决策的关系**

本决策取代 CFG-003/004/005/008 中“Cache 专属配置错误必须启动失败”的部分，以及 `implementation-plan.md` §23.2 的对应表述、`architecture-review/03-cloudflared-integration.md` 的“配置错误失败启动”。MD-07/H-09 的 fail-fast 建议对 Cache 专属配置不再适用；但“不得静默接受”的要求保留，改为显式 WARN + 禁用 Cache。Cloudflared 自身配置的 fail-fast 不变。

### D56 CFG-006 配置来源接线（Accepted）

状态：**Accepted（2026-12-15，维护者批准）。** 接受 CFG6-01～CFG6-13；**仅冻结设计与文档契约，不授权编码或测试**。明细见 `docs/review/cfg006-decisions.md`，设计见 `docs/review/cfg006-design.md`。

**1. 两阶段来源**

- **文件选择**（只决定独立文件路径，不提供字段值）：`--cache-config`（非空）> `CLOUDFLARED_CACHE_CONFIG`（非空）> 不加载；`--cache-config ""` 视为未设置；选中文件读取/解析失败按 D55 降级，不回退另一选择器。
- **字段合并**（低到高）：内置默认值 → 主配置 `cache:` 段 → 独立缓存文件 → `TUNNEL_CACHE_*`；rules 整体替换（显式空列表清空），不做追加。

**2. 与 D43 的关系（不修改 D43）**

- D43 L356 的字段层顺序（CLI → env → 独立缓存配置文件 → 主配置 `cache:` → 默认值）**保持不变**。
- CLI 字段层保留；当前没有逐字段 cache CLI flag，该层为空；`--cache-config` 是文件选择器，不属于字段层，D43 L363 的“仅 flag 显式传入才置 `Set=true`”仍成立。
- `Enabled` 是普通字段，按层序覆盖；`TUNNEL_CACHE_ENABLED` 本身不构成 payload source（CFG6-04）。

**3. 与 D43 空文件条款的关系（修实现偏差）**

- D43 L361「空缓存配置文件视为 `{}`」**不变**。CFG6-13 修复实现与该条的偏差：空内容（仅 `0x20`/`0x0A`/`0x0D`）按 `{}` 处理；`---` 短路为空层；仅注释（无文档）→ `CFG-007`；单独 `...` 是语法错误 → `CFG-007`；未知顶层键、扁平写法、语法错误仍拒绝。
- 空内容判定只有一处权威实现；`ParseYAMLConfig`（返回 `Config`）与 standalone 入口（返回 `ConfigLayer`）共享该判定并各自构造返回类型；`FromEnv` 与新链路语义一致；阶段 A 只读取一次文件。

**4. 与 CFG-004 的关系**

- 保留现有规则来源互斥的**来源级**判定（与文件内容无关）：独立文件来源与 simple 规则变量 / `TUNNEL_CACHE_RULES` / `TUNNEL_CACHE_RULES_FILE` 互斥；env 层内部三种规则来源互斥。
- 独立文件与非规则 env 标量字段可合并；主配置 rules 可被更高层整体替换，不报 CFG-004。
- `TUNNEL_CACHE_TTL`/`GRACE`/`KEEP` 维持 `simpleSet` 身份。
- `requirements.md` CFG-004 仅为文本对齐，实现行为不变；既有冲突测试必须保留。

**5. 错误与日志**

- 主配置整体 YAML 错误 → fail-fast；`cache:` 子树错误、独立文件错误、env 错误 → D55 降级；Store 初始化失败不注入半初始化 Engine。
- 来源解析顺序 main → standalone → env，首个失败停止并决定 `reason`。
- `TUNNEL_CACHE_*` 与 `--cache-config` 在 `logClientOptions` 脱敏（M0 必做）。

**6. 实施状态**

- 编码、测试计划拆分、`--cache-config` flag 与补丁 0002/0005/0006 修改均**未授权**，需另行授权。
- 不在本决策范围：T7/304、T8/T10/T14、PROBE、发布流程。

### D57 M0-DEC-1 配置与 T7 依赖决策冻结（Accepted）

状态：**Accepted（2026-12-15，维护者批准）。** **仅冻结决策与文档，不授权生产代码或 T7 编码；不修改既有 Accepted ADR（D1–D56）。** 明细见 `docs/review/m0-dec-1-decision-freeze.md`。

**1. MAX_STALE 方案 A**

- 保留 D55 / PD-07 与 `ExplicitUnsupported` 行为不动。
- M0 试点配置**不显式设置** `TUNNEL_CACHE_MAX_STALE`；任何显式值（含 `0`）仍按 `config_unsupported` 降级。
- 默认 `30m` 不等于 stale serving 已启用或已实现；当前无 stale 运行时消费点。

**2. 0.1.0 / M0 范围（沿用既有裁决）**

- 0.1.0 是 M0 受控试点，不是完整 v1；必须标明 Experimental/Pilot；M0 通过不等于公开发布许可。
- 采用 M0 专用验收门禁；完整 v1 功能（T8 stale、T9 PROBE、T10 Admin/指标、T14、后台刷新/use_stale 等）不属于 M0。
- 本项不重新开放范围二选一。

**3. PD-02 内容编码（方案 A）**

- M0 仅存储**无 `Content-Encoding`** 的响应；任何 CE（含 `identity`、`gzip`、多值、空值）继续 `undecidable`/旁路。
- gzip 支持延后；需先解决 D42b 的 `representation`/schema 缺口（当前 metadata 有 `metadata_format`/`content_encoding`，无显式 `representation`）。
- E-003 仍未完成，不得宣称证据充分；PD-02 的证据状态保持 `needed`（证据缺口已按登记册 `evidence_gap_acceptance` 记录）；不得把请求 AE variant 支持与响应 CE 存储支持混为一谈。

**4. PD-04 304 `Set-Cookie`**

- `Set-Cookie` 永不写入共享对象元数据；不允许在后续 HIT 重现。
- 内部源站返回 304 后，客户端最终收到的仍是缓存对象对应的正常响应，而不是因为内部验证而直接收到 304。
- 源站 304 的 `Set-Cookie` 仅允许附加到本次触发验证的客户端最终响应，并经 hop-by-hop 过滤；不得附加给其他请求或后续 HIT。
- 以上是项目行为契约，不宣称是 RFC 9111 的强制要求。
- 当前无 T7 再验证代码；实现与测试（`TC-C4-304-06`、`TC-D4-REVAL-05`）留待 T7。PD-04 的证据状态保持 `needed`（E-003 / GTS 304 采样尚未完成）。

**5. PD-05 请求 `no-store`**

- 正式接受现有请求 `no-store` 读写旁路；非法请求 Cache-Control 保守旁路（读旁路是项目策略，不表述为 RFC MUST）。
- 现有 `cache/policy.go` 已实现，无需修改。

**6. PD-12 qualified `private`**

- 正式接受现有保守行为：任何 `private`（含 qualified 形式）整条不存；不做字段级剥离。

**7. PD-14 客户端条件请求**

- 正式接受客户端条件请求全旁路；缓存自发再验证独立处理。
- 现有 `cache/hit.go` 已实现客户端条件旁路，无需修改。

**8. PD-17 非法 Date**

- 保留现有 fail-closed：缺失 Date 用接收时间参与 freshness/Age 计算；空、非法、多个 Date 仍 `undecidable`。
- 暂不自动生成 Date 响应头。
- 本项是项目保守选择，不构成“符合 RFC 9111”的结论；对外声称 RFC 合规前需核对 RFC 9111 文本。

**9. PD-19 404/410（方案 A）**

- 重新验证收到 404/410 时立即逻辑注销旧对象（退出可服务集合），不做负缓存。
- 不采用 D9 的两次确认（D9 属可选探测子系统/后续）。
- RCP-05 保持 `draft`；本轮不修改 `requirements.md`；需求文字修订留待独立 RCP 审查。

**10. U-06 / U-12 Vary 变化与 304 重新准入不变量**

- 304 新增非 AE 的 `Vary` 时，旧对象退出可服务集合；不创建新 variant；不立即删除 Body。
- T7 强制不变量：304 合并后的对象必须重新经过与新存储对象一致的响应准入、完整性与 freshness 检查（`Cache-Control`、`Vary`、`Set-Cookie`、`Content-Encoding`/representation、`Content-Length`、validator、`Age`/`Date`/`Expires`）；不能只合并少量头直接更新 metadata。

**11. 边界**

- 本轮仅冻结决策与文档，未修改生产代码、测试、补丁、`.build/`、脚本或 `requirements.md`。
- T7 实现与测试另行授权；其他开放决策（PD-06B、PD-08、PD-09、PD-11、PD-13、PD-20）保持原状态。

### D58 诊断可观测性（Accepted）

状态：**Accepted（2026-12-18，维护者在 0.1.0 实机测试准备阶段批准）。** 仅增强诊断可见性，不扩大缓存功能范围，不恢复 T10 `X-Cache`/Admin/完整 metrics。

**1. 诊断响应头**

- 标头名 `X-Cloudflared-Cache`，仅定义三态：`HIT`（响应体由本地缓存对象提供，含内部 304 再验证后使用本地 Body）、`MISS`（请求符合缓存处理条件但未命中，响应由源站提供；不表示写入一定成功）、`BYPASS`（请求未执行正常缓存查找，如未匹配规则、身份/安全旁路、Range、缺少/非法 AE、HEAD/客户端条件请求）。
- 缓存未启用或 Engine 未创建时不添加标头，保持原透传；源站伪造的同名头（不区分大小写、含多值）在缓存启用路径上必须清理；该头不进入 metadata allowlist、不落盘、不随 304 合并重放。
- 配置为独立字段 `observability.status_header` / `TUNNEL_CACHE_STATUS_HEADER`，bool 默认 `true`，显式 `false` 仅关闭标头而不关闭缓存；不新增 `*Set` 显式拒绝逻辑，因为该能力已实现。
- 旧 `x_cache_header` / `TUNNEL_CACHE_X_CACHE_HEADER` / `X-Cache` 属已 `Abandoned` 的 T10，保持原行为（显式 `true` 仍按 D55 禁用缓存），不得复用或复活。

**2. 结构化日志**

- 只使用静态枚举字段与现有脱敏 host / 诊断 `cache_key_hash`；禁止路径、完整 query、Cookie、Authorization、Signature、Body、token、错误原文与任何配置值。
- `DEBUG`：请求决策（现有 `cache_request`）、`cache_revalidate`（304/200/203/4xx/5xx/origin_error 与静态 reason）、`cache_response_not_stored`（响应准入/新鲜度/快照/写入门禁原因）、`cache_write`（committed/aborted/capacity_rejected/write_failed 与静态 reason）、`cache_origin_error`。默认 cloudflared `info` 会过滤这些请求级日志，实机测试使用 `--loglevel debug` 或等价诊断级别。
- `INFO`：`cache_store_ready`（对象数、恢复清理计数、writable，无路径）、`cache_storage_state` 恢复可写、`cache_close` 完成摘要；`WARN`：`cache_disabled`、`cache_object_corrupt`、存储进入只读（`disk_space`/`disk_quota`）、`cache_close` 未完成（timeout/canceled/error）。
- 日志与标头互相独立：关闭标头仍保留日志；默认日志级别过滤 DEBUG 时 INFO/WARN 仍能说明启停、存储故障与降级。

**3. 边界**

- 不改变响应 Body、状态码、`Cache-Control`、既有 HIT/MISS/再验证语义或关闭流程；不新增后台 goroutine；不恢复已 `Abandoned` 的 T8/T9/T10/T14/T15 范围。
- 本决策只记录已批准的诊断增强；发布/实机验证仍按既有门禁与授权执行。

## 3. 已确认的决策（2026-12-05）

以下 6 项由用户于 2026-12-05 确认“全部按推荐”，状态改为 Accepted；实现必须按“推荐”列执行。

| 编号 | 决策 | 状态 |
| --- | --- | --- |
| D8 | SLA：预算允许时尽力覆盖，暴露 `probe_sla_at_risk`，不承诺绝对时限 | Accepted |
| D9 | 404/410 连续 2 次、间隔 ≥1m 才失效 | Accepted |
| D10 | 301/308 第一版不缓存 | Accepted |
| D20 | `/fileserver` 默认关闭；显式 opt-in 才匿名只读缓存 | Accepted |
| D21 | `Cloudflare-CDN-Cache-Control` 注入默认关闭 | Accepted |
| D24 | 覆盖 `/assets` 的 `no-cache` 默认关闭，只做 304 验证 | Accepted |

2026-12-06 增补：D42（含 D42b 缓存表示契约）、D43（ConfigLayer 合并机制）、D44（规则匹配仅限请求阶段）经维护者裁决/确认改为 Accepted，见表 1 及第 2 节。

以下仍为 Proposed；D34-D36 为后续增强：

| 编号 | 决策 | 状态 |
| --- | --- | --- |
| D34 | TTL clamp / status TTL | Proposed（v2） |
| D35 | cache key 自定义 query/header/cookie 白名单 | Proposed（v2） |
| D36 | 本地 Admin 规则查看/校验/reload | Proposed（可选 v1.1） |

## 4. 决策变更流程

1. 新增/修改决策时，先在本文档添加记录，状态写 `Proposed`。
2. 说明影响的文件、测试和兼容性。
3. 经维护者确认后改为 `Accepted`。
4. 同步更新 `requirements.md`、`config-reference.md` 和相关测试。
5. 不得在代码注释或提交信息里引入未记录的决策。
