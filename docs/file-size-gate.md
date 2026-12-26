# 单文件代码规模门禁（本项目自有代码）

> 状态：**Accepted（单文件门禁）**；接入方式：**patches + CI 组装**（D40）
> 适用范围：本项目仓库内的全部自有代码（`.go`、`.sh`），即 `cache/`、`scripts/`、`.github/` 等；排除 `.build/`、`.git/`、生成文件、可选的本地上游检出目录，以及只读参考源码目录 `references/`
> 相关：`upstream-maintenance.md`（上游组装）、`implementation-plan.md` T12

## 路径约定与项目布局

```text
cloudflared-cache/            # 本项目仓库（不含上游代码）
├── cache/                    # 缓存引擎源码（组装时复制进上游模块）
├── patches/                  # 6 个补丁文件（0001–0006）与 series
├── scripts/                  # 上游检测/组装/门禁、buildmanifest、imageidentity、CI helper
├── .github/                  # 统一 pipeline.yml；legacy release-image.yml 已于 2026-12-25 删除
├── docs/                     # 文档
├── references/               # 只读参考源码（浅克隆，git 忽略，不检查）
├── upstream.lock             # 维护基线（不决定构建快照）
├── .build/                   # 组装产物与本地上游检出（git 忽略，不检查）
└── README.md
```

- **门禁覆盖本仓库全部自有代码**，递归扫描 `.go` 与 `.sh`。
- `cache/`、`scripts/`、`.github/` 以及以后新增的任何自有代码目录都默认受检。
- `.build/` 是组装产物与上游代码，不检查；本地若保留 `upstream-cloudflared/` 检出，也按排除处理。
- `references/` 是只读的第三方参考源码（Nginx、Varnish、Caddy、Souin），不归本项目维护，也排除检查；清单见 `references/README.md`。
- `patches/*.patch` 不是 `.go`/`.sh`，不参与本门禁；补丁边界由 `scripts/check-patch-boundary.sh` 单独检查。

## 1. 目的

以「单文件可一次审阅」为工程目标，限制我们自己写的代码的单文件规模，避免：

- 人和 AI 都难以一次读全，工具输出被截断后误把部分当全文；
- 审查成本与上下文消耗随行数快速增长；
- 膨胀往往发生在职责已混杂之后，拆分成本更高。

**范围硬约束**：门禁作用于本仓库内所有自有代码，重点是 `cache/`、`scripts/`、`.github/`。`.build/`、`.git/`、生成文件、本地上游检出目录和 `references/` 不检查，原因见第 3 节。

门禁只解决「文件过大」，**不替代**架构审查、测试和资源测量。

## 2. 阈值

| 类别 | 匹配（相对仓库根） | 告警线 | 硬上限（失败） |
| :-- | :-- | :-- | :-- |
| 源码 | `**/*.go`（不含 `_test.go`）、`**/*.sh` | > 400 行 | > 800 行 |
| 测试 | `**/*_test.go` | > 600 行 | > 1200 行 |
| 不检查 | `.build/**`、`.git/**`、`upstream-cloudflared/**`（本地检出）、`references/**`（只读参考源码）、生成文件 | — | — |

- Go 测试与源码同目录，因此按 `_test.go` 后缀分类，而不是按目录。
- benchmark 也写在 `_test.go` 中，并入测试阈值，不单独设类。
- 两档反馈：告警只提示，硬上限才阻断，避免小超即卡死迭代。
- shell 脚本没有测试概念，统一按源码阈值。

## 3. 为什么排除 `.build/`、本地上游检出与参考源码

本仓库不保存上游代码（D40）。`.build/` 存放：

- 按 tag 拉取的上游源码；
- 复制进来的 `cache/`；
- 应用补丁后的组装目录。

这些都是临时/生成物，且上游文件本身体量远超阈值：

| 文件（上游内） | 行数 | 归属 |
| :-- | :-- | :-- |
| `tunnelrpc/proto/tunnelrpc.capnp.go` | 4844 | 上游生成物 |
| `cmd/cloudflared/tunnel/cmd.go` | 1211 | 上游 |
| `cmd/cloudflared/tunnel/subcommands.go` | 1149 | 上游 |
| `proxy/proxy_test.go` | 1016 | 上游 |
| `vendor/.../stdlib/manifest.go` | 17647 | 依赖 |

这些文件不归我们维护，也不允许为过门禁去拆分。因此排除 `.build/`；同时允许本地保留一个 `upstream-cloudflared/` 检出用于调试，也一并排除。

`references/` 存放浅克隆的第三方参考源码（如 Caddy、Nginx、Souin），同样不归本项目维护、不允许拆分，且不参与构建，因此一并排除。该目录被 `.gitignore` 忽略，CI 中通常不存在。

注意这是 denylist：新增自有目录默认纳入，只有 `.build/`、`.git/`、本地上游检出和 `references/` 被排除。

## 4. 数字来源与计数口径

`scripts/file-size.policy` 是**唯一数字来源**，检查器只读它，禁止在代码里另写一套阈值：

```sh
# Single-file size thresholds; the only source of numbers.
# Counted as newline bytes (wc -l), including comments and blank lines.
# Scope: self-authored code only; .build, local upstream checkouts, and reference sources excluded.
scan_roots=.
exclude_dirs=.git,.build,upstream-cloudflared,references
extensions=go,sh
warn_source_lines=400
max_source_lines=800
warn_test_lines=600
max_test_lines=1200
```

- 计数口径为换行字节数（等价 `wc -l`），**包含注释和空行**；文件末尾无换行时最后一行不计入。
- `scan_roots=.`：从仓库根递归。
- `exclude_dirs`：遍历时直接剪枝，相对仓库根。
- `extensions`：纳入检查的源码后缀；`_test.go` 归测试类，其余归源码类。
- 生成的代码放 `.build/`，靠 `exclude_dirs` 排除，不靠目录名硬编码。
- `references` 同 `.build`、`upstream-cloudflared` 一样按相对仓库根剪枝；它不入库，仅用于本地架构对照。

## 5. 执行链路

| 层 | 载体 | 行为 |
| :-- | :-- | :-- |
| 本地 | `go run ./scripts/filesize/main.go`（或 `sh scripts/check-file-size.sh`） | 超告警打印 `WARN`；超硬上限 `exit 1` |
| CI | 统一 `.github/workflows/pipeline.yml` 的 `verify` job → `scripts/verify.sh` → `go run ./scripts/filesize/main.go` | 超硬上限失败；告警仅提示，不阻断 |

legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留），当前唯一活跃工作流为 `.github/workflows/pipeline.yml`。

- Go 没有 `build.rs`，因此不设「编译期门禁」。
- CI 不得使用 `go run ./...` 或全仓 `find`；只运行检查器，检查器按 policy 遍历。
- 检查器本身（`scripts/filesize/main.go`）也受检。
- `cache/` 已含完整缓存引擎实现（T1–T7、F8、D58、配置接线等），`scripts/` 含组装/校验/发布脚本；门禁通过只说明文件规模合规，不代表功能验收或真实环境验证完成。
- 当前仓库已配置 remote，统一 `.github/workflows/pipeline.yml` 已接入；真实 GitHub Actions、GHCR 与 Release 流程历史记录为已于 2026-12-23/24 完成远程验证（2026-12-25 对账待核实，见 `feature-status.md` §4.2a）。任何目标提交仍须在组装目录重跑 `scripts/verify.sh`。

## 6. 与上游的接入方式（已决策）

结论：采用 **patches + CI 组装**（D40），仓库不保存上游代码，不使用仓库内 Fork，也不使用 `-overlay` 全文件副本。

### 6.1 接入点

| 目标上游文件 | 补丁 | 预计改动 |
| --- | --- | --- |
| `proxy/proxy.go` | `patches/0001-proxy.patch` | + 字段、+1 调用点 |
| `config/configuration.go` | `patches/0002-config.patch` | +1 字段 |
| `orchestration/config.go` | `patches/0003-orchestration-config.patch` | +1 字段 |
| `orchestration/orchestrator.go` | `patches/0004-orchestrator.patch` | engine 传递、`SetCache`、关闭排空/`WaitForShutdown` |
| `cmd/cloudflared/tunnel/configuration.go` | `patches/0005-tunnel-config.patch` | 加载配置、创建 engine、失败降级/报错 |
| `cmd/cloudflared/tunnel/cmd.go` | `patches/0006-tunnel-cmd.patch` | 注册 `--cache-config`；将 `WaitForShutdown` 加入进程 `wg` |
| `cmd/cloudflared/tunnel/subcommands.go` | `patches/0006-tunnel-cmd.patch` | 将 `--cache-config` 注册到 `run` 子命令 |

合计涉及约 7 个上游文件，实际 diff 为薄接入改动。
当前实际应用 6 个补丁（0001–0006，按 `patches/series` 顺序）；`patches/0002-config.patch`（`config/configuration.go`）增加 `Cache yaml.Node` 字段以接入主配置 `cache:` 节点。

### 6.2 组装方式

- 按显式 tag + `EXPECTED_UPSTREAM_COMMIT` 拉取上游到 `.build/<tag>/`（`upstream.lock` 仅作维护基线，不决定构建快照）。
- 复制 `cache/` 到 `.build/<tag>/cache/`。
- 按 `patches/series` 逐个 `git apply` 补丁；失败即停止。
- 组装后 `scripts/verify.sh` 执行构建、测试、race/vet、白名单 diff 与文件规模门禁。

### 6.3 不推荐：`-overlay` 全文件副本

| 问题 | 说明 |
| --- | --- |
| 重复代码 | 5 个文件约 1723 行，副本等于复制上游 |
| 漂移 | 上游每次变更都要重新生成/核对副本 |
| 新包发现 | `cache/` 新目录/包在 overlay 下发现不可靠 |
| 工具链 | Go 文档说明 overlay 在 `go run`/`go test` 运行时有限制；IDE/gopls/调试不直观 |
| 构建 | Docker/CI 必须生成 overlay 和绝对路径 |
| 审查 | diff 藏在副本/生成物里，不如 patch 直接 |

### 6.4 边界

- 补丁只做“字段 + 调用点”，缓存逻辑一律在 `cache/`。
- `cache/` 不 import 上游内部包（组装后同模块，仍遵守）。
- 每个接入点在 `docs/upstream-maintenance.md` 的补丁清单登记：目标文件、改动、原因、版本。
- 单文件门禁只检查 `cache/`、`scripts/`、`.github/` 等自有代码；`.build/` 排除。

## 7. 例外

文件**前 3 行**含 `filesize:allow <理由>` 即豁免（Go 用 `//`，shell 用 `#`）。Go 生成物通过 `// Code generated ... DO NOT EDIT.` 自动豁免。

标记不是「隐藏职责混杂」的工具。例外必须同时满足：

1. 文件前 3 行有 `filesize:allow <理由>`；
2. PR 说明为什么不能按职责拆分；
3. 在下表登记。

| 文件 | 行数 | 理由 | 复核人/日期 |
| :-- | :-- | :-- | :-- |
| （当前为空） | — | — | — |

## 8. 硬性约束

- 超限文件必须按职责拆分，或走例外登记。
- **不得**删测试、删断言或拆出无意义小文件来「过线」；行数只是信号，拆分依据始终是单一职责。
- 不得给自有目录之外开结构性豁免；新增自有目录默认受检。
- 不得把缓存逻辑写进补丁文件；补丁只做接入。
- 不得通过修改上游源码并提交进本仓库来绕过组装；上游代码一律来自 tag + commit。
- 生成的 mock 与构建产物走 `.build/` 或生成物标记，不靠目录名硬编码。

## 9. 本地验证

在**仓库根**执行：

```sh
go run ./scripts/filesize/main.go
```

预期输出：

```text
file-size OK: source warn/max 400/800, test warn/max 600/1200
```

## 10. 落地文件

| 文件（仓库根） | 作用 |
| :-- | :-- |
| `scripts/file-size.policy` | 阈值、扫描范围与排除目录 |
| `scripts/filesize/main.go` | Go 检查器 |
| `scripts/check-file-size.sh` | 可选薄包装 |
| `scripts/verify.sh` + `.github/workflows/pipeline.yml` | 本地/CI 统一验证入口（pipeline `verify` job） |
| `docs/file-size-gate.md` | 本文档 |

## 11. 与既有文档的关系

- `upstream-maintenance.md`：上游组装、补丁清单、检测与发布流程（D40/D41）。
- `implementation-plan.md` T12：把门禁纳入构建/组装基础设施；文件清单为 `cache/` + `patches/`。
- `decisions.md`：D38（单文件门禁）、D40（组装模型）、D41（发布形态）。
