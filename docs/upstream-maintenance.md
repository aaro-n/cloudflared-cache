# 上游跟踪与维护

> 目标：仓库只保存本项目代码（cache/、patches/、scripts/、docs/），不保存上游源码；上游代码在 CI/发布时按 tag 拉取并组装。
>
> **当前状态（2026-12-22 D61 上游选择修订；2026-12-23 只读 upstream-check 补充；2026-12-24 D62 统一 pipeline；2026-12-25 D63 pipeline 边界修正、D64 正式发布入口/定时更新边界与 D65 旧镜像自动基线）：** 当前验证基线为 D59/D61：cloudflared `2026.12.2` / commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` / Go `1.27.5`（`upstream.lock` 的 D51/2026.12.0/1.27.4 仅为人工维护参考，不决定构建快照）；本机默认 Go 1.24.4 时使用 `GOTOOLCHAIN=go1.27.5`。**发布状态对账（2026-12-25）：历史记录称 2026-12-23 完成首次 `v0.1.0` 远程验证，但当日对账发现远端无 Release/无 tag，该组声明降级为待核实（详见 feature-status.md §4.2a）；本文正文中各处 2026-12-23 远程验证表述均按待核实处理，仅 push main run `51781017954`（test 镜像路径）有远端佐证。**统一 workflow 为 `.github/workflows/pipeline.yml`，通过 `scripts/pipeline-precheck.sh` 在每个 run 内只解析一次最新已正式发布 stable（`draft=false`、`prerelease=false`、存在 `published_at`，从 Git tags 解析并固定 tag/commit），再复用同一 snapshot 组装/验证/发布；`assemble.sh`/`verify.sh`/buildmanifest 要求显式 tag 与 `EXPECTED_UPSTREAM_COMMIT`，Go 从 `.build/<tag>/go.mod` 读取；`upstream.lock` **仅作维护基线**。触发与通道（D64）：`push main`/手动 `test` 经 precheck → verify（组装/基础测试/构建）→ AI gate 后只推 `:test`（不使用 schedule、读取旧 `:test` metadata 仅作 AI 基线输入（D65）、不写 latest）；PR 只 verify；正式发布以 Git tag `v<project.version>` 为标准且必须先有已发布正式 Release，`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则 `formal_image_exists` 跳过）经 precheck → verify → AI gate → Candidate Pre-release，手动 Promote 经 `release-promotion` Environment 审批后写正式 OCI/Git tag、Release 并更新 `latest`；已移除手动 `mode=candidate`；`schedule` 通过 `resolve-project-release.sh` 解析最新正式 Release（无则 `no_project_release` 跳过且不访问 GHCR/上游），读取 `latest` 镜像 metadata（无则 `no_latest_image` 跳过），上游 tag+SHA 未变则 `skip_unchanged`，变化经 verify → AI gate 通过后由 `publish-upstream` 直接发布 `latest`、`v<CF>-<PROJECT>`、`v<CF>-<PROJECT>-<BUILD_TIME>`、`<BUILD_TIME>`（不创建正式项目 tag/Release、不经过 Environment，与 `release` 共享 `ghcr-latest-push` 互斥并在写入前复查 latest channel/上游漂移）；其他 Registry 错误仍 fail-closed；已移除 `publish-latest` 与 `mode=latest`；`promote`/`recover` 可自动 `prepare`，但 `release` job 仍需 `release-promotion` Environment 人工审批；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留，删除前最后 schedule run `51764858493` 失败且无写入）。自动上游同步 PR 流程为 **Abandoned**；漏洞扫描仍为 **Pending**；真实 GitHub Actions、GHCR 构建/推送/Digest、Candidate → Promote → Immutable Release 与只读 upstream-check 已于 2026-12-23 完成首次 `v0.1.0` 远程验证（含真实 Cloudflare Workers AI PASS）；统一 pipeline 已于 2026-12-24 完成远程验证（push main run `51489207379` 仅 test 发布；manual latest run `51490067471` 的 latest 自动更新路径已由 D63 移除；D63/D64/D65 修正尚未远程验证）。§5/§8 相关 workflow 描述为**历史/已废弃草案**，不是当前实现。UPSTREAM-001～012 不应标记为全部完成。功能状态见 [`feature-status.md`](feature-status.md)，设计见 [`review/upstream-watch-design.md`](review/upstream-watch-design.md) 与 `docs/decisions.md` D63。
> 相关需求：UPSTREAM-001～012；相关决策：D40、D41。

## 1. 架构前提

**本仓库不保留上游代码。**

- 仓库内容：`cache/`、`patches/`、`scripts/`、`.github/`、`docs/`、`README.md`、`upstream.lock`。
- 本地上游检出与组装产物放 `.build/`（git 忽略），不提交。`.build/<tag>` 是本地历史快照/组装产物，不代表当前工作区验证状态；验证记录必须注明实际使用的基线，不得用旧 `.build/2026.12.0` 冒充当前版本验证。
- `cache/` 是缓存引擎源码，**没有独立 `go.mod`**；组装时复制进上游模块，成为 `github.com/cloudflare/cloudflared/cache`。
- 设计列出 5 个可能接入点；当前仓库有 6 个补丁文件（0001–0006），其中 `0002-config.patch` 已生成并应用；组装时用 `git apply` 应用到上游代码。
- `cache/` 当前依赖白名单见 `docs/architecture.md` §2.1：标准库、`zerolog`、`prometheus/client_golang`、`gopkg.in/yaml.v3`；新增直接依赖须先更新依赖评估并确认。
- `cache/` 不 import `proxy`、`ingress`、`connection`、`orchestration`、`config`（组装后同模块，仍遵守此规则）。
- 不修改 Tunnel、QUIC、HTTP/2、TLS、TCP、WebSocket 核心。

组装后的目录（临时，不入库）：

```text
.build/<upstream-tag>/
├── cache/                    # 从本仓库 cache/ 复制
├── proxy/proxy.go            # 已应用 patch (0001)
├── config/configuration.go   # 已应用 patch (0002)，增加 Cache yaml.Node 字段
├── orchestration/            # 已应用 patch
├── cmd/cloudflared/tunnel/   # 已应用 patch
└── ... 上游其余源码
```

## 2. 补丁清单与白名单

| 补丁 | 目标上游文件 | 允许的修改 |
| --- | --- | --- |
| `patches/0001-proxy.patch` | `proxy/proxy.go` | 仅缓存字段 + 一个 RoundTrip 调用点 |
| `patches/0002-config.patch` | `config/configuration.go` | 仅增加/删除 `Cache` 字段 |
| `patches/0003-orchestration-config.patch` | `orchestration/config.go` | 仅增加 `Cache` 字段 |
| `patches/0004-orchestrator.patch` | `orchestration/orchestrator.go` | engine 传递、`SetCache`、关闭排空与 `WaitForShutdown` |
| `patches/0005-tunnel-config.patch` | `cmd/cloudflared/tunnel/configuration.go` | 仅创建/启动/注入 engine |
| `patches/0006-tunnel-cmd.patch` | `cmd/cloudflared/tunnel/cmd.go`、`cmd/cloudflared/tunnel/subcommands.go` | 将 `--cache-config` 注册到父命令与 `run` 子命令；将 `orchestrator.WaitForShutdown()` 加入进程 `wg` |
| `cache/**` | — | 本项目维护，直接复制 |
| `scripts/**`、`.github/**`、`docs/**`、`patches/**` | — | 本项目维护 |

当前实际应用 6 个补丁（0001、0002、0003、0004、0005、0006）；`config/configuration.go`（0002）仅增加 `Cache yaml.Node` 字段以接入主配置 `cache:` 节点。

约束：

- 补丁只做“字段 + 调用点”，缓存逻辑一律在 `cache/`。
- 任何补丁不得触碰 `connection/**`、`ingress/**`、`cfio/**`、`stream/**`、`websocket/**` 或 Tunnel/QUIC/TLS 核心。
- 组装后校验：`git diff --name-only <upstream-commit> -- .`（在组装目录执行）只允许白名单路径。

`scripts/check-patch-boundary.sh` 在组装目录执行上述检查，出现白名单外路径直接失败。

### 2.1 为什么用 patches + CI 组装，而不是仓库内 Fork 或 overlay

仓库不保留上游代码，因此不能靠 `git merge` 同步；可选方案只剩 overlay 和 patch：

| 维度 | overlay 全文件副本 | patches + 组装（本方案） |
| --- | --- | --- |
| 维护对象 | 5 个文件约 1723 行副本 | 约 40-80 行 diff |
| 上游变更 | 每次重生成/核对副本 | 补丁应用失败才处理 |
| 新包发现 | `cache/` 在 overlay 下发现不可靠 | 直接复制到模块内，正常发现 |
| 工具链 | `-overlay` 在 `go run`/`go test` 有限制 | 普通 `go build`/`go test` |
| 审查 | diff 藏在副本里 | patch 直接可读 |

因此主方案是 **patches + CI 组装**。代价是：上游若改动了补丁涉及的 5 个文件，`git apply` 可能失败，CI 必须停止并报告，人工更新补丁。

### 2.2 `cache/` 的位置

- 仓库根：`cache/`（我们的源码）。
- 组装时复制到 `<upstream>/cache/`，模块路径 `github.com/cloudflare/cloudflared/cache`。
- 因为复制后就在模块内，`go build ./...`、`go test ./...`、IDE、Docker 都按普通包工作，不需要 `replace`、`go.work` 或 overlay。
- 文件大小门禁扫描仓库内自有代码（含 `cache/`），排除 `.build/`；见 `file-size-gate.md`。

## 3. 分支与提交策略

> 下表 `v<上游tag>-cache.<n>` 与 `sync-check` 为历史草案；当前正式项目 tag 为 `v<project.version>`，候选为 `v<project.version>-rc.<N>`；实际入口见上文与 `docs/review/upstream-watch-design.md`。

| 分支/标签 | 作用 |
| --- | --- |
| `main` | 通过测试的稳定版本 |
| `v<上游tag>-cache.<n>` | 历史草案（当前不使用） |
| `sync-check`（可选） | 历史草案（自动同步 PR 已 Abandoned） |

提交拆分：

1. `cache: ...`（引擎修改）
2. `patches: ...`（接入点补丁修改）
3. `scripts: ...` / `ci: ...`（流程修改）
4. `lock: upstream <tag>`（更新 `upstream.lock`）

## 4. 检测与组装流程

> 2026-12-22 D61 更新：当前检测链路先调用 GitHub Releases API 验证最新已正式发布 stable（排除 draft/prerelease 与无 `published_at` 的 release，API 异常 fail-closed），再从 Git tags 解析对应 commit 并固定；`upstream.lock` 仅作维护基线，不决定构建版本。下列每日 cron / 自动同步 PR 流程为已 Abandoned 的历史草案；实际 Test/Candidate 构建每次显式固定快照并要求 `EXPECTED_UPSTREAM_COMMIT`。

```text
每日定时（cron）
  |
  +-- git ls-remote --tags https://github.com/cloudflare/cloudflared
  +-- 读取最新 tag，并解析到 commit SHA
  +-- 与 upstream.lock 比较（tag + commit）
  |
  +-- 不同：
  |     +-- 创建 .build/<tag>：clone 该 tag（或 commit）
  |     +-- 复制 cache/ 到 .build/<tag>/cache/
  |     +-- 逐个 git apply patches/*.patch
  |     +-- 更新 upstream.lock
  |     +-- go build ./...
  |     +-- go test ./cache/... ./proxy/... ./ingress/... ./orchestration/... ./config/...
  |     +-- go test -race ./cache/... ./proxy/...
  |     +-- go vet ./cache/...
  |     +-- 代理回归测试（HTTP/WebSocket/TCP）
  |     +-- 白名单 diff 检查
  |     +-- Docker 构建
  |     +-- 全部通过 -> 创建 PR（更新 lock；补丁通常不变）
  |     +-- 任一步失败 -> 生成兼容性报告，停止，不合并
  |
  +-- 相同：结束
```

`upstream.lock` 示例：

```yaml
upstream_repo: https://github.com/cloudflare/cloudflared
upstream_tag: 2026.12.0
upstream_commit: 735442ba3f83806cb7e9c350d94b1b3904de1638
go_version: 1.27.4
cache_version: 0.1.0
patched_at: 2026-12-09T00:00:00Z
```

注意：tag 理论上可移动，**必须同时固定 commit SHA**；组装时校验 `rev-parse HEAD` 与所选 commit 一致。

测试镜像构建（统一 `.github/workflows/pipeline.yml`）：每次触发先由 `pipeline-precheck.sh` 通过 `detect-upstream.sh`（GitHub Releases API）校验最新正式发布 stable，并从 Git tags 解析其 commit，将该快照导出为 `UPSTREAM_TAG` / `UPSTREAM_COMMIT`，并以 `EXPECTED_UPSTREAM_COMMIT` + `REQUIRE_EXPECTED_UPSTREAM_COMMIT=1` 传给 `assemble.sh`；验证 job 直接复用 precheck snapshot，不二次解析；随后通过 `scripts/image-identity.sh resolve-base-image --tag "$UPSTREAM_TAG"` 解析官方基础镜像 RepoDigest（要求 `linux/amd64` 且 digest 引用与 tag 一致），生成 manifest、构建与发布校验。AI 基线来自旧镜像 OCI metadata（D65）：test 读旧 `:test`，release/schedule 读旧 `:latest`，同时记录 CF tag/SHA 与项目 version/SHA；旧镜像不存在或不完整时 test/release 按无基线（AI 只评当前版本），读取/格式错误 fail-closed 停止构建，schedule 无 `:latest` 仍 `no_latest_image` 跳过且不完整 metadata fail-closed；**不读取 `upstream.lock` 作为运行时 baseline**；`upstream.lock` 与 `changed` 仅作人工维护记录/提示，不选择构建版本；若补丁应用、测试或基础镜像身份任一失败，工作流在 push 前失败，不覆盖上一次成功的 `:test`。发布 job 串行执行并在推送前重新核对最新 stable 与 `origin/main`，不匹配则跳过推送。Workflow 调用 `detect-upstream.sh` 时传入 `GH_TOKEN`（`contents: read`）以查询 GitHub Releases API；本地执行需已认证的 `gh` 或 `GH_TOKEN`。`push main` 与手动 `test` 只推送 `:test`；`pull_request` 只验证；`schedule` 解析最新正式项目 Release 并在 `latest` 镜像存在、上游 stable 变化且 verify+AI gate 通过后直接发布跟随上游的镜像标签（D64，不碰正式项目 tag/Release；见下文 D64）。

2026-12-12 核实：`2026.12.0` 是 annotated tag，tag 对象为 `cf9568565b199c1b9ad1d37422778837fed28886`，其解引用 commit 为 `735442ba3f83806cb7e9c350d94b1b3904de1638`；`upstream.lock` 记录的是解引用后的 commit。

测试镜像的 Go 工具链版本同样随本次候选固定：workflow 在组装上游后调用共享 `scripts/resolve-go-version.sh` 读取 `.build/<tag>/go.mod` 的 `go` 指令（例如 `2026.12.2` 要求 `1.27.5`），将该精确版本传给 `actions/setup-go`，并以 `-expect-go-version` 传给 `scripts/buildmanifest`；实际 `GOVERSION` 记录在 build manifest 与镜像身份中。`upstream.lock` 的 `go_version` 仅作维护基线，buildmanifest 不再从中回退获取 Go 版本，也不阻止测试镜像跟随最新 stable。

统一 `pipeline.yml` 的 verify/ai-gate/publish/candidate/prepare/release 均通过 `scripts/verify.sh` 执行同一套构建验证门禁（文件规模、决策校验、CI helper 测试、上游选择/发布状态校验、补丁边界、构建、测试、cache race/vet 与二进制构建）；candidate 与 promote 使用 `resolve-go-version.sh` 与 `resolve-base-image` helper，不固定旧 Go 版本。workflow 权限保持最小化：ai-gate/verify 不写；publish test 只推 `:test`；candidate 只推 candidate OCI tag 与 Pre-release；release job 使用 `release-promotion` Environment 与写权限，复用已验证 candidate digest 更新正式 tag/Release/`latest`（不重建镜像）；D63 已移除 `publish-latest`；D64 新增 `publish-upstream`（仅 schedule、需 verify+AI gate、无 Environment、仅写镜像标签、与 `release` 共享 `ghcr-latest-push`）。legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留，删除前最后 schedule run `51764858493` 失败且无写入）；当前唯一活跃发布工作流为 `.github/workflows/pipeline.yml`。本地契约测试（`scripts/test-ci-upstream-selection.sh`、`scripts/test-ci-release-workflow.sh`、`scripts/test-ci-pipeline.sh`）已补齐；2026-12-23 已完成首次 `v0.1.0` 真实远程验证（含 Candidate/Promote/Immutable Release/latest）。

**Candidate main-only、Promote main-ancestry 与镜像仓库绑定（C2-2B 后续，已随统一 pipeline 实现）：** 统一 `.github/workflows/pipeline.yml` 的 `candidate` job 仅允许从 `refs/heads/main` 运行，且 workflow checkout commit 必须等于 `github.sha`，非 main/ref 异常在构建、上传、OCI push、Candidate Record 或 Pre-release 副作用之前 fail-closed。`prepare`/`release` job 在 Environment 审批后且任何正式发布副作用之前，从 Candidate Record 读取 `identity.project.commit`，独立取得并验证执行 Promote/Recover 时当前远程 `main` 完整历史，要求该 commit 是合法 commit 对象且为 main 祖先；main 历史不可取得、浅克隆仍不完整、仓库不匹配、commit 无效/不存在或 Git 异常均 fail-closed，不得自动 cherry-pick、merge 或改写 main。Candidate 与 Promote 两阶段各自独立校验 `identity.project.repository` 与镜像仓库 `ghcr.io/<owner>/<repo>` 完整映射（project repository 必须为完整两段 owner/repo，统一转小写后完整匹配，镜像路径保持小写；错误 registry/owner/repo/大小写变体拒绝）。共享 `scripts/imageidentity/main.go verify-image` 要求显式 `-image-reference`，并校验完整 `<repo>:<tag>` 或 `<repo>@sha256:<digest>` 引用的仓库与 project repository 映射；仅 `scripts/image-identity.sh` 为生产调用者并始终传入该参数。这些本地门禁已纳入 `scripts/test-ci-release-workflow.sh`、`scripts/test-ci-candidate-workflow.sh` 与 `scripts/test-ci-ancestry-git.sh` 的离线契约/行为/真实本地 Git 集成测试（后者验证真实 shallow clone unshallow、真实 merge-base ancestry、缺失/非祖先/不可用远程 main 与无远程写入）；对应真实 GitHub Actions/GHCR 发布链历史记录为已随 2026-12-23 `v0.1.0` 发布完成首次远程验证（2026-12-25 对账待核实，见 feature-status.md §4.2a）。

**main ancestry 时间窗口外部前提（C2-2B）：** Promote 的 ancestry 检查只证明检查时刻获取并核对的远程 `main` 历史；检查通过后到正式发布完成之间若 `main` 被 force-push 或历史改写，仍可能改变该祖先关系。普通 fast-forward 更新保持既有祖先关系；若要求检查后整个发布窗口持续不可改写，需要仓库分支保护/ruleset 禁止 `main` force-push 或重写。该外部保护条件仍未验证，保持 Pending，不由本地测试或首次发布验证自动视为完成。

**Candidate 发布部分成功与人工恢复边界（C2-2B）：** 统一 `pipeline.yml` 的 `candidate` job 在 OCI Candidate tag push 成功后，若后续 `verify-bundle`、Candidate Record 创建/校验或 `gh release create` 失败，可能留下已推送的孤立 Candidate OCI tag（无对应 Pre-release/Candidate Record）。流程必须按失败处理，并在 workflow run 日志/事件记录中明确记录已完成的远程副作用（tag、digest、workflow run ID）与失败阶段；不得把部分成功描述为完整发布成功。自动重试不得覆盖已存在的 Candidate tag、Pre-release 或 Candidate Record；前置存在性检查会 fail-closed，当前不自动删除远程 Candidate tag，也不自动把失败 Candidate 转为成功。后续人工处理必须先只读核对 OCI tag 及其 digest、GitHub Pre-release 是否存在及其约定的五个资产（`candidate-record-v2.json`、`build-manifest.json`、`cloudflared-linux-amd64`、`image-identity.json`、`SHA256SUMS`）、Candidate Record 和对应 workflow run，再决定是否创建新的 candidate 版本（新的 `candidate_version`/RC 记录）；当前不实现自动清理、自动恢复或 Promote/Recover。

**发布链路安全加固（2026-12-24，批次 4 本地实现）：** AI compatibility gate 将上游 summary、commit message、文件名、diff 与项目补丁视为不可信证据，使用随机 nonce 边界包裹并拒绝超预算输入（fail-closed `UNCERTAIN`）；模型 reason 经控制字符/链接清洗与截断后才进入输出。`release` 与 `publish-upstream` 共享 `ghcr-latest-push` 并发组（仅互斥，不作为可靠 FIFO；D63 已移除 `publish-latest`；D64 的 schedule 上游发布需 verify+AI 通过且无 Environment，仅写镜像标签）。已发布 Release recovery 的 latest 分支为只读验证（`candidaterecord verify-published-latest`），新/Draft 发布使用写入前 guard 的 `update-latest -candidate-version`，均拒绝回滚到更旧版本。所有 workflow `uses:` 固定为完整 40 位 commit SHA 并保留版本注释，pipeline checkout 设置 `persist-credentials: false`，新增 `.github/dependabot.yml` 跟踪 github-actions 更新。build identity 验证允许同一 run 更早 attempt 的 artifact 复用，拒绝更晚 attempt 或不同 run。以上为本地离线测试证据；本次未触发真实 Actions/GHCR/Release。

**D64 正式发布入口与定时更新边界（2026-12-25，修订 D63 第 2–4 条）：** `.github/workflows/pipeline.yml` 包含 precheck/ai-gate/verify/publish/publish-upstream/candidate/prepare/release，取代原 `test-image.yml`、`candidate-image.yml`、`promote-release.yml`、`upstream-check.yml`、`ai-gate-check.yml`。Test Image 仍仅由 `push main` 或手动 `mode=test` 触发（不使用 schedule、不因上游 Release 触发、读取旧 `:test` metadata 仅作 AI 基线输入（D65）），顺序为 precheck → verify（组装/基础测试/构建）→ AI gate → 发布 `:test`。正式发布以 Git tag `v<project.version>` 为标准且必须先有已发布正式 Release；`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则 `formal_image_exists` 跳过）经 precheck → verify → AI gate → Candidate Pre-release，手动 Promote 经 `release-promotion` Environment 审批后校验/补齐正式 OCI tag 与 Release 状态并更新 `latest`；已移除手动 `mode=candidate`。`schedule` 通过 `resolve-project-release.sh` 解析最新正式项目 Release（无则 `no_project_release` 跳过，不访问 GHCR/上游）；读取正式 `latest` 镜像 OCI metadata，若不存在则 `no_latest_image` 跳过；存在且 upstream tag+revision 与 Cloudflare 最新 stable 相同则 `skip_unchanged` 跳过；不同则固定最新 stable 与该正式 Release 的 tag commit，经 verify → AI gate 通过后由 `publish-upstream` 直接发布 `latest`、`v<CF_VERSION>-<PROJECT_VERSION>`、`v<CF_VERSION>-<PROJECT_VERSION>-<BUILD_TIME>`、`<BUILD_TIME>`（不创建正式项目 tag/Release、不经过 Environment，与 `release` 共享 `ghcr-latest-push` 互斥并在写入前复查 latest channel/上游漂移）；其他 Registry/鉴权/格式错误 fail-closed。已移除 `publish-latest` 与手动 `mode=latest`；既有 `v0.1.0` 不被重写。D63 的其余条款（test 镜像、AI gate 仅 PASS 继续、统一 workflow/身份绑定/不可变 Release）继续有效。

**D63 统一 pipeline 边界修正（2026-12-25，历史；第 2–4 条已由 D64 修订）：** `.github/workflows/pipeline.yml` 统一 precheck/ai-gate/verify/publish/candidate/prepare/release；test 仅由 `push main`/手动 `test` 触发，顺序 precheck → verify → AI gate → `:test`；移除 `publish-latest`/`mode=latest`；其余以 D64 为准。

**D62 统一 pipeline 与 latest 自动更新（2026-12-24，历史；latest 自动更新条款已由 D63/D64 取代）：** `.github/workflows/pipeline.yml` 合并 precheck/verify/ai-gate/publish/publish-latest/candidate/prepare/release，取代原 `test-image.yml`、`candidate-image.yml`、`promote-release.yml`、`upstream-check.yml`、`ai-gate-check.yml`。`schedule` 先通过 `check-project-release.sh` 要求正式项目 Release（无则 `no_project_release` 跳过，不访问 GHCR/上游）；有 Release 且 `latest` OCI metadata 的 upstream tag+revision 与 Cloudflare 最新 stable 不同时，经 verify + AI gate 后自动构建并推送 `latest` 及 `v<CF_VERSION>-<PROJECT_VERSION>`、`v<CF_VERSION>-<PROJECT_VERSION>-<YYYYMMDDTHHMMSSZ>`、`<YYYYMMDDTHHMMSSZ>`，无需 `release-promotion` Environment；手动 `mode=latest` 同样进入此路径（无正式 Release 时以 `upstream.lock` 作为基线）。`push main`/手动 `test` 仍只推 `:test`；`pull_request` 只 verify；Candidate manual-only；`promote`/`recover` 的 `prepare` 自动运行但 `release` 仍停在 `release-promotion` Environment，审批后才写正式 OCI tag、Git project tag、GitHub Release 并更新 `latest`；既有 `v0.1.0` 不被重写。

**只读 upstream-check 与 Workers AI gate（2026-12-23 实施，历史；2026-12-24 由 D62 统一到 pipeline，2026-12-25 由 D63 修正边界）：** 新增 `.github/workflows/upstream-check.yml`（仅 schedule 与 main workflow_dispatch；权限仅 `contents: read`、`packages: read`）与独立 watcher 脚本。流程先通过 `check-project-release.sh` 确认当前仓库存在正式 GitHub Release（排除 Draft/Candidate Pre-release；API/格式异常 fail-closed）；无正式 Release 时输出 `no_project_release` 并跳过，**不访问 GHCR**。存在后通过 `candidaterecord inspect-upstream` 只读取 `ghcr.io/<owner>/<repo>:latest` 的 manifest/index 与 config blob（不请求 layer），校验并提取 `io.cloudflared-cache.upstream.tag/revision`，再与 `detect-upstream.sh` 最新已正式发布 stable 的 tag 与 peeled commit 同时比较；全同 `skip_unchanged`（不运行 AI/不构建），任一不同或错误 fail-closed。变化时调用真实 Cloudflare Workers AI gate：Secrets `CF_API_TOKEN`/`CF_ACCOUNT_ID`、Variables `CF_AI_GATEWAY_ID`/`CF_AI_MODEL` 经环境变量注入；仅调用 `/accounts/<id>/ai/run`，校验 HTTP/Cloudflare `success`/`result.response`/模型输出 JSON/Gate schema；所有异常、超时、配置缺失、非法输出均输出 UNCERTAIN；AI 输出仅 PASS/BLOCKER/UNCERTAIN（历史 FAIL 被拒绝）且仅 PASS 继续；该历史 watcher 不构建、不推送、不创建 Candidate、不调用 Promote、不写正式 tag/Release/latest（PASS 仅输出 `changed_ai_pass` 供人工启动 Candidate）。另提供 manual-only 只读 `.github/workflows/ai-gate-check.yml` 单独执行 AI gate 验证。离线测试 `scripts/candidaterecord/upstream_inspect_test.go`、`scripts/test-ci-upstream-watch.sh`、`scripts/test-ci-ai-gate.sh` 已接入 `verify.sh`；2026-12-23 真实 Actions/GHCR/Release 与真实 AI PASS 已完成首次远程验证（ai-gate-check `51378328818`、upstream-check `51384616707`）。

## 5. GitHub Actions 历史草案（已废弃，非当前实现）

> **历史/已废弃**：以下 `assemble.yml` / `release.yml` 方案早于 D59/D60/D61 冻结，包含 schedule 自动组装、自动同步 PR 与直接 tag 发布，**不得按此配置或重新启用**。当前实现为统一 `.github/workflows/pipeline.yml`（见 D64：正式发布经 `release: published` → Candidate → Promote；`schedule` 验证通过后直接发布跟随上游的镜像标签）；自动上游同步 PR 为 `Abandoned`；legacy `.github/workflows/release-image.yml` 已删除（历史 runs 保留）。

### 5.1 assemble.yml（历史草案：定时检测 + 组装 + 测试）

```yaml
name: upstream-assemble

on:
  schedule:
    - cron: "17 3 * * *"
  workflow_dispatch:

jobs:
  check:
    runs-on: ubuntu-latest
    permissions:
      contents: write
      pull-requests: write
    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version: "1.27"
          check-latest: false
        env:
          # 若上游 go directive 更高，用 GOTOOLCHAIN=auto 自动切换
          GOTOOLCHAIN: auto

      - name: Detect upstream tag
        id: upstream
        run: ./scripts/detect-upstream.sh

      - name: Assemble upstream + cache + patches
        if: steps.upstream.outputs.changed == 'true'
        run: ./scripts/assemble.sh "${{ steps.upstream.outputs.tag }}"

      - name: Build
        if: steps.upstream.outputs.changed == 'true'
        working-directory: .build/${{ steps.upstream.outputs.tag }}
        run: go build ./...

      - name: Tests
        if: steps.upstream.outputs.changed == 'true'
        working-directory: .build/${{ steps.upstream.outputs.tag }}
        run: |
          go test ./cache/... ./proxy/... ./ingress/... ./orchestration/... ./config/...
          go test -race ./cache/... ./proxy/...

      - name: Vet
        if: steps.upstream.outputs.changed == 'true'
        working-directory: .build/${{ steps.upstream.outputs.tag }}
        run: go vet ./cache/...

      - name: File size
        run: go run ./scripts/filesize/main.go

      - name: Patch boundary
        if: steps.upstream.outputs.changed == 'true'
        run: ./scripts/check-patch-boundary.sh "${{ steps.upstream.outputs.tag }}"

      - name: Open sync PR
        if: success() && steps.upstream.outputs.changed == 'true'
        run: ./scripts/open-sync-pr.sh "${{ steps.upstream.outputs.tag }}"
```

### 5.2 release.yml（tag 触发发布）

见第 8 节。发布同样先组装，再交叉编译、发布 GitHub Releases。

环境变量（在仓库 secrets/vars 中配置）：

- `GOPROXY=https://goproxy.cn,direct`（按 CI 网络环境调整）；
- `GOSUMDB=sum.golang.org`（CI 默认启用校验；仅在离线且无法访问 sumdb 时显式设为 `off`）。

## 6. 兼容性报告模板

```text
上游版本：<tag>
上游 commit：<commit>
Go 版本：<go directive>
组装结果：成功 / 补丁应用失败
失败补丁：...
白名单违规：...
构建：通过 / 失败
单元测试：通过 / 失败
race：通过 / 失败
代理回归：通过 / 失败
主要变更：
  - ...
需要人工处理：
  - ...
建议：
  - ...
```

报告应作为 PR 描述或 CI artifact 保留。

## 7. 失败处理

| 失败 | 处理 |
| --- | --- |
| 补丁应用失败（`git apply`） | 人工或 AI 对比上游 diff，更新 `patches/`；CI 停止 |
| 白名单违规 | 视为架构问题，先重构再合并 |
| 测试失败 | 定位是上游行为变化还是缓存假设变化 |
| race | 阻断合并 |
| 构建失败（Go 版本） | 升级 toolchain 或暂缓同步 |
| 依赖漏洞 | 评估后升级，记录在报告 |

AI 可以：分析、修改补丁、补测试、创建 PR。

AI 不可以：删除失败测试、降低安全规则、自动合并未通过测试的 PR、自动发布。

## 8. 发布流程（历史草案，非当前实现）

> **历史/已废弃**：以下多平台、`v<上游tag>-cache.<n>` tag、自动漏洞扫描/SBOM/cosign 等流程为早期草案，与冻结的 0.1.0 范围、版本命名、单一 linux/amd64 与 Candidate → Promote 流程不符。当前发布契约见 `docs/review/release-system-freeze.md`、`docs/review/phase-2c-design-freeze.md` 与 `docs/review/upstream-watch-design.md`。

1. 检测到目标上游 tag 有新的（commit 也与 lock 不同）。
2. GitHub Actions 拉取该 tag/commit 的上游代码到 `.build/`（不提交）。
3. 把 `cache/` 复制进上游模块，并应用 `patches/*.patch`。
4. 编译测试：`go build ./...`、`go test ./cache/...`、`-race`、`go vet`、门禁、白名单 diff。
5. 构建多平台二进制和 Docker 镜像（`linux/amd64`、`linux/arm64`）。
6. 扫描依赖漏洞（`govulncheck`，镜像另做扫描）。
7. 打 tag：`v<上游tag>-cache.<n>`，例如 `v2026.12.0-cache.1`。
8. 发布说明包含：
   - 上游版本与 commit；
   - 缓存 schema 版本；
   - 配置变更；
   - 已知限制；
   - 回滚方式。

### 8.1 产物

- GitHub Releases：多架构二进制、`SHA256SUMS`、SBOM。
- 容器镜像（可选）：`FROM cloudflare/cloudflared@sha256:<digest>` + `COPY` 自编译二进制，复用官方运行时（CA、非 root、ENTRYPOINT）；多架构 buildx；签名（cosign）；不把 token、缓存内容写入镜像层。

### 8.2 回滚

- GitHub Release 保留历史版本；回滚只需重新下载上一个 tag 的二进制或镜像。
- 元数据 schema 不兼容时，按日志提示清理缓存目录。

## 9. 升级检查清单

- [ ] 上游 tag 与 commit 已记录到 `upstream.lock`。
- [ ] `cache/` 已复制到组装目录。
- [ ] `patches/*.patch` 全部应用成功。
- [ ] `go build ./...` 通过。
- [ ] `go test ./cache/...` 通过。
- [ ] `go test -race` 通过。
- [ ] `go vet` 通过。
- [ ] 单文件规模门禁通过（`go run ./scripts/filesize/main.go`）。
- [ ] 白名单 diff 通过。
- [ ] 代理回归测试通过。
- [ ] Docker 镜像构建通过。
- [ ] GoToSocial `/assets` 冒烟测试通过。
- [ ] `/fileserver` 默认仍为关闭（除非明确变更）。
- [ ] 日志和指标无敏感信息。
- [ ] 发布说明和回滚说明完整。

## 10. 长期策略

- 优先减少接入面，而不是增加功能。
- 任何需要新增上游修改点的功能，先评估是否可以通过 `cache/` 内部实现完成。
- 补丁数量保持最少；每个补丁只做接入，不含缓存逻辑。
- 如果上游未来提供官方扩展点，优先迁移到官方扩展点。
- 如果长期无法跟上上游，缓存引擎仍可迁移到其他 Go 代理或独立服务；这也是 `cache/` 不依赖 cloudflared 内部包的原因。
