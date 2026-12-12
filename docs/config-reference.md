# 配置参考

> 需求见 `requirements.md`；决策见 `decisions.md`；GTS 预设见 `gotosocial.md`。

## 1. 来源与优先级

从高到低：

1. 命令行参数（如 `--cache-config`）；
2. 环境变量；
3. 独立缓存配置文件（`--cache-config` / `CLOUDFLARED_CACHE_CONFIG`）；
4. 主配置 `config.yml` 的顶层 `cache:` 段；
5. 内置默认值。

约束：

- 缓存配置只来自本地，不接受 Cloudflare 远程配置下发。
- 所有来源最终映射到同一个 `cache.Config`。
- 未知字段在独立缓存文件中严格报错；在主配置中至少产生 warning。
- 非法值一律启动失败，不得静默降级为“随便缓存”。

> 当前代码状态：环境变量、`TUNNEL_CACHE_RULES`/`_FILE`、`CLOUDFLARED_CACHE_CONFIG` 有解析代码；CLI `--cache-config` 与主配置 `cache:` 段尚未接入。未设置 `TUNNEL_CACHE_ENABLED` 时，存在规则来源会触发配置加载，独立 YAML 可自行设置 `enabled: true`；显式 `TUNNEL_CACHE_ENABLED=false` 则优先关闭。此处“已接入”仅指解析/启动门控，不代表缓存数据路径可用。CFG-006 的来源顺序与合并粒度已确定（D43 Accepted：标量字段级覆盖、rules 整体替换、显式空列表=清空、CLI 仅显式 flag 生效、null/重复 JSON 键/非规范键名在缓存配置子树内拒绝、空缓存配置文件视为 `{}`、合并后统一校验）；CLI 与主配置接线（T1b）尚未实施。

## 2. 环境变量

### 2.1 总开关与存储

| 变量 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `TUNNEL_CACHE_ENABLED` | bool | `false` | 总开关 |
| `TUNNEL_CACHE_DISK_PATH` | path | `/var/cache/cloudflared` | 缓存目录（兼容别名 `TUNNEL_CACHE_DIRECTORY`） |
| `TUNNEL_CACHE_MAX_SIZE` | size | `2GiB` | 磁盘缓存上限 |
| `TUNNEL_CACHE_MAX_OBJECT_SIZE` | size | `64MiB` | 单对象上限 |
| `TUNNEL_CACHE_MIN_FREE_BYTES` | size | `0` | 触发主动剩余空间检查；低于该值停止新写入；`0` 关闭 |
| `TUNNEL_CACHE_MEMORY_INDEX_BUDGET` | size | `32MiB` | 索引内存预算 |
| `TUNNEL_CACHE_DURABILITY` | enum | `meta` | `none`/`meta`/`full` |
| `TUNNEL_CACHE_RULES` | JSON array | `[]` | 规则列表（内联，适合小规模） |
| `TUNNEL_CACHE_RULES_FILE` | path | 空 | 规则 JSON 文件（适合 10+ 站点/复杂规则） |
| `CLOUDFLARED_CACHE_CONFIG` | path | 空 | 独立 YAML 配置 |

### 2.2 默认新鲜度

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_DEFAULT_TTL` | `1h` | 无显式新鲜度时的回退 |
| `TUNNEL_CACHE_DEFAULT_GRACE` | `30m` | stale 可返回窗口 |
| `TUNNEL_CACHE_DEFAULT_KEEP` | `24h` | 对象保留用于验证 |

### 2.3 主动探测（Deferred from v1）

> 以下字段描述未来可选 PROBE 增强。当前代码已可解析本表全部环境变量（运行时不生效），但主动调度/探测运行时尚未实现；它们不属于 v1 可用能力或发布门槛，不应配置后假定资源变化会被自动发现。

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_PROBE_ENABLED` | `false` | 是否启用后台探测 |
| `TUNNEL_CACHE_PROBE_SCHEDULER` | `edf` | 调度器 |
| `TUNNEL_CACHE_PROBE_SCAN_INTERVAL` | `5m` | 扫描间隔 |
| `TUNNEL_CACHE_PROBE_MIN_INTERVAL` | `15m` | 最短间隔 |
| `TUNNEL_CACHE_PROBE_MAX_INTERVAL` | `60m` | 最长间隔 |
| `TUNNEL_CACHE_PROBE_CONCURRENCY` | `1` | 并发 |
| `TUNNEL_CACHE_PROBE_RATE` | `2/min` | 全局探测速率 |
| `TUNNEL_CACHE_PROBE_TIMEOUT` | `30s` | 单次探测超时 |
| `TUNNEL_CACHE_PROBE_MAX_DOWNLOAD` | `64MiB` | 单次探测最大字节 |
| `TUNNEL_CACHE_PROBE_BACKOFF_MIN` | `1m` | 失败退避下限 |
| `TUNNEL_CACHE_PROBE_BACKOFF_MAX` | `1h` | 失败退避上限 |
| `TUNNEL_CACHE_NOT_FOUND_CONFIRMATIONS` | `2` | 404/410 确认次数 |
| `TUNNEL_CACHE_NOT_FOUND_RECHECK` | `1m` | 确认间隔 |

### 2.4 Stale / Admin / 观测

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_SERVE_STALE_ON_ERROR` | `true` | 源站错误时是否 stale |
| `TUNNEL_CACHE_MAX_STALE` | `30m` | stale 最大年龄 |
| `TUNNEL_CACHE_ALLOW_STALE_ON_500` | `false` | 500 是否允许 stale |
| `TUNNEL_CACHE_ADMIN_ENABLED` | `false` | 管理接口 |
| `TUNNEL_CACHE_ADMIN_LISTEN` | `127.0.0.1:8080` | 监听地址 |
| `TUNNEL_CACHE_ADMIN_TOKEN_FILE` | 空 | token 文件 |
| `TUNNEL_CACHE_METRICS` | `true` | 指标 |
| `TUNNEL_CACHE_X_CACHE_HEADER` | `false` | 是否输出 X-Cache |
| `TUNNEL_CACHE_REDACT_HOST` | `false` | 日志中脱敏 host |

### 2.5 简单静态目录模式

如果只需要缓存一个或几个目录，不必写 JSON。以下变量会生成一条名为 `env-static` 的规则：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_HOSTS` | `*` | 逗号分隔的主机名；`*` 表示所有 host |
| `TUNNEL_CACHE_PATH_PREFIXES` | 空 | 逗号分隔的路径前缀；简单模式下必须至少提供一个 |
| `TUNNEL_CACHE_PATHS` | 空 | 逗号分隔的精确路径 |
| `TUNNEL_CACHE_EXTENSIONS` | 空 | 可选附加过滤，例如 `.css,.js,.webp,.woff2` |
| `TUNNEL_CACHE_METHODS` | `GET,HEAD` | 逗号分隔 |
| `TUNNEL_CACHE_TTL` | 继承 `defaults.ttl` | 简单规则的新鲜度 |
| `TUNNEL_CACHE_GRACE` | 继承 `defaults.grace` | stale 窗口 |
| `TUNNEL_CACHE_KEEP` | 继承 `defaults.keep` | 保留时间 |
| `TUNNEL_CACHE_IGNORE_NO_CACHE` | `false` | 是否覆盖源站 `no-cache`（D24，高风险） |
| `TUNNEL_CACHE_ANONYMOUS_ONLY` | `true` | 只对无身份头请求读写 |
| `TUNNEL_CACHE_CLOUDFLARE_TTL` | 空 | 非空时注入 `Cloudflare-CDN-Cache-Control` |

示例：

```yaml
environment:
  TUNNEL_CACHE_ENABLED: "true"
  TUNNEL_CACHE_DISK_PATH: "/var/cache/cloudflared"
  TUNNEL_CACHE_MAX_SIZE: "2GiB"
  TUNNEL_CACHE_HOSTS: "social.example.com"
  TUNNEL_CACHE_PATH_PREFIXES: "/assets/,/static/"
  TUNNEL_CACHE_EXTENSIONS: ".css,.js,.mjs,.webp,.woff2"
  TUNNEL_CACHE_TTL: "5m"
  TUNNEL_CACHE_GRACE: "1m"
  TUNNEL_CACHE_KEEP: "1h"
```

规则：

- 简单变量只生成一条规则，名称为 `env-static`。
- 如果设置了 `TUNNEL_CACHE_RULES`，则简单规则变量（`HOSTS`、`PATH_PREFIXES`、`PATHS`、`EXTENSIONS`、`METHODS`、`TTL`、`GRACE`、`KEEP`、`IGNORE_NO_CACHE`、`ANONYMOUS_ONLY`、`CLOUDFLARE_TTL`）必须为空，否则启动失败，避免两套规则来源冲突。需要全局默认时用 `TUNNEL_CACHE_DEFAULT_TTL`/`DEFAULT_GRACE`/`DEFAULT_KEEP`。
- 全局存储/探测/观测变量（`MAX_SIZE`、`DISK_PATH`、`PROBE_*`、`X_CACHE_HEADER` 等）对两种模式都生效。
- `TUNNEL_CACHE_PATH_PREFIXES` 和 `TUNNEL_CACHE_PATHS` 至少提供一个，否则简单模式不生效。
- Host 大小写不敏感；`*` 表示所有 host，建议在多应用环境中显式列出。
- 路径前缀按路径边界匹配；`/media` 不匹配 `/mediator`。

## 3. YAML 完整结构

```yaml
cache:
  enabled: false
  directory: /var/cache/cloudflared
  max_size: 2GiB
  max_object_size: 64MiB
  min_free_bytes: 0           # 0 关闭主动剩余空间阈值
  memory_index_budget: 32MiB
  durability: meta            # none | meta | full

  defaults:
    ttl: 1h
    grace: 30m
    keep: 24h

  rules:
    - name: public-media
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/assets/"]
        paths: []
        extensions: []          # 可选附加过滤，不能单独决定缓存
        methods: ["GET", "HEAD"]
        request_headers: {}
      cache:
        enabled: true
        ttl: 5m
        grace: 1m
        keep: 1h
        ignore_origin_no_cache: false
        allow_cookie_public: false
        anonymous_only: true
        assume_public_media: false
        cloudflare_ttl: ""
        probe:
          enabled: true
          interval: 30m

  probe:
    enabled: false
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
    not_found_confirmations: 2
    not_found_recheck: 1m

  stale:
    serve_on_origin_error: true
    max_stale: 30m
    allow_500: false

  admin:
    enabled: false
    listen: 127.0.0.1:8080
    token_file: ""

  observability:
    metrics: true
    x_cache_header: false
    redact_host: false
```

## 4. 字段语义

### 4.1 规则匹配

- `hosts`：大小写不敏感；支持 ASCII DNS 名称、IPv4、带方括号的 IPv6，可带 1–65535 端口；单独的 `*` 匹配所有 host。国际化域名需先转成 punycode；不支持 `*.example.com` 等模式通配符。DNS 尾点会被忽略，IP 使用规范字面量比较；规则带端口时与请求有效端口比较：无端口请求的有效端口为固定 `keyDefaultPort = "443"`（D50），规则 `host:80` 只匹配显式 `:80`；不带端口时只比较 host。
- `path_prefixes`：按路径边界匹配。`/media` 匹配 `/media` 和 `/media/...`，不匹配 `/mediator`；以 `/` 结尾的前缀只匹配该目录前缀（`/assets/` 不匹配 `/assets`）。匹配使用 `EscapedPath`。
- `paths`：精确路径（`EscapedPath`）。
- `extensions`：可选附加过滤（例如 `[".css", ".js", ".webp"]`）；只有同时命中 host/路径规则才生效，不能单独构成缓存规则。
- `methods`：默认 `GET`、`HEAD`。
- `request_headers`：全部条件必须命中；缺失头不命中；头名大小写不敏感，值按 OWS 裁剪后做大小写不敏感的精确比较；同一头有多个字段值时，所有值都必须等于期望值，否则不命中（逗号列表不会自动拆分）。非法头名或仅大小写不同的重复条件启动失败（CFG-005）。`Host` 请使用 `hosts` 表达，`request_headers` 只检查 `req.Header`。YAML 与 JSON 规则模式均支持该字段，解析结果一致（D44 Accepted）。
- 响应头规则匹配条件不属于 v1（D44）；响应侧安全检查由统一响应准入独立执行，不因收窄减少。
- 规则按数组顺序匹配，第一条命中生效。
- 未匹配任何规则 → BYPASS。

### 4.2 规则策略

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `enabled` | `true`（规则存在时） | `false` 显式旁路 |
| `ttl` | 继承 defaults | 无显式新鲜度时使用 |
| `grace` | 继承 defaults | stale 窗口 |
| `keep` | 继承 defaults | 保留时间 |
| `ignore_origin_no_cache` | `false` | 显式覆盖源站 `no-cache`；仅建议公开静态资源 |
| `allow_cookie_public` | `false` | 第一版不实现；保留字段 |
| `anonymous_only` | `true` | 只对无身份头请求读写 |
| `assume_public_media` | `false` | 显式承认 `/fileserver` 的隐私取舍 |
| `cloudflare_ttl` | 空 | 非空时注入 `Cloudflare-CDN-Cache-Control` |
| `probe.enabled` | 继承全局 | 是否纳入探测 |
| `probe.interval` | 继承全局 | 目标探测间隔 |

### 4.3 尺寸与时长

- 尺寸：数字（支持小数，如 `1.5GiB`，结果截断为整数字节）+ 可选单位；二进制 `KiB`/`MiB`/`GiB`/`TiB`（1024 进制），十进制 `KB`/`MB`/`GB`/`TB`（1000 进制），无单位或 `B` 按字节。
- 时长：Go duration 语法（`30s`、`5m`、`1h`、`24h`、`1.5h`），额外支持 `d`（天）和 `w`（周）后缀，如 `1d`、`2w`；负数非法。
- 解析失败 → 启动失败，指出字段名。

## 5. 校验规则

| 条件 | 行为 |
| --- | --- |
| `probe.enabled=true` 且 `cache.enabled=false` | 启动失败 |
| `min_interval > max_interval` | 启动失败 |
| `max_object_size > max_size` | 启动失败 |
| `min_free_bytes < 0` | 启动失败 |
| 可用空间低于 `min_free_bytes` | 停止新写入；已有对象仍可读取；空间恢复后由维护检查恢复 |
| `ttl/grace/keep` 为负 | 启动失败 |
| `concurrency <= 0` 或 `rate <= 0` | 启动失败 |
| `hosts` 中含非法 DNS/IP、非法端口、URL 或部分通配符 | 启动失败；仅允许单独的 `*` 表示任意 host |
| `admin.enabled=true` 且 listen 非 loopback 且无 token | 启动失败 |
| `admin.listen` host 为空（如 `:8080`，监听所有接口） | 视为非 loopback，必须配置 token，否则启动失败 |
| `admin.token_file` 存在但不可读 | 启动失败 |
| `admin.token_file` 权限含 group/world 可访问位 | 启动失败（要求 `chmod 600`） |
| 规则名为空或重复 | 启动失败 |
| 任何规则（简单模式、JSON、YAML 均如此）未设置 `path_prefixes` 和 `paths` | 启动失败 |
| `enabled=true` 但没有任何规则 | 启动失败 |
| `probe.scheduler` 不是 `edf` | 启动失败 |
| 规则同时设置 `assume_public_media=true` 和 `allow_cookie_public=true` | 启动失败（第一版不支持） |
| 缓存目录不可写 | 记录错误，禁用缓存，Tunnel 继续 |
| 元数据恢复失败 | 记录错误，禁用/清理失败对象，Tunnel 继续 |
| 未知字段（独立缓存文件） | 启动失败 |
| 未知字段（主配置） | 至少 warning |

## 6. JSON 规则（环境变量）

`TUNNEL_CACHE_RULES` 接受数组：

```json
[
  {
    "name": "gts-assets",
    "host": "social.example.com",
    "path_prefix": "/assets/",
    "methods": ["GET", "HEAD"],
    "enabled": true,
    "local_ttl": "5m",
    "grace": "1m",
    "keep": "1h",
    "ignore_origin_no_cache": true
  },
  {
    "name": "gts-media",
    "host": "social.example.com",
    "path_prefix": "/fileserver/",
    "enabled": false
  }
]
```

字段：

| JSON 字段 | 对应 YAML |
| --- | --- |
| `name` | `rules[].name` |
| `host` / `hosts` | `rules[].match.hosts` |
| `path_prefix` / `path_prefixes` | `rules[].match.path_prefixes` |
| `path` / `paths` | `rules[].match.paths` |
| `extensions` | `rules[].match.extensions` |
| `methods` | `rules[].match.methods` |
| `request_headers` | `rules[].match.request_headers` |
| `enabled` | `rules[].cache.enabled` |
| `local_ttl` | `rules[].cache.ttl` |
| `grace` / `keep` | `rules[].cache.grace/keep` |
| `ignore_origin_no_cache` | 同名 |
| `anonymous_only` | 同名 |
| `assume_public_media` | 同名 |
| `cloudflare_ttl` | 同名 |
| `probe` | `rules[].cache.probe` |

约束：

- 环境变量中不得放 token、Cookie、Authorization。
- JSON 解析失败 → 启动失败。
- 未知字段 → 启动失败。

## 7. 推荐示例

### 7.0 最简单：环境变量目录缓存

```yaml
environment:
  TUNNEL_CACHE_ENABLED: "true"
  TUNNEL_CACHE_HOSTS: "social.example.com"
  TUNNEL_CACHE_PATH_PREFIXES: "/assets/"
  TUNNEL_CACHE_TTL: "5m"
  TUNNEL_CACHE_MAX_SIZE: "2GiB"
  TUNNEL_CACHE_X_CACHE_HEADER: "false"
```

这等价于一条 `env-static` 规则，未配置的路径仍然 BYPASS。

### 7.1 GoToSocial 保守默认（只缓存 /assets，尊重 no-cache）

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
        ignore_origin_no_cache: false
    - name: gts-media
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/fileserver/"]
      cache:
        enabled: false
```

此时 `/assets` 每次复用都会用 ETag 验证，收益是避免重复传输 Body。若确认要获得 TTL 命中，可按 Accepted 决策 D24 显式将 `ignore_origin_no_cache` 改为 `true`，但仅适用于确认可公开共享的资源。

### 7.2 GoToSocial 公开媒体 opt-in（需用户确认；主动探测为未来增强）

> 此示例的 `probe.enabled` 仅描述未来 PROBE 实现后的配置；v1 不执行主动探测。未实现 PROBE 时，媒体变化检测依赖 TTL 到期后的正常请求回源和人工 PURGE。

```yaml
cache:
  enabled: true
  rules:
    - name: gts-public-media
      match:
        hosts: ["social.example.com"]
        path_prefixes: ["/fileserver/"]
      cache:
        enabled: true
        ttl: 10m
        grace: 2m
        keep: 1h
        anonymous_only: true
        assume_public_media: true
  probe:
    enabled: true
    min_interval: 15m
    max_interval: 60m
```

### 7.3 多应用网关

> 10+ 站点或每站点多条规则时，建议把下面的规则放进挂载文件，而不是内联环境变量；见第 10.3 节。

```yaml
cache:
  enabled: true
  defaults:
    ttl: 10m
    grace: 1m
    keep: 1h
  rules:
    - name: app1-static
      match:
        hosts: ["a.example.com"]
        path_prefixes: ["/static/"]
      cache:
        enabled: true
        ttl: 1h
    - name: app2-public-api
      match:
        hosts: ["b.example.com"]
        paths: ["/api/public/config"]
      cache:
        enabled: true
        ttl: 30s
    - name: bypass-private
      match:
        hosts: ["a.example.com", "b.example.com"]
        path_prefixes: ["/api/", "/admin/", "/login/"]
      cache:
        enabled: false
```

## 8. 参考映射（非兼容承诺）

完整说明见 `static-cache.md`。这里只列出参考 nginx 时的对应关系，便于理解；不要求与 nginx 行为完全一致。

| nginx | 本项目 |
| --- | --- |
| `proxy_cache_path` | `directory` + `max_size` + `memory_index_budget` |
| `inactive` | v1 用 `keep` + LRU 近似，没有独立字段 |
| `proxy_cache_valid` | 规则 `ttl`（v1 只对 200/203/204） |
| `proxy_cache_lock` | singleflight，默认开启 |
| `proxy_cache_background_update` | stale + 后台刷新 |
| `proxy_cache_use_stale` | `stale.serve_on_origin_error` + 状态集合 |
| `proxy_cache_revalidate` | 条件验证 |
| `proxy_ignore_headers` | 不提供 |
| `X-Cache-Status` | `observability.x_cache_header`，默认关闭 |
| `ngx_cache_purge` | Admin PURGE/BAN |

注意：`/fileserver` 默认关闭；`/assets` 默认尊重 `no-cache`。这与 nginx 里“直接 alias 静态目录并加 expires”的做法不同，因为这里不能绕过源站的隐私/缓存语义。

## 9. 安全提示

- `ignore_origin_no_cache` 只应用于公开、可安全共享的静态资源。
- `assume_public_media` 是显式风险确认；开启前必须阅读 `gotosocial.md`。
- 不要把缓存规则建立在“URL 难猜”上作为唯一安全边界。
- 任何允许 Cookie/Authorization 请求复用的配置都视为高风险，第一版不支持。
- 管理 token 文件权限应为 0600，且不得提交到仓库。

## 10. 配置规模与 OS 限制

### 10.1 环境变量的真实限制

Linux（本机实测 `getconf ARG_MAX = 2097152`，`PAGE_SIZE = 4096`）：

| 层级 | 限制 | 说明 |
| --- | --- | --- |
| 单个环境变量字符串 | 约 128 KiB（`MAX_ARG_STRLEN = 32 × PAGE_SIZE`） | 超过会导致 `execve E2BIG`，容器无法启动 |
| 全部 argv + envp | 约 2 MiB（`ARG_MAX`） | 所有环境变量总和 |
| 环境变量数量 | 无固定上限 | 受总大小限制，不是“只能十几个” |
| Docker / Compose | 无单独数量限制 | 启动容器时仍受 Linux `execve` 限制 |
| Kubernetes ConfigMap | 单个对象约 1 MiB（etcd 约 1.5 MiB） | env 来源的上限 |
| Windows 环境块 | 约 32767 字符 | 非 Linux 部署要注意 |
| systemd | 受 `ARG_MAX`；建议用 `EnvironmentFile` | 不适合塞大 JSON |

结论：

- 10 几个网站**完全放得下**：一条规则通常 150～400 字节，10～20 条大约 2～8 KiB，远低于 128 KiB。
- 真正的问题不是容量，而是可维护性、转义、可见性和更新方式。

### 10.2 本项目的建议上限

| 项目 | 建议值 | 行为 |
| --- | --- | --- |
| `TUNNEL_CACHE_RULES` 内联 JSON | 硬上限 64 KiB | 超过启动失败，提示改用文件 |
| 内联 JSON 警告阈值 | 8 KiB | 记录 warning，建议改用 `TUNNEL_CACHE_RULES_FILE` |
| 单个配置文件 | 4 MiB | 超过启动失败 |
| 规则数量 | 1000 条 | 超过启动失败 |
| 单条规则大小 | 8 KiB | 超过启动失败 |

这些是本项目自己的保护阈值，不是 OS 极限；目的是提前失败并给出可操作的错误。

### 10.3 多站点建议

| 规模 | 建议 |
| --- | --- |
| 1～3 个目录/站点 | 环境变量简单模式即可 |
| 4～10 个站点 | 可以用 `TUNNEL_CACHE_RULES`，但注意转义 |
| 10+ 个站点或每站点多条规则 | 用挂载文件：`TUNNEL_CACHE_RULES_FILE` 或 `CLOUDFLARED_CACHE_CONFIG` |
| 需要版本管理/代码审查 | 用 YAML 配置文件，纳入 Git |

文件方式的额外好处：

- 不受单个环境变量 128 KiB 限制；
- 不需要在 Compose/Shell 里转义 JSON；
- 可以用 Git 审查和回滚；
- 不通过 `docker inspect` 暴露全部规则（仍建议不要把秘密放规则里）。

文件方式的代价：

- 需要挂载 volume；
- 修改后需要重启容器（第一版不做缓存配置热加载）；
- 文件权限和路径要正确。

## 11. 高级规则字段（Proposed）

> 这些字段参考 Cloudflare Cache Rules 和 CloudFront cache policies，第一版不要求实现；实现前需在 `decisions.md` 中把对应决策改为 Accepted。

### 11.1 TTL 模式

```yaml
cache:
  rules:
    - name: static-assets
      cache:
        enabled: true
        ttl_mode: respect_origin   # respect_origin | override_origin | clamp
        ttl: 5m                    # override_origin 时使用
        default_ttl: 1h            # clamp 时源站无 TTL 的回退
        min_ttl: 0s                # clamp 下限
        max_ttl: 24h               # clamp 上限
        status_ttl:                # 可选：按状态码覆盖
          200: 5m
          404: 0s
```

语义：

| 模式 | 行为 |
| --- | --- |
| `respect_origin` | 有 Cache-Control/Expires 就遵守；没有则用 `default_ttl`/规则 `ttl` |
| `override_origin` | 忽略源站新鲜度，用 `ttl`；仍不覆盖 `private`/`no-store` |
| `clamp` | 遵守源站 TTL，但限制在 `[min_ttl, max_ttl]` |

安全约束：

- `min_ttl > 0` **不能**让 `private`/`no-store` 变成可缓存；
- `no-cache` 只有 `ignore_origin_no_cache: true` 才能覆盖；
- `status_ttl` 不能给 401/403/5xx 开启正缓存，除非显式规则。

### 11.2 Cache key

```yaml
cache:
  rules:
    - name: static-assets
      cache:
        cache_key:
          query: all          # all | ignore | allowlist | except
          query_params: []    # allowlist/except 时使用
          headers: []         # 额外参与 key 的请求头
          cookies: none       # none | allowlist
          host: true
          sort_query: false   # 默认不排序，避免改变签名 URL 语义
```

约束：

- 默认 `query: all`，不排序、不删除；
- `query: ignore` 只能用于明确无 query 语义的静态目录；
- `headers` 白名单最多 50 个；
- `cookies` 白名单只用于显式公开资源，Cookie 请求仍默认 BYPASS；
- `Vary` 继续自动参与；`Accept-Encoding` 继续隐式参与，但有效 variant 必须对应源站线上协商和 Transport 后的表示；见 Proposed D42，确认前不得假设入口原始头就是有效值；
- 高基数值（UA、用户 Cookie）不得进入 key。

### 11.3 预设

```yaml
cache:
  rules:
    - name: static-assets
      preset: static-assets
    - name: bypass-api
      preset: bypass-dynamic
```

预设只是展开为普通规则，最终配置必须可审查。

### 11.4 与 CF/CloudFront 的对应

| 能力 | Cloudflare | CloudFront | 本项目 |
| --- | --- | --- | --- |
| TTL 模式 | edge_ttl respect/override/bypass | min/default/max | respect_origin/override_origin/clamp |
| 状态码 TTL | `status_code_ttl` | 不直接支持 | `status_ttl`（Proposed） |
| query key | include/exclude/ignore | none/all/allowlist | all/ignore/allowlist/except（Proposed） |
| header key | include/check presence | allowlist | headers 白名单（Proposed） |
| cookie key | include/check presence | none/all/allowlist | none/allowlist（Proposed） |
| Vary 策略 | normalize/passthrough/bypass | 依赖源站 | 尊重 Vary；规范化后续 |
| 预设 | templates | managed policies | presets |

完整讨论见 `rule-model.md`。
