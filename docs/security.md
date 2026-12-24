# 安全威胁模型

> 相关需求：`requirements.md` 第 1 节、RULE、GTS、ADMIN、OBS；相关决策：D12、D17、D20、D21、D25。
>
> **范围收敛（2026-12-17；状态更新 2026-12-24）：** Admin/PURGE/BAN、周期性主动 PROBE、stale serving、完整 metrics、X-Cache 与 `assume_public_media`/`allow_cookie_public` 运行时支持已 `Abandoned`（显式配置按 D55 `config_unsupported` 禁用整个 Cache）；当前实际能力与 0.1.0 阻断见 [`feature-status.md`](feature-status.md)。下文 §2.4/§2.5 与部分清单保留为目标设计约束，不代表当前已提供这些能力。

## 1. 信任边界

```text
不可信：公网客户端、任意请求头、任意 URL、任意查询参数
信任：Cloudflare Edge 转发的基本请求结构（但仍需防御异常输入）
信任：本地管理 token 持有者
信任：运行 cloudflared 的主机与缓存目录权限
不信任：源站返回的异常头、超长头、错误状态、恶意重定向
```

cloudflared-cache 是共享缓存，不是客户端私有缓存。任何“某用户能看到的响应”都不能默认共享给其他用户。

## 2. 威胁与缓解

### 2.1 跨用户数据泄漏

| 威胁 | 缓解 |
| --- | --- |
| 登录用户响应被匿名用户命中 | 带 Cookie/Authorization/Signature 的请求默认读写旁路；Set-Cookie 响应不存储 |
| 私有 API 被缓存 | 默认未匹配规则即旁路；`/api/*` 等显式绕过 |
| 不同用户共享同一对象 | 缓存键不包含用户身份，因此只允许无身份请求参与；不得缓存身份相关响应 |
| singleflight 把 leader 的私有结果给等待者 | 只有通过无身份准入的 key 才进入 flight；不可缓存响应让等待者各自回源 |
| 媒体删除后仍可访问 | `/fileserver` 默认关闭且 0.1.0 不提供 `assume_public_media` opt-in（显式启用会禁用 Cache）；当前无运行时 PURGE/BAN/主动探测，删除后的残留只能依赖 TTL/重启清理与人工删缓存目录 |
| 认证错误被 stale 隐藏 | 当前 stale serving 未实现（T8 已 `Abandoned`，不返回 stale 响应）；若未来重新纳入，401/403/404/410 永不 stale |

### 2.2 缓存键污染 / 缓存欺骗

| 威胁 | 缓解 |
| --- | --- |
| Host 头差异导致同一资源多键或串键 | Host 统一小写、去默认端口、去 DNS 尾点、IP 规范字面量；键使用 `req.Host`，不使用可伪造的 `X-Forwarded-Host` |
| scheme 混淆 | D50：缓存身份使用固定 scheme token，不读取 `X-Forwarded-Proto`/`URL.Scheme` 决定身份；`URL.Scheme` 仅做有效性检查（空值允许；非空非 `http`/`https` 旁路）；XFP 原样转发但不参与准入/Key/Vary；假设同一 host/path 的 origin 内容不依赖 eyeball scheme，需 scheme 区分的部署禁用该 host 缓存 |
| query 被忽略导致私有参数串用 | query 原样参与键，不排序、不删除、不解析 |
| 路径规范化差异（`..`、编码、大小写） | 使用 `EscapedPath`，不做危险归并；含 dot-segment 或 `%2e`/`%2f`/`%5c` 的路径一律旁路；不基于文件扩展名决定缓存 |
| 攻击者构造 `/account/private.css` 让缓存误判静态资源 | 规则按显式路径前缀/精确路径，不使用扩展名白名单作为唯一依据 |
| Vary 缺失导致内容协商串用 | 尊重 Vary；`Vary: *` 不缓存；隐式加入 `Accept-Encoding`；变体头上限 |

### 2.3 HTTP 协议边界

| 威胁 | 缓解 |
| --- | --- |
| Range/206 被错误当作完整对象 | 第一版 Range/If-Range/206 一律旁路 |
| 请求走私 / 逐跳头重放 | 存储/重放时剥离 Connection、Keep-Alive、Transfer-Encoding、TE、Trailer、Upgrade、Proxy-Authenticate、Proxy-Authorization 等固定 hop-by-hop 字段，并剥离所有由 `Connection` 动态点名的字段 |
| 请求 `no-store` 或带 Body 的 GET/HEAD 被缓存 | 请求 `Cache-Control: no-store`（含无法安全解析）一律旁路；`ContentLength != 0` 或存在 `TransferEncoding` 的 GET/HEAD 一律旁路 |
| 未知长度/流式响应被无限缓冲 | 只缓存 `ContentLength >= 0` 且不超过 max_object_size 的响应；SSE/流式旁路 |
| 101 Switching Protocols 被缓存 | Upgrade/101 一律旁路 |
| Trailer 丢失或误用 | 有 Trailer 的响应不缓存 |

### 2.4 探测与后台任务（Abandoned，历史设计）

> 周期性主动 PROBE 已 `Abandoned`（2026-12-17；原 Deferred from v1）。以下仅为未来重新纳入范围时必须满足的安全约束，不代表当前已有探测器；当前禁止对外承诺或配置启用探测/后台刷新（显式启用会按 D55 禁用 Cache）。

| 威胁 | 缓解 |
| --- | --- |
| 探测被用作 SSRF | 探测只使用已缓存的 host/path；通过当前 ingress origin 解析；不接受用户提供任意 URL |
| 探测跟随恶意重定向 | 不跟随 3xx；302/301 不缓存 |
| 探测流量/带宽放大 | 全局速率、并发、单次字节上限、超时、退避、队列上限 |
| 探测导致源站压力 | EDF + 预算告警；`probe_sla_at_risk`；不得伪装满足 SLA |
| 探测覆盖新结果 | Generation CAS + lease；PURGE/刷新使旧任务失效 |

### 2.5 管理接口（Abandoned，历史设计）

> Admin/PURGE/BAN 已 `Abandoned`；当前不启动 admin listener、不提供 `/cache/*` 端点，显式 `admin.enabled=true` 会禁用 Cache。以下仅保留目标设计约束。

| 威胁 | 缓解（历史设计） |
| --- | --- |
| 公网暴露 PURGE/BAN | 默认关闭；默认 loopback；非 loopback 必须 token，否则按 D55 禁用 Cache 并 Warn（不阻止 Tunnel 启动） |
| token 泄漏 | 常量时间比较；不写日志；token 文件 0600；不回显 |
| 暴力尝试 | 只监听 loopback/受信网络；可加反向代理限流；失败不泄漏细节 |
| 管理请求阻塞业务 | PURGE/BAN 在后台执行，有工作上限；不阻塞请求路径 |

### 2.6 存储与文件系统

| 威胁 | 缓解 |
| --- | --- |
| 路径穿越 | 文件名只由哈希、generation、固定后缀组成；不使用用户输入拼接路径 |
| 符号链接/特殊文件攻击 | 创建目录 0700 并用 `lstat` 校验为普通目录；Linux 运行期打开 body/metadata/配置/rules 使用 `O_NOFOLLOW\|O_NONBLOCK` 后 `fstat` 校验普通文件（符号链接/FIFO/设备立即拒绝）；恢复扫描遇 `DT_UNKNOWN` 用 `lstat` 回退；非 Linux 按 D52 禁用 Cache |
| 磁盘耗尽 | max_size、max_object_size、低水位停止写入；淘汰有界 |
| 权限过宽 | 缓存目录仅 cloudflared 用户可读写；容器挂载最小权限 |
| 崩溃留下半成品 | 临时文件 + 原子 rename；启动清理；元数据 schema 校验 |

### 2.7 日志与指标

| 威胁 | 缓解 |
| --- | --- |
| Cookie/Authorization 泄漏 | 不记录请求头；只记录 key hash、脱敏 host、状态、耗时 |
| 签名 URL 参数泄漏 | 不记录完整 query；只记录 query hash |
| Body 泄漏 | 永不记录 Body |
| 指标高基数/隐私 | 完整 Metrics 已 `Abandoned`，当前不注册缓存指标；若未来重新纳入，只用枚举标签，禁止 URL、用户 ID、token |
| 错误信息泄漏内部路径 | 对外错误统一化；详细原因只进脱敏日志 |

### 2.8 配置与运维

| 威胁 | 缓解 |
| --- | --- |
| 环境变量注入恶意规则 | JSON 严格解析、未知字段失败、规则大小上限、启动校验 |
| 配置文件 FIFO/符号链接阻塞或越界读取 | 独立配置/rules/admin token 文件经安全打开后 `fstat` 拒绝非普通文件；FIFO 不阻塞启动，符号链接不被跟随 |
| 正则/通配符 DoS | 第一版不支持用户正则；路径前缀按字面量边界匹配 |
| 管理 token 进入镜像/仓库 | 使用 secret/文件挂载；`.env` 不提交；文档提醒 |
| 上游供应链 | 锁定上游 commit；同步 CI 审查 diff；依赖漏洞扫描；不自动合并 |

## 3. 明确不防御的情况

- 源站（GoToSocial）自身被攻陷或故意返回错误内容。
- Cloudflare Edge 或 Tunnel 控制平面被攻陷。
- 拥有宿主机 root、可读缓存目录或内存的攻击者。
- 通过侧信道推断缓存是否存在。
- 用户主动公开分享带签名的私有 URL。
- 恶意客户端用无限合法请求耗尽源站带宽（缓存只能降低重复请求，不是 WAF）。

## 4. GoToSocial 专项

- `/assets`：公开静态资源，可缓存；默认尊重 `no-cache`，显式覆盖需短 TTL。
- `/fileserver`：GoToSocial 本地媒体没有 Cache-Control/ETag，官方文档按 `private` 处理；`GetFile` 不校验帖子可见性。
  - 0.1.0 默认关闭，且不提供 `assume_public_media` opt-in（显式设置会按 D55 禁用 Cache）。
  - 原设计的短 TTL/Keep、探测 404、PURGE 均不再实现（PROBE/Admin 已 `Abandoned`）；不要用普通规则绕过默认关闭策略。
  - 若未来重新纳入，需接受“删除后短期残留”风险并重新评审。
- S3 模式：302 + 预签名 URL + `private`，一律旁路；不得缓存预签名 URL。
- 不得把“URL 难猜”作为共享缓存的唯一安全依据。

## 5. 安全验收清单

- [ ] 关闭缓存时行为与原版一致。
- [ ] 带 Cookie/Authorization/Signature 的请求不读不写。
- [ ] Set-Cookie/private/no-store 响应不写盘。
- [ ] `/fileserver` 默认关闭；不配置已 Abandoned 的 `assume_public_media`/`allow_cookie_public`。
- [ ] Range/Upgrade/206/101/未知长度旁路。
- [ ] 逐跳头不重放。
- [ ] 不启用已 Abandoned 的 PROBE/后台刷新（`probe.enabled=true` 会禁用 Cache）。
- [ ] 不启用已 Abandoned 的 Admin/PURGE/BAN（`admin.enabled=true` 会禁用 Cache）；当前无管理面 token。
- [ ] 日志无 Cookie/Authorization/query/Body/路径/token；诊断头默认 `X-Cloudflared-Cache`，可用 `status_header=false` 关闭而不影响缓存。
- [ ] 缓存目录权限最小化；拒绝符号链接。
- [ ] 磁盘低水位停止写入。
- [ ] 依赖漏洞扫描通过；上游补丁未扩散。
