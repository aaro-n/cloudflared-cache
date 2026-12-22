# Candidate Record 设计冻结（阶段 2B / D60 简化修订）

- 日期：2026-12-19（原 2B 冻结）；2026-12-21（D60 简化修订）；2026-12-22（现行实现采用 `candidate-record-v2`）
- 状态：Accepted（原始 2B 设计已冻结；2026-12-21 按 D60 简化职责与字段约定；本地现行实现为 `candidate-record-v2`，旧 `candidate-record-v1` 仅历史只读兼容且不自动转换；远程发布验收仍 Pending）
- 范围：简化后的 Candidate Record 职责、字段约定、校验边界、持久化与后续实现边界
- 关联：D59、D60、`docs/review/release-system-freeze.md`、`docs/review/phase-2c-design-freeze.md`、`build-input-manifest-v2`、`image-identity-record-v2`
- 边界：本文件只冻结设计；不修改 Go 实现、workflow、构建脚本、manifest/identity 契约或 `cache/`

> **D60 简化修订（2026-12-21）：** Candidate Record 只描述候选制品身份和验证结果，不再承担发布治理系统职责。删除审批状态及审批证据、自定义 `publication-progress` 状态机、promotion 状态管理、recovery 状态及恢复链、completion 证明、双 Git ref 最终化登记，以及由这些职责派生的字段、转换和校验逻辑。新 JSON schema 版本号与兼容转换方案不在本次决定内，待后续单独授权；既有 2B 实现和测试保持不变，等待后续实施授权调整。

## 1. 目标与边界

`candidate-record-v1` 是候选制品的身份与验证结果记录，回答两个问题：

1. 这个候选制品是什么：项目版本与源码 commit、候选版本、上游稳定版快照、Go 工具链、构建 manifest、二进制与 OCI 镜像身份。
2. 验证结果如何：构建和候选验证的实际结果及其绑定。

Candidate Record 不是数字签名，也不能替代 GitHub 仓库权限、GitHub Environment required reviewers、GitHub Immutable Releases、Pre-release 资产保护和 registry 身份验证。

Candidate Record 不记录审批状态、审批证据、发布进度、正式晋升状态、失败恢复链或最终完成证明；这些职责不再由本记录承担。

## 2. 已冻结的设计决定

1. `identity.go_version` 使用 `go` 前缀（例如 `go1.27.5`），与 build manifest 的 `toolchain.goversion` 完全一致。
2. `identity` 纳入 `manifest.version`、`binary.size`；两者不得在候选记录中独立漂移。
3. `create` 必须读取并验证现有 `image-identity-record-v2`，不接受只凭独立传入的 digest/reference 创建候选记录。
4. 候选记录只保存经 `imageidentity` 验证后的核心镜像身份（`digest`、`reference`、`config_digest`），不嵌套整份 image identity record，也不重新实现 OCI labels/配置校验。
5. 身份字段和资产验证必须基于实际文件字节、manifest、二进制和 image identity record；身份漂移一律 fail-closed。
6. 构建产物尚未形成完整候选身份时不创建候选记录。
7. 候选记录写入必须原子且禁止覆盖已有目标文件。
8. 候选记录资产摘要与身份摘要分开计算，见第 4.2 节；`identity_sha256` 只覆盖身份字段。
9. 严格 JSON 校验继续适用：拒绝重复键、大小写别名、未知字段、`null`、类型不匹配、尾随数据和非法 UTF-8。
10. Candidate Record 不包含审批、publication progress、promotion、recovery、completion 或双 ref 最终化字段，也不定义审批、晋升、发布失败恢复或最终完成的状态转换。
11. 候选验证结果与构建验证事实由记录自身保存；不得用调用方声明或 workflow 退出码替代实际资产校验。
12. 既有 `candidate-record-v1` 顶层版本标识、新 schema 版本号、字段名称调整及历史记录兼容转换方案尚未决定，不得由实现方自行决定。

## 3. 记录职责与字段约定

### 3.1 保留的字段信息

下列信息属于 Candidate Record 的保留职责；具体 JSON 字段名和最终 schema 版本号在后续获得授权时确定，但不得超出本表范围：

| 信息 | 约定 |
| --- | --- |
| 项目版本 | 项目版本 `MAJOR.MINOR.PATCH`，与 manifest 一致 |
| 项目 repository | 合法仓库标识，与 manifest 一致 |
| 项目 commit | 40 或 64 位小写十六进制 commit，与 manifest 一致 |
| Candidate version | 严格等于 `<project.version>-rc.<N>`，`N` 为正十进制整数且无前导零 |
| Cloudflared upstream stable tag | 官方稳定版 `x.y.z`（无 RC/preview），与 manifest 一致 |
| Cloudflared upstream commit | 40 或 64 位小写十六进制 commit，与 manifest 一致 |
| Go version | 严格 `goMAJOR.MINOR.PATCH` 形式，与 manifest `toolchain.goversion` 完全一致 |
| 平台 | 固定 `linux/amd64`，与 manifest 构建平台一致 |
| Build manifest 文件身份及 SHA-256 | `manifest.file` 固定为 `build-manifest.json`；`manifest.version` 固定为 `build-input-manifest-v2`；`manifest.sha256` 为 manifest 文件原始字节 SHA-256，与已验证输出/记录一致 |
| Binary 文件身份、SHA-256、size | 文件名规则沿用既有安全边界；SHA-256 为二进制文件原始字节 SHA-256；size 为实际字节数；均与 manifest 和 image identity record 一致 |
| OCI image reference / digest | `image.reference` 为不可变 `<repository>@sha256:<digest>`；`image.digest` 为 `sha256:<64 位小写十六进制>`；不得使用可变 tag 作为身份引用 |
| OCI config digest | `image.config_digest` 为 `sha256:<64 位小写十六进制>`，等于已验证 image identity record 的值 |
| 构建和验证结果 | 记录构建/验证的实际结果及对应 workflow run 绑定；不得包含审批、发布进度、恢复或完成语义 |

派生字段 `identity_sha256` 可保留，仅用于规范化身份摘要；它不覆盖验证结果、审批、发布或恢复字段。

### 3.2 身份与验证绑定

- `identity` 字段集合以第 3.1 节保留信息为准；任何未知字段、缺失字段或身份漂移必须拒绝。
- `manifest.sha256`、`binary.sha256` 与 `identity_sha256` 用途不同，不得混用；`identity_sha256` 的规范化只覆盖身份字段，不包含构建/验证结果或已删除的治理职责字段。
- 候选记录必须绑定到已验证的 manifest、二进制和 image identity record；验证失败不得写入成功验证结果，也不得创建不完整候选记录。
- 阶段 2C 的正式晋升可继续以该记录的候选身份和验证结果作为候选依据，但不得要求该记录保存审批、发布进度、恢复或完成状态。

### 3.3 已删除的职责与字段

以下职责及其派生字段、状态转换和校验逻辑不再属于 Candidate Record：

- 审批状态、审批记录字段及独立审批证据（审批门禁改用 GitHub Environment，审计使用 GitHub 原生记录及审计日志）。
- 自定义 `publication-progress-v1`/`publication-progress-v2` 状态机及候选记录内嵌 `publication` 字段。
- promotion 状态管理及候选记录内 `promotion` 绑定字段。
- recovery 状态、`recovery-evidence-v1` 恢复链、恢复 attempt 字段及失败恢复转换。
- `promotion-completion-v1`、`completion_id` 及 completion 证明。
- version authority ref / completion_id ref 双 Git ref 最终化登记及对应证据 bundle 唯一性字段。
- 由上述职责派生的状态、历史事件、转换规则和校验逻辑。

上述机制的删除不表示既有 2B 记录必须被立即删除或改写；它们的兼容处理与代码调整待后续授权。

## 4. 通用校验规则

### 4.1 严格 JSON 与记录标识

1. 使用严格 JSON 扫描：拒绝顶层及嵌套对象的重复键、大小写别名、未知字段、`null`、类型不匹配、尾随数据和非法 UTF-8。
2. 记录必须包含可识别的记录版本身份；具体版本值和历史记录兼容策略按 D60 留待后续授权，不得在本轮自行升级或复用旧版本号。
3. `manifest` 和 `image-identity` 输入按现有严格规则校验，拒绝旧 manifest/record 版本和不完整资产。

### 4.2 身份、资产与验证绑定

1. 实际读取 manifest、二进制和 image identity record；计算文件原始字节 SHA-256 和二进制大小，不接受仅凭调用方声明的摘要。
2. manifest 的 `manifest_version=build-input-manifest-v2`、`manifest_state=final`，以及项目/上游/工具链/镜像基础/输出字段必须通过当前 buildmanifest 校验。
3. 候选身份必须与已验证 manifest 和 image identity record 完全一致；任何字段缺失或不一致即拒绝。
4. `go_version` 必须与 manifest `toolchain.goversion` 完全一致，不允许按本机默认 Go 推断。
5. 平台固定 `linux/amd64`；不得通过候选记录扩展支持平台。
6. 所有校验失败必须非零退出，且不得创建或修改最终输出文件。
7. 验证结果必须绑定实际验证的 workflow run；不得把调用方声明、未经验证的退出码或先前运行结果当成当前验证成功。

### 4.3 `identity_sha256`

1. 计算对象仅为第 3.1 节身份字段，不包括构建/验证结果、记录元数据或任何已删除的治理字段。
2. 规范化对象使用固定字段顺序、无缩进、无多余空白、无尾随换行；实现使用固定 struct 经 Go `encoding/json.Marshal` 产生规范化字节，禁止直接对普通 map 或输入原始 JSON 字节计算摘要。
3. 读取记录时必须重新计算并与存储值比较；`create`/验证流程还必须比较重新验证资产得到的每个身份字段，任一处不一致即 fail-closed。
4. 必须包含固定测试向量：明确断言规范化 JSON 字节串及预期 SHA-256 字面值，并覆盖嵌套对象键顺序变化不改变结果。

## 5. 持久化与不可覆盖

1. 写入目标必须尚不存在；目标已存在（包括符号链接或并发创建）时直接失败。
2. 输入记录路径（如适用）和输出路径必须指向不同文件；禁止原地改写源记录。
3. 原子且不覆盖的发布语义沿用现有实现：临时文件写完并 `fsync` 后，以不覆盖原语发布；发布失败不得删除或覆盖既有目标文件。
4. 候选记录及其验证结果不得被后续发布、恢复或重试操作改写。

## 6. CLI 与实现边界

- 现有阶段 2B/2C 代码、CLI 子命令和测试仍按原实现保留，**本轮不修改**。
- 删除审批、progress、promotion、recovery、completion、双 ref 字段及其转换/校验逻辑所需的代码调整，待冻结文档复审通过后单独授权。
- 不新增 CLI、不新增 schema、不自行决定历史记录转换方案。
- Candidate Record 工具仍不访问网络、registry、GitHub API 或真实发布状态；发布平台状态查询与幂等操作由后续 workflow 实现，不属于 Candidate Record 的职责。

## 7. 信任边界

1. 候选工具校验记录结构、摘要、身份字段一致性和本地资产绑定，但不独立证明测试真实执行、审批真实发生或 registry tag/Git project tag 真实存在。
2. 候选验证结果由后续阶段 2C workflow 在真实测试门禁通过后写入，并绑定实际 workflow run。
3. `manifest`、`binary`、`image-identity-record-v2` 是候选身份的事实来源；不得以可变 tag 或调用方声明代替。
4. 候选记录无数字签名；防止资产被替换依赖 GitHub Pre-release 资产保护、最小权限 workflow、GitHub Environment 审批、registry digest 固定和操作审计。
5. 阶段 2B 工具不读取或更新 `latest`、不创建 tag、不推送镜像、不触发 Release。

## 8. 后续阶段边界

- 阶段 2C：候选构建 workflow 生成并保存简化后的候选身份与验证结果；GitHub Environment 提供人工审批门禁和原生审计；正式晋升必须使用同一候选 digest，不重新构建候选镜像。
- 阶段 2C 的失败与重试依据 GitHub Release 实际状态、Release 资产及校验结果、OCI Registry 实际 digest、GitHub Immutable Releases 状态及幂等查询/冲突处理，不再使用自建恢复链、completion 或双 ref。
- 阶段 3：官方稳定版自动发现与跟随、已验证快照状态、跳过重复构建、只生成候选，不自动发布。
- 阶段 4：D58 VPS 证据收口、`upstream.lock` 与发布文档同步。
- 阶段 5：`0.1.0-rc.1` 候选生成、digest 固定、VPS 验证、人工审批、同 digest 晋升 `v0.1.0`。
