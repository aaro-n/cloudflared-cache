# D55 / F1 测试设计（Best-Effort 集成层）

状态：**`Accepted`（最终独立复审 2026-12-17；无 P0/P1；Orchestrator 关闭集成测试受 CFG6 B-4 约束保留为 P3 证据边界）。** 对应决策 D55（Accepted，2026-12-13）。实现代码与测试已存在（`cache/setup.go`、`cache/unsupported.go`、`cache/close_bounded.go`、`cache/log_redact.go`、`cache/config_field.go`、`cache/config_file.go`、`cache/env_apply.go` 及 `d55_besteffort_test.go`、`setup_test.go`、`unsupported*_test.go`、`close_bounded_test.go`、`d55_sampler_test.go`）；批次 B 修复 sampler 非法配置日志输出原始值、`Engine.Close` 在 ctx 约束下等待 sampler 退出，并补对应测试；本地 `cache` 测试与 `-race` 通过。Cloudflared 自身配置 fail-fast 已用组装二进制验证（见 `docs/verification.md`）；Orchestrator 关闭集成测试仍受 B-4 约束保留为 P3 证据边界。见 [`docs/feature-status.md`](../feature-status.md)。

目标：证明 **Cache 的任何专属故障都不会影响 Cloudflared**，同时证明 **Cloudflared 自身配置错误仍 fail-fast**（没有扩大错误捕获范围）。

---

## 1. 三种状态（必须分开断言）

| 状态 | Engine | Proxy 行为 | 备注 |
| --- | --- | --- | --- |
| 未请求 Cache | 不创建 | 原版 passthrough | 未设置任何 Cache 规则源 |
| 有效配置但 Cache 关闭 | **保留 Engine** | 不缓存 | sampler 依赖 Engine（`cache/engine.go:80-92`） |
| Cache 初始化失败 | 不创建，不注入半初始化 Engine | 原版 passthrough | 配置/规则/Engine/Store 失败 |

> 测试不得把“有效但关闭”与“初始化失败”合并，否则会掩盖 sampler 回归。

---

## 2. 需要的测试接缝（仅设计，不实现）

1. **`setupCache`（建议置于 `cmd/cloudflared/tunnel`）**
   ```go
   // 伪签名，仅供设计参考
   func setupCache(ctx context.Context, log *zerolog.Logger, getenv func(string) string) (*cache.Engine, cache.DisabledInfo)
   ```
   - 封装 `Requested → Load → New → Open` 与降级；
   - 注入 `getenv` 与临时目录，避免构造完整 Tunnel；
   - 降级时返回 `nil` Engine + 静态 `reason`，**不返回会导致启动失败的错误**。

2. **`cacheCloser`（建议置于 `orchestration`，仅测试隔离）**
   ```go
   type cacheCloser interface { Close(context.Context) error }
   ```
   或等价的最小注入点。只用于验证“Close 超时后 Orchestrator 仍完成关闭”；不改变生产关闭顺序，不新增后台任务。

3. **错误分类函数（建议置于 `cache`，纯函数）**
   ```go
   func ClassifyConfigError(err error) (reason string, ok bool)
   ```
   不 import 任何 cloudflared 包；供集成层映射 WARN。

---

## 3. 用例矩阵

### 3.1 你要求的 6 项

| # | 要求 | 建议测试名 | 位置 | 方法 |
| --- | --- | --- | --- | --- |
| 1 | Cache 未启用 = 原版 | `TestD55ProxyNilEnginePassthrough` | `proxy` | nil Engine → `ProxyHTTP`；断言 origin 调用次数、状态、头、正文一致 |
| 2 | 配置非法 Tunnel 仍启动 | `TestD55SetupCacheConfigInvalid` | `cmd/tunnel` | 注入 bad JSON / 缺失文件 / 非法 bool → 返回 nil + reason，不返回 error |
| 3 | Store Open 失败仍转发 | `TestD55SetupCacheStoreInitFailed` + `TestD55EngineOpenFailurePassthrough` | `cmd/tunnel` + `cache` | 不可写 `DiskPath` → nil；引擎级 `Open` 失败后 `RoundTrip` 回源 |
| 4 | HIT 读取失败自动回源 | `TestD55HitOpenFailureFallsBackToOrigin` | `cache` | 提交对象后删除/重命名 body → 第二次 `RoundTrip` 回源 |
| 5 | Close 超时 CF 仍完成关闭 | `TestD55CloseTimeoutDoesNotBlockShutdown` | `orchestration` | 通过 `cacheCloser` 注入阻塞 Close；断言 `WaitForShutdown` 有界返回、记录 Warn |
| 6 | 日志 Writer 失败不影响运行 | `TestD55LogWriterFailureDoesNotAffectRoundTrip` + `TestD55ResilientMultiWriterSwallowsErrors` | `cache` + `logger` | 失败 writer；断言无 panic、请求返回 origin 响应、其他 writer 仍收到字节 |

### 3.2 三态与分类覆盖

| 场景 | 建议测试名 | 预期 |
| --- | --- | --- |
| 未请求 | `TestD55SetupCacheNotRequested` | nil Engine，无 WARN，无 Store |
| 有效且启用 | `TestD55SetupCacheValidEnabled` | 非 nil Engine，Store 就绪 |
| 有效但关闭 | `TestD55SetupCacheValidDisabledKeepsEngineForSampler` | 非 nil Engine、未缓存；sampler 可启动 |
| `config_unreadable` | `TestD55SetupCacheConfigUnreadable` | nil + WARN reason |
| `config_invalid` | `TestD55SetupCacheConfigInvalid` | nil + WARN reason |
| `config_conflict` | `TestD55SetupCacheConfigConflict` | nil + WARN reason |
| `config_too_large` | `TestD55SetupCacheConfigTooLarge` | nil + WARN reason |
| `config_unsupported`（显式） | `TestD55SetupCacheConfigUnsupportedExplicit` | nil + WARN reason |
| `store_init_failed` | `TestD55SetupCacheStoreInitFailed` | nil + WARN reason；不注入半初始化 Engine |
| **默认值不误伤** | `TestD55DefaultMetricsDoesNotDisableCache` | 默认配置 + 指标未显式设置 → 仍启用（显式性判定正确） |

### 3.3 Cloudflared 自身配置错误回归（必须有）

| 场景 | 建议测试名 | 位置 | 预期 |
| --- | --- | --- | --- |
| CF 自身配置非法 | `TestD55CloudflaredConfigErrorStillFails` | `cmd/tunnel`（或已有配置测试） | 仍返回错误、启动失败；证明 D55 只捕获 Cache 专属错误 |

> 若已有等价测试，标注并引用；否则新增。关键点是**证明错误捕获范围没有扩大**。

### 3.4 Proxy 三态行为

| 状态 | 建议测试名 | 预期 |
| --- | --- | --- |
| nil Engine | `TestD55ProxyNilEnginePassthrough` | origin 调用 1 次，响应逐字段一致 |
| disabled Engine | `TestD55ProxyDisabledEnginePassthrough` | origin 调用 1 次，不缓存 |
| 失败降级 | 与 `setupCache` 用例组合 | 传入 nil Engine，行为同 passthrough |

### 3.5 运行时故障（保留并补充）

- 保留既有：`TestT5StoreWriteFailureStillForwards`、`TestT5CapacityRejectionStillForwards`、`TestT5OriginReadErrorDrops`、`TestT5LengthMismatchDrops`、`TestT5StoreClosedDoesNotWrite`、`TestT4CRecoverFailsWhenRootNotWritable` 等。
- 新增（跨包）：`TestD55HitOpenFailureFallsBackToOrigin`（见上）。

---

### 3.6 F1-A 实施状态（2026-12-13）

已在 `cache/d55_besteffort_test.go` 落地并运行通过（仅测试，生产代码冻结）：

- `TestD55ParserRemainsStrict`：`config_unreadable` / `config_invalid` / `config_conflict` / `config_too_large` 仍返回错误。
- `TestD55NewReturnsConfigError`：非法 Config 仍返回 `*ConfigError`。
- `TestD55EngineOpenFailureIsSafe`：Store Open 失败后 `RoundTrip` 回源。
- `TestD55ThreeStates`：未请求不创建；有效但关闭保留非 nil Engine（sampler）。
- `TestD55LogWriterFailureDoesNotAffectRoundTrip`：日志写入失败不影响请求。
- `TestD55HitOpenFailureFallsBackToOrigin`：HIT 打开失败回源。

以下用例依赖 `setupCache` 接缝（F1-B）或 `prepareTunnelConfig` 级 harness，F1-A 不落地为不可编译测试：

- `config_*` / `store_init_failed` 的接线层 reason 断言与三态（含初始化失败必须注入 nil Engine）；
- “配置非法 → Tunnel 仍启动”；
- Cloudflared 自身配置错误回归（证明错误捕获范围未扩大）。

原因：生产代码冻结，尚不存在 `setupCache`；`prepareTunnelConfig` 需要 `cli.Context`/`Observer`/feature selector 等重夹具，且其测试文件当前为 `//go:build ignore`。这些用例将在 F1-B 引入接缝时一并提交，或按需要以 build tag（如 `f1b`）先写为红灯测试。

## 4. 故障注入方式

| 故障 | 注入方式 |
| --- | --- |
| 配置不可读 | 临时目录中不存在的规则文件路径 |
| 配置非法 | 非法 JSON/YAML、非法 bool、未知字段 |
| 来源冲突 | 同时设置 `TUNNEL_CACHE_RULES` 与规则文件（通过注入 `getenv`） |
| 超限 | 超过 64 KiB 内联 JSON / 规则数 1000 |
| 不支持能力 | 显式 `probe.enabled=true`、`admin.enabled=true`、`allow_cookie_public=true` 等 |
| Store 不可写 | `DiskPath` 指向只读目录或普通文件 |
| HIT 打开失败 | 提交对象后删除/重命名 body 文件 |
| Close 超时 | `cacheCloser` 注入阻塞/超时实现 |
| 日志写失败 | 实现返回错误的 `io.Writer` 传给 `zerolog` |

约束：使用注入的 `getenv` 与 `t.TempDir()`；不使用 `time.Sleep`（用 channel 同步）；不依赖网络；不修改进程级环境变量。

---

## 5. 验收标准（AC-F1）

1. 每类 Cache 配置错误 → Tunnel 启动、Cache 禁用、WARN 含静态 `reason`、无敏感值。
2. Store 初始化失败 → 同上，且不注入半初始化 Engine。
3. Cloudflared 自身配置错误仍启动失败（回归）。
4. 三态 Proxy 行为分别正确（passthrough / 不缓存 / passthrough）。
5. 运行时读/写失败回源，客户端正文不截断。
6. Close 超时有界，Orchestrator 关闭流程完成。
7. 日志 writer 失败不影响请求与 CF 日志。
8. 默认配置不因未实现能力的默认值而禁用 Cache（显式性判定）。

---

## 6. F8（独立，不并入 F1）

**问题**：`openObjectEntry` 只 `open` 文件，不校验实际大小（`cache/store_reader.go:62-72`）；`serveHit` 使用索引 `BodyLength`（`cache/hit.go:77-79`）。若 body 在两次请求间被截断，可能向客户端发送**短正文 + 完整 Content-Length**。

- 本阶段只登记，不修复、不并入 F1 用例。
- 后续建议：HIT 打开时 `fstat` 校验大小（不哈希），不符则回源。
- 将来测试名建议：`TestT7cHitBodySizeMismatchFallsBack`。

---

## 7. 本阶段不做什么

- 不修改生产代码。
- 不实现 `setupCache` / `cacheCloser` / `ClassifyConfigError`。
- 不写测试文件。
- 不处理 F8、日志独立级别、未实现能力本身。

## 8. 退出条件

- 本设计经维护者确认；
- D55 转 Accepted 后，按“先测试后实现”进入实现阶段；
- 实现时保持 Cloudflared 日志设施与关闭顺序不变。
