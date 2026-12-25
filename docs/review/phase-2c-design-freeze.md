# 阶段 2C 发布系统设计冻结（阶段 2C-0 / D60 简化修订）

- 日期：2026-12-20（原 2C-0 冻结）；2026-12-21（D60 简化修订）；2026-12-22（D61 上游版本选择修订）；2026-12-23（C2-2B 后续：Candidate main-only、Promote main-ancestry 与镜像仓库绑定）
- 状态：Accepted（原 2C-0 设计已冻结；D60/D61 及 2026-12-23 C2-2B 后续门禁已进入本地实现与契约测试收口：candidate-image.yml、promote-release.yml、candidate-record-v2、scripts/test-ci-release-workflow.sh；远程验收 O-3/O-6/O-8 与真实 Actions/GHCR/Immutable Release 仍 Pending，不得视为已验收）
- 范围：D59 发布顺序、简化后的 Candidate/Promote workflow 设计、GitHub Environment 审批、Release 资产与不可变发布、Git project tag 验证、同 digest retag、失败与重试语义、阶段 2C 实施边界与验收标准
- 关联：D59、D60、D61、`docs/review/release-system-freeze.md`、`docs/review/candidate-record-v1-design.md`、D40、D41、D51、`build-input-manifest-v2`、`image-identity-record-v2`
- 边界：本文件只冻结设计与平台要求；**不修改** Go 实现、GitHub Actions workflow、Dockerfile、shell 脚本、测试、GitHub App、Repository Settings、Rulesets、Environment 或任何远程状态
- 修订：2026-12-21 按 D60 删除独立审批证据、自定义 publication progress、recovery/completion 证据链、双 Git ref 唯一性协议与 Promote 通用编译禁令；删除相应预构建 helper 交付契约；Candidate Record 仅保留身份与验证结果
- 说明：本文件中的状态值只使用 `Accepted`、`Pending`、`Blocked`、`Superseded`。标记为 `Pending` 或 `Blocked` 的事项不得在阶段 2C 实施时被当作已经确认或已验证。

## 1. 目标、原则与边界

阶段 2C 的目标是把阶段 2A/2B 的版本身份、manifest、镜像身份和简化后的 Candidate Record 接入候选构建与正式晋升流程，优先复用 GitHub Actions、GitHub Environment、GitHub Immutable Releases、GitHub CLI 和 OCI Registry 原生能力。

核心原则：

1. Cloudflared First / Cache Best-Effort。
2. 发布流程 fail-closed；无法验证的步骤不得声明成功。
3. 构建一次，验证后晋升同一 digest。
4. 正式晋升不得重新构建候选镜像、替换候选产物或改变已批准候选 digest。
5. 人工审批门禁使用 GitHub Environment，审计使用 GitHub 原生审批记录及审计日志；不维护独立审批证据 schema。
6. 发布失败、重试与部分成功状态以平台实际状态为准：GitHub Release、Release 资产及校验结果、OCI Registry 实际 digest、GitHub Immutable Releases 状态，以及已有操作的幂等查询和冲突处理。
7. 恢复操作不得改变原始候选 digest，不得重新构建候选镜像，不得覆盖已发布正式版本或已有正式 tag。
8. 正式发布入口不得绕过 GitHub Environment 人工审批；自动触发不得写入 `latest`、正式项目 tag 或正式 GitHub Release。
9. Candidate Record 只描述候选制品身份和验证结果，不承担审批、发布进度、恢复、完成或最终化职责。
10. Promote workflow 可以执行必要的 Go 编译、辅助工具编译和发布前验证，但禁止重新构建候选镜像或改变候选制品身份。

已冻结成果不得借本轮修订推翻：

- 阶段 0：D59 发布系统契约（发布顺序保留为操作顺序；自定义 progress schema 已按 D60 删除）。
- 阶段 2A：`build-input-manifest-v2`、项目版本 `0.1.0`、上游 Cloudflared stable-only 原则、镜像身份 v2。
- 阶段 2B：`candidate-record-v1` 的候选身份与验证原则；审批、progress、promotion、recovery、completion 与双 ref 职责按 D60 删除。

## 2. 设计决策状态

| 编号 | 决策主题 | 状态 | 冻结内容 | 待验证/阻塞说明 |
| --- | --- | --- | --- | --- |
| 2C-D1 | 最终完成证据唯一性、`completion_id` 与双 ref | Superseded（D60） | 删除 `recovery-evidence-v1`、`promotion-completion-v1`、`completion_id` 及 version authority ref / completion_id ref 双 Git ref 唯一性协议；不再定义独立最终 evidence bundle 或最终化登记 ref。重试和状态判断改用 GitHub Release、Release 资产、OCI digest、Immutable Releases 实际状态及幂等查询/冲突处理 | 无设计阻塞；对应实现不得再按旧双 ref 协议推进 |
| 2C-D2 | GitHub Environment | Accepted | 固定 Environment 名称 `release-promotion`；正式晋升 workflow 必须引用；启用 Required reviewers；限制默认发布分支；允许单人审批，即 `aaro-n` 可审批自己触发的 Promote（`prevent_self_review=false`）；尽可能关闭管理员绕过；候选构建 workflow 不得使用该 Environment | 仓库默认分支从本地只读解析 `refs/remotes/origin/HEAD` 当前为 `main`；本地 `promote-release.yml` release job 已引用该 Environment 并由契约测试覆盖；GitHub 远程 Environment 实际配置/Required reviewers/Ruleset 仍未验证（Pending，P0-C 远程验收） |
| 2C-D3 | 正式 Release 资产与 Immutable Releases | Accepted | 正式 Release 只保存发布前可确定的审计快照，不包含审批证据、发布后状态、最终完成证明或恢复证据；启用 GitHub Immutable Releases；流程为创建 Draft → 上传资产 → 下载校验 → 发布 → 验证不可变状态 → 更新 `latest`；Draft 创建、资产上传不算正式 Release 完成；不向已发布 Release 回写最终状态。`build-input-manifest-v2.json` 保持为内部 `build-manifest.json` 的逐字节别名 | GitHub Immutable Releases 在当前仓库的可用性/计划支持及 Draft 行为仍待实施前确认（O-6，Pending） |
| 2C-D4 | 上游版本输入 | Superseded（D61） | 原允许可选 `upstream_version` 指定旧 stable；2026-12-22 由 D61 取代：Candidate/Test 均只使用 GitHub Releases API 验证为已正式发布的最新 stable `x.y.z`（排除 draft/prerelease/未发布 tag），删除 `upstream_version` 手动输入，禁止指定旧版本；固定同一 tag/commit 快照 | 已按 D61 删除 `upstream_version` 输入并实现 GitHub Release 发布状态校验；Promote 流程不变 |
| 2C-D5 | 独立审批证据 `approval-evidence-v1` | Superseded（D60） | 删除 `approval-evidence-v1` 独立审批证据 schema 与长期留存绑定；审批门禁使用 GitHub Environment；审计依据使用 GitHub 原生审批记录、deployment/audit 日志；接受平台现有保留期限，不建立额外长期归档机制 | 原 O-1 阻塞解除（Superseded）；不再要求独立绑定并长期保存候选 digest |
| 2C-D6 | 同 digest retag | Pending | 同 digest 不变与禁止重建候选镜像原则 Accepted；以候选 digest 为输入身份；不重新构建；不改变镜像 manifest；正式 tag 必须指向候选 digest；更新后重新查询候选 tag 与正式 tag，digest 不相等立即失败；多架构必须验证 OCI index digest | 优先验证 `crane tag`，备选 `skopeo copy --all --preserve-digests`；工具未在 GHCR 实测前不得冻结选型，列 O-3 为 Pending。现状：本地 `candidaterecord retag-formal` / `update-latest` 使用 `go-containerregistry` 原样复用 manifest/index descriptor 并通过 fake registry 测试；与冻结的 crane/skopeo 备选存在工具差异，真实 GHCR 行为仍待 O-3 验收确认 |
| 2C-D7 | Legacy workflow 移除 | Accepted（规则）；Done（2026-12-25 已删除） | 最终移除 `.github/workflows/release-image.yml` 的直接发布入口；新架构为 `test-image.yml`、`candidate-image.yml`、`promote-release.yml`；旧 workflow 不得通过 `push v*`、schedule 或其他入口直接发布正式镜像；新流程验收前旧入口不得绕过审批；新流程验收后删除旧文件并保留历史 runs；不得长期保留第二条正式发布通道 | 实施：`.github/workflows/release-image.yml` 已于 2026-12-25 删除；删除前最后一次 schedule run `51764858493` 证明其仍被触发（在 `verify.sh` 测试阶段失败，无写入）；历史 workflow runs 保留 |

## 3. D59 发布顺序与历史关系

1. 新发布流程的操作顺序保持：`formal_tag_created` → `formal_tag_digest_verified` → `release_created` → `latest_updated`。
2. 上述顺序表示外部操作必须遵循的先后关系；D60 已删除自定义 `publication-progress-v1`/`publication-progress-v2` 状态机及候选记录内 `publication` 字段。不得为表达该顺序新增 progress schema、进度文件或进度状态机。
3. 原始历史 D59 顺序及历史 `publication-progress-v1` 记录保持只读追溯，不得改写；不得把历史记录自动转换为新约定。
4. 新流程不再写入或要求 `publication-progress-v1`/`publication-progress-v2`。

## 4. 已删除的 publication progress 机制

以下机制按 D60 删除，不再作为现行契约：

- `publication-progress-v1` 与 `publication-progress-v2` schema、字段顺序、条件 `release`/`latest` 对象、步骤状态机及候选记录内 `publication` 字段。
- 步骤状态转换、`pending`/`completed`/`failed` 持久化进度快照及进度摘要规范化。
- 基于 progress 的 `approved -> published` / `approved -> failed` 状态转换设计。

现有代码、测试和历史记录保持不变，等待后续单独授权调整；本文件不重新定义 progress 替代 schema。

## 5. Candidate / Promote workflow 设计

### 5.1 最终 workflow 架构

| Workflow | 触发 | 权限 | 职责 | 禁止 |
| --- | --- | --- | --- | --- |
| `.github/workflows/test-image.yml` | 仅 `push`（main）、`pull_request`（仅验证，不发布）、`workflow_dispatch`（main 可发布 `:test`）；不配置 schedule | 顶层 `contents: read`；publish job 仅必要写权限 | 测试验证，仅推送 `:test` | 不写 `latest`、正式 tag、正式 Release；不因上游 Release 更新定时触发 |
| `.github/workflows/candidate-image.yml` | **仅 `workflow_dispatch`**；仅允许 `refs/heads/main`，workflow checkout commit 必须等于 `github.sha`，非 main 在构建/上传/推送前 fail-closed | 验证 job 只读；候选发布 job `contents: write`、`packages: write` | 固定上游快照、统一门禁、构建候选镜像、独立校验 project/image repository 映射、生成简化后的 Candidate Record 并固定到 Candidate Pre-release | 不写 `latest`、`v<project.version>`、正式 GitHub Release；不使用 `release-promotion` Environment |
| `.github/workflows/promote-release.yml` | **仅 `workflow_dispatch`**（`mode=promote|recover`） | 顶层只读；prepare 只读；正式变更 job `environment: release-promotion`，最小 `contents/packages/actions` 权限 | 验证候选、独立校验 project/image repository 映射与 main-ancestry、GitHub Environment 人工审批、同 digest 正式 tag、digest 校验、正式 Release 发布与验证、更新 `latest`、按平台实际状态幂等重试 | 不得重新构建候选镜像、改变候选 digest、覆盖已发布正式版本；不绕过 Environment 审批；main 历史不完整或 ancestry 不成立时 fail-closed |
| `.github/workflows/release-image.yml` | 最终删除/替换 | 不再保留 | 旧直接发布入口彻底移除 | 不允许旧 `push v*`、schedule 或其他入口继续直接发布正式镜像或 `latest` |

迁移要求：

1. 新 Candidate/Promote workflow 完整验收前，旧 legacy 入口必须先被禁止绕过审批（至少移除/禁用 push、schedule、direct latest 发布路径）。
2. 新流程验收后删除 `.github/workflows/release-image.yml`；保留 GitHub 历史 workflow runs。
3. 不允许长期保留第二条正式发布通道。
4. 所有官方稳定版输入必须固定，不在构建中途重新解析 tag/commit；候选构建不使用 `main`/`master` tip 替代 stable tag。
5. 候选 workflow 仅 `workflow_dispatch`；任何自动触发（push、PR、schedule、上游监视）不得创建正式发布或移动 `latest`。
6. Promote workflow 允许执行必要的 `go build`、`go run`、辅助工具编译和发布前验证；但不得通过编译重新生成候选镜像或替换已审批候选制品。
7. Candidate 仅允许从仓库 `main` 分支创建；dispatch 的 `github.ref` 必须为 `refs/heads/main`，workflow checkout commit 必须等于 `github.sha`。非 main、ref 缺失/异常或 commit 不匹配必须在任何构建、artifact 上传、OCI push、Candidate Record 创建或 Pre-release 创建前 fail-closed；不得通过输入覆盖 ref、commit 或上游 stable 版本。
8. Promote（含 recover）必须在 `release` job 内、Environment 审批后且第一个发布副作用之前，从 Candidate Record 读取 `identity.project.commit`，独立取得并验证执行 Promote 时的当前远程 `main` 完整历史，要求该 commit 是合法 commit 对象且为 `main` 的祖先（`git merge-base --is-ancestor`）。不得用当前 checkout SHA 代替记录 commit，也不得信任 Candidate 阶段曾经通过的 main 检查。完整 main 历史无法取得、浅克隆仍不完整、仓库不匹配、commit 无效/不存在、Git 命令异常或 ancestry 不成立时均 fail-closed；不得自动 cherry-pick、merge 或改写 `main`。
9. Candidate 与 Promote 必须各自独立校验 Candidate Record 的 `identity.project.repository` 与镜像仓库映射：仅允许 `ghcr.io/<owner>/<repo>`，其中 project repository 必须为完整 `owner/repo`（仅大小写规范化后完整匹配，owner 与 repository 不得拆分或省略）；错误 registry、错误 owner、错误 repository 或大小写变体均拒绝。不得仅凭 workflow 生成的 `IMAGE_NAME` 或信任 Candidate 阶段已经校验。
10. main ancestry 检查的验收语义仅覆盖检查时刻：Promote 在检查时获取当前远程 `main` 历史并与远程 ref 核对，证明的是该时刻的祖先关系；该检查不能单独保证检查通过后至正式发布完成期间 `main` 不被 force-push 或历史改写。普通 fast-forward 更新保持既有祖先关系；若要求整个发布窗口持续不可改写，必须由仓库分支保护/ruleset 禁止 `main` force-push 或重写，该项属于外部前提与远程证据，当前未验证并保持 Pending。

### 5.2 正式晋升标准步骤

1. **Prepare（只读）**
   - 从所选候选对应的同一个 Candidate Pre-release 下载候选资产。
   - 验证远程候选 `repo@sha256:<digest>` 存在、raw manifest digest/size/media type、labels 与镜像内嵌二进制匹配 manifest。
   - 使用简化后的 Candidate Record 校验候选身份、资产绑定和验证结果；候选资产、manifest、binary、image identity 任一不一致 fail-closed。
   - 独立校验 Record 中 `identity.project.repository` 与镜像仓库 `ghcr.io/<owner>/<repo>` 的完整映射；不一致 fail-closed。
   - 准备阶段不产生正式发布副作用。
2. **Environment 审批 job（`environment: release-promotion`，required reviewers）**
   - GitHub Environment 提供人工审批门禁；审批记录与保留期限按 GitHub 原生能力和现有期限，不生成独立审批证据文件。
   - 无法获得 Environment 审批放行时 fail-closed，不得进入正式发布。
   - 复核候选资产未漂移。
3. **正式发布 job（同受保护环境/权限边界）**
   - **main ancestry 独立门禁（发布副作用之前）**：从 Candidate Record 读取 `identity.project.commit`，独立取得执行 Promote/Recover 时的当前远程 `main` 完整历史，要求该 commit 是合法 commit 对象且为 `main` 的祖先；完整主线历史不可获取、浅克隆仍不完整、仓库不匹配、commit 无效/不存在、Git 异常或 ancestry 不成立时均 fail-closed。该检查独立于 Candidate 创建时的 main 限制，必须在正式 OCI tag、Git project tag、Release、`latest` 等任何发布副作用之前完成；不得自动 cherry-pick、merge 或修改 `main`。
   - **正式 OCI image tag**：确认镜像仓库与 `identity.project.repository` 的映射一致后，对同一候选 digest 添加正式 GHCR OCI image tag `<image repository>:v<project.version>`，不重建候选镜像；查询 raw manifest 确认解析 digest 与候选 digest 完全一致，不一致立即停止并禁止自动恢复。
   - **Git project tag（发布前验证）**：查询、创建或复用远程 `refs/tags/v<project.version>`，解析目标 commit 必须等于候选 `identity.project.commit`；不匹配 fail-closed，暂时 API 无法确认停止，不得移动、删除或重建 tag；验证结果作为普通审计记录，随发布前资产上传。
   - **正式 GitHub Release**：
     - 创建 Draft（不算正式 Release 完成）；`tag_name` 关联项目 Git tag `v<project.version>`，不是 GHCR OCI image tag。
     - 上传发布前审计快照并下载校验；不覆盖已存在资产。
     - 发布 Release（非 Draft、非 prerelease）。
     - 验证不可变发布状态，并再次通过远程 Git ref 解析 Release 关联的 Git project tag 最终 commit 等于候选 `identity.project.commit`；发布前后两次均通过才可继续。
   - **`latest`**：仅正式 Release 验证通过后，将 `<repo>:latest` 指向同一候选 digest；查询 `latest` raw manifest 确认 digest 完全一致。
4. **失败与重试**
   - 任何步骤失败都必须停止后续步骤；不得重新构建候选镜像、改变候选 digest、覆盖已发布 Release 资产或移动正式 tag 掩盖差异。
   - 失败后的判断以平台实际状态为准；已确认成功且幂等的远程操作不重复写入。
   - 非候选身份/权限类临时失败（API/网络/超时/认证等）停止并保持未完成；不得声明成功。
   - 已确认身份、digest、Git project tag commit 或 Release 资产不匹配且无法在不修改已发布 Release/正式 tag 的前提下修复时，禁止自动重试并转人工处理。

### 5.3 重试与部分成功（原恢复流程边界）

1. 不再生成或要求 `recovery-evidence-v1` 链、`promotion-completion-v1`、`completion_id` 或双 Git ref 登记。
2. 重试前必须查询平台实际状态：GitHub Release 是否存在及是否已发布、Release 资产及 checksum 校验结果、正式 OCI tag/latest 实际 digest、Immutable Releases 状态、远程 Git project tag 目标 commit。
3. 已成功的操作校验一致后幂等复用；已存在的正确 tag/Release/资产不得重复创建或覆盖；冲突、身份不一致或无法确认时必须停止并报告。
4. 发布中断时保持原候选 digest 与正式 tag 不变；不重新构建候选镜像，不更换 digest。
5. 候选构建或候选身份/验证失败重试必须创建新的候选版本和新的 Candidate Record，不得覆盖既有记录。
6. 若涉及已发布 Release，只能重新查询验证其关联 Git project tag 最终 commit 等平台事实；不得修改已发布 Release 资产。
7. 任何无法从平台实际状态确认的结果不得声明发布完成。

### 5.4 Promote Go helper 编译与预构建契约

原“Promote 禁止任何 Go 编译”的禁令及配套预构建 helper bundle/OCI label 交付契约按 D60 删除。Promote workflow 可按需要使用 `go build`、`go run`、辅助工具编译和发布前验证，但必须保持：

- 不得重新构建候选镜像来替代已验证候选镜像；
- 不得改变已经批准/验证的候选制品 digest；
- 正式发布只能引用已验证的确切候选制品；
- 正式 OCI image tag 必须指向预期候选 digest。

不再要求候选镜像 config label `io.cloudflared-cache.promote.helper.sha256`、`promote-helper-v1-*.tar` 资产或预构建 helper 交付机制。

## 6. GitHub 权限、Environment 与 Rulesets

### 6.1 GitHub App 与 workflow 权限边界

- 正式晋升 workflow 顶层只读，prepare 只读；正式变更 job 仅在受保护 Environment 下取得必要写权限。
- 不再为自定义证据 ref 登记配置专用 App 或额外 ref 写权限。
- 仍应遵循最小权限；GitHub token/App 的最终权限组合在实施阶段按平台实际能力确认并记录。
- 正式 tag、Release 与 `latest` 的写入只能由受 Environment 保护的正式发布 job 执行。

### 6.2 Environment 配置要求

| 配置 | 要求 | 状态 |
| --- | --- | --- |
| Environment 名称 | 固定 `release-promotion` | Accepted |
| Required reviewers | 必须启用；正式晋升 job 必须引用该 Environment | Accepted（配置动作在实施阶段执行，Pending） |
| 发布分支限制 | 限制为仓库默认发布分支；本地只读解析 `refs/remotes/origin/HEAD` 为 `main`，实施前须从 GitHub 仓库设置再次确认 | Accepted（默认分支确认 Pending） |
| 自我审批 | 允许单人审批：`aaro-n` 可审批自己触发的 Promote（设置 `prevent_self_review=false`） | Accepted |
| 管理员绕过 | 尽可能关闭管理员绕过保护规则 | Accepted（仓库权限/行为实测 Pending） |
| 候选 workflow | 不得使用 `release-promotion` Environment | Accepted |
| 审批放行 | 正式变更 job 只有在 GitHub Environment 审批放行后才能执行；不得以其他方式绕过 | Accepted |

### 6.3 审批门禁与原生审计

1. 人工审批门禁由 GitHub Environment required reviewers 提供；不生成或保存 `approval-evidence-v1`。
2. 审计依据使用 GitHub 原生审批记录、deployment/deployment status 记录与组织审计日志；接受 GitHub 现有保留期限，不建立额外长期归档机制。
3. 不再要求审批证据独立绑定并长期保存候选 digest。
4. 无法确认 Environment 已放行、候选资产漂移或校验失败时 fail-closed，不得正式发布。

### 6.4 Rulesets 与不可变 Release 配置要求

- 正式项目 tag `refs/tags/v<project.version>` 与正式 Release 的保护规则在实施阶段按 GitHub 实际能力确认，防止已发布正式 tag 被移动或删除。
- 启用 GitHub Immutable Releases（需验证当前仓库支持及设置生效）；测试 Draft → 上传 → 校验 → 发布 → 不可变验证流程。
- 不再为已删除的自定义 evidence ref 配置 Ruleset 或 App 权限。
- 不得在未验证 Ruleset/Immutable Release 行为的情况下宣称不可变性已得到服务端保证（O-6 Pending）。

## 7. 已删除的 `completion_id` 与最终证据登记机制

按 D60 删除以下机制，不再作为现行契约：

- `completion_id` 及 `refs/tags/release-evidence/<completion_id>`；
- version authority ref 与 completion_id ref 双 ref 创建顺序、部分成功重试和唯一性协议；
- `recovery-evidence-v1`、`promotion-completion-v1` 及对应最终 evidence bundle；
- 正常最终 evidence bundle、最终 `published` 候选记录写入、全 completed progress 持久化及最终化重试；
- 任何以 create-only Git ref 作为发布完成唯一性登记的机制。

发布结果与重试状态以 GitHub Release、Release 资产、OCI Registry、Immutable Releases 的实际状态及幂等查询为准。

## 8. 正式 Release 资产与发布流程

### 8.1 正式 Release 资产清单（发布前快照）

正式 Release 只保存发布前时点可确定的审计快照。资产固定为：

| 资产 | 条件 | 说明 |
| --- | --- | --- |
| `build-input-manifest-v2.json` | 必需 | 内部身份字段 `identity.manifest.file=build-manifest.json` 的发布资产别名；逐字节相同且 SHA-256 一致；Candidate Record 内部仍引用 `build-manifest.json`；下载校验必须核对别名摘要等于候选身份 manifest 摘要 |
| `candidate-record-v2.json` | 必需 | 候选身份与验证结果的发布前快照；用于核对候选身份、manifest/binary/image 绑定与验证结果；不包含审批、发布进度、恢复或完成状态 |
| Git project tag 发布前校验结果（普通审计记录，非独立版本化 schema） | 必需 | 在 Draft 创建前完成远程 `refs/tags/v<project.version>` 查询/创建/解析复核后记录；至少含 `repository`、完整 `tag_ref`、`expected_commit`、`resolved_commit`、`workflow_run_id`、校验时间与结果；`expected_commit=resolved_commit=候选 identity.project.commit` 才通过；annotated tag 必须解引用到 commit，lightweight tag 直接解析；不保存原始 HTTP response body；由 `checksums.sha256` 覆盖 |
| `checksums.sha256` | 必需 | 覆盖所有实际发布的资产文件名和字节内容，包括 `build-input-manifest-v2.json` 别名与普通发布前 Git project tag 校验结果文件 |

正式 Release 不包含：

- `approval-evidence-v1.json`；
- `publication-progress-v2.pre-release.json` 或任何 publication progress 文件；
- `recovery-evidence-v1`、`promotion-completion-v1`、最终 `published` 候选记录或最终 evidence bundle；
- 临时日志、runner 工作目录、缓存；
- 容器镜像本身（镜像保存在 GHCR）。

下载校验必须验证：`build-input-manifest-v2.json` 与内部 `build-manifest.json` 逐字节相同且 SHA-256 等于候选身份摘要；`candidate-record-v2.json` 与候选 Pre-release 及远程镜像身份一致；Git project tag 校验结果通过且绑定候选 commit；`checksums.sha256` 覆盖实际上传文件和字节内容。任一缺失、篡改或不一致 fail-closed。

### 8.2 推荐发布流程

1. 验证候选资产与 Candidate Record，确认候选 digest 与验证结果；准备阶段只读。
2. GitHub Environment `release-promotion` 人工审批放行。
3. 对同一候选 digest 创建正式 GHCR OCI image tag，解析并确认 digest 一致。
4. 查询/创建/复用远程 Git project tag `refs/tags/v<project.version>`，解析 commit 等于候选 `identity.project.commit`；记录普通发布前校验结果。
5. 创建 Draft Release（不算正式发布），上传发布前快照资产（不覆盖、不遗漏）。
6. 下载并校验全部资产、checksums、manifest 别名摘要与 Git tag 校验结果。
7. 发布 Release（非 Draft、非 prerelease），验证不可变发布状态，并再次解析 Release 关联 Git project tag 最终 commit 等于候选 commit；记录普通发布后复核结果。
8. 更新 `latest` 指向同一候选 digest，查询 raw manifest 确认 digest 一致。
9. 发布步骤失败时停止；重试前查询平台实际状态并幂等处理冲突（见第 5.3 节与第 11 节）。

### 8.3 发布前快照与平台实际状态

- 正式 Release 只保存发布前快照，不在发布后回写最终状态、进度或完成证明。
- 不建立独立最终 evidence bundle、最终 `published` 候选记录或双 ref 唯一性登记。
- 发布是否完成以及失败重试依据 GitHub Release、Release 资产及校验、OCI Registry 实际 digest、Immutable Releases 状态和远程 Git project tag 实际解析结果判断。
- 不得以修改已发布不可变 Release 资产作为恢复手段。

### 8.4 Git project tag 创建、复用与发布前后验证

Git project tag `refs/tags/v<project.version>` 与 GHCR OCI image tag 是两个独立对象：

| 对象 | 身份 | 作用 |
| --- | --- | --- |
| GHCR OCI image tag | OCI repository + image tag | 指向容器镜像 manifest digest |
| Git project tag | Git repository + `refs/tags/v<project.version>` | 指向项目源代码 commit |

规则：

1. 始终先查询 GitHub 远程 Git ref，不得假定存在或盲目创建；不使用本地 tag 列表或 tag 字符串作为验证证据。
2. 不存在时以 create-only 方式在候选 `identity.project.commit` 创建 lightweight tag（或创建后最终解引用到该 commit 的 annotated tag）；创建冲突时重新查询，不得更新、覆盖、删除或 force push。
3. 已存在时解析远程 ref 得到目标 commit；lightweight tag 直接指向 commit，annotated tag 必须解引用到 commit 对象，不得比较 annotated tag 对象 SHA。目标 commit 等于候选 `identity.project.commit` 时复用，不重建、不移动。
4. 解析 commit 不等于候选 commit 时 fail-closed，禁止自动重试，不得移动或删除 tag，不得改写 Release。
5. GitHub API 不可用、超时、认证失败或信息不足无法确认时停止，不得声称通过。
6. 发布前校验通过后记录普通审计结果（至少含 `repository`、完整 `tag_ref`、`expected_commit`、`resolved_commit`、`workflow_run_id`、校验时间与结果；`expected_commit=resolved_commit=候选 identity.project.commit`）；该结果随 Release 发布前资产上传并受 `checksums.sha256` 覆盖，不保存原始 HTTP response body，不定义独立版本化 schema。
7. Release 的 `tag_name` 关联 Git project tag，不是 GHCR OCI image tag；正式 Release 创建时必须解析并验证其关联 Git tag 的 commit 与候选 `identity.project.commit` 一致。
8. Release 发布并验证不可变状态后，再次通过 GitHub 远程 Git ref 解析 Release 关联 Git project tag 的最终 commit，确认等于候选 `identity.project.commit`；复核结果作为普通审计记录保存在 workflow run 记录中，不写入已发布 Release，不另建自定义最终证据 bundle。发布前后两次校验均通过才可继续更新 `latest`。
9. Git tag 已创建但 Release Draft 创建、资产上传或发布失败时，保留已创建 tag；重试前重新查询并解析现有 tag，正确则复用继续，错误 fail-closed，无法确认则停止，不得移动、删除或重建 tag；已存在 Draft 不得当作已发布 Release。

### 8.5 已删除的最终 evidence bundle 与双唯一性协议

原 §8.5 的最终 evidence bundle、单 commit/tree、version authority ref、completion_id ref、双唯一性约束、最终化重试和异常状态表按 D60 删除，不再属于现行契约。发布完成和重试不再要求构造证据 commit/tree 或创建任何证据 ref。

### 8.6 存储职责

| 存储位置 | 保存内容 | 约束 |
| --- | --- | --- |
| Candidate Pre-release | 候选身份与验证结果记录、候选阶段必要审计资料 | 作为候选验证资产保存；不得覆盖已有资产 |
| 正式 GitHub Release | 发布前快照：`build-input-manifest-v2.json`、`candidate-record-v2.json`、普通发布前 Git project tag 校验结果、`checksums.sha256` | 发布后不可修改；不包含审批证据、progress、recovery、completion 或最终状态记录 |
| 平台原生记录 | GitHub Release 状态、Release 资产及 checksums、deployment/Environment 审批记录与审计日志、workflow run 记录、OCI Registry 实际 digest、远程 Git tag 解析结果 | 作为实际状态与审计来源；不要求额外自定义证据载体 |

## 9. 同 digest retag 技术方案

原则（Accepted）：

- 本方案只处理 GHCR OCI image tag（正式 tag 与 `latest`），不创建 Git project tag；Git project tag `refs/tags/v<project.version>` 必须指向候选 `identity.project.commit`，由发布流程单独解析验证；
- 输入身份为候选记录中的 `repo@sha256:<digest>`；
- 禁止重新构建候选镜像；
- 不得改变镜像 manifest；
- 正式 tag 必须指向候选 digest；
- 更新正式 tag 后重新查询候选 tag 与正式 tag，digest 不相等立即 fail-closed；
- `latest` 更新同样必须验证 raw manifest digest；
- 多架构镜像必须验证 OCI image index digest，不得只验证其中一个子 manifest；
- 工具行为不得只凭文档断言，必须在 GHCR 实测。

优先验证 `crane tag`，备选 `skopeo copy --all --preserve-digests`。实施前置条件（Pending）：在真实 GHCR 上验证工具对单架构/多架构镜像的 manifest/index digest、tag 指向、重复执行、失败场景的行为；验证未通过前不得冻结具体工具选型，也不得将正式 tag/latest 晋升实现标记完成。测试必须包含本地 fake registry/工具模拟，以及至少一次真实 GHCR 只读/受控写入验证计划（执行另行授权）。

## 10. Legacy workflow 迁移与通道隔离

1. 最终架构固定为：`test-image.yml` + `candidate-image.yml` + `promote-release.yml`。
2. `.github/workflows/release-image.yml` 的 `push v*`、schedule、`workflow_dispatch` 直接发布 `latest`/legacy Release 路径最终必须移除。
3. 新流程验收前，旧入口不得成为绕过审批的第二条正式发布通道；实施阶段先禁用/阻断旧入口，再验收新流程，最后删除旧文件并保留历史 workflow runs。
4. 候选 workflow 仅 `workflow_dispatch`；正式晋升仅 `workflow_dispatch`；自动触发不得写正式通道。
5. 旧 `v<upstream>-cache.<rev>` tag 不得触发新候选或正式晋升流程。
6. `:test`、候选 tag、正式 tag/latest 三通道权限与写入路径隔离；共享构建逻辑但不得共享正式写权限。

## 11. 失败与重试语义

| 失败位置 | 状态与行为 |
| --- | --- |
| 创建正式 OCI image tag 失败 | 不得继续后续发布步骤；不得写 `published` 或声明成功；按平台实际状态幂等重试或人工处理 |
| 正式 OCI image tag 解析 digest 与候选 digest 不一致 | 立即停止并禁止自动恢复；人工处理；不得移动正式 tag 掩盖差异 |
| 正式 tag 查询/认证暂时失败 | 停止并保持未完成；不得声明成功；可按同一 digest/tag 幂等重试 |
| Git project tag 目标 commit（发布前或发布后验证）与候选 `identity.project.commit` 确认不匹配 | fail-closed；禁止自动继续发布或更新 `latest`；人工处理；不得移动或删除 tag；不得修改已发布 Release |
| Git project tag 解析暂时 API 不可用/无法确认 | 停止；不得声明验证通过；不得创建/发布正式 Release 或推进至 `latest` |
| 发布前/发布后 Git project tag 校验结果缺失、损坏、内容不一致或未通过 | fail-closed；不得声明验证通过；不得自动重建/移动 tag 或改写已发布 Release |
| Draft Release 创建/上传/下载校验失败或 Draft 未发布 | 不得视为正式 Release 完成；不得更新 `latest`；重试前查询平台实际状态并幂等处理；暂时无法确认保持未完成 |
| Release 已发布但不可变状态/资产复核失败 | fail-closed；不得覆盖已发布 Release 资产；不得更新 `latest`；暂时 API 不可用可稍后重新验证；确认不匹配且无法在不修改 Release 前提下修复时停止并人工处理 |
| Release 已发布且身份/Git tag commit/资产验证通过，但后续独立步骤失败 | 按平台实际状态记录；允许在不修改已发布 Release 的前提下幂等重试未完成步骤 |
| Release 已发布，更新 `latest` 失败 | 保留已发布 Release；`latest` 未完成；重试只能将 `latest` 指向已验证的正式 digest，不得重新构建或改变候选 digest |
| 审批未通过、候选身份/资产漂移 | fail-closed；不得继续正式发布；记录失败；不得覆盖历史记录 |
| 恢复/重试中无法确认平台状态 | 停止并报告；不得声称完成；不得覆盖、移动或删除已存在正式对象 |

通用规则：

- 任何步骤失败都必须停止后续步骤；不得把未完成或 Draft 伪装成完成。
- 暂时无法确认（API/网络/认证/信息不足）不得写成成功；按平台状态稍后幂等复核。
- 不得重新构建候选镜像、改变候选 digest、覆盖已发布 Release 资产、已有正式 tag；不得删除或移动已有正式 tag。
- 正式发布判断必须来自完整验证和 Candidate Record 交叉校验，不得仅凭 workflow 命令退出码或调用方声明。
- 重试依赖平台实际状态和幂等操作，不依赖自定义恢复证据、completion 或双 ref 登记。
- Promote 可以编译辅助工具/验证程序，但不得用编译产物替代已批准候选镜像或改变正式发布 digest。

## 12. 阶段 2C 实施边界与顺序

- 阶段 2C-A、2C-B、2C-C 已收口成果保持不变。
- 阶段 2C-D：本地 Candidate / Promote workflow（`candidate-image.yml`、`promote-release.yml`）与 `candidate-record-v2` 已实现并通过本地离线契约测试；GitHub Environment 远程配置、真实 Actions/GHCR/Immutable Release 验收仍 Pending（O-3/O-6，需另行授权 P0-C 远程验收）。
- 阶段 2C-E：本地 Workflow Contract Tests 已补齐（`scripts/test-ci-release-workflow.sh`，由 `verify.sh` 执行）；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除，历史 runs 保留（O-8 已完成；删除前最后 schedule run `51764858493` 失败且未写入）。
- 每一步均需单独获得实施授权；本文件不授权 Git/远程写操作，不将本地测试 PASS 写成远程验收 PASS。

## 13. 阶段 2C 验收标准

### 13.1 Candidate Record、严格校验与资产绑定

- [ ] Candidate Record 只包含候选身份、构建/验证结果与必要派生摘要；不包含审批、progress、promotion、recovery、completion 或双 ref 字段。
- [ ] 严格 JSON 校验覆盖重复键、大小写别名、未知字段、`null`、尾随数据。
- [ ] 项目版本/commit、候选版本、上游 stable tag/commit、Go 版本、manifest 文件身份/SHA-256、binary 文件身份/SHA-256/size、OCI reference/digest/config digest 任一不一致均拒绝。
- [ ] 镜像身份必须来自通过 `imageidentity` 验证的 `image-identity-record-v2`；拒绝可变 tag 作为身份引用。
- [ ] Candidate 与 Promote 两阶段都必须独立验证 `identity.project.repository` 与镜像仓库 `ghcr.io/<owner>/<repo>` 完整映射（owner/repository 完整匹配、大小写规范化），错误 registry/owner/repo/大小写变体均拒绝。
- [ ] 候选记录写入 no-clobber；目标已存在即失败；不得改写既有候选记录。
- [ ] 新 schema 版本与历史兼容转换方案在获得单独授权前不得由实现自行决定。

### 13.2 审批、Environment 与权限

- [ ] `release-promotion` Environment 配置 required reviewers、默认发布分支限制、允许单人审批（`prevent_self_review=false`）、尽量减少管理员绕过。
- [ ] 正式变更 job 引用该 Environment；候选构建 workflow 不使用该 Environment。
- [ ] 人工审批门禁由 GitHub Environment 提供；不生成、不要求 `approval-evidence-v1` 或长期审批证据归档。
- [ ] 审计依据为 GitHub 原生审批/deployment/审计日志，接受平台现有保留期限。
- [ ] 正式发布及 tag/Release/`latest` 写入仅在受 Environment 保护的正式 job 中执行；权限最小化。

### 13.3 正式发布顺序、Release 与 retag

- [ ] 发布操作遵循：正式 OCI tag → digest 校验 → 正式 Release 发布并验证 → `latest` 更新校验。
- [ ] 正式 OCI image tag 创建后校验 raw manifest digest 与候选 digest 完全一致；确认不一致立即停止且禁止自动恢复。
- [ ] Promote/Recover 在第一个正式发布副作用之前，独立验证 Candidate Record 的 `identity.project.commit` 属于当前远程 `main` 的完整历史；main 历史不可取得、浅克隆仍不完整、commit 无效/不存在或非祖先均 fail-closed，不得自动修改/合并/重写 main。
- [ ] 同 digest retag 不重建、不改变 manifest；候选 tag 与正式 tag digest 复核相等；多架构验证 OCI index digest；GHCR 实测结果记录在案（O-3 未完成前不得宣称已验证）。
- [ ] 正式 Release 必须先校验 Git project tag `refs/tags/v<project.version>` 目标 commit 等于候选 `identity.project.commit`，再创建 Draft、上传资产、下载校验、发布、验证不可变状态；Draft 创建/上传不算正式发布完成。
- [ ] 正式 Release 资产仅为发布前快照（`build-input-manifest-v2.json`、`candidate-record-v2.json`、普通发布前 Git project tag 校验结果、`checksums.sha256`）；不包含审批证据、progress、recovery、completion 或最终状态记录。
- [ ] `build-input-manifest-v2.json` 与内部 `build-manifest.json` 逐字节相同、SHA-256 一致；checksums 覆盖实际别名与普通审计文件。
- [ ] 发布后再次通过远程 Git ref 解析 Release 关联 Git project tag 最终 commit 等于候选 commit；复核结果作为普通 workflow run 审计记录，不写入已发布 Release，不另建最终 evidence bundle。
- [ ] `latest` 仅在正式 Release 验证通过后更新，并重新查询 raw manifest digest 与候选 digest 一致。
- [ ] Release 已发布但不可变状态/资产复核失败时不得更新 `latest`；无法在不修改 Release 前提下修复时停止并人工处理。

### 13.4 失败、重试与平台实际状态

- [ ] 失败与重试依据 GitHub Release 实际状态、Release 资产及校验、OCI Registry 实际 digest、Immutable Releases 状态及幂等查询/冲突处理。
- [ ] 不存在 `recovery-evidence-v1`、`promotion-completion-v1`、`completion_id`、version authority ref/completion_id ref 双 ref 或最终 evidence bundle 的生成、校验与登记路径。
- [ ] 重试不重复创建/覆盖已正确存在的 tag、Release 或资产；冲突、身份不一致或无法确认时停止并报告。
- [ ] 失败不重新构建候选镜像、不改变候选 digest、不移动/删除已有正式 tag、不覆盖不可变 Release 资产。
- [ ] Git project tag 已创建但 Release 未完成时，重试先查询现有 tag，正确复用、错误 fail-closed、无法确认停止。
- [ ] Promote 可以执行必要的 Go 编译、辅助工具编译和发布前验证；测试覆盖不得重建候选镜像或改变发布 digest。

### 13.5 Workflow、legacy 与测试门禁

- [ ] `candidate-image.yml` 仅 `workflow_dispatch`，仅允许 `refs/heads/main` 且 checkout commit 等于 `github.sha`；不含 push/PR/schedule；非 main 在构建/发布副作用前 fail-closed；不触碰 `latest`/正式 tag/正式 Release；候选版本/Pre-release/资产重复即失败且不覆盖。
- [ ] `promote-release.yml` 仅 `workflow_dispatch`；prepare 只读；正式 job 受 Environment 保护且最小权限；发布副作用前独立验证 main ancestry 与 repository 映射；不重新构建候选镜像或改变候选 digest。
- [ ] 不再要求预构建 helper bundle、`promote-helper-v1-*.tar` 资产或 `io.cloudflared-cache.promote.helper.sha256` label。
- [ ] `test-image.yml` 仅推送 `:test`；三通道隔离测试通过。
- [x] 旧 `release-image.yml` 的 `push v*`、schedule、direct latest/legacy Release 路径被阻断并最终删除；旧 tag 防误触发测试通过；历史 workflow runs 保留。（现状：2026-12-25 已删除 `.github/workflows/release-image.yml`；历史 workflow runs 保留；删除前最后 schedule run `51764858493` 因测试环境隔离缺陷失败且无写入）
- [ ] 更新并新增 CI helper/workflow 合约测试：trigger、permission、Environment、无候选重建、同 digest retag、no-clobber、Release 资产与 checksums、Git project tag 校验、平台状态幂等重试、legacy 阻断。
- [ ] 所有本地门禁：`gofmt`、`go vet`、定向 `go test -race`、`scripts/check-decisions.sh`、file size、`test-ci-scripts.sh`、`test-ci-build-flow.sh`、完整 `scripts/verify.sh 2026.12.2`、`git diff --check` 通过；远程 None/受控验证按单独授权执行。

## 14. 未解决问题与阻塞范围

| 编号 | 问题 | 状态 | 阻塞范围 | 后续动作 |
| --- | --- | --- | --- | --- |
| O-1 | 原 GitHub 权威审批证据 API 与字段映射 | Superseded（D60） | 不阻塞；独立审批证据已删除 | 使用 GitHub Environment 与原生审计记录；接受平台保留期限 |
| O-2 | 原 version authority/completion_id 双 ref 命名与 create-only 并发唯一性 | Superseded（D60） | 不阻塞；双 ref 协议已删除 | 不再实现证据 ref 登记；普通正式 tag/Release 保护在实施阶段按需验证 |
| O-3 | `crane tag` / 备选 `skopeo copy --all --preserve-digests` 在 GHCR 的实际 digest 行为 | Pending | 阻塞正式 tag/`latest` 同 digest retag 实现与正式晋升验收；不阻塞候选构建和本地 fake registry 测试 | 在受控 GHCR 环境实测单/多架构 index digest；记录结果并冻结工具 |
| O-4 | 正式 Release 资产布局与不可变发布状态处理 | Accepted | 无设计阻塞；实施时仍受 O-3/O-6 约束 | Release 只保存发布前快照，发布后不回写；发布状态与重试依据平台实际状态 |
| O-5 | `build-input-manifest-v2.json` 与内部 `build-manifest.json` 文件名映射 | Accepted | 无设计阻塞；内部身份字段不变，Release 资产别名逐字节/SHA-256 校验 | 保留 `identity.manifest.file=build-manifest.json`；`build-input-manifest-v2.json` 作为发布资产别名，checksums 覆盖实际别名 |
| O-6 | GitHub Immutable Releases 在当前仓库的可用性/计划支持及 Draft 资产行为 | Pending | 阻塞正式 Release 流程启用不可变配置；不阻塞本地工具设计 | 在仓库设置/受控测试中确认支持情况；若不支持，须另行记录替代不可变保证与决策 |
| O-7 | 原 `publication-progress-v2` Go 实现与 v1 版本分派 | Superseded（D60） | 不阻塞；progress 机制已删除 | 现有实现保持不变，后续授权时清理已删除机制；不得新增 progress schema |
| O-8 | `release-image.yml` legacy 入口绕过审批阻断与最终删除 | Accepted（规则）；Done（2026-12-25 已删除） | 未阻断前不得让任何正式发布路径绕过审批；新流程验收后才删除文件 | 实施：2026-12-25 已删除 `.github/workflows/release-image.yml` 并保留历史 runs；删除前最后 schedule run `51764858493` 失败且无写入；当前唯一活跃发布工作流为 `pipeline.yml` |

### 14.1 与历史记录及既有实现的关系

- D59 的发布顺序继续作为操作顺序；历史 `publication-progress-v1` 及旧设计记录仅保留历史追溯，不自动转换、不再用于新流程。
- 既有 2C-A/B/C 实现和测试不因本文件修订自动改变；需要适配 D60 删除机制的范围，待后续单独盘点与授权。
- 上述 `Pending` 项不影响本轮仅完成文档修订；相应实施必须等待单独授权及前置验证完成。
