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
| `ai-compatibility-gate.sh` / `ai-gate-validate.sh` / `ai-gate-lib.sh` / `upstream-change-summary.sh` | 真实 Cloudflare Workers AI 兼容性门禁（`/ai/run` + `model`/`input.messages`/`input.max_tokens` + `cf-aig-gateway-id` header；校验 HTTP/`success`/`result.response` 字符串或对象/choices 回退/模型 JSON/Gate schema；输入包含只读 upstream compare 摘要；异常统一 UNCERTAIN；token 仅环境变量注入）与严格 schema 校验/超时失败映射 |
| `candidaterecord/upstream_inspect.go` | `candidaterecord inspect-upstream`：复用 go-containerregistry 只读 manifest/index 与 config blob，提取并校验 upstream tag/revision labels，不请求 layer |
| `test-ci-scripts.sh` / `test-ci-upstream-selection.sh` / `test-ci-build-flow.sh` / `test-ci-release-workflow.sh` / `test-ci-candidate-workflow.sh` / `test-ci-ancestry-git.sh` / `test-ci-upstream-watch.sh` / `test-ci-ai-gate.sh` | 离线 CI helper、上游选择/组装、构建流程、Candidate → Promote workflow 契约、Candidate 发布行为、真实本地 Git ancestry 集成测试、只读 watcher 与 fake Cloudflare AI gate 测试（统一接入 `verify.sh`；Candidate/ancestry 由 `test-ci-release-workflow.sh` 间接执行） |
| `open-sync-pr.sh` / `publish-release.sh` | 已不存在：自动上游同步 PR 为 `Abandoned`，正式发布改由 `promote-release.yml` 与 `image-identity.sh publish-release` 子命令承担；历史引用保留说明 |

## 与上游的关系

- 本仓库**不保存上游代码**；`cache/`、`scripts/`、`.github/` 是自有代码，受门禁约束。
- 上游代码只在 `.build/<tag>/` 中临时存在，由 `assemble.sh` 按显式 tag 与 `EXPECTED_UPSTREAM_COMMIT` 拉取并校验；test-image 与 candidate workflow 都在同一 run 内通过 `detect-upstream.sh` 固定最新已正式发布 stable 的 tag/commit/基础镜像 digest，并通过共享 `resolve-go-version.sh` 从组装后的 `go.mod` 解析精确 Go 版本传给 `setup-go` 与 `buildmanifest`，随后统一调用 `verify.sh` 作为构建验证门禁。`upstream.lock` 仅作维护基线，不选择构建版本、不提供 Go 回退；manifest 的 `lock_sha256` 仅记录维护基线文件摘要。
- 接入方式为 `patches/` + 组装，不使用仓库内 Fork、不使用 `-overlay` 全文件副本。
- `.build/`、本地调试用的上游检出目录和只读参考源码 `references/` 被门禁排除。
- 当前 workflow：`test-image.yml`（push main/PR 只验证/manual，无 schedule）、`candidate-image.yml`（manual-only）、`promote-release.yml`（manual-only + `release-promotion` Environment）、只读 `upstream-check.yml`（schedule + main manual，不自动创建 Candidate/Promote/latest；真实 Cloudflare Workers AI gate 异常统一 UNCERTAIN，PASS/FAIL 仅输出状态）、只读 manual-only `ai-gate-check.yml`；legacy `release-image.yml` 远程 disabled_manually，保持隔离待验收后删除。

详见 `docs/file-size-gate.md`、`docs/upstream-maintenance.md` 与 `docs/review/upstream-watch-design.md`。
