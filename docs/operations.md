# 部署与运维

> 配置字段见 `config-reference.md`；管理接口需求见 `requirements.md` ADMIN。
> 部署形态：目标为单个组装后的 cloudflared 二进制/容器，不增加 Nginx/Traefik/Souin。
>
> **当前限制（2026-12-17 范围收敛）：** 缓存核心、存储、MISS/HIT、singleflight 与条件再验证已实现（部分仍待验收，见 `feature-status.md`）；Admin API/PURGE/BAN、完整指标、X-Cache、周期性主动 PROBE、多架构、SBOM/cosign/SLSA 等产品功能已 `Abandoned`，未实现且不再计划实现；真实 GitHub Actions、GHCR 镜像构建/推送/Digest 与 Release 流程验证为 `Pending`（未执行，不得宣称已验证）。本文中的 Admin/指标/SBOM/发布端点示例仅保留为目标设计记录，不应被视为当前发行能力；当前实际能力与 0.1.0 阻断以 [`feature-status.md`](feature-status.md) 为准。

## 1. 构建

先组装上游与 cache，再在 `.build/<tag>/` 中构建：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct EXPECTED_UPSTREAM_COMMIT=735442ba3f83806cb7e9c350d94b1b3904de1638 ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go build -o cloudflared ./cmd/cloudflared
```

### 1.1 从 GitHub Releases 获取发布产物

目标是由本项目组装仓库发布 GitHub Releases（D41/D59/D60/D61）。新发布流程由 Candidate → Promote 生成正式 `v<project.version>` tag（如 `v0.1.0`），正式 Release 资产固定为 `build-input-manifest-v2.json`、`candidate-record-v2.json`、`git-project-tag-pre-release.json` 与 `checksums.sha256`。旧 `v<上游tag>-cache.<n>`（如 `v2026.12.0-cache.1`）命名与 legacy `release-image.yml` 直接发布入口仅作历史且远程已禁用（P0-A 外部证据，本地文件按 2C-D7 保留待新流程验收后删除）。真实 GitHub Actions / GHCR 镜像构建、推送、Digest 与 Release 流程验证状态仍为 `Pending`（未执行，不得宣称已验证）；尚无已验证的可下载发行产物。以下旧文件清单与校验步骤保留为目标/历史记录（多架构与 SBOM 已 `Abandoned`，不包含在 0.1.0 产物中）：

- `cloudflared-linux-amd64`
- `build-manifest.json`、`image-identity.json`
- `SHA256SUMS`

校验：

```sh
sha256sum -c SHA256SUMS
./cloudflared-linux-amd64 --version
```

### 1.2 容器镜像

镜像托管在 GHCR：

- 镜像仓库：`ghcr.io/aaro-n/cloudflared-cache`
- 测试镜像（已发布）：`ghcr.io/aaro-n/cloudflared-cache:test`
- 新发布流程的正式镜像命名：`ghcr.io/aaro-n/cloudflared-cache:v<project.version>`（例如 `v0.1.0`）与 `ghcr.io/aaro-n/cloudflared-cache:latest`；正式 tag 由 Candidate → Promote 流程在验证与审批后创建（当前尚未发布，`:latest` 仍指向历史发布产物）
- GHCR 包页面：`https://github.com/users/aaro-n/packages/container/package/cloudflared-cache`

镜像基于官方镜像固定 digest，只替换二进制：

```dockerfile
FROM cloudflare/cloudflared:2026.12.0@sha256:<digest>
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
    volumes:
      - cloudflared-cache:/var/cache/cloudflared
    mem_limit: 128m
    memswap_limit: 128m
    pids_limit: 64
    logging:
      driver: local
      options:
        max-size: "5m"
        max-file: "2"

volumes:
  cloudflared-cache:
```

说明：

- 示例中的 `v0.1.0` 为新发布流程的正式镜像命名示例；正式 tag 尚未创建前，请使用已发布的 `ghcr.io/aaro-n/cloudflared-cache:test` 或等待 Promote 流程完成。
- 常用静态目录用上面的独立环境变量；需要多规则、`/fileserver` 单独策略或复杂条件时，改用 `TUNNEL_CACHE_RULES` JSON，两者不能同时定义规则。
- `128m` 是初始测试预算，不是性能保证；32 MB 不作为稳定目标（D26）。
- `pids_limit` 防止后台任务无界派生。
- 默认示例把 `ignore_origin_no_cache` 设为 `false`，即尊重 GoToSocial 的 `no-cache`；确认后可为公开静态资源改为 `true`（D24）。
- 不需要暴露缓存或管理端口到公网。
- 如果启用 admin，只绑定 loopback 或挂载 token 文件。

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

规则文件内容使用 `config-reference.md` 的 YAML 结构。修改后需要重启容器（第一版不做缓存配置热加载）。

为什么 10+ 站点建议用文件：

- Linux 单个环境变量约 128 KiB、总量约 2 MiB，容量本身够用；
- 但大 JSON 在 Compose/Shell 里难维护、易转义错误；
- 环境变量会出现在 `docker inspect` 和进程环境中；
- 文件可以进 Git、做审查、回滚。

## 3. 管理 API

默认关闭。启用示例：

```yaml
environment:
  TUNNEL_CACHE_ADMIN_ENABLED: "true"
  TUNNEL_CACHE_ADMIN_LISTEN: "127.0.0.1:8080"
  TUNNEL_CACHE_ADMIN_TOKEN_FILE: "/run/secrets/cache_admin_token"
```

端点：

| 方法 | 路径 | 作用 |
| --- | --- | --- |
| GET | `/cache/status` | 运行状态、容量、对象数；探测队列仅在未来 PROBE 增强启用时适用 |
| GET | `/cache/objects?limit=100` | 对象列表（脱敏） |
| POST | `/cache/purge` | 精确 URL |
| POST | `/cache/purge-prefix` | 路径前缀 |
| POST | `/cache/purge-host` | 主机 |
| POST | `/cache/ban` | 规则化失效 |
| POST | `/cache/clear` | 全部清理 |

请求头：

```text
Authorization: Bearer <token>
```

示例：

```sh
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/cache/status

curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"url":"https://social.example.com/fileserver/..."}' \
  http://127.0.0.1:8080/cache/purge

curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{"host":"social.example.com","path_prefix":"/fileserver/"}' \
  http://127.0.0.1:8080/cache/purge-prefix
```

安全：

- token 使用常量时间比较；
- 不写日志；
- 非 loopback 监听 + 无 token → 按 D55 禁用 Cache 并 Warn（不阻止 Tunnel 启动）；
- PURGE/BAN 递增 generation，阻止在途任务复活对象。

## 4. 指标

启用方式：

```sh
cloudflared tunnel --metrics 127.0.0.1:9090 run --token ...
```

关注：

| 指标 | 用途 |
| --- | --- |
| `cache_requests_total{result,reason}` | 总体命中/绕过 |
| `cache_hits_total` / `cache_misses_total` | 命中率 |
| `cache_bypass_total{reason}` | 安全旁路原因 |
| `cache_objects` / `cache_bytes` | 容量 |
| `cache_evictions_total{reason}` | 淘汰 |
| `cache_origin_requests_total{purpose,status}` | 回源/探测 |
| `cache_probe_queue` / `cache_probe_sla_at_risk` | 未来 PROBE 增强的探测预算指标，不属于 v1 运行能力 |
| `cache_storage_errors_total` / `cache_write_errors_total` | 存储故障 |

禁止把 URL、用户 ID、token 放入标签。

## 5. 日志

建议字段：

```json
{
  "event": "cache_request",
  "cache_key_hash": "ab12cd34ef56...",
  "host": "social.example.com",
  "result": "HIT",
  "reason": "",
  "status": 200,
  "duration_ms": 2,
  "bytes": 12345,
  "generation": 7
}
```

不记录：

- Body；
- Cookie / Authorization / Signature；
- 完整 query；
- 签名参数；
- 管理 token；
- 源站内部路径（除非显式允许）。

## 6. 缓存目录维护

| 操作 | 命令 |
| --- | --- |
| 查看大小 | `du -sh /var/cache/cloudflared` |
| 查看对象数 | admin `/cache/status` 或统计 meta 文件 |
| 清理全部 | 停止容器后删除目录内容，再启动 |
| 清理指定 URL | admin `/cache/purge` |
| 检查孤儿 | 重启时自动清理；也可离线扫描 |

不要手工删除单个 Body 或元数据文件后继续运行；重启会重新校验，但运行中可能产生不一致。

### 权限要求

- 缓存根目录及 `v1/`、`meta/`、`bodies/`、`tmp/`、`trash/` 仅允许 cloudflared 运行用户读写（`0700`）；进程新建目录使用 `0700`。
- 缓存目录内不得使用符号链接；启动恢复会拒绝符号链接 Body 或扫描根，并禁用缓存。
- 进程不会自动修正既有目录权限。升级、迁移或挂载卷后，由运维确认 `chown` 与 `chmod 0700`；目录过宽或只读会导致缓存禁用，Tunnel 继续 passthrough。
- 挂载卷必须保证临时文件与最终对象位于同一文件系统，以支持原子 rename。

### 启动恢复与关闭排空

- **启动**：缓存启用时，`Engine.Open` 按 `disk_path`、`max_size`、`max_object_size`、`min_free_bytes` 构建布局与限额，并在 Ready 前完成恢复扫描（清理临时文件、孤儿 Body、不配对/损坏对象）。
- **初始化失败**：目录不可用、权限不足、恢复失败等存储类错误只记录 warning（`cache store disabled: initialization failed`）并禁用缓存；Tunnel 继续 passthrough，不阻止启动（LIFE-002）。
- **关闭（SIGTERM）**：先停止新请求进入缓存（新请求直接 passthrough），再有界等待在途写入排空（上限 10s）并清理 `tmp/`；超时记录 `cache store shutdown incomplete`，遗留临时文件由下次启动恢复清理（LIFE-003）。
- 关闭排空依赖进程在退出前等待 orchestrator；若进程被强制终止，行为等同于崩溃，下次启动恢复负责清理。

## 7. 升级与回滚

### 升级

1. 记录当前镜像 tag 和上游 commit。
2. 备份缓存目录（可选；元数据有 schema version）。
3. 拉取新镜像。
4. 启动后检查：
   - `cache_storage_errors_total` 是否为 0；
   - `/cache/status` 对象数是否合理；
   - `X-Cache`（若开启）是否出现 HIT；
   - GoToSocial 响应是否正常。
5. 若 schema 不兼容，按日志提示清理缓存目录。

### 回滚

- 回滚镜像 tag。
- 如果新版本已写入不兼容元数据，旧版本会隔离/删除这些对象，不会崩溃。
- 不建议跨大版本复用缓存目录而不看日志。

## 8. 排障

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 一直 MISS | 源站 `Cache-Control: no-store/private`；请求带 Cookie/Authorization；规则未命中；响应无 Content-Length | 看 `cache_bypass_total{reason}`；用 `curl -I` 检查响应头 |
| `/fileserver` 从不缓存 | 默认 `enabled: false` | 确认是否要开启匿名只读缓存 |
| `/assets` 每次回源 | GoToSocial 返回 `no-cache` | 正常；如需 TTL 命中，显式 `ignore_origin_no_cache` |
| 302 不缓存 | S3 模式 | 预期行为；第一版旁路 |
| 缓存目录只读 | 权限/挂载问题 | 修复卷权限；否则缓存会降级为 disabled |
| 启动即退出 | 配置校验失败 | 看日志中的字段名；检查时长/大小、admin token 和缓存总开关；PROBE/Admin 属于已 `Abandoned` 功能，显式启用按 D55 禁用 Cache + Warn |
| 内存超限/OOM | max_size 过大、对象过大、并发过高 | 降低 max_object_size、并发、索引预算；看 pprof |
| `probe_sla_at_risk=1` | PROBE 已 `Abandoned`，当前不提供该指标 | 无可用配置；不实现 PROBE |
| Cloudflare 仍 DYNAMIC | 响应头不能改变缓存资格 | 检查 Cloudflare Cache Rules；用 `CF-Cache-Status` |
| PURGE 后又命中 | Admin/PURGE/BAN 已 `Abandoned`，当前不提供 | 保留为历史设计；当前无 PURGE/BAN 接口 |

## 9. 安全清单

- [ ] 默认 `TUNNEL_CACHE_ENABLED=false`。
- [ ] 默认不缓存 `/fileserver`。
- [ ] 带 Cookie/Authorization/Signature 的请求旁路。
- [ ] 响应 Set-Cookie/private/no-store 不写盘。
- [ ] Admin 默认关闭；非 loopback 必须 token。
- [ ] token 文件权限 0600，权限最小化。
- [ ] 日志无敏感字段。
- [ ] 指标标签低基数。
- [ ] 缓存目录权限仅 cloudflared 用户可读写。
- [ ] 同一 host/path 不对 http 与 https 提供不同内容（D50 固定 scheme 身份）；如需区分，禁用该 host 缓存或使用不同 hostname。
- [ ] 升级前确认上游 commit 和缓存 schema。

## 10. 备份与恢复

- Body 是缓存，不是源数据；原则上不需要备份。
- 元数据损坏可由源站重新填充。
- 如果希望保留热点缓存，备份整个缓存目录即可；恢复时确保 schema 版本兼容。
- 恢复后过期对象会以 stale 状态存在，不会直接标记 Fresh。
