# 发布系统契约冻结（0.1.0 起）

- 日期：2026-12-19（阶段 0 冻结）；2026-12-20（阶段 2C-0 顺序修订）；2026-12-21（D60 简化修订）；2026-12-22（D61 上游版本选择修订）
- 修订：2026-12-21 按 D60 简化 Candidate Record 职责、删除独立审批证据、删除自定义 progress/recovery/completion/双 ref 机制、取消 Promote 通用编译禁令；2026-12-22 按 D61 固定最新已正式发布 stable；详见 `docs/review/phase-2c-design-freeze.md`
- 状态：Accepted（维护者批准阶段 0 冻结；对应 D59，并按 D60、D61 修订；Candidate/Promote 本地实现与离线契约测试已收口，真实 Actions/GHCR/Release 远程验收仍 Pending）
- 范围：发布身份、版本命名、上游稳定版选择、统一构建验证、候选记录、测试/RC/Stable 隔离、正式晋升与人工审批、失败回滚
- 关联决策：D40（独立组装模型）、D41（固定 digest 镜像 + COPY 二进制方向，命名/流程由 D59 取代）、D51（0.1.0 基线由 D59 取代）、D59、D60、D61、D52/D57（Linux-only 与平台边界）
- 阶段 0 边界：**只冻结契约与文档**；不修改 workflow、脚本、Dockerfile、构建系统、`cache/`、`patches/`、`.build/` 或 `upstream.lock`

> **D60 简化修订（2026-12-21，现行）：**
> 1. Candidate Record 只保留候选制品身份和构建/验证结果；删除审批状态及审批证据、自定义 `publication-progress` 状态机、promotion 状态管理、recovery 状态及恢复链、completion 证明、双 Git ref 最终化登记及其派生字段/转换/校验逻辑。新 JSON schema 版本与兼容转换方案待后续单独授权。
> 2. 删除 `approval-evidence-v1`；人工审批门禁使用 GitHub Environment，审计使用 GitHub 原生审批记录、deployment 记录和组织审计日志，接受平台现有保留期限，不额外建立长期归档机制。
> 3. 删除 `recovery-evidence-v1`、`promotion-completion-v1`、`completion_id`、version authority ref / completion_id ref 双 ref 协议及最终 evidence bundle；重试与恢复依据 GitHub Release 实际状态、Release 资产及校验、OCI Registry 实际 digest、GitHub Immutable Releases 状态和幂等查询/冲突处理。
> 4. 取消 Promote 通用 Go 编译禁令；允许必要的 `go build`、`go run`、辅助工具编译和发布前验证，但不得重新构建候选镜像、改变已批准候选 digest 或替换已验证制品。
>
> 此前 2026-12-20 的 2C-0 顺序修订（正式 Release 先发布、再更新 `latest`）继续有效，但其中关于 `publication-progress-v1`/`publication-progress-v2`、审批证据、最终 evidence bundle、恢复/完成证据与双 ref 的内容均已被本修订删除或取代，仅作历史追溯。完整要求见 [`phase-2c-design-freeze.md`](phase-2c-design-freeze.md) 与 [`candidate-record-v1-design.md`](candidate-record-v1-design.md)。
>
> **D64 修正（2026-12-25，修订 D63 第 2–4 条）：** 所有活跃路径仍统一到单一 `.github/workflows/pipeline.yml`；test 镜像只由 `push main`/手动 `test` 触发（无 schedule；读取旧 `:test` metadata 仅作 D65 AI 基线输入，顺序 precheck → verify（组装/基础测试/构建）→ AI gate → 发布 `:test`）；正式发布以 Git tag `v<project.version>` 为标准且必须先有已发布正式 Release，`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则跳过）→ verify → AI gate → Candidate Pre-release，Promote 经 `release-promotion` Environment 审批后校验/补齐正式 OCI tag 与 Release 并更新 `latest`；移除手动 `mode=candidate`；`schedule` 解析最新正式项目 Release（`resolve-project-release.sh`），无正式 Release 则 `no_project_release` 跳过且不访问 GHCR/上游，无 `latest` 镜像则 `no_latest_image` 跳过，上游 tag+SHA 未变则 `skip_unchanged` 跳过，变化时固定最新上游 stable 与该正式 Release tag commit，经 verify → AI gate 通过后直接发布 `latest`、`v<CF>-<PROJECT>`、`v<CF>-<PROJECT>-<BUILD_TIME>`、`<BUILD_TIME>`（不创建正式项目 tag/Release、不经过 Environment，与 `release` 共享 `ghcr-latest-push` 互斥）；已移除 `publish-latest` 与 `mode=latest`；已发布 recovery 对 `latest` 只读校验不回滚；AI gate 输出仅 `PASS`/`BLOCKER`/`UNCERTAIN`。
>
> **历史：D63 修正（2026-12-25）** 已由 D64 修订第 2–4 条（手动 candidate、schedule 目标、latest 写入边界）；其余条款继续有效。
>
> **D62 修订补充（2026-12-24，历史；latest 自动更新条款已由 D63 取代）：**
> 1. 所有活跃路径统一到单一 `.github/workflows/pipeline.yml`（原 `test-image.yml`、`candidate-image.yml`、`promote-release.yml`、`upstream-check.yml`、`ai-gate-check.yml` 被取代）；legacy `release-image.yml` 已于 2026-12-25 删除（历史 workflow runs 保留）。
> 2. 【历史，已被 D63/D64 取代】`schedule` 检测到正式项目 Release 存在且 `latest` 镜像记录的 upstream tag/revision 与 Cloudflare 最新正式 stable 不同时，或手动 `mode=latest` 时，在经过基础测试与 AI gate 后自动构建并更新 `latest` 及四个标签；该 latest 分发路径不需要 `release-promotion` Environment 审批。
> 3. 正式项目发布（正式 OCI tag、Git project tag、GitHub Release）仍需 `promote`/`recover` 的 `release-promotion` Environment 人工审批；自动与非审批路径仍不得写正式项目 tag 或创建正式 Release。
> 4. 历史冻结条款原文保留为追溯记录；latest 更新边界以 D64 为准（D63 恢复的“自动触发不得写 latest”条款由 D64 按新边界修订：schedule 仅在 verify+AI gate 通过后直接发布跟随上游的镜像标签，不得写正式项目 tag/Release）。

## 1. 版本身份分离

项目自身版本与上游 Cloudflared 版本分开管理，互不替代。

| 身份 | 0.1.0 取值 | 说明 |
| --- | --- | --- |
| 项目正式版本 | `0.1.0` | cloudflared-cache 自身版本 |
| 项目 Git 正式 tag | `v0.1.0`（`refs/tags/v0.1.0`） | 指向正式发布 commit（`identity.project.commit`），不是 OCI 镜像 tag |
| 项目正式 OCI 镜像 tag（GHCR） | `v0.1.0` | 指向候选镜像 digest；与同名 Git tag 是两个独立对象 |
| 项目候选版本 | `0.1.0-rc.1` | 候选版本（RC），对应 GitHub Pre-release |
| 上游 Cloudflared stable 版本 | `2026.12.2` | Cloudflare 官方已发布稳定版 |
| 上游固定 commit | `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` | 一次流程只解析一次的不可变快照 |
| Go 工具链 | `1.27.5` | 以上游快照 `go.mod` 为准，精确安装与校验 |
| 平台 | `linux/amd64` | 仅此平台（D52/D57；D18 为已 Abandoned 探测方法，不是平台限制） |
| 测试镜像标签 | `:test` | 持续测试用途，**不可作为发布身份** |

规则：

1. 新发布系统不再使用 `v<上游tag>-cache.<n>` 作为项目正式版本 tag；旧格式 tag 仅作历史记录，必须防止其意外触发新发布流程。
2. `cloudflared version` 的既有上游语义保持不变；项目版本作为独立身份字段记录在 build manifest、OCI labels 与 Release 说明中。
3. `upstream.lock` 继续表示维护基线，与发布快照分离；0.1.0 发布以固定上游 snapshot（tag/commit）与候选记录为准，不要求两者数值一致。
4. 每个候选/正式构建至少可追溯：项目版本与 commit、上游 stable tag/commit、Go 版本、补丁清单与哈希、目标 OS/架构、测试结果（含 workflow run ID）、二进制 SHA-256、镜像 digest。
5. 0.1.0 发布产物范围保持当前收敛边界：`linux/amd64` 二进制、build manifest、镜像身份记录、身份 bundle 与 checksums；不引入 SBOM/cosign/SLSA/多架构等已 Abandoned 范围。

## 2. 上游稳定版选择

1. 只接受 Cloudflare 官方**最新已正式发布**的 `x.y.z` 稳定发行版；不得手动指定旧稳定版（2026-12-22 D61 覆盖原 2C-D4 的显式旧版本能力）。
2. 通过 `scripts/detect-upstream.sh` 先以 GitHub Releases API 验证正式发布状态（`draft=false`、`prerelease=false` 且存在 `published_at`），再从官方仓库 Git tags 解析该 tag 的 peeled commit；`x.y.z` 正则排除 `-rc`/prerelease 与 `^{}` 行。Git tag 存在不等于已正式发布，API 失败或无法确认时 fail-closed、不得回退旧版本。
3. 明确排除 `main`/`master` 分支 tip、RC、preview、非正式 tag 与未发布 Release 的 tag，不因上游分支出现新提交而触发发布流程。
4. 单次构建 run 只解析一次 tag 与 commit，并将解析结果固定传给组装、测试、候选与发布全部步骤；后续步骤不得重新解析浮动 tag。
5. 上游稳定版未变化时不重复执行完整发布流程。
6. 上游发布新稳定版只触发适配验证与候选生成，**不等于项目发布**；不得自动移动 `latest` 或发布正式 Stable。

现状记录（2026-12-22 D61 实施后）：

- `scripts/detect-upstream.sh` 通过 GitHub Releases API 校验正式发布状态后选择最新已发布 stable，并从 Git tags 解析 peeled/lightweight commit；`changed` 输出为信息性（与 `upstream.lock` 维护基线比较），不阻断运行，也不用于选择构建版本。
- `.github/workflows/test-image.yml` 已按 run 固定 `UPSTREAM_TAG`/`UPSTREAM_COMMIT`/`EXPECTED_UPSTREAM_COMMIT`，并从 `.build/$UPSTREAM_TAG/go.mod` 解析 Go 版本。
- 原 `.github/workflows/release-image.yml`（legacy）已于 2026-12-25 删除。删除前它仍被 schedule 触发并失败（run `51764858493`，在 `verify.sh` 阶段因测试环境隔离缺陷失败，未构建/推送任何产物），证明“远程已禁用”的记录与事实不符；删除后不再有 `push v*`、schedule 或 `workflow_dispatch` 触发路径，历史 workflow runs 保留，既有 GHCR 镜像/tag/Release 不受影响。新流程不得调用 legacy 路径；当前唯一活跃发布工作流为 `.github/workflows/pipeline.yml`。
- `.github/workflows/candidate-image.yml` 与 `.github/workflows/promote-release.yml`：本地实现与 `scripts/test-ci-release-workflow.sh` 离线契约测试已收口（Candidate 只发布 candidate tag/Pre-release，Promote 经 `release-promotion` Environment 复用 candidate digest、验证 immutable Release 后更新 `latest`）；真实 GitHub Actions / GHCR / Immutable Release 远程验收仍 Pending（O-3/O-6）。
- `.github/workflows/upstream-check.yml` 与 `.github/workflows/ai-gate-check.yml`（2026-12-23 补充）：只读 schedule + main manual 检查；先要求本项目存在正式 Release，再只读 OCI manifest/index/config（不下载 layers）比较 upstream tag+SHA；变化时调用真实 Cloudflare Workers AI 兼容性 gate（Secrets/Variables 注入，异常统一 UNCERTAIN；PASS/FAIL 仅只读状态），不自动创建 Candidate、不触发 Promote、不写正式 tag/Release/latest；`ai-gate-check.yml` 为 manual-only 只读验证入口。设计见 `docs/review/upstream-watch-design.md`；真实 Actions/GHCR/Release 与真实 AI 调用远程验收 Pending。
- **D64 正式发布入口与定时更新（2026-12-25，修订 D63 第 2–4 条）：** `.github/workflows/pipeline.yml` 包含 precheck/ai-gate/verify/publish/publish-upstream/candidate/prepare/release；test 仅由 `push main`/手动 `test` 触发（无 schedule；读取旧 `:test` metadata 仅作 D65 AI 基线输入），顺序 precheck → verify（组装/基础测试/构建）→ AI gate → 发布 `:test`；`release: published`（Draft/Pre-release 跳过；正式 OCI tag 已存在则 `formal_image_exists` 跳过）经 verify → AI gate → Candidate Pre-release，Promote 经 `release-promotion` Environment 审批后写正式 OCI/Git tag、Release 并更新 `latest`；移除手动 `mode=candidate`；`schedule` 解析最新正式项目 Release，无 Release/无 `latest`/上游未变分别跳过，变化时经 verify → AI gate 通过后由 `publish-upstream` 直接发布 `latest` 与 `v<CF>-<PROJECT>`/时间戳标签（无 Environment、无正式 tag/Release 写入，与 `release` 共享 `ghcr-latest-push` 互斥）；已移除 `publish-latest` 与 `mode=latest`。离线契约由 `scripts/test-ci-pipeline.sh`、`scripts/test-ci-resolve-release.sh` 等覆盖。

## 3. 统一构建与验证门禁

手动发布（项目代码/功能变化）与跟随上游（发现新稳定版）必须共用同一条统一构建/验证逻辑；禁止测试镜像与正式发布使用两套强弱不同的门禁。

统一流程至少包含：

1. 查询并固定官方最新已发布稳定版 tag/commit（必须验证 GitHub Release 已正式发布；不接受手动指定旧版本）。
2. 按固定 commit 拉取上游源码组装：复制 `cache/`、应用 `patches/`（`scripts/assemble.sh`，校验 `EXPECTED_UPSTREAM_COMMIT`）。
3. 从组装后的 `go.mod` 解析 Go 版本（要求 `x.y.z`），精确安装并校验实际 Go 版本；不得使用本地默认 Go，也不得固定旧版本。
4. 执行完整门禁：
   - 上游 commit 校验与补丁应用结果；
   - `scripts/check-patch-boundary.sh <tag>`；
   - `go build ./...`；
   - `go test -count=1 ./cache/...` 与 `go test -race ./cache/...`；
   - `go vet ./cache/...`；
   - `scripts/verify.sh`（含上游相关包测试、`TestConcurrentRequestsToSameDst` 已知环境例外与二进制构建）；
   - `scripts/check-decisions.sh`；
   - file size 门禁；
   - CI helper 脚本测试；
   - 二进制构建与 build manifest / 镜像身份验证（`scripts/buildmanifest`、`scripts/imageidentity`、`scripts/image-identity.sh`）。
5. 生成可追溯测试结果与 build manifest；任何门禁失败必须停止，不得进入候选或正式发布。
6. 构建/验证逻辑集中复用，候选推送与正式晋升分开；不为抽象拆成多层复杂 workflow，避免跨 job artifact/permission 边界不清。

## 4. 候选记录（`candidate-record-v1` 历史只读；现行实现为 `candidate-record-v2`）

> 2026-12-21 D60 简化后，现行 `scripts/candidaterecord` 使用并校验 `candidate-record-v2`；旧 `candidate-record-v1` 仅作历史只读兼容，不自动转换，不用于新 Candidate / Promote 流程。本节以下 `candidate-record-v1` 文字保留为原设计记录。

1. 候选记录是候选制品身份与验证结果的记录，用于正式晋升前核对候选制品；可变的 `:test` 标签和 `:latest` 标签不得作为身份证据。
2. 候选记录固定在对应该候选版本（如 `v0.1.0-rc.1`）的 GitHub Pre-release 验证资产中，保留信息至少包含：
   - 项目版本、项目 repository 与项目 commit；
   - 候选版本（如 `0.1.0-rc.1`）；
   - 上游 stable tag 与 commit；
   - Go 工具链版本；
   - build manifest 文件身份及 SHA-256；
   - 二进制文件身份、SHA-256、size；
   - 候选 OCI 镜像 reference、digest 与 config digest；
   - 平台（`linux/amd64`）；
   - 构建和验证结果及对应 workflow run 绑定。
3. 候选记录不再包含审批状态或审批记录、`publication` progress 及步骤状态机、promotion 状态或绑定、recovery 恢复状态或恢复链、completion 证明、双 Git ref 最终化字段，以及由这些职责派生的字段、转换和校验逻辑。
4. 候选记录不存在 `approved`/`published`/`failed` 等发布治理状态转换；审批门禁由 GitHub Environment 提供，发布状态以平台实际状态为准。
5. 候选构建或候选身份/验证失败重试必须生成新的候选版本和候选记录，不得覆盖原失败记录；已建立的候选记录保持不可覆盖。
6. 身份核心字段在候选固化后不可变更；任何变更必须生成新的候选版本/新记录。新 JSON schema 版本与历史记录兼容转换方案待后续单独授权，实现不得自行决定。

## 5. 测试 / RC / Stable 通道隔离

1. `:test` 测试候选、RC 候选与正式 Stable 通道严格隔离；它们可以来自同一构建逻辑，但推送目标、tag 命名、审批与权限不同。
2. 自动触发（`schedule`、`pull_request`、非审批路径的 `workflow_dispatch`、上游监视）**不得**写入任何正式项目 tag（`vX.Y.Z`）或创建正式 GitHub Release；D64 起 `schedule` 可在 verify+AI gate 通过后直接更新 `latest` 与跟随上游的镜像标签（D63 的“自动触发不得写 latest”限制由 D64 按新边界修订）。
3. PR 触发只验证不推送（继续沿用现有 test workflow 行为）。
4. 正式发布 job 使用独立权限与受保护 GitHub Environment（配置 required reviewers）；自动 workflow 不具备写正式 tag/`latest` 的权限。
5. Candidate 仅允许从仓库 `main` 分支创建（`refs/heads/main`，且 workflow checkout commit 必须等于 `github.sha`）；非 main、ref 缺失/异常或 commit 不匹配必须在任何构建、上传、OCI push、Candidate Record 或 Pre-release 副作用前 fail-closed。
6. Candidate 与 Promote/Recover 必须各自独立校验 `identity.project.repository` 与镜像仓库 `ghcr.io/<owner>/<repo>` 的完整映射（owner/repository 完整匹配、大小写规范化）；错误 registry/owner/repo/大小写变体均拒绝；不得仅凭 workflow 生成名称或信任 Candidate 阶段已校验。

## 6. 正式晋升与人工审批

正式发布**不得重新构建候选镜像、改变候选 digest 或替换已验证候选制品**。Promote 可以执行必要的 Go 编译、辅助工具编译和发布前验证，但正式发布必须引用同一已验证候选 digest。正式发布 job 在 Environment 审批放行后、任何正式发布副作用之前，必须从 Candidate Record 读取 `identity.project.commit`，独立取得并验证执行 Promote/Recover 时当前远程 `main` 的完整历史，确认该 commit 是合法 commit 对象且为 `main` 的祖先；完整 main 历史不可取得、浅克隆仍不完整、仓库不匹配、commit 无效/不存在、Git 命令异常或 ancestry 不成立时均 fail-closed。该检查独立于 Candidate 创建时的 main 限制，不得自动 cherry-pick、merge 或修改 `main`。该门禁证明的是检查时刻的远程 `main` 历史；它不能单独保证检查通过后至正式发布完成期间 `main` 不被 force-push 或历史改写。普通 fast-forward 更新保持既有祖先关系；若要求整个发布窗口不可改写，必须由仓库分支保护/ruleset 禁止 `main` force-push 或重写，该外部前提与远程证据当前未验证（Pending）。晋升流程：

1. 读取候选记录及其验证资产，核对项目版本/repository/commit、上游 stable tag/commit、Go 版本、build manifest 文件身份/SHA-256、二进制文件身份/SHA-256/size、平台与验证结果。
2. 校验候选镜像 `repository@sha256:<digest>`：检查镜像 labels 与内嵌二进制匹配 manifest/候选记录（复用 `scripts/image-identity.sh` 的验证能力），并独立校验 `identity.project.repository` 与镜像仓库 `ghcr.io/<owner>/<repo>` 完整映射；任一不一致 fail-closed。
3. 通过 GitHub Environment `release-promotion`（required reviewers）取得人工审批放行；审计使用 GitHub 原生审批记录、deployment 记录及审计日志，接受平台保留期限。不生成或要求 `approval-evidence-v1` 独立审批证据。
4. 对**同一候选镜像 digest** 添加正式 GHCR OCI image tag（如 `v0.1.0`）；不重建候选镜像、不改变 manifest。该步骤不创建 Git project tag。
5. 校验正式 OCI image tag 指向的 digest 与候选记录一致且未变化；确认不一致立即停止并禁止自动恢复。
6. 查询远程 Git tag `refs/tags/v0.1.0`：不存在时以 create-only 方式在候选 `identity.project.commit` 创建，已存在时解析复用，不重建/不移动；lightweight tag 直接解析，annotated tag 必须解引用到 commit，最终均比较解析后的项目 commit 与候选 `identity.project.commit`。不匹配则 fail-closed、禁止自动继续；API 暂时无法确认则停止，不得声明通过。通过后记录普通发布前 Git project tag 校验结果（非独立版本化 schema，不保存原始 HTTP response body），随 Release 发布前资产上传并受 checksums 覆盖。
7. 创建正式 GitHub Release：先创建 Draft（`tag_name` 关联 Git project tag 而非 GHCR OCI image tag）、上传发布前审计快照（含候选记录、普通发布前 Git project tag 校验结果与 checksums）并下载校验，再发布 Release（非 Draft、非 prerelease），验证不可变发布状态并再次通过远程 Git ref 解析 Release 关联 Git tag 最终 commit 等于候选 `identity.project.commit`。发布后复核结果作为普通 workflow run 审计记录保存，不写入已发布 Release，不另建最终 evidence bundle。仅创建 Draft 或上传资产不算正式发布完成；正式 Release 不得包含或事后补写审批证据、progress、recovery/completion 或最终状态记录。
8. 最后将 `latest` 指向同一候选 digest，并重新查询确认 `latest` raw manifest digest 与候选 digest 一致。
9. 删除 `publication-progress-v1`/`publication-progress-v2` 状态机、最终 `published` 候选记录、最终 evidence bundle、version authority ref/completion_id ref、`recovery-evidence-v1` 与 `promotion-completion-v1`；发布是否完成和后续重试依据 GitHub Release、Release 资产及校验、OCI Registry 实际 digest、GitHub Immutable Releases 状态和幂等查询/冲突处理判断。`build-input-manifest-v2.json` 仍为 `build-manifest.json` 的逐字节别名，内部身份字段不变。
10. 失败或暂时无法确认时必须停止并报告，不得声明成功；已确认 Release 身份、Git project tag 目标 commit（发布前或发布后验证）或资产不匹配且无法在不修改已发布 Release 的前提下修复时，禁止自动重试并转人工处理；已成功且幂等的远程操作校验一致后复用，不重复写入。
11. 不建立最终证据落盘重试或双 ref 登记；任何重试均查询平台实际状态，不得覆盖已发布 Release 资产、已有正式 tag，不得重新构建候选镜像或改变候选 digest。
12. 若缺少可验证候选、Environment 审批未放行、身份不一致或任何校验失败，必须 fail-closed 停止，不得回退为重新构建候选镜像或复用错误 tag。

## 7. 失败与回滚

1. 任何构建、测试、推送或发布步骤失败都必须停止后续阶段，且不得覆盖上一次正式版本或已有正式 tag。
2. 回滚以前一个正式版本的不可变 digest 与 tag 记录为准；仅将正式 tag / `latest` 重新指向已经记录并核对过的历史 digest；禁止重新构建镜像或推送新 digest 冒充历史版本；不修改候选/正式记录中的历史事实。
3. 部分推送/发布失败时，必须明确报告已推进的 tag、digest 与未完成步骤，不能宣称发布成功；失败与重试依据 GitHub Release 实际状态、Release 资产及校验、OCI Registry 实际 digest、Immutable Releases 状态和幂等查询/冲突处理。
4. 不得修改已发布不可变 Release 资产作为恢复手段；确认不可修复的 Release 身份、Git project tag 目标 commit 或资产不匹配时必须停止并转人工处理。暂时无法确认的操作结果不得声明成功；Git project tag 的创建、复用与发布前后远程 ref 解析校验结果作为普通审计记录保存（发布前随 Release 资产并由 checksums 覆盖，发布后保存在 workflow run 记录中），不定义独立版本化 schema、不保存原始 HTTP response body。
5. 删除 recovery/completion 证据、`completion_id`、version authority ref/completion_id ref 双 ref 与最终 evidence bundle；不得为恢复创建自定义证据链或最终化登记 ref。
6. 重试前查询平台实际状态：已存在的正确 tag、Release 或资产校验一致后幂等复用；不覆盖、不重复写入；冲突、身份不一致或无法确认时停止并报告。
7. 候选失败不删除历史测试镜像记录，但不得晋升；候选失败重试使用新的候选版本和记录，不覆盖既有记录。

## 8. 阶段 0 非目标与后续阶段映射

本文件只冻结契约。以下事项明确留待后续阶段并获得单独授权：

| 阶段 | 内容 | 对应审查问题 |
| --- | --- | --- |
| 阶段 1 | 独立提交现有 6 个测试文件；统一 test/release 构建验证逻辑；动态 Go 版本；补齐 release 门禁 | P1-1、P1-2、P2-1 |
| 阶段 2 | 项目版本权威来源；扩展 build manifest 与镜像身份；实现 `candidate-record-v1` 与 RC/Stable 隔离；旧 tag 防误触发 | P2-2、P2-3 |
| 阶段 3 | 上游稳定版自动跟随；已验证快照状态；跳过重复构建；仅生成候选，绝不自动发布 | 发布流程入口 B |
| 阶段 4 | 核对 D58 已有 VPS 证据并补缺口（不重复已通过测试）；同步 `upstream.lock` 与发布文档 | P1-3、P2-4、P2-5 |
| 阶段 5 | 生成 `0.1.0-rc.1` 候选；固定 digest；VPS 验证；人工审批；同 digest 晋升 `v0.1.0` | 0.1.0 发布 |

阶段 0 明确**不修改**：

- `.github/workflows/test-image.yml`、`.github/workflows/release-image.yml`
- `scripts/` 下任何脚本或 Go helper
- `Dockerfile`、`patches/`、`.build/`、`cache/`
- `upstream.lock`
- 任何测试文件或已存在但未提交的测试修改
