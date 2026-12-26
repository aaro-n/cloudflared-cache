# GoToSocial 响应行为核实（决定缓存价值的关键）

> 核实对象：GoToSocial `main` 分支（Codeberg，2026-12-05 抓取）。
> 目的：确认 `/assets` 与 `/fileserver` 真实返回的缓存头，避免按错误假设设计。
> 与静态缓存模型的对应见 `static-cache.md`；本项目的核心定位是静态文件/指定目录缓存。
>
> **范围收敛（2026-12-17）：** 真实 GoToSocial 端到端验证为 `Pending`（验证证据，不是产品功能，不标 Abandoned，未执行）；外部采样/证据采集不在 0.1.0 工作范围且非交付阻断；PROBE、Admin/PURGE/BAN 与 `assume_public_media`/`allow_cookie_public` 运行时支持均为 `Abandoned`（显式配置后按 D55 `config_unsupported` 禁用 Cache）。本文响应事实与预设保留为设计参考，不得声称已完成真实环境验证。当前功能状态见 [`feature-status.md`](feature-status.md)。

## 1. `/assets/*`：可安全缓存，但源站要求每次验证

`internal/web/assets.go` 的 `assetsCacheControlMiddleware`：

- 设置 `Cache-Control: no-cache`；
- 为每个文件生成 `ETag`；
- 支持 `If-None-Match`，命中时源站返回 `304 Not Modified`；
- 这些是 Web UI 的公开静态资源。
- 注意区分：带客户端条件头的请求按 PD-14 读写全旁路，由源站按上述逻辑处理并返回 304；缓存自身触发的条件再验证收到源站 304 时，不直接向客户端返回 304，而是返回原缓存对象对应的正常响应及 Body。

结论：

| 项目 | 行为 |
| --- | --- |
| 可存储 | 是（`no-cache` 允许存储，但使用前必须验证） |
| 默认复用 | 每次复用前必须由缓存带 `If-None-Match` 做内部条件验证 |
| 收益 | 内部 304 可以避免重新传输 Body，但每次仍会访问 GoToSocial；无客户端条件时客户端收到原缓存对象对应的正常 200 响应及 Body |
| 想获得 TTL 命中 | 需要显式规则 `ignore_origin_no_cache: true`（管理员强制覆盖） |
| 安全性 | 公开资源，风险低 |

## 2. `/fileserver/*` 本地存储：没有 Cache-Control，也没有 Validator

`internal/api/fileserver/servefile.go`：

- 本地文件路径只设置 `Content-Type`；
- 随后调用 `httputil.ServeRange`，它设置 `Content-Length`、`Accept-Ranges`，Range 请求返回 `206`；
- **没有设置 `Cache-Control`**；
- **没有设置 `ETag`**；
- **没有设置 `Last-Modified`**。

`internal/processing/media/getfile.go`：

- 只校验账号存在、未被封禁、域名未被限制、附件属于该账号；
- **没有校验帖子可见性**；
- 也就是说，URL 本身就是访问凭证；知道 URL 的人可以取到文件；
- 本地文件缺失时返回 `404`；远端媒体缺失时可能触发重新缓存。

结论：

| 项目 | 行为 |
| --- | --- |
| 可存储 | 可以（没有 `private`/`no-store`），但这是“源站没说不能”，不等于“公开” |
| 新鲜度 | 没有显式 TTL，需要规则 TTL 回退 |
| 再验证 | 没有 ETag/Last-Modified；v1 过期后由正常请求重新 GET。周期性 GET + SHA-256 主动探测为 Deferred 增强 |
| Range | GoToSocial 支持 206；第一版缓存必须旁路 Range |
| 删除检测 | 文件被清理/帖子删除后返回 `404`；v1 由 TTL/正常请求回源和人工 PURGE 控制残留；未来 PROBE 可缩短发现时间 |
| 隐私语义 | GoToSocial 官方文档建议反向代理直接服务该目录时加 `Cache-Control: private, immutable, max-age=604800` |

官方文档 `docs/advanced/caching/assets-media.md` 明确建议：

```nginx
location /assets/ {
    expires 5m;
    add_header Cache-Control "public";
}

location /fileserver/ {
    expires 1w;
    add_header Cache-Control "private, immutable";
}
```

这说明：**GoToSocial 把 `/fileserver` 视为不应由共享缓存复用的内容**，即使它自己在本机文件路径上没有发 `private`。

## 3. `/fileserver/*` S3 模式：302 重定向，必须旁路

`servefile.go:92-98`：

```go
maxAge := int(time.Until(content.URL.Expiry).Seconds())
c.W.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(maxAge)+", immutable")
httputil.Redirect(c, http.StatusFound, content.URL.String())
return
```

结论：

- S3 非代理模式返回 `302 Found` + 预签名 URL；
- `Cache-Control: private`；
- 第一版状态码白名单不含 302，且 `private` 禁止共享缓存；
- **S3 模式的 `/fileserver` 不会被本地缓存**。要缓存 S3 内容，需要代理模式或后续单独设计。

## 4. 对 cloudflared-cache 的直接影响

1. **`/assets` 可以立即做缓存**，但默认只能做到“每次源站内部 304 验证”：缓存内部向源站发 `If-None-Match`，收到 304 后刷新头并重算 Age，客户端收到原缓存对象对应的正常 200 响应及 Body；若客户端自己带条件头，则读写全旁路、由源站处理并可能返回 304。要真正减少 GoToSocial 请求，需要规则显式覆盖 `no-cache`，设置短 TTL（例如 5 分钟）。
2. **`/fileserver` 没有 Validator**。周期性 SHA-256 主动探测曾作为增强设计，现已标记 Abandoned（2026-12-17；原 Deferred from v1）；当前不承诺在 TTL 到期前发现同长度内容变化。
3. **`/fileserver` 是否缓存必须由用户明确决定**。三种选择：
   - **安全模式（推荐第一版）**：不缓存 `/fileserver`，只缓存 `/assets`。命中率有限，但没有额外隐私风险。
   - **公开媒体 opt-in（0.1.0 当前不可用）**：原设计只对**匿名请求**（无 `Cookie`、`Authorization`、`Signature`）读写缓存，并使用 `assume_public_media: true` 显式确认隐私取舍；但该字段与 PURGE 均已 `Abandoned`，显式设置会触发 `config_unsupported` 并禁用整个 Cache。当前应保持 `/fileserver` 默认关闭，不得用普通规则绕过该安全确认；删除后的残留控制只能依赖 TTL/重启与人工删除缓存目录（无运行时 PURGE）。
   - **强制覆盖 `private`**：不建议，违反规范安全规则，且会让共享缓存承担本应由源站决定的可见性判断。
4. **S3 模式不要启用 `/fileserver` 缓存**，除非后续实现重定向代理/签名 URL 处理。
5. **Range 请求第一版旁路**。GoToSocial 支持 Range，缓存层不能返回错误的 200 完整 Body 冒充 206。

## 5. 推荐配置预设

```yaml
cache:
  enabled: true
  rules:
    - name: gts-assets
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/assets/"]
      cache:
        enabled: true
        ttl: 5m
        grace: 1m
        keep: 1h
        ignore_origin_no_cache: true   # 显式覆盖 GoToSocial 的 no-cache（D24，Accepted；按规则 opt-in）

    - name: gts-media
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/fileserver/"]
      cache:
        enabled: false                 # 默认关闭，0.1.0 保持关闭
        # 0.1.0 不可用：assume_public_media=true 会按 D55 触发 config_unsupported 并禁用整个 Cache；
        # 原公开媒体 opt-in 需等待后续范围重新批准，不得用普通规则绕过该安全确认。

    - name: gts-bypass
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/api/", "/users/", "/objects/", "/.well-known/", "/admin/"]
      cache:
        enabled: false
```

环境变量等价形式（Docker 优先）：

```yaml
environment:
  TUNNEL_CACHE_ENABLED: "true"
  TUNNEL_CACHE_DISK_PATH: "/var/cache/cloudflared"
  TUNNEL_CACHE_MAX_SIZE: "2GiB"
  TUNNEL_CACHE_RULES: |
    [
      {"name":"gts-assets","host":"social.example.com","path_prefix":"/assets/","local_ttl":"5m","ignore_origin_no_cache":true},
      {"name":"gts-media","host":"social.example.com","path_prefix":"/fileserver/","enabled":false}
    ]
```

## 6. 需要用户确认的问题

1. GoToSocial 媒体使用 **本地存储** 还是 **S3**？
2. 实例是否允许匿名访问公开帖子？`/fileserver` URL 是否被视为不可猜测的访问凭证？
3. 帖子/媒体删除后，缓存最多允许多久残留（例如 10 分钟、1 小时、24 小时）？
4. 是否可以接受“只对匿名请求缓存和复用 `/fileserver`”的取舍？
5. 是否需要在第一版就注入 `Cloudflare-CDN-Cache-Control`，让 Cloudflare Edge 也缓存公开媒体？（T14 已 `Abandoned`；显式 `cloudflare_ttl` 会触发 `config_unsupported`）

在这些问题确认前，默认配置只缓存 `/assets`，`/fileserver` 保持关闭。周期性无 Validator PROBE、Admin/PURGE/BAN 与 public-media opt-in 字段均已标记 Abandoned（2026-12-17）；当前不存在可用的 `/fileserver` 公开媒体 opt-in，也不得宣称具备 15--60 分钟主动变化发现。

## 7. 如何自行验证

### 7.1 `/assets`

```sh
curl -sSI https://social.example.com/assets/... \
  | grep -iE 'cache-control|etag|content-length'
```

预期：`Cache-Control: no-cache`，有 `ETag`。

带 `If-None-Match` 再请求：

```sh
curl -sSI -H 'If-None-Match: "<etag>"' https://social.example.com/assets/...
```

预期：`304 Not Modified`。

说明：这是客户端自带 `If-None-Match` 的直连验证结果，请求不由缓存条件合成。缓存内部再验证同样向源站发 `If-None-Match` 并收到 304，但该内部 304 不直接返回客户端；无客户端条件时，客户端得到原缓存对象对应的正常 200 响应及 Body。

### 7.2 `/fileserver` 本地存储

```sh
curl -sSI https://social.example.com/fileserver/<account>/<type>/<size>/<file> \
  | grep -iE 'cache-control|etag|last-modified|content-length|accept-ranges'
```

预期（本地存储）：没有 `Cache-Control`、没有 `ETag`、没有 `Last-Modified`；有 `Content-Length` 和 `Accept-Ranges: bytes`。

### 7.3 `/fileserver` S3 模式

```sh
curl -sSI https://social.example.com/fileserver/<account>/<type>/<size>/<file>
```

预期：`302 Found`，`Location` 指向预签名 URL，`Cache-Control: private, max-age=..., immutable`。

## 8. 删除与可见性风险

- GoToSocial 的 `GetFile` 只校验账号、域名、附件归属，不校验帖子可见性；URL 是访问凭证。
- 媒体被清理或帖子删除后，本地文件缺失会导致 `404`；缓存可能在 TTL/Grace/Keep 内继续提供旧内容。
- 因此 `/fileserver` 在 0.1.0 保持关闭；若未来重新纳入缓存范围，必须：
  - 只缓存匿名请求的响应；
  - TTL/Keep 短；
  - 残留控制仅依赖 TTL/重启清理（PURGE 与周期性探测 404/410 当前均未实现，已 `Abandoned`）；
  - 明确披露残留时间，不得宣称主动探测或 PURGE 已提供实时删除感知。
- 不要用“URL 不可猜”作为共享缓存的唯一安全依据。

## 9. 建议观测（当前无 Prometheus 指标实现）

> T10 完整 metrics 与 `X-Cache` 已 `Abandoned`；以下指标名为历史设计，当前不提供运行时数据。现行可用观测为 `X-Cloudflared-Cache: HIT|MISS|BYPASS` 三态标头（D58，默认开启）与结构化日志（DEBUG 级别需 `--loglevel debug`）：

- `cache_request` / `cache_response_not_stored` 日志：确认 `/fileserver` 默认配置下出现 BYPASS 且无写入。
- `cache_store_ready` / `cache_storage_state`：启动恢复与存储只读状态。
- 历史指标（未实现）：`cache_bypass_total`、`cache_requests_total`、`cache_origin_requests_total{purpose="probe"}`、`cache_objects`、`cache_evictions_total`。

## 10. 验收测试用例

| 用例 | 输入 | 预期 |
| --- | --- | --- |
| GTS-A1 | 两次匿名 GET `/assets/x.css` | 第一次 MISS，第二次按 `no-cache` 触发缓存内部条件验证（源站 304）；客户端最终收到正常 200 响应及 Body（非 304）；若开启 `ignore_origin_no_cache` 且新鲜期内则 HIT（HIT 复用不依赖 T8 stale；T8 stale serving 已 `Abandoned`） |
| GTS-A2 | 带正确 `If-None-Match` | 因客户端条件请求全旁路由源站返回 304，不传输 Body |
| GTS-A3 | 内部再验证源站 304 携带 `Set-Cookie` | 不写入共享 metadata；仅本次最终响应可见；后续 HIT 不重现 |
| GTS-F1 | 匿名 GET `/fileserver/...`，默认配置 | BYPASS，不写盘 |
| GTS-F2 | 带 Cookie GET `/fileserver/...`，媒体规则开启 | BYPASS，不读不写 |
| GTS-F3 | 匿名 GET `/fileserver/...`，媒体规则开启（含 `assume_public_media`） | 当前 0.1.0：配置触发 `config_unsupported` 并禁用 Cache（不写盘）；原设计用例保留为历史 |
| GTS-F4 | 媒体规则开启，缓存对象 TTL 已过，正常请求回源得到 404 | 不返回旧对象；主动 PROBE 的 404 连续确认用例已 Abandoned |
| GTS-S1 | S3 模式 GET `/fileserver/...` | 302 旁路，不写盘，不跟随 |
| GTS-B1 | GET `/api/v1/...` | BYPASS |

## 11. 2026-12-26 生产 Soak 实测补充（生产实例，S3+CloudFront 形态；主机名已脱敏）

本节为真实生产环境补充事实，不改变上述 Pending/Abandoned 状态；完整记录见 `docs/acceptance/soak-2026-12-26-pinepods-gts.md`。

1. **源站行为与本文基线一致**（上游 main 2026-12-26 复核）：`/assets` = `no-cache` + 每文件 ETag（源站强 ETag，经 CF 后弱化 `W/`）；对 identity 请求无 `Content-Encoding`；`/fileserver` S3 模式 302 + `private`（GTS-S1 实测 BYPASS，不写盘）；带凭证 API 四重拦截（Bearer/`no-store`/gzip/私有数据）全部 BYPASS。
2. **路由面核实**：全实例唯一静态挂载点为 `/assets`（含 themes/Fork-Awesome 字体/settings 面板 js/css）；帖子页显式 `no-store`。规则 `path_prefix: /assets` 即覆盖全部静态资源。
3. **官方缓存建议对齐**（docs.gotosocial.org `advanced/caching/assets-media`）：assets `expires 5m` + `public`、fileserver `private, immutable` 1 周、且 fileserver 方案仅适用本地存储——与本文 §2/§3/§4 结论一致；soak 选项 B（`local_ttl 1h`）为官方 5 分钟建议的知情放宽（文件名不带哈希，陈旧窗口= TTL）。
4. **新发现（阻塞 T13 闭环）**：CF 边缘默认缓存静态扩展名导致引擎被架空（PD-14 `client_conditional` 全旁路），需 CF Cache Rule Bypass 让位（已做，实证生效）；此后 identity 请求经 CF 后引擎看到的源站响应仍带压缩（`content_encoding_present`、committed=0）——推断 CF 改写发往 tunnel 的请求 `Accept-Encoding`，判决实验与对策见 soak 文档 §3.4。
5. **安全旁路实证**：真实联邦流量（signature/authorization/method/upgrade，累计 763+ bypass）零误存，GTS-A2/B1/F1/S1 语义在真实环境成立。
