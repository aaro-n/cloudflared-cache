# D55 需求与引用修订草案（Best-Effort）

状态：**已应用（2026-12-13，D55 Accepted）。** 本文件保留为修订记录；对应的 `requirements.md`、`implementation-plan.md`、`architecture-review/03`、`config-reference.md` 及审查登记册已同步。

原则回顾：**所有 Cache 专属配置错误只禁用 Cache 并记录 WARN，绝不阻止 Cloudflared Tunnel 启动。Cloudflared 自身配置校验保持原样（仍 fail-fast）。** 解析器保持严格，只是集成层改为降级。

---

## 1. 需求修订

### 1.1 CFG-003（复杂规则 JSON）

- 现有：`严格解析、未知字段失败、规则数量/大小有上限`；验收 `非法 JSON 启动失败`。
- 修订为：
  - 要求：`严格解析、未知字段返回错误、规则数量/大小有上限（解析器保持严格）`。
  - 验收：`非法 JSON 时 Tunnel 启动、Cache 禁用，日志 Warn event=cache_disabled reason=config_invalid`。

### 1.2 CFG-004（来源冲突）

- 现有：`同时设置时启动失败`；验收 `冲突配置被拒绝`。
- 修订为：
  - 要求：`同时设置时返回 CFG-004 错误`。
  - 验收：`冲突时 Tunnel 启动、Cache 禁用，reason=config_conflict`。

### 1.3 CFG-005（校验）

- 现有：`缺失/非法值启动失败并指出字段`。
- 修订为：
  - 要求：校验逻辑不变，仍返回字段级错误。
  - 验收：`缺失/非法值时 Tunnel 启动、Cache 禁用，reason=config_invalid；WARN 指出字段名，不输出值`。

### 1.4 CFG-008（大小保护）

- 现有：`超限启动失败并提示改用文件`。
- 修订为：
  - 要求：超限检测不变。
  - 验收：`超限时 Tunnel 启动、Cache 禁用，reason=config_too_large；保留改用文件的 WARN`。

### 1.5 CFG-007（文件配置）

- 要求与正常路径不变（挂载文件可启动；文件变更重启后生效）。
- 补注：文件缺失/不可读/解析失败的错误路径按 D55 降级（reason `config_unreadable` / `config_invalid`），不再启动失败。

### 1.6 新增 LIFE-005：Cache Best-Effort 失败策略

建议新增（放在 LIFE-002 之后）：

- 编号：LIFE-005
- 要求：Cache 专属的配置、规则解析、Engine 构造、Store 初始化/恢复失败时，一律禁用 Cache、记录静态 WARN、Tunnel 继续正常启动；不得半初始化、不得注入半初始化 Engine；不得静默。
- 验收：
  - 每类错误均能启动 Tunnel，WARN 含 `component=cache event=cache_disabled reason=<枚举>`，无敏感值；
  - 三种状态（未请求 / 有效但关闭 / 初始化失败）行为分别正确；
  - Cloudflared 自身配置错误仍启动失败（回归）；
  - Close 超时有界且 Orchestrator 关闭完成；
  - 日志 writer 失败不影响请求与 CF 日志。

### 1.7 LIFE-002（不变，补注）

- 现有（存储类降级）保持不变。
- 补注：配置/规则类错误的降级改由 LIFE-005 覆盖，LIFE-002 继续专注存储初始化/恢复类故障。

### 1.8 CFG-009（可选 Admin API）

- 该需求本身仍为可选/Proposed。
- 补注：若 `admin.enabled=true` 属于“显式请求尚未实现能力”，按 D55 归类为 `config_unsupported`：Cache 禁用 + WARN，不启动失败。

---

## 2. 实现计划修订

### 2.1 `docs/implementation-plan.md` §3.3 校验表

| 原行 | 目标行 |
| --- | --- |
| `enabled=false` → `不创建引擎；不注册指标；不启动 admin/scheduler` | `enabled=false` → **保留 Engine 以支持 sampler**；不缓存；不注册指标；不启动 admin/scheduler |
| `probe.enabled=true 且 cache.enabled=false` → `启动失败` | 校验错误优先（D1） → `WARN reason=config_invalid；禁用 Cache` |
| `min_interval > max_interval` → `启动失败` | `WARN reason=config_invalid；禁用 Cache` |
| `max_object_size > max_size` → `启动失败` | `WARN reason=config_invalid；禁用 Cache` |
| `负数/不允许的零值` → `启动失败并指出字段` | `WARN reason=config_invalid；禁用 Cache，指出字段名` |
| `admin.listen 非 loopback 且无 token` → `启动失败` | `WARN reason=config_invalid/config_unsupported；禁用 Cache` |
| `缓存目录不可写/恢复失败` → `禁用缓存，Tunnel 继续（LIFE-002）` | 不变 |
| `未知 YAML 字段` → `严格解析并报错` | 解析器仍报错；集成层 `WARN reason=config_invalid；禁用 Cache` |

### 2.2 `docs/implementation-plan.md` §23.2（L1069）

- 原：`配置错误（CFG-005）必须启动失败；存储初始化/恢复类故障才可按 LIFE-002 禁用缓存并让 Tunnel 继续。`
- 改为：`Cache 专属配置/规则/Engine/Store 初始化错误按 D55/LIFE-005 一律禁用缓存并 WARN，Tunnel 继续；Cloudflared 自身配置错误仍 fail-fast。`

---

## 3. 引用关系修订

### 3.1 `docs/architecture-review/03-cloudflared-integration.md`

- §1 表中 `configuration.go` 行：
  - 原：`配置错误失败启动，非配置错误禁用缓存 | 与 CFG-005/LIFE-002 一致`
  - 改为：`所有 Cache 专属配置/规则/Store 初始化错误降级（D55/LIFE-005）；CF 自身配置仍 fail-fast`
- §2 表中 `0005-tunnel-config.patch` 行：
  - 原：`配置错误失败启动，其他错误禁用`
  - 改为：`所有 Cache 专属错误降级（D55）；CF 自身配置不受影响`

### 3.2 `docs/config-reference.md`

新增小节 `## 配置错误处理（D55）`：

- 所有 Cache 专属配置错误：禁用 Cache + 启动期 WARN，Tunnel 继续；
- 解析器保持严格，错误仍返回给集成层；
- Cloudflared 自身配置错误不受影响；
- WARN 字段：`component=cache event=cache_disabled reason=<枚举> source=<来源>`；
- 禁止输出配置值/路径/URL/敏感头；
- `reason` 枚举：`config_unreadable`、`config_invalid`、`config_conflict`、`config_too_large`、`config_unsupported`、`store_init_failed`。

### 3.3 `docs/audits/...` MD-07 / H-09

- 补注：对 **Cache 专属配置**，D55 取代 MD-07 的 fail-fast 建议；“不得静默接受”要求保留，改为显式 WARN + 禁用 Cache。
- 对 **Cloudflared 自身配置**，MD-07 的 fail-fast 建议不变。
- 安全相关项（`allow_cookie_public`、`assume_public_media`）被忽略时行为更保守（仍旁路），属安全失败方向；但必须 WARN 明示。

---

## 4. 待解决的实现细节（不属于本草案的定稿）

1. **显式性判定（已定）**：`config_unsupported` 只能由用户显式设置触发。采用**显式设置标记**，**不改变现有默认值**：解析层对每个可触发字段（环境变量、YAML、JSON 等来源）记录是否显式设置；默认 `Metrics=true` 不触发降级。
2. **sampler 依赖**：`enabled=false` 时必须保留 Engine（`cache/engine.go:80-92`），不得为“统一”而跳过 Engine。
3. **错误分类入口**：建议在 `cache` 包提供纯分类函数（如 `ClassifyConfigError(err) reason`），不 import 任何 cloudflared 包；由 `cmd/cloudflared/tunnel` 记录 WARN。

---

## 5. 不在本草案范围

- 生产代码与测试接缝实现（另行授权）。
- F8（HIT 读取完整性 / 短正文）单独登记。
- Cache 独立日志级别与独立 Logger（T7b）。
