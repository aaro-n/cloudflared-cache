# cloudflared-cache

在 cloudflared 的 HTTP 源站请求路径中增加一个**默认关闭、安全优先、资源有界**的本地 HTTP 缓存层（当前实际实现范围与验收状态见 [`docs/feature-status.md`](docs/feature-status.md)）。PD-06A（RFC 9111 §4.4 非安全方法成功后失效 target URI 全部变体）已于 2026-12-25 实现并通过本地验证。

核心定位：**静态文件 / 指定目录缓存**。参考 nginx `proxy_cache`、Varnish、ATS、Souin、Trickster 等实现，但以 cloudflared 的 RoundTripper、ingress、配置和生命周期为准，不追求 nginx 兼容。只缓存显式配置的路径或目录，未匹配一律旁路。周期性 SHA-256 主动探测（PROBE）已从“后续可选增强”进一步收敛为 **Abandoned**，不纳入项目范围。

- 部署形态：本项目仓库不保存上游代码，发布时按 tag + commit 拉取官方 cloudflared，复制 `cache/`、应用 `patches/` 组装后编译成单二进制；缓存模块路径 `github.com/cloudflare/cloudflared/cache`。不引入 Nginx/Traefik/Souin。
- 当前阶段（2026-12-25）：项目范围已收敛。T1–T3d、D50、T4a–T4f、T5、T5b、T6、T7、F8、D55/F1、CFG-006、PD-06A 与身份链 ACC-2A（方案）/ACC-2B-1/2/3 均已实现；其中 T5b/T6/T7/F8/D55-F1/CFG-006 已 `Accepted`（T7/D55-F1 为 2026-12-17 最终独立复审）；D58 诊断可观测性已实现（`Implemented / VPS Validation Pending`）。
- 当前状态：`Engine.RoundTrip` 已接入存储、MISS/HIT、singleflight 与条件再验证；真实 GitHub Actions / GHCR / Release 流程已于 2026-12-23（`v0.1.0`）完成远程验证（2026-12-24 的 D62 统一 pipeline 验证覆盖 push main 与 manual latest；2026-12-25 D64 重新界定正式发布入口与定时更新：正式镜像由 `release: published` 触发 Candidate 并经 Promote 审批，`schedule` 在正式 Release 与 `latest` 镜像存在且上游 stable 变化时直接发布跟随上游的镜像标签，不碰正式项目 tag/Release，不经过 Environment）；仍待 T13 最小真实环境验证（GoToSocial `/assets` smoke、`/fileserver` 零读写）、D58 VPS 真实环境验证与漏洞扫描；外部采样执行不再属于 0.1.0 范围（非交付阻断）。**ACC-2B-4 运行实例身份验证已 `Abandoned`**（0.1.0 不需要验证部署后的 Docker 容器/文件系统；历史设计保留）。
- 自动化状态：当前统一 workflow 为 `.github/workflows/pipeline.yml`（D64：正式发布以 Git tag `v<project.version>` 为标准且必须先有已发布正式 Release，`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在时跳过）经 precheck → verify（组装/基础测试/构建）→ AI gate → Candidate Pre-release，再经手动 Promote 的 `release-promotion` Environment 审批写正式 OCI/Git tag、Release 并更新 `latest`；`push main`/手动 `test` 经 precheck → verify → AI gate 后只推 `:test`，旧 `:test` metadata 仅作 AI 基线输入（D65）、不写 latest，PR 只 verify；`schedule` 解析最新正式项目 Release，无正式 Release 则 `no_project_release` 跳过且不访问 GHCR/上游，无 `latest` 镜像则 `no_latest_image` 跳过，上游 tag+SHA 未变则 `skip_unchanged` 跳过，变化经 verify → AI gate 后直接发布跟随上游的 `latest`、`v<CF>-<PROJECT>`、时间戳标签，不创建正式项目 tag/Release、不经过 Environment；`promote`/`recover` 仍受 `release-promotion` 审批，已发布 recovery 对 `latest` 只读；已移除 `publish-latest`、`mode=latest` 与 `mode=candidate`）；原 `test-image.yml`、`candidate-image.yml`、`promote-release.yml`、`upstream-check.yml`、`ai-gate-check.yml` 已由统一 pipeline 取代；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）；每日自动上游同步 PR 已 `Abandoned`；AI 兼容性 gate 已接入真实 Cloudflare Workers AI（Secrets/Variables 注入，输出仅 PASS/BLOCKER/UNCERTAIN，异常统一 UNCERTAIN，仅 PASS 继续）；漏洞扫描仍为 `Pending`；真实 GitHub Actions、GHCR 构建/推送/Digest、Candidate → Promote → Immutable Release 流程已于 2026-12-23 完成首次 `v0.1.0` 远程验证（runs 51378308090 / 51378328818 / 51379496933 / 51381240541 / 51383614485 / 51384616707）；D64 流程为本地实现与离线测试，远程复验待执行。
- 0.1.0 准入：`Blocked`（功能验收已完成；发布交付验证历史记录为 2026-12-23 完成，但 **2026-12-25 状态对账发现远端无 Release/无 tag（Releases API 为空、`v0.1.0` 404、schedule 输出 `no_project_release`），该组远程发布声明降级为 `Blocked（待核实）`**，需维护者提供远端证据；仍待 T13 最小真实环境验证（GoToSocial `/assets` smoke、`/fileserver` 零读写）与 D58 VPS 真实环境验证；T11 完整 v1 强化/性能属于完整 v1 阶段，不是 0.1.0 准入条件）；完整范围、状态定义与证据见 [`docs/feature-status.md`](docs/feature-status.md) §4.2a。
- **2026-12-25 发布状态对账（BLOCKED / EXTERNAL VERIFICATION REQUIRED）**：本文件及 operations/docs-README/feature-status 中“2026-12-23 完成首次 `v0.1.0` 正式发布（Immutable Release、digest `sha256:e8e0d414…` 等）”的声明与当前远端可见状态不一致，本地 `docs/verification.md` 亦无对应记录；有远端佐证的仅为 push main run `51781017954`（precheck→verify→AI gate→test 镜像路径）与 schedule run `51771266887`（`no_project_release` 跳过）。待维护者核实（详见 `docs/feature-status.md` §4.2a）后统一修正；在此之前不得将正式发布表述为已完成。
- 维护基线（D51）：`cloudflared 2026.12.0`（commit `735442ba3f83806cb7e9c350d94b1b3904de1638`，Go `1.27.4`）；D59/D61 起 CI/发布固定最新已正式发布 stable（`v0.1.0` 构建快照为 `2026.12.2` / Go `1.27.5`），`upstream.lock` 仅作维护基线。
- 容器镜像地址（GHCR）：`ghcr.io/aaro-n/cloudflared-cache`
  - 测试镜像（已发布）：`ghcr.io/aaro-n/cloudflared-cache:test`
  - 正式镜像：`ghcr.io/aaro-n/cloudflared-cache:v<project.version>`（历史记录称 `v0.1.0` 已于 2026-12-23 发布，**2026-12-25 对账待核实，见上方发布状态对账**）与 `ghcr.io/aaro-n/cloudflared-cache:latest`（仅经正式 Release 流程审批后更新）
  - GHCR 包页面：`https://github.com/users/aaro-n/packages/container/package/cloudflared-cache`

## 文档导航

完整索引和阅读顺序见 [`docs/README.md`](docs/README.md)。在本仓库工作的 AI 代理先读 [`docs/ai-development.md`](docs/ai-development.md) 和 [`AGENTS.md`](AGENTS.md)。

| 文档 | 内容 |
| --- | --- |
| [`docs/feature-status.md`](docs/feature-status.md) | **当前功能状态总表、Abandoned 范围收敛与 0.1.0 阻断**（权威状态汇总） |
| [`docs/ai-development.md`](docs/ai-development.md) | AI 辅助开发方法：TDD、详细日志、多 agent review、plan/goal、完成定义 |
| [`docs/cloudflared-cache-ai-agent-spec-v0.1.0.md`](docs/cloudflared-cache-ai-agent-spec-v0.1.0.md) | 缓存功能汇总执行草案；与 Accepted 决策冲突时以 requirements/decisions 为准 |
| [`docs/requirements.md`](docs/requirements.md) | 合并规范、讨论增量、GTS 实测后的需求基线与验收条件 |
| [`docs/static-cache.md`](docs/static-cache.md) | 静态文件/目录缓存定位、设计参考、与 cloudflared 的结合、与 nginx 的差异 |
| [`docs/rule-model.md`](docs/rule-model.md) | Cloudflare Cache Rules、CloudFront cache policies/behaviors 对比与规则模型 |
| [`docs/decisions.md`](docs/decisions.md) | D1-D65 架构决策，含状态和理由 |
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
  - 主动 GET + SHA-256 探测曾作为一致性增强方案，但已 Deferred from v1 并于 2026-12-17 标记 Abandoned；不再实现，也不承诺 TTL 内提前发现同长度变化。
  - 但 GoToSocial 官方文档把该路径视为 `private`，且 `GetFile` 只校验账号/域名，不校验帖子可见性。共享缓存它需要用户明确接受隐私取舍。
  - 第一版默认**不缓存** `/fileserver`；文档中的 `assume_public_media` 公开媒体 opt-in 当前按 D55 触发 `config_unsupported` 并禁用 Cache，故该 opt-in 预设尚未可用（见 [`docs/gotosocial.md`](docs/gotosocial.md)）。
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
| Cloudflare 头 | 可选注入 `Cloudflare-CDN-Cache-Control`，默认关闭（已 Abandoned，不实现） |
| 资源预算 | 先按 128 MB 总 RSS 设计；32 MB 不作为稳定目标 |
| 上游维护 | 独立缓存引擎 + 薄补丁层 + 组装脚本；自动上游同步 PR 已 Abandoned；真实 CI/GHCR/Release 历史记录为已验证（2026-12-23/24；2026-12-25 对账待核实，见 `docs/feature-status.md` §4.2a）；漏洞扫描仍为 Pending（`govulncheck` 已于 2026-12-25 本地执行通过） |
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
├── patches/                  # 6 个补丁文件（0001–0006）与 series
├── scripts/                  # 上游检测/组装/门禁、buildmanifest、imageidentity
├── .github/                  # 统一 pipeline.yml（precheck/ai-gate/verify/publish/candidate/prepare/release）；legacy release-image 已删除
├── docs/                     # 需求、决策、架构、配置、测试、运维、功能状态与上游维护
├── upstream.lock             # 维护基线（不决定构建快照）
├── .build/                   # 组装产物与上游代码（git 忽略）
└── README.md
```

`cache/` 是本仓库的自有包；组装时复制到上游模块内，成为 `github.com/cloudflare/cloudflared/cache`，因此 `go build ./...`、`go test ./...` 按普通包工作，不需要 `replace`/`go.work`/overlay。当前仓库有 6 个补丁文件（0001–0006）与 `patches/series`，每次组装都必须重新验证补丁。

上游代码不进入本仓库：目标流程是按 `detect-upstream.sh` 从 GitHub Releases 校验并固定的最新已正式发布 stable tag + commit 拉取到 `.build/`，复制 `cache/`、应用补丁后编译并发布到 GitHub Releases（D40/D41/D61）。`upstream.lock` 仅作维护基线，不决定构建版本。统一 `.github/workflows/pipeline.yml` 已取代原 test-image/candidate-image/promote-release/upstream-check/ai-gate-check（D64）：`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则 `formal_image_exists` 跳过）经 verify → AI gate → Candidate，Promote 经 `release-promotion` 审批后写正式 OCI/Git tag、Release 并更新 `latest`；`push main`/手动 `test` 经 precheck → verify（组装/基础测试/构建）→ AI gate 后只推 `:test`（读取旧 `:test` metadata 仅作 AI 基线输入（D65），不写 latest）；PR 只 verify；`schedule` 解析最新正式项目 Release（无则 `no_project_release` 跳过且不访问 GHCR/上游），读取 `latest` 镜像 metadata（无则 `no_latest_image` 跳过），上游 tag+SHA 未变则 `skip_unchanged`，变化经 verify → AI gate 后直接发布跟随上游的 `latest` 与 `v<CF>-<PROJECT>`/时间戳标签，不创建正式项目 tag/Release、不经过 Environment；`promote`/`recover` 的 `prepare` 自动运行但 `release` job 仍经 `release-promotion` Environment 审批；已移除 `publish-latest`、`mode=latest` 与 `mode=candidate`；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）；自动上游同步 PR 已 `Abandoned`；真实 GitHub Actions、GHCR 构建/推送/Digest、Candidate → Promote → Immutable Release 与 Git project tag `v0.1.0` 已于 2026-12-23 完成首次远程验证；T13 最小真实环境、D58 VPS 验证与漏洞扫描仍按对应状态跟踪。

## 构建与测试

仓库不含上游代码。先组装，再构建/测试：

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct EXPECTED_UPSTREAM_COMMIT=735442ba3f83806cb7e9c350d94b1b3904de1638 ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go build ./...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test ./cache/...
```

当前网络访问 `proxy.golang.org` 会超时，但 `goproxy.cn` 可用。缓存实现后的完整测试命令见 [`docs/testing.md`](docs/testing.md)。

## 下一步

1. **当前功能状态以 [`docs/feature-status.md`](docs/feature-status.md) 为准**：已实现、已 Accepted、`Implemented / VPS Validation Pending`、`Pending` 与 `Abandoned` 均有清单和证据。
2. 0.1.0（M0 受控试点）范围只包括已实现功能；未实现的 T8/T9/T10/T14、ACC-2B-4、ACC-2C/ACC-2D、SBOM/cosign/SLSA、多架构等已 `Abandoned`；T13、漏洞扫描与 D58 VPS 验证为 `Pending`（验收/发布验证工作，不是产品功能，不标 Abandoned）；真实 GitHub Actions、GHCR 构建/推送/Digest 与 Release 流程已于 2026-12-23 完成首次 `v0.1.0` 远程验证。其中：T13 的最小真实环境验证（GoToSocial `/assets` smoke、`/fileserver` 零读写）属于 0.1.0 准入；T11 完整 v1 强化/性能属于完整 v1 阶段，不是 0.1.0 准入条件；完整 T13 E2E 不因 0.1.0 恢复。E-002/E-003 外部采样执行不在 0.1.0 范围且非交付阻断；PD-02/PD-04 仍为 `Accepted + evidence_status=needed` 历史事实，不得声称缺失证据已取得。
3. 0.1.0 准入仍为 `Blocked`：功能验收已完成（T5b/T6/T7/F8/D55-F1/CFG-006 均 `Accepted`），发布交付验证历史记录为已于 2026-12-23 完成首次 `v0.1.0` 远程验证（**2026-12-25 对账发现远端无 Release/tag，降级为待核实，见 `docs/feature-status.md` §4.2a**）；仍待 T13 最小真实环境验证（`/assets` smoke、`/fileserver` 零读写）与 D58 VPS 真实环境验证；不将未执行验证或 Abandoned 项冒充完成。
4. 决策状态见 [`docs/decisions.md`](docs/decisions.md) 与 [`docs/review/decision-register.md`](docs/review/decision-register.md)；历史 Accepted/Proposed 记录保留，但对应未实现的 `Abandoned` 功能不再实施。
   - 默认只启用 `/assets` 安全配置，`/fileserver` 保持关闭；周期性主动 PROBE 不再计划实现。
