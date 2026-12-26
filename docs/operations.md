# 部署与运维

> 配置字段见 `config-reference.md`；完整功能状态、验收证据与 0.1.0 阻断见 [`feature-status.md`](feature-status.md)。
> 部署形态：单个组装后的 cloudflared 二进制/容器，不增加 Nginx/Traefik/Souin。
>
> **当前状态（2026-12-25）：** 缓存核心、存储（T4a–T4f）、T5、T5b、T6 HIT + MISS singleflight、T7 条件再验证、F8 损坏检测、D55/F1 降级、CFG-006 配置接线均已实现并验收；D58 诊断可观测性（`X-Cloudflared-Cache` 三态标头与关键结构化日志）已实现，状态为 `Implemented / VPS Validation Pending`。Admin API/PURGE/BAN、Prometheus 完整指标、旧 `X-Cache`、周期性主动 PROBE、stale serving/后台刷新、`Cloudflare-CDN-Cache-Control` 注入、多架构、SBOM/cosign/SLSA 等产品功能已 `Abandoned`，当前不提供，显式配置相关字段会按 D55 触发 `config_unsupported` 并禁用整个 Cache。历史记录称真实 GitHub Actions、GHCR 构建/推送/Digest、Candidate → Promote → Immutable Release 已于 2026-12-23 完成首次 `v0.1.0` 远程验证，统一 pipeline 已于 2026-12-24 完成远程验证；**但 2026-12-25 发布状态对账发现远端无 Release/无 tag（Releases API 为空、`v0.1.0` 404、schedule 输出 `no_project_release`），该组声明降级为 `Blocked（待核实）`**，需维护者提供远端证据（详见 `feature-status.md` §4.2a）；有远端佐证的仅为 push main run `51781017954`（test 镜像路径）。2026-12-25 D63 取消 latest 自动更新与手动 latest 路径，D64 重新确定：正式镜像由 `release: published` 触发 Candidate 并经 `release-promotion` Environment 审批后写入正式 tag 与 `latest`；`schedule` 仅在正式 Release 与 `latest` 镜像均存在、上游 stable 变化且 verify+AI gate 通过时直接发布跟随上游的 `latest` 与 `v<CF>-<PROJECT>`/时间戳标签（不碰正式项目 tag/Release，不经过 Environment）；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）；仍待 T13 最小真实环境验证（GoToSocial `/assets` smoke、`/fileserver` 零读写）、D58 VPS 验证与漏洞扫描（`Pending`）。**在发布对账关闭前，本文各处“正式镜像 `v0.1.0` 已发布”的表述按待核实处理，部署示例中的 `:v0.1.0` 引用应在实际拉取前确认镜像存在。**本文中标注“历史设计”的 Admin/指标段落仅作追溯，不是当前发行能力。

## 1. 构建

先组装上游与 cache，再在 `.build/<tag>/` 中构建：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct EXPECTED_UPSTREAM_COMMIT=735442ba3f83806cb7e9c350d94b1b3904de1638 ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go build -o cloudflared ./cmd/cloudflared
```

`upstream.lock` 仅作维护基线（D51）；CI/发布按 D59/D61 固定最新已正式发布 stable（`v0.1.0` 使用 `2026.12.2` / Go `1.27.5`），组装脚本要求显式 tag 与 `EXPECTED_UPSTREAM_COMMIT`。本地完整门禁使用 `./scripts/verify.sh <tag>`。

### 1.1 从 GitHub Releases 获取发布产物

正式发布由统一 `.github/workflows/pipeline.yml` 的 Candidate → Promote 流程生成 `v<project.version>`（历史记录称 `v0.1.0` 已于 2026-12-23 发布；2026-12-25 对账待核实，见文首状态段，使用前先确认镜像/tag 存在），正式 Release 资产固定为：

- `build-input-manifest-v2.json`
- `candidate-record-v2.json`
- `git-project-tag-pre-release.json`
- `checksums.sha256`

Candidate Pre-release 资产包含 `candidate-record-v2.json`、`build-manifest.json`、`cloudflared-linux-amd64`、`image-identity.json` 与 `SHA256SUMS`。旧 `v<上游tag>-cache.<n>`（如 `v2026.12.0-cache.1`）命名仅作历史；legacy `.github/workflows/release-image.yml` 直接发布入口已于 2026-12-25 删除（保留历史 runs）；多架构与 SBOM 已 `Abandoned`，不在 0.1.0 产物中。可运行产物通过 GHCR 镜像获取，正式 Release 中的四份资产用于身份/发布审计：

```sh
sha256sum -c checksums.sha256
```

### 1.2 容器镜像

镜像托管在 GHCR：

- 镜像仓库：`ghcr.io/aaro-n/cloudflared-cache`
- 测试镜像：`ghcr.io/aaro-n/cloudflared-cache:test`
- 正式镜像：`ghcr.io/aaro-n/cloudflared-cache:v0.1.0`（历史记录称 2026-12-23 发布并验证；2026-12-25 对账待核实，拉取前先确认 tag 存在）与 `ghcr.io/aaro-n/cloudflared-cache:latest`（正式发布经 `release-promotion` 审批后更新；D64 起 `schedule` 在上游 stable 变化且验证通过后可更新 latest 与组合标签，不碰正式项目 tag/Release）
- GHCR 包页面：`https://github.com/users/aaro-n/packages/container/package/cloudflared-cache`

镜像基于官方镜像固定 digest（按选定上游 tag 解析 `linux/amd64` RepoDigest），只替换二进制：

```dockerfile
ARG CLOUDFLARED_IMAGE
FROM ${CLOUDFLARED_IMAGE}
COPY cloudflared-linux-amd64 /usr/local/bin/cloudflared
```

要求：

- 镜像中只有一个 cloudflared 进程；
- 缓存目录作为 volume；
- 默认非 root 运行（沿用上游设置）；
- 不把 token、缓存内容写入镜像层。

## 2. Docker Compose 示例（单容器）

```yaml
services:
  cloudflared:
    image: ghcr.io/aaro-n/cloudflared-cache:v0.1.0
    container_name: cloudflared-cache
    restart: unless-stopped
    command: tunnel --no-autoupdate run --token ${TUNNEL_TOKEN}
    environment:
      TUNNEL_CACHE_ENABLED: "true"
      TUNNEL_CACHE_DISK_PATH: "/var/cache/cloudflared"
      TUNNEL_CACHE_MAX_SIZE: "2GiB"
      TUNNEL_CACHE_MAX_OBJECT_SIZE: "64MiB"
      # 简单目录模式：一条 env-static 规则
      TUNNEL_CACHE_HOSTS: "social.example.com"
      TUNNEL_CACHE_PATH_PREFIXES: "/assets/"
      TUNNEL_CACHE_EXTENSIONS: ".css,.js,.mjs,.webp,.woff2"
      TUNNEL_CACHE_TTL: "5m"
      TUNNEL_CACHE_GRACE: "1m"
      TUNNEL_CACHE_KEEP: "1h"
      # 实机观测阶段（CFG-010）：Cache 独立 DEBUG 输出到 stderr，
      # cloudflared 自身保持默认 INFO。不要用 output 继承 + debug 组合，
      # 继承 writer 会按 cloudflared --loglevel 过滤掉 DEBUG 事件（见 §5）。
      CLOUDFLARED_CACHE_LOG_LEVEL: "debug"
      CLOUDFLARED_CACHE_LOG_OUTPUT: "stderr"
      CLOUDFLARED_CACHE_LOG_FORMAT: "json"
    volumes:
      - cloudflared-cache:/var/cache/cloudflared
    mem_limit: 128m
    memswap_limit: 128m
    pids_limit: 64
    logging:
      driver: local
      options:
        # 实测期按 60 天保留目标估算：先按第一周实测 debug 日均量回调 max-size，
        # 60 天磁盘占用 ≈ 日均量 × 60 ×（local driver gzip 压缩比，通常 5–10×）。
        # 轻量部署可退回 5m/2；精确按天保留可用 journald（SystemMaxUse）。 
        max-size: "50m"
        max-file: "60"

volumes:
  cloudflared-cache:
```

说明：

- `v0.1.0` 历史记录称已于 2026-12-23 发布（2026-12-25 对账待核实，见文首状态段）；`:latest` 不具备不可变身份：正式发布经 `promote`/`recover` 的 `release` job（`release-promotion` Environment 审批）更新，D64 起 `schedule` 也可在正式 Release 与 `latest` 镜像存在且上游 stable 变化且 verify+AI gate 通过后直接更新 `latest` 及 `v<CF>-<PROJECT>`/时间戳标签（不创建正式项目 tag/Release）。生产环境建议固定明确版本 tag/digest。
- 常用静态目录用上面的独立环境变量；需要多规则时改用 `TUNNEL_CACHE_RULES` JSON、挂载独立 YAML 文件或站点目录（见 §2.1 三条路径与各自适用场景），规则来源不能混用（CFG-004）。
- `grace`/`keep` 字段可配置，但 T8 stale serving/后台刷新已 `Abandoned`：过期对象不会被当作 stale 返回；`keep` 仅影响保留与淘汰。
- 默认示例尊重 GoToSocial 的 `no-cache`；确认资源可公开共享后可显式设置 `ignore_origin_no_cache: true`（D24）。不要设置 `assume_public_media`、`allow_cookie_public`、`cloudflare_ttl`、`admin.enabled=true`、`metrics=true`（显式）、`probe.enabled=true`、`x_cache_header=true` 或显式 `stale.*`/`memory_index_budget`，否则按 D55 以 `config_unsupported` 禁用整个 Cache。
- `128m` 是初始测试预算，不是性能保证；32 MB 不作为稳定目标（D26）。
- `pids_limit` 防止后台任务无界派生；不需要暴露缓存或管理端口到公网；当前版本不启动 admin listener。

### 2.1 多站点配置

1～3 个目录/站点用上面的简单环境变量即可。10+ 个站点建议挂载配置文件：

```yaml
services:
  cloudflared:
    image: ghcr.io/aaro-n/cloudflared-cache:v0.1.0
    command: tunnel --no-autoupdate run --token ${TUNNEL_TOKEN}
    environment:
      TUNNEL_CACHE_ENABLED: "true"
      TUNNEL_CACHE_DISK_PATH: "/var/cache/cloudflared"
      TUNNEL_CACHE_MAX_SIZE: "2GiB"
      CLOUDFLARED_CACHE_CONFIG: "/etc/cloudflared-cache/cache.yaml"
    volumes:
      - ./cache.yaml:/etc/cloudflared-cache/cache.yaml:ro
      - cloudflared-cache:/var/cache/cloudflared
    mem_limit: 128m
    pids_limit: 64

volumes:
  cloudflared-cache:
```

规则文件内容使用 `config-reference.md` 的 YAML 结构。修改后需要重启容器（当前不做缓存配置热加载）。

第三条路（CFG-011，站点多时推荐）：主 YAML 只放全局选项，站点规则拆到 sites 目录，每个站点一个可注释的小文件：

```yaml
services:
  cloudflared:
    image: ghcr.io/aaro-n/cloudflared-cache:v0.1.0
    command: tunnel --no-autoupdate run --token ${TUNNEL_TOKEN}
    environment:
      CLOUDFLARED_CACHE_CONFIG: "/etc/cloudflared-cache/cache.yaml"
    volumes:
      - ./cache.yaml:/etc/cloudflared-cache/cache.yaml:ro
      - ./sites-enabled:/etc/cloudflared-cache/sites-enabled:ro
      - cloudflared-cache:/var/cache/cloudflared

volumes:
  cloudflared-cache:
```

`cache.yaml` 只需：

```yaml
cache:
  enabled: true
  directory: /var/cache/cloudflared
  sites_directory: /etc/cloudflared-cache/sites-enabled
```

`sites-enabled/*.yaml` 每个文件只写顶层 `rules:`（字段与 `TUNNEL_CACHE_RULES` 一致，支持注释，见 `config-reference.md` §4.5）。加载规则：ASCII 字典序、拒绝符号链接、不递归、仅启动加载；站点规则优先级最低（主 YAML 规则先匹配）。

为什么 10+ 站点建议用文件：

- Linux 单个环境变量约 128 KiB、总量约 2 MiB，容量本身够用；
- 但大 JSON 在 Compose/Shell 里难维护、易转义错误；
- 环境变量会出现在 `docker inspect` 和进程环境中；
- 文件可以进 Git、做审查、回滚。

## 3. 管理 API（Abandoned，历史设计；当前不提供）

> **当前不可用：** T10 Admin/PURGE/BAN 已 `Abandoned`。代码仍解析并校验 `admin.*` 字段，但显式 `admin.enabled=true` 会按 D55 触发 `config_unsupported` 并禁用整个 Cache；不存在 admin listener、`/cache/*` 端点或运行时 PURGE/BAN。下面仅保留为历史设计记录，不应作为当前运维接口使用。

历史设计端点：

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| GET | `/cache/status` | 运行状态、容量、对象数（历史设计） |
| GET | `/cache/objects?limit=100` | 对象列表（脱敏，历史设计） |
| POST | `/cache/purge` | 精确 URL（历史设计） |
| POST | `/cache/purge-prefix` | 路径前缀（历史设计） |
| POST | `/cache/purge-host` | 主机（历史设计） |
| POST | `/cache/ban` | 规则化失效（历史设计） |
| POST | `/cache/clear` | 全部清理（历史设计） |

历史安全约束：token 常量时间比较、不写日志、非 loopback + 无 token 禁用 Cache、PURGE/BAN 递增 generation。当前需要清理缓存时只能停止容器后删除缓存目录内容（见 §6）。

## 4. 指标与诊断（当前为 D58 标头/日志；完整 metrics 已 Abandoned）

> **当前不可用：** T10 完整 Prometheus 指标与旧 `X-Cache` 已 `Abandoned`；`observability.metrics` 默认 `true` 不会启用任何指标，显式 `metrics=true` 会按 D55 禁用 Cache。当前没有缓存专属 Prometheus 指标或 `/cache/status` 端点。

当前可用的诊断信号：

- `X-Cloudflared-Cache: HIT|MISS|BYPASS`（D58，默认开启；`observability.status_header` / `TUNNEL_CACHE_STATUS_HEADER=false` 可仅关闭该标头而不关闭缓存；源站伪造同名头会被清理）。
- 结构化日志事件（见 §5），默认 `info` 级别会过滤请求级 DEBUG 日志，排查时使用 `--loglevel debug`。

以下为历史指标设计（未实现）：

| 指标 | 用途 |
| --- | --- |
| `cache_requests_total{result,reason}` | 总体命中/绕过（历史设计） |
| `cache_hits_total` / `cache_misses_total` | 命中率（历史设计） |
| `cache_bypass_total{reason}` | 安全旁路原因（历史设计） |
| `cache_objects` / `cache_bytes` | 容量（历史设计） |
| `cache_evictions_total{reason}` | 淘汰（历史设计） |
| `cache_origin_requests_total{purpose,status}` | 回源/探测（历史设计） |
| `cache_probe_queue` / `cache_probe_sla_at_risk` | PROBE 预算（已 Abandoned） |
| `cache_storage_errors_total` / `cache_write_errors_total` | 存储故障（历史设计） |

## 5. 日志

D58 实现的静态结构化日志字段（不包含路径、完整 query、Cookie、Authorization、Signature、Body、token 或错误原文）：

- `DEBUG`：`cache_request`、`cache_revalidate`、`cache_response_not_stored`、`cache_write`、`cache_origin_error`。
- `INFO`：`cache_store_ready`（对象数、恢复清理计数、writable）、`cache_storage_state`（恢复可写）、`cache_close`（关闭摘要）。
- `WARN`：`cache_disabled`（含静态 reason/sources/field）、`cache_object_corrupt`、`cache_storage_state`（只读）、`cache_close`（未完成）。

示例（实际字段以代码为准，`host` 受 `observability.redact_host` 控制）：

```json
{
  "event": "cache_request",
  "cache_key_hash": "ab12cd34ef56...",
  "host": "social.example.com",
  "result": "hit",
  "reason": "fresh",
  "level": "debug"
}
```

不记录：

- Body；
- Cookie / Authorization / Signature；
- 完整 query；
- 签名参数；
- 管理 token；
- 源站内部路径（除非显式允许）。

### 5.1 独立日志配置（CFG-010，2026-12-26 新增）

Cache 日志可独立于 cloudflared 配置（`cache.logging` 的 `level/output/file/format`，或 `CLOUDFLARED_CACHE_LOG_LEVEL/OUTPUT/FILE/FORMAT` 逐字段覆盖；默认全继承）。两个实测必知事实：

1. **cloudflared 的日志过滤在 writer 层**：`output: inherit` 时即使 Cache 设 `level: debug`，DEBUG 事件仍会被 cloudflared `--loglevel info` 的 writer 丢弃（启动时会发一条静态 WARN 提示）。实测要看 Cache DEBUG 请配 `output: stderr`（容器日志采集）或 `output: file`。
2. **脱敏与输出通道无关**：任一通道都是同一套静态字段白名单，DEBUG 不例外；金丝雀验收证明 Cache 自身事件不含敏感内容，但不代表 cloudflared 自身日志经过相同验证（边界声明见 `docs/review/log-sites-config-design.md` §7.2）。

显式 `output` 下未设 level 默认 `info`、未设 format 默认 `json`；文件输出（父目录 0o750、追加写 0o640）由 Engine 关闭时释放，轮转交给部署层。

### 5.2 长期保留与轮转（实测阶段指引）

- **Docker**：推荐 `local` driver（自带 gzip 压缩，60 天保留的磁盘占用比 json-file 低 5–10 倍）。保留量按实测估算：`磁盘占用 ≈ 日均日志量 × 60 × 压缩比`；第一周先观察 debug 日均量再回调 `max-size`/`max-file`，不要把开发期示例值（5m/2）当成 60 天方案。精确按天保留可用 `journald`（配 `SystemMaxUse`）。
- **`output: file` 时**：本项目持持久 `O_APPEND` 句柄，logrotate 必须用 `copytruncate`；普通 rename/create 轮转会继续写旧 inode（日志看似在写、新文件永远为空）。实测必须验证：进程 fd 指向、轮转后写入落点、轮转窗口是否丢日志，不能只看文件可写入。
- **升级/重建容器**：`local` driver 日志随容器生命周期；重建前先导出或改用挂载卷 + `output: file`。

## 6. 缓存目录维护

当前没有运行时 Admin/PURGE；可通过停止容器并操作缓存目录维护：

| 操作 | 命令 / 方式 |
| --- | --- |
| 查看大小 | `du -sh /var/cache/cloudflared` |
| 查看对象数 | 启动日志 `cache_store_ready` 的 `objects` 字段，或统计 `v1/meta/` 下的 `.json` 文件 |
| 清理全部 | 停止容器后删除缓存目录内容，再启动（启动恢复也会清理临时/孤儿对象） |
| 清理指定 URL | 当前无运行时 PURGE（Admin/PURGE 已 Abandoned）；只能停止后整体清理或重启触发恢复/维护 |
| 检查孤儿 | 重启时自动清理；不要手工删除单个 Body 或元数据后继续运行 |

不要手工删除单个 Body 或元数据文件后继续运行；重启会重新校验，但运行中可能产生不一致。

### 权限要求

- 缓存根目录及 `v1/`、`meta/`、`bodies/`、`tmp/`、`trash/` 仅允许 cloudflared 运行用户读写（`0700`）；进程新建目录使用 `0700`。
- 缓存目录内不得使用符号链接；启动恢复会拒绝符号链接 Body 或扫描根，并禁用缓存。
- 进程不会自动修正既有目录权限。升级、迁移或挂载卷后，由运维确认 `chown` 与 `chmod 0700`；目录过宽或只读会导致缓存禁用，Tunnel 继续 passthrough。
- 挂载卷必须保证临时文件与最终对象位于同一文件系统，以支持原子 rename。

### 启动恢复与关闭排空

- **启动**：缓存启用时，`Engine.Open` 按 `disk_path`、`max_size`、`max_object_size`、`min_free_bytes` 构建布局与限额，并在 Ready 前完成恢复扫描（清理临时文件、孤儿 Body、不配对/损坏对象）；成功记录 `cache_store_ready`。
- **初始化失败**：目录不可用、权限不足、恢复失败等存储类错误记录 WARN（`event=cache_disabled reason=store_init_failed`）并禁用缓存；Tunnel 继续 passthrough，不阻止启动（LIFE-002）。
- **关闭（SIGTERM）**：先停止新请求进入缓存（新请求直接 passthrough），再有界等待在途写入排空（上限 10s）并清理 `tmp/`；超时记录 `cache_close result=incomplete reason=timeout`，遗留临时文件由下次启动恢复清理（LIFE-003）。
- 关闭排空依赖进程在退出前等待 orchestrator（`patches/0006` 将 `WaitForShutdown` 加入进程 wait group）；若进程被强制终止，行为等同于崩溃，下次启动恢复负责清理。
- `--cache-config` 可在 `cloudflared tunnel --cache-config <file> run ...` 或 `cloudflared tunnel run --cache-config <file> ...` 中指定；两种形式均由 `patches/0006` 注册。

## 7. 升级与回滚

### 升级

1. 记录当前镜像 tag、digest 和上游 commit。
2. 备份缓存目录（可选；元数据有 schema version）。
3. 拉取新镜像。
4. 启动后检查：
   - 日志 `cache_store_ready`（对象数/清理计数/writable）是否正常；
   - 是否出现 `cache_disabled` 或 `cache_storage_state state=read_only`；
   - `X-Cloudflared-Cache` 三态标头是否符合预期（默认开启，可用 `TUNNEL_CACHE_STATUS_HEADER=false` 关闭）；
   - GoToSocial 响应是否正常。
5. 若 schema 不兼容，按日志提示清理缓存目录。

### 回滚

- 回滚镜像 tag。
- 如果新版本已写入不兼容元数据，旧版本会隔离/删除这些对象，不会崩溃。
- 不建议跨大版本复用缓存目录而不看日志。

## 8. 排障

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 一直 MISS | 源站 `Cache-Control: no-store/private`；请求带 Cookie/Authorization；规则未命中；响应无 Content-Length | 用 `--loglevel debug` 看 `cache_response_not_stored` 的 `reason`；用 `curl -I` 检查响应头 |
| `/fileserver` 从不缓存 | 默认关闭；`assume_public_media` 等 opt-in 字段已 Abandoned | 保持默认关闭；不要用已 Abandoned 字段或普通规则绕过安全确认 |
| `/assets` 每次回源 | GoToSocial 返回 `no-cache` | 正常；如需 TTL 命中，显式 `ignore_origin_no_cache: true` |
| 302 不缓存 | S3 模式 | 预期行为；第一版旁路 |
| 缓存被禁用 / 启动 WARN `cache_disabled` | 缓存配置非法或显式启用了已 Abandoned 字段 | 看 `reason`/`field`/`sources`；移除 `probe`/`admin`/`metrics`/`x_cache_header`/`stale` 显式值/`memory_index_budget`/`cloudflare_ttl`/`allow_cookie_public`/`assume_public_media`/`anonymous_only=false` 等 |
| 缓存目录只读 | 权限/挂载问题 | 修复卷权限；否则缓存会降级为 disabled（`cache_storage_state read_only`） |
| 内存超限/OOM | max_size 过大、对象过大、并发过高 | 降低 `max_object_size`/`max_size`；`memory_index_budget` 当前不支持，显式设置会禁用缓存；看 pprof |
| 收到伪造的 `X-Cloudflared-Cache` | 源站同名头 | 缓存启用时会被清理/重写；关闭缓存时保持原样透传 |
| Cloudflare 仍 DYNAMIC | 响应头不能改变缓存资格 | 检查 Cloudflare Cache Rules；用 `CF-Cache-Status` |
| 需要 PURGE/BAN/Admin | 已 `Abandoned`，当前不提供 | 停止容器后整体清理缓存目录；不要配置 `admin.enabled=true` |

## 9. 安全清单

- [ ] 默认 `TUNNEL_CACHE_ENABLED=false`。
- [ ] 默认不缓存 `/fileserver`；不使用已 Abandoned 的 `assume_public_media`/`allow_cookie_public` 绕过。
- [ ] 带 Cookie/Authorization/Signature 的请求旁路。
- [ ] 响应 Set-Cookie/private/no-store 不写盘。
- [ ] 不显式设置已 Abandoned 字段（`probe`、`admin`、`metrics`、`x_cache_header`、显式 `stale.*`、`memory_index_budget`、`cloudflare_ttl`、`allow_cookie_public`、`assume_public_media`、`anonymous_only=false`）。
- [ ] 日志无敏感字段；排查日志使用 `--loglevel debug` 时避免导出敏感运行环境。
- [ ] `X-Cloudflared-Cache` 仅作诊断；需要隐藏时设置 `TUNNEL_CACHE_STATUS_HEADER=false`（不关闭缓存）。
- [ ] 缓存目录权限仅 cloudflared 用户可读写（`0700`），拒绝符号链接。
- [ ] 同一 host/path 不对 http 与 https 提供不同内容（D50 固定 scheme 身份）；如需区分，禁用该 host 缓存或使用不同 hostname。
- [ ] 升级前确认上游 commit、镜像身份和缓存 schema。

## 10. 备份与恢复

- Body 是缓存，不是源数据；原则上不需要备份。
- 元数据损坏可由源站重新填充。
- 如果希望保留热点缓存，备份整个缓存目录即可；恢复时确保 schema 版本兼容。
- 恢复后过期/仅保留对象不会被当作 fresh 命中；T8 stale serving 已 `Abandoned`，过期对象由正常请求回源重新验证/获取。
