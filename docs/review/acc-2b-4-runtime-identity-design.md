# ACC-2B-4 运行实例身份核实设计基线（Abandoned；原 Draft v16 历史设计）

> **状态：Abandoned（2026-12-17，范围收敛）。** 0.1.0 不需要验证用户部署后的 Docker 容器及其文件系统，ACC-2B-4 未实现且不再纳入项目范围：不进入设计冻结、不启动 WP2–WP5、不采集 Docker Engine fixture、不解决 §5.4 符号链接证明问题、不生成 `verified` 运行实例记录。v1–v16 草案与设计阻断记录全部保留为历史设计，不再等待复审或实施。

- 版本：**v16 — Consistency Review Revision**（基于 v15 定点复审意见做两处最小修订，不改变安全目标、架构或设计阻断；v1–v15 记录保留在变更记录）。
- 状态：**Abandoned（2026-12-17，已移出项目范围；原 Draft v16 / Proposed 历史设计保留，不再等待复审、冻结或实施；未实现）**。
- 历史设计阻断（P1，已随 Abandoned 停止处理）：0.1 要求“binary 路径任何组件均不得为符号链接”，但当前 Docker Engine Archive API 无法可靠证明请求路径本身或中间组件不是符号链接；原设计因此不得冻结或实施，且不得生成 `verified` 运行实例记录（见 §5.4 全局门禁与 §9.1）。该阻断保留为历史记录，不再阻塞项目交付。
- 日期：2026-12-17。
- 上游基线：ACC-2B-3 已 **Accepted（2026-12-17）**，其 `build-input-manifest-v1`、`image-identity-record-v1` 与既有校验链保持不变，作为本阶段可信输入；本阶段不修改 ACC-2B-3 文件。
- 目标阶段：ACC-2B-4 — Runtime Instance Identity Verification（运行实例身份核实）。
- 非目标：ACC-2C、ACC-2D、真实 GitHub Actions / Registry / GitHub Release 执行、生产部署与采样。

---

## 1. 目标与范围

### 1.1 目标

在 ACC-2B-3 已验证的构建身份与镜像身份基础上，为 **Linux/amd64 Docker Engine 上实际运行的单个容器实例** 建立可复核、fail-closed 的身份关联：

```text
build-input-manifest-v1（已验收）
  → 二进制 SHA-256 / size
  → image-identity-record-v1（已验收）
  → image.digest（Registry 单平台 image manifest digest）
  → image.config_digest（OCI config digest / Docker Image ID）
  → 运行容器实际绑定的镜像对象
  → 镜像不可变文件系统中的 binary（固定规范路径）
  → 运行容器 merged filesystem 中同一规范路径的 binary（一致性检查 + 有限 archive stream 检测，且路径未被 Mount 覆盖）
  → runtime-instance-identity-record-v1（本阶段）
```

**Level 1（本阶段唯一纳入验收的等级）** 证明：在指定观察时刻（`observed_at`），Docker Engine 报告的指定容器实例绑定的镜像对象，与已验收镜像身份记录所绑定的镜像一致；镜像不可变文件系统中的 binary 与记录一致；目标容器 merged filesystem 中同一固定路径的 binary 通过一致性检查，并执行有限 archive stream 检测（单次归档/数据流、普通文件类型、条目声明大小与实际读取字节数/预期大小校验及 SHA-256；不证明稳定快照，不排除 TOCTOU）；二进制路径各级组件必须为普通目录且最终文件为普通文件，路径上不允许任何符号链接；且目标 binary 路径未被任何容器 Mount 覆盖。Level 1 **不证明**运行中进程正在执行该 binary，也不声称验证了 `/proc/PID/exe` 或进程代码身份。

**当前设计阻断（P1）**：上述“路径各级组件不得为符号链接”的安全目标当前无法由 Docker Engine Archive API 契约可靠证明；本要求不放宽，Level 1 在阻断解除前不具备验收条件（见 §5.4）。

### 1.2 已批准范围（候选冻结）

| 决策项 | 范围 |
| --- | --- |
| 平台 | Linux/amd64 Docker Engine |
| 实例形态 | 单容器；Compose 部署同样仅通过显式目标 Container ID 核实，不自动挑选实例 |
| Registry digest | 强制要求；不允许 tag-only、本地 Image ID-only 或本地 load 镜像降级通过 |
| 验证等级 | 首期仅 Level 1；Level 2 进程级验证另行决策 |
| 输出 schema | 独立版本化 `runtime-instance-identity-record-v1` |

### 1.3 明确排除事项

- Level 2：`/proc/PID/exe`、容器内执行探针、`docker exec`、进程生命周期/PID 复用、进程级可执行文件哈希证明。
- Podman、Kubernetes、非 Linux/amd64、多架构镜像、remote Docker context、rootless 等未定义环境。
- 仅本地 `docker load` 且无法取得目标 repository Registry digest 的镜像通过验证。
- SBOM、cosign、SLSA provenance、远程 attestation 或数字签名。
- fallback build revision 格式统一、文件 mode 记录、`patches/0002-config.patch` 入库、缓存实现改造。
- 真实 CI 运行、真实 Registry 查询/推送、真实 GitHub Release、部署或生产采样。

---

## 2. 术语与证据层级

| 名称 | 含义 | 本阶段用途 |
| --- | --- | --- |
| Build Identity | ACC-2B-3：manifest、二进制、构建输入关联 | 已验收上游输入 |
| Image Identity | ACC-2B-3：OCI labels、镜像 Registry digest、config digest、`image-identity-record-v1` | 已验收上游输入 |
| Runtime Identity | ACC-2B-4：运行容器实例与已验镜像对象的关联观察 | 本阶段核心输出 |
| `image.digest` | ACC-2B-3 记录的单平台 image manifest digest（原始 manifest 字节摘要；index/list 被拒绝） | 强制身份锚点，与 `RepoDigests` 精确匹配 |
| `image.media_type` | ACC-2B-3 `image-identity-record-v1` 中实际保存的 `image.media_type` 字段 | 必须属于单平台 manifest 允许集合 |
| `image.config_digest` | OCI config digest，来自已验 identity record | 与镜像实际 config digest、Docker Image ID、容器 `.Image` 对应 |
| Docker Image ID | Docker 本地镜像配置对象 ID（`sha256:...`） | 与 `image.config_digest` 对应，**不得**当作 Registry manifest digest |
| `binary_path` | 容器/镜像内固定逻辑路径 `/usr/local/bin/cloudflared` | 唯一允许核验的 binary 路径，调用者不得覆盖 |
| `binary_resolved_path` | 0.1 固定等于 `binary_path` 的规范路径 | 0.1 禁止 binary 路径上的任何符号链接，不再解析符号链接；保留字段并记录于 runtime record |
| HEAD PathStat | `HEAD /containers/{id}/archive` 返回的 `X-Docker-Container-Path-Stat` wire 元信息（`name`/`size`/`mode`/`mtime`/`linkTarget`；`mode` 为 Go `os.FileMode` 数值） | 仅描述 API 返回的目标元数据；路径解析可能跟随符号链接，不能证明请求路径或组件无符号链接；不构成原始 tar 条目证据 |
| `archive_entry_path` | Docker Engine archive API 返回的 tar 条目有效路径名（应用受支持 PAX/GNU 元数据后的结果） | 必须按 §5.3 映射规则唯一映射到 `binary_path`（等于 `binary_resolved_path`），不得仅凭 basename 推断 |
| `image_binary` | 镜像自身不可变文件系统中 `binary_resolved_path` 处 binary 的 SHA-256 + size | 镜像身份证据，必须与 identity record 一致 |
| `container_fs_binary` | 目标运行容器 merged filesystem 中同一 `binary_resolved_path` 处 binary 的 SHA-256 + size | 一致性检查 + 有限 archive stream 检测；不一致/不稳定失败；一致也不证明运行进程使用该文件 |
| runtime record | `runtime-instance-identity-record-v1` | 带明确观察时间（`observed_at`）的快照观察报告，**不是数字签名或远程证明** |

---

## 3. 上游输入与前置校验

### 3.1 输入

1. 已验收链路的 `image-identity-record-v1`（单独提供或随 bundle 提供）；如为 bundle，必须按 ACC-2B-3 已冻结的 `verify-bundle` 规则校验 `SHA256SUMS` 精确覆盖。
2. 显式目标容器标识：完整 64 位小写十六进制 Container ID；禁止容器名、短 ID、镜像 tag 或“第一个匹配项”。
3. 与 identity record 对应的 binary 文件及其 SHA-256/大小（供既有校验器核对）。
4. 目标 repository：取自已验 identity record 的 `image.reference`，按 §4.2 冻结的 ACC-2B-3 引用语法解析；digest 必须等于 `image.digest`。
5. binary 路径**不是调用者输入**：固定为逻辑路径 `/usr/local/bin/cloudflared`（与 `Dockerfile` 的 `COPY cloudflared-linux-amd64 /usr/local/bin/cloudflared` 及 ACC-2B-3 `scripts/image-identity.sh` 中 `IMAGE_BINARY_PATH` 一致）；任何调用者提供的路径覆盖参数必须被忽略或拒绝。
6. 成功记录的输出路径必须由调用者提供，且该路径当前必须不存在（见 §7.1）。

### 3.2 前置校验（复用，不新建第二套解析器）

1. 严格解析并验证 identity record / bundle（未知字段、重复 key、大小写别名、非法 digest/标签/版本等全部拒绝）。
2. 从已验证 record 取得并交叉核对：`image.digest`、`image.config_digest`、`image.media_type`、binary SHA-256/size、`image.reference`、期望 OCI labels。
3. ACC-2B-3 的 `image-identity-record-v1` 已实际定义并保存 `image.media_type` 字段（record schema 的 `image.media_type`，由 ACC-2B-3 `validateRecord` 按允许 media type 集合校验；不需要也不允许修改 ACC-2B-3 schema）。ACC-2B-4 必须再次校验该字段属于 §3.3 的单平台 manifest 允许集合，并与其 digest 对象语义一致。
4. 任何前置校验失败均 fail-closed，不进入 Docker 观察，不生成 runtime record。

### 3.3 上游 digest 对象语义与证据定位（P1-4 / P2-3 冻结）

依据 ACC-2B-3 已验收实现（只读核对，不修改其文件）：

- `scripts/image-identity.sh` 中 `image.digest` 来自 `docker push` 输出解析出的候选 digest，并与每个 tag 的 `docker buildx imagetools inspect --raw` 原始字节摘要比较；`verify-raw-manifest` 强制 `mediaType` 属于单平台 image manifest 白名单 `application/vnd.oci.image.manifest.v1+json` 或 `application/vnd.docker.distribution.manifest.v2+json`，**拒绝 index/list 与未知类型**；该 media type 被保存到 `image-identity-record-v1` 的 `image.media_type`。
- 因此本阶段将 `image.digest` 冻结为 **单平台 image manifest digest（Registry 原始 manifest 字节的 SHA-256）**，不是 manifest list/index digest。ACC-2B-3 验收文本中的 “manifest/index” 为通用措辞；实际已验收校验契约以拒绝 index/list 为准。
- Docker Engine 的 `RepoDigests` 必须存在一条目标 repository 的条目，其 digest 与本阶段记录的 `image.digest` **逐字相等**。验证器不得把 index digest 自动映射为平台 manifest digest，也不得做多 digest 猜测或降级匹配。
- 若实际 Docker Engine（不同 image store 或拉取路径）在 `RepoDigests` 中返回 index digest 或其他对象 digest，匹配不到预期 `image.digest` 时直接以 `registry_digest_mismatch` 失败；不得宣称兼容该场景。

证据分层：

- 人工/合成 fixture：仅证明解析、比较与负向分支逻辑，不能作为真实 Docker Engine 对象语义兼容的证据。
- 真实 Docker Engine fixture：证明**指定 Docker Engine 版本（及记录的 image store/拉取路径上下文）**下 `RepoDigests` 的实际语义与预期 `image.digest` 的对象关系。必须记录命令、Docker 客户端/服务端版本、采集时间、来源、原始字段/字节与 SHA-256。
- 纯逻辑实现与本地合成测试可先行；若 ACC-2B-4 最终接受时没有真实 Docker Engine fixture，必须将其保留为证据缺口，不得宣称真实 Docker Engine 兼容性已验证；该证据缺口需在验收记录中明确说明。

---

## 4. 证据链与字段映射

### 4.1 强制对应关系

```text
已验 identity record:
  image.digest        == image.reference 中的 digest（单平台 image manifest digest）
  image.digest        == 目标 repository 在 image .RepoDigests 中精确匹配条目的 digest
  image.config_digest == 镜像实际 config digest
  image.config_digest == Docker Image ID（配置对象摘要）
  image.config_digest == 目标容器实际 .Image
  binary_resolved_path == binary_path（0.1 禁止任何符号链接）
  binary.sha256/size   == 镜像不可变文件系统中 binary（binary_path/binary_resolved_path）的 SHA-256/size
  binary.sha256/size   == 目标容器 merged filesystem 中同一 binary_path/binary_resolved_path 的 SHA-256/size（一致性检查）
  labels（已验 record） == 镜像配置 labels（按 ACC-2B-3 规则：必需 label 精确匹配，继承的额外 label 允许）
```

### 4.2 repository/reference 语法与 `RepoDigests` 匹配规则（P2-4 冻结）

**repository/reference 语法直接复用 ACC-2B-3 已验收规则**（`scripts/imageidentity/main.go` 的 `validRepo` / `validImageReference` 等价语法），不另建更宽或更窄的语法：

- `repo`：非空，长度 1..256 字节；只允许 ASCII 字符 `[A-Za-z0-9._/-]`；不得以 `/` 开头或结尾；不得包含 `//`；不得包含 `..`。该字符集与条件自然排除端口（`:`）、tag（`:`）、scheme（`://` 中的 `:`）、`@`、空白和控制字符。
- `digest`：`sha256:` + 64 位小写十六进制。
- `reference`：恰好一个 `@`，形式 `<repo>@<digest>`。
- 比较按字节精确进行，不做大小写折叠，不做 repository 别名重写或等价（例如 `ghcr.io/a/b` 与 `a/b`，或 `docker.io/library/x` 与 `registry-1.docker.io/library/x`）。

`RepoDigests` 匹配规则冻结为：

1. 期望 repository 与 digest 从已验 record 的 `image.reference` 按上述语法解析；若 `image.reference` 不符合语法或 digest 不等于 `image.digest`，统一失败 `identity_record_mismatch`（调用方 CLI/输入参数自身语法问题使用 `input_invalid`）。
2. 逐条严格解析 `RepoDigests`：每条必须完整匹配 `<repo>@<digest>`（恰好一个 `@`，`<repo>` 满足上述 `repo` 语法，`<digest>` 满足上述 `digest` 语法，不得有多余字符/空白）。任何条目无法解析或不符合语法，均使用独立错误 `registry_digest_entry_invalid`，**不得静默忽略**（即使该条目可能属于无关 repository，也无法可靠识别其归属，故 fail-closed）。
3. 成功解析且 repository 与目标 repository 精确相等（字节相等）的条目为目标条目；成功解析且 repository 不等于目标 repository 的其他合法条目属于无关条目，不参与目标身份判定，不导致失败。
4. 只允许精确 repository 字符串相等匹配；禁止整个 `RepoDigests` 列表的字符串包含/子串/哈希搜索。
5. `RepoDigests` 字段缺失、为空，或成功解析条目中没有目标 repository 条目：`registry_digest_unavailable`。
6. 存在目标 repository 条目时：匹配条目中的 digest 必须**全部**等于 `image.digest`。任一目标条目 digest 不一致，或多个目标条目的 digest 彼此冲突（或包含非期望 digest），均使用 `registry_digest_mismatch`。
7. `RepoDigests` 缺失只表示无法提供本阶段要求的 Registry digest 证据，不与“镜像内容不一致”混同；目标条目存在但 digest 不同才属于 `registry_digest_mismatch`。
8. 目标 repository 条目若为 index digest 或其他对象 digest（与单平台 `image.digest` 不相等），按第 6 条使用 `registry_digest_mismatch`，不做对象转换。

---

## 5. binary 路径身份、读取规则、Mount 覆盖与有限稳定性检测

### 5.1 binary 路径身份、类型限制与符号链接禁止（P1-1 / P1-2 / v13 修订，含设计阻断）

1. 固定逻辑路径 `binary_path = "/usr/local/bin/cloudflared"`；该值来自本项目 `Dockerfile` 与 ACC-2B-3 `IMAGE_BINARY_PATH`，本阶段为 schema 固定常量，不接受调用者自定义路径或覆盖参数。
2. 镜像文件系统与目标容器 merged filesystem 必须使用完全相同的逻辑路径 `binary_path` 进行核验。
3. **0.1 路径类型与符号链接安全要求（不放宽）**：
   - 路径组件 `/`（容器根目录，隐式普通目录）、`/usr`、`/usr/local`、`/usr/local/bin` 必须是普通目录；最终 `/usr/local/bin/cloudflared` 必须是普通文件（regular file）。
   - **任一路径组件为符号链接（无论绝对目标还是相对目标）一律失败 `binary_path_invalid`**。0.1 不解析符号链接，也不声称能够证明任何符号链接目标；不得用字符串清理绕过组件类型检查。
   - 已观察到路径缺失、中间组件非目录、最终非普通文件、类型不符合要求、符号链接、路径不规范（含 `.`/`..`/空段/尾随 `/`/控制字符）或归档结构不符合契约时，fail-closed `binary_path_invalid`。
   - **三类情况必须区分**：已观察到路径缺失、符号链接或类型不符合要求时使用 `binary_path_invalid`；当前环境缺少所需真实 fixture、响应或可验证证据时使用 `runtime_environment_unsupported`；当前机制本身无法证明路径无符号链接时属于 §5.4 设计阻断，不得将其转换为普通运行时校验通过或失败，也不得生成 `verified` record。
   - `binary_resolved_path` 在 0.1 固定等于 `binary_path`；不允许与 `binary_path` 不同，也不接受“解析后目标”语义。
   - **设计阻断**：如何在 Docker Engine API 下可靠证明上述路径各组件本身（而非解析后目标）不是符号链接尚未成立，详见 §5.4；阻断解除前不得将任何 HEAD/GET 结果作为满足本要求的通过证据，也不得生成成功记录。
4. **HEAD PathStat wire 格式与 Go `os.FileMode` 语义（仅描述 API 证据能力，不构成无符号链接证明）**：
   - 请求方式：对 `/usr`、`/usr/local`、`/usr/local/bin`、`/usr/local/bin/cloudflared` 发起 `HEAD /containers/{id}/archive`，请求 `path` 为对应绝对路径；读取响应头 `X-Docker-Container-Path-Stat`。
   - 响应头必须存在且非空；其值为严格标准 Base64（无空白/换行，严格填充）解码后的合法 UTF-8 JSON 对象。严格 JSON 拒绝重复 key、大小写别名、未知字段、缺失必需字段与错误类型。
   - **wire JSON 字段（小写实际 key，不得使用 Go 结构体导出字段名）**：必需字段 `name`（字符串）、`size`（非负整数）、`mode`（非负整数，`0..0xFFFFFFFF`，表示 Go `os.FileMode` 数值）、`mtime`（字符串，可按 RFC3339/RFC3339Nano 解析）；`linkTarget` 为可选字符串（存在时必须为字符串，缺省按空字符串处理）。例如必须使用 `mode` 而非 `Mode`、`name` 而非 `Name`、`linkTarget` 而非 `LinkTarget`。
   - **`name` 语义**：仅表示条目名称（basename 语义），**不是完整请求路径身份**；不得要求 `name` 等于请求绝对路径，不得凭 `name` 或 basename 相等推断完整路径身份，也不得用 `name` 推导中间组件路径。路径上下文仅来自验证器固定的请求 `path` 与端点绑定，不来自 `name`。
   - **Go `os.FileMode` 类型位（不得使用 POSIX `st_mode` 掩码）**：`mode` 按 Go `os.FileMode` 解释，禁止使用 `0o170000`/`0o040000`/`0o100000`/`0o120000` 等 POSIX 类型位；类型判断必须使用 Go 常量与 `os.ModeType`：
     - 目录：`mode&os.ModeType == os.ModeDir`；
     - 普通文件：`mode&os.ModeType == 0`；
     - 符号链接：`mode&os.ModeSymlink != 0` → 拒绝；
     - 设备、字符设备、管道、Socket、`os.ModeIrregular` 等其他特殊类型 → 拒绝；
     - 低 9 位权限位（`mode.Perm()`）及 `os.ModeSetuid`/`os.ModeSetgid`/`os.ModeSticky` 等附加位不定义文件类型，不得将其误判为类型位。真实 fixture 必须记录实际 wire `mode` 数值并按 Go 常量解释，不得保留 POSIX 类型位 fixture。
   - **`linkTarget` 语义**：非空仅表示 daemon 在保留链接条目类型时可能回报的链接目标；缺省或空字符串**不证明**原始路径不是符号链接；禁止使用 `linkTarget` 解析或拼接符号链接。
   - **证据能力边界**：Docker Engine Archive API 对请求路径可能先解析/跟随符号链接，HEAD 返回的可能是解析后目标的元数据；因此 `mode` 显示目录/普通文件不证明原路径组件本身不是符号链接，`mode` 未置 `os.ModeSymlink` 也不构成无符号链接证明。GET archive 读取目标内容同样不能证明路径上不存在符号链接；不得用 GET 反向推断中间组件类型。不得假设 HEAD 提供通用、跨版本、完整的 `lstat` 保证；单版本真实 fixture 只证明该版本观察到的行为，不能作为跨版本契约。
   - API/响应格式或 wire 字段校验失败、文件类型不允许、缺少真实 fixture 等的错误分类按 §9.3；在 §5.4 阻断解除前，任何 HEAD PathStat 结果均不得作为路径安全目标通过证据。
5. `binary_resolved_path` 固定等于 `binary_path`；runtime record 必须同时记录 `binary_path`（固定 `/usr/local/bin/cloudflared`）与 `binary_resolved_path`（同值），两者均为必需字段。
6. 若实现无法证明镜像内容来源为镜像不可变文件系统，按 fail-closed 使用 `binary_path_invalid`；若当前环境缺少所需真实 fixture、响应或其他可验证证据，使用 `runtime_environment_unsupported`；若当前机制本身无法证明路径类型检查满足上述契约，属于 §5.4 设计阻断，不得转换为普通运行时校验通过或失败；在 §5.4 设计阻断存在时不得生成 `verified` 记录。

### 5.2 镜像 binary 读取规则与 Volume 预检查顺序（P1-3 / P2-4 / v13 修订）

1. 以已验证的 `image.config_digest` / Image ID 定位镜像对象，**不得**通过 tag 定位身份。
2. `image_binary` 必须从镜像自身的不可变文件系统内容读取，禁止用目标运行容器的 merged filesystem 代替。
3. **镜像侧读取机制与 Volume 预检查（0.1 仅允许临时容器 + 原始 GET archive API；路径无符号链接检查为 §5.4 设计阻断）**：
   - 先读取指定镜像的配置对象，检查其 `Config.Volumes` 声明；对每个声明的 Volume destination 路径做合法性校验（必须是绝对清理路径，无 `.`/`..`/空段/控制字符）并按路径组件边界判断是否等于或为固定 `binary_path` 的祖先（父目录挂载、`/` 挂载均算覆盖）；任何 Volume destination 覆盖 `binary_path`，或 destination/覆盖关系无法可靠判定，**必须在 `docker create` 之前**失败 `binary_path_invalid`；不相关的合法 Volume 声明允许继续。
   - 0.1 不直接读取镜像层、不解析 whiteout/overlay 语义；0.1 禁止 binary 路径上的任何符号链接，`binary_resolved_path` 固定等于 `binary_path`；创建前按固定 `binary_path` 执行上述预检查。
4. 通过预检查后，才允许 `docker create` 临时读取容器，且必须满足：
   - 仅执行 Docker create，**绝不执行 Docker start**；不启动目标 entrypoint，不运行 cloudflared 服务进程；
   - 不挂载任何 bind、volume、tmpfs 或宿主机目录，不挂载 Docker socket，不使用 `--volumes-from` 或目标容器卷，不添加任何外部路径；
   - 不启用 privileged、host PID、host network、额外 capabilities 或 devices；
   - **创建成功后、任何 HEAD/GET archive 请求之前**，必须 inspect 临时容器实际 `Mounts` 并按路径组件边界检查是否覆盖固定 `binary_path`：`Mounts` 缺失/非数组/畸形，或任何实际 Mount destination 等于/为 `binary_path` 的路径组件祖先，或覆盖关系无法判定，均 fail-closed `binary_path_invalid`，且不得发起任何可能读取该容器内容的 HEAD/GET archive 请求；
   - 路径无符号链接检查当前处于 §5.4 设计阻断：不得将 HEAD PathStat 返回的目录/普通文件类型或空 `linkTarget` 视为满足 0.1 路径安全要求的通过证据；§5.1 的 wire/Go `os.FileMode` 解析契约仅用于评估 API 实际证据能力，阻断解除前不得继续生成 `verified` record；若未来机制包含 HEAD/PathStat，则其响应/格式/类型失败分类按 §9.3；
   - 若未来授权机制包含 HEAD/元数据阶段与 GET 阶段，则在元数据阶段完成后、最终 GET 读取前，必须再次 inspect 临时容器实际 `Mounts` 并再次按固定 `binary_path` 检查；覆盖、无法判定或变化不满足要求均 fail-closed `binary_path_invalid`，且不得发起最终 GET；
   - 最终 binary 内容读取必须使用原始 Docker Engine archive API（验证器直接解析原始归档流），请求 `path = binary_path`（等于 `binary_resolved_path`），完整复用 §5.3 第 7 条的 tar/PAX/GNU 解析、条目路径映射、精确 Engine 版本三元组 fixture、资源上限与失败分类；不得直接读取镜像层、不得解析 whiteout/overlay、不得依赖 daemon 符号链接解析；HEAD 结果不能替代 GET 内容证据；仅凭 `docker cp` 复制成功或仅校验实际字节数不得认定通过；
   - 读取完成后必须移除临时容器；临时容器一旦创建成功，其后**任一失败路径（包含 Mounts、路径类型、读取、归档校验、摘要校验失败）都必须尝试清理**；清理操作只能使用已捕获的完整临时 Container ID（不得通过名称或 tag 清理），不得删除目标运行容器或任何其他容器；
   - 失败分类：创建失败 `temporary_container_create_failed`；Mounts、路径类型或路径映射失败 `binary_path_invalid`（路径无符号链接检查仍处于 §5.4 阻断；HEAD/API 响应契约错误及缺少真实 fixture 按 §9.3 使用 `runtime_environment_unsupported`）；传输/HTTP/流 I/O 读取失败 `image_binary_read_failed`；归档结构/资源/PAX/GNU/声明大小失败 `container_fs_binary_unstable`；最终 binary SHA-256/大小与 identity record `binary.sha256`/`binary.size` 不一致 `image_binary_mismatch`；任一失败均不得生成最终 runtime record；
   - 清理规则：临时容器未创建成功时没有清理对象，不得出现 `cleanup_error` 或 `temporary_container_id_sha256`；临时容器创建成功且清理失败时，必须进入独立诊断输出并记录捕获到的完整临时 Container ID 的 SHA-256（`sha256:<64 位小写十六进制>`），不得输出完整 inspect JSON；若主要操作失败与清理失败同时发生：`reason` 保留主要失败原因，`cleanup_error` 固定为 `"temporary_container_cleanup_failed"`，`temporary_container_id_sha256` 必须出现；若读取成功但清理失败：仍然失败、不生成 runtime record，仅按清理失败报告 `reason = temporary_container_cleanup_failed` 并包含 `cleanup_error` 与 `temporary_container_id_sha256`；无清理失败时禁止出现 `cleanup_error` 与 `temporary_container_id_sha256`。
5. 计算 `binary_path` 处 binary 的 SHA-256 与字节长度；若路径不存在/任一符号链接/中间组件非普通目录/最终非普通文件/类型无法判定使用 `binary_path_invalid`；路径无符号链接证明处于 §5.4 设计阻断，阻断解除前不得生成成功记录；HEAD/API 响应契约错误或缺少真实 fixture 使用 `runtime_environment_unsupported`；传输/HTTP/流 I/O 读取失败使用 `image_binary_read_failed`；归档结构/资源/PAX/GNU/声明大小与实际字节不符按 §5.3 使用 `container_fs_binary_unstable`；与 identity record 的 `binary.sha256`/`binary.size` 不一致使用 `image_binary_mismatch`。
6. `container_fs_binary` 与 `image_binary` 一致仅表示文件内容在当前容器文件系统中一致，**不证明运行中进程正在执行该 binary**；进程级证据固定为 `not_collected`。

### 5.3 目标容器 binary 读取、Mount 覆盖检查、路径类型检查与有限 archive stream 检测（P1-2 / P1-3 / v13 修订，含设计阻断）

1. 在向目标容器发起**任何 HEAD/GET archive 请求之前**，必须检查 Docker 容器 inspect 的 `Mounts` 信息。
2. 任一 Mount 的 `Destination` 等于或为 `binary_path` 或 `binary_resolved_path` 的路径组件祖先（例如挂载 `/usr/local/bin` 覆盖 `/usr/local/bin/cloudflared`；挂载 `/` 覆盖所有路径；必须按路径组件边界判断，不能用简单字符串前缀）时，首期直接失败 `container_binary_path_mounted`。bind、volume、tmpfs 及其他挂载类型一律适用。
3. 若 `Mounts` 字段缺失/非数组、条目缺少 `Destination`、`Destination` 非绝对路径/含 `..`/含空段/含控制字符，或任何原因导致无法可靠判定是否覆盖，均 fail-closed 使用 `container_binary_path_mounted`。
4. `Mounts` 为空数组且结构合法表示无挂载；其他不覆盖 binary 路径的合法挂载允许存在。
5. 即使挂载内容计算出的哈希恰好与镜像 binary 相同，只要覆盖 binary 路径仍必须失败；挂载内容不得被当作镜像 binary 证据。
6. **路径类型检查（设计阻断）与二次 Mounts 检查**：通过初始挂载检查后，0.1 路径组件无符号链接/普通目录/普通文件要求处于 §5.4 设计阻断；HEAD PathStat 可能返回解析后目标的元数据，不能证明原路径无符号链接，因此不得作为通过证据；`mode` 仅按 §5.1 的 Go `os.FileMode` 语义解析与分类（不得使用 POSIX `st_mode` 掩码）。在 §5.4 阻断解除前不得生成 `verified` record。若未来授权包含 HEAD/元数据阶段与最终 GET 阶段，则必须保留顺序：任何 HEAD/元数据请求前先通过初始 Mounts 检查，路径检查/元数据阶段完成后、发起最终 GET 读取前，必须**再次检查**目标容器 `Mounts`（重新 inspect 或使用该阶段最新的 inspect 结果）是否覆盖 `binary_path`/`binary_resolved_path`；覆盖或无法判定使用 `container_binary_path_mounted` 且不得发起 GET。目标容器 `binary_resolved_path` 固定等于 `binary_path`（即与镜像相同）。
7. **读取与有限 archive stream 检测（不声明为真实 FD/fstat/一致性快照证明）**：
   - 机制边界：首期必须采用可由验证器**直接解析原始归档流**的 Docker Engine archive API（或能向验证器提供同等原始归档条目结构及完整检查能力的等价机制）；返回的是 daemon 生成的归档/数据流，**不是容器内部真实文件描述符**；验证器不得声称获得容器内真实 FD、执行容器内 `fstat`，或进行同一 inode/device 的前后比较。
   - **禁止仅凭 `docker cp` 复制成功就认定检查通过**：`docker cp` 将文件复制到本地时验证器未必取得原始归档条目及其完整结构，无法证明重复条目、归档条目类型和声明大小等检查已执行；若采用 `docker cp` 或任何其他机制，必须证明该机制能向验证器提供并执行本节要求的全部原始归档检查能力，否则必须失败，不得作为首期实现机制。
   - **请求路径与归档条目映射**：
     - archive API 请求的容器内 `path` 必须固定为 `binary_path`（等于固定约束下的 `binary_resolved_path`；不得请求其他路径，也不得依赖 daemon 符号链接解析）；`archive_entry_path` 为应用受支持 PAX/GNU 元数据后的 tar 条目有效路径名。
     - 不得假定 `archive_entry_path` 等于容器绝对路径或“绝对路径去掉前导 `/` 的结果”；不得仅凭 basename 相同推断路径身份。仅接受以下三种明确映射形式之一：① `archive_entry_path` 精确等于 `binary_path`；② `archive_entry_path` 精确等于 `binary_path` 去掉恰好一个前导 `/` 的容器根相对路径；③ 仅当归档只包含该单个普通文件数据条目（允许配套 PAX/GNU 元数据头）时，`archive_entry_path` 精确等于 `filepath.Base(binary_path)`（请求路径最后单个路径组件）。
     - **精确版本 fixture 匹配（仅覆盖最终 GET binary 归档）**：对每个支持的精确 `(Platform.Name, ApiVersion, Version)` 三元组，真实 fixture 只需记录该版本**实际观察到**的路径映射形式（可为以下三种之一或多种，不要求同一版本必须产生全部三种）；验证器仅接受当前版本真实 fixture 明确证明的映射形式：① `archive_entry_path` 精确等于 `binary_path`；② 精确等于 `binary_path` 去掉恰好一个前导 `/` 的容器根相对路径；③ 仅当归档只包含该单个普通文件数据条目（允许配套 PAX/GNU 元数据头）时 `archive_entry_path` 精确等于 `filepath.Base(binary_path)`。fixture 必须记录：Docker Engine `Platform.Name`、`ApiVersion`、`Version` 的原始响应值；实际 archive API 响应原始字节（完整 tar 结构，而不只是解析后的 pathname）；原始字节大小与 SHA-256；请求路径、采集命令/时间/来源；以及由原始字节解析出的 `archive_entry_path` 与实际映射形式。不得使用版本范围、前缀或版本继承；未被当前版本真实 fixture 覆盖的映射形式一律拒绝；若当前版本没有任何映射形式被 fixture 证明，fail-closed 使用 `binary_path_invalid`。合成 fixture 只能测试解析器对其他格式的处理行为，不能作为真实 Engine 映射兼容证据，也不能使未观察到的映射形式成为允许。中间路径组件类型证据仅来自 HEAD PathStat 及其独立真实 fixture（且受 §5.4 阻断限制），不得从本 GET 归档 fixture 推断。
     - 条目路径不得做猜测性规范化：拒绝 `./`、`..`、`//`、尾随 `/`、控制字符，以及包含其他目录组件但仅 basename 相同的路径（如 `/other/cloudflared`、`other/cloudflared`）。
   - **条目类型与符号链接**：归档必须包含且仅包含一个非元数据普通文件数据条目；拒绝 symlink（`typeflag 2`）、hardlink（`typeflag 1`）、目录（`5`）及其他非普通文件类型；GNU `K` longlink、PAX `linkpath`、任何链接型条目 → `binary_path_invalid`。0.1 不得将归档中的链接条目解析为目标文件，也不得据此声称证明了符号链接目标。
   - **PAX/GNU 元数据与 tar 格式边界**：
     - 仅支持严格解析的 POSIX ustar、PAX（`x`/`g` 扩展头）和 GNU longname（`L`）形式；元数据头必须严格按其格式解析并仅作用于规范规定的后续条目。
     - **PAX 键白名单**：仅 PAX `x` 的 `path` 键与 GNU `L` longname 可影响目标条目路径；`x` 中允许解析但忽略且不得影响路径/类型/大小或链接关系的无害元数据键仅限 `mtime`、`atime`、`ctime`、`uid`、`gid`、`uname`、`gname`；`g` 头仅允许上述无害键且不得包含 `path`/`linkpath`/类型/大小相关键。任何其他 PAX 键（包括 `linkpath`、`size`、`typeflag`、`SCHILY.*`、`LIBARCHIVE.*` 等未列入白名单的键）一律 fail-closed：`linkpath` 使用 `binary_path_invalid`，其他未列入白名单键使用 `container_fs_binary_unstable`；稀疏文件（GNU sparse / PAX sparse 键）同样使用 `container_fs_binary_unstable`。
     - **重复/冲突规则**：同一 PAX `x` 头中重复出现相同无害键、多个扩展头对同一目标条目重复声明相同无害键、不同扩展头对同一键给出冲突值 → `container_fs_binary_unstable`；`x.path` 与 GNU `L` 同时作用于同一目标条目、同一扩展头内重复/冲突 `path`、元数据头后无对应条目 → `container_fs_binary_unstable`；仅已有明确映射的链接/路径情形（如 `linkpath`/链接条目）使用 `binary_path_invalid`。
     - 稀疏文件（GNU sparse / PAX sparse 键）、畸形 PAX/GNU 元数据、校验和错误、头部损坏 → `container_fs_binary_unstable`。
     - 必须存在合法结束标记（两个连续零块）；缺失结束标记、截断头部/数据 → `container_fs_binary_unstable`。结束标记之后仅允许空数据或全零填充块；出现非零尾随数据或额外 tar 数据结构（即使看起来像条目）→ `container_fs_binary_unstable`。
   - **归档解析资源上限**：最大归档总字节数为 `binary.size + 1 MiB`（`binary.size` 来自已验 identity record）；计算必须使用与实现所采用的整数类型相匹配的溢出安全加法（加法前检查 `binary.size` 是否大于该类型最大可表示值减去 `1 MiB`）；若无法安全计算，必须在读取归档前立即 fail-closed `container_fs_binary_unstable`，不得发生整数回绕或截断，也不得启动超出上限的读取。最大 tar 条目/头数量为 16（含 PAX/GNU 元数据头）；最大扩展头累计长度为 64 KiB。必须在流式解析过程中执行上限检查，超过任一项立即 fail-closed `container_fs_binary_unstable`；不得先无界读取再判断。
   - **失败分类（优先级：传输/读取 → 归档结构/资源 → 映射/条目违规 → 摘要）**：
     - Docker API 请求失败、连接中断、HTTP 非成功状态响应，或接收响应流时发生传输层 I/O 错误 → `container_fs_binary_read_failed`；即使已收到部分 tar 字节，只要传输层未正常完成，仍归入此分类。
     - 必须确认 HTTP 响应体读取正常完成（正常 EOF）后，才可将后续缺失的 tar 内容判定为归档截断：HTTP 成功状态本身不等于响应体已正常结束；响应体读取正常完成后，tar header、声明数据块或结束标记缺失/不完整 → `container_fs_binary_unstable`。
     - 归档数据/条目数/扩展头超过资源上限（包括 `binary.size + 1 MiB` 计算无法安全完成）→ `container_fs_binary_unstable`。
     - 归档完整且可解析，但结束标记之前出现第二个实际数据条目、同一目标文件重复条目、额外非目标数据条目（结束标记前）、条目路径映射违规或规范化失败、非普通文件/链接条目、无法唯一识别目标条目 → `binary_path_invalid`。
     - 结束标记之后出现非零尾随数据或额外 tar 数据结构、归档流结构损坏、PAX/GNU 元数据畸形/冲突、稀疏文件、校验和错误、声明大小与实际读取字节数/预期 binary size 不符、无法执行上述原始归档解析检查 → `container_fs_binary_unstable`。
     - 检测通过后，SHA-256/大小与 `image_binary` 不一致 → `container_fs_binary_mismatch`。
     - HEAD PathStat 校验失败或缺少对应真实 fixture 的分类按 §9.3（API/响应契约/HTTP/字段/Go `FileMode` 解析等错误使用 `runtime_environment_unsupported` 或 `binary_path_invalid`，当前版本缺少真实 fixture → `runtime_environment_unsupported`）；但 HEAD 结果不能作为 §5.4 无符号链接目标的通过证据，阻断解除前不得生成成功记录。
   - 保证等级采用**有限检测**：不承诺容器文件稳定快照；必须通过**单次归档/数据流**读取目标 binary，不得多次读取同一路径后拼接结果；仅承诺以下证据：单次归档数据流读取；校验归档条目有效路径与映射/普通文件类型/声明大小/实际读取字节数/预期 binary size/最终二进制 SHA-256。
   - **明确不承诺**：容器内部真实文件描述符、容器内部 `fstat`、同一 inode/device 前后比较、稳定文件快照、排除归档生成期间的 TOCTOU（例如归档生成过程中路径被替换或归档条目与实际内容不一致）；不得把检测通过表述为内容稳定性证明或一致性快照保证，也不证明运行中进程正在执行该 binary。
8. 若未来需要真实 FD/fstat 级别保证，必须作为独立设计（明确可用机制与信任边界）另行评审，不得在当前 archive API 机制中虚构或声称已具备。

### 5.4 路径无符号链接检查能力评估与设计阻断（P1 / v13）

1. **安全目标保持不变**：0.1 仍要求 `/usr`、`/usr/local`、`/usr/local/bin` 为普通目录、`/usr/local/bin/cloudflared` 为普通文件，且路径上任何组件均不得为符号链接；任一组件缺失、类型异常、无法判定或为符号链接，均不得生成成功 runtime identity record。不得将“禁止符号链接”擅自放宽为“允许解析符号链接”。
2. **Docker Archive API 真实行为与证据能力**：
   - HEAD/GET archive 对请求路径可能先解析/跟随符号链接：HEAD PathStat 可返回解析后目标的元数据，GET 返回目标内容；HEAD 返回目录/普通文件类型不能证明请求路径或其中间组件本身不是符号链接。
   - `linkTarget` 缺省或为空不证明原始路径不是符号链接；`name` 仅条目名称，不是完整路径身份；Go `os.FileMode` 的 `ModeSymlink` 位仅当底层实现保留链接本身类型时才有意义，不能由单个版本的观察推广为所有 Docker Engine 版本的保证。
   - 必须区分：API 文档承诺、特定 Moby 版本实现行为、特定真实 Engine fixture 观察结果、以及设计能够跨版本安全依赖的契约。不得将某一版本实现细节写成所有 Docker Engine 的保证。
3. **已评估的替代证据来源**：
   - Docker Engine 当前没有明确文档化、可直接对任意容器/镜像路径执行“不跟随符号链接”的 `lstat` 类 API；HEAD/GET archive 不提供该保证。
   - 通过请求父目录 GET archive 并解析 tar 子条目：条目命名/重映射、子符号链接是否保留为链接条目等不是简单稳定的跨版本 API 契约，且目录归档可能无界增长，不符合简单成熟与资源可控要求；不采用。
   - 容器内执行 `lstat`/`stat`（`docker exec` 或启动临时容器执行命令）属于明确排除的 Level 2/进程执行范围，且会扩大信任与权限边界；不引入。
   - 宿主机直接访问 overlay/merged 文件系统或挂载额外路径超出 Docker API 信任边界与支持范围；不采用。
   - `docker cp` 复制成功不是无符号链接证据；合成 fixture 仅证明解析逻辑，不证明真实 Engine 行为；仅凭 Moby 源码细节不得推断所有 Docker Engine 兼容。
4. **结论（设计阻断）**：在当前授权范围内，未找到简单、成熟、可验证且可跨版本依靠的机制，能够同时覆盖镜像侧临时容器与目标容器侧、并可靠证明指定路径各组件均非符号链接。因此：
   - Docker Archive API 无法证明路径上不存在任何符号链接；
   - v12 的 HEAD PathStat 路径类型检查方案**不满足** 0.1 的“禁止任何符号链接”安全目标，不得继续描述为满足该目标或据此产生 `verified` 记录；
   - 不得自行降低安全目标、不得引入复杂自定义文件系统探测框架、不得自行引入 Level 2/容器内执行；
   - ACC-2B-4 的该项标记为 **设计阻断**，等待维护者决定是否调整产品安全目标或采用其他运行环境机制。
5. **阻断期间行为**：在阻断解除并由维护者另行授权前，不得冻结设计、不得实施、不得采集或声称真实 Engine fixture 已验证；任何环境不得生成 `verified` runtime identity record，验证必须 fail-closed。当前没有任何已经证实支持的具体 Docker Engine 版本。HEAD 相关测试和真实 fixture 仅用于 API 行为研究与解析器验证，不能作为解除本阻断的验收条件。
6. **全局前置门禁**：§5.4 设计阻断属于 ACC-2B-4 的全局前置门禁，优先级高于 §9.1 的正常检查流程。阻断未解除时，验证器不得进入任何可能产生成功结果的验证路径，不得生成、发布或返回 `status: verified` 的 runtime record。§9.1 后续流程仅作为阻断解除后的目标设计，不构成当前可执行或可验收的实施授权；本规则不替代 §12 第 8 项的项目阶段门禁。

---

## 6. 容器观察与绑定

### 6.1 容器选择

- 必须显式提供完整 64 位小写十六进制 Container ID；不存在、非运行状态、ID 格式不合法、ID 不唯一均失败。
- 容器被 inspect 返回的 `.Id` 必须与输入 ID 完全一致。
- 禁止自动选择第一个匹配容器、按名称/tag/Compose service 自动发现。
- 容器名、容器内 labels、镜像 tag 仅可用于诊断显示，不参与 `verified` 判定。

### 6.2 必需采集字段（P2-1 / P2-2 冻结）

从 Docker 观察并绑定（保留 Docker 返回的原始时间字符串）：

- `container_id`：完整 64 位小写十六进制 ID。
- `container_created`：容器 `Created` 原始时间字符串。必须通过 RFC3339/RFC3339Nano 格式校验（可解析为有效时间、非零值）；拒绝空值、CR（`0x0D`）、TAB（`0x09`）、LF（`0x0A`）、NUL（`0x00`）及其他控制字符（`< 0x20` 或 `0x7F`）。校验通过后**保留 Docker 返回的原始字节/字符串**参与绑定与实例 ID 计算，不重新格式化。
- `container_started_at`：容器 `State.StartedAt` 原始时间字符串。格式校验与字符拒绝同上，且必须为有效、非零启动时间（拒绝 `0001-01-01T00:00:00Z` 等零值及容器未运行状态）。校验通过后保留原始字符串字节，不重新格式化。
- `observed_at`：第二次 inspect 成功完成后的验证器 UTC RFC3339 时间（见 §9.1 与 §8）。
- 实际镜像配置摘要（等于 `image.config_digest`）、`container.Image`。
- `daemon_id`：**仅允许**来自 Docker Engine API Info 响应的指定顶层 `ID` 字段；不得从 hostname、socket 路径、容器 ID、环境变量或其他字段推测。若字段缺失、为空或格式不符合约定（约定：非空、无空白/控制字符、匹配 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`），显式记录 `"not_collected"`；`daemon_id` 不参与 `runtime_instance_id` 计算，也不影响 `verified` 判定。

观察字段缺失、类型错误、ID 不合法、时间字段格式/零值无效等使用 `container_observation_invalid`（容器不存在/未运行分别使用 `container_not_found`/`container_not_running`）。

### 6.3 绑定失效、二次 inspect 限制与 `runtime_instance_id`（P2-2/P2-3 冻结）

- 容器重启（`container_started_at` 变化）后，旧观察记录失效，必须重新执行完整验证并生成新记录。
- 容器删除重建（`container_id` 与/或 `container_created` 变化）后，旧记录失效。
- 禁止修改/覆盖旧记录来冒充新观察。
- 写记录前必须再次 inspect 目标容器，确认容器仍运行且 ID、Created、StartedAt、实际镜像摘要未变化；期间发生重启/替换则失败 `container_changed_during_verification`。
- **二次 inspect 的证明边界**：二次 inspect 仅能证明“在第二次 inspect 的观察时刻，容器仍满足绑定条件”；无法保证第二次 inspect 返回后到记录写入完成之间容器绝对没有重启或被替换。因此 runtime record 被定义为**带明确观察时间（`observed_at`）的快照观察报告**，不是持续有效的实例证明。后续使用该记录时，使用方仍需确认当前容器的 `container_id`、`container_created`、`container_started_at` 与记录一致，必要时重新核实。
- `runtime_instance_id` 确定性派生算法冻结为：
  - 输入 UTF-8 字节序列为以下四行，行间使用单个 LF（`0x0A`）分隔，**末尾无尾随 LF**：
    ```text
    cloudflared-cache/runtime-instance/v1
    <container_id>
    <container_created>
    <container_started_at>
    ```
  - `<container_id>` 为 Docker inspect 返回并已校验的 64 位小写十六进制 ID。
  - `<container_created>` 与 `<container_started_at>` 使用 Docker inspect 返回的**原始字符串字节**（已通过 §6.2 格式与字符校验），不解析后重构、不重新格式化、不更改时区/精度/大小写。
  - 对上述完整字节序列计算 SHA-256，输出固定为 `sha256:<64 位小写十六进制>`（包含 `sha256:` 前缀）。
  - `runtime_instance_id` 是确定性实例标识；其唯一性保证范围仅限**当前 Docker daemon 的观察上下文**（同一 daemon 内以 container_id + created + started_at 绑定），**不承诺跨 Docker daemon 全局唯一**。`daemon_id` 是附加观察证据，不参与 v1 的 ID 计算。

---

## 7. 状态语义与记录输出

冻结以下三态词汇，避免混用：

| 状态 | 含义 | 出现位置 |
| --- | --- | --- |
| `verified` | Level 1 全部强制证据通过 | 最终 `runtime-instance-identity-record-v1` 的 `status`（唯一允许的最终记录状态） |
| `failed` | 至少一项强制验证失败 | 独立诊断输出 `runtime-identity-diagnostic-v1` 的 `status`；**不得**写入最终 runtime record |
| `not_collected` | 可选证据未采集，不代表通过或失败 | 可选证据字段；本阶段 `process_evidence` 必须为字面值 `"not_collected"`，`daemon_id` 未取得或格式不符时也使用该字面值 |

失败时不产生最终 runtime record 文件；可选产生不含敏感信息的结构化诊断输出，其文件名/输出路径与 schema 均必须与成功记录不同，防止被误用为 `verified` 证据。

### 7.1 成功记录输出文件操作契约（P1-4 / P2-1 冻结）

1. **父目录与路径**：输出父目录必须存在且可写；实现必须基于已校验/固定的目录路径（例如获取目录句柄后基于该目录执行创建与发布）进行操作，拒绝通过符号链接切换或不受信任的路径替换绕过检查；不得依赖未校验的相对路径或可变路径组件。
2. **临时文件创建**：成功记录必须先写入与最终目标同一目录下的唯一临时文件；临时文件必须排他创建（如 `O_CREAT|O_EXCL` 或等价 no-follow 排他创建），不得跟随已有符号链接，不得使用可预测且可被抢占的临时文件名；创建时即限制权限，临时文件与最终成功记录均仅当前用户可读写（如 `0600`），不授予组/其他用户写权限。写入完成后必须完成自身校验/序列化确认。
3. **最终发布**：必须采用 Linux 可用的原子 no-replace 发布方式（例如先 `link()` 临时文件到最终路径再删除临时文件，或 `renameat2(RENAME_NOREPLACE)` 等明确不覆盖语义）；不得退化为普通覆盖式 `rename`。若最终输出路径已存在（无论普通文件、符号链接、目录或其他类型）或在检查与发布之间被创建，必须失败 `output_exists` 且不覆盖；其他序列化/写入/发布失败使用 `output_failed`。输入阶段应尽早检查路径不存在，但发布阶段的 atomic no-replace 是最终保证。
4. **临时文件清理与规则**：
   - 发布前失败：未发布成功的临时文件必须清理；临时文件清理失败不得生成成功记录，仍按 `output_failed` 报告且不得以最终记录文件名残留。
   - 成功发布后：临时文件清理失败**不得**改变、删除或改写已经原子发布的成功记录及其有效状态；进程保持成功结果，但必须向 stderr 输出不含敏感信息的清理警告，且不得把临时文件残留描述为已验证记录。不得因清理失败删除目标记录或任何其他文件。
5. **失败与旧记录**：失败时不得生成、替换或发布新的成功记录；不得读取、修改或返回已存在的旧成功记录并将其当作本次验证结果。旧记录文件的存在不改变本次失败结论，调用者必须通过新输出路径区分每次观察。
6. **诊断输出**：诊断输出必须使用与成功记录不同的输出路径和 `runtime-identity-diagnostic-v1` schema，不得写入成功记录路径；可选提供失败诊断时，不因诊断输出失败而生成任何成功记录。
7. **持久性边界**：本阶段只保证原子可见性与 no-replace 不覆盖，不提供断电/崩溃后的完整持久性保证；v1 **不要求**对临时文件或父目录执行 `fsync`，也不把 `fsync` 作为验证通过条件。若实现选择执行 `fsync`，不得削弱或替代本节原子 no-replace 规则；本阶段不宣称崩溃一致性或断电持久性保证。

---

## 8. `runtime-instance-identity-record-v1` 字段契约

严格 JSON：拒绝重复 key（任意层级）、大小写别名/未知字段、缺失字段、错误类型、非法枚举、非法 digest；字段名精确匹配；字段集合封闭（v1 唯一清单即下表，实现不得自行扩展；新增字段须新 schema 版本与设计修订）；输出字段顺序与格式确定。

| 字段 | 类型/约束 | 说明 |
| --- | --- | --- |
| `record_version` | 固定 `"runtime-instance-identity-record-v1"` | schema 版本 |
| `status` | 固定 `"verified"` | 最终记录仅允许 verified |
| `generated_at` | UTC RFC3339 `YYYY-MM-DDTHH:MM:SSZ`（整秒、无小数秒、字面 `Z`） | 最终记录序列化写入前由验证器生成 |
| `runtime_instance_id` | `sha256:<64 位小写十六进制>` | 见 §6.3 派生算法 |
| `daemon_id` | 来自 Docker Engine Info 顶层 `ID` 的匹配 `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$` 字符串，或固定 `"not_collected"` | 不可用时必须为 `not_collected`；不参与 ID 计算、不影响 verified |
| `container_id` | 64 位小写十六进制 | 显式目标容器 |
| `container_created` | 通过 RFC3339/RFC3339Nano 校验、非零、无控制字符的原始字符串 | Docker `Created` 原值，保留原始字节，不重新格式化 |
| `container_started_at` | 通过 RFC3339/RFC3339Nano 校验、非零、无控制字符的原始字符串 | Docker `State.StartedAt` 原值，保留原始字节，不重新格式化 |
| `observed_at` | UTC RFC3339 `YYYY-MM-DDTHH:MM:SSZ`（整秒、无小数秒、字面 `Z`） | 第二次 inspect 成功完成后的观察时刻 |
| `image_identity_record_sha256` | `sha256:<64 位小写十六进制>` | 已验证 `image-identity.json` 原始字节摘要 |
| `image_digest` | `sha256:<64 位小写十六进制>` | ACC-2B-3 单平台 image manifest digest（非 index digest） |
| `image_config_digest` | `sha256:<64 位小写十六进制>` | OCI config digest / 实际镜像配置摘要 |
| `repository` | 满足 §4.2 ACC-2B-3 repository 语法的字符串 | 目标镜像仓库 |
| `image_reference` | 满足 §4.2 ACC-2B-3 reference 语法并与 `image_digest` 一致 | 仅显示/一致性核对 |
| `binary_path` | 固定 `"/usr/local/bin/cloudflared"` | 唯一核验逻辑路径（schema 常量） |
| `binary_resolved_path` | 固定等于 `binary_path`（即固定 `"/usr/local/bin/cloudflared"`） | 0.1 禁止 binary 路径上的任何符号链接，不再解析符号链接；保留字段并固定与 `binary_path` 同值 |
| `image_binary_sha256` | `sha256:<64 位小写十六进制>` | 镜像不可变文件系统 binary 摘要 |
| `image_binary_size` | 正整数（>0） | 镜像 binary 字节长度；必须等于 identity record 的 `binary.size` |
| `container_fs_binary_sha256` | `sha256:<64 位小写十六进制>` | 运行容器 merged filesystem binary 摘要 |
| `container_fs_binary_size` | 正整数（>0） | 运行容器 binary 字节长度；必须等于 `image_binary_size` |
| `process_evidence` | 固定 `"not_collected"` | Level 1 不采集进程级证据；v1 不接受其他值 |

**附加跨字段不变量**（必须与字段格式检查同时执行；违反任一项均 fail-closed，不得生成成功记录）：

- `binary_resolved_path` 必须等于 `binary_path`（不一致 `binary_path_invalid`）；
- `image_binary_sha256`/`image_binary_size` 必须分别等于已验 identity record 的 `binary.sha256`/`binary.size`（不一致 `image_binary_mismatch`）；
- `container_fs_binary_sha256`/`container_fs_binary_size` 必须分别等于 `image_binary_sha256`/`image_binary_size`（不一致 `container_fs_binary_mismatch`）；
- `image_reference` 解析出的 repo 必须等于 `repository`、digest 必须等于 `image_digest`（不一致 `identity_record_mismatch`）；
- `image_identity_record_sha256` 必须等于输入 `image-identity.json` 原始字节的 SHA-256（不一致 `identity_record_mismatch`）；
- `runtime_instance_id` 必须按 §6.3 从 `container_id`、`container_created`、`container_started_at` 复算一致（不一致 `identity_record_mismatch`）。

本 v1 schema 不保存 `archive_entry_path`、HEAD `PathStat` 原始值、实际采用的映射形式或 Docker Engine 版本三元组；这些属于验证时证据，不改变 record 字段集合；若未来需要写入 record，必须通过新 schema 版本与设计修订。

### 8.1 诊断输出 `runtime-identity-diagnostic-v1`

独立 schema，字段集合封闭（拒绝未知字段/重复 key/大小写别名），字段如下：

- `schema_version`: 固定 `"runtime-identity-diagnostic-v1"`；
- `status`: 固定 `"failed"`；
- `reason`: 白名单枚举（见 §9.3），表示主要操作失败原因；仅当没有其他操作失败、仅临时容器清理失败时 `reason` 才为 `"temporary_container_cleanup_failed"`；
- `observed_at`: UTC RFC3339 `YYYY-MM-DDTHH:MM:SSZ`（失败观察时刻）；
- `cleanup_error`: 可选字段；仅当临时容器已创建成功且清理失败时**必须**出现，固定为 `"temporary_container_cleanup_failed"`；临时容器未创建或未发生清理失败时**禁止**出现；
- `temporary_container_id_sha256`: `sha256:<64 位小写十六进制>`；仅当临时容器已创建成功且清理失败时**必须**出现（与 `reason` 的值无关），无清理对象或无清理失败时**禁止**出现，值为捕获到的完整临时 Container ID 的 SHA-256。

临时容器未成功创建时没有清理对象，不得出现 `cleanup_error` 或 `temporary_container_id_sha256`。临时容器创建成功后，其后任一主要操作失败（Mounts、路径类型、读取、归档校验、摘要校验等）均必须尝试清理：若主要操作失败与清理失败同时发生，`reason` 保留主要失败原因，`cleanup_error` 固定为 `"temporary_container_cleanup_failed"`，`temporary_container_id_sha256` 必须出现；若读取成功但清理失败，仍然判定失败、不生成 runtime record，`reason` 为 `"temporary_container_cleanup_failed"` 并包含 `cleanup_error` 与 `temporary_container_id_sha256`；仅当无其他失败、仅清理失败时，`reason` 为 `"temporary_container_cleanup_failed"`（同时包含 `cleanup_error` 与 `temporary_container_id_sha256`）。无清理失败时禁止出现 `cleanup_error` 和 `temporary_container_id_sha256`。诊断输出不设 `stage` 或其他自由扩展字段。诊断输出使用字段白名单，禁止输出完整容器/镜像 inspect JSON、环境变量、命令行、Authorization、token、Cookie、完整 query、非白名单 labels 或源站内部路径。诊断输出必须与成功 runtime record 使用不同文件名/输出路径与不同 schema，且必须与成功记录分离。

---

## 9. 检查顺序、环境约束与失败条件

### 9.1 检查顺序（任一失败立即 fail-closed）

**全局门禁（优先于以下流程）**：§5.4 设计阻断未解除前，验证器必须立即 fail-closed，不得进入任何可能产生成功结果的验证路径，不得生成、发布或返回 `status: verified` 的 runtime record。以下第 1–12 步仅作为阻断解除后的目标流程，不构成当前可执行或可验收的实施授权。

1. 输入格式校验：显式完整 Container ID（64 位小写十六进制）、引用/路径参数等；不接受自定义 binary 路径；输出路径必须不存在（否则 `output_exists`）；检查输出父目录存在且可写。
2. 验证 identity record / bundle 与其 binary 一致性（复用 ACC-2B-3 已验收路径）。
3. 取得目标 repository、`image.digest`、`image.config_digest`、`image.media_type`（必须为单平台允许集合）、期望 binary 与 labels；按 §4.2 语法核对 `image.reference`。
4. 在环境检查前按 §9.2 只解析一次实际生效的 Docker context/endpoint，验证为本地 Unix socket 后固定该 endpoint（固定 socket 路径）；后续第 5–12 步所有 Docker CLI 操作必须显式使用该固定 endpoint（如 `--host unix://<socket>`），所有直接 Docker Engine API 请求必须复用同一 socket；禁止后续重新解析 context、`DOCKER_CONTEXT`、`DOCKER_HOST` 或其他 endpoint 来源；无法证明每个操作均连接同一已验证 endpoint 时 fail-closed `runtime_environment_unsupported`。同时按 §9.2 执行客户端层与 daemon 层检查；错误码统一：明确识别为不支持平台（字段存在且类型正确但 OS 非 linux 或 Arch 非 amd64）→ `unsupported_platform`；环境字段缺失/类型错误/Docker Engine 身份无法确认/rootless 或 endpoint 不符合契约/API 协议或响应契约不符 → `runtime_environment_unsupported`；Docker Engine endpoint 不可建立连接 → `docker_unavailable`（已建立连接后的 API 协议、响应或环境契约错误按相应分类，不因阶段不同随意改码）。
5. Docker 可用性/权限检查：endpoint 不可建立连接使用 `docker_unavailable`（已建立连接后的 API 协议/响应/环境契约错误按 §9.3 分类）；按镜像配置摘要/Image ID 定位镜像（不存在 `image_not_found`）；校验实际 config digest 等于期望（不一致 `image_config_digest_mismatch`）。
6. 按 §4.2 精确匹配 `RepoDigests` 中目标 repository 与 `image.digest`（缺失/无目标条目 `registry_digest_unavailable`；条目语法错误 `registry_digest_entry_invalid`；有目标条目但 digest 不一致/冲突 `registry_digest_mismatch`）。
7. 按显式 Container ID inspect 目标容器：存在（否则 `container_not_found`）、运行中（否则 `container_not_running`）、`.Image` 等于 `image.config_digest`（否则 `container_image_mismatch`）；采集合法时间字段与 daemon 信息（否则 `container_observation_invalid`）。
8. 校验镜像配置 labels 与已验 record 一致（允许继承的额外 label；否则 `labels_mismatch`）。
9. 按 §5.2 在创建临时容器前先读取镜像配置对象并执行镜像 `Config.Volumes` 预检查（按固定 `binary_path` 判断覆盖或不可判定；覆盖/无法判定在创建临时容器前失败 `binary_path_invalid`）→ 通过后才允许 `docker create` 临时容器（创建失败 `temporary_container_create_failed`；未创建成功则无清理对象且不得出现清理错误字段）→ 临时容器创建成功后、任何 HEAD/GET archive 请求前，inspect 并检查临时容器实际 `Mounts` 对固定 `binary_path` 的覆盖、缺失/畸形或不可判定→`binary_path_invalid`，且不得发起任何 archive 请求 → 路径组件无符号链接/普通目录/普通文件检查处于 §5.4 设计阻断：HEAD PathStat 可能返回解析后目标的元数据，不能证明原路径无符号链接，阻断解除前不得作为通过证据且不得生成 `verified` record；若未来机制使用 HEAD/PathStat，其 wire 格式/Go `os.FileMode` 语义按 §5.1、失败分类按 §9.3 → 若未来授权机制包含路径元数据阶段与 GET 阶段，则元数据阶段后、GET 前再次检查临时容器 `Mounts` 对固定 `binary_path` 的覆盖或不可判定→`binary_path_invalid`，且不得发起 GET → 以 `path = binary_path`（等于 `binary_resolved_path`）请求原始 GET archive API 并按 §5.3 校验 `image_binary` 与 identity record 一致（传输/HTTP/流 I/O 失败 `image_binary_read_failed`；归档结构/资源/PAX/GNU/声明大小失败 `container_fs_binary_unstable`；不一致 `image_binary_mismatch`）→ 临时容器创建成功后的所有失败路径均必须尝试清理并遵守 §5.2/§8.1 清理规则（含主要失败与清理失败同时发生、以及读取成功但清理失败仍判定失败且不生成记录）。
10. 按 §5.3 在发起任何 HEAD/GET archive 请求前检查目标容器 `Mounts` 是否覆盖 `binary_path`/`binary_resolved_path`（覆盖或无法判定 `container_binary_path_mounted`）；路径组件无符号链接/普通目录/普通文件检查处于 §5.4 设计阻断：HEAD PathStat 不能证明原路径无符号链接，阻断解除前不得作为通过证据且不得生成 `verified` record；若未来机制使用 HEAD/PathStat，按 §5.1 的 wire/Go `os.FileMode` 语义解析并按 §9.3 分类；若未来机制包含路径元数据阶段与 GET 阶段，则元数据阶段后、GET 前再次检查目标容器 `Mounts`（覆盖或无法判定→`container_binary_path_mounted` 且不得发起 GET）；按 §5.3 以 `path = binary_path`（等于 `binary_resolved_path`）请求可由验证器直接解析原始归档流的 GET Docker Engine archive API，并通过精确匹配当前 `(Platform.Name, ApiVersion, Version)` 的真实 Engine fixture 校验该版本实际观察到的路径映射形式之一（当前版本只接受其真实 fixture 证明的映射形式，不要求同版本产生全部三种），验证器自行流式解析原始 tar：校验普通文件类型、PAX/GNU 元数据生效、无链接/重复/额外数据条目、合法结束标记、无非法尾随数据、声明大小/实际读取字节数/预期 size 及资源上限；仅 `docker cp` 复制成功不得视为通过；GET Docker API 请求失败/连接中断/HTTP 非成功响应/响应流传输层 I/O 错误→`container_fs_binary_read_failed`（即使已收到部分 tar 字节）；必须确认 HTTP 响应体读取正常完成（正常 EOF）后才判定归档截断：正常结束后 tar header/声明数据块/结束标记缺失或截断→`container_fs_binary_unstable`；映射违规/链接/重复/额外数据条目等→`binary_path_invalid`；格式/元数据/尾随/大小不符/资源上限（含 `binary.size + 1 MiB` 计算无法安全完成）等→`container_fs_binary_unstable`；并与 `image_binary` 比较（不一致 `container_fs_binary_mismatch`）。
11. 再次 inspect 目标容器：确认仍运行且 `.Id`、`Created`、`StartedAt`、实际镜像摘要未变化（否则 `container_changed_during_verification`）；随后取验证器 UTC 时间作为 `observed_at`（整秒 RFC3339 `...Z`）。
12. 在最终序列化写入前取验证器 UTC 时间作为 `generated_at`（整秒 RFC3339 `...Z`），生成 `runtime-instance-identity-record-v1`（`status: verified`）；按 §7.1 原子发布，目标已存在使用 `output_exists`，其他序列化/写入/发布失败使用 `output_failed`。

### 9.2 受支持 Docker Engine 环境契约（P1-2 冻结）

环境识别分两层，均要求明确、可验证的证据；任何字段缺失、类型错误、值不在允许集合或无法确证均 fail-closed。

**客户端层（Docker CLI context/endpoint 信息）**：

1. 必须在任何其他 Docker 操作（包括环境检查）之前**只解析一次**实际生效的 Docker CLI context/endpoint（考虑 `DOCKER_CONTEXT`、`DOCKER_HOST`、当前 context 配置等）；解析得到本地 Unix socket endpoint 后固定该 socket 路径；无法解析时失败 `runtime_environment_unsupported`。
2. endpoint 必须是本地 Unix domain socket（`unix://` 指向本地绝对 socket 路径）；拒绝 remote/named 非本地 context、`tcp://`、`ssh://`、`npipe://`、`http://`、`https://` 或其他网络/远程 endpoint。
3. 固定后，后续所有 Docker CLI 操作必须显式指定该固定 endpoint（例如每个 CLI 调用传入 `--host unix://<socket>` 或等价的显式 endpoint 参数），所有直接 Docker Engine API 客户端必须复用同一 socket；禁止在任何后续步骤重新读取或解析 Docker context、`DOCKER_CONTEXT`、`DOCKER_HOST` 或其他 endpoint 来源；无法固定或无法证明每个操作均连接同一已验证 endpoint 时，fail-closed 使用 `runtime_environment_unsupported`。
4. 客户端 endpoint 检查仅确认客户端配置的 endpoint 类型和本地 socket 路径，不提供 socket 后端 daemon 物理位置的独立证明（见 §10）。固定 socket 路径也不证明 socket 对象在整个验证期间未被替换；socket 代理或转发可能连接不同 daemon。可选 `daemon_id` 仅作为观察信息，不是独立身份认证。本阶段不引入复杂 socket 监控、inode 管理或连接目标独立证明机制。错误码边界：Docker Engine endpoint 不可建立连接使用 `docker_unavailable`；固定后已建立连接发生的 API 协议、响应或环境契约错误按 §9.3 分类；后续请求不得重新解析或切换 endpoint。

**daemon 层（Docker Engine API 响应）**：

1. 支持版本范围：Docker Engine API version ≥ 1.41（Docker Engine 20.10 及以后）的 Linux/amd64 Docker Engine，且必须满足以下全部字段契约；任何字段缺失、类型错误或值不符即判定不支持，不使用宽松匹配与猜测。
   - 下限与 rootless 检测依据：Docker API 变更记录说明 rootless 模式会在 `/info` 的 `SecurityOptions` 中加入 `name=rootless` 标记，该行为不受 API 版本协商限制；本阶段依赖 `/version` 的 `Platform`/`Components` 与 `/info` 的 `SecurityOptions` 字段契约，因此以 API ≥1.41 作为支持下限，低于该下限或无法取得上述字段的环境视为不支持。
   - **HEAD/PathStat 与设计阻断**：当前没有任何已确认支持的具体 Docker Engine 版本；§5.4 阻断解除前，即使存在真实 HEAD/PathStat fixture，也不得将 HEAD 返回的解析后目标类型当作路径无符号链接证明。若未来机制仍需 HEAD/PathStat，当前 `(Platform.Name, ApiVersion, Version)` 必须有 §12 要求的真实 fixture（记录真实 wire JSON、Go `os.FileMode` 数值、对普通目录/普通文件/中间符号链接/最终符号链接请求的观察行为），缺失或无法确认时 fail-closed `runtime_environment_unsupported`。不得假设 Docker HEAD 提供通用、跨版本、完整的 `lstat` 保证。
2. `GET /version`（JSON）必须满足：
   - `Platform` 为对象，`Platform.Name` 为字符串且严格属于允许集合：`"Docker Engine"`、`"Docker Engine - Community"`、`"Docker Engine - Enterprise"`；其他任何值（包括 `"Podman Engine"`、未知发行版后缀、大小写变体、前缀/包含匹配）一律拒绝；不得用前缀/包含/模糊匹配；若某个受支持真实 Docker 版本报告列表外精确值，必须通过设计修订与真实 fixture 加入，不能放宽运行时匹配；缺失、类型错误、不在允许集合或无法确证均为 `runtime_environment_unsupported`。
   - `Components` 为数组，且至少包含一个对象的 `Name` 为字符串 `"Engine"` 且 `Version` 为非空字符串；缺失、类型错误或无此组件一律为 `runtime_environment_unsupported`。
   - `Os` 与 `Arch` 必须存在且为 JSON 字符串；缺失或类型错误为 `runtime_environment_unsupported`。当二者为合法字符串但 `Os != "linux"` 或 `Arch != "amd64"` 时为 `unsupported_platform`。
   - `Version` 与非空字符串 `ApiVersion` 存在；`ApiVersion` 必须可解析为 `<major>.<minor>`，且 `major > 1` 或 (`major == 1` 且 `minor >= 41`)；无法解析、缺失或低于下限均为 `runtime_environment_unsupported`。
3. `GET /info`（JSON）必须满足：
   - `OSType` 与 `Architecture` 必须存在且为 JSON 字符串；缺失或类型错误为 `runtime_environment_unsupported`。当二者为合法字符串但 `OSType != "linux"` 或 `Architecture` 不在精确集合 `{"x86_64", "amd64"}` 时为 `unsupported_platform`。
   - `SecurityOptions` 字段必须存在且为 JSON 字符串数组；任一元素等于 `"name=rootless"` 或 `"rootless"`（大小写敏感精确匹配）一律拒绝；字段缺失、非数组或含非字符串元素一律为 `runtime_environment_unsupported`。只有在 `SecurityOptions` 存在、为合法字符串数组且不包含上述 rootless 标记时，才视为非 rootless。
   - 不得从字段缺失、类型错误、socket 路径、运行用户或 hostname 推断 rootless；不得要求或读取不存在的 `/info.Rootless` 字段。
   - `ID` 字段按 §6.2 用于 `daemon_id`（可为缺失/格式不符 → `not_collected`），不影响环境支持判定与 `verified`。
4. `/version`、`/info` 以及后续所有镜像/容器 inspect、HEAD/GET archive 与 copy、create/remove 操作必须使用上述固定 endpoint；`/version` 与 `/info` 必须来自同一固定 daemon endpoint；任一请求失败或响应非合法 JSON 一律拒绝。
5. 已知且明确标识为非 Docker Engine 的兼容实现必须被拒绝，例如 `/version` 的 `Platform.Name` 为 `"Podman Engine"`、缺少 `Components` 中 `Name == "Engine"` 等；必须具备明确负向测试。该检查属于 **API 声明身份筛选**，依赖 daemon 自报字段，不构成对 daemon 实现身份的独立认证，不能保证拒绝所有可能模拟 Docker API 身份字段的兼容实现或代理。

### 9.3 失败原因枚举（诊断输出，稳定分类）

`input_invalid`、`identity_bundle_invalid`、`identity_record_mismatch`、`unsupported_platform`、`runtime_environment_unsupported`、`docker_unavailable`、`image_not_found`、`image_config_digest_mismatch`、`registry_digest_entry_invalid`、`registry_digest_unavailable`、`registry_digest_mismatch`、`container_not_found`、`container_not_running`、`container_image_mismatch`、`container_observation_invalid`、`container_binary_path_mounted`、`container_changed_during_verification`、`labels_mismatch`、`binary_path_invalid`、`temporary_container_create_failed`、`image_binary_read_failed`、`image_binary_mismatch`、`temporary_container_cleanup_failed`、`container_fs_binary_read_failed`、`container_fs_binary_unstable`、`container_fs_binary_mismatch`、`output_exists`、`output_failed`。

对应关系要点：

- `RepoDigests` 缺失/为空/无目标 repository 条目：`registry_digest_unavailable`。
- 任一条目无法解析或不符合 §4.2 repository/reference/digest 语法：`registry_digest_entry_invalid`。
- 目标 repository 条目 digest 不一致、多个目标条目冲突、或为 index/其他对象 digest：`registry_digest_mismatch`。
- 目标容器任何 Mount 覆盖 `binary_path`/`binary_resolved_path`（含父目录挂载、`/` 挂载）或挂载信息无法可靠判定（无论在初始检查还是 HEAD 后复查）：`container_binary_path_mounted`。
- 已观察到 binary 路径违规（任一组件为符号链接、缺失、中间组件非普通目录、最终非普通文件、类型不符合要求、`binary_resolved_path` 与 `binary_path` 不一致、镜像来源无法证明）：`binary_path_invalid`。因当前环境/API/fixture 不足而无法取得所需路径类型证据：`runtime_environment_unsupported`。路径组件无符号链接检查当前为 §5.4 全局设计阻断：当前机制本身无法证明路径无符号链接时按 §5.4 处理，不得生成 `verified` record。
- HEAD PathStat 请求错误分类（仅适用于 HEAD，复用既有错误码，不新增错误码）：Docker socket 连接失败 → `docker_unavailable`；HTTP 404 仅在已确认容器仍存在且 Docker 响应明确表明请求路径不存在时归为 `binary_path_invalid`，已确认容器不存在 → `container_not_found`，仅收到 HTTP 404 且无法区分资源不存在还是路径不存在时不得直接判定 `binary_path_invalid`、应按实际可取得证据分类且无法确证时使用 `runtime_environment_unsupported`；其他 HTTP 非成功响应 → `runtime_environment_unsupported`；响应头缺失、Base64 错误、JSON 解析错误（含重复 key/未知字段/大小写别名）、必需 wire 字段缺失或类型错误、`mtime` 格式无效 → `runtime_environment_unsupported`；`mode` 按 Go `os.FileMode` 判断为不允许的目录/普通文件/符号链接/其他特殊类型 → `binary_path_invalid`；非空 `linkTarget` 观察到链接 → `binary_path_invalid`；当前版本缺少真实 fixture → `runtime_environment_unsupported`；`name` 仅为条目名称，不作为完整路径身份，不凭 `name`/basename 相等通过或判失败。
- GET archive 请求的 HTTP 非成功响应、传输层及流读取失败不适用上述 HEAD PathStat HTTP 分类：镜像侧统一按 `image_binary_read_failed`，目标容器侧统一按 `container_fs_binary_read_failed`；镜像侧归档结构/资源失败复用 `container_fs_binary_unstable`，最终 hash/size 与 record 不一致分别按 `image_binary_mismatch`/`container_fs_binary_mismatch`。
- 错误码统一：明确识别为不支持平台（`/version` 的 `Os`/`Arch` 或 `/info` 的 `OSType`/`Architecture` 字段存在且类型正确，但 OS/Arch 不属于 Linux/amd64）→ `unsupported_platform`；环境字段缺失、类型错误、Docker Engine 身份/API 版本/rootless/endpoint/API 协议或响应契约不符或无法确证 → `runtime_environment_unsupported`；Docker Engine endpoint 不可建立连接 → `docker_unavailable`（已建立连接后的 API 协议、响应或环境契约错误按相应分类，不因发生阶段不同随意改码；GET archive 传输层错误仍按 `container_fs_binary_read_failed`/`image_binary_read_failed`）。同一环境错误不得在不同阶段返回不一致错误码。
- 设计阻断：Docker Archive API 无法证明路径上不存在任何符号链接（见 §5.4）；阻断解除前任何环境不得生成 `verified` record，且当前没有已确认支持的具体 Docker Engine 版本。
- 镜像 `Config.Volumes` 预检查（创建临时容器前，按固定 `binary_path` 判断）覆盖或无法判定覆盖、临时容器创建后任何 HEAD/GET archive 请求前的实际 `Mounts` 检查或路径元数据阶段后、GET 前的再次 `Mounts` 检查覆盖、缺失/畸形或不可判定：`binary_path_invalid`。
- 容器 binary 有限 archive stream 检测失败分类按 §5.3 优先级：Docker API 请求失败/连接中断/HTTP 非成功响应/响应流传输层 I/O 错误（即使已收到部分 tar 字节）→ `container_fs_binary_read_failed`；HTTP 响应体正常 EOF 后 tar 结构不完整、截断、缺结束标记、格式/PAX/GNU 元数据错误、非法尾随数据、资源上限超限或无法执行检测 → `container_fs_binary_unstable`；完整可解析归档的条目路径/类型/重复/额外条目/映射违规 → `binary_path_invalid`；归档检查通过但 SHA-256/大小与 `image_binary` 不一致 → `container_fs_binary_mismatch`。
- 非受支持 Docker Engine 环境（`/version` 平台标识/组件/OS/Arch/API 版本不符、`/info` `OSType`/`Architecture`/`SecurityOptions` 不符或缺失、rootless 标记存在、客户端 context/endpoint 不符或无法确证）：`runtime_environment_unsupported`；其中仅字段存在且类型正确但 OS/Arch 明确不属于 Linux/amd64 的情形为 `unsupported_platform`。
- 临时读取容器：未创建成功时无清理对象且不得出现 `cleanup_error`/`temporary_container_id_sha256`；创建成功后所有后续失败路径（Mounts、路径类型、读取、归档校验、摘要校验等）均必须尝试清理。主要失败与清理失败同时发生：`reason` 保留主要失败，`cleanup_error` 固定 `"temporary_container_cleanup_failed"` 且 `temporary_container_id_sha256` 必须出现；读取成功但清理失败：仍判定失败、不生成 runtime record，`reason` 为 `temporary_container_cleanup_failed` 并含 `cleanup_error` 与 ID 摘要；仅当无其他失败、仅清理失败时 `reason` 为 `temporary_container_cleanup_failed`；无清理失败时禁止 `cleanup_error` 与 `temporary_container_id_sha256`。镜像侧 archive 结构/资源失败复用 `container_fs_binary_unstable`，传输/HTTP/流 I/O 失败使用 `image_binary_read_failed`，最终 hash/size 与 record 不一致使用 `image_binary_mismatch`。
- 输出目标路径已存在（含竞态中已出现）：`output_exists`；其他输出失败：`output_failed`。

---

## 10. 信任边界与限制

1. **Docker socket 权限**：验证器依赖 Docker Engine API/socket，属于宿主机高权限信任边界；只读命令不等于权限只读，也不是安全沙箱。部署者需自行控制调用权限与运行环境。
2. **观察报告性质**：runtime record 是本地/CI 环境在 `observed_at` 时刻的快照观察报告，不是数字签名、远程证明或独立供应链证明；不证明 CI runner、宿主机或 Docker daemon 未被攻陷，也不能替代 cosign/SLSA/SBOM。
3. **镜像与进程差异及有限检测限制**：`image_binary` 与 `container_fs_binary` 一致不代表运行进程使用该文件；`process_evidence` 为 `not_collected`。首期读取使用可由验证器直接解析原始归档流的 Docker Engine archive API（或能证明具备同等完整检查能力的等价机制），仅凭 `docker cp` 复制成功不得作为通过证据；返回的是 daemon 生成的归档/数据流，不是容器内部真实文件描述符；本阶段不提供容器内真实 FD、容器内 `fstat`、同一 inode/device 前后比较或一致性快照保证。§5.3 的单次归档数据流 + 条目类型/声明大小/实际读取字节数/大小校验只是有限检测，即使全部通过也不能证明内容稳定或排除归档生成期间的 TOCTOU。容器可写层其他未核验文件、运行时注入与进程执行状态不在 Level 1 证明范围；目标 binary 路径被任何 Mount 覆盖直接失败（§5.3）。
4. **Docker Image ID 与 Registry digest 边界**：本地 Image ID 与 `image.config_digest` 对应，不得宣称为 Registry manifest digest；Registry 身份由单平台 `image.digest`（非 index digest）与 `RepoDigests` 精确匹配保证；不做 index ↔ 平台 manifest 的任何自动转换。
5. **标签与名称边界**：镜像 tag、容器名、容器配置 labels 均不作为 `verified` 证据；tag 仅显示。
6. **环境识别边界**：客户端 context/endpoint 信息与 daemon API 响应分别验证，客户端 context 不属于 daemon 身份属性；验证器确认的只是客户端配置的 endpoint 类型和本地 Unix socket 路径，**不提供 socket 后端 daemon 物理位置的独立证明**（socket 可能由代理/转发提供）；socket 所属进程、权限、宿主机完整性与隔离性属于部署信任边界。`/version` 的 `Platform.Name`/`Components` 与 `/info` 的 `SecurityOptions` 均为 daemon API 自报字段，只能筛选已知明确标识为非 Docker Engine 的实现（如 Podman 兼容 API 的 `Podman Engine` 或缺少 Engine 组件），**属于 API 声明身份筛选，不是不可伪造的身份凭证或独立实现认证**，不能保证一定识别真实 Docker Engine，也不能保证拒绝所有模拟 Docker API 身份字段的兼容实现或代理。rootless 判定仅依据 `SecurityOptions` 中的 rootless 标记；不得从字段缺失/类型错误、socket 路径、运行用户或 hostname 推断。无法可靠确证 Docker Engine、本地 Unix endpoint、Linux/amd64、非 rootless 时 fail-closed，不假设通过。固定 socket 路径不证明 socket 对象在验证期间未被替换，也不排除代理/转发到不同 daemon；可选 `daemon_id` 仅作为观察信息，不是独立身份认证；不引入复杂 socket 监控或 inode 管理机制。错误码边界：`docker_unavailable` 仅表示 Docker Engine endpoint 不可建立连接；已建立连接后的 API 协议、响应或环境契约错误按 §9.3 对应分类。
7. **时间语义与快照限制**：`observed_at`/`generated_at` 使用验证器 UTC 时钟（整秒 RFC3339 `...Z`）；Docker `Created`/`StartedAt` 仅通过格式校验后保留原始字符串参与绑定，不重新格式化。二次 inspect 仅证明该观察时刻满足绑定，无法消除 inspect 之后到记录写入之间的竞态；记录不提供独立可信时间戳证明，使用方须确认当前实例与记录一致或重新核实。
8. **多实例边界**：必须显式 Container ID；不自动选择，避免错误关联。
9. **输出生命周期边界**：成功记录只做原子 no-replace 发布；已有路径拒绝覆盖；失败不生成新记录也不把旧记录视为本次结果；诊断与成功记录路径/schema 分离；本阶段只保证原子可见性，不保证断电持久性，不要求 `fsync`。
10. **证据分层**：fake/模拟测试只证明校验逻辑；真实 Docker CLI/daemon 样本必须记录命令、版本、时间、来源与 SHA-256；真实 Docker daemon/CI/Registry/生产环境验证需单独授权，三者不得互相替代；真实 `RepoDigests` 对象语义必须有真实采集证据，人工构造字符串不构成语义兼容证明；缺真实 Engine fixture 时保留证据缺口；当前没有任何已经证实支持的具体 Docker Engine 版本，不得宣称 Docker Engine 兼容性已验证。
11. **既有基准不变**：不修改 ACC-2B-3 已 Accepted 的 `build-input-manifest-v1`、`image-identity-record-v1`、`buildmanifest` 或既有验收结论。
12. **HEAD PathStat、路径类型与设计阻断**：Docker Engine Archive API 对请求路径可能解析/跟随符号链接，HEAD `X-Docker-Container-Path-Stat` 返回目标元数据，不能证明请求路径或其组件本身不是符号链接；GET archive 读取目标内容同样不能证明。`mode` 为 Go `os.FileMode` 数值（非 POSIX `st_mode`；目录/普通文件/符号链接按 Go `os.ModeType`/`os.ModeDir`/`os.ModeSymlink` 判断，权限位不定义类型）；`linkTarget` 为空/缺省、`name`（仅条目名称）均不构成无符号链接证明。不得使用 `linkTarget` 解析符号链接；不得假设 Docker HEAD 提供通用/跨版本/完整 `lstat` 保证。当前 0.1 无可行、可验证且不过度复杂的替代机制，路径无符号链接要求为 **设计阻断**（§5.4）；阻断解除前不得生成 `verified` 记录，不得自动放宽安全目标或引入 Level 2/容器内执行/宿主机文件系统探测。

---

## 11. 测试矩阵（设计阶段要求，实施后执行）

| 类别 | 覆盖要求 |
| --- | --- |
| 严格 JSON | record/诊断 schema：顶层与嵌套重复 key、大小写别名、未知字段、缺失字段、错误类型、非法枚举、非法 digest、`process_evidence` 非 `not_collected` 拒绝、`binary_path` 非固定常量拒绝、`binary_resolved_path` 不等于 `binary_path` 拒绝为 `binary_path_invalid`、`daemon_id` 非法格式拒绝为 `not_collected`；诊断禁止未知字段与 `stage`；`cleanup_error` 仅当临时容器已创建成功且清理失败时出现且值固定 `"temporary_container_cleanup_failed"`，未创建容器或无清理失败时出现即拒绝；`temporary_container_id_sha256` 仅在临时容器已创建成功且清理失败时必须出现，无清理对象或无清理失败时禁止出现；字段集合封闭；确定性字段顺序/序列化 |
| 上游验证 | identity record/bundle 篡改、缺失、重复、非法字段拒绝；不新增第二套解析器；record `image.media_type` 非单平台白名单拒绝；确认读取的是 record 实际字段 `image.media_type` 而非 raw manifest 临时值；record `image.reference` 非法或 digest 与 `image_digest` 不一致→`identity_record_mismatch` |
| digest 对象语义与证据 | `image_digest` 定义为单平台 manifest digest；index digest 不被接受/不自动映射；合成 fixture 仅测解析/比较分支；真实 Engine `RepoDigests` 语义样本需记录命令/版本/时间/来源/原始字节与 SHA-256；缺真实样本时保留证据缺口，测试报告不得宣称真实 Engine 兼容 |
| digest 映射 | `image_digest` 与 Image ID 混用拒绝；`image.config_digest` 与 `container.Image`/实际 config digest 不一致拒绝 |
| repository/reference 语法 | 与 ACC-2B-3 `validRepo`/`validImageReference` 等价的正向/负向 fixture：允许字符 `[A-Za-z0-9._/-]`、长度 ≤256、无首尾 `/`、无 `//`、无 `..`、无冒号/端口/tag/scheme/`@`/空白/控制字符；reference 恰好一个 `@` 且 digest 为 `sha256:`+64 位小写十六进制；大小写按字节精确比较不折叠 |
| RepoDigests 匹配 | 精确 target repository 匹配通过；其他合法 repository 条目被忽略不产生冲突；任意畸形/不符合语法条目（缺 `@`、额外 `@`、非法 digest、空 repo、端口、tag、scheme、空段、`..`、非法字符）→ `registry_digest_entry_invalid`（不静默忽略）；缺失/空/无目标条目→`registry_digest_unavailable`；目标条目 digest 不一致或冲突→`registry_digest_mismatch`；index/其他对象 digest→`registry_digest_mismatch`；不做别名重写/子串匹配/大小写折叠 |
| binary 路径身份与类型限制 | 固定常量 `/usr/local/bin/cloudflared`；调用者自定义路径被拒绝/忽略；镜像与容器使用同一逻辑路径；`/`、`/usr`、`/usr/local`、`/usr/local/bin` 必须为普通目录，最终 `cloudflared` 必须为普通文件；**0.1 禁止任何符号链接**：中间组件或最终 binary 为绝对/相对符号链接均→`binary_path_invalid`；缺失、中间组件非目录、最终非普通文件、类型无法判定→`binary_path_invalid`；`binary_resolved_path` 必须等于 `binary_path`（不一致→`binary_path_invalid`）；不进行任何符号链接解析，不声称证明链接目标；§5.4 设计阻断未解除前不得生成 `verified` record |
| HEAD PathStat 与路径类型检查（设计阻断） | 逐一请求 `/usr`、`/usr/local`、`/usr/local/bin`、`/usr/local/bin/cloudflared` 的 HEAD archive；wire JSON 严格使用小写实际 key `name`/`size`/`mode`/`mtime`/`linkTarget`，拒绝 `Name`/`Mode`/`Size`/`Mtime`/`LinkTarget` 等大小写别名、重复 key、未知字段、缺失必需字段、类型错误；`mtime` 需可按 RFC3339/RFC3339Nano 解析；`mode` 按 Go `os.FileMode` 数值解释：目录 `mode&os.ModeType == os.ModeDir`、普通文件 `mode&os.ModeType == 0`、`mode&os.ModeSymlink != 0` 拒绝、设备/字符设备/管道/Socket/`ModeIrregular` 等其他类型拒绝、权限位与 setuid/setgid/sticky 不定义类型，禁止使用 POSIX `0o170000`/`0o040000`/`0o100000`/`0o120000` 类型位和对应旧 fixture；`name` 仅条目名称，不得要求等于完整绝对路径、不得用 basename/name 证明路径身份或推导中间组件；`linkTarget` 缺省/空不证明无链接、非空拒绝且不得用于解析；普通目录与普通文件正向通过（仅针对 PathStat 解析语义）；HEAD 返回解析后目标类型不能证明路径组件无符号链接，`mode` 无 `ModeSymlink` 或 `linkTarget` 为空均不得视为无链接证明；缺少真实 fixture→`runtime_environment_unsupported`；§5.4 设计阻断测试：阻断解除前任何 HEAD PathStat 成功结果不得生成 `verified` record；合成 fixture 仅验证解析分支；HEAD PathStat 失败分类按 §9.3（仅 HEAD：socket→`docker_unavailable`；HTTP 404 仅在已确认容器仍存在且响应明确表明路径不存在→`binary_path_invalid`，已确认容器不存在→`container_not_found`，仅 404 无法区分→按实际可取得证据分类、无法确证→`runtime_environment_unsupported`；其他 HTTP/header/Base64/JSON/字段/类型错误→`runtime_environment_unsupported`；Go Mode 类型不允许/非空 linkTarget→`binary_path_invalid`），GET archive 的 HTTP/传输/流读取失败按镜像侧 `image_binary_read_failed` 或容器侧 `container_fs_binary_read_failed` 分类、不适用 HEAD HTTP 分类；这些测试/真实 fixture 仅用于 API 行为研究与解析器验证，不能作为解除 §5.4 阻断的验收条件，也不能验证原始路径或中间组件无符号链接，或证明 HEAD 返回的普通文件类型意味着请求路径本身是普通文件 |
| 镜像 binary 读取与 Volume 预检查 | 来源必须为镜像不可变文件系统；0.1 **仅允许**“以已验证 `image.config_digest`/Image ID 创建未启动临时容器 + 原始 GET archive API 读取”（HEAD PathStat 仅作 API 证据能力评估，不能证明路径无符号链接，见 §5.4 设计阻断），不保留直接读取镜像层的分支；镜像 `Config.Volumes` 预检查在任何 `docker create` 前按固定 `binary_path` 执行：destination 精确路径、父目录、`/` 覆盖 `binary_path` 或畸形/不可判定均→`binary_path_invalid`，且测试证明无 create 调用；无关 Volume 允许；临时容器仅 create、不 start、不运行 entrypoint/服务；禁止 bind/volume/tmpfs/宿主机目录/Docker socket/volumes-from；禁止 privileged/host PID/host network/额外 capabilities/devices；创建成功后、任何 HEAD/GET archive 请求前先 inspect 实际 `Mounts` 并按固定 `binary_path` 检查，覆盖/缺失/畸形/不可判定→`binary_path_invalid` 且测试证明未发起 HEAD/GET；路径组件无符号链接检查处于 §5.4 设计阻断（HEAD PathStat 返回解析后目标元数据，不能作为通过证据；阻断解除前不得生成 `verified` record；若未来机制使用 HEAD，wire/Go FileMode 解析按 §5.1、失败分类按 §9.3，缺 fixture→`runtime_environment_unsupported`）；若未来授权机制包含路径元数据阶段与 GET 阶段，则元数据阶段后、GET 前再次检查临时容器 `Mounts`（覆盖/不可判定→`binary_path_invalid` 且未发起 GET）；读取请求 `path = binary_path`（等于 `binary_resolved_path`）并复用 §5.3 第 7 条原始归档解析/条目路径映射/精确版本三元组 fixture/资源上限/失败分类，测试覆盖镜像侧 archive 解析与路径映射失败；仅 `docker cp` 复制成功不得视为通过；创建失败→`temporary_container_create_failed`，传输/HTTP/流 I/O→`image_binary_read_failed`，归档结构/资源/PAX/GNU/声明大小→`container_fs_binary_unstable`，路径/链接/Volumes/Mounts 违规→`binary_path_invalid`，与 record 不一致→`image_binary_mismatch`；清理使用捕获完整临时 Container ID，不通过名称/tag 清理，不删除目标或其他容器；清理失败诊断仅含 `temporary_container_id_sha256`、不含完整 inspect JSON；完整清理组合：未创建容器禁止 `cleanup_error`/ID 摘要；创建成功后任一失败路径均尝试清理；主要失败+清理失败时 `reason` 保留主要失败、`cleanup_error` 固定 `"temporary_container_cleanup_failed"`、`temporary_container_id_sha256` 必现；读取成功但清理失败时仍失败、不生成成功记录，`reason = temporary_container_cleanup_failed` 并含 `cleanup_error`/ID 摘要；仅清理失败时 `reason` 为 `temporary_container_cleanup_failed`；无清理失败禁止两字段；镜像 binary 篡改/大小变化→`image_binary_mismatch` |
| 容器 fs binary 与 Mounts/顺序 | 无 Mount 或无关 Mount 允许；精确路径 Mount、父目录 Mount（`/usr/local/bin`、`/usr/local`）、`/` Mount、bind/volume/tmpfs、多个 Mount 中任一覆盖→`container_binary_path_mounted`；Mounts 缺失/畸形/相对/`..`/无 Destination/不可判定→`container_binary_path_mounted`；覆盖但内容哈希相同仍失败；**顺序**：发起任何 HEAD/GET archive 请求前先检查 Mounts，失败时不得发起任何 HEAD/GET archive 请求；路径无符号链接检查为 §5.4 设计阻断（HEAD PathStat 不能证明无符号链接，阻断解除前不得生成 `verified` record；若未来机制使用 HEAD，按 §5.1 wire/Go `os.FileMode` 解析与 §9.3 失败分类，缺 fixture→`runtime_environment_unsupported`）；若未来授权机制包含路径元数据阶段与 GET 阶段，则元数据阶段后、GET 前再次检查 Mounts，失败不得发起 GET；有限 archive stream 检测：首期使用请求 `path = binary_path`（等于 `binary_resolved_path`）且可由验证器直接解析原始归档流的 GET Docker Engine archive API（或能证明具备同等完整检查能力的等价机制），仅 `docker cp` 复制成功不得视为通过；验证器自行流式解析原始 tar 条目并检查映射（候选形式为绝对精确/根相对精确/basename，均相对 `binary_path`；每个精确 `(Platform.Name, ApiVersion, Version)` 三元组的真实 fixture 只需记录该版本实际观察到的路径映射形式（可为一种或多种，不要求全部三种），验证器只接受当前版本真实 fixture 证明的映射形式，fixture 含原始 archive 响应字节、大小/SHA-256、平台/API/版本原始值与请求路径；不得跨版本继承；当前版本无任何映射被 fixture 证明则 fail-closed；合成 fixture 只测试解析器其他格式，不作为真实兼容证据；中间组件类型证据受 §5.4 阻断限制，不得从 GET 归档 fixture 推断）；校验条目类型/PAX/GNU 元数据生效/重复条目/额外数据条目/结束标记/尾随数据/声明大小/实际字节数/预期 size/资源上限（最大 `binary.size + 1 MiB` 使用与实现整数类型匹配的溢出安全加法，读取前完成溢出检查；最多 16 个 tar 条目/头、扩展头累计 ≤64 KiB）；正常原始归档流通过；结束标记前第二个数据条目/重复目标条目/额外非目标数据条目/映射或规范化失败/链接/非普通文件/无法唯一识别→`binary_path_invalid`；结束标记后非零尾随数据或额外 tar 数据结构/格式损坏/PAX/GNU 畸形冲突/稀疏文件/校验和错误/大小不符/资源上限超限/无法执行解析检查→`container_fs_binary_unstable`；GET Docker API 请求失败/HTTP 非成功/响应流传输 I/O 中断（即使已收到部分 tar 字节）→`container_fs_binary_read_failed`；必须确认 HTTP 响应体正常结束（正常 EOF）后才将 tar header/数据块/结束标记缺失或截断归为 `container_fs_binary_unstable`；与镜像 binary 不一致→`container_fs_binary_mismatch`；测试必须覆盖原始归档流、每版本实际观察到的映射形式及 fixture 版本精确匹配/未覆盖版本拒绝、其他目录相同 basename 拒绝、重复条目、结束标记前额外条目、结束标记后尾随数据/额外结构、错误类型/链接、PAX/GNU 长路径、白名单外键（含 `x.size`/`g.path`/未知键）、同一 `x` 头重复无害元数据键、多个扩展头对同一无害键重复声明或冲突值、`x.path` 与 GNU `L` 同时作用于同一目标条目、元数据头后无对应条目、稀疏文件、校验和错误、大小不符、截断流、缺结束标记及资源上限；HTTP 非成功与传输 I/O 中断即使已有部分 tar 字节→`container_fs_binary_read_failed` 且不生成成功记录；HTTP 正常 EOF 后 tar 截断→`container_fs_binary_unstable`；溢出检查在读取归档前完成且不发生回绕、不启动超限读取（接近实现整数类型上限的 `binary.size`）；测试使用 archive/stream fixture，不模拟容器内真实 FD/fstat/inode 对比；不把检测通过宣称为稳定快照或无 TOCTOU 证明 |
| 容器绑定 | 显式 Container ID（64 位小写十六进制）；缺失/格式错误/不存在/未运行；多实例不自动选择；重启（StartedAt 变化）或重建（ID/Created 变化）后旧记录失效/重新观察；验证期间二次 inspect 变化→`container_changed_during_verification`；`Created`/`StartedAt` 原始字符串不重新格式化；返回 `.Id` 与输入 ID 不一致或无效观察字段→`container_observation_invalid` |
| Docker 时间格式与 `runtime_instance_id` | `Created`/`StartedAt` RFC3339/RFC3339Nano 校验；空值、零启动时间、CR/TAB/LF/NUL 及其他控制字符拒绝；校验后原字节参与 ID 计算；给定固定字段的字节序列向量与期望 SHA-256（含 `sha256:` 前缀）；UTF-8 + LF 分隔无尾随 LF；重启/重建后 ID 变化；唯一性范围限于同一 daemon 上下文、`daemon_id` 不参与计算 |
| daemon_id | 仅接受 Docker Engine Info 顶层 `ID` 字段；格式符合约定则记录原值；缺失/为空/格式不符→`not_collected`；不因 hostname/socket 路径/容器 ID 推测；`daemon_id` 不可用不影响 `verified` |
| 运行环境（两层） | 客户端层：本地默认/自定义 Unix socket context 通过；remote/named 非本地 context、`tcp://`、`ssh://`、`npipe://`、`DOCKER_CONTEXT`/`DOCKER_HOST` 指向远程、无法确定 endpoint→`runtime_environment_unsupported`；daemon 层：`/version` `Platform.Name` 仅允许三值精确集合，`Docker Engine - Community` 等带后缀真实值正向通过，未知/大小写变体/前缀变体拒绝；`Components` 需含 `Name == "Engine"` 且 `Version` 非空；`Os=linux`、`Arch=amd64`；`ApiVersion` 解析并 ≥1.41；`/info` `OSType=linux`、`Architecture ∈ {x86_64, amd64}`；`SecurityOptions` 必须存在且为字符串数组，缺失/非数组/非字符串元素拒绝，含 `"name=rootless"` 或 `"rootless"` 拒绝，合法且无 rootless 标记的非 rootless 数组通过；不得要求或读取不存在的 `/info.Rootless` 字段，不得从字段缺失/类型错误/socket 路径/运行用户/hostname 推断 rootless；已知非 Docker 兼容实现（`Platform.Name="Podman Engine"`、缺少 Engine 组件等）明确负向拒绝，并记录该检查仅为 API 自报身份筛选而非独立认证；当前 `(Platform.Name, ApiVersion, Version)` 缺少 §12 要求的真实 HEAD/PathStat fixture 或不满足其行为证据→`runtime_environment_unsupported`；§5.4 设计阻断未解除，当前无任何已确认支持的具体 Docker Engine 版本；错误码统一：字段存在且类型正确但 OS/Arch 非 Linux/amd64→`unsupported_platform`，环境字段缺失/类型错误/Docker Engine 身份/API 版本/rootless/endpoint/API 协议或响应契约不符→`runtime_environment_unsupported`，endpoint 不可建立连接→`docker_unavailable`（已建立连接后的 API 错误按相应分类） |
| Docker endpoint 全流程绑定 | 环境检查前只解析一次实际生效 endpoint；验证为本地 Unix socket 后固定 socket 路径；后续所有 Docker CLI 调用显式使用同一固定 endpoint（如 `--host unix://<socket>`），所有直接 API 请求复用同一 socket；禁止后续重新解析 context/`DOCKER_CONTEXT`/`DOCKER_HOST`/其他 endpoint 来源；测试验证实际连接目标不因 context/环境变化而切换（例如 fake Docker 验证每次调用的显式 host/socket 同一，而非仅检查配置字符串）；无法证明连接一致→`runtime_environment_unsupported`；固定 socket 路径不证明 socket 对象在验证期间未被替换，代理/转发可能连接不同 daemon；`daemon_id` 仅观察信息、不是独立身份认证；不引入复杂 socket 监控/inode 管理；endpoint 不可建立连接→`docker_unavailable`，已建立连接后的 API 协议/响应/环境契约错误按相应分类、不因阶段不同改码 |
| 标签 | 必需 label 篡改/缺失→`labels_mismatch`；额外继承 label 允许；容器配置 label 不作为通过依据 |
| 输出原子性与文件操作 | 输出父目录必须存在且可写，非法/不可校验父目录拒绝；临时文件同目录唯一文件名、排他创建且不跟随已有符号链接，权限限当前用户读写（如 0600）；最终发布采用 Linux 原子 no-replace（如 link 或 renameat2 RENAME_NOREPLACE），不得退化为覆盖式 rename；目标路径已存在（文件/符号链接/目录）→`output_exists` 且不覆盖；目标在检查后出现（竞态）→`output_exists`；发布前失败不生成/替换成功记录且清理临时文件，清理失败仍为 `output_failed` 且无最终名残留；发布后临时文件清理失败不改变已发布成功记录状态、输出脱敏警告且不删除其他文件；失败不读取旧记录作为本次结果；诊断使用独立路径/schema；不要求 fsync、不宣称断电持久性 |
| 时间语义 | `observed_at` 取自第二次 inspect 完成后且整秒 UTC RFC3339 `...Z`；`generated_at` 取自写入前且同样格式；诊断 `observed_at` 格式一致 |
| fail-closed 输出 | 任一失败不生成最终 runtime record；诊断 `status=failed` 且 `reason` 属于稳定枚举；不含敏感字段；退出码非零；诊断与成功记录路径/schema 分离；临时容器未创建成功时无清理对象，禁止 `cleanup_error` 与 `temporary_container_id_sha256`；临时容器创建成功后任一失败路径（含 Mounts、路径类型、GET、归档、摘要校验）均必须尝试清理；主要失败与清理失败同时发生时 `reason` 保留主要失败、`cleanup_error` 固定 `"temporary_container_cleanup_failed"`、`temporary_container_id_sha256` 必现；读取成功但清理失败时仍判定失败、不生成 runtime record，`reason = temporary_container_cleanup_failed` 并含 `cleanup_error` 与 `temporary_container_id_sha256`；仅当无其他失败、仅清理失败时 `reason = temporary_container_cleanup_failed`；无清理失败时禁止 `cleanup_error` 与 `temporary_container_id_sha256` |
| 平台范围 | 拒绝非 Linux/amd64 / 不支持环境；不执行 `/proc` 或 docker exec |
| 可重现性 | 固定输入与时间夹具下 record 字节确定；`runtime_instance_id` 固定向量一致；记录字段顺序与格式稳定 |
| 真实 CLI/daemon 样本 | 与人工 fixture 分离；记录命令、Docker 客户端/服务端版本、采集时间、来源、SHA-256；真实 fixture 必须覆盖：(1) `/version` 与 `/info` 原始响应（Platform.Name/ApiVersion/Version/Components/Os/Arch/OSType/Architecture/SecurityOptions/ID）；(2) `RepoDigests` 与单平台 `image.digest` 的对象关系（含 image store/拉取路径上下文）；(3) HEAD PathStat 真实样本：每个候选版本分别覆盖普通目录、普通文件、中间路径组件为符号链接、最终 binary 为符号链接，记录请求路径、原始响应头/Base64 与解码后 wire JSON 字节、小写实际 key（`name`/`size`/`mode`/`mtime`/`linkTarget`）、Go `os.FileMode` `mode` 数值、`(Platform.Name, ApiVersion, Version)` 三元组，以及观察到的是否跟随符号链接行为；必须证明 `name` 仅为条目名称而不当作完整路径身份、wire key/类型逐版本精确对应；不得以合成 fixture 替代；真实 fixture 也只能证明该版本观察行为，不能解除 §5.4 设计阻断；(4) 最终 GET binary archive 的当前版本实际观察到的路径映射形式（可为绝对精确/根相对精确/basename 中一种或多种，不要求同版本产生全部三种）原始响应字节、请求路径与 Engine 版本三元组精确对应，不得跨版本继承；合成 fixture 仅测试解析器其他格式；中间组件类型证据不得从 GET 归档 excerpt 推导，且受 §5.4 设计阻断限制；缺少任一 HEAD/PathStat 真实 fixture 的版本不支持（`runtime_environment_unsupported`）并保留证据缺口；当前全部真实 fixture 未采集且没有任何已确认支持的具体 Docker Engine 版本；§5.4 设计阻断未解除前不得宣称任何 Docker Engine 版本受支持或兼容已验证；真实 RepoDigests/容器/镜像样本需独立授权后采集；本阶段未授权真实 daemon/Registry 采样 |

---

### 11.1 跨字段不变量负向测试映射（与 §8 不变量逐项对应）

| 违反情形 | 预期失败分类 |
| --- | --- |
| `binary_resolved_path` 与 `binary_path` 不一致 | `binary_path_invalid` |
| identity record 的 `binary.size` 与 `image_binary_size` 不一致 | `image_binary_mismatch` |
| `image_binary_sha256` 与 identity record 的 `binary.sha256` 不一致 | `image_binary_mismatch` |
| `container_fs_binary_size` 与 `image_binary_size` 不一致 | `container_fs_binary_mismatch` |
| `container_fs_binary_sha256` 与 `image_binary_sha256` 不一致 | `container_fs_binary_mismatch` |
| `image_reference` 解析出的 repo 与 `repository` 不一致 | `identity_record_mismatch` |
| `image_reference` 解析出的 digest 与 `image_digest` 不一致 | `identity_record_mismatch` |
| `image_identity_record_sha256` 与输入 `image-identity.json` 原始字节 SHA-256 不一致 | `identity_record_mismatch` |
| `runtime_instance_id` 与按 `container_id`/`container_created`/`container_started_at` 复算结果不一致 | `identity_record_mismatch` |

上述任一项违反均必须 fail-closed、不得生成成功记录；错误码以 §9.3 枚举为准，不得在测试中自行新增错误码。

HEAD PathStat wire 字段校验（小写 key/类型/Go `os.FileMode` `mode`/`name` 语义/`linkTarget`）、HEAD PathStat 请求失败分类与 §5.4 路径无符号链接设计阻断属于字段级/机制级测试，按 §11 对应行与 §9.3 执行，不构成跨字段不变量；本表仅保留记录字段间不变量及对应错误码；这些字段级/机制级测试和真实 fixture 也不能作为解除 §5.4 阻断的验收条件。

---

## 12. 实施前置条件（未授权）

1. 本设计文档经维护者冻结并批准后（且 §5.4 设计阻断解除后），方可提交实施计划与精确文件白名单。
2. 预期新增独立的 runtime 验证工具与测试、文档同步；具体路径、语言与文件清单在实施授权时确定。
3. 不得因新增 runtime 工具修改 ACC-2B-3 已 Accepted 文件（除维护者另行明确授权）。
4. 实施后需通过本地测试、race/vet/gofmt、Shell 语法、文件规模门禁，并提交完整材料进行独立只读复审；复审通过前不得标记 ACC-2B-4 或任何验收文档为 Accepted。
5. ACC-2B-4 验收不得声称真实 GitHub Actions、Docker daemon 生产环境、Registry、Release 或生产采样已验证；这些需单独授权和证据记录。若最终接受时缺少真实 Docker Engine fixture，必须在验收记录中保留证据缺口，并限制“真实 Docker Engine 兼容性已验证”的声明。当前没有任何已确认支持的具体 Docker Engine 版本；合成 fixture 仅证明解析逻辑，缺少真实 fixture 的版本必须保持不支持；不得宣称 Docker Engine 兼容性已验证。
6. 不引入 Level 2 进程验证、`/proc`、`docker exec`、签名或远程 attestation；不扩大平台/镜像形态范围。
7. 真实 Docker Engine fixture 采集清单作为 WP5/验收证据前置（需单独授权）：至少覆盖 (a) `/version` 与 `/info` 原始响应（含 Platform.Name/ApiVersion/Version/Components/Os/Arch/OSType/Architecture/SecurityOptions/ID）；(b) `RepoDigests` 与单平台 `image.digest` 的对象关系；(c) 每个候选版本的 **HEAD PathStat 真实 fixture**：分别覆盖普通目录、普通文件、中间路径组件为符号链接、最终 binary 为符号链接四类请求，记录请求路径、原始 `X-Docker-Container-Path-Stat` 响应头（Base64 原文与解码后 wire JSON 字节）、小写实际 key（`name`/`size`/`mode`/`mtime`/`linkTarget`）、Go `os.FileMode` `mode` 数值、`(Platform.Name, ApiVersion, Version)` 三元组，以及观察到的是否跟随符号链接行为；不得以合成 fixture 替代；真实 fixture 只能证明该版本观察行为，不能解除 §5.4 路径无符号链接设计阻断；(d) 最终 GET binary 归档在当前版本**实际观察到**的路径映射形式（可为绝对精确/根相对精确/basename 中一种或多种，不要求同版本产生全部三种）原始 archive API 响应字节、请求路径与 Engine 版本三元组精确对应；每版本只接受其真实 fixture 证明的映射形式，不得跨版本继承；合成 fixture 仅测试解析器其他格式，不作为真实兼容证据；中间组件类型证据不得从 GET 归档推导。HEAD/PathStat 与最终 GET archive fixture 分离，镜像侧临时容器读取与目标容器侧读取均受同一精确 `(Platform.Name, ApiVersion, Version)` fixture 约束，不得任一侧放宽或跨版本继承；缺少对应 HEAD/PathStat 真实 fixture 或行为无法确认的版本不支持（`runtime_environment_unsupported`）；全部 fixture 当前尚未采集，当前没有任何已确认支持的具体 Engine 版本，缺任一 fixture 时验收记录保留证据缺口，不得宣称真实 Engine 兼容性已验证；不得声称 Docker HEAD 提供通用、跨版本、完整 `lstat` 保证。
8. 在 §5.4 设计阻断解除并由维护者明确决定（调整产品安全目标或采用其他运行环境机制）前，不得启动 WP2–WP5、不得冻结设计、不得实施、不得采集真实 Engine fixture；不得为文档完整性而伪造可验收方案。§5.4 全局前置门禁与 §9.1 流程关系见对应章节。

---

## 13. 变更记录

历史版本行仅记录当时事实，不代表当前规范；其中与当前版本冲突的旧契约（例如 v12 的 `Name` 精确匹配绝对路径、POSIX `st_mode` 类型位）均已被 v13/v14 纠正，当前有效契约以 §5.1 与最新版本为准。

| 版本 | 变更内容 | 依据 |
| --- | --- | --- |
| v1 | 初版设计基线：确立 ACC-2B-4 目标/范围、Level 1 唯首期验收、强制 Registry digest、独立 `runtime-instance-identity-record-v1`、镜像/容器 binary 双来源、`RepoDigests` 精确 repository 匹配、容器绑定与失效、三态语义、失败诊断分离、信任边界、测试矩阵与实施前置；保持 Draft、未授权实施 | 维护者批准四项决策并补充镜像 binary 读取、record 状态与 repository 匹配约束 |
| v2 | Design Review Revision：明确 binary 固定路径身份（`/usr/local/bin/cloudflared`、调用者不可覆盖、符号链接解析与逃逸拒绝、`binary_path`/`binary_resolved_path`）；增加目标容器 `Mounts` 覆盖检查与 `container_binary_path_mounted` fail-closed；细分 `RepoDigests` 目标/无关/畸形条目错误分类；冻结 `image.digest` 为 ACC-2B-3 单平台 manifest digest 且禁止 index 转换，要求真实 Engine fixture 证据；明确 `observed_at`/`generated_at` 时间语义与格式、二次 inspect 快照竞态限制、`runtime_instance_id` 字节级算法与唯一性范围；补充临时容器操作约束、运行环境可执行检查与完整失败枚举；保持 Draft、未冻结、未授权实施 | 维护者 v1 正文复审 P1-1 至 P1-4、P2-1 至 P2-6 意见 |
| v3 | Design Review Revision：运行环境识别拆分为 Docker CLI context/endpoint 客户端层与 Docker Engine API daemon 层，要求明确可验证证据、无法确证即拒绝；符号链接采用严格方案（拒绝所有绝对符号链接、仅允许根内相对符号链接逐级解析，允许 `binary_resolved_path` 与 `binary_path` 不同但镜像/容器必须一致）；增加目标容器文件读取稳定性规则与 `container_fs_binary_unstable`（单次打开、元数据/大小变化检测、字节数校验）；增加成功记录原子 no-replace 发布、禁止覆盖已有路径与 `output_exists`、失败不把旧记录视为本次结果；补充 Docker 时间格式校验并保留原始字节、`daemon_id` 唯一来源与格式、真实 Engine fixture 的证据定位、临时容器清理使用捕获完整 ID/安全诊断与不得删除其他容器；保持 Draft、未冻结、未授权实施 | 维护者 v2 全文复审 P1-1 至 P1-4、P2-1 至 P2-4 意见 |
| v4 | Design Review Revision：将容器 binary 读取保证等级明确为“有限并发修改检测”，取消“元数据未变化即证明读取稳定”的过度声明并同步 Level 1 与信任边界；冻结受支持 Docker Engine 环境契约（客户端 endpoint 检查 + `/version` 精确平台标识值/组件/OS/Arch/API 版本 + `/info` OSType/Architecture/Rootless/SecurityOptions 字段类型与允许值，Podman 负向拒绝）；冻结镜像 `Config.Volumes` 在 `docker create` 前覆盖 `binary_path`/`binary_resolved_path` 的预检查顺序与创建后实际 `Mounts` 第二道防线；确认并依赖 `image-identity-record-v1` 实际存在的 `image.media_type` 字段；补充 Unix socket 不等于 daemon 物理位置证明；删除诊断 `stage` 自由字段并封闭诊断字段集；repository/reference 语法直接复用 ACC-2B-3 `validRepo`/`validImageReference` 并固定正负 fixture 边界；保持 Draft、未冻结、未授权实施 | 维护者 v3 全文复审 P1-1 至 P1-3、P2-1 至 P2-4 意见 |
| v5 | Design Review Revision：删除不存在的 `/info.Rootless` 字段强制要求；保留并要求 `/info.SecurityOptions` 必须存在且为 JSON 字符串数组，拒绝 `"name=rootless"` 或 `"rootless"` 元素，不得从字段缺失/类型错误/socket 路径/运行用户/hostname 推断 rootless，并记录 API ≥1.41 下限与 `SecurityOptions` rootless 标记依据；将 Docker/Podman 身份识别收窄为 API 自报身份筛选（拒绝已知明确非 Docker 实现，但不构成独立认证、不能保证拒绝所有模拟实现）；补足成功记录输出文件操作契约（父目录校验、同目录唯一临时文件排他创建且不跟随符号链接、0600 权限、Linux 原子 no-replace 发布且不得退化为覆盖式 rename、发布前/后临时文件清理失败规则、明确 v1 不要求 fsync 且不保证断电持久性）；同步 §9.1/§9.2/§9.3/§10/§11；保持 Draft/Proposed 待复审、未冻结、未授权实施 | 维护者 v4 全文复审 P1-1、P1-2、P2-1 意见 |
| v6 | Design Review Revision：冻结 Docker endpoint 全流程绑定（环境检查前只解析一次实际生效 endpoint，验证本地 Unix socket 后固定；所有后续 Docker CLI 显式使用固定 endpoint、所有直接 Engine API 复用同一 socket；禁止后续重新解析 context/DOCKER_HOST；无法证明连接一致 fail-closed）；将目标容器 binary 读取证据降级为有限 archive stream 证据（明确 `docker cp`/Engine archive API 返回 daemon 生成归档/数据流而非容器内真实 FD，删除同一打开对象/inode/device/fstat 前后比较等要求；仅保留单次归档数据流、条目路径/普通文件类型、声明大小、实际读取字节数、预期 size 与 SHA-256 校验；明确不保证稳定快照或排除 TOCTOU，未来真实 FD/fstat 保证留待独立设计）；同步 §1.1/§2/§5.2/§5.3/§9.1/§9.2/§9.3/§10/§11；保持 Draft/Proposed 待复审、未冻结、未授权实施 | 维护者 v5 专项复核 P1-1、P1-2 意见 |
| v7 | Design Review Revision：修正 §5.3 标题为“有限 archive stream 检测”；明确首期采用可由验证器直接解析原始归档流的 Docker Engine archive API（或能证明具备同等完整检查能力的等价机制），验证器自行解析归档条目并检查路径规范化/普通文件类型/声明大小/实际读取字节数/重复条目/唯一目标；禁止仅凭 `docker cp` 复制成功认定检查通过；同步 §9.1 第 10 步与 §11 测试矩阵（覆盖原始归档流、重复条目、错误类型、大小不符及截断流）；保持 Draft/Proposed 待复审、未冻结、未授权实施 | 维护者 v6 专项复核 P1-2 意见 |
| v8 | Design Review Revision：明确 `binary_path`/`binary_resolved_path`/`archive_entry_path` 三路径；archive API 请求路径固定为 `binary_resolved_path`，定义绝对/根相对/basename 三种条目映射；三种映射均要求当前 `(Platform.Name, ApiVersion, Version)` 与记录原始 archive 响应字节、大小/SHA-256、平台/API/版本值与请求路径的真实 Engine fixture 逐项精确匹配，每个映射形式需对应 fixture、未覆盖版本不得继承、无匹配 fail-closed；禁止仅凭 basename 推断、拒绝其他目录相同 basename；明确符号链接/非普通文件拒绝、PAX/GNU 元数据生效与冲突规则、支持的 tar 格式、稀疏/校验和/截断/结束标记/尾随数据规则；统一结束标记前后额外条目/重复条目/尾随数据失败分类；新增归档解析资源上限（归档总字节 ≤ `binary.size + 1 MiB`、tar 条目/头 ≤16、扩展头累计 ≤64 KiB）；同步 §2/§5.3/§9.1 第 10 步/§11/§13；保持 Draft/Proposed 待复审、未冻结、未授权实施 | 维护者 v7 专项复核 P1-2 路径映射与 fixture 版本边界意见 |
| v9 | Design Review Revision：明确传输/读取失败与归档内容截断的分类边界（Docker API 请求失败/连接中断/HTTP 非成功/响应流传输 I/O 错误即使已收到部分 tar 字节→`container_fs_binary_read_failed`；必须确认 HTTP 响应体正常 EOF 后才将 tar header/声明数据块/结束标记缺失或截断判定为 `container_fs_binary_unstable`；资源上限超限→`container_fs_binary_unstable`；完整可解析归档的映射/条目违规→`binary_path_invalid`）；将 `binary.size + 1 MiB` 溢出检查改为与实现整数类型匹配的溢出安全加法，溢出/无法安全计算时在读取归档前 fail-closed 且不回绕/截断/不启动超限读取；同步 §5.3/§9.1 第 10 步/§11 测试矩阵（含传输中断不生成成功记录、正常 EOF 后 tar 截断分类、读取前溢出检查与无回绕/无超限读取）；保持 Draft/Proposed 待最终复审、未冻结、未授权实施 | 维护者 v8 设计复审意见 |
| v10 | Design Review Revision：按完整只读审计修订：同步 §9.3 错误分类摘要与 §5.3/§9.1 的传输失败/归档截断分类；§4.2 record `image.reference`/digest 不一致统一为 `identity_record_mismatch`；§5.2 镜像侧 archive/路径解析复用 §5.3 规则并明确镜像层/whiteout 解析约束；§5.3 增加 PAX 键显式白名单及白名单外键/稀疏文件 fail-closed 规则；明确临时容器读取/创建失败与清理失败同时发生时诊断 reason 优先 `temporary_container_cleanup_failed`；§8 明确尺寸字段正整数与跨字段不变量及 record 不保存映射形式/Engine 三元组的 v1 限制；§10 修正 `docker cp` 表述；§11/§12 增加真实 Engine fixture 清单（`/version`+`/info`、`RepoDigests`、三种 archive 映射）及 `.Id` 不一致/PAX 白名单/双重失败测试；修正“不得已存在”措辞；保持 Draft/Proposed、未冻结、未授权实施 | 维护者授权 v9 完整只读审计修订 |
| v11 | Design Review Revision：按 v10 定点复核与项目决策修订：诊断改为双字段（`reason` 保留主要操作失败；新增可选 `cleanup_error`，清理失败时必现固定 `"temporary_container_cleanup_failed"`，无清理失败禁止；`temporary_container_id_sha256` 清理失败时必现且与 `reason` 无关，无清理失败禁止；仅清理失败时 `reason` 才为 `temporary_container_cleanup_failed`）；镜像侧读取收敛为 0.1 仅允许临时容器 + 原始 Docker Engine archive API，删除直接读取镜像层/whiteout/overlay 分支并明确创建前按固定 `binary_path` 检查 `Config.Volumes`、创建后经原始 archive API 逐级解析 `binary_resolved_path` 并检查实际 `Mounts`，两侧复用同一 tar/PAX/GNU 解析、路径映射、精确版本三元组 fixture、资源上限与失败分类；PAX 无害元数据键不得影响路径/类型/大小/链接关系，新增同一头/多扩展头重复或冲突键、`x.path` 与 GNU `L` 共存、元数据头后无条目等 fail-closed 规则；§8 跨字段不变量标注对应错误码；§11 补齐镜像侧/容器侧/双重失败/PAX 重复键测试并新增 §11.1 跨字段不变量负向测试映射表；§12 明确镜像侧与容器侧共用同一精确版本三元组 fixture 且均未采集；同步 §5.2/§5.3/§8/§8.1/§9.1/§9.3/§11/§12；保持 Draft/Proposed 待复审、未冻结、未授权实施与真实 fixture 采集 | 维护者 v10 定点复核授权及项目决策（双字段诊断、镜像侧仅临时容器+archive、跨字段负向测试、PAX 重复键规则） |
| v12 | Design Review Revision：按 v11 定点复核与维护者确认的边界收敛：0.1 禁止 binary 路径上的任何符号链接（`/`、`/usr`、`/usr/local`、`/usr/local/bin` 必须为普通目录，最终 `cloudflared` 必须为普通文件；任一符号链接、缺失、类型异常或无法判定均 `binary_path_invalid`）；`binary_resolved_path` 保留但固定等于 `binary_path`；删除基于 GET archive 的逐级符号链接解析与 `LinkTarget` 解析，HEAD `X-Docker-Container-Path-Stat` 仅用于组件类型检查（严格 Base64/UTF-8/JSON、字段白名单与类型、`Name` 精确匹配请求绝对路径、`Mode` 类型位、`LinkTarget` 仅允许空/缺省），并明确不得假设通用/跨版本/完整 `lstat` 保证；缺少对应真实 HEAD/PathStat fixture（含普通目录/普通文件/中间符号链接/最终符号链接，证明 `Mode` 识别链接本身）的版本失败 `runtime_environment_unsupported`；GET archive 仅用于最终 binary 内容与 §5.3 原始 tar 校验，请求 `path = binary_path`；统一镜像侧与目标容器侧顺序：Mounts 初始检查先于任何 HEAD/GET、HEAD 后 GET 前再次检查 Mounts，失败不得继续 archive 请求；临时容器创建成功后所有后续失败路径均尝试清理（未创建无清理对象/字段，主要失败+清理失败保留主要 `reason`，读取成功但清理失败仍失败且不生成记录，仅清理失败 `reason` 为清理失败）；同步 §1/§2/§4/§5/§8/§8.1/§9.1/§9.2/§9.3/§10/§11/§11.1/§12；保留 v1–v11 历史；保持 Draft/Proposed 待复审、未冻结、未授权实施与真实 fixture 采集 | 维护者 v11 定点复核与已确认边界（方案 B、HEAD/GET 职责、检查顺序、统一清理规则、真实 Engine HEAD/PathStat fixture 门槛） |
| v13 | Design Review Revision：按 v12 独立复审意见修订：(1) 修正 HEAD PathStat 契约：wire JSON 使用实际小写 key `name`/`size`/`mode`/`mtime`/`linkTarget`（拒绝大写结构体字段别名）；`mode` 按 Go `os.FileMode` 数值与 `os.ModeType`/`os.ModeDir`/`os.ModeSymlink` 判断，删除 POSIX `st_mode` 掩码与旧 fixture，明确权限/附加位不定义类型；`name` 仅为条目名称，不再要求等于完整绝对路径或作为路径身份证明；`linkTarget` 空/缺省不证明无链接且不得用于解析；(2) 重新评估路径无符号链接检查能力，确认 Docker Archive API 请求路径可能跟随符号链接、无可靠 lstat 类 API，简单替代机制均不满足或超出范围，明确 Docker Archive API 无法证明路径上不存在符号链接，保留“禁止任何符号链接”安全目标不放宽，新增 §5.4 设计阻断，阻断期间不得生成 `verified` 记录、不得冻结/实施/采集 fixture，当前无已确认支持的具体 Engine 版本；(3) Archive 路径映射 fixture 改为每个精确版本只记录/接受其实际观察到的映射形式（不要求全部三种、不得跨版本继承，合成 fixture 仅测试解析器）；(4) 统一 HEAD 失败分类与服务/环境错误码（socket→`docker_unavailable`、404/类型不允许→`binary_path_invalid`、HTTP/header/Base64/JSON/字段/缺 fixture→`runtime_environment_unsupported`、非 Linux/amd64→`unsupported_platform`）；(5) 补充固定 socket 路径不证明 socket 未被替换/daemon 物理位置、`daemon_id` 仅观察信息且不引入复杂 socket 监控；(6) 同步 §1/§2/§5.1–§5.4/§9.1/§9.2/§9.3/§10/§11/§11.1/§12；保留 v1–v12 历史；保持 Draft/Proposed 待复审、未冻结、未授权实施 | 维护者 v12 独立复审意见与 v13 修订边界（HEAD PathStat 修正与符号链接检查设计阻断） |
| v14 | Consistency Review Revision：按 v13 全文复审意见做一致性修订（不改变安全目标、架构或设计阻断）：补充 §5.4/§9.1 全局前置门禁（阻断未解除不得进入任何可能产生成功结果的验证路径，不得生成/发布/返回 `status: verified` record；§9.1 仅为阻断解除后的目标流程，不替代 §12 第 8 项）；统一 Docker 环境错误分类（字段存在且类型正确但 OS/Arch 非 Linux/amd64→`unsupported_platform`，字段缺失/类型错误/身份/API 版本/rootless/endpoint/响应契约不符→`runtime_environment_unsupported`，endpoint 不可建立连接→`docker_unavailable`，已建立连接后的 API 错误按相应分类）；明确 HEAD 测试/真实 fixture 仅用于 API 行为研究与解析器验证、不能作为解除 §5.4 阻断的验收条件；在 §13 增加历史契约隔离说明；同步 §5.4/§9.1/§9.2/§9.3/§10/§11/§11.1/§12；保持 Draft/Proposed、待复审、未冻结、未授权实施与真实 fixture 采集 | 维护者 v13 全文复审意见（P1-2、P1-3、P2-1、P2-2、P2-3 一致性修订） |
| v15 | Consistency Review Revision：按 v14 定点交叉复审意见做两处措辞修订（不改变安全目标、架构或设计阻断）：(1) §5.1 第 3、6 条明确三层错误分类（已观察到的路径缺失/符号链接/类型不符合要求→`binary_path_invalid`；当前环境缺少真实 fixture/响应/可验证证据→`runtime_environment_unsupported`；机制本身无法证明路径无符号链接→§5.4 设计阻断，不得转为普通通过或失败，不得生成 `verified` record）；(2) §9.3 将原“HEAD PathStat/archive 请求错误分类”限定为仅适用于 HEAD，并新增 GET archive HTTP/传输/流读取失败按镜像侧 `image_binary_read_failed` 与目标容器侧 `container_fs_binary_read_failed` 分类、不适用 HEAD HTTP 分类的说明；同步 §5.1/§9.3/§11/§11.1；保留 v1–v14 历史；保持 Draft/Proposed 待复审、未冻结、未授权实施与真实 fixture 采集 | 维护者 v14 定点交叉复审意见（§5.1/§9.3 错误分类边界与 HEAD/GET HTTP 分类范围措辞修订） |
| v16 | Consistency Review Revision：按 v15 定点复审意见做两处最小修订（不改变安全目标、架构或设计阻断）：(1) §9.3 删除“类型无法判定”直接归入 `binary_path_invalid` 的旧分类，改为与 §5.1 三层分类一致（已观察到路径类型违规→`binary_path_invalid`；因当前环境/API/fixture 不足而无法取得所需类型证据→`runtime_environment_unsupported`；机制本身无法证明路径无符号链接→§5.4 全局设计阻断）；(2) §9.3 将 HEAD HTTP 404 分类改为有条件：仅已确认容器仍存在且响应明确表明路径不存在→`binary_path_invalid`，已确认容器不存在→`container_not_found`，仅 404 无法区分时不得直接判定 `binary_path_invalid`、无法确证→`runtime_environment_unsupported`；同步 §11 HEAD 测试行；保留 v1–v15 历史；保持 Draft/Proposed 待复审、未冻结、未授权实施与真实 fixture 采集 | 维护者 v15 定点复审意见（§9.3 分类残留与 HEAD HTTP 404 条件化修订） |
