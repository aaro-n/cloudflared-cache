# 独立审计剩余问题台账（CC-05～CC-28）

> 基线：`t6-integration` 分支 `2c7eaa9`（批次 0–4 已提交）之后的本地工作区。
> 本文件只记录问题、优先级、参考实现思路与处理状态；不修改 `docs/audits/` 原始归档。
> 参考项目位于 `references/`（只读，不参与构建）。

## 1. 参考项目与提取思路

| 主题 | 参考位置 | 提取的工程做法 |
| --- | --- | --- |
| 配置文件/缓存文件安全打开 | nginx `src/core/ngx_open_file_cache.c`、`src/os/unix/ngx_files.h`（`ngx_is_file` / `fstat` / `O_NOFOLLOW`）；Varnish `lib/libvarnish/vfil.c`（`fstat` 后 `S_ISREG` 才读取） | 先安全打开，再对已打开 fd 做 `fstat` 类型判定；用 `O_NOFOLLOW` 拒绝最终路径符号链接；Linux 用 `O_NONBLOCK` 避免 FIFO 打开阻塞；类型检查使用同一个 fd，避免 Stat/Open 之间的 TOCTOU。 |
| 目录扫描 / DT_UNKNOWN | Envoy `source/common/filesystem/posix/directory_iterator_impl.cc`（`stat` 失败 ENOENT 时 `lstat` 识别 symlink，区分 Regular/Directory/Other） | 目录项类型未知时回退显式 `lstat`，不把未知类型当作普通文件；符号链接/特殊文件不进入有效对象集。 |
| 目录与临时文件防护 | nginx `disable_symlinks` 语义；Varnish `vfil_readfd` 的 `S_ISREG` 门禁 | 创建/使用 `tmp`、`trash`、对象目录后校验其为普通目录（`lstat`），不跟随符号链接目录；正文打开后再次校验类型/长度。 |
| 探测清理失败的有界重试 | Varnish `vfil.c` 以 fd 为中心的清理/重试思路；本项目既有 `bodyRetry`/`trashRetry` | 不无限生成新的探测临时文件；记住上次未清理的探测路径，下次先重试删除，成功后再创建新探测文件。 |
| 日志脱敏 | 项目既有 `log_redact.go` + P3-1 静态 reason 约束 | 失败日志只输出静态事件/原因，不以 `Err(err)` 输出包含本地路径的 `*os.PathError`。 |
| CLI 入口一致性 | Caddy `cmd/commandfuncs.go` 对命令入口做集中校验；nginx 配置加载入口集中 | 在统一 `SetupWithSources` 入口做平台禁用，避免只修某一个 caller；CLI flag 同时注册到父命令和 `run` 子命令，两种调用形式都受支持。 |

## 2. 剩余问题与处理状态

| 编号 | 优先级 | 问题 | 参考思路 | 状态 |
| --- | --- | --- | --- | --- |
| CC-05 | P2 | `cloudflared tunnel run --cache-config` 未注册到 `run` 子命令 | 入口 flag 集中注册；保持 `tunnel --cache-config ... run` 兼容；补丁边界加白名单 | 本地已完成（补丁 0006 + 白名单 + make-patches；真实组装 CLI 验证见 verification，仍需远程复验） |
| CC-11 | P2 | 非 Linux 平台未按 D52 统一禁用 Cache | 在 `SetupWithSources` 统一入口判断平台，返回 D55 降级而非让 statfs 失败影响 Tunnel | 本地已完成（统一入口平台门控 + 单测） |
| CC-12/CC-15 | P2 | 文件系统边界：运行期打开类型/符号链接/FIFO、tmp/trash、恢复扫描 DT_UNKNOWN、rules/standalone 配置 FIFO | nginx/Varnish 的 `open -> fstat -> S_ISREG`、`O_NOFOLLOW`、`O_NONBLOCK`；Envoy 的 `lstat` 回退 | 本地已完成（安全打开、目录/恢复扫描/打开后类型检查；含 `admin.token_file` FIFO 防阻塞） |
| CC-13/CC-14/CC-24 | P2 | 文档把 stale serving / Metrics / Admin 等 Abandoned 或未实现能力写成现行措施；D55 语义、架构依赖、验证日期等不一致 | 以代码与 Accepted 决策为准，区分“当前运行/未来约束/Abandoned 历史” | 本地已完成（security/AGENTS/config-reference/operations/upstream-maintenance/patches README 已校正） |
| CC-16 | P3 | probe 临时文件删除失败可能重复累积 | 记住未清理路径，下次先重试删除，保持最多一个待清理 probe | 本地已完成（有界清理测试） |
| CC-17 | P3 | 采样失败日志可能通过 `Err(err)` 输出本地路径 | 静态事件 + 静态原因，不带路径错误 | 本地已完成（日志哨兵测试） |
| CC-18 | P3 | `verify.sh` 默认 `GOSUMDB=off` | CI 默认 `sum.golang.org`；离线环境显式设置 `GOSUMDB=off` | 本地已完成（默认改为 `sum.golang.org`） |
| CC-19 | P3 | `upstream-change-summary.sh` 无总字节预算/截断标记 | 总预算 64 KiB；超限时确定性降级并加 `truncated:true`；AI Gate 对 truncated 直接 `UNCERTAIN` | 本地已完成（脚本预算/截断标记 + AI Gate fail-closed + 测试） |
| CC-20 | P3 | AI Gate reason 输出清洗（step summary/日志注入） | 批次 4 已清洗 gate 输出；复核 pipeline/watcher 输出路径并补测试 | 本地已完成（批次 4 清洗 + 本批复核与控字符/长度测试） |
| CC-21 | P3 | legacy `release-image.yml` 删除 | 受 2C-D7 / P0-A 外部证据约束，本地仅保留与固定 SHA；不擅自删除或启用 | 存档（等待决策） |
| CC-22/CC-23 | P3 | `.build` 历史快照说明与补丁 index 元数据 | 按当前补丁生成/核对；不删除历史快照，文档标明快照非当前验证 | 本地已完成（文档标注快照边界；0006 去掉 index 行保持兼容） |
| CC-25 | P3 | 测试证据缺口（Engine+Store 端到端旁路、Set-Cookie/private 不落盘、singleflight 超时/上限、日志敏感值、`/fileserver` 零读写、import 边界、decisioncheck 接入 verify） | 复用现有 `t6Engine`/`t5NewStore`/`t6Origin` 测试夹具补端到端证据 | 本地已完成（新增端到端/日志/超时/import 边界测试与 verify 接入；真实环境仍 Pending） |
| CC-26 | P3（PARTIAL） | `allow_cookie_public` JSON/YAML 语义不一致（JSON 未知字段、YAML `config_unsupported`） | 统一 JSON 字段解析与显式拒绝语义，均为 `config_unsupported`（不恢复功能） | 本地已完成（JSON/YAML 均显式拒绝；未恢复功能） |
| CC-27 | P3（PARTIAL） | ledger claim 完成失败时未释放/隔离，可能永久占用 claim | 完成失败时释放 claim、保留/设置 fault 与 uncertain，进入可重试/隔离状态；补生产可达路径测试 | 本地已完成（claim 释放/隔离 + 定向单测；生产可达性仍保留 PARTIAL 说明） |
| CC-28 | P3 | 不可达分支/错误分类缺口；decisioncheck 测试与 cache import 边界未接入 verify | 补齐 `classifyWriteError` 分类测试；verify 增加 decisioncheck 测试；cache 包 import 边界测试 | 本地已完成（分类测试 + verify 接入 + import 边界测试） |

## 3. 不纳入本轮代码修复的外部项

以下项目保持 `Pending`，不得用本地测试冒充：

- T13 GoToSocial `/assets` smoke
- T13 `/fileserver` 零读写真实环境验证
- D58 VPS 真实验证
- 漏洞扫描
- 真实 GitHub Actions / GHCR / Release 对本次本地修改的复验
