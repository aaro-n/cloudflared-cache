# scripts

本仓库级脚本与门禁：负责单文件规模检查、上游检测、组装、补丁边界校验与发布编排。

## 规划

| 文件 | 作用 |
| :-- | :-- |
| `file-size.policy` | 单文件规模阈值与扫描范围（唯一数字来源） |
| `filesize/main.go` | 门禁检查器 |
| `decisioncheck/` | 决策登记册只读校验（见 `docs/review/README.md`） |
| `check-decisions.sh` | 运行 `decisioncheck` 的薄包装脚本 |
| `check-file-size.sh` | 薄包装（可选） |
| `detect-upstream.sh` | 通过 GitHub Releases API 验证并选择最新已正式发布 stable（`draft=false`、`prerelease=false`、`published_at`；API 失败或无可用发布即 fail-closed），再从 Git tags 解析并固定对应 tag + commit；与 `upstream.lock` 比较仅作基线提示（`changed` 不阻止构建） |
| `assemble.sh` | 要求显式传入 tag 与 `EXPECTED_UPSTREAM_COMMIT`（不再从 `upstream.lock` 取默认值），本地残留 tag 与远程 clone 都校验实际 HEAD commit；复制 `cache/`，按 `patches/series` 应用补丁 |
| `image-identity.sh` | 镜像身份编排：`resolve-base-image`（拉取/校验官方基础镜像平台、RepoDigest、tag/digest 一致性）、`verify-local`、`publish`、`verify-bundle`、`publish-release`、`parse-release-tag` |
| `check-patch-boundary.sh` | 在组装目录校验 diff 只落在白名单路径 |
| `check-assembled-snapshot.sh` | 校验 `.build/<tag>` 是完整组装产物：HEAD 等于 `EXPECTED_UPSTREAM_COMMIT`、`cache/` 与项目源码逐文件一致、`patches/series` 全部已应用（reverse-apply 检查）；裸上游克隆不能通过 |
| `resolve-go-version.sh` | 从组装后的 `.build/<tag>/go.mod` 解析并校验精确 `x.y.z` Go 版本，输出 `version` 与 `EXPECTED_GO_VERSION`（无本地 fallback） |
| `verify.sh` | test/release 共用统一构建验证入口：文件规模、决策校验、隔离环境的 CI helper 测试、组装/commit 与快照完整性、Go 版本校验、补丁边界、构建、全包测试、cache race/vet、二进制构建 |
| `check-project-release.sh` | 只读分页检查当前仓库是否存在正式 GitHub Release（排除 Draft/Candidate Pre-release；API/格式错误 fail-closed） |
| `upstream-watch.sh` | 只读定时检查入口：正式 Release 前置 → OCI `:latest` manifest/config → upstream tag+SHA 比较 → AI gate 占位；不构建/不推送/不创建 Candidate/Promote/latest |
| `ai-compatibility-gate.sh` / `ai-gate-validate.sh` / `ai-gate-lib.sh` / `upstream-change-summary.sh` / `project-change-summary.sh` / `ai-compat-evidence.sh` | 真实 Cloudflare Workers AI 兼容性门禁（`/ai/run` + `model`/`input.messages`/`input.max_tokens` + `cf-aig-gateway-id` header；校验 HTTP/`success`/`result.response` 字符串或对象/choices 回退/模型 JSON/Gate schema（仅容忍模型文本外层单个 markdown code fence，内部对象仍严格校验）；有旧镜像基线时输入包含只读 upstream compare 摘要、项目 commit diff（patch 摘要优先/仅含生产源码，测试文件保留在 files/commits）与当前目标上游上下文，无基线时只提供当前目标上下文；异常/截断统一 UNCERTAIN；token 仅环境变量注入）与严格 schema 校验/超时失败映射 |
| `candidaterecord/upstream_inspect.go` | `candidaterecord inspect-upstream`：复用 go-containerregistry 只读 manifest/index 与 config blob，提取并校验 upstream tag/revision 与 project version/revision labels（`-allow-incomplete` 将缺失 labels 报告为 `complete=false`，不请求 layer） |
| `pipeline-precheck.sh` | 统一 precheck：解释 event/mode/输入，校验 main/ref/version，解析一次 upstream snapshot；test 读旧 `:test`、release/schedule 读旧 `:latest` metadata 生成 CF+项目基线（不读 `upstream.lock`），按正式 Release + latest 元数据决定 skip/build/AI/latest；只读无写入 |
| `ci/verify-build-identity.sh` / `ci/verify-image-bundle.sh` / `ci/check-upstream-drift.sh` / `ci/check-project-tip.sh` | 统一 pipeline 共享步骤：校验下载的建设身份并导出环境、校验镜像 identity bundle、推送前 upstream drift 与 origin/main tip 检查 |
| `test-ci-scripts.sh` / `test-ci-upstream-selection.sh` / `test-ci-build-flow.sh` / `test-ci-release-workflow.sh` / `test-ci-candidate-workflow.sh` / `test-ci-ancestry-git.sh` / `test-ci-upstream-watch.sh` / `test-ci-ai-gate.sh` / `test-ci-pipeline.sh` / `test-ci-resolve-release.sh` / `test-ci-ai-evidence.sh` | 离线 CI helper、上游选择/组装、构建流程、统一 pipeline 预检与通道边界、Candidate → Promote workflow 契约、Candidate 发布行为、真实本地 Git ancestry 集成测试、watcher 与 fake Cloudflare AI gate 测试（统一接入 `verify.sh`；Candidate/ancestry 由 `test-ci-release-workflow.sh` 间接执行） |
| `open-sync-pr.sh` / `publish-release.sh` | 已不存在：自动上游同步 PR 为 `Abandoned`，正式发布改由统一 `pipeline.yml` 的 `release` job 与 `image-identity.sh publish-release` 子命令承担；历史引用保留说明 |

## 与上游的关系

- 本仓库**不保存上游代码**；`cache/`、`scripts/`、`.github/` 是自有代码，受门禁约束。
- 上游代码只在 `.build/<tag>/` 中临时存在，由 `assemble.sh` 按显式 tag 与 `EXPECTED_UPSTREAM_COMMIT` 拉取并校验；统一 `pipeline.yml` 在同一 run 内先由 `pipeline-precheck.sh` 通过 `detect-upstream.sh` 固定最新已正式发布 stable 的 tag/commit，再在 verify 解析基础镜像 digest，并通过共享 `resolve-go-version.sh` 从组装后的 `go.mod` 解析精确 Go 版本传给 `setup-go` 与 `buildmanifest`，随后统一调用 `verify.sh` 作为构建验证门禁。`upstream.lock` 仅作人工维护基线，不选择构建版本、不提供 Go 回退、不作为运行时 AI 基线（运行时基线来自旧镜像 OCI metadata，见 D65）；manifest 的 `lock_sha256` 仅记录维护基线文件摘要。
- 接入方式为 `patches/` + 组装，不使用仓库内 Fork、不使用 `-overlay` 全文件副本。
- `.build/`、本地调试用的上游检出目录和只读参考源码 `references/` 被门禁排除。
- 当前 workflow：统一 `.github/workflows/pipeline.yml`（D64：`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则跳过）经 verify → AI gate → Candidate，Promote 经 `release-promotion` Environment 审批后写正式 OCI/Git tag、Release 与更新 `latest`；push main/手动 test 经 verify（组装/基础测试/构建）→ AI gate 后只推 `:test`；PR 只验证；`schedule` 解析最新正式项目 Release（`resolve-project-release.sh`），无正式 Release 则跳过且不访问 GHCR/上游，无 `latest` 镜像则跳过，上游未变则跳过，变化经 verify → AI gate 后直接发布跟随上游的 `latest`、`v<CF>-<PROJECT>` 与时间戳标签，不创建正式项目 tag/Release、不经过 Environment；已移除 `publish-latest`、`mode=latest` 与 `mode=candidate`；AI 输出仅 PASS/BLOCKER/UNCERTAIN）；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。

详见 `docs/file-size-gate.md`、`docs/upstream-maintenance.md` 与 `docs/review/upstream-watch-design.md`。
