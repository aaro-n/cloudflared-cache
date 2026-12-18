# ACC-2B 验收记录

## 1. 标题与文档状态

- 文档范围：ACC-2B-1（Build Identity Injection）、ACC-2B-2（Build Input Manifest）。
- 当前状态：
  - ACC-2B-1：**Accepted**。
  - ACC-2B-2：**Accepted（代码修复与独立静态复审通过）**。
- 文档用途：仅同步已接受结论、已关闭阻断项、未执行验证、遗留证据缺口和后续阶段准入边界；不替代独立复审记录、CI 运行日志或正式发布记录。

## 2. 验收范围和原则

- 本次 Accepted 的范围是代码修复及独立静态复审结论。
- 验收区分以下层次：
  - 已接受结论；
  - 已关闭的原始阻断项；
  - 尚未执行的验证；
  - 遗留证据缺口；
  - 正式入库前置条件。
- ACC-2B-1 与 ACC-2B-2 的接受不构成真实 GitHub Actions、真实镜像构建、真实镜像发布或运行实例身份核对的证据。
- ACC-2B-3 与 ACC-2B-4 均未授权，不视为已启动或已完成。

## 3. ACC-2B-1 验收记录

### 3.1 状态

**Accepted**

### 3.2 已接受的实现内容

- `cache/sample_stats.go` 增加包级构建身份注入变量 `buildVersion` 与 `buildRevision`，默认值均为 `unknown`。
- 双字段均有效注入时，使用注入值作为快照构建身份。
- 双字段均未注入时，允许回退到 `debug.ReadBuildInfo()`；未注入值包括 `unknown`、空字符串及纯 ASCII 空白。
- 仅部分字段注入，或任一字段格式非法时，整体 fail-closed，返回 `unknown/unknown`，不混合两套身份来源。
- 构建版本校验：
  - 长度 1–64；
  - 首字符为 ASCII 字母或数字，其余允许字母、数字及 `.`、`_`、`+`、`-`；
  - 大小写不敏感地拒绝 `unknown`、`dev`、`(devel)` 等占位值；
  - 不自动 trim 后接受带空白或控制字符的输入。
- 构建 revision 校验：仅接受 40 或 64 位小写十六进制字符串。
- 对应单元测试覆盖：正常注入、未注入回退、回退不可用、部分注入、非法版本与非法 revision、包级变量读取，以及快照 JSON 序列化/反序列化兼容字段。
- `.github/workflows/test-image.yml` 与 `.github/workflows/release-image.yml` 在正式构建中通过 `-ldflags -X` 向对应包变量注入上游 tag 与项目 commit 身份。

### 3.3 边界说明

- 静态审查接受不代表所有部署、运行环境或采样快照均已完成运行时验证。
- fallback 路径沿用 `debug.ReadBuildInfo()` 的 `vcs.revision`，未施加与注入路径相同的 40/64 位十六进制校验；该项为非阻断改进项，不影响正式 workflow 的双字段注入路径。

## 4. ACC-2B-2 验收记录

### 4.1 状态

**Accepted（代码修复与独立静态复审通过）**

### 4.2 已接受的实现内容

- `patches/series` 是补丁应用顺序的唯一权威来源；`scripts/assemble.sh` 按 series 逐行校验并按序应用补丁，不再依赖 `patches/*.patch` 的 glob 顺序。
- `scripts/assemble.sh` 在应用前校验 series 缺失/为空、条目格式非法、重复条目、引用补丁缺失及未列入 series 的补丁文件。
- `scripts/buildmanifest/main.go` 提供 `write`、`finalize`、`verify` 三个生命周期命令，使用 `build-input-manifest-v1` 格式。
- manifest 记录并复核以下输入与身份信息：
  - 项目 repository、commit、worktree clean 状态及状态摘要；
  - 上游 tag、commit、`upstream.lock` 摘要及实际 assembled HEAD；
  - 补丁文件清单、大小、内容摘要与 series 摘要；
  - 构建目录（相对路径）、assembled diff 摘要、`cache/` 树摘要与文件数、完整构建树摘要；
  - 固定排除项 `.git` 与 `dist`；
  - Go 工具链实际版本输出、`GOVERSION`、`GOOS`、`GOARCH`、`CGO_ENABLED`、`GOTOOLCHAIN`；
  - 构建目标、平台、`CGO_ENABLED`、`GOAMD64`、Go 版本、`GOFLAGS`、`GOWORK`、`trimpath`、`buildvcs` 与规范化后的 `ldflags` 列表；
  - 官方基础镜像不可变 `@sha256:` reference、digest 与 platform；
  - 最终二进制名称、SHA-256、大小与构建时间。
- 生命周期采用 pending/final 两阶段：`write` 生成 pending 并移除旧 final；`finalize` 重新计算并比对全部输入后，才计算二进制身份并原子写入 final，再移除 pending；`verify` 拒绝 pending 残留、结构/规则不一致、输入变化及二进制不匹配。
- `.github/workflows/test-image.yml` 与 `.github/workflows/release-image.yml` 接入 `write → build → finalize → verify` 生命周期，固定 Go `1.27.4`、`GOTOOLCHAIN=local`、`GOWORK=off`、空 `GOFLAGS`、`linux/amd64`、`CGO_ENABLED=0`、`GOAMD64=v1`。
- 官方基础镜像 digest 在构建身份生成前解析并记录，后续镜像构建使用同一 digest；发布链路校验二进制与 manifest 的摘要绑定：
  - test-image 在下载 artifact 后重新计算二进制 SHA-256，并与 `manifest.output.sha256` 比较；
  - release-image 在复制收集二进制后重新计算文件名与 SHA-256，并与 manifest 输出一致。

### 4.3 原始阻断项关闭情况

#### A. pending 残留检查

**已关闭**

- `verify` 使用 `os.Lstat` 检查 pending 路径本身。
- 仅当路径确实不存在（`os.ErrNotExist`）时允许继续。
- 普通残留 pending 文件、符号链接（含悬空符号链接）及权限/其他错误均被拒绝。
- 回归测试：
  - `TestVerifyRejectsResidualPending`：覆盖普通残留 pending；
  - `TestVerifyRejectsDanglingPendingSymlink`：覆盖悬空 pending 符号链接。

#### B. assemble 路径安全

**已关闭**

- TAG 做字符集与长度校验：限制为 1–64 个 ASCII 字符，首字符为字母或数字，其余允许字母、数字及 `.`、`_`、`+`、`-`，并拒绝路径分隔符、`..` 等不安全形式。
- 拒绝 `.build` 为符号链接或存在但非目录。
- 对已存在的 `.build` 目录，使用 `pwd -P` 比较物理路径，要求其与项目根下 `.build` 一致。
- 拒绝 `$DEST` 本身为符号链接。
- 上述安全检查全部位于 `rm -rf`、`git worktree remove`、`git clone` 等删除、替换或克隆操作之前。
- 回归测试：
  - `TestAssembleRejectsUnsafeTags`：覆盖路径穿越、路径分隔符、`..`、`.`、以 `-` 开头、空白及非法字符等 TAG；
  - `TestAssembleRejectsUnsafeBuildRoot`：覆盖 `.build` 符号链接与普通文件两种情况，并验证符号链接目标目录未被修改。

## 5. 验收证据与未完成事项

### 5.1 已提供或已接受的证据

- 实现静态审查覆盖 ACC-2B-1 身份注入逻辑、ACC-2B-2 manifest 生命周期、补丁 series 确定性、workflow 接入及发布端二进制摘要绑定。
- 修复后的独立静态复审结论：两个原始阻断项均已关闭，相关修复在授权范围内。
- 执行报告记录的本地验证结果：目标 Go 测试、`-race`、`go vet`、Shell 语法检查、CI helper 脚本测试、文件规模门禁与 `git diff --check` 通过。

### 5.2 未执行事项与证据缺口

- 未执行真实 GitHub Actions 工作流。
- 未执行真实镜像构建、推送或发布验证。
- 新增回归测试在修复完成后首次运行通过，没有保留修复前的独立红灯运行记录；该证据缺口按原样保留，不补写、不倒推。
- `patches/0002-config.patch` 仍为未跟踪文件，但已被 `patches/series` 引用；正式入库前必须纳入 Git 管理并接受审查，否则干净 checkout 无法重现当前补丁序列。
- 本验收记录不改变既有决策的 `Accepted` 状态或证据状态字段；不构成发布准入。

## 6. 后续阶段准入边界

- ACC-2B-3：未授权，未启动。
- ACC-2B-4：未授权，未启动。
- 真实 CI 运行、真实镜像构建/发布、运行实例身份核对及后续采样均需独立授权。
- 本记录不授权提交、推送、清理工作区或修改代码、测试、workflow、补丁及配置。

## 7. 变更记录

| 版本 | 变更内容 | 依据 |
| --- | --- | --- |
| v1 | 新建文档，记录 ACC-2B-1、ACC-2B-2 的接受状态、阻断项关闭情况、未执行事项及后续准入边界 | 维护者接受决定与独立静态复审结论 |

## 8. 后续状态更新（2026-12-17 范围收敛）

- ACC-2B-4 运行时容器身份验证已标记 **Abandoned**（0.1.0 不需要验证部署后的 Docker 容器及其文件系统；历史设计 `docs/review/acc-2b-4-runtime-identity-design.md` v1–v16 保留，不冻结、不实施、不采集 fixture）。
- ACC-2C / ACC-2D 标记 **Abandoned**；真实 GitHub Actions / GHCR 镜像构建推送 / Registry Digest / Release 流程验证为 **Pending**（未执行，不标 Abandoned，不得视为已验证）。
- 本文既有 Acceptance 记录、证据缺口与边界说明全部保留为历史事实，不因范围收敛而视为已执行真实验证；当前功能状态见 [`docs/feature-status.md`](../feature-status.md)。
