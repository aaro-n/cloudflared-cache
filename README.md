# cloudflared-cache

[![CI](https://github.com/aaro-n/cloudflared-cache/actions/workflows/pipeline.yml/badge.svg)](https://github.com/aaro-n/cloudflared-cache/actions/workflows/pipeline.yml)

cloudflared 的本地 HTTP 缓存层：**默认关闭、只缓存显式配置的静态目录/路径、任何缓存故障自动降级为透传**，不影响 Tunnel（D55）。

- 仓库只包含缓存引擎（`cache/`）与接入补丁（[`patches/`](patches/)，含 [`README.md`](patches/README.md)）；构建时按固定 tag + commit 拉取官方 cloudflared，组装成单二进制，容器镜像为 [`ghcr.io/aaro-n/cloudflared-cache`](https://github.com/users/aaro-n/packages/container/package/cloudflared-cache)。
- 工程行为参考 nginx `proxy_cache`，协议判定以 RFC 9110/9111 为准，不追求 nginx 兼容。
- 功能状态、验收证据与 0.1.0 准入的权威汇总见 [`docs/feature-status.md`](docs/feature-status.md)。
- **AI 代理从 [`llms.txt`](llms.txt) 开始**；给任意网站生成/修改缓存配置看 [`docs/ai-config-guide.md`](docs/ai-config-guide.md)。

## 特性

- 默认关闭；关闭或任何 Cache 故障时严格透传（Cloudflared First / Cache Best-Effort）。
- GET 缓存：ETag / Last-Modified 同步再验证（304）、并发 MISS singleflight、HIT 重算 Age、请求 `no-cache` 强制再验证。
- 磁盘存储：原子提交、崩溃恢复、容量上限与淘汰、损坏检测旁路。
- 非安全方法失效（RFC 9111 §4.4）：POST/PUT/DELETE 成功后失效目标 URI 全部 AE 变体，持久化失效意图 journal 保证删除失败或崩溃重启后旧对象不会复活。
- 安全旁路：Authorization / Cookie / Signature、Range、非 AE `Vary`、`no-store`/`private` 等一律不缓存。
- 独立日志配置（CFG-010）与 sites-enabled 式站点规则目录（CFG-011）。
- 全输出通道脱敏的结构化日志（金丝雀验收），`X-Cloudflared-Cache: HIT|MISS|BYPASS` 三态诊断头。

## 快速开始

```yaml
services:
  cloudflared:
    image: ghcr.io/aaro-n/cloudflared-cache:test   # 当前远端仅有 :test；正式版发布后固定版本 tag/digest
    restart: unless-stopped
    command: tunnel --no-autoupdate run --token ${TUNNEL_TOKEN}
    environment:
      TUNNEL_CACHE_ENABLED: "true"
      TUNNEL_CACHE_HOSTS: "social.example.com"
      TUNNEL_CACHE_PATH_PREFIXES: "/assets/"
      TUNNEL_CACHE_TTL: "5m"
    volumes:
      - cloudflared-cache:/var/cache/cloudflared

volumes:
  cloudflared-cache:
```

多站点、复杂规则、独立调试日志与 60 天日志保留方案见 [`docs/operations.md`](docs/operations.md)。

## 配置

三种方式，可组合（详见 [`docs/config-reference.md`](docs/config-reference.md)）：

| 方式 | 适用 | 入口 |
| --- | --- | --- |
| 环境变量 | 单站点简单目录 | `TUNNEL_CACHE_HOSTS` / `PATH_PREFIXES` / `TTL` 等 |
| YAML | 全部选项 | 主配置 `cache:` 节，或 `CLOUDFLARED_CACHE_CONFIG` / `--cache-config` 独立文件 |
| 站点目录 | 10+ 站点、每站点一个可注释文件 | `cache.sites_directory`（ASCII 序加载、拒绝符号链接、仅启动加载） |

优先级：默认值 < 主配置 < 独立文件 < 环境变量（逐字段覆盖，规则来源互斥按 CFG-004）。

Cache 日志可独立于 cloudflared 覆盖 level / output / file / format（`CLOUDFLARED_CACHE_LOG_*`）；默认全继承。注意：`output: inherit` 时 DEBUG 事件会被 cloudflared 的 `--loglevel` writer 过滤，实机调试请配 `output: stderr` 或 `file`（见 `docs/operations.md` §5）。

## 状态（2026-12-26）

- 功能范围已收敛，核心链路（存储 / 命中 / 再验证 / 失效 / 降级 / 观测）本地验收完成，未实现项全部标记 `Abandoned`，不再扩张。
- CI：push `main` 自动执行 precheck → verify（组装/测试/构建）→ AI gate → 发布 `:test` 镜像（[Actions](https://github.com/aaro-n/cloudflared-cache/actions/workflows/pipeline.yml)）。
- **正式 v0.1.0 尚未发布**：2026-12-25 对账发现远端无 Release / 无 Git tag（历史发布声明待核实，见 `docs/feature-status.md` §4.2a）；首次发布需按 D64 流程全新 bootstrap。
- 待办：T13 GoToSocial 实测（`/assets` smoke + `/fileserver` 零读写）、D58 VPS 真实环境验证、1–2 个月实机观测。

## 文档

| 文档 | 内容 |
| --- | --- |
| [`docs/feature-status.md`](docs/feature-status.md) | 功能状态总表、Abandoned 范围、0.1.0 阻断（权威状态） |
| [`docs/config-reference.md`](docs/config-reference.md) | 全部环境变量 / YAML 字段 / 默认值 / 校验 / 示例 |
| [`docs/ai-config-guide.md`](docs/ai-config-guide.md) | **给 AI 的配置生成指南**（配合根目录 [`llms.txt`](llms.txt)，AI 代理可直接据此为目标网站生成/修改缓存配置） |
| [`docs/operations.md`](docs/operations.md) | Docker 部署、日志与轮转、升级、排障 |
| [`docs/architecture.md`](docs/architecture.md) | 组件、状态机、存储、并发 |
| [`docs/requirements.md`](docs/requirements.md) | 需求编号与验收条件 |
| [`docs/decisions.md`](docs/decisions.md) | 架构决策记录（D1–D65） |
| [`docs/security.md`](docs/security.md) | 威胁模型与安全边界 |
| [`docs/testing.md`](docs/testing.md) | 测试矩阵与验收 |
| [`docs/upstream-maintenance.md`](docs/upstream-maintenance.md) | 上游跟踪与补丁边界 |
| [`docs/gotosocial.md`](docs/gotosocial.md) | GoToSocial 响应头实测与隐私取舍 |

完整索引与阅读顺序见 [`docs/README.md`](docs/README.md)；在本仓库工作的 AI 代理先读 [`AGENTS.md`](AGENTS.md) 与 [`docs/ai-development.md`](docs/ai-development.md)。

## 从源码构建

仓库不含上游代码。先组装，再构建 / 测试（Go 命令均在 `.build/<tag>/` 内执行）：

```sh
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct \
  EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df \
  ./scripts/assemble.sh 2026.12.2

cd .build/2026.12.2
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./cache/...
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/verify.sh 2026.12.2  # 或在仓库根执行完整门禁
```

上游基线：cloudflared `2026.12.2`（commit `73fc76df…`，Go `1.27.5`）；`upstream.lock` 仅作维护参考，不决定构建版本。上游许可证 Apache-2.0。容器镜像由 [`Dockerfile`](Dockerfile) 构建（官方镜像固定 digest + COPY 二进制，D41）；项目版本号见 [`VERSION`](VERSION)。

## License

- 本仓库自有代码（`cache/`、`scripts/`、`patches/`、`docs/`、`.github/`）采用 [MIT License](LICENSE)；构建产物内嵌的 cloudflared 保持其原 Apache-2.0 许可，版权归 Cloudflare, Inc. 及其贡献者。
- 本项目为独立第三方项目，**与 Cloudflare, Inc. 无隶属关系，亦未经其认可或赞助**；“cloudflared” 与 “Cloudflare” 是 Cloudflare, Inc. 的商标，此处仅作描述性兼容用途。安全披露方式见 [SECURITY.md](.github/SECURITY.md)。
