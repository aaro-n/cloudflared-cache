# cloudflared-cache

在 cloudflared 的 HTTP 源站请求路径中增加一个**默认关闭、安全优先、资源有界**的本地 HTTP 缓存层。

核心定位：**静态文件 / 指定目录缓存**。参考 nginx `proxy_cache`、Varnish、ATS、Souin、Trickster 等实现，但以 cloudflared 的 RoundTripper、ingress、配置和生命周期为准，不追求 nginx 兼容。只缓存显式配置的路径或目录，未匹配一律旁路；无 Validator 的周期性 SHA-256 主动探测已 Deferred from v1，属于后续可选增强。

- 部署形态：本项目仓库不保存上游代码，发布时按 tag + commit 拉取官方 cloudflared，复制 `cache/`、应用 `patches/` 组装后编译成单二进制；缓存模块路径 `github.com/cloudflare/cloudflared/cache`。不引入 Nginx/Traefik/Souin。
- 当前阶段：成熟项目研究与总体设计已收敛；T1–T3d/D50 已实现，T4 存储设计已由 D52 冻结，T4a–T4e 已实现，T4f 未开始。
- 当前状态：`Engine.RoundTrip` 仍不 lookup/store/HIT；存储、MISS/HIT、singleflight、304、stale、Admin 与指标尚未实现。
- 自动化状态：test-image/release-image 工作流已存在；每日上游同步 PR、漏洞扫描和完整发布流程尚未落地。
- 上游基线（D51）：`cloudflared 2026.12.0`（commit `735442ba3f83806cb7e9c350d94b1b3904de1638`，Go `1.27.4`）

## 文档导航

完整索引和阅读顺序见 [`docs/README.md`](docs/README.md)。在本仓库工作的 AI 代理先读 [`docs/ai-development.md`](docs/ai-development.md) 和 [`AGENTS.md`](AGENTS.md)。

| 文档 | 内容 |
| --- | --- |
| [`docs/ai-development.md`](docs/ai-development.md) | AI 辅助开发方法：TDD、详细日志、多 agent review、plan/goal、完成定义 |
| [`docs/cloudflared-cache-ai-agent-spec-v0.1.0.md`](docs/cloudflared-cache-ai-agent-spec-v0.1.0.md) | 缓存功能汇总执行草案；与 Accepted 决策冲突时以 requirements/decisions 为准 |
| [`docs/requirements.md`](docs/requirements.md) | 合并规范、讨论增量、GTS 实测后的需求基线与验收条件 |
| [`docs/static-cache.md`](docs/static-cache.md) | 静态文件/目录缓存定位、设计参考、与 cloudflared 的结合、与 nginx 的差异 |
| [`docs/rule-model.md`](docs/rule-model.md) | Cloudflare Cache Rules、CloudFront cache policies/behaviors 对比与规则模型 |
| [`docs/decisions.md`](docs/decisions.md) | D1-D52 架构决策，含状态和理由 |
| [`docs/architecture.md`](docs/architecture.md) | 组件、状态机、接口、存储、并发、热更新 |
| [`docs/config-reference.md`](docs/config-reference.md) | 完整 YAML/环境变量/默认值/校验/示例 |
| [`docs/gotosocial.md`](docs/gotosocial.md) | GTS 响应头实测、隐私语义、预设、待确认问题 |
| [`docs/security.md`](docs/security.md) | 威胁模型、跨用户泄漏、键污染、探测 SSRF、管理接口、存储安全 |
| [`docs/phase0-recon.md`](docs/phase0-recon.md) | cloudflared 真实调用链和接入点 |
| [`docs/implementation-plan.md`](docs/implementation-plan.md) | 分阶段任务、文件清单、准备度与逐步执行/测试手册 |
| [`docs/schedule.md`](docs/schedule.md) | MVP 与完整 v1 的排期、测试门禁、库选择和文件规模预算 |
| [`docs/testing.md`](docs/testing.md) | 测试矩阵、故障注入、性能、验收 |
| [`docs/verification.md`](docs/verification.md) | 本地验证命令与结果记录（不替代 CI） |
| [`docs/operations.md`](docs/operations.md) | Docker 部署、管理 API、指标、日志、升级、排障 |
| [`docs/upstream-maintenance.md`](docs/upstream-maintenance.md) | 上游跟踪、补丁白名单、CI、分支、AI 边界 |
| [`docs/file-size-gate.md`](docs/file-size-gate.md) | 单文件代码规模门禁；接入方式为 patches + CI 组装 |

## 关键结论

### GoToSocial 实测（决定项目收益）

- `/assets/*`：`Cache-Control: no-cache` + `ETag`，支持 `If-None-Match`/304。可安全缓存，但默认每次需验证；要获得 TTL 命中需显式 `ignore_origin_no_cache`。
- `/fileserver/*` 本地存储：**没有 Cache-Control、没有 ETag、没有 Last-Modified**，只有 Content-Type/Content-Length/Accept-Ranges。
  - 主动 GET + SHA-256 探测曾作为一致性增强方案，但已 Deferred from v1；v1 不承诺 TTL 内提前发现同长度变化。
  - 但 GoToSocial 官方文档把该路径视为 `private`，且 `GetFile` 只校验账号/域名，不校验帖子可见性。共享缓存它需要用户明确接受隐私取舍。
  - 第一版默认**不缓存** `/fileserver`；可选的“匿名只读缓存”见 [`docs/gotosocial.md`](docs/gotosocial.md)。
- `/fileserver/*` S3 模式：返回 `302` + 预签名 URL + `Cache-Control: private`，第一版必须旁路。

**不确认 `/fileserver` 的取舍，就只缓存 `/assets`，收益主要是 304 验证，而不是大幅减少 GoToSocial 请求。**

### 讨论补充的关键决策

| 决策 | 结论 |
| --- | --- |
| 部署形态 | 单二进制 / 单容器，缓存内嵌 |
| 缓存范围 | 参考 nginx 等实现，只缓存显式目录/路径，未匹配默认绕行 |
| 配置方式 | 环境变量优先：简单目录用 `TUNNEL_CACHE_HOSTS`/`PATH_PREFIXES`/`EXTENSIONS`/`TTL`；复杂规则用 `TUNNEL_CACHE_RULES` JSON；10+ 站点用挂载文件；YAML 兼容 |
| 规则模型 | 参考 Cloudflare Cache Rules 和 CloudFront cache policies，但采用第一条匹配生效、结构化字段、默认安全 |
| 初始目标 | GoToSocial：`/assets/*` 缓存；`/api/*` 等绕过；`/fileserver/*` 默认关闭 |
| Cloudflare 头 | 可选注入 `Cloudflare-CDN-Cache-Control`，默认关闭 |
| 资源预算 | 先按 128 MB 总 RSS 设计；32 MB 不作为稳定目标 |
| 上游维护 | 独立缓存引擎 + 薄补丁层 + 组装脚本 + 每日自动检测 |
| 接入方式 | 仓库不保存上游代码；CI 按 tag+commit 拉取 + 复制 `cache/` + 应用 `patches/`（D40） |
| 发布形态 | 独立组装仓库；产物发布到 GitHub Releases；镜像基于官方镜像固定 digest + COPY 二进制（D41） |

## 上游基线

| 项目 | 值 |
| --- | --- |
| 仓库 | `github.com/cloudflare/cloudflared` |
| 版本 | `2026.12.0`（tag） |
| commit | `735442ba3f83806cb7e9c350d94b1b3904de1638` |
| Go | `1.27.4` |
| 本机默认 Go | `1.24.4`（验证时使用 `GOTOOLCHAIN=go1.27.4`） |
| 许可证 | Apache-2.0 |

选择 `2026.12.0` 的原因（D51）：

- 与 `upstream.lock` 一致，避免为了适应本机旧工具链而回退上游。
- 项目维护以锁定上游为准，不以当前开发机器方便与否为准。
- 本机默认 Go 1.24.4 可通过 `GOTOOLCHAIN=go1.27.4` 使用锁定工具链；2026-12-12 已完成实际组装、构建与测试。
- 历史勘察/审计中出现的 2026.3.0 是当时基线，不回写；当前验收以 D51 为准。

## 目录

```
cloudflared-cache/            # 本项目仓库（不含上游代码）
├── cache/                    # 缓存引擎源码（组装时复制进上游模块）
├── patches/                  # 4 个补丁文件（0002 预留）
├── scripts/                  # 上游检测/组装/门禁（发布流程待落地）
├── .github/                  # test-image/release-image 工作流；上游同步/漏洞扫描待落地
├── docs/                     # 需求、决策、架构、配置、测试、运维、上游维护
├── upstream.lock             # 上游 tag + commit + go 版本
├── .build/                   # 组装产物与上游代码（git 忽略）
└── README.md
```

`cache/` 是本仓库的自有包；组装时复制到上游模块内，成为 `github.com/cloudflare/cloudflared/cache`，因此 `go build ./...`、`go test ./...` 按普通包工作，不需要 `replace`/`go.work`/overlay。当前仓库有 4 个补丁文件（0001、0003、0004、0005）；0002 仍预留，且每次组装都必须重新验证补丁。

上游代码不进入本仓库：目标流程是按 `upstream.lock` 的 tag + commit 拉取到 `.build/`，复制 `cache/`、应用补丁后编译并发布到 GitHub Releases（D40/D41）。test-image/release-image 工作流已存在；上游同步 PR、漏洞扫描和完整发布流程尚未落地。

## 构建与测试

仓库不含上游代码。先组装，再构建/测试：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go build ./...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./cache/...
```

当前网络访问 `proxy.golang.org` 会超时，但 `goproxy.cn` 可用。缓存实现后的完整测试命令见 [`docs/testing.md`](docs/testing.md)。

## 下一步

1. 决策状态见 [`docs/decisions.md`](docs/decisions.md)：D42/D43/D44/D50/D51/D52 已 Accepted；PD-01 B（AE-only）已 Accepted；PD-02/12/17 等在对应后续阶段决定。
2. 代码现状：T1–T3d/D50 已实现；`Engine.RoundTrip` 仍不 lookup/store/HIT。T4 设计已冻结，下一步是 T4a。
3. 按 [`docs/review/t4-implementation-plan.md`](docs/review/t4-implementation-plan.md) 与 [`docs/review/t4-test-matrix.md`](docs/review/t4-test-matrix.md) 实施 T4a–T4f；T4 完成不等于开放 HIT/MISS。
   - 默认只启用 `/assets` 安全配置，`/fileserver` 保持关闭；周期性主动 PROBE 属于 v1 后可选增强。
