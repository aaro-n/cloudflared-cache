# 配置参考

> 需求见 `requirements.md`；决策见 `decisions.md`；GTS 预设见 `gotosocial.md`。
>
> **范围收敛（2026-12-17）：** 本文中属于已 `Abandoned` 功能的配置字段（如 `stale.*`、`probe.*`、`admin.*`、`metrics`、`x_cache_header`、`memory_index_budget`、`cloudflare_ttl`、`allow_cookie_public`、`assume_public_media`、`anonymous_only=false` 等）仅保留解析与显式拒绝行为：显式启用时按 D55/PD-07 禁用 Cache + Warn（`config_unsupported`），不得视为已支持能力或未来待实现承诺。当前实际功能状态见 [`feature-status.md`](feature-status.md)。`observability.status_header` / `TUNNEL_CACHE_STATUS_HEADER` 是已实现的诊断响应头开关（默认 `true`），独立于已 `Abandoned` 的旧 `x_cache_header`；不得把旧字段当作该开关（见 §4.4）。

## 1. 来源与优先级

配置来源分两层（D56 / CFG-006）：

**文件选择**（只决定独立缓存文件路径，不提供字段值）：

1. `--cache-config`（非空）；
2. `CLOUDFLARED_CACHE_CONFIG`（非空）；
3. 不加载独立缓存文件。

`--cache-config ""` 视为未设置；选中文件读取或解析失败按 D55 禁用 Cache，**不回退**另一选择器。

`--cache-config` 同时注册在 `tunnel` 父命令与 `run` 子命令上：`cloudflared tunnel --cache-config <file> run ...` 与 `cloudflared tunnel run --cache-config <file> ...` 两种形式均可用（`patches/0006`）。

独立配置、rules 与 admin token 文件必须是普通文件；Linux 以 `O_NOFOLLOW|O_NONBLOCK` 打开后 `fstat` 校验类型，符号链接、FIFO、设备等会被拒绝，FIFO 不会阻塞启动（非 Linux 按 D52 禁用 Cache）。

**字段合并**（低到高）：

1. 内置默认值；
2. 主配置 `config.yml` 的顶层 `cache:` 段；
3. 独立缓存配置文件；
4. 环境变量 `TUNNEL_CACHE_*`。

D43 的 CLI 字段层保留（CLI → env → 独立文件 → 主配置 → 默认），但当前没有逐字段 Cache CLI flag，该层为空；`--cache-config` 只是文件选择器。`TUNNEL_CACHE_ENABLED=false` 单独设置不请求加载；显式 `true`、非空非法值或其他 payload source/标量 env 设置会请求加载（非法值走 D55 `config_invalid` + Warn，不得静默忽略）；当存在其他 payload source 时，显式值与其他字段一样按层序覆盖。

约束：

- 缓存配置只来自本地，不接受 Cloudflare 远程配置下发。
- 所有来源最终映射到同一个 `cache.Config`；字段级覆盖，rules 整体替换（显式空列表清空）。
- 独立缓存文件必须是有效 YAML 文档：空内容（仅空格/LF/CR）按 D43 视为 `{}`；`---` 为空层；仅注释或单独 `...` 报 `CFG-007`。
- 未知字段在独立缓存文件与主配置 `cache:` 子树中均严格报错；经集成层按 D55 转为 `reason=config_invalid` + Warn 并禁用 Cache，Tunnel 继续。
- 非法值由解析器返回错误；集成层按 D55 禁用 Cache 并 Warn（不得静默降级为“随便缓存”）。
- `TUNNEL_CACHE_*` 与 `--cache-config` 在启动日志中脱敏。

> 当前代码状态：环境变量、`TUNNEL_CACHE_RULES`/`_FILE`、`CLOUDFLARED_CACHE_CONFIG`、CLI `--cache-config` 与主配置 `cache:` 段均已接入 `SetupWithSources`；独立文件空内容按 D43 视为 `{}`（`patches/0002-config.patch` 已生成并应用）；组装二进制已验证非法主配置 YAML 与顶层重复 `cache:` 键的 fail-fast 行为。配置接线与缓存运行时（HIT/存储读写、再验证）均已实现并验收（CFG-006 独立复审 `Accepted`，2026-12-17；状态见 [`feature-status.md`](feature-status.md)）。证据边界：`ReadConfigFile → Configuration.Cache → SetupWithSources → prepareTunnelConfig` 的 in-process 端到端测试受 CFG6 B-4（不新增上游测试文件）约束未加入仓库，保留为 P3；真实 CI/镜像/Release 验证历史记录为已于 2026-12-23/24 完成（见 `feature-status.md` §4.2；2026-12-25 对账待核实，见 §4.2a）。

## 2. 环境变量

### 2.1 总开关与存储

| 变量 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `TUNNEL_CACHE_ENABLED` | bool | `false` | 总开关 |
| `TUNNEL_CACHE_DISK_PATH` | path | `/var/cache/cloudflared` | 缓存目录（兼容别名 `TUNNEL_CACHE_DIRECTORY`） |
| `TUNNEL_CACHE_MAX_SIZE` | size | `2GiB` | 磁盘缓存上限 |
| `TUNNEL_CACHE_MAX_OBJECT_SIZE` | size | `64MiB` | 单对象上限 |
| `TUNNEL_CACHE_MIN_FREE_BYTES` | size | `0` | 触发主动剩余空间检查；低于该值停止新写入；`0` 关闭 |
| `TUNNEL_CACHE_MEMORY_INDEX_BUDGET` | size | `32MiB` | 已 `Abandoned`：仅解析/显式拒绝（任何显式设置均 `config_unsupported` 并禁用 Cache）；无运行时索引预算实现 |
| `TUNNEL_CACHE_DURABILITY` | enum | `meta` | `none`/`meta`/`full` |
| `TUNNEL_CACHE_RULES` | JSON array | `[]` | 规则列表（内联，适合小规模） |
| `TUNNEL_CACHE_RULES_FILE` | path | 空 | 规则 JSON 文件（适合 10+ 站点/复杂规则） |
| `CLOUDFLARED_CACHE_CONFIG` | path | 空 | 独立 YAML 配置 |

### 2.2 默认新鲜度

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_DEFAULT_TTL` | `1h` | 无显式新鲜度时的回退 |
| `TUNNEL_CACHE_DEFAULT_GRACE` | `30m` | Grace 保留窗口元数据；T8 stale serving 已 `Abandoned`，当前不返回 stale 响应 |
| `TUNNEL_CACHE_DEFAULT_KEEP` | `24h` | 对象保留用于验证 |

### 2.3 主动探测（Abandoned，2026-12-17；原 Deferred from v1）

> 以下字段描述已 `Abandoned` 的 PROBE 能力。当前代码可解析本表全部环境变量，但运行时不生效（显式启用按 D55/PD-07 触发 `config_unsupported`，禁用 Cache 并 Warn）；主动调度/探测运行时不再实现，不属于 0.1.0 可用能力或发布门槛，不应配置后假定资源变化会被自动发现。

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
| `TUNNEL_CACHE_X_CACHE_HEADER` | `false` | 旧 `X-Cache`（T10，已 `Abandoned`；不影响 `X-Cloudflared-Cache`） |
| `TUNNEL_CACHE_STATUS_HEADER` | `true` | 是否输出 `X-Cloudflared-Cache: HIT|MISS|BYPASS`；`false` 仅关闭该诊断头，不关闭缓存 |
| `TUNNEL_CACHE_REDACT_HOST` | `false` | 日志中脱敏 host |

> `TUNNEL_CACHE_METRICS=true` 与 `TUNNEL_CACHE_X_CACHE_HEADER=true` 属于“显式请求尚未实现且已 `Abandoned` 的能力”：D55 下归为 `config_unsupported`，禁用 Cache 并 Warn。默认值 `true`/`false` 若未被显式设置，不触发降级（依赖显式设置标记）。`TUNNEL_CACHE_STATUS_HEADER` 是已实现的独立诊断字段（D58），不触发 `config_unsupported`；旧的 `TUNNEL_CACHE_X_CACHE_HEADER=false` 不会关闭新标头。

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
| `TUNNEL_CACHE_GRACE` | 继承 `defaults.grace` | 仅保留/metadata；T8 stale serving 已 `Abandoned`，当前不返回 stale 响应 |
| `TUNNEL_CACHE_KEEP` | 继承 `defaults.keep` | 保留时间 |
| `TUNNEL_CACHE_IGNORE_NO_CACHE` | `false` | 是否覆盖源站 `no-cache`（D24，高风险） |
| `TUNNEL_CACHE_ANONYMOUS_ONLY` | `true` | 只对无身份头请求读写 |
| `TUNNEL_CACHE_CLOUDFLARE_TTL` | 空 | 已 `Abandoned`；非空按 D55 `config_unsupported` 禁用 Cache，不注入 `Cloudflare-CDN-Cache-Control` |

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
- 如果设置了 `TUNNEL_CACHE_RULES`，则简单规则变量（`HOSTS`、`PATH_PREFIXES`、`PATHS`、`EXTENSIONS`、`METHODS`、`TTL`、`GRACE`、`KEEP`、`IGNORE_NO_CACHE`、`ANONYMOUS_ONLY`、`CLOUDFLARE_TTL`）必须为空，否则返回 CFG-004 错误；集成层按 D55 禁用 Cache 并 Warn，避免两套规则来源冲突。需要全局默认时用 `TUNNEL_CACHE_DEFAULT_TTL`/`DEFAULT_GRACE`/`DEFAULT_KEEP`。
- 全局存储/探测/观测变量（`MAX_SIZE`、`DISK_PATH`、`PROBE_*`、`X_CACHE_HEADER` 等）对两种模式都生效。
- `TUNNEL_CACHE_PATH_PREFIXES` 和 `TUNNEL_CACHE_PATHS` 至少提供一个，否则简单模式不生效。
- Host 大小写不敏感；`*` 表示所有 host，建议在多应用环境中显式列出。
- 路径前缀按路径边界匹配；`/media` 不匹配 `/mediator`。

### 2.6 日志覆盖（CFG-010，新增）

以下变量仅逐字段覆盖 `cache.logging` 的对应字段，**不构成 Cache 请求来源**（只设它们、其余不配置时 Cache 保持不请求）：

| 变量 | 默认 | 可选值 | 说明 |
| --- | --- | --- | --- |
| `CLOUDFLARED_CACHE_LOG_LEVEL` | `inherit` | `inherit`、`debug`、`info`、`warn`、`error` | 日志等级 |
| `CLOUDFLARED_CACHE_LOG_OUTPUT` | `inherit` | `inherit`、`stdout`、`stderr`、`file` | 输出位置 |
| `CLOUDFLARED_CACHE_LOG_FILE` | 空 | 文件路径 | `output=file` 时必填 |
| `CLOUDFLARED_CACHE_LOG_FORMAT` | `inherit` | `inherit`、`text`、`json` | 输出格式 |

规则：

- 空白值视为未设置；非法值按 D55 禁用 Cache 并 Warn（`field=logging.*`）。
- `format` 显式为 `text`/`json` 时必须同时设置显式 `output`（继承流无法重排格式）。
- `level: debug` + `output: inherit` 允许但会发一条静态 WARN：cloudflared 的 writer 按 `--loglevel` 过滤，继承输出下 debug 事件可能不可见；实机调 Debug 请配 `output: stderr` 或 `file`。
- 显式 `output` 下未设 level 默认 `info`，未设 format 默认 `json`。
- 文件输出：父目录 0o750、追加写 0o640，打开失败回退继承并静态 WARN，由 Engine.Close 关闭；轮转交给 logrotate/journald/Docker 日志驱动。
- 脱敏与输出通道无关：所有通道同一套静态字段白名单，DEBUG 不例外（金丝雀验收）。

### 2.7 观察采样（E-002/E-003 工具，仅 cache 禁用时）

以下变量不构成 Cache 请求来源（不在 §3.1.1 白名单内），只在 cache 未启用时驱动观察采样，用于实测前基线观察；用法与限制见 `docs/review/e002-e003-runbook.md`：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `TUNNEL_CACHE_SAMPLE` | 空（不启用） | `e002`/`e003`/`both` 选采样模式；非法值禁用采样并静态 WARN |
| `TUNNEL_CACHE_SAMPLE_INTERVAL` | `1m` | 采样写入间隔 |
| `TUNNEL_CACHE_SAMPLE_OUT` | 空 | 快照输出文件路径 |

## 3. YAML 完整结构

> 下例仅展示完整字段结构；其中 `probe.*`、`stale.*`、`admin.*`、`metrics`、`cloudflare_ttl`、`allow_cookie_public`、`assume_public_media` 等已 `Abandoned` 字段若显式启用/设置会按 D55 `config_unsupported` 禁用 Cache，不能作为可用配置。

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
    status_header: true
    redact_host: false

  logging:                    # CFG-010（已实现，新增）
    level: inherit            # inherit | debug | info | warn | error
    output: inherit            # inherit | stdout | stderr | file
    file: /var/log/cloudflared-cache/cache.log   # 仅 output=file 时必填
    format: inherit            # inherit | text | json

  sites_directory: ""         # CFG-011（已实现，新增）：站点规则目录，绝对路径
```

## 4. 字段语义

### 4.1 规则匹配

- `hosts`：大小写不敏感；支持 ASCII DNS 名称、IPv4、带方括号的 IPv6，可带 1–65535 端口；单独的 `*` 匹配所有 host。国际化域名需先转成 punycode；不支持 `*.example.com` 等模式通配符。DNS 尾点会被忽略，IP 使用规范字面量比较；规则带端口时与请求有效端口比较：无端口请求的有效端口为固定 `keyDefaultPort = "443"`（D50），规则 `host:80` 只匹配显式 `:80`；不带端口时只比较 host。
- `path_prefixes`：按路径边界匹配。`/media` 匹配 `/media` 和 `/media/...`，不匹配 `/mediator`；以 `/` 结尾的前缀只匹配该目录前缀（`/assets/` 不匹配 `/assets`）。匹配使用 `EscapedPath`。
- `paths`：精确路径（`EscapedPath`）。
- `extensions`：可选附加过滤（例如 `[".css", ".js", ".webp"]`）；只有同时命中 host/路径规则才生效，不能单独构成缓存规则。
- `methods`：默认 `GET`、`HEAD`。
- `request_headers`：全部条件必须命中；缺失头不命中；头名大小写不敏感，值按 OWS 裁剪后做大小写不敏感的精确比较；同一头有多个字段值时，所有值都必须等于期望值，否则不命中（逗号列表不会自动拆分）。非法头名或仅大小写不同的重复条件返回错误（CFG-005）；集成层按 D55 禁用 Cache 并 Warn。`Host` 请使用 `hosts` 表达，`request_headers` 只检查 `req.Header`。YAML 与 JSON 规则模式均支持该字段，解析结果一致（D44 Accepted）。
- 响应头规则匹配条件不属于 v1（D44）；响应侧安全检查由统一响应准入独立执行，不因收窄减少。
- 规则按数组顺序匹配，第一条命中生效。
- 未匹配任何规则 → BYPASS。

### 4.2 规则策略

| 字段 | 默认 | 说明 |
| --- | --- | --- |
| `enabled` | `true`（规则存在时） | `false` 显式旁路 |
| `ttl` | 继承 defaults | 无显式新鲜度时使用 |
| `grace` | 继承 defaults | 仅保留/metadata；T8 stale serving 已 `Abandoned`，当前不返回 stale 响应 |
| `keep` | 继承 defaults | 保留时间 |
| `ignore_origin_no_cache` | `false` | 显式覆盖源站 `no-cache`；仅建议公开静态资源 |
| `allow_cookie_public` | `false` | 第一版不实现；显式 `true` 按 D55 `config_unsupported` 禁用 Cache |
| `anonymous_only` | `true` | 只对无身份头请求读写；显式 `false` 按 D55 `config_unsupported` 禁用 Cache |
| `assume_public_media` | `false` | 已 `Abandoned`；显式 `true` 按 D55 `config_unsupported` 禁用 Cache（当前不能作为公开媒体 opt-in 使用） |
| `cloudflare_ttl` | 空 | 已 `Abandoned`；非空按 D55 `config_unsupported` 禁用 Cache，不注入 `Cloudflare-CDN-Cache-Control` |
| `probe.enabled` | 继承全局 | 已 `Abandoned`；显式 `true` 禁用 Cache |
| `probe.interval` | 继承全局 | 已 `Abandoned`；仅解析，无探测调度 |

### 4.3 尺寸与时长

- 尺寸：数字（支持小数，如 `1.5GiB`，结果截断为整数字节）+ 可选单位；二进制 `KiB`/`MiB`/`GiB`/`TiB`（1024 进制），十进制 `KB`/`MB`/`GB`/`TB`（1000 进制），无单位或 `B` 按字节。
- 时长：Go duration 语法（`30s`、`5m`、`1h`、`24h`、`1.5h`），额外支持 `d`（天）和 `w`（周）后缀，如 `1d`、`2w`；负数非法。
- 解析失败 → 返回字段级错误；集成层按 D55 禁用 Cache 并 Warn（指出字段名，不输出值）。

### 4.4 诊断响应头与结构化日志（D58）

- `observability.status_header` / `TUNNEL_CACHE_STATUS_HEADER`（bool，默认 `true`）控制响应头 `X-Cloudflared-Cache`：
  - `HIT`：本次客户端响应体真正由本地缓存对象提供（含内部 304 再验证后使用本地 Body 返回）；
  - `MISS`：请求符合缓存处理条件但未命中，响应由源站提供（不表示缓存写入一定成功）；
  - `BYPASS`：请求未执行正常缓存查找（未匹配规则、Authorization/Cookie/Signature、Range、缺少/非法 `Accept-Encoding`、HEAD/客户端条件请求等）；
  - 缓存未启用（`cache.enabled=false` 或 Engine 未创建）时不添加该标头，保持 cloudflared 原透传行为。
- 每层字段优先级遵循 CFG-006/D56：默认值 < 主配置 `cache:` < 独立缓存 YAML < `TUNNEL_CACHE_*`；显式 `false` 只关闭该诊断头，不关闭缓存。
- 缓存启用时，源站同名 `X-Cloudflared-Cache`（不区分大小写、含多值）会先被清理，防止伪造缓存状态；该头不进入 metadata allowlist、不落盘、不随 304 合并重放。关闭诊断头（`status_header=false`）时仍清理源站同名保留头，仅不输出缓存层值。
- 旧 `x_cache_header` / `X-Cache`（T10）保持 `Abandoned`：显式 `true` 仍按 D55 `config_unsupported` 禁用缓存；不因新增 `status_header` 而恢复。
- 结构化日志事件（字段为静态枚举，不含路径、完整 query、Cookie、Authorization、Signature、Body、token 或错误原文）：
  - `DEBUG`：`cache_request`（hit/miss/bypass 与静态 reason、可选 host/`cache_key_hash`）、`cache_revalidate`（304/200/203/4xx/5xx/origin_error 及静态 reason）、`cache_response_not_stored`（准入/新鲜度/快照/写入门禁原因）、`cache_write`（committed/aborted/capacity_rejected/write_failed 与静态 reason）、`cache_origin_error`；默认 cloudflared `info` 级别会过滤这些请求级日志，实机排查需显式 `--loglevel debug`。
  - `INFO`：`cache_store_ready`（对象数、恢复清理计数、writable）、`cache_storage_state` 恢复可写、`cache_close` 正常关闭摘要。
  - `WARN`：`cache_disabled`、`cache_object_corrupt`、`cache_storage_state` 进入只读（`disk_space`/`disk_quota`）、`cache_close` 未完成（超时/取消/错误）。
- `host` 受 `observability.redact_host` 控制；默认开启状态头不会改变响应 Body、状态码、`Cache-Control` 或原始 HTTP 语义。

### 4.5 独立日志（CFG-010）与站点目录（CFG-011）

- `logging.level/output/file/format` 四字段独立覆盖，默认全部 `inherit`（即注入的 cloudflared logger，不改其全局行为）。优先级同 CFG-006：默认 < 主配置 < 独立文件 < `CLOUDFLARED_CACHE_LOG_*`，逐字段覆盖、互不影响。
- 语义矩阵：`output: inherit` 下仅 level 阈值可调（且 `level: debug` 会有静态 WARN：cloudflared writer 按 `--loglevel` 过滤，实机调 Debug 推荐改用 `output: stderr` 或 `file`，见 §2.6）；显式 `output` 下未设 level 默认 `info`、未设 format 默认 `json`，`format: text` 输出人类可读格式。
- 校验：非法取值、`output: file` 缺 `file`、`file` 搭配非 file 输出、显式 `format` 搭配继承输出，均按 D55 禁用 Cache 并 Warn（`field=logging.*`）。错误文本不含路径与值。
- 文件输出生命周期：父目录 0o750、追加写 0o640，初始化失败回退继承输出并静态 WARN，随 Engine.Close 关闭；写入失败不进入请求路径；轮转由 logrotate/journald/Docker 日志驱动负责。
- 脱敏与输出通道无关：任一通道都是同一套静态字段白名单，DEBUG 不例外（金丝雀验收：docs/review/log-sites-config-design.md §7）。
- `sites_directory`（绝对路径，仅 YAML）：直接子 `*.yaml`/`*.yml` 按 ASCII 序加载，不递归、拒绝符号链接、空目录/空文件合法；每个站点文件只接受顶层 `rules` + 扁平规则字段（与 `TUNNEL_CACHE_RULES` JSON schema 一致，支持注释）；站点规则追加在主/独立/env 规则之后，first-match 优先级最低；仅启动加载，无热加载。

## 5. 校验规则

| 条件 | 行为（D55：Cache 专属错误一律降级，Tunnel 继续） |
| --- | --- |
| `probe.enabled=true` 且 `cache.enabled=false` | Warn `reason=config_invalid`；禁用 Cache |
| `min_interval > max_interval` | Warn `reason=config_invalid`；禁用 Cache |
| `max_object_size > max_size` | Warn `reason=config_invalid`；禁用 Cache |
| `min_free_bytes < 0` | Warn `reason=config_invalid`；禁用 Cache |
| 可用空间低于 `min_free_bytes` | 停止新写入；已有对象仍可读取；空间恢复后由维护检查恢复 |
| `ttl/grace/keep` 为负 | Warn `reason=config_invalid`；禁用 Cache |
| `concurrency <= 0` 或 `rate <= 0` | Warn `reason=config_invalid`；禁用 Cache |
| `hosts` 中含非法 DNS/IP、非法端口、URL 或部分通配符 | Warn `reason=config_invalid`；禁用 Cache；仅允许单独的 `*` 表示任意 host |
| `admin.enabled=true` 且 listen 非 loopback 且无 token | Warn `reason=config_invalid`；禁用 Cache |
| `admin.listen` host 为空（如 `:8080`，监听所有接口） | 视为非 loopback，必须配置 token，否则 Warn + 禁用 Cache |
| `admin.token_file` 存在但不可读 | Warn `reason=config_invalid`；禁用 Cache |
| `admin.token_file` 为符号链接/FIFO/设备等非普通文件 | Warn `reason=config_invalid`；禁用 Cache；不会因 FIFO 打开而阻塞启动 |
| `admin.token_file` 权限含 group/world 可访问位 | Warn `reason=config_invalid`；禁用 Cache（要求 `chmod 600`） |
| 规则名为空或重复 | Warn `reason=config_invalid`；禁用 Cache |
| 任何规则（简单模式、JSON、YAML 均如此）未设置 `path_prefixes` 和 `paths` | Warn `reason=config_invalid`；禁用 Cache |
| `enabled=true` 但没有任何规则 | Warn `reason=config_invalid`；禁用 Cache |
| `probe.scheduler` 不是 `edf` | Warn `reason=config_invalid`；禁用 Cache |
| 规则同时设置 `assume_public_media=true` 和 `allow_cookie_public=true` | Warn `reason=config_invalid`；禁用 Cache |
| 缓存目录不可写 | 记录错误，禁用缓存，Tunnel 继续（LIFE-002） |
| 元数据恢复失败 | 记录错误，禁用/清理失败对象，Tunnel 继续（LIFE-002） |
| 未知字段（独立缓存文件） | 解析器仍严格报错；Warn `reason=config_invalid`；禁用 Cache |
| 未知字段（主配置 `cache:` 子树） | 解析器严格报错；Warn `reason=config_invalid`；禁用 Cache；Tunnel 继续 |

### 5.1 配置错误处理（D55）

所有 Cache 专属配置/规则/Engine/Store 初始化错误：**禁用 Cache + 启动期 Warn，Tunnel 继续正常启动**，不得 fail-fast，不得静默。

- 解析器保持严格：`FromEnv` / `Load` / `Validate` 仍返回错误；由 Tunnel 集成层降级。
- Cloudflared 自身配置错误不受影响，仍按原规则 fail-fast。
- Warn 字段：`component=cache event=cache_disabled reason=<枚举> sources=<静态来源列表>`；`sources` 仅包含存在的来源，顺序固定为 `main,standalone,env`，不输出配置值、路径、环境变量值、规则名或敏感头。
- `reason` 枚举：`config_unreadable`、`config_invalid`、`config_conflict`、`config_too_large`、`config_unsupported`、`store_init_failed`。
- `config_unsupported` 仅由**用户显式设置**触发（环境变量、YAML、JSON 等来源统一记录显式状态）；默认值不触发，不改变现有默认值（例如 `metrics` 默认 `true` 不触发）。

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
- JSON 解析失败 → 返回错误；集成层按 D55 禁用 Cache 并 Warn。
- 未知字段 → 返回错误；集成层按 D55 禁用 Cache 并 Warn。

## 7. 推荐示例

### 7.0 最简单：环境变量目录缓存

```yaml
environment:
  TUNNEL_CACHE_ENABLED: "true"
  TUNNEL_CACHE_HOSTS: "social.example.com"
  TUNNEL_CACHE_PATH_PREFIXES: "/assets/"
  TUNNEL_CACHE_TTL: "5m"
  TUNNEL_CACHE_MAX_SIZE: "2GiB"
  TUNNEL_CACHE_STATUS_HEADER: "true"
```

这等价于一条 `env-static` 规则，未配置的路径仍然 BYPASS。旧 `TUNNEL_CACHE_X_CACHE_HEADER=false` 不控制新的 `X-Cloudflared-Cache` 诊断头；需要关闭诊断头请显式设置 `TUNNEL_CACHE_STATUS_HEADER=false`。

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

### 7.2 GoToSocial 公开媒体 opt-in（历史设计；0.1.0 不可用）

> 此示例仅保留为历史设计，**不能直接用于 0.1.0**：`assume_public_media: true` 与 `probe.enabled: true` 均属已 `Abandoned` 能力，当前显式启用会按 D55/PD-07 触发 `config_unsupported` 并禁用整个 Cache。0.1.0 不提供主动探测、PURGE/BAN；`/fileserver` 应保持默认关闭，不要用普通规则绕过该限制。

```yaml
# 历史设计（当前不可用，显式启用将禁用 Cache）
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
        assume_public_media: true   # 0.1.0: config_unsupported
  probe:
    enabled: true                 # 0.1.0: config_unsupported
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

### 7.4 实机测试推荐（独立日志 + 站点目录，CFG-010/CFG-011）

实机观测阶段推荐：cloudflared 保持 `--loglevel info`，Cache 独立 DEBUG 到 stderr（Docker/Compose 的 stdout/stderr 采集即可持久化），多站点规则拆到 sites 目录：

```yaml
cache:
  enabled: true
  directory: /var/cache/cloudflared
  logging:
    level: debug
    output: stderr
  sites_directory: /etc/cloudflared-cache/sites-enabled
```

`/etc/cloudflared-cache/sites-enabled/gts.yaml`：

```yaml
rules:
  # GoToSocial 静态资源：匿名 GET，5 分钟
  - name: gotosocial-assets
    host: social.example.com
    path_prefix: /assets/
    methods:
      - GET
    local_ttl: 5m
```

独立文件场景（Compose）：

```yaml
environment:
  CLOUDFLARED_CACHE_LOG_LEVEL: debug
  CLOUDFLARED_CACHE_LOG_OUTPUT: stderr
  CLOUDFLARED_CACHE_LOG_FORMAT: json
```

日志保留与轮转由部署层负责：Docker 部署用日志驱动的 max-size/max-file 或宿主机 logrotate（目标保留约 60 天，勿依赖 Docker 默认保留策略）；`output: file` 时由 logrotate copytruncate 兼容追加写。无论哪种通道，脱敏策略不变（§4.5）。

## 8. 参考映射（非兼容承诺）

完整说明见 `static-cache.md`。这里只列出参考 nginx 时的对应关系，便于理解；不要求与 nginx 行为完全一致。

| nginx | 本项目 |
| --- | --- |
| `proxy_cache_path` | `directory` + `max_size`（`memory_index_budget` 当前仅解析/显式拒绝） |
| `inactive` | v1 用 `keep` + LRU 近似，没有独立字段 |
| `proxy_cache_valid` | 规则 `ttl`（v1 只对 200/203/204） |
| `proxy_cache_lock` | singleflight，默认开启（等待者上限 256，超限直接回源、不返回 503） |
| `proxy_cache_background_update` | 未实现（T8 已 `Abandoned`） |
| `proxy_cache_use_stale` | 未实现（T8 已 `Abandoned`；显式相关配置禁用 Cache） |
| `proxy_cache_revalidate` | 条件验证（T7 已实现） |
| `proxy_ignore_headers` | 不提供 |
| `X-Cache-Status` | 旧 `x_cache_header`/`X-Cache` 已 `Abandoned`；现行诊断为 `X-Cloudflared-Cache` 三态（默认开启） |
| `ngx_cache_purge` | 未实现（Admin/PURGE/BAN 已 `Abandoned`） |

注意：`/fileserver` 默认关闭；`/assets` 默认尊重 `no-cache`。这与 nginx 里“直接 alias 静态目录并加 expires”的做法不同，因为这里不能绕过源站的隐私/缓存语义。

## 9. 安全提示

- `ignore_origin_no_cache` 只应用于公开、可安全共享的静态资源。
- `assume_public_media` 原为显式风险确认；当前 0.1.0 该字段已 `Abandoned`，显式 `true` 会触发 `config_unsupported` 并禁用 Cache，不得用普通规则绕过 `/fileserver` 默认关闭策略。
- 不要把缓存规则建立在“URL 难猜”上作为唯一安全边界。
- 任何允许 Cookie/Authorization 请求复用的配置都视为高风险，第一版不支持（`allow_cookie_public=true` 会禁用 Cache）。
- 管理接口/PURGE/BAN 当前未实现（`Abandoned`）；若保留历史配置请勿启用 `admin.enabled=true`，其会被显式拒绝。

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
| `TUNNEL_CACHE_RULES` 内联 JSON | 硬上限 64 KiB | 超过时按 D55 禁用 Cache 并 Warn，提示改用文件 |
| 内联 JSON 警告阈值 | 8 KiB | 记录 warning，建议改用 `TUNNEL_CACHE_RULES_FILE` |
| 单个配置文件 | 4 MiB | 超过时按 D55 禁用 Cache 并 Warn |
| 规则数量 | 1000 条 | 超过时按 D55 禁用 Cache 并 Warn |
| 单条规则大小 | 8 KiB | 超过时按 D55 禁用 Cache 并 Warn |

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
