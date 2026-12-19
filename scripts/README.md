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
| `detect-upstream.sh` | 读取上游最新 stable tag + commit；与 `upstream.lock` 比较仅作基线提示（`changed` 不阻止 test-image 按最新 stable 构建） |
| `assemble.sh` | 按传入 tag（缺省取 `upstream.lock`）拉取上游 commit 到 `.build/<tag>/`，复制 `cache/`，按 `patches/series` 应用补丁；设置 `EXPECTED_UPSTREAM_COMMIT` + `REQUIRE_EXPECTED_UPSTREAM_COMMIT=1` 时强制校验 commit |
| `image-identity.sh` | 镜像身份编排：`resolve-base-image`（拉取/校验官方基础镜像平台、RepoDigest、tag/digest 一致性）、`verify-local`、`publish`、`verify-bundle`、`publish-release`、`parse-release-tag` |
| `check-patch-boundary.sh` | 在组装目录校验 diff 只落在白名单路径 |
| `resolve-go-version.sh` | 从组装后的 `.build/<tag>/go.mod` 解析并校验精确 `x.y.z` Go 版本，输出 `version` 与 `EXPECTED_GO_VERSION`（无本地 fallback） |
| `verify.sh` | test/release 共用统一构建验证入口：文件规模、决策校验、CI helper 测试、组装/commit 与 Go 版本校验、补丁边界、构建、全包测试、cache race/vet、二进制构建 |
| `test-ci-scripts.sh` / `test-ci-build-flow.sh` | 离线 CI helper 与 workflow/构建流程契约测试（现由 `verify.sh` 统一执行） |
| `open-sync-pr.sh` | 组装与测试通过后更新 `upstream.lock` 并创建 PR（不自动合并） |
| `publish-release.sh` | 交叉编译、生成 `SHA256SUMS`、发布 GitHub Releases |

## 与上游的关系

- 本仓库**不保存上游代码**；`cache/`、`scripts/`、`.github/` 是自有代码，受门禁约束。
- 上游代码只在 `.build/<tag>/` 中临时存在，由 `assemble.sh` 按显式 tag（缺省 `upstream.lock`）拉取；test-image 与 release-image workflow 都在同一 run 内固定 tag/commit/基础镜像 digest，并通过共享 `resolve-go-version.sh` 从组装后的 `go.mod` 解析精确 Go 版本传给 `setup-go` 与 `buildmanifest`，随后统一调用 `verify.sh` 作为构建验证门禁。`upstream.lock` 是维护基线与 manifest 身份记录来源，不是禁止跟随最新 stable 的版本锁。
- 接入方式为 `patches/` + 组装，不使用仓库内 Fork、不使用 `-overlay` 全文件副本。
- `.build/`、本地调试用的上游检出目录和只读参考源码 `references/` 被门禁排除。

详见 `docs/file-size-gate.md` 和 `docs/upstream-maintenance.md`。
