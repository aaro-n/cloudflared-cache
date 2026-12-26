# 架构决策记录（ADR）

> 状态图例见 `README.md`。任何实现不得绕过 Accepted 决策；Proposed 决策在确认前不得作为默认行为。
>
> **范围收敛（2026-12-17）：** 本文件保留全部 ADR 及其 Accepted/Proposed/Superseded 历史状态，不重写决策正文。未实现且不再纳入 0.1.0 的能力对应功能已标记 `Abandoned`（包括 D7/D8/D9/D18/D21/D22/D27 等描述的 Admin/探测/Cloudflare 头/自动同步中未实现部分，以及 ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等）；不得据这些历史决策继续实施已 Abandoned 功能。当前功能状态见 [`feature-status.md`](feature-status.md)。

## 1. 决策总表

| 编号 | 决策 | 状态 |
| --- | --- | --- |
| D1 | 上游基线锁定 cloudflared 2026.3.0 | Superseded by D59 (via D51) |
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
| D39 | 发布形态：发布仓库为 cloudflared Fork 本身（`cache/` 在仓库根）；产物发布到 GitHub Releases；镜像基于官方镜像固定 digest + COPY 自编译二进制 | Superseded by D59 (via D41) |
| D40 | 仓库不保留上游代码；CI/发布时按 tag + commit 拉取上游，复制 `cache/`，应用 `patches/` 组装 | Accepted |
| D41 | 发布形态：独立组装仓库 + GitHub Releases + 官方镜像固定 digest + COPY 二进制 | Superseded by D59 |
| D42 | 缓存层与上游 Transport 的 Accept-Encoding 有效语义（含 D42b 缓存表示契约） | Accepted（2026-12-06） |
| D43 | 配置来源优先级的合并粒度（字段级覆盖 + ConfigLayer） | Accepted（2026-12-06） |
| D44 | v1 规则匹配仅限请求阶段属性；响应头规则匹配条件延期至 v2，响应侧安全检查由响应准入独立负责 | Accepted（2026-12-06） |
| D50 | v1 缓存身份使用固定 scheme 字面量（C1）；`X-Forwarded-Proto`/`URL.Scheme` 不决定 scheme；`keyDefaultPort=443`；`baseKeyVersion=v2` | Accepted（2026-12-11） |
| D51 | 上游基线切换为 cloudflared `2026.12.0` / commit `735442ba...` / Go `1.27.4`，取代 D1 | Superseded by D59 |
| D52 | T4 存储层设计冻结：Variant 独立文件、Metadata allowlist、原子发布、none/sync durability、单进程恢复与租约、Linux v1 | Accepted（2026-12-12） |
| D53 | T5 单请求 MISS 写入契约：`none→none`、`meta/full→sync`；HEAD/204 不写；EOF+长度+Trailer 校验后提交 | Accepted（2026-12-12） |
| D54 | T6 HIT + MISS singleflight 契约：只服务新鲜对象、HEAD 不读缓存、按完整 objectIdentity 合并、HIT 重算 Age、等待者上限为内部常量；HIT 复用请求准入、必释放读引用、singleflight 不承担正确性 | Accepted（2026-12-12） |
| D55 | Cache Best-Effort 失败策略：所有 Cache 专属配置/规则/Engine/Store 初始化错误只禁用 Cache 并 WARN，不阻止 Tunnel 启动；不保留 fail-fast 例外；解析器保持严格；Cloudflared 自身校验不变 | Accepted（2026-12-13） |
| D56 | CFG-006 配置来源接线：两阶段（文件选择 / 字段合并）；CLI 仅为文件选择器，D43 的 CLI 字段层保留但当前为空；空内容按 D43 第 4 条视为 `{}`（修实现偏差，不改 D43）；保留来源级 CFG-004 互斥；D55 错误边界不变 | Accepted（2026-12-15） |
| D57 | M0-DEC-1 配置与 T7 依赖决策冻结：MAX_STALE 方案 A；0.1.0 = M0 受控试点；PD-02 A（仅无 CE）；PD-04 Set-Cookie 不持久化；PD-05/PD-12/PD-14 确认既有保守行为；PD-17 fail-closed 不补 Date；PD-19 A（404/410 立即逻辑注销、无负缓存）；U-06/U-12 与 304 重新准入不变量 | Accepted（2026-12-15） |
| D58 | 诊断可观测性：`X-Cloudflared-Cache` 三态（HIT/MISS/BYPASS）默认开启、`status_header`/`TUNNEL_CACHE_STATUS_HEADER` 独立控制；清理源站伪造同名头且不入 metadata；旧 `x_cache_header`/T10 保持 `Abandoned`；补齐静态结构化日志（DEBUG 请求/再验证/写入/未存储，INFO 生命周期/恢复，WARN 存储只读/损坏/关闭未完成）且无敏感字段 | Accepted（2026-12-18） |
| D59 | 发布系统契约冻结（0.1.0 起）：项目版本与上游稳定版分离；上游 `x.y.z` 稳定版固定快照与 Go 动态解析；统一构建/完整门禁；测试/RC/Stable 隔离；候选身份记录（candidate-record-v1）为正式晋升唯一依据；人工审批后仅对同一候选 digest 添加正式 tag，不重新构建候选 | Accepted（2026-12-19；部分条款由 D60、D61 修订） |
| D60 | 发布流程四项简化：Candidate Record 仅保留候选身份与构建/验证结果；删除独立审批证据 `approval-evidence-v1`（使用 GitHub Environment 与原生审计）；删除 `recovery-evidence-v1`、`promotion-completion-v1`、`completion_id`、双 Git ref、最终 evidence bundle 与独立 `promotion-proof-v1` 资产（使用平台实际状态与幂等操作）；取消 Promote 通用 Go 编译禁令但保持候选 digest 不变 | Accepted（2026-12-21） |
| D61 | 上游版本选择固定为 Cloudflare 官方最新已正式发布稳定 Release（GitHub Releases API 验证 `draft=false`、`prerelease=false` 与 `published_at`，再从 Git tag 解析并固定 commit；禁止手动指定旧 stable），覆盖原 2C-D4 的显式旧版本能力 | Accepted（2026-12-22） |
| D62 | 单一统一 workflow `pipeline.yml`；latest 镜像可在基础测试与 AI gate 通过后免 Environment 审批自动更新（4 个标签）；正式项目 Release 仍保留 `release-promotion` Environment 审批；test 镜像不写 latest，schedule 无正式 Release 或上游未变时跳过 | Superseded by D63（2026-12-25） |
| D63 | 统一 pipeline 修正：test 仅 push main/手动 test，不写 latest（旧 :test 基线读取由 D65 补充）；手动 candidate 不比较 latest 镜像；schedule 需已有正式项目 Release 与 latest 镜像（缺任一则跳过），不一致时进入 Candidate（自动 RC 版本，不直接发布或更新 latest）；组装/基础测试在 AI gate 之前；latest 只能由 promote/recover 的 release job 在 `release-promotion` Environment 审批后更新；移除 `publish-latest` 与 `mode=latest`；AI gate 输出仅 PASS/BLOCKER/UNCERTAIN | Accepted（2026-12-25；第 2–4 条由 D64 修订） |
| D64 | 正式发布入口与定时更新边界（2026-12-25）：正式镜像以 Git tag 为标准且必须先有已发布正式 Release，`release: published`（draft/prerelease 跳过）触发 Candidate 构建；移除手动 `mode=candidate`；`schedule` 解析最新正式 Release tag/commit 并比较 `latest` 镜像记录的 CF tag/SHA，无正式 Release、无 `:latest` 或上游未变均跳过，上游变化经 verify+AI gate 通过后直接发布跟随上游的镜像标签（`latest` + `v<CF>-<PROJECT>` + 时间戳），不创建正式项目 tag/Release、不经过 Environment；promote/recover 仍经 `release-promotion` 审批且已发布 recovery 对 `latest` 只读 | Accepted（2026-12-25；基线/证据细节由 D65 补充） |
| D65 | 旧镜像自动基线与 AI 兼容性证据（2026-12-25）：test 读旧 `:test`、正式 Release 与 schedule 读旧 `:latest`（schedule 无 `:latest` 仍 `no_latest_image` 跳过）；旧镜像只作为 AI 评测输入，不参与测试镜像和手动正式发布的构建跳过；首次/无旧镜像或 metadata 不完整时 AI 只评当前版本，读取错误/格式错误 fail-closed 停止构建；基线同时记录 CF tag/SHA 与项目 version/SHA（不再读取 `upstream.lock` 作为运行时 baseline）；AI gate 有基线时提供 CF 变更摘要、项目 commit diff 与当前目标上游上下文，无基线时提供当前目标上游上下文；旧镜像/source/diff 均作为不可信数据，超限/截断/缺证据 fail-closed | Accepted（2026-12-25） |
| D66 | 产品定位与路线优先级：定位为 CF 边缘之外的补充缓存层（缓存键控制/自有磁盘持久化/边缘不缓存流量三点差异化），不做 CF 规则全家桶（rewrite/redirect/transform）；演进优先级 ① 压缩变体存储（AE gzip/br）② 本地存储媒体匿名 opt-in（实现 `assume_public_media`）③ 运行时 PURGE；D20/D24 与禁设字段语义不变 | Proposed（2026-12-26，soak 证据见 `docs/acceptance/soak-2026-12-26-pinepods-gts.md`） |
| D67 | 代理层受限头变换：不新增上游修改点（引擎 RoundTrip 头级缝隙）前提下的非缓存功能白名单——D67-A 每规则请求头改写（受限白名单制，首版仅源站 AE 钉定 identity，作 D66-① 前置桥；请求侧三层契约 clientRequest/effectiveOriginRequest/cacheVariantRequest；扩展头黑名单）；D67-B 每规则响应头改写（客户端交付层，独立于准入/持久化，禁触缓存语义字段）；统计移出另立 D68（引擎内有界计数器，日志不足以支撑）；速率限制降为暂缓候选（x/time/rate 未批准）；不做 URL 重写/源站选择/WAF/静态重定向/Cookie cache key/任意请求体/通用规则引擎 | Proposed（2026-12-26，同日经外部只读审查修订） |

> 范围说明：D8/D9/D18/D19/D27 定义的是可选探测子系统将来实现时必须遵守的行为。它们的 Accepted 状态不代表主动探测属于 v1 发布要求；PROBE 延后至 v1 之后，除非维护者另行确认调整范围。

## 2. 关键决策说明

### D1 上游基线（Superseded by D59）

- 选择 `2026.3.0`（commit `d2a87e9`，`go 1.24.0`）。
- 原因：本机 Go 1.24.4；master 和 2026.12.0 都要求 Go 1.27.4。
- 后果：升级到 2026.5+ 需要先升级 Go toolchain；升级前必须跑代理回归测试。
- **2026-12-12：由 D51 取代。** 当时基线为 `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。
- **2026-12-19：D51 随后由 D59 取代。** 0.1.0 发布基线为 `2026.12.2` / commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` / Go `1.27.5`。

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

> 已被 D41 取代：仓库改为独立组装仓库，不再是 Fork；D41 的发布命名与流程随后由 D59 取代。以下为历史记录。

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

### D41 发布形态（Superseded）

> 2026-12-19：发布命名、发布入口与晋升流程由 D59 取代；独立组装仓库、GitHub Releases、官方镜像固定 digest + COPY 二进制方向保留。以下为历史记录。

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

### D51 上游基线切换为 cloudflared 2026.12.0（Superseded）

> 2026-12-19：0.1.0 发布基线由 D59 确认为 `2026.12.2` / commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` / Go `1.27.5`；本决策历史记录保留。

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

### D59 发布系统契约冻结（Accepted）

状态：**Accepted（2026-12-19，维护者批准阶段 0 冻结；2026-12-20 阶段 2C-0 修订正式发布顺序）；2026-12-21 部分条款由 D60 简化修订；2026-12-22 上游版本选择由 D61 修订。** 取代 D41 的发布命名与发布流程部分及 D51 的发布基线选择；保留 D40 的独立组装模型、D41 的官方镜像固定 digest + COPY 二进制方向。详细契约见 [`docs/review/release-system-freeze.md`](review/release-system-freeze.md)，阶段 2C 冻结设计见 [`docs/review/phase-2c-design-freeze.md`](review/phase-2c-design-freeze.md)。

> **2026-12-21 D60 修订说明：** 本决策以下正文与修订记录中涉及独立审批证据 `approval-evidence-v1`、自定义 `publication-progress-v1`/`publication-progress-v2` 状态机、最终 `published` 候选记录、最终 evidence bundle、`recovery-evidence-v1`、`promotion-completion-v1`、`completion_id`、version authority ref / completion_id ref 双 Git ref 唯一性协议、Promote 禁止 Go 编译及预构建 helper 交付的条款，均已被 D60 删除或取代，不再属于现行契约，仅保留历史追溯。正式发布顺序、候选身份与验证绑定、同 digest 晋升、GitHub Environment 人工审批、Release 不可变与资产校验、失败不可覆盖原则继续有效；冲突内容以 D60 及已同步修订的三份设计冻结文档为准。

> **2026-12-22 D61 修订说明：** 本决策第 2 节原允许“最新或显式指定 `x.y.z` 稳定版”的能力已废止，现固定为 Cloudflare 官方最新已正式发布 stable（GitHub Releases API 校验 `draft=false`、`prerelease=false`、`published_at`，禁止手动指定旧版本）。第 3、4 节中 `candidate-record-v1` 的审批记录/状态历史、`publication-progress-v2` 等治理机制已由 D60 删除或取代；现行实现采用 `candidate-record-v2`，`candidate-record-v1` 仅历史只读兼容且不自动转换。以下原文保留为历史追溯，冲突时以 D60、D61 与已同步修订的设计冻结文档为准。

> 2026-12-19：D1、D39 的历史取代链仅经由 D51、D41 延续至本决策；D59 不整体取代 D1/D39 中未被 D51/D41 及本决策覆盖的其他历史条款。
>
> **D59 修订记录（2026-12-20，阶段 2C-0）：**
> - 原始版本（2026-12-19 阶段 0 冻结）正式发布顺序为：`formal_tag_created` → `formal_tag_digest_verified` → `latest_updated` → `release_created`，进度格式为 `publication-progress-v1`。
> - 修订后适用于后续新发布流程的顺序为：`formal_tag_created` → `formal_tag_digest_verified` → `release_created` → `latest_updated`，新流程使用 `publication-progress-v2`。
> - 修订原因：GitHub Release 应先完成正式发布（Draft 创建和资产上传不算完成），再更新 `latest`；避免 `latest` 已指向新镜像而正式 Release 尚不存在。
> - 原始顺序与 `publication-progress-v1` 保留为历史读取/验证语义，不修改旧记录、不自动转换 v1 为 v2；历史 v1 验证继续按原顺序执行，新候选、新晋升和新恢复流程拒绝 v1。
> - 本修订不改变候选记录身份、同 digest 晋升、人工审批、失败不可变原则，也不因进度版本升级而无理由升级 `candidate-record-v1`、`promotion-proof-v1`、`recovery-evidence-v1` 或 `promotion-completion-v1` schema。
> - 【历史修订记录，部分已被 2C-0 收敛修订取代；仅供追溯，不属于现行契约，不得据此实施】 **2C-0 补充裁决（2026-12-20）：** 正式采用方向 A：正式 GitHub Release 资产只保存发布前快照（`candidate-record-v1.json` 明确为 `approved` 状态，progress 如需上传使用 `publication-progress-v2.pre-release.json` 且明确为发布前快照），最终 `published` 记录与四步全 completed progress 独立不可覆盖保存，不得回写 immutable Release；`build-input-manifest-v2.json` 为内部 `build-manifest.json` 的逐字节别名，内部身份字段不变；`formal_tag_created`/`formal_tag_digest_verified` 仅管理 GHCR OCI image tag，Git project tag `refs/tags/vX.Y.Z` 必须指向候选 `identity.project.commit` 并在 `release_created` 完成前验证；`release_created` 暂时不确定保持 `pending`，已确认身份/Git tag commit/资产不匹配不可修复时标记不可恢复 `failed`，不得修改已发布 Release 作为恢复；四步外部发布完成后的本地 `published` 写入失败属 finalization 重试，不构成第五个外部步骤，不得回退四步或重跑外部发布。
> - 【历史方案，仅供追溯，不属于现行契约，不得据此实施】 **2C-0 复审补充（2026-12-20）：** Git project tag 发布前与发布后解析验证结果分别持久化为独立严格 JSON 证据 `git-tag-verification-v1`（`pre_release` passed 随 Release 资产发布，`post_release` passed 进入独立发布后证据存储；含仓库、完整 tag ref、expected/resolved commit、Release 身份、run、结果、验证时间与原始证据摘要；annotated tag 必须解引用到 commit），不增加第五个 progress 步骤、不升级现有 schema；正常发布 finalization 使用确定性 `candidate_finalization_key`/`finalization_id`、候选级 create-only 槽位与 `promotion-finalization-v1` 提交标记，唯一绑定 `published` 记录与全 completed progress 及 pre/post Git tag 证据摘要；同候选/run/内容重复执行幂等成功且不产生第二份，内容不一致、损坏、部分写入或已有其他 run 权威记录 fail-closed，不得以更换路径绕过唯一性；Git tag 已创建但 Release 未创建/发布的重试必须先查询现有 tag，正确复用、错误 fail-closed、无法确认 pending，不得移动/重建。
> - 【历史方案，仅供追溯，不属于现行契约，不得据此实施】 **2C-0 第三轮协议修订（2026-12-20）：** Git tag 验证证据以 [`phase-2c-design-freeze.md`](review/phase-2c-design-freeze.md) §8.4 为权威定义：区分 `pre_release`（仅 `{repository, tag_ref}`，必须省略 `release_id`）与 `post_release`（实际 `release_id`），记录 `publication_workflow_run_id`（原发布尝试 run，不因恢复改写）与 `verification_workflow_run_id`（实际验证 run）；`source_evidence` 为按固定顺序记录的 GitHub API 请求/响应数组（kind、GET、path、精确 query、API 版本、HTTP 状态、pagination=none、原始 response body 字节 SHA-256/size），原始响应字节存于不可变 evidence storage，审计者可据此重算 `resolved_commit`。finalization ID 公式、canonical JSON、字段顺序、测试向量与 canonical key 以同文件 §8.5.1 为唯一权威；正常路径核心对象固定为 canonical `published` 候选记录、全 completed progress 与 `promotion-finalization-v1` 标记。normal/recovery 两条完成路径独立：恢复路径权威完成对为最终 `recovery-evidence-v1` + `promotion-completion-v1`，不生成 `published` 记录或 `promotion-finalization-v1`；两条路径共用统一候选完成槽位（payload 分别为 `normal-finalization:<finalization_id>` 与 `recovery-completion:<completion_id>`）并结合 2C-D1 create-only 登记，禁止同一候选双权威完成。底层存储必须提供原子 create-if-absent；普通文件写入、先查后写、任意新路径均不构成全局唯一性。
> - **2C-0 收敛修订（2026-12-20，待独立复审）：** 【唯一现行 2C-0 契约，优先于此前所有 2C-0 修订记录（包括上述历史修订记录）】 本节此前 2C-0 复审补充与第三轮协议中的自研 finalization 事务层（`promotion-finalization-v1`、`candidate_finalization_key`、`finalization_id`、仅服务这些 ID 的 canonical JSON 与测试向量、通用 `atomicCreateIfAbsent` 抽象与多对象槽位矩阵）以及 `git-tag-verification-v1` 独立证据 schema 与原始 HTTP response body 内容寻址归档，均被本收敛修订取代并从现行设计中删除，不进入 2C-A。Git project tag 的创建、复用与发布前/发布后远程 ref 解析验证（annotated tag 解引用到 commit、lightweight tag 直接解析，解析 commit 必须等于候选 `identity.project.commit`；不匹配 fail-closed、API 暂时不可确认保持 `pending`，不移动/删除已有 tag）属于 `release_created` 内部流程，不增加第五个 progress 步骤；校验结果作为普通审计记录保存（发布前随 Release 资产并受 checksums 覆盖，发布后规范权威落点为最终 evidence bundle；bundle 未形成前仅为 workflow run 中间记录，不得作为第二份权威副本），不保存原始 HTTP response body；Release `tag_name` 关联 Git project tag 而非 GHCR OCI image tag。最终证据采用单 commit/tree + create-only ref：正常路径最终 evidence bundle 包含最终 `published` 候选记录、规范完整 `publication-progress-v2` 与普通 post-release Git tag 复核记录，由 create-only version authority ref 指向；规范 progress 与候选记录内嵌 `publication` 的一致性比较仅针对进度对象字段（`progress_version`、`workflow_run_id`、`digest`、`formal_tag`、`formal_tag_reference`、`steps` 及条件 `release`/`latest`），候选记录顶层自身字段不参与比较，不一致 fail-closed；历史 v1 仅按旧 schema 只读校验且不自动转换。恢复路径最终 evidence bundle 包含最终 `recovery-evidence-v1`、`promotion-completion-v1` 与普通 post-release Git tag 复核记录，先创建 create-only completion_id ref（推荐 `refs/tags/release-evidence/<completion_id>`，命名与并发行为待 O-2 实测）再创建 version authority ref，两者指向同一 commit/tree；completion_id ref 成功而 version authority ref 创建暂时失败（API/网络/超时/认证等未得到明确冲突结果）时保留已占用 ref 并重试同候选/digest；若 version authority ref 已存在但指向不同 commit/tree、其他候选/版本/run 或内容不一致，或失败属确认不可修复权限/规则冲突，则身份冲突 fail-closed 并转人工审计，不得覆盖/删除/释放已占用 ref；只有 version authority ref 而无 completion_id ref 时停止人工审计；已占用 ref 不删除/不覆盖；两个 ref 不是原子事务，O-2 仍 Pending，不得宣称平台已提供唯一性保证。2B 原始冻结的 `candidate-record-v1`、`promotion-proof-v1`、`recovery-evidence-v1`、`promotion-completion-v1` 版本保持不变；进度 schema 由 2B 原始 `publication-progress-v1`（仅历史只读）演进为 2C-0 新流程的 `publication-progress-v2`（不自动转换 v1→v2）；`approval-evidence-v1` 为 2C-D5 独立审批证据设计，不属于 2B 进度 schema 版本变更；保留 D59 四步顺序、方向 A、v1 仅历史只读且不自动转换、O-1 Blocked、O-2/O-3/O-6/O-7 Pending、O-8 Accepted 规则/Pending 实施。
> - **2C-D Go helper 预构建交付修订（2026-12-21，待独立复审）：** 为落实 `promote-release.yml` 不编译 Go 的冻结禁令并补齐其 Go helper 执行入口，新增 B 契约（详见 [`phase-2c-design-freeze.md`](review/phase-2c-design-freeze.md) §5.4）：Promote 所需 Go helper 仅在既有 2C-C Candidate workflow 中按候选固定项目 commit 与精确 Go 工具链预构建，并在候选镜像 config label `io.cloudflared-cache.promote.helper.sha256` 记录 helper bundle 原始字节摘要（该 label 受候选镜像 digest/config_digest 与候选记录 identity 绑定），随后以 `promote-helper-v1-<identity_sha256>-<helper_sha256>.tar` 随同一候选 Candidate Pre-release 交付；Promote 仅从同一 Candidate Pre-release 下载，校验候选镜像 label 中的 helper 摘要与资产名/下载原始字节摘要一致、候选身份摘要一致、归档清单与文件类型后解包并直接执行预构建 helper，禁止任何 Go 编译/构建路径及 `go run`/`go build`/`verify.sh` 构建回退；交付、身份、摘要、归档或执行准备任一项失败必须 fail-closed，不得以 workflow artifact 或其他候选替代；该 helper bundle 不进入正式 Release 资产或最终 evidence bundle，不新增 CLI 或 schema。

**1. 版本与基线**

- 项目版本与上游版本彻底分离：0.1.0 项目正式版本为 `0.1.0`，项目 Git 正式 tag `refs/tags/v0.1.0`（指向项目发布 commit）与 GHCR OCI 正式镜像 tag `v0.1.0`（指向候选镜像 digest）是两个独立对象、不得混用；项目候选版本为 `0.1.0-rc.1`；上游 stable 版本为 `2026.12.2`，commit 为 `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df`，Go 工具链为 `1.27.5`（以该上游 snapshot 的 `go.mod` 为准，不使用本机默认 Go）。
- 0.1.0 平台保持 Linux-only / `linux/amd64`（依 D52/D57 与功能状态；D18 是已 Abandoned 探测方法，不是平台限制）。
- 新发布系统不再使用 `v<上游tag>-cache.<n>` 作为项目正式版本 tag；旧 tag 仅作历史。需防止旧格式 tag 意外触发新发布流程。
- `cloudflared version` 的既有上游语义保持不变；项目版本作为独立身份字段记录在 manifest、OCI labels 与 Release 说明中。
- `upstream.lock` 的维护基线与发布快照分离；0.1.0 发布以固定上游 snapshot（tag/commit）及候选记录为准。

**2. 上游与统一构建验证**

- 只接受 Cloudflare 官方**最新已正式发布**的 `x.y.z` 稳定版（2026-12-22 D61 修订；原“显式指定”旧版本能力已废止），通过 `detect-upstream.sh` 以 GitHub Releases API 校验 `draft=false`、`prerelease=false`、`published_at` 后解析固定 tag 与 peeled/lightweight commit；排除 draft/prerelease/未发布 tag、main/master、RC、preview 与非正式 tag。一次构建 run 只解析一次并固定 tag/commit，组装、测试、候选与发布全程使用同一 snapshot；API 失败或无法确认发布状态时 fail-closed，不得回退旧版本。
- 手动发布（项目代码/功能变化）与跟随上游（发现新稳定版）必须共用同一条统一构建/验证逻辑；禁止 test 与 release 使用两套门禁。构建/验证逻辑集中复用，候选推送与正式晋升分开，避免为抽象拆出多层 workflow。
- 正式发布门禁至少与测试镜像一致：上游 commit 校验、补丁应用与 patch boundary、从 `go.mod` 解析并精确安装/校验 Go、cache 测试/race/vet、`verify.sh`、`scripts/check-decisions.sh`、file size、CI helper 脚本测试及二进制/身份 manifest 校验；测试失败必须停止，不得进入候选或正式发布。
- 上游版本更新不等于项目发布：发现新稳定版并测试通过只生成验证/候选产物，不得自动移动 `latest` 或发布正式 Stable；上游稳定版未变化时不重复完整发布流程。

**3. 候选身份记录与隔离**

- 【历史条款：审批记录/状态历史/恢复链部分由 D60 取代；现行实现为 `candidate-record-v2`，`candidate-record-v1` 仅历史只读兼容且不自动转换】候选身份记录 `candidate-record-v1` 作为正式晋升的**唯一依据**；`:test` 是可变测试标签，不能作为发布身份。候选记录固定在对应 GitHub Pre-release（候选版本 tag，如 `v0.1.0-rc.1`）的验证资产中，至少记录：项目版本与 commit、候选版本、上游 stable tag/commit、Go 版本、build manifest SHA-256、候选镜像 digest/引用、二进制 SHA-256、平台、测试结果与 workflow run ID、候选状态与状态历史、审批记录（审批人、审批时间、GitHub Environment、workflow run 标识）。
- 【历史条款：由 D60 删除，不再属于现行契约】候选状态至少包含 `built`、`verified`、`approved`、`published`、`failed`；允许的转换仅为 `built→verified`（构建、测试通过且身份完整）、`built→failed`（构建或测试失败）、`verified→approved`（人工审批通过）、`verified→failed`（晋升前校验或发布失败）、`approved→published`（同一 digest 完成正式晋升及验证）、`approved→failed`（晋升或发布失败）。`failed` 与 `published` 为终态；禁止状态回退、`built` 直接进入 `approved`、`failed` 晋升；普通失败重试（构建/测试失败、候选身份错误、不满足恢复条件的失败）必须生成新的候选版本和记录，不得覆盖原失败记录；但 `formal_tag_created=completed` 且 digest 未确认不匹配等满足明确恢复条件的发布中断不是候选重试，原 `failed` 候选记录保持终态且不可改写，可在新 workflow run 中通过 `recovery-evidence-v1` 链对同一候选 digest/正式 OCI image tag 继续未完成步骤（详见 `phase-2c-design-freeze.md` §5.3 与 `candidate-record-v1-design.md` §3.6）。两条路径均不得覆盖原失败记录。只有身份核心字段完整、测试通过且状态为 `verified`/`approved` 的候选才可进入正式晋升；`failed` 或身份不一致的记录不可晋升；审批后 digest 校验失败必须 fail-closed 停止正式晋升并记录失败。身份核心字段在候选固化后不可变更。
- 测试候选（`:test`）、RC 候选与正式 Stable 通道严格隔离；自动触发（schedule、PR、workflow_dispatch 的非审批路径）不得写入 `latest`、正式项目 tag 或正式 GitHub Release。
- 【历史条款：由 D60 删除，不再属于现行契约】新发布流程使用 `publication-progress-v2` 记录正式晋升步骤顺序 `formal_tag_created` → `formal_tag_digest_verified` → `release_created` → `latest_updated`；`publication-progress-v1` 仅用于历史记录读取/验证，不得用于新候选、新晋升或新恢复流程。

**4. 正式晋升与人工审批**

- 【历史条款：审批证据、proof、progress、最终 published 记录与双 ref 部分由 D60 删除；现行正式 Release 只保存发布前快照】正式发布不得重新编译、重新构建镜像或把新产物称为已验证候选。必须基于已审批候选：验证候选记录/资产/manifest/镜像 labels 与内嵌二进制 → 通过 GitHub Environment（required reviewers）人工审批 → 对同一候选镜像 digest 添加正式 GHCR OCI image tag（如 `v0.1.0`）→ 校验 digest 未变化 → 校验项目 Git tag `refs/tags/v0.1.0` 目标 commit 等于候选 `identity.project.commit` → 创建正式 GitHub Release（先创建 Draft、上传发布前审计快照并校验，再发布 Release 并验证不可变发布状态；Draft 创建和上传不算 `release_created`）并复核资产 → 最后更新 `latest` 指向同一候选 digest 并验证。正式 Release 只保存发布前快照（`approved` 候选记录、审批证据、proof、发布前 progress 快照、manifest/checksums），四步全部完成后的最终 `published` 记录与全 completed progress 独立不可覆盖保存，不得回写 immutable Release；本地最终记录写入失败按 finalization 重试规则处理，不构成第五个外部发布步骤。
- 【历史条款：恢复证据链与 progress 由 D60 删除，不再属于现行契约】`release_created` 暂时无法确认（API/验证信息不足）必须保持 `pending`；已确认 Release 身份、Git project tag 目标 commit 或资产不匹配且无法在不修改已发布 Release 的前提下修复时标记不可恢复 `failed` 并禁止自动恢复；只有已发布 Release 身份/commit/资产验证通过且后续独立步骤未完成或可安全重新验证时才允许恢复；`latest_updated` 失败可在固定 digest、原始 proof 与原始 run 绑定不变时恢复。
- 正式发布 job 使用独立权限与人工审批环境；自动 workflow 不具备写正式 tag/`latest` 的权限。无可验证候选或审批记录时 fail-closed，不得回退为重新构建。
- 失败与回滚以不可变候选/正式 digest 和前一个正式版本为准；不得覆盖已有正式 tag；部分推送/发布失败必须明确报告状态与已推进 tag。

**5. 阶段 0 边界**

- 本决策只冻结发布契约与版本/权限边界；不修改 workflow、脚本、Dockerfile、构建系统、缓存实现或 `upstream.lock`（文档/基线同步及实现留待后续授权阶段）。
- 已审查的 P1-1（Release 动态 Go）、P1-2（测试提交）、P1-3（文档基线/状态）、P2-1（统一门禁）、P2-2（测试/正式隔离）、P2-3（项目/上游版本身份）、P2-4（D58 VPS 证据核对）、P2-5（旧 `dist` 不使用）均按本契约在后续阶段处理。

### D60 发布流程四项简化（Accepted）

状态：**Accepted（2026-12-21，设计取舍确认；仅修订冻结文档，不构成代码或 workflow 实施授权）。** 本决策修订 D59 及三份阶段 2C/2B 设计冻结文档中与之冲突的内容。

1. **Candidate Record 简化保留。** 只描述候选制品身份和验证结果，保留：Candidate version、Cloudflared upstream stable tag/commit、本项目 repository/commit（及项目版本）、Go version、build manifest 文件身份及 SHA-256、binary 文件身份/SHA-256/size、OCI image reference/digest/config digest、平台及构建/验证结果。删除职责：审批状态及审批证据、自定义 publication progress 状态机、promotion 状态管理、recovery 状态及恢复链、completion 证明、双 Git ref 最终化登记，以及派生字段、状态转换和验证逻辑。新 JSON schema 版本与兼容转换方案未决定，留待后续单独授权。
2. **删除独立审批证据 `approval-evidence-v1`。** 审批门禁使用 GitHub Environment；审计依据使用 GitHub 原生审批记录、deployment 记录及审计日志；接受平台现有保留期限，不额外建立长期归档机制；不再要求审批证据独立绑定并长期保存候选 digest。原 O-1 阻塞解除。
3. **删除恢复证据链、completion 与双 ref。** 删除 `recovery-evidence-v1`、`promotion-completion-v1`、`completion_id`、version authority ref / completion_id ref 双 Git ref 唯一性协议、对应独立 recovery chain/completion 证明及最终 evidence bundle。恢复与重试依据：GitHub Release 实际状态；Release 资产及校验结果；OCI Registry 实际 digest；GitHub Immutable Releases 状态；已有发布操作的幂等查询和冲突处理。不再自建跨 workflow run 的恢复证据系统。
4. **取消 Promote 通用 Go 编译禁令。** 允许必要的 `go build`、`go run`、辅助工具编译和发布前验证；但不得重新构建候选镜像替换已验证候选镜像，不得改变已批准候选制品 digest，正式发布只能引用已验证并批准的确切制品，正式 OCI image tag 必须指向预期候选 digest。禁止的是制品身份变化，而不是编译命令本身；原预构建 helper bundle 交付契约随之删除。

**补充删除：** 独立 `promotion-proof-v1.json` 资产及其 schema、生成和校验要求；正式 OCI image tag 必须指向预期候选 digest 的约束仍保留，不新增替代 proof schema 或证明机制。

范围：仅修改 `docs/review/phase-2c-design-freeze.md`、`docs/review/candidate-record-v1-design.md`、`docs/review/release-system-freeze.md` 与本文档；不修改代码、测试、workflow、Dockerfile、配置或已收口的 2C-A/B/C 实现；不执行 Git、GitHub、GHCR 或远程操作。

> 2026-12-22 实施状态补充：D60 简化后的本地实现已采用 `candidate-record-v2`（旧 `candidate-record-v1` 仅历史只读兼容、不自动转换）；`candidate-image.yml` / `promote-release.yml` 与离线契约测试已按 D60/D61 收口，真实 Actions/GHCR/Immutable Release 远程验收仍 Pending。

### D61 上游版本固定为最新已正式发布稳定 Release（Accepted）

状态：**Accepted（2026-12-22，维护者批准，覆盖原 2C-D4 中允许手动指定旧 stable 版本的能力）。**

1. Test Image、Candidate 与正式定时更新只使用 Cloudflare 官方**最新已正式发布**的稳定版 `x.y.z`；不得人为指定旧版本，不得使用未正式发布的 tag、main/master tip、RC/preview/dev。
2. 正式发布状态必须以 GitHub Releases API 为证据：只接受 `draft=false`、`prerelease=false` 且存在 `published_at` 的 release；无法查询、返回异常或无法确认发布状态时 fail-closed，不得回退旧版本。Git tag 名称符合 `x.y.z` 不等于已正式发布。
3. 选定 release tag 后，从 Git tags 解析对应 commit（annotated tag 取 peeled commit，lightweight tag 取指向 commit），固定 tag + commit 作为本次构建快照；tag/commit 无法对应时 fail-closed。
4. 一次构建只解析一次快照，后续组装、测试、manifest 与镜像元数据使用同一 snapshot；构建脚本必须显式提供 tag 与 `EXPECTED_UPSTREAM_COMMIT`，缺失快照信息时 fail-closed。
5. `upstream.lock` 保留为本项目维护基线，不决定构建版本、不提供 Go 版本回退；Go 版本从固定快照的 `.build/<tag>/go.mod` 读取。build manifest 的 `lock_sha256` 仅记录维护基线文件摘要，不属于构建上游身份快照。
6. 不改变 Candidate → Promote 的制品身份、digest 与 `release-promotion` 审批规则；Promote 不重新解析上游版本或重建候选镜像。

### D62 统一 pipeline 与 latest 自动更新边界（Superseded by D63）

> 状态：**Superseded by D63（2026-12-25）。** 以下第 3、4、5 条关于 latest 自动更新与 `mode=latest` 的内容不再适用；统一 workflow 与 test/正式通道隔离由 D63 继续保留。历史正文保留如下。

状态：**Accepted（2026-12-24，历史；由 D63 取代 latest 自动更新部分）。** 本决策部分修订 D59 中关于自动触发不得写入 `latest` 的限制；D59/D60/D61 的正式发布契约、候选身份绑定与不可变 Release 规则继续有效。

1. **单一 workflow。** 使用 `.github/workflows/pipeline.yml` 统一承载 precheck、verify、ai-gate、test 发布、latest 发布、Candidate、prepare 与正式 release；原 `test-image.yml`、`candidate-image.yml`、`promote-release.yml`、`upstream-check.yml`、`ai-gate-check.yml` 被取代；legacy `release-image.yml` 已于 2026-12-25 删除（历史 runs 保留），不启用、不复用。
2. **测试镜像。** `push` 到 `main` 或手动 `mode=test` 经过基础检查、统一 verify 与 AI gate 后只推送 `:test`；不得写 `latest`、正式 tag 或创建正式 Release。`pull_request` 仅执行 verify，不发布。
3. **latest 自动更新。** `schedule` 先通过 `check-project-release.sh` 要求存在正式项目 Release（不满足则 `no_project_release` 跳过，且不访问 GHCR 或上游）；存在正式 Release 时读取 `latest` OCI 元数据并比较 upstream tag+revision 与 Cloudflare 最新正式 stable：相同则 `skip_unchanged` 跳过；任一不同则进入 verify + AI gate，通过后自动构建并推送 `latest`。该自动路径**不需要 `release-promotion` Environment 审批**。
4. **latest 手动更新。** 手动 `mode=latest` 在主分支运行，经过 verify + AI gate 后构建并推送 `latest`；没有正式项目 Release 时以 `upstream.lock` 作为维护基线，不要求 Environment 审批。
5. **latest 标签集合。** 每次 latest 发布写入四个标签：`latest`、`v<CF_VERSION>-<PROJECT_VERSION>`、`v<CF_VERSION>-<PROJECT_VERSION>-<YYYYMMDDTHHMMSSZ>`、`<YYYYMMDDTHHMMSSZ>`；不重写或删除既有正式项目 tag（如 `v0.1.0`），不创建 GitHub Release，不创建 Git project tag。
6. **Candidate 与正式发布。** Candidate 仍为 manual-only / main-only；`promote`/`recover` 可自动运行只读 `prepare`，但正式 `release` job 必须经过 `release-promotion` Environment 人工审批，审批后才写正式 OCI tag、Git project tag、GitHub Release 并更新 `latest`。自动或非审批路径不得写正式 tag 或创建正式 Release。
7. 本决策授权的是 latest 镜像的可变分发标签自动更新，不改变正式项目 Release 的不频繁人工发版节奏与不可变历史事实。

### D63 统一 pipeline 边界修正（Accepted，第 2–4 条由 D64 修订；旧 :test 基线由 D65 补充）

状态：**Accepted（2026-12-25，维护者明确授权；2026-12-25 第 2–4 条关于手动 candidate、schedule 目标与 latest 写入边界的条款由 D64 修订）。** 修正 D62 中 latest 可由 schedule/手动绕过 Environment 更新的条款；D59 中“自动触发不得写入 latest”的限制由 D64 按新边界重新界定（见 D64）。第 1、5、6 条继续有效。

1. **Test Image。** 仅由仓库代码变更（`push` 到 `main`）或手动 `mode=test` 触发；不使用 schedule、不因 Cloudflared Release 更新触发、不比较旧 `:test` 版本或内容。旧 `:test` metadata 读取按 D65 补充：仅作为 AI 兼容性基线输入，不参与构建跳过。顺序：precheck（固定最新 Cloudflared 正式 stable tag/commit）→ verify（组装源码、动态 Go 环境、基础测试与构建）→ AI gate（只读兼容性评测，仅 PASS 继续）→ 发布 `:test`。`pull_request` 仅执行 verify。
2. **手动正式版/更新正式版（`candidate`）。** 不比较 `latest` 镜像，也不要求已有正式项目 Release；以 `upstream.lock` 为维护基线固定最新 Cloudflared 正式 stable，组装/基础测试（verify）→ AI gate → 构建 Candidate 镜像并创建 Pre-release，随后走现有 `promote` 流程并经 `release-promotion` Environment 审批，验证正式 Release 与镜像后更新 `latest`。（历史条款：D64 已移除手动 `mode=candidate`，正式发布改由 `release: published` 触发 Candidate；旧镜像基线读取按 D65。）
3. **定时更新。** `schedule` 先检查本项目是否存在正式 Release（不满足则 `no_project_release` 跳过，不访问 GHCR 或上游）；读取正式 `latest` 镜像的 OCI manifest/config（不下载 layers）获取记录的 Cloudflared tag 与 SHA：**`latest` 镜像不存在则 `no_latest_image` 跳过镜像构建**；存在时与 Cloudflared 最新正式 stable 比较，相同则 `skip_unchanged` 跳过，不同则使用自动生成的 RC 版本（`<project.version>-rc.<GITHUB_RUN_NUMBER>`）进入 verify → AI gate → Candidate 流程；其他 Registry/鉴权/格式错误 fail-closed。**schedule 不得直接发布或更新 `latest`。**（历史条款：D64 已改为上游变化且 verify+AI gate 通过后由 `publish-upstream` 直接发布跟随上游的镜像标签，不再进入 Candidate 流程；D65 补充旧 `:latest` 基线读取。）
4. **移除直接 latest 路径。** 删除 `publish-latest` job 与手动 `mode=latest`；`latest` 只由 `promote`/`recover` 的 `release` job 在 `release-promotion` Environment 审批后写入（已发布 recovery 只读校验，不回滚）。（历史条款：D64 新增 `schedule` 下经验证与 AI gate 的 `publish-upstream` 镜像标签更新路径，仍不经过 Environment；手动 latest 路径仍移除。）
5. **AI Gate。** 输入包含项目介绍、项目补丁与 CF 插入点列表、上游变更摘要；全部视为不可信证据并使用 nonce 边界包裹。模型据此检查每个插入点依赖的上游函数/类型/字段/接口与行为是否仍存在且兼容。AI 只允许输出 `PASS`、`BLOCKER`、`UNCERTAIN`；仅 `PASS` 允许继续，其余（含调用失败、格式异常、截断/超限）fail-closed 阻断。
6. D62 的单一 workflow、test/正式通道隔离、`candidate-record-v2` 身份绑定与不可变 Release 规则继续有效。

### D64 正式发布入口与定时更新边界（Accepted）

状态：**Accepted（2026-12-25，维护者确认）。** 修订 D63 第 2（手动 candidate）、3（schedule 目标）与 4（latest 写入边界）条；D63 第 1（test 镜像）、5（AI gate）、6（统一 workflow/身份绑定/不可变 Release）条继续有效。

1. **Tag 为标准 + 必须已发布正式 Release。** 项目版本以 Git tag `v<project.version>` 为标准；正式镜像构建必须先存在对应 formal Release（`draft=false`、`prerelease=false`）。流程：手动打 tag → 发布正式 Release → `release: published` 触发构建；Draft / Pre-release Release 事件直接跳过（`draft_release` / `prerelease_release`）。
2. **正式镜像入口。** 移除手动 `mode=candidate`；`release: published` 经 precheck（校验 tag 与 VERSION 一致、ref 与 commit）→ verify（组装 CF 最新 stable + 项目代码、基础测试/构建）→ AI gate → Candidate Pre-release 构建；Promote 仍经 `release-promotion` Environment 审批，校验/补齐正式 OCI tag 与 Release 状态后更新 `latest`。若正式 OCI tag `v<project.version>` 已存在（如 Promote 创建的 Release 回触发 release 事件）则跳过（`formal_image_exists`），不重复构建。
3. **定时更新（方案 A）。** `schedule` 先解析最新正式项目 Release（`resolve-project-release.sh`，仅 `vX.Y.Z`、非 draft/prerelease）：无正式 Release 则 `no_project_release` 跳过且不访问 GHCR/上游；存在则读取正式 `latest` 镜像 OCI manifest/config（不下载 layers）获取记录的 CF tag/SHA，与 Cloudflare 最新正式 stable 比较：无 `:latest` 镜像 → `no_latest_image` 跳过；相同 → `skip_unchanged` 跳过；不同 → 固定最新 stable 与该正式 Release 的 tag commit，执行 verify → AI gate，**通过后直接发布跟随上游的镜像标签**：`latest`、`v<CF_VERSION>-<PROJECT_VERSION>`、`v<CF_VERSION>-<PROJECT_VERSION>-<BUILD_TIME>`、`<BUILD_TIME>`。不创建正式项目 tag/Release、不跑 Candidate/Promote、不经过 Environment；与 `release` job 共享 `ghcr-latest-push` 互斥组并在写入前复查 latest channel 与上游漂移。该路径仍不得绕过 verify 与 AI gate（仅 PASS 继续），与 D63 第 5 条一致。
4. **手动 Promote/Recover。** `promote`/`recover` 继续经 `release-promotion` Environment 审批；已发布 Release 的 recovery 对 `latest` 只读校验（`verify-published-latest`），不回滚较新版本；手动 Release-first 的 promote 使用带防回滚守卫的 `update-latest`。
5. **发布互斥与防回滚。** 所有 `latest` 写入入口（`release` 与 `publish-upstream`）使用同一 `ghcr-latest-push` 并发组；队列语义仅保证互斥不保证 FIFO，写入前必须重新读取并校验 latest 状态。

### D65 旧镜像自动基线与 AI 兼容性证据（Accepted）

状态：**Accepted（2026-12-25，维护者确认）。** 补充 D64 的 AI 评测基线来源，确立“用上一个实际镜像的 OCI metadata 自动生成基线”的机制，不再依赖静态 `upstream.lock`。

1. **旧镜像来源。** 测试镜像读取旧 `:test` 的 OCI metadata；手动正式 Release 与 `schedule` 读取旧 `:latest` 的 OCI metadata。`schedule` 无正式 Release 仍 `no_project_release` 跳过、无 `:latest` 仍 `no_latest_image` 跳过、CF 未变仍 `skip_unchanged` 跳过。测试镜像与手动正式发布中旧镜像只作为 AI 评测输入，**不参与构建跳过判断**。
2. **无旧镜像/不完整/错误。** 首次构建或旧镜像不存在：`baseline_status=none`，AI 只评当前版本；旧镜像存在但缺少 project/upstream labels：测试/手动发布记为 `baseline_status=incomplete` 并 WARN，按无基线处理；`schedule` 需要完整旧 `:latest` metadata，不完整 fail-closed。Registry 鉴权/网络/超时、metadata 格式非法或源码/compare 获取失败均停止构建，不得伪装成“没有旧镜像”。
3. **基线身份。** 基线同时记录旧镜像的 CF `upstream.tag`/`upstream.revision` 与项目 `project.version`/`project.revision`；测试镜像基线来自旧 `:test`，正式发布/定时来自旧 `:latest`。`upstream.lock` 仅作人工维护记录，不再是运行时 baseline 来源。
4. **AI 证据。** 有基线：提供旧 CF → 最新 CF 的变更摘要、旧项目 commit → 当前项目 commit 的只读项目 diff 摘要、以及当前目标 CF 补丁插入点上下文；无基线/不完整：只提供当前目标 CF 上下文与项目补丁/插入点。镜像不包含源码，旧源码/项目差异按 metadata 中记录的 Git SHA 只读获取，不执行旧代码。
5. **安全与 fail-closed。** 旧镜像 metadata、源码上下文、项目/上游 diff 全部作为不可信数据使用 nonce 边界包裹；超预算/截断/缺失必需上下文时 AI gate 返回 `UNCERTAIN`，不得静默截断后 PASS；AI gate 输出继续仅 `PASS`/`BLOCKER`/`UNCERTAIN`。

### D66 产品定位与路线优先级（Proposed）

状态：**Proposed（2026-12-26，基于两台生产 soak 实测；升 Accepted 需维护者确认）。** 证据：`docs/acceptance/soak-2026-12-26-pinepods-gts.md`；扩展 D29 的核心定位，不修改 D20/D24/D57 及已 Abandoned 字段的既有语义。

1. **定位**：CF 边缘之外的补充缓存层，不是 CF 规则替代品。差异化三点：① 规则级缓存键控制（host/path/扩展名/query 隔离）＝ CF Custom Cache Key（Enterprise 专属）的等价能力；② 缓存位于自有磁盘＝ Cache Reserve 等价且可审计/可物理删除/无配额；③ 承接 CF 边缘不肯缓存的流量（无静态扩展名的动态代理路径、源站 `no-cache` 的知情覆盖）——Pinepods `/api/proxy/image` 为实证正样本（MISS→committed→HIT）。
2. **不做 CF 规则全家桶**（rewrite/redirect/transform 等）：CF 免费配额已覆盖此类需求；改写请求语义的故障模式是"站点损坏"，与本项目"缓存永不破坏语义"的安全基线冲突；每增加非缓存功能放大上游跟随的补丁面成本；源站路由属 cloudflared ingress 与源站反代职责。
3. **路线优先级（依 soak 实测短板排序）**：
   - ① 压缩变体存储（AE gzip/br 变体）：CE 墙为实测最大短板——源站压缩叠加 CF 隧道疑似改写请求 AE（判决中，见 soak 文档 §3.4）使 identity-only 在真实部署几乎无处落脚，当前需 CF Transform Rule 打补丁。
   - ② 本地存储媒体的匿名 opt-in（实现 `assume_public_media`；D20 的隐私立场不变：URL 即访问凭证，仅匿名+短 TTL+残留披露）：GTS 官方文档建议反代缓存本地存储附件，为该场景最大真实用例。
   - ③ 运行时 PURGE/失效管理：当前仅 TTL/重启/人工删目录（soak 文档 §6），升级后清陈旧需要它。
   - 不随本决策改变状态：`allow_cookie_public` 等禁设字段维持 Abandoned 语义；D34–D36 维持 Proposed。
4. **与 D29 的关系**：D29 定义"缓存什么"（静态/指定目录、默认旁路）；D66 定义"产品边界与演进顺序"（在哪一层竞争、不做什么、先做什么）。
5. **相关**：D67（缝隙内受限头变换，Proposed）定义不新增上游修改点前提下可加入的非缓存功能白名单；其 D67-A（规则级源站 AE 钉定）是本决策 ① 的前置桥而非替代；规则级统计另立 D68（待提案）。

### D67 代理层受限头变换（Proposed）

状态：**Proposed（2026-12-26；同日经外部只读源码审查修订，见文末修订记录；升 Accepted 需维护者确认）。** 定义"不新增上游修改点"前提下可加入的非缓存功能白名单；不改变 D66 的定位与演进优先级。

技术边界（源码事实）：缓存引擎位于 cloudflared origin RoundTrip 之上，可在转发前修改请求头、在返回前修改响应头；cloudflared 的 origin 传输层随后按 ingress 配置原地重写 URL/Host（`cache/engine.go` 变体快照注释）——**头级改写可存活，URL 级改写被覆盖**。以下功能全部在既有缝隙内实现（`rules[]` schema 扩展字段 + 严格解析 + RoundTrip 头处理），无新上游补丁。

**请求侧三层契约**（修订新增；`Engine.roundTrip` 现状为 evaluateRequest → 按原始请求计算缓存身份 → 克隆 `variantReq` → 转发原始请求，直接在 `origin.RoundTrip` 前改写头会造成"缓存键按原始 AE 计算、源站按改写后 AE 返回"的表示不一致）：

- `clientRequest`：客户端原始请求——D12 安全旁路与 PD-14 客户端条件判定的唯一依据，改写功能不得触碰；
- `effectiveOriginRequest`：经规则改写后实际发往源站的请求——源站所生成表示的真实输入；
- `cacheVariantRequest`：确定缓存表示身份的快照——必须与 `effectiveOriginRequest` 的变体维度（AE 等）一致，保证缓存键与实际存储表示同源。

功能白名单（每项落地前需独立实现决策与测试要求，按 D67-A/B 分阶段，不得一次性实现）：

1. **D67-A 每规则请求头改写（受限白名单制，非任意 set/remove）**：首版仅支持将发往源站的 `Accept-Encoding` 钉定为 `identity`——解 CE 墙（`docs/acceptance/soak-2026-12-26-pinepods-gts.md` §3.4），作 D66-① 前置桥，替代对 CF Transform Rule 的外部依赖；出口压缩仍由 CF 自动完成。改写黑名单（除 Cookie/Authorization/Signature 外扩展）：`Host`、`Connection`、`Transfer-Encoding`、`Content-Length`、`Content-Encoding`、`Range`/`If-Range`、`If-None-Match`/`If-Modified-Since`/`If-Match`/`If-Unmodified-Since`、`Cache-Control`、`Pragma` 及参与 Vary 的维度头；后续新增可改写头逐个评估。
2. **D67-B 每规则响应头改写（客户端交付层变换）**：定位于最终交付响应的统一变换（MISS/HIT/304 再验证/BYPASS 一致执行），**独立于缓存准入与持久化快照**——禁止改写 `Cache-Control`/`Vary`/`ETag`/`Age` 等缓存语义字段；用例为安全头注入（HSTS/X-Content-Type-Options/Referrer-Policy 等）与移除 `Server`/`X-Powered-By`。
3. ~~每规则统计聚合~~ **移出 D67，另立 D68（待提案）**：外部审查证实 `cache_request` 为 DEBUG 事件且无 rule identity、无字节数据（`cache/log.go` `logDecision` 仅 result/reason/host/key_hash），日志可关闭/轮转——初版"纯读既有日志/事件数据，零新缝隙"不成立（勘误）。统计需 Engine 内部有界累计计数器 + 可导出快照；旧 `metrics` 配置触发 `config_unsupported`，实现形态（内存计数/JSON 快照/导出器）须在 D68 明确，不得复活 Abandoned 语义。
4. **每规则速率限制：降为暂缓候选**（非当前核心竞争力，方向偏向 API 网关）。若未来实施需先回答：仅限回源路径（HIT 不限）、304 再验证与 singleflight follower 是否计额、429 明确不可缓存、限流器故障 fail-open（LIFE-002）、限流键有界；依赖约束：`golang.org/x/time/rate` 未在批准白名单（`docs/architecture.md` §2.1），引入须先 ADR，否则标准库受限实现。

明确不做（技术根据）：URL/路径重写（被 cloudflared origin 层覆盖，实现半残）；源站选择/负载均衡（origin 解析在引擎之前的 ingress/orchestration，改动即新修改点）；WAF/请求体检查（与流式 tee/stream 架构冲突）；静态重定向签发（CF 免费额度覆盖、与缓存零协同）；自定义 Cookie cache key（破坏隐私边界）；任意请求体缓存（不符合静态目录缓存定位）；后台主动 PROBE（已 Abandoned）；通用代理规则引擎（与 D66 定位冲突）。

通用约束：所有新字段默认关闭（不配置即不生效，延续"默认旁路"哲学）；错误处理遵循 D55（配置错误禁用缓存 + WARN）；**运行时 PURGE 不在本决策范围**（属 D66-③，需控制入口，与已 Abandoned 的 Admin 运行时的关系须在该决策中处理）。

建议实施顺序（外部审查提案，最终由维护者在各实现决策时确认）：D67-A（解 CE 墙）→ D67-B → D68 统计 → D66-① 压缩变体（统计先行可为 ① 提供可测量的前后基线）→ D66-② → D66-③ → 速率限制再评估。

修订记录：
- 2026-12-26 初版：四项白名单（请求改写/响应改写/统计/限流）。
- 2026-12-26 修订（外部只读源码审查，三处勘误+两处收敛）：① 统计移出 D67 另立 D68（日志不足以支撑，勘误"零新缝隙"）；② 请求改写增加三层契约与扩展黑名单、收敛为受限白名单制；③ 响应改写定位为客户端交付层、独立于准入/持久化、禁触缓存语义字段（勘误初版"复用 response_headers.go"的模糊表述）；④ 速率限制降为暂缓候选并补充依赖约束与开放问题；⑤ 补充排除项（Cookie cache key/任意请求体/通用规则引擎）并明确 PURGE 不在范围；⑥ 增加分阶段实施要求与建议顺序。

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
