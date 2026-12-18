# ACC-2B-3 验收记录（Accepted，独立复审通过）

## 1. 标题与文档状态

- 文档范围：ACC-2B-3（二进制、Build Input Manifest、OCI labels、镜像 digest 身份绑定）。
- 当前状态：**Accepted（2026-12-17 独立只读复审通过；P0-1、P1-1 至 P1-5 全部关闭）。**
- 验收结论覆盖代码实现、测试与本地/静态验证；真实 GitHub Actions、Registry、真实镜像构建/推送/发布与 Release 仍未执行，不因 Accepted 而视为已验证。
- 本记录不替代真实 GitHub Actions 运行日志、真实镜像构建/推送/发布记录；本轮独立复审结论已依据提交的源码、测试与本地验证输出记录。
- 后续阶段 ACC-2B-4、ACC-2C、ACC-2D 未启动；既有 Accepted 决策与证据登记未修改。

## 2. 验收范围和原则

- 身份链：`build-input-manifest-v1` 文件字节 SHA-256 → 二进制 SHA-256 → OCI image config labels → Registry 原始 manifest 字节摘要/config digest → `image-identity-record-v1` → 发布资产。
- 保持 `build-input-manifest-v1` schema 与 `scripts/buildmanifest/main.go` 不变。
- 保持现有 9 个 OCI labels 语义不变；新增两个身份 labels。
- 继续使用 `linux/amd64`；不实施 SBOM、cosign、SLSA provenance 或多架构。
- 不提交、不推送、不发布真实镜像或 GitHub Release、不清理工作区、不执行 `git add`。

## 3. 实现内容

### 3.1 新增工具与编排

- `scripts/imageidentity/main.go`（stdlib-only）：
  - 严格按 `build-input-manifest-v1` 完整字段映射解析最终 manifest，`manifest_state` 必须为 `final`；
  - 未知字段、缺失/错误类型、不支持版本、非法 digest/tag/label 等全部 fail-closed；
  - 四类 JSON 输入（build manifest、labels、raw manifest、identity record）统一拒绝重复 key（任意层级），并对结构化输入拒绝大小写别名/未知字段，避免 `MediaType` 等变体绕过严格字段名；
  - `build-env`：从已验 manifest 派生构建参数；
  - `expected-labels`：单点生成全部 11 个期望 OCI labels；
  - `verify-image`：校验实际 labels 与期望一致（允许继承的额外 label）、config digest 格式；
  - `verify-binary`：校验二进制 SHA-256/大小及可选文件名；
  - `verify-raw-manifest`：读取 Registry 原始 manifest 文件字节，要求顶层存在精确字段名 `mediaType` 且类型为字符串并属于允许集合（仅单平台 OCI image manifest v1 / Docker schema2 manifest，拒绝 index/list 与未知类型），计算原始字节 SHA-256 与字节长度并分别与 push 候选 digest、size 比较，输出 media type；原 `verify-descriptor` 正向路径已移除（调用时返回明确替代错误）；
  - `record` / `verify-record`：生成并校验 `image-identity-record-v1`，明确区分 `image.digest`（Registry manifest/index digest）、`image.config_digest`（OCI config digest）与 `binary.sha256`；生成前按字典序排序 tags，验证要求 tags 严格升序并拒绝重复；
  - `verify-bundle`：校验 bundle 文件一致性及 `SHA256SUMS` 精确覆盖 `build-manifest.json`、`image-identity.json`、二进制文件；拒绝缺失、额外、重复、自引用条目。
- `scripts/image-identity.sh`：两个 workflow 共享的镜像身份编排；校验 tag/共享仓库 → 预推送本地样式校验 → 逐 tag push 并从实际 push 输出解析候选 digest 与 size（不一致即失败） → 对每个 tag 独立执行 `docker buildx imagetools inspect --raw "$tag" > "$raw"`，stdout 直接重定向保留原始字节（不经 shell 变量或格式化），由 `verify-raw-manifest` 基于同一份原始字节校验 media type、digest 与 size，并校验各 tag media type 一致 → 按 `repo@sha256:...` 回拉并重新校验 labels、内嵌二进制与 config digest → 生成并校验 identity record；`publish-release` 在 GitHub Release 上传前校验 bundle，上传/创建后下载资产再次校验。

### 3.2 OCI labels

保留原有 9 个 labels 语义，新增：

- `io.cloudflared-cache.binary.sha256`：等于 `manifest.output.sha256`；
- `io.cloudflared-cache.build.manifest.sha256`：等于最终 `build-manifest.json` 文件字节 SHA-256。

两个值必须由 `imageidentity` 从 manifest 派生并由共享脚本校验，workflow 不允许手写独立期望值。

### 3.3 镜像身份记录 `image-identity-record-v1`

记录字段：

- `record_version`、`generated_at`、`run_id`、`build_id`；
- `manifest`（`file`、`version`、`sha256`）；
- `project`（`repository`、`commit`、`source`）；
- `upstream`（`tag`、`commit`）；
- `base_image`（`reference`、`digest`、`platform`）；
- `binary`（`file`、`sha256`、`size`）；
- `image`（`platform`、`tags`、`digest`、`reference`、`config_digest`、`media_type`、已校验的 `labels`）。

该记录在 Registry 推送完成后生成并保存在 manifest 之外，避免自引用；不修改 manifest。

### 3.4 Workflow 接入

- `.github/workflows/test-image.yml`（本轮未修改）：
  - verify job 校验 manifest 后导出 `manifest_sha256`、`binary_sha256`、`base_image` job outputs；artifact 仅上传二进制与 manifest；
  - publish job 下载后与 job outputs 及 manifest 交叉校验，使用本地 `docker buildx build --platform linux/amd64 --load`，调用共享脚本完成预验证、push、digest 回拉校验与记录生成，并校验/上传 `test-image-identity` bundle。
- `.github/workflows/release-image.yml`：
  - **P1-4（选项 B 两级门禁）**：`push` 在 `git ls-remote` 之前用共享 `parse-release-tag` 校验 `REF_NAME` 完整 release tag；`schedule` / `workflow_dispatch` 先执行 `Validate trigger revision inputs before upstream query`，在任何 upstream 查询前用同一 parser 校验触发输入 revision（空输入回退 `GITHUB_RUN_NUMBER`；合成 `v0.0.0-cache.<rev>` 仅隔离校验 revision，不写入 outputs、不用于发布）；`detect-upstream.sh` 查询时清空子进程 `GITHUB_OUTPUT`；查询返回后立即构造最终 `RELEASE_TAG` 并用同一 parser 完整校验、核对 upstream，全部成功后才写入 `tag`/`commit`/`release_tag` outputs；`Decide whether to build` 只消费已校验输出（schedule 的 `docker login`/`pull` 在其后），build job 通过 `needs: check` 仅在 check 成功后执行 assemble、Docker 构建/推送与 Release，任一校验失败均 fail-closed；
  - `parse-release-tag` 为单一权威实现：要求 `v<upstream>-cache.<rev>` 规范形式，upstream 仅允许字母数字开头及 `[A-Za-z0-9._+-]` 内部字符、拒绝 `..`、重复 `-cache.` 与尾部 `._+-`、长度 ≤64；revision 为正十进制数字、无前导零、长度 ≤64；总长度 ≤128；重建字符串必须与输入逐字一致；
  - `assemble.sh` 调用前传入 `EXPECTED_UPSTREAM_COMMIT` 与 `REQUIRE_EXPECTED_UPSTREAM_COMMIT=1`（已核对 `scripts/assemble.sh` 现有契约支持）；
  - build job 增加 `ghcr-release-push` 并发组（`cancel-in-progress: false`）；
  - 本地 buildx 加载镜像，验证二进制、labels、内嵌二进制、push digest/size、原始 manifest 校验、回拉 config digest 与所有目标 tag（release tag 与 `latest`）指向同一 digest 后生成 identity record；
  - `SHA256SUMS` 覆盖二进制、`build-manifest.json`、`image-identity.json`；上传前校验 bundle；push 事件下由 `publish-release` 创建/更新 GitHub Release 并在下载后再次校验资产。

### 3.5 P0/P1 修复对应关系

| 编号 | 修复内容 | 对应实现/测试 |
| --- | --- | --- |
| P0-1 | Registry descriptor 契约不匹配 | 逐 tag `imagetools inspect --raw` 直接重定向到文件；`verify-raw-manifest` 基于原始字节校验 mediaType/digest/size；与 push 候选 digest、size 比较；拒绝 index/list/未知类型；真实 Buildx CLI fixture 与人工负向 fixture 分离 |
| P1-1 | 重复 JSON key 与大小写别名 | manifest、labels、raw manifest、record 统一重复 key 扫描（含嵌套）；结构化输入精确字段名校验；测试覆盖重复 key、嵌套重复、`Manifest_State`/`Record_Version`/`MediaType` 等别名 |
| P1-2 | record tags 确定性 | `record` 写入前排序；`validateRecord` 要求严格升序并拒绝重复；测试覆盖反序输入排序结果与未排序 record 拒绝 |
| P1-3 | 真实 CLI fixture | 测试文件区分真实 CLI 样本与人工构造样本，样本注释记录命令、工具版本、采集时间、来源与 digest |
| P1-4 | Release tag 两级校验门禁 | `parse-release-tag` 单一实现且格式规则不变；push 查询前完整校验；schedule/workflow_dispatch 查询前校验 revision、查询后立即完整校验最终 tag；失败不进入 assemble/Docker/Release；合法/非法/越界/非规范及真实 detect/parse 调用链测试 |
| P1-5 | 可重现性测试强度 | 两次 `build-env` 派生 labels 用 `reflect.DeepEqual` 比较完整 map，并比较两次 CLI `expected-labels` 输出字节及反序列化结果 |

### 3.6 身份链与信任边界（G11–G15）

- **G11 digest 类型区分**：严格区分 Registry image manifest/index digest（`image.digest`）、OCI config digest（`image.config_digest`）、二进制 SHA-256；单平台镜像仍校验 Registry media type，拒绝 index/list（不确定时不予接受）。
- **G12 Registry digest 权威来源**：候选 digest 与 size 来自 `docker push` 实际输出；对每个 tag 独立查询 Registry 原始 manifest 字节并计算 SHA-256/字节长度，与候选 digest/size 及允许的 media type 比较；按 `repo@sha256:...` 拉取后重新校验 labels、内嵌二进制与 config digest；不再依赖本地 `RepoDigests[0]` 作为唯一来源；可变 tag 不作为身份证据。
- **G13 身份记录可信边界**：`image-identity.json` 是同一 CI 流程观察到的一致性关联记录，**不是数字签名**；不独立证明 CI runner 未被攻陷、Registry 之外的构建来源、或替代 cosign/SLSA/SBOM。读取者仍需信任 CI 平台与 Registry；记录只在提供完整 bundle 时校验。
- **G14 并发与部分失败**：release build job 串行化；共享脚本在已部分推送、push 输出缺 digest/size、原始 manifest 查询/校验失败、回拉校验失败、记录生成失败时均输出已推送 tag 与候选 digest 状态，不生成记录；`publish-release` 在 GitHub Release 创建/上传失败时明确报告“镜像已推送并验证、release 状态不完整”；post-download 校验失败时明确报告 release 已创建/更新但下载资产校验失败。
- **G15 发布资产完整性**：`SHA256SUMS` 仅覆盖 `cloudflared-linux-amd64`、`build-manifest.json`、`image-identity.json`，不包含自身；上传前与下载后均由 `verify-bundle` 校验精确覆盖与哈希。
- **基础镜像血缘边界**：OCI labels 只证明镜像声明了什么，不能密码学证明基础镜像真实参与了构建；本阶段通过 manifest 记录 immutable base reference、Dockerfile 使用该 reference、workflow 显式传入同值、构建前校验格式与 digest、identity record 记录对应关系；不声称独立的密码学供应链证明。
- **基础镜像引用契约（P2 边界）**：当前 `imageidentity` 与共享脚本按 `repo@sha256:<digest>` 形式支持 digest-pinned base image reference（正式 workflow 从 `docker inspect` 的 `RepoDigests[0]` 取得）；不承诺兼容 `repo:tag@sha256:<digest>`。当前仓库引用校验面向 `ghcr.io` 形式的无端口引用，不支持 registry port，作为本阶段明确契约限制保留。
- **可重现性边界**：`generated_at`、`built_at` 与 ldflags 中的 `main.BuildTime` 使跨次构建的 manifest 字节与二进制不保证逐位相同；manifest 身份绑定当次构建文件字节，输入摘要确定性不等同于逐位可重现构建。

### 3.7 真实 CLI 样本与人工样本的证据分类

真实 CLI 样本来源（只读采集，不涉及 push）：

- 样本内容：`cloudflare/cloudflared` 的 `linux/amd64` 子 manifest 原始字节，3829 字节，SHA-256 等于 `sha256:a6be94f4f1c8099e26560097c16155037e23764ac60c1bfb1274a1bf3a01a096`，`mediaType` 为 `application/vnd.docker.distribution.manifest.v2+json`，末尾无换行。
- 采集命令：`docker buildx imagetools inspect --raw cloudflare/cloudflared@sha256:a6be94f4f1c8099e26560097c16155037e23764ac60c1bfb1274a1bf3a01a096`。
- 工具版本：Docker client `26.1.5+dfsg1`，buildx `0.13.1+ds1`。
- 采集时间：`2026-12-17T04:40:01Z`。
- 多架构说明：基础镜像 tag 的 digest 指向 manifest list；本阶段校验器拒绝 index/list，因此真实样本取 `linux/amd64` 子 manifest 的原始字节。该样本仅证明当前 Buildx `--raw` 输出格式与校验器契约兼容；人工构造 fixture 仅用于解析器负向/边界测试；两者都不能替代真实 Registry、GitHub Actions 或 Release 验证。

## 4. 本地验证结果

以下均为本轮实际执行的本地命令与结果；未运行真实 Docker daemon 推送、Registry 查询、GitHub Actions 或 GitHub Release。

| 检查 | 命令 | 结果 |
| --- | --- | --- |
| Go 单元测试 | `GOTOOLCHAIN=go1.27.4 go test -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go` | 通过 |
| Go race | `GOTOOLCHAIN=go1.27.4 go test -race -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go` | 通过 |
| Go vet | `GOTOOLCHAIN=go1.27.4 go vet scripts/imageidentity/main.go scripts/imageidentity/main_test.go` | 通过 |
| gofmt | `gofmt -l scripts/imageidentity` | 无输出 |
| Shell 语法 | `sh -n scripts/image-identity.sh scripts/test-ci-scripts.sh` | 通过 |
| CI helper + fake docker/gh 集成测试 | `GOTOOLCHAIN=go1.27.4 sh ./scripts/test-ci-scripts.sh` | 39 项 `ok`，0 项 `not ok`（含 image-identity 成功/失败/部分推送/覆盖/发布资产校验、raw manifest 契约、release tag 两级门禁与下游步骤链 fail-closed 模拟测试） |
| Workflow YAML 解析 | `node` + `js-yaml` 解析 `test-image.yml`、`release-image.yml` | 通过 |
| 文件规模门禁 | `go run scripts/filesize/main.go` | 无 FAIL；`imageidentity/main.go` 800 行、`imageidentity/main_test.go` 858 行、`scripts/test-ci-scripts.sh` 800 行、`scripts/image-identity.sh` 406 行、`.github/workflows/release-image.yml` 429 行均在门禁内 |
| Diff 空白检查 | `git diff --check -- .github/workflows/release-image.yml scripts/test-ci-scripts.sh` | 通过 |

### 4.1 测试覆盖摘要

- manifest：完整字段 fixture 接受；未知字段、缺失字段、错误类型、错误版本/状态、各字段非法值拒绝；顶层/嵌套重复 key 与大小写别名拒绝。
- labels：11 个必需 label 逐项缺失/篡改均拒绝；额外继承 label 允许；非法 JSON、非法 config digest、非法 source、重复 key 拒绝。
- binary：SHA-256/大小、文件名、manifest SHA 不匹配拒绝。
- raw manifest：真实 Buildx CLI 原始字节样本通过并输出 Docker schema2 media type；单字节改写、size 差 1 失败；人工 OCI manifest 正向用例；index/list/未知/缺失/错误类型 mediaType、顶层重复 key、大小写别名、嵌套重复 key、尾随数据、非法 tag/digest/size 拒绝。
- record/bundle：record 顶层/嵌套重复 key、大小写别名拒绝；反序 tags 经 `record` 后按字典序保存；未排序 record 校验拒绝；record 字段篡改/缺失/未知字段/二进制不匹配拒绝；`verify-bundle` 缺项、多项、重复、错误分隔符、自引用、哈希不匹配、篡改二进制拒绝。
- 编排（fake docker/gh）：预推送 label/内嵌二进制失败不推送；部分推送双向失败状态准确；tag→digest（原始 manifest 字节）不一致、index media type、raw manifest 查询失败、缺失 push digest、回拉 config digest 不一致、混合仓库、记录失败均不写记录；发布前 bundle 篡改不上传；Release 创建/上传失败报告部分状态；下载后篡改报告发布状态；同一 release tag 后续运行覆盖走 `--clobber` 并校验新 digest。
- Release tag：合法 `v2026.12.0-cache.1` 解析出 `upstream_tag=2026.12.0`、`cache_rev=1`；缺少 revision、空 revision、多余 `-cache.`、尾部 `-`、前导分隔符、`..`、前导零、非法字符、大写非规范、空字符串、越界长度均拒绝。
- P1-4 两级门禁（从 workflow 提取真实 run 块，以 fake git/docker 与轻量级步骤链模拟执行，并调用真实 `detect-upstream.sh` / `image-identity.sh parse-release-tag`）：验证步骤顺序为 preflight revision → `detect-upstream` 查询 → 最终 tag 构造/完整校验 → decide/build 且 build `needs: check`；`schedule` 与 `workflow_dispatch` 的非法 revision（`01`、`0`、`-1`、非数字、超长）均不触发 `git ls-remote`、输出或 docker，preflight 不调用 `detect-upstream`；push 非法 tag 不触发 `git ls-remote`、输出或 docker；轻量级链中 preflight 传入触发 revision 并写出 `cache_rev`，随后清空原始触发输入，Resolve 必须从 preflight 的 `cache_rev` 输出读取 revision（最终 `release_tag` 中的 `cache.42` 证明输出传递生效）；非 push 合法 preflight 前提下，远端返回超长非法 upstream tag 时，真实 detect 解析后构造最终 tag、真实 parser 校验失败，轻量级步骤链停止在 resolve，不进入 decide/build/assemble，docker 未调用且无 `tag`/`release_tag` 输出；合法 schedule/dispatch 链输出完整并进入 decide/build/assemble 模拟哨兵，其中 schedule 在门禁通过后到达 docker，workflow_dispatch 不调用 docker；另以 schedule 的 `docker login` 失败模拟 Decide 失败，确认 Resolve 已成功且进入 decide，但 build/assemble 哨兵不再出现。该模拟为本地轻量级工作流模型，不等于真实 GitHub Actions 运行。
- 静态契约：两个 workflow 均调用共享 publish/verify-bundle 与新 label build args；release push 并发组、upstream expected commit 前置门禁存在；`image-identity.sh` 仅使用 `imagetools inspect --raw` 且不含旧 descriptor 查询；Dockerfile 新 label 存在。
- 可重现性：两次 `build-env` 派生 labels 完整 map 内容相等，两次 `expected-labels` CLI 输出字节一致且反序列化等于派生 map。

## 5. 未完成事项与证据缺口

- 修复后的测试为首轮实现/修复后运行通过，没有保留“实现前独立红灯”运行记录；按既有证据缺口原则记录，不补写。
- 真实 CLI 样本只覆盖当前本机 Buildx 版本的 `--raw` 输出格式；未在 GitHub Actions runner 的实际 Buildx 版本上复核该输出契约。
- P1-4 门禁按要求采用选项 B：schedule/workflow_dispatch 的最终 tag 取决于远端 upstream 查询，完整最终 tag 校验在查询返回后立即进行（查询前校验 trigger revision）；该契约不将 schedule/workflow_dispatch 描述为“完整 tag 在 git ls-remote 前已校验”。合成 `v0.0.0-cache.<rev>` 仅用于 revision 分量校验，从未输出或发布。上述门禁测试为本地提取执行，不等于真实 GitHub Actions 运行。
- 未执行真实 GitHub Actions 工作流；`concurrency` 调度、artifact 实际传输、job outputs 实际传递未在真实平台验证。
- 未执行真实 Docker buildx 构建/加载、镜像 push、Registry 原始 manifest 查询、media type 实际返回值、按 digest 回拉、真实 config digest 比较。
- 未执行真实 GitHub Release 创建/上传/下载；`gh` 行为由 fake 脚本模拟。
- `patches/0002-config.patch` 与 `patches/series` 仍为未跟踪文件，正式干净 checkout 构建前必须纳入 Git（本轮未执行 `git add`）。
- 已知 P2：fallback build revision 格式校验不一致（ACC-2B-1 已记录的非阻断项，后续独立处理）；record tags 的排序兼容性要求输入方遵循确定性输出；仓库引用校验当前限定 `ghcr.io` 风格无端口引用；基础镜像引用契约仅支持 `repo@sha256:<digest>`。
- SBOM、cosign、SLSA provenance、多架构镜像不在本阶段范围。
- ACC-2B-3 已于 2026-12-17 完成独立只读复审并判定 **Accepted**（P1-4 最后两个测试缺口关闭：preflight → Resolve 输出传递与 Decide 失败阻断 build/assemble）。该结论不代表真实 GitHub Actions、Registry、Release 或生产采样已验证，也不构成 ACC-2B-4、ACC-2C、ACC-2D 或真实采样授权。

## 6. 后续阶段准入边界

- ACC-2B-4：未授权，未启动。
- ACC-2C / ACC-2D：未启动。
- 真实 CI、真实镜像推送/发布与运行实例身份核对需独立授权与验证。
- 本记录不改变既有 Accepted 决策、PD-02/PD-04 的 `Accepted + evidence_status=needed`、E-003 的 `planned` 或 M0 状态。

## 7. 变更记录

| 版本 | 变更内容 | 依据 |
| --- | --- | --- |
| v1 | 记录 ACC-2B-3 实施内容、G11–G15 设计落实、本地验证结果、未执行项与待独立复审状态 | 维护者实施授权与第二轮设计修订要求 |
| v2 | 记录 P0-1 与 P1-1 至 P1-5 修复：raw manifest 契约、重复 JSON key/大小写别名、tags 确定性排序、真实/人工 fixture 分类、release tag 统一严格解析、完整 labels 比较；更新测试结果与 P2 边界；保持待独立复审、未 Accepted | 维护者 P0/P1 修复授权与四项补充约束 |
| v3 | 记录 P1-4 选项 B 两级门禁修复：preflight revision 校验、非 push 查询后立即完整校验最终 tag、清空中间 `GITHUB_OUTPUT`、workflow 提取执行与真实 detect/parse 失败链测试；保持待独立复审、未 Accepted | 维护者 P1-4 修复授权与选项 B 门禁契约确认 |
| v4 | 补充 P1-4 测试证据：schedule 与 workflow_dispatch 均覆盖非法 revision；轻量级步骤链模拟证明非法 Resolve 不进入 decide/build/assemble 且不触发 docker，合法链可到达 decide/build/assemble（schedule 到达 docker）；同步文档并保持待独立复审、未 Accepted | 复审测试覆盖缺口修复授权 |
| v5 | 补充 preflight outputs 到 Resolve 的真实数据传递校验（清除原始触发输入后仍使用 preflight 的 `cache_rev`），增加 Decide 失败阻断 build/assemble 测试；文件规模保持 800 行门禁内；保持待独立复审、未 Accepted | 复审 output 传递闭环与 Decide 失败测试补充授权 |
| v6 | 同步独立复审结果：2026-12-17 独立只读复审通过，P1-4 关闭，ACC-2B-3 状态更新为 Accepted；保留真实 Actions/Registry/Release 未验证及后续阶段未授权边界 | 维护者授权 |

## 后续状态更新（2026-12-17 范围收敛）

- ACC-2B-4 运行时容器身份验证已标记 **Abandoned**（0.1.0 不需要验证用户部署后的 Docker 容器与文件系统；历史设计 v1–v16 保留，不冻结、不实施、不采集 fixture、不解决 §5.4）。
- ACC-2C / ACC-2D 标记 **Abandoned**；真实 GitHub Actions / GHCR 镜像构建推送 / Registry Digest / Release 流程验证为 **Pending**（未执行，不标 Abandoned，不得视为已验证）。
- 本文既有 Accepted 结论与证据缺口保留为历史事实；当前功能状态见 [`docs/feature-status.md`](../feature-status.md)。
