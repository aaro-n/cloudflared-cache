# 测试与验收

> 需求见 `requirements.md`；架构见 `architecture.md`。
> 原则：先写失败测试，再实现；不得为通过测试删除安全规则。
>
> 本文的需求映射是**目标测试规格**，列出用例不代表代码已实现或已通过。当前已实现功能与测试证据见 [`feature-status.md`](feature-status.md)：T1–T3d、D50、T4a–T4f、T5、T5b、T6、T7、F8、D55/F1、CFG-006 与身份链已实现，其中 T5b/T6/T7/F8/D55-F1/CFG-006 已 `Accepted`；D58 诊断可观测性已实现（`Implemented / VPS Validation Pending`）；T8/T9/T10/T14/T15、D30 等未实现产品功能已 `Abandoned`；T11/T13、D58 VPS 验证与漏洞扫描为 `Pending`（不是产品功能，不标 Abandoned）；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）；真实 GitHub Actions/GHCR/Release 已于 2026-12-23/24 完成首次远程验证；E-002/E-003 采样不在 0.1.0 范围且非交付阻断，ACC-2B-4 已 `Abandoned`。
>
> 第 3.13–3.29 节按实现阶段记录测试；早期阶段中“仍无读写/HIT/MISS”等表述只描述该阶段，不代表当前最终能力（后续 T5/T6/T7 已接入）。

## 1. 测试层次

| 层次 | 目标 | 方式 |
| --- | --- | --- |
| 单元测试 | 键、策略、新鲜度、存储、调度、CAS | 纯函数 + 临时目录 + 可控时钟 |
| 集成测试 | 代理行为、HTTP 语义、singleflight | `httptest.Server` + `fakeOrigin` |
| 故障注入 | 崩溃、磁盘满、损坏、竞态 | 可注入 FS/rename/fsync/clock failpoints |
| 回归测试 | 缓存关闭时与原版一致 | 复用 `proxy` 包测试 + 新增对照测试 |
| 性能测试 | 内存、goroutine、延迟、恢复时间 | benchmark + pprof + 容器限制 |
| 上游兼容 | 升级后仍可构建和通过回归 | CI 每日同步任务 |

## 2. 测试替身

```go
type fakeOrigin struct {
    fn func(*http.Request) (*http.Response, error)
}

type fakeClock struct{ now time.Time }

type failFS struct {
    failRename bool
    failWrite  bool
    failFsync  bool
    diskFull   bool
}
```

要求：

- 所有时间相关逻辑接受 `Clock`，测试不依赖 `time.Sleep`。
- 所有文件操作经过 `StoreFS` 接口，便于注错。
- `fakeOrigin` 必须记录调用次数、请求头、URL，用于断言“探测绕过缓存”“100 并发只回源一次”。

## 3. 需求到测试映射

### 3.1 缓存引擎

| 需求 | 测试重点 |
| --- | --- |
| CACHE-001 | GET/HEAD/POST；HEAD 不覆盖 Body；HEAD 命中 GET 元数据；非安全方法 2xx/3xx 失效 target URI 全部 AE 变体（PD-06A；4xx/5xx/网络错误不失效，跨 URI/跨源不失效；同源 Location 未实现 PD-06B） |
| CACHE-002 | HTTP/2 形态与 QUIC 形态；host 大小写/端口/IPv6；query 顺序；fragment；哈希碰撞 |
| CACHE-003 | `Vary: Accept-Language`；`Vary: *`；多值头；重启后变体命中；D42b 契约矩阵（见上注）：缺失/空/非法语法旁路；`gzip` vs `gzip;q=1` 同 Key；`gzip;q=1, br;q=0.5` vs `gzip;q=0.5, br;q=1` 不同 Key；`gzip, identity` ≡ `identity, gzip`；`identity` ≠ `gzip;q=0`；重复/冲突指令旁路；wildcard 与 allowlist 交互；源站违反协商（identity 请求→gzip 响应）响应准入旁路；HIT 二次校验失败回源；CL 与实际字节不符拒存；D42a Transport 层证据见 `phase0-recon.md` §4.4.1 |
| CACHE-004 | s-maxage/max-age/Expires/Date/Age 表驱动；no-store/private/no-cache/must-revalidate/immutable；重复/多字段 Cache-Control、quoted-string 中逗号/转义、非法语法和未知 directive 保守旁路 |
| CACHE-005 | 200/203/204；500 不覆盖；404/410 默认不缓存；206 不缓存 |

> D42b 已 Accepted（2026-12-06）：五项契约（请求准入/变体 Key/响应准入/存储表示/HIT 回放）整体实现与验收。变体 Key 为**规范化完整协商指令**（保留 q 值与 wildcard，废弃集合归并）：`gzip;q=1, br;q=0.5` 与 `gzip;q=0.5, br;q=1` 不同 Key；`gzip, identity` ≡ `identity, gzip`；`gzip` ≡ `gzip;q=1`；`identity` ≠ `gzip;q=0`。响应 CE 可接受性按 RFC 9110 §12.5.3（identity 隐式可接受；`identity;q=0`/`*;q=0` 排除 identity），为独立纯函数，覆盖链式/多值 `Content-Encoding`、非法语法（解析失败 = 拒绝存储）；客户端显式列出的未知合法 token 属协议可接受，v1 对其 BYPASS 属实现策略，需维护编码 allowlist 并测试 wildcard 交互。补充验收：HIT 二次校验失败按 MISS 回源；`Content-Length` 与实际存储字节数不符拒绝存储；`representation` 属 schema 版本，表示变更需迁移/隔离。

### 3.2 规则与安全

> D44（Accepted）：v1 规则匹配仅限请求阶段属性；响应头规则匹配条件不属于 RULE-001 的 T2 验收范围。响应侧安全准入（Set-Cookie、private/no-store、Vary、SSE、Trailer 等）由 T3 的响应准入测试覆盖，不混入规则匹配测试。

| 需求 | 测试重点 |
| --- | --- |
| RULE-001 | 顺序匹配；路径边界；Host 大小写；请求头条件（缺失、相等、不等、多条件组合、头名大小写、重复/多值、第一条命中后不再选择后续规则、条件不满足时按既定匹配策略处理）；YAML 与 JSON 的 `request_headers` 解析结果一致 |
| RULE-002 | Authorization/Cookie/Signature 隔离；Set-Cookie 不写；两个用户不共享 |
| RULE-003 | read/write/all bypass 分离；bypass reason 指标 |
| RULE-004 | 第一条匹配；未匹配旁路；结构化字段；无表达式注入 |

### 3.3 存储

| 需求 | 测试重点 |
| --- | --- |
| STORE-001 | 目录布局；分片；schema version |
| STORE-002 | 每个写入阶段中断；磁盘满；并发同 Key；旧对象不损坏 |
| STORE-003 | max_size/max_object_size；LRU；失效优先；租约；磁盘低水位 |
| STORE-004 | 正常/异常重启；孤儿 Body；缺 Body 元数据；损坏 JSON；不兼容 schema；符号链接拒绝；目录/文件权限 |

T4 的冻结测试规格见 `docs/review/t4-test-matrix.md`（T4a–T4f）；本表只保留需求级映射，不重复 T4 细节。

### 3.4 新鲜度、验证、探测

> FRESH 条件验证是核心缓存能力；PROBE-001..004 的周期性主动探测、EDF 和内容哈希审计是可选增强，Deferred from v1，不是 v1 发布门槛。未纳入某个版本时应将这些测试标为 N/A/Deferred，而不是失败或通过。

| 需求 | 测试重点 |
| --- | --- |
| FRESH-001 | ETag/Last-Modified；内部 304 合并头并重新准入、客户端收到原 200/203 及 Body；200 expected-generation 替换；404/410 立即逻辑注销且无负缓存；5xx/超时保留旧对象不 stale；映射见 §3.29 与 `docs/review/t7-test-matrix.md` |
| PROBE-001（Deferred） | 同长度变化；相同内容不重写；超 max bytes；探测绕过缓存 |
| PROBE-002（Deferred） | EDF 顺序；重启恢复；SLA 风险；冷门不饿死；并发/速率上限 |
| PROBE-003（Deferred） | 失败退避；成功清零；min/max 边界 |
| PROBE-004（Deferred） | 旧 generation 提交被拒；PURGE 后不复活；并发刷新只有一个提交 |

### 3.5 Grace、并发、HTTP

| 需求 | 测试重点 |
| --- | --- |
| STALE-001/002/003 | grace 内 stale；must-revalidate；keep 边界；503 stale；404/410 不 stale；max_stale |
| CONC-001/002/003 | 100 并发同 Key；等待者取消；等待者上限；队列满；PROBE 相关的同对象任务去重仅在增强纳入版本后验收 |
| HTTP-001/002/003/004/005 | Range/206；Upgrade/101；SSE/未知长度；固定和 `Connection` 动态 hop-by-hop 字段被剥离且 end-to-end 字段保留；otherwise eligible 响应仍可缓存；Trailer/101 依各自规则旁路；HEAD 三种顺序 |

### 3.6 管理、观测、生命周期

| 需求 | 测试重点 |
| --- | --- |
| ADMIN-001/002 | 未授权；精确/前缀/host purge；BAN；在途任务不复活 |
| OBS-001/002/003 | X-Cache 开关；指标计数；日志敏感字段扫描；低基数 |
| LIFE-001/002/003/004 | 关闭透传；只读目录；SIGTERM 有界；上游回归 |

### 3.7 GTS、Cloudflare、上游

| 需求 | 测试重点 |
| --- | --- |
| GTS-001 | `/assets` `no-cache` + ETag；304；`ignore_origin_no_cache` 仅规则生效 |
| GTS-002 | 默认 `/fileserver` 零读写 |
| GTS-003 | 匿名 only；Cookie/Authorization/Signature 不读不写；TTL/PURGE 残留上限；404 主动探测仅在未来 PROBE 增强中测试 |
| GTS-004 | S3 302 旁路 |
| GTS-005 | `/api` 等默认绕过 |
| GTS-006 | 删除后残留时间可观测 |
| CF-001/002 | 仅显式规则注入；不覆盖源站；private/no-store/Set-Cookie 不注入；关闭时无头 |
| UPSTREAM-001..012 | CI 模拟上游变化；白名单 diff；失败阻止发布 |

### 3.8 静态缓存模型

| 需求 | 测试重点 |
| --- | --- |
| STATIC-001 | 未配置路径零读写；显式目录命中；HTML/JSON/API 默认绕行 |
| STATIC-002 | HIT/MISS/BYPASS/EXPIRED/STALE/UPDATING/REVALIDATED 各状态；默认无 X-Cache |
| STATIC-003 | cache lock 并发只回源一次；background update；use_stale；revalidate |
| STATIC-004 | 不存在 `proxy_ignore_headers` 等价开关；扩展名不能单独命中 |
| STATIC-005 | v1 Range 原样回源；206 不写；v2 Range 服务测试 |
| STATIC-006 | 文档映射与实现一致 |

### 3.9 环境变量配置

| 需求 | 测试重点 |
| --- | --- |
| CFG-001 | 不依赖 YAML，仅用环境变量完成目录缓存；未显式启用时默认关闭 |
| CFG-002 | 简单模式生成 `env-static`；未配置路径旁路；多目录/多扩展名 |
| CFG-003 | JSON 多规则；非法 JSON/未知字段/超限规则时 Cache 禁用 + Warn（D55） |
| CFG-004 | 规则来源互斥按来源存在判定（与文件内容无关）：simple 变量 vs `TUNNEL_CACHE_RULES`/`TUNNEL_CACHE_RULES_FILE`；`RULES` vs `RULES_FILE`；独立文件来源 vs 上述三种（含文件不含 `rules` 的情形）→ Cache 禁用 + Warn（D55）；独立文件 + 标量 env 允许合并（env 覆盖）；全局变量两种模式生效 |
| CFG-005 | 缺失路径/非法时长/非法大小/非法 Host 的字段级报错；覆盖 DNS/IP/IPv6、端口 1/65535、空/非数字/越界端口、URL、路径和部分通配符；解析器保持字段级错误，集成层按 D55 降级 |
| CFG-006 | 字段层优先级按 D43：CLI（当前无逐字段 cache flag，层为空）→ env → 独立文件 → 主配置 → 默认；文件选择优先级：`--cache-config` > `CLOUDFLARED_CACHE_CONFIG`；逐对来源覆盖；D43 确认字段级/整对象合并粒度和规则列表语义；当存在其他 Cache payload source 时，env 显式 `false` 按字段层顺序覆盖独立文件、主配置与默认值（不赋予 `false` 额外优先级）；单独设置 `TUNNEL_CACHE_ENABLED=false` 不构成 payload source，也不会单独请求 Cache；断言传给 Engine 的最终 Config；日志无敏感值。接线已实现（T-CFG6-6）；真实启动链路集成测试仍待补，补齐前不得报告该需求组整体通过 |
| CFG-007 | 挂载 JSON/YAML 文件启动；只有文件来源时也能触发加载；YAML 的 `cache.enabled: true` 不依赖 `TUNNEL_CACHE_ENABLED`；显式环境变量 `false` 优先；文件变更重启生效；10+ 规则 |
| CFG-008 | 64 KiB 内联上限/8 KiB 警告/4 MiB 文件/1000 规则/单规则 8 KiB 边界测试；超限按 D55 降级 |
| CFG-009 | 可选 rules/reload 端点；默认关闭；非法文件不切换；无远程下发；显式启用未实现能力按 D55 降级 |

### 3.10 当前已有的可执行配置回归用例

以下是当前代码树中已有的测试名，用于区分“已有测试”与上面的“目标测试规格”；它们不覆盖缓存数据路径，也不等同于需求组已完成。

| 测试 | 覆盖点 | 需求映射 |
| --- | --- | --- |
| `TestFromEnvDefaultDisabled` | 无配置时配置默认关闭（不验证请求路径透传） | CFG-001（默认值部分） |
| `TestRequestedStandaloneYAMLWithoutEnableEnv` | 单独 YAML 来源会触发加载，保留 `cache.enabled: true` | CFG-007 |
| `TestRequestedExplicitFalseOverridesConfigSource` | 存在 payload source（已选独立文件）时，显式 false 仍触发加载请求，仅使最终配置 disabled（测试名保留为历史名称） | CFG-006 / CFG-007（仅启动门控） |
| `TestRequestedInvalidEnableStillRequestsLoad`、`TestRequestedInvalidEnableThenFromEnvFails` | 非法总开关不会被预先判为“未启用”，并在解析阶段返回字段错误 | CFG-005 |
| `TestFromEnvEnvOverridesYAML`、`TestFromEnvEnvDisabledOverridesYAML` | 环境变量覆盖 YAML 全局值，包括显式关闭 | CFG-006（部分优先级） |
| `TestValidateProbeSchedulerEnum` | `probe.scheduler` 只接受 `edf`，其他值返回错误；集成层按 D55 降级 | CFG-005 |
| `TestValidateRuleHosts` | 支持 Host 与拒绝非法格式/端口 | CFG-005 |
| `TestFromEnvJSONRules`、`TestFromEnvFileRules`、`TestFromEnvYAMLRules`、`TestRequestedJSONSourcesWithoutEnableEnv` | JSON、JSON 文件和独立 YAML 的解析路径与请求门控 | CFG-003 / CFG-007 |
| `TestFromEnvJSONUnknownField`、`TestParseYAMLConfigUnknownField` | 严格拒绝未知配置字段 | CFG-003 / CFG-007 |
| `cfg6_pr_test.go`（`TestC6PR*`、`TestC6RequestedFormula`、`TestC6SourcesLog`、`TestC6ApplyLayerDerivedMarkers` 等） | 来源合并优先级、Requested 公式、显式 Set 标记、三态与 D55 降级、静态 `sources` 日志 | CFG-006 / CFG-005 |
| `cfg6_cf_test.go`（`TestC6CF*`） | env 内部与跨来源 `CFG-004` 冲突判定 | CFG-004 |
| `cfg6_env_test.go`、`cfg6_fs_test.go`、`cfg6_yb_test.go`、`cfg6_mc_test.go`、`cfg6_pr_test.go`（C6-ST/FS/YB/MC/EQ/ST 用例） | env 层字段与冲突、文件选择/读取、空文件与 YAML 层边界、主配置节点与字段等价性 | CFG-003 / CFG-004 / CFG-005 / CFG-007 |
| `cfg6_lg_test.go`（`TestC6LGRedactLogValue*` 等） | `RedactLogValue` 纯函数契约：`TUNNEL_CACHE_*` 前缀脱敏、非 Cache 键不处理、无敏感值泄漏；`--cache-config` 由既有 `secretFlags` 处理 | CFG 日志脱敏（C6-LG-01..05） |

**尚缺的对应测试（P3 证据边界）：** 真实 `ReadConfigFile → Configuration.Cache → SetupWithSources → prepareTunnelConfig` 的 in-process 端到端测试受 CFG6 B-4（不新增上游测试文件）约束未加入仓库；C6-MC-10 解码镜像与 `SetupWithSources → Engine.Config/StoreReady` 接线已有测试，组装二进制也已验证非法主 YAML 与顶层重复 `cache:` 的 fail-fast（退出码 1）。日志脱敏按 B-4 保持边界：已有纯函数测试、委托代码审查与现有 tunnel 测试。CFG-006 已按上述证据边界 `Accepted`（2026-12-17）。

### 3.11 配置启动门控的补充用例

以下用例把 `Requested`、`FromEnv` 和上游启动接线分层断言，避免只测一个 helper 就误认为完整配置路径通过。

| 用例 | 输入 | 断言 | 当前状态 |
| --- | --- | --- | --- |
| CFG-GATE-001 | 未设置总开关、无规则来源 | 不请求加载；最终保持默认关闭 | 部分已有：`TestFromEnvDefaultDisabled` 未覆盖上游门控 |
| CFG-GATE-002 | 未设置总开关，YAML 文件 `enabled: true` | 请求加载；最终 `Config.Enabled == true` | 已有单元：`TestRequestedStandaloneYAMLWithoutEnableEnv`；上游 `prepareTunnelConfig` 集成待补 |
| CFG-GATE-003 | 环境变量显式 `false`，YAML `enabled: true` | 总开关关闭优先；最终关闭且启动接线不创建缓存行为 | `FromEnv` 单元已有：`TestFromEnvEnvDisabledOverridesYAML`；上游启动接线集成待补 |
| CFG-GATE-004 | 总开关值非法 | 不得当作“未启用”跳过加载；`FromEnv` 必须返回带字段名的错误 | 已有单元：`TestRequestedInvalidEnableThenFromEnvFails` 同时断言加载请求和字段级错误 |
| CFG-GATE-005 | 单独 JSON / JSON 文件规则来源，未设置总开关 | 规则来源触发解析；JSON 规则本身不启用全局缓存，最终保持关闭 | 已有单元：`TestRequestedJSONSourcesWithoutEnableEnv` 覆盖内联与文件来源的请求门控和默认关闭 |

上述配置门控单测已加入代码树；`SetupWithSources` 层另有 `cfg6_pr_test.go` 覆盖请求公式与三态；真实启动链路已用组装二进制验证非法配置 fail-fast，但 in-process `prepareTunnelConfig` 集成测试仍未加入（CFG6 B-4，保留为 P3 证据边界）。

### 3.12 配置来源合并 D43 / CFG-006 接线（D43 Accepted；实现已接入）

> D43（Accepted 2026-12-06）已确定合并粒度（字段级覆盖 + rules 整体替换 + 显式空清空）；CFG-006 接线设计（D56，Accepted 2026-12-15）已确定两阶段来源、空文件语义与来源级 CFG-004。配置接入已由 T-CFG6-1..7-LG 实现并结合组装二进制证据 `Accepted`（2026-12-17）；这不等同于原测试计划中每个 in-process 集成用例都已加入仓库。
>
> 状态口径：
> - **实现完成**：对应生产代码已经接入；
> - **单元测试通过**：已有对应测试并通过；
> - **P3 证据边界**：真实上游配置解码/启动链路的 in-process 测试受不新增上游测试文件约束未加入，改用组装二进制验证；
> - **测试计划未完成**：原计划中的具体用例尚未实现。
>
> 配置接入与缓存运行时（T5/T6/T7）均已接入；历史阶段注释中的“无读写/HIT”只描述当时状态。

| 用例 | 输入 / 动作 | 断言 | 当前状态 |
| --- | --- | --- | --- |
| D43-PARSE-001 | 分别只提供 CLI、env、JSON 文件、独立 YAML、main `cache:` 来源 | 每个来源独立解析成功或返回来源/字段错误 | 单元测试已有（env/文件/主配置节点）；真实启动链路集成待补 |
| D43-GATE-001 | 各来源单独经过 `prepareTunnelConfig` 启动门控 | 应请求加载的来源会加载；非法配置按 D55 降级（Cache 禁用 + Warn）；不只测试 `Requested` helper | `SetupWithSources` 层已有单元测试；真实 `prepareTunnelConfig` 集成待补 |
| CFG-GATE-003 | YAML `enabled: true` + 显式 `TUNNEL_CACHE_ENABLED=false` | 最终总开关为 false | 已 Accepted；合并语义已有单元测试，真实启动链路集成待补 |
| D43-MERGE-001 | 低优先级配置含多个字段，高优先级来源只设置其中一个 | 未覆盖字段保留，被设置字段覆盖（D43 字段级覆盖） | 单元测试通过（`cfg6_pr_test.go`）；真实启动链路集成待补 |
| D43-LAYER-001 | 各来源解析为 `ConfigLayer`，逐字段断言 Set 状态（未设置/显式 false/零/空串/空列表） | 每来源独立解析；Set 状态正确；运行时 Config 保持值字段 | 机制与 env/YAML 来源已实现并有单元测试；CLI 字段层为空；主配置节点解析已实现；真实启动链路集成待补 |
| D43-LAYER-002 | `rules: null`、`rules: [null]`、`rules: []`、缺省 `rules` 四种输入 | `null`/`[null]` 报配置错误；`[]` 清空；缺省继承 | 已实现并通过（`TestParseYAMLLayerCases`/`TestApplyLayerRulesSemantics`） |
| D43-LAYER-003 | CLI 显式传入 flag 与 CLI 内置默认值的覆盖范围 | 只覆盖显式传入项，内置默认不覆盖文件 | 已裁决；当前无逐字段 Cache CLI flag，该层保持为空（D56）；文件选择由 `SelectConfigFile` 覆盖 |
| D43-LAYER-004 | JSON 重复键、键名大小写（`Max_Size`）、null 全位置、嵌套对象/数组/别名边界 | 全部拒绝；校验限定在缓存配置子树，不影响主配置其他部分 | YAML 层已实现（小写/null/重复/别名拒绝）；JSON 规则（`TUNNEL_CACHE_RULES`）的重复键/大小写严格化仍待后续实施 |
| D43-LAYER-005 | ConfigLayer 与 Config 字段反射同步 | 两结构字段一一对应，新增字段漂移时测试失败 | 已实现（`TestLayerConfigFieldSync`） |
| D43-LAYER-006 | 空缓存配置文件（0 字节/仅空格、LF、CR） | 视为 `{}`，不报错、不启用（D43 第 4 条） | 已实现（`TestC6YB0102EmptyContent` 等）；`ParseYAMLLayer` 空层行为已测 |
| D43-MERGE-002 | 低/高优先级都包含 rules，或高优先级省略/显式提供空 rules | 整体替换（显式空列表清空）；保持 D33 第一条匹配顺序；不得默认追加或静默拼接 | 单元测试通过（`TestC6PR05ExplicitEmptyRulesClear`、`TestC6PR06RulesReplace`、`TestC6PR07EnvRulesReplace`）；真实启动链路集成待补 |
| D43-MERGE-003 | 低优先级含有被高优先级覆盖的非法值 | 先解析全部应加载来源，首个失败停止（main → standalone → env）；保留 CFG-005 字段级错误；集成层按 D55 禁用 Cache 并 Warn | 来源顺序与错误优先级单元测试通过（`cfg6_cf_test.go`、`cfg6_pr_test.go`）；真实启动链路集成待补 |
| D43-ENGINE-001 | 多来源合并完成后调用真实启动链路 | Engine 收到的 Config 与 D43/D56 合并结果逐字段一致 | `SetupWithSources` 返回最终 Config 已有单元测试；真实 `prepareTunnelConfig` 端到端断言待补 |

> 完整测试矩阵（C6-FS / C6-PR / C6-YB / C6-CF / C6-D55 / C6-LG / C6-ST / C6-EQ / C6-MC / C6-CP）与任务拆分 T-CFG6-1..8 见 `docs/review/cfg006-test-plan.md`（B 阶段，Draft）。本节保留需求级用例编号；新计划只细化用例与依赖，不改变本表已 Accepted 的断言。

### 3.13 T2 键与请求准入（已实现，仍无读写）

以下测试已在 `cache/key_test.go`、`cache/matcher_test.go`、`cache/policy_test.go`、`cache/engine_test.go` 中执行；它们只证明“什么可以进入后续 lookup”，不证明 HIT/MISS 或存储正确。

| 用例 | 覆盖 | 断言 |
| --- | --- | --- |
| `TestBaseKeyNormalization` | Host 大小写、默认/非默认端口、DNS 尾点、IP 规范形式、query 顺序、fragment、空路径、EscapedPath、IPv6、HTTP/2 server-form、XFP 取值（D50 后不再影响身份）、`X-Forwarded-Host` 忽略 | 规范化等价与差异符合 §4.1；D50 后需更新 XFP/端口用例 |
| `TestBaseKeyUsesURLHostFallback` / `TestParseRequestTargetErrors` | `req.Host` 为空回退 URL host；非法 host/port/scheme/path；URL userinfo（XFP 用例待 D50 更新） | 错误目标一律 BYPASS |
| `TestRequestHostForLogValidates` | bypass 日志 host 校验 | 非法/超长 Host 不被原样记录 |
| `TestBaseKeyQueryHash` | `query_hash` 口径 | 等于原始 query 的 SHA-256 |
| `TestRuleFirstMatchWins` / `TestDisabledRuleStillMatches` | 第一条匹配；禁用规则终止扫描 | 后续规则不得覆盖显式旁路 |
| `TestRuleHostMatching` / `TestPathPrefixBoundary` / `TestRuleExactPath` / `TestRuleExtensionsAreAdditionalFilter` / `TestRuleMethods` | host/port、路径边界、精确路径、扩展名附加过滤、方法 | `/media` 不匹配 `/mediator`；扩展名不能单独命中 |
| `TestRuleRequestHeaders` / `TestRuleRequestHeaderMultiValue` / `TestRuleRequestHeaderEmptyValue` | 请求头缺失/相等/不等/多条件/多值/空值 | 所有值必须匹配；缺失与空值不同 |
| `TestRequestHeadersJSONYAMLParity` | JSON/YAML `request_headers` | 解析结果一致 |
| `TestCompileMatcherRejectsInvalidHeaderCondition` / `TestValidateRuleRequestHeaders` | 非法头名、大小写重复 | 解析器返回错误（CFG-005）；集成层按 D55 降级 |
| `TestEvaluateRequestAdmissionBypasses` / `TestEvaluateRequestConnectionKeepAliveIsAllowed` | 方法、Upgrade、Range、身份头、请求 no-store、非法 Cache-Control、GET/HEAD Body、URL userinfo、dot-segment/编码分隔符 | 逐项 BYPASS；keep-alive 不旁路 |
| `TestEvaluateRequestEncodedSpaceAllowed` | 普通 `%20` 文件名 | 仍可 eligible |
| `TestEvaluateRequestAcceptEncodingAdmission` | AE 缺失/空/多字段/非法/重复/超预算；正常值与 q 值 | 逐项 BYPASS；规范化结果保留给变体 Key |
| `TestEvaluateRequestRuleSelection` / `TestEvaluateRequestQueryAffectsKey` / `TestBypassDecisionHasNoUsableCacheKey` | 未匹配、扩展名不匹配、host 不匹配、query 影响 key；bypass 不暴露可用 key | reason、key 与 eligible 边界符合预期 |
| `TestEngineEnabledEligibleStillPassthrough` / `TestEngineEnabledAdmissionBypassLogsReason` | enabled 引擎的 T2 行为 | 仍只调用 origin 一次；日志 reason 正确且无敏感值 |

**未覆盖：** `request_headers` 的逗号列表语义不在 v1；D50 的 XFP/URL.Scheme/端口行为变更待后续实现里程碑。

**D50 影响（Accepted，待实现）：** XFP 不再参与身份/准入；`TestBaseKeyNormalization` 的 XFP 优先级用例、`TestParseRequestTargetErrors` 的 XFP 用例、`TestEvaluateRequestAdmissionBypasses/invalid forwarded proto` 将在实现 D50 时更新；新测试矩阵见 §3.19。

### 3.14 T2b Vary 运行时身份（已实现，仍无查找/存储）

| 用例 | 覆盖 | 断言 |
| --- | --- | --- |
| `TestEvaluateResponseVariantImplicitAE` | 无 `Vary` | 仍包含一次隐式 AE；与 `variantKeyFor` 结果一致 |
| `TestEvaluateResponseVariantExplicitAEIsDeduped` | `Vary: Accept-Encoding` | 显式名称移除；与无 Vary 身份一致 |
| `TestEvaluateResponseVariantDifferentAE` | 不同 AE | 身份不同 |
| `TestEvaluateResponseVariantLanguage` | `Vary: Accept-Language` | 不同值不同身份；相同值相同身份 |
| `TestEvaluateResponseVariantMissingVsEmpty` | 缺失 vs 显式空 | 预算相同、Hash 不同 |
| `TestEvaluateResponseVariantFieldLineBoundaryAndOrder` | 单行 `a,b` vs 两行；行序 | 身份不同 |
| `TestEvaluateResponseVariantStar` / `Invalid` / `Budget` | `Vary: *`、非法成员、超预算 | 零 key，不返回部分结果 |
| `TestEvaluateResponseVariantBypassRequest` | T2 bypass 请求 | 不计算 variant |
| `TestEvaluateResponseVariantInvalidInput` | nil 请求/响应 | 保守旁路 |
| `TestEvaluateResponseVariantDoesNotMutateOrConsume` | 对象与 Body | Header/Status/Body 引用不变；Body 未读未关 |
| `TestVariantKeyForCanonicalAEMatchesHeaderParser` | T2 AE 结果复用 | 与 `variantKeyFor` 一致；空 AE 零 key |
| `TestEngineVariantRuntimeDoesNotMutateResponse` | Engine 接线 | origin 只调用一次；响应原样返回；Body 未消费 |

**未覆盖：** 候选索引/查找、响应准入、存储、HIT/MISS；PD-01 仍 `proposed`，PD-15 已由 D50 解决（实现待后续里程碑），F-103 仍 Open。

### 3.15 T3a 响应准入纯函数（已实现，无存储/HIT）

以下用例在 `cache/response_admission_test.go`、`cache/cachecontrol_test.go` 中执行；只证明“响应是否可成为候选”，不证明 freshness 或最终写入。

| 用例 | 覆盖 | 断言 |
| --- | --- | --- |
| `TestEvaluateResponseAdmission` 状态码 | 200/203/204 与 206/3xx/4xx/5xx/101 | 仅 200/203/204 为候选；其余 notAdmissible |
| `TestEvaluateResponseAdmission` Set-Cookie | 非空与空值 | 均 notAdmissible |
| `TestEvaluateResponseAdmission` Cache-Control | `no-store`/`private`（含 qualified）/`no-cache`（含 qualified）/`public`/`max-age`/`s-maxage`/validator/未知 directive/多字段行/引号逗号/转义引号/未闭合引号/空元素/跨行冲突重复 | `no-cache` 可存储但 `revalidate=true`；`private` 不可存储；`public` 不能覆盖 `no-store`/`private`；未知 directive 不绕过已知禁止；语法/冲突 → undecidable |
| `TestEvaluateResponseAdmission` Vary | `*`、非法成员、正常 names | `*`/非法 notAdmissible；正常名称保留 |
| `TestEvaluateResponseAdmission` Content-Encoding | 缺失/空/纯空白/空+值/identity/gzip/多行 | 缺失继续；其余 undecidable；空与缺失不合并 |
| `TestEvaluateResponseAdmission` Content-Length | 未知 `-1`/非法 `<-1`/超限/精确上限/204 未知/204 非零/无效配置 | 逐项 reason；配置 `MaxObjectSize <= 0` 对 200 与 204 均 undecidable |
| `TestEvaluateResponseAdmission` Content-Type | SSE/非法/多值/正常 | SSE notAdmissible；非法/多值 undecidable |
| `TestEvaluateResponseAdmission` Trailer | 声明（含空值）/非 nil（含空 map）/HTTP2 nil/HTTP2 非 nil 空/HTTP1 无/HTTP1 chunked/未知协议 | 声明或非 nil notAdmissible；HTTP2 nil 为候选但 `trailerPending=true`；其余保守 |
| `TestEvaluateResponseAdmission` 边界 | HEAD、T2 bypass、nil 请求/响应 | HEAD/bypass notAdmissible；nil 输入 undecidable |
| `TestResponseDecisionZeroValueFailsClosed` | 零值决定 | 不是候选，admission 为 undecidable |
| `TestEvaluateResponseAdmissionDoesNotMutateOrConsume` | 请求/响应字段与 Body | Header/Status/Body/ContentLength/Trailer/TransferEncoding/ProtoMajor 与请求 Header/Method 不变；Body 未读未关 |
| `TestParseCacheControlPolicy` | 指令集合、quoted-string、delta-seconds 边界、冲突、未知 | 与 T3a 语义一致；非法输入返回错误 |

**未覆盖：** Freshness/Age/Date/Expires（T3b）、响应头过滤与快照（T3c）、Engine 接线（T3d）、存储、HIT/MISS、304；PD-01/PD-02/PD-12 仍 `proposed`，PD-15 已由 D50 解决（实现待后续里程碑），F-103 仍 Open。

### 3.16 T3b Freshness Lifetime 与 Current Age（已实现，无存储/HIT）

以下用例在 `cache/freshness_test.go`、`cache/freshness_age_test.go` 中执行；只证明新鲜度/年龄与复用资格，不证明 HIT 或存储。

| 用例 | 覆盖 | 断言 |
| --- | --- | --- |
| `TestFreshnessLifetimeAndState` 优先级 | `s-maxage`/`max-age`/`Expires` 组合、较小 `s-maxage` 仍胜出 | 首次匹配，不取最大值；显式新鲜度存在时不回退 RuleTTL |
| `TestFreshnessLifetimeAndState` Expires | 正常/过早/等于 Date/`"0"`/非法/多个相同/多个不同/混合非法 | 非法或冲突 → lifetime=0（stale），非 undecidable |
| `TestFreshnessLifetimeAndState` Date | 缺失/空/非法/多值 | 缺失用接收时间且 `dateMissing=true`；空/非法/多值 → undecidable |
| `TestFreshnessLifetimeAndState` RuleTTL | 正常/0/负值/无 | 正常回退并取整秒；0 → stale；负值/无 → undecidable |
| `TestFreshnessLifetimeAndState` 溢出 | `max-age`/`s-maxage` = MaxInt64 | 饱和到 `2^31` 秒 |
| `TestCurrentAge` | RFC 9111 §4.2.3 各分量 | apparent/delay/corrected/resident 正确；未来 Date 与负值夹为 0；亚秒向下取整 |
| `TestParseAgeSeconds` | 缺失/合法/0/前导零/空白/列表/多行/首成员非法/空/负数/`+5`/小数/溢出 | 缺失 0；列表取首；首成员非法或负数 → 忽略（0）；溢出饱和 `2^31` |
| `TestFreshnessReuseFlags` | `no-cache`、`IgnoreOriginNoCache`、`must-revalidate`、`proxy-revalidate`、`s-maxage`、`immutable`、`public` | `no-cache` → revalidate；override 只清除 revalidate 不放开 stale；`s-maxage` 隐含 proxy-revalidate；immutable 不延长 lifetime |
| `TestParseResponseDate` | 缺失/合法/空白/空/非法/多值 | 缺失用接收时间；其余非法/多值 → 错误 reason |
| `TestEvaluateFreshnessNonRelaxation` | 非候选 admission、伪造 fresh、零值 | 非候选 → undecidable；`usableWithoutValidation` 双重检查 |
| `TestEvaluateFreshnessInvalidInput` | nil 响应、零时间、时间倒序 | invalid_input / time_anomaly |
| `TestEvaluateFreshnessDoesNotMutateOrConsume` | admission/响应/Header/Body | 字段不变；Body 未读未关 |

**未覆盖：** 响应头过滤与快照（T3c，见 §3.17）、Engine 接线（T3d）、存储、HIT/MISS、304、Age/Date 头写出；PD-01/PD-02/PD-12/PD-17 仍 `proposed`，PD-15 已由 D50 解决（实现待后续里程碑），F-103 仍 Open。

### 3.17 T3c 响应头过滤与可缓存快照（已实现，无存储/HIT）

以下用例在 `cache/response_headers_test.go`、`cache/response_snapshot_test.go` 中执行；只证明“哪些头/表示能进入快照”，不证明存储或 HIT。

| 用例 | 覆盖 | 断言 |
| --- | --- | --- |
| `TestFilterResponseHeadersRemovesHopByHopAndProxyFields` | 固定 hop-by-hop、代理专属、Age/CL、端到端字段 | 禁用字段全删；未知/语义字段保留；源 Header 不变 |
| `TestFilterResponseHeadersDynamicConnection` | `Connection`/`Proxy-Connection` 多行、逗号、OWS、大小写、非法 token、受保护字段 | 动态字段删除；非法 token → `connection_invalid`；受保护字段 → `semantic_field_removed` |
| `TestFilterResponseHeadersCanonicalizesKeys` / `TestFilterResponseHeadersNil` | 非 canonical key、nil Header | canonicalize 后过滤；nil 返回空 map |
| `TestBuildResponseSnapshotReady` | 200/203 正常响应 | ready；保留端到端字段；删除 hop-by-hop/Age/CL；bodyLength/freshness 正确 |
| `TestBuildResponseSnapshotTrailer` | 声明、实际条目、空 non-nil、HTTP/2 pending、HTTP/1.1、HTTP/3、chunked | 声明/条目拒绝；HTTP/2 pending；非 chunked 无 pending；其他 undecidable |
| `TestBuildResponseSnapshotFraming` | `resp.TransferEncoding`、TE 头、HTTP/2 连接头、未知协议、CL 非法/空/溢出/冲突/不一致、204、未知长度、Body nil | 逐项拒绝；204 bodyLength=0；CL 头被删除 |
| `TestBuildResponseSnapshotSafety` | Set-Cookie（含空/被 Connection 隐藏）、CE（含空/被隐藏）、Uncompressed、非候选、HEAD、freshness undecidable、错误状态码 | 过滤前拒绝；非候选不产生快照 |
| `TestBuildResponseSnapshotCarriesFreshness` | stale 与 `revalidate=true` | 原样携带，不把 stale 变 fresh |
| `TestBuildResponseSnapshotInvalidInput` | nil 响应 | `invalid_input` |
| `TestBuildResponseSnapshotDoesNotMutateOrConsume` | 源 Header/状态/CL/Trailer/Body、admission/freshness、快照独立性 | 不修改/不消费；深拷贝隔离 |
| `TestResponseSnapshotZeroValueFailsClosed` | 零值快照 | 非 ready，state=undecidable |

**未覆盖：** Engine 接线（T3d）、存储、HIT/MISS、304；qualified `no-cache` 字段级剥离；PD-02 CE、PD-17 Date；PD-15 已由 D50 解决（实现待后续里程碑）。

### 3.18 T3d Engine 响应管线接线（已实现，纯 passthrough）

以下用例在 `cache/pipeline_test.go`、`cache/pipeline_engine_test.go`、`cache/pipeline_passthrough_test.go` 中执行；只证明管线串联、时间采样与 passthrough 等价性，不证明存储、HIT 或再验证。

| 用例 | 覆盖 | 断言 |
| --- | --- | --- |
| `TestEvaluateResponsePipelineComposition` | 200 + Date + max-age + Vary + CL | variant 计算、admission candidate、fresh、snapshot ready、`cacheCandidate=true`；Body 不读不关；Header 不变 |
| `TestEvaluateResponsePipelineRejections` | Set-Cookie、CE、`Vary: *`、Trailer 声明 | admission 三态正确；`cacheCandidate=false`；不产生 ready 快照 |
| `TestEvaluateResponsePipelineCandidateSemantics` | `max-age=0`、`no-cache`+max-age、`must-revalidate`+max-age=0 | 候选成立；stale/staleAllowed/revalidate 与 T3b 一致 |
| `TestEvaluateResponsePipelineInvalidInput` | nil 请求、nil 响应、非 eligible | 零值结果；不计算 variant；无候选 |
| `TestEvaluateResponsePipelineZeroTimes` | 零值时间 | freshness `undecidable`、无候选；variant/admission 仍计算 |
| `TestSafeResponsePipelineRecovers` | 闭包 panic / 正常闭包 | panic → `internalError` 且无候选；正常结果原样返回 |
| `TestFreshnessConfigFor` | 规则 TTL / defaults / nil 规则 | RuleTTL 与 `IgnoreOriginNoCache` 解析正确 |
| `TestEngineT3dTimeSampling` | eligible 200 成功 | 依次采样 3 次；origin 进入时已采样 1 次；`freshnessInput` 精确匹配；Body 未消费 |
| `TestEngineT3dOriginErrorSkipsPipeline` | origin 返回 error | 只采样 RequestTime；管线不调用；返回原 error |
| `TestEngineT3dIneligibleSkipsClockAndPipeline` | Authorization/bypass | 不采样时间；管线不调用；响应原样 |
| `TestEngineT3dPipelinePanicIsFailOpen` | 管线 panic | 返回原响应；不向外 panic；Body 未消费 |
| `TestEngineT3dResponseAndErrorPassThrough` | `resp+err` 同时非 nil | 两者原样返回；管线不调用；只采样 RequestTime |
| `TestEngineT3dUsesIngressSnapshot` | origin 原地改写 Method/Host/Header | 管线看到原始 ingress，不见 origin 改写 |
| `TestEngineT3dNilResponseSkipsPipeline` | nil response + nil error | 返回 nil,nil；采样 1 次；管线不调用 |
| `TestEngineT3dNoDiskWrites` | enabled + DiskPath | 请求后目录仍不存在（无写入） |
| `TestEngineT3dNoHIT` | 连续两次相同请求 | origin 调用两次（无 HIT） |
| `TestEngineT3dNoResponseLogs` | enabled eligible | 仅一条既有 `cache_request`；无 response/snapshot/freshness/admission 事件 |
| `TestEngineT3dConcurrentPassthrough` | 50 并发 | origin 计数正确；无共享可变状态；`-race` 通过 |
| `TestEngineT3dPassthroughEquivalence` | 普通 200、可过滤 hop-by-hop、`Uncompressed`+`Close`、204、Set-Cookie、CE、Trailer、`Vary: *`、origin error、resp+err、nil/nil、bypass | 响应指针与逐字段不变；error 不变；Body 未被读/关且读回内容正确 |

**未覆盖：** T4 存储与索引、T5 MISS 写入、T6 HIT/singleflight、T7 再验证；HIT 仍关闭；PD-15 已由 D50 解决并实现（见 §3.19）。

### 3.19 D50 固定 scheme 身份（已实现）

D50 于 2026-12-11 Accepted，取代 D16；P0–P3 已按 TDD 实现（`key.go`、`policy.go`、`matcher.go` 注释）。HIT 仍关闭，无存储。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| XFP 等价性 | `TestBaseKeyIgnoresForwardedProto`、`TestEvaluateRequestForwardedProtoIgnored` | 缺失/`http`/`https`/`HTTP`/`ftp`/空/重复行/`http, https`/OWS 全部不旁路；相同 `baseKey` |
| `URL.Scheme` 有效性 | `TestBaseKeyURLSchemeDoesNotChangeKey` | 空、`http`、`https`、`HTTP`/`HttpS` 允许且相同 `baseKey` |
| `URL.Scheme` 异常 | `TestParseRequestTargetErrors` 新增行 | `" http"`、`"https "`、`"\thttps"`、`"http:"`、`"http x"`、`ftp`、`ws`、`wss` → `errKeyInvalidScheme`；不做空白裁剪 |
| 异常 URL 结构 | `TestParseRequestTargetErrors` 既有行 | opaque URL、userinfo、缺失 host、非 `/` 开头 path 仍按原错误旁路 |
| QUIC 形态 | `TestEvaluateRequestEmptySchemeEligible`、`TestBaseKeyURLSchemeDoesNotChangeKey` | 空 `URL.Scheme` + 相对 path + Host header → eligible；与其他 scheme 相同 `baseKey` |
| 端口归一化 | `TestBaseKeyPortNormalizationFixed443` | 无端口/`:443`（任意 scheme）同键；`:80`/`:8080` 独立 |
| 规则匹配 | `TestRuleHostMatching`（更新） | `:443` 匹配无端口与显式 `:443`；`:80` 只匹配显式 `:80`；无端口规则匹配任意端口 |
| `keySchemeToken` 独立性 | `TestNormalizePort` | `normalizePort(port,hasPort,defaultPort)` 随 `defaultPort` 变化；token 不参与；`defaultPortForScheme` 已删除 |
| Header 不变性 | `TestEngineIgnoresForwardedProtoAndPreservesHeaders` | `origin.last == req`；Header 深拷贝一致；XFP 值不变；origin 调用 1 次 |
| 其他准入不变 | `TestEvaluateRequestAdmissionBypasses`（仅删 XFP 行） | Authorization/Cookie/Signature/Range/Upgrade/Body/unsafe path 仍按原 reason 旁路 |
| T3d passthrough 不变 | `TestEngineT3d*` 既有用例 | 响应/Header/StatusCode/Body/错误不变；origin 调用次数不变；无 HIT；Body 不读不关 |
| 版本 | `TestBaseKeyVersionIsolation` | `baseKeyVersion=="v2"`；硬编码 v1 预映像哈希不同 |

**验证：** `go test`/`-race`/`vet`/`-cover`（86.9%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未开放 HIT；T4 设计已冻结，T4a 已实现。

### 3.20 T4a 对象身份、schema、metadata allowlist、Variant 布局（已实现）

D52/PD-01 B 的 T4a 切片已按 TDD 实现；HIT/MISS 未开放。T4b 见 §3.21，T4c 见 §3.22，T4d 见 §3.23，T4e 见 §3.24，T4f 见 §3.25。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| AE-only 身份 | `TestT4AParseVaryNamesAEOnly`、`TestEvaluateResponseVariantNonAERejected` | 缺失/空/仅 AE 允许；`Accept-Language`、`X-Custom`、混合字段、非法成员 → 不可存储；`Vary: *` → `varyNeverStore`；显式 AE 去重 |
| 变体版本 | `TestT4AVariantHashVersionV2` | `variantHashVersion=v2`；与 Base Key v2 独立判断 |
| 对象身份 | `TestT4AObjectIdentityVersions` | Base Key v2、Variant v2；v1、短 hash、大写 hash 拒绝 |
| 磁盘 schema | `TestT4ADiskSchemaVersions` | schema `v1`/metadata format `v1`；不兼容版本、零 generation、非法状态/长度/hash/年龄拒绝 |
| Metadata allowlist | `TestT4AMetadataHeaderAllowlist`、`TestT4AMetadataJSONPrivacy` | 仅允许 Cache-Control/Content-Type/Date/Expires/Etag/Last-Modified/Vary/Content-Encoding/Content-Language；Set-Cookie/Cookie/Authorization/Connection/Age/CL/TE/未知头拒绝；JSON 无原始 URL/Query/身份头 |
| Metadata 构建 | `TestT4AMetadataFromSnapshot` | 仅 ready snapshot；过滤非 allowlist 头；保留 ETag/Last-Modified/Content-Encoding；非法 body hash 拒绝 |
| Variant 布局 | `TestT4ALayoutVariantIndependent`、`TestT4ALayoutHashOnly`、`TestT4ALayoutSharding` | 每 Variant 独立 meta/body；路径只含 hash；分片 `<k0:2>/<k2:4>`；generation 只进 body |
| 临时/trash 布局 | `TestT4ALayoutTempSameRoot` | temp/trash 位于 `<root>/v1` 下；拒绝 `..`/分隔符/safe-name 逃逸 |
| 容量 | `TestT4ADiskSchemaVersions` | `body_length > max_object_size` 拒绝 |
| 准入边界 | `TestT4AStorageEligibility`、`TestT4AMetadataServiceable` | notAdmissible/undecidable 不存；candidate 单独不是提交许可；fresh 可服务；no-cache/stale 可存但不可直接服务 |
| 依赖/scope | `TestT4ANoForbiddenKVImports`、`TestT4ANoEngineStorageWiring`、`TestT4ANoHITMISSWiring` | 不引入 bbolt/Badger/Pebble/Redis；T4a 不接线 Engine；无 HIT/MISS/singleflight |

**验证：** `go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go test -cover ./cache/...`（86.9%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未推送，未开放 HIT。

### 3.21 T4b 临时文件、原子发布与 durability（已实现）

T4b 实现 `publishObject`：Body 临时文件 → 可选 fsync → Body rename → Metadata 临时文件 → 可选 fsync → Metadata rename。`none` 只保证同文件系统 rename 可见性；`sync` 额外对文件与父目录执行 fsync。任何运行期错误都会回滚本次创建的文件；进程崩溃留下的孤儿 Body 由 T4c 恢复处理。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 正常发布 | `TestT4BPublishNone`、`TestT4BPublishEmptyBody` | Body/Metadata 最终路径存在；长度/SHA-256 与元数据一致；tmp 清空 |
| none durability | `TestT4BPublishNone` | 不调用文件或目录 fsync |
| sync durability | `TestT4BPublishSync` | Body/Metadata 各 1 次文件 fsync；各自父目录 1 次目录 fsync |
| 超限 | `TestT4BPublishTooLarge` | 返回 `errPublishObjectTooLarge`；无最终对象；tmp 清空 |
| Body 读取错误 | `TestT4BPublishBodyReadError` | 无最终对象；tmp 清空 |
| Body 写入错误（磁盘满模拟） | `TestT4BPublishBodyWriteError` | 无最终对象；tmp 清空 |
| Body rename 失败 | `TestT4BPublishBodyRenameError` | 无最终对象；tmp 清空 |
| Metadata 创建/写入失败 | `TestT4BPublishMetadataCreateError`、`TestT4BPublishMetadataWriteError` | 已发布 Body 回滚；无 Metadata；tmp 清空 |
| Metadata rename 失败 | `TestT4BPublishMetadataRenameKeepsOldMetadata` | 旧 Metadata 保持不变；新 Body 回滚 |
| 目录 fsync 失败 | `TestT4BPublishSyncDirError` | sync 模式失败关闭；无最终对象 |
| 取消 | `TestT4BPublishCanceled` | `context.Canceled`；无最终对象 |
| 输入校验 | `TestT4BPublishInvalidInputs`、`TestT4BPublishInvalidMetadata` | nil body/非法 durability/空 FS/v1 identity/非法 metadata 拒绝 |

**验证：** `go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go test -cover ./cache/...`（86.4%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未推送；T4b 本身不实现索引、恢复、租约、淘汰或 HIT/MISS（索引/恢复见 §3.22）。

### 3.22 T4c 启动扫描、配对校验、索引重建与 Ready 契约（已实现）

T4c 新增 `store_index.go`（单 map 索引、`serviceable` 判定）、`store_recover.go`（`store` 类型、`recover`、Ready/失败状态）与 `store_scan.go`（目录扫描、metadata/Body 配对、长度与 SHA-256 校验、清理、写探针、深度限制、符号链接拒绝、严格 JSON）。`storeFS` seam 扩展 `removeAll`/`readDir`/`stat`/`lstat`/`open`；`store_layout.go` 增加 `metadataRoot`/`bodyRoot`。恢复完成前 `ready()==false`；任一扫描/清理错误都会清空索引并保持未 Ready，调用方据此禁用缓存并继续 passthrough。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 启动扫描与索引重建 | `TestT4CRecoverRegistersValidObject`、`TestT4CRecoverScalesToManyObjects`、`TestT4CRecoverIsIdempotent` | 合法对象注册；48 对象分片扫描；重复扫描结果一致且不删除有效文件 |
| 配对与长度 | `TestT4CRecoverRemovesLengthMismatch`、`TestT4CRecoverRemovesGenerationMismatch`、`TestT4CRecoverRemovesMetadataWithoutBody` | 不注册；metadata/Body 清理 |
| SHA-256 | `TestT4CRecoverRemovesHashMismatch` | 不注册；配对文件清理 |
| 损坏/不兼容元数据 | `TestT4CRecoverRemovesCorruptMetadata` | 非法 JSON、尾随 JSON、不兼容 schema/identity 均隔离，不崩溃 |
| 未知字段 | `TestT4CRecoverRejectsUnknownMetadataFields` | 含 `raw_url` 等非 allowlist 字段的 metadata 被拒绝 |
| 孤儿/旧 generation | `TestT4CRecoverRemovesOrphanBody`、`TestT4CRecoverRemovesOldGeneration` | 孤儿旧 Body 删除；当前 generation 保留 |
| 临时/trash | `TestT4CRecoverRemovesTempFiles`、`TestT4CRecoverClearsTrash` | tmp 清空；trash 尽力清理 |
| 符号链接/目录权限 | `TestT4CRecoverRejectsSymlinkBody`、`TestT4CRecoverRejectsSymlinkedRoot`、`TestT4CRecoverCreatesPrivateDirs` | Body 或扫描根为符号链接时拒绝；新建目录 0700 |
| 清理失败/边界 | `TestT4CRecoverFailsOnCleanupError`、`TestT4CRecoverRejectsDeepDirectory`、`TestT4CRecoverRejectsOversizedMetadata` | 清理失败、超深目录、超大 metadata 均失败关闭 |
| Ready/失败隔离 | `TestT4CRecoverRegistersValidObject`、`TestT4CRecoverFailsWhenRootNotWritable`、`TestT4CRecoverFailsWhenScanFails`、`TestT4CRecoverFailureAfterSuccessClearsIndex`、`TestT4CRecoverCanceled` | 恢复前/失败后不 Ready；失败清空索引；取消中止 |
| 访问时间 | `TestT4CRecoverRestoresLastAccess` | 优先 metadata snapshot；缺失回退 metadata mtime |
| stale | `TestT4CRecoverKeepsStaleButNotFresh`、`TestT4CIndexEntryServiceable` | 过期对象保留但不可直接服务；未来对象可服务 |
| 索引基础 | `TestT4CIndexUpsertLookup`、`TestT4CIndexNilSafe` | 替换/查找/空索引安全；完整并发租约属 T4d |

**验证：** `go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go test -cover ./cache/...`（86.1%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未推送；T4c 本身未实现租约/淘汰（T4d 见 §3.23），未接 Engine、无 HIT/MISS。启动期对通过结构检查的对象执行 SHA-256 校验；惰性/按需校验不作为 v1 要求（维护者 2026-12-12 已批准）。

### 3.23 T4d 写入租约、generation fencing 与读引用（已实现）

T4d 新增 `store_lease.go`（写租约、`commitObject`、generation 计数、`invalidate`/`evict`、pending Body 删除）与 `store_reader.go`（`openObject`、按 generation 的读引用、`objectReader`、Double Close 安全）。`store_index.go` 增加 `remove`/`snapshot`；`store_recover.go` 串行化扫描、活跃租约时返回 busy，并从恢复的 metadata generation 初始化 fence。提交全程持有写租约锁；发布后再次校验 fence，旧 generation 只能回滚，不能覆盖或删除新对象。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 写租约 | `TestT4DWriteLeaseSingleCommitter`、`TestT4DConcurrentWriteLeaseSingleWinner` | 同一 key 仅一个提交者；busy；release 幂等 |
| 租约前置 | `TestT4DWriteLeaseRequiresReady`、`TestT4DAcquireWriteContextCanceled`、`TestT4DCommitRequiresValidLease` | 未 Ready/取消/外来或已释放租约拒绝 |
| 提交与 generation | `TestT4DCommitRegistersAndAdvancesGeneration`、`TestT4DRecoverInitializesGenerationFence` | 提交注册并递增 generation；恢复后从 metadata 续接 fence |
| 旧 generation 防护 | `TestT4DStaleCommitAfterInvalidate`、`TestT4DInvalidateDuringCommitRollsBack` | Invalidate 与 Commit 交错时旧提交回滚，不覆盖新状态 |
| 读引用与替换/淘汰 | `TestT4DOpenEvictWaitsForClose`、`TestT4DCommitKeepsOldBodyForReaders` | 活跃读取期间 Body 不删除；引用归零后删除 |
| Close 与读错误 | `TestT4DDoubleCloseReleasesOnce`、`TestT4DReadErrorReleasesLease` | Close 只释放一次；EOF/读错误最终释放 |
| 取消 | `TestT4DContextCanceledOperations` | open/invalidate/commit 均返回 `context.Canceled` |
| 恢复隔离 | `TestT4DConcurrentRecoverSerialized`、`TestT4DRecoverRejectsActiveLease` | 并发扫描串行；活跃租约时拒绝重扫且保持 Ready |
| 并发索引/读写淘汰 | `TestT4DConcurrentIndexUpdates`、`TestT4DConcurrentOpenEvictRace` | race detector 通过；无提前删除 |

**验证：** `go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go test -cover ./cache/...`（86.0%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未推送；T4d 直接删除 Body，trash/淘汰策略与重试归 T4e（见 §3.24）；未接 Engine、无 HIT/MISS。

### 3.24 T4e 容量、淘汰、Trash 与 MinFreeBytes（已实现）

T4e 新增 `store_capacity.go`（`storeLimits`、usage/reserved、`MinFreeBytes`、writable、maintain、`estimateMetadataLength`、`errCapacityExceeded`/`errFreeSpaceLow`/`errDiskCheckFailed`）、`store_evict.go`（Keep 到期优先、LRU、trash rename/删除/重试、body 删除重试）与 `store_disk_linux.go`/`store_disk_other.go`（Statfs、ENOSPC/EDQUOT/EMFILE 分类）。`store_lease.go` 提交预检/记账、evict 走 trash；`store_reader.go` touch `LastAccess`；`store_recover.go` 初始化账本并拒绝在途删除时重扫；`config.go`/`layer.go`/`yaml.go`/`env.go` 增加 `MinFreeBytes`。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 配置 | `TestT4EMinFreeBytesDefaultAndValidation`、`TestT4EMinFreeBytesFromEnv`、`TestT4EMinFreeBytesFromYAML`、`TestT4EMinFreeBytesLayer` | 默认 0；负数拒绝；env/YAML/layer 均解析 |
| 容量与预留 | `TestT4ECapacityRejectsBeforeWrite`、`TestT4EConcurrentReservationsRespectBudget` | 超预算不写文件；并发预留不突破 max_size |
| metadata 预留上界 | `TestT4ESmallBudgetAccountsMetadata`、`TestT4ESmallBudgetRejectsMetadataOverflow`、`TestT4ECommitNeverExceedsMaxSize`、`TestT4EConcurrentCommitsRespectMetadataBudget` | 极小 max_size 下实际 metadata 计入 usage；提交后不超 max_size；预算不足时写前拒绝且无文件；并发不能绕过 |
| MinFreeBytes | `TestT4EMinFreeBytesDisabled`、`TestT4EMinFreeBytesRejectsLowSpace`、`TestT4EMinFreeBytesAllowsSufficientSpace`、`TestT4EStatfsFailureRejects`、`TestT4ERejectionLeavesReadsWorking` | 0 关闭；低值/Statfs 失败拒写；足够值允许；已有对象仍可读 |
| 淘汰顺序 | `TestT4EEvictionExpiredBeforeLRU`、`TestT4EEvictionLRU`、`TestT4ETouchMovesObjectOutOfLRU` | Keep 到期优先；再按 LastAccess；打开会 touch |
| Trash | `TestT4EEvictMovesToTrashAndDeletes`、`TestT4EEvictWaitsForReader`、`TestT4ETrashDeleteFailureRetries`、`TestT4EBodyDeleteFailureQueuesAndRetries`、`TestT4ERestartAfterTrashFailure` | 有读者时保留；删除失败入队重试；不复活；usage 只在移除后扣减 |
| Invalidate 隔离 | `TestT4EInvalidateMetadataFailureKeepsObject` | metadata 删除失败时对象保持索引可读 |
| 资源恢复 | `TestT4EENOSPCStopsAndRecovers`、`TestT4EEDQUOTRequiresProbe`、`TestT4EEDQUOTProbeCleanupFailure`、`TestT4EEMFILEOnlyFailsCurrentOperation`、`TestT4ERecoveredWriteFailureReDisables` | ENOSPC 按空间恢复；EDQUOT 仅探测成功且清理成功才恢复；EMFILE 不永久停写；恢复后失败重新停写 |
| 账本 | `TestT4ECommitUsageAccounting` | 提交计入 Body+metadata；失效归零 |

**验证：** `go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go test -cover ./cache/...`（85.4%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未推送；未接 Engine、无 HIT/MISS；T4f 见 §3.25。

### 3.25 T4f 崩溃注入与综合验证（已实现）

T4f 新增 `store_lifecycle.go`（`store.shutdown(ctx)`：拒绝新写入/打开，按 ctx 有界排空在途写入与删除，排空后清理 `tmp/` 并置未就绪）、`store_crash_test.go`、`store_lifecycle_test.go`、`store_t4f_scope_test.go`；`store_recover.go` 增加 `closing`/`closed` 状态，`store_lease.go`/`store_reader.go` 在关闭期间返回 `errStoreClosed`。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 崩溃注入恢复 | `TestT4FCrashInjectionRecovery`（13 个子用例） | 临时 Body/metadata、孤儿 Body、缺 Body metadata、完整配对、trash 场景重启不注册半成品；控制对象不丢；tmp/trash 清空；二次恢复幂等 |
| 旧 generation | `TestT4FCrashBeforeOldGenerationCleanup` | 新 generation 注册并可读；旧 generation 在新对象确认后才删除 |
| 恢复失败 | `TestT4FCrashRecoveryFailureKeepsStoreDisabled` | 清理失败时 Store 不 Ready、记录错误；修复后重启恢复完整对象（LIFE-002） |
| 并发+恢复 | `TestT4FConcurrentWorkThenRecover` | 并发 commit/open/invalidate 后重启只注册完整对象（-race） |
| 优雅关闭 | `TestT4FShutdownDrainsWriterThenClose`、`TestT4FShutdownBoundedTimeout`、`TestT4FShutdownCleansTemporaryFiles`、`TestT4FShutdownThenRecover` | 先拒绝新任务再排空在途写入；ctx 超时有界返回且写入回滚；清理临时文件；关闭后可重启（LIFE-003） |
| hop-by-hop | `TestT4FMetadataNeverPersistsHopByHop` | metadata 与回放不含 Connection/Keep-Alive/Proxy-Connection/Transfer-Encoding/Upgrade（T4-050） |
| Trailer scope | `TestT4FTrailerDecisionStaysOutOfStorage` | `nil`/空 Trailer 等价；HTTP/2 pending 交由 T5；metadata 不载体 Trailer 决策（T4-040） |

**验证：** `go test -count=1 ./cache/...`、`go test -race -count=1 ./cache/...`、`go vet ./cache/...`、`go test -cover ./cache/...`（85.5%）、`./scripts/verify.sh 2026.12.0`、`check-decisions.sh`、`git diff --check` 均通过。未提交，未推送；未接 Engine、无 HIT/MISS；T4-044 由既有 T3d passthrough 回归证明。

### 3.26 T5 单请求 MISS 写入（已实现并验收）

T5 新增 `store_stream.go`（推送式流写入）、`store_staged.go`（`publishStagedBody`）、`tee.go`（`teeBody`）；`engine.go` 增加 `store` seam 与 `maybeTee`。写路径仅在准入通过且可存储时启用，Engine 仍不 lookup/HIT。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 提交与恢复 | `TestT5GetMissCommitsAndRecovers`、`TestT5EmptyBody200Commits` | 完整 Body 提交；重启 recover 可读；空 200 提交 |
| 流式 | `TestT5StreamingBeforeEOF` | origin 未完前客户端已能读到首段 |
| 中断/错误不提交 | `TestT5ClientCloseBeforeEOFDrops`、`TestT5OriginReadErrorDrops`、`TestT5LengthMismatchDrops`、`TestT5TrailerAtEOFAborts` | 不提交；tmp 清空 |
| 错误隔离 | `TestT5StoreWriteFailureStillForwards`、`TestT5CapacityRejectionStillForwards`、`TestT5MinFreeBytesRejectionForwards`、`TestT5WriteErrorDisablesStore` | 客户端 Body 完整；ENOSPC 停写 |
| 准入/方法 | `TestT5HeadAnd204NotWritten`、`TestT5ImplicitAEAndNonAEVaryNotWritten`、`TestT5NonStorablePassthroughEquality`、`TestT5VariantIsolation` | HEAD/204/缺省 AE/非 AE Vary 不写；不同 AE 隔离 |
| 并发/生命周期 | `TestT5GenerationStaleRollsBack`、`TestT5StoreClosedDoesNotWrite`、`TestT5LeaseBusyForwards`、`TestT5ConcurrentDistinctKeys` | fence 回滚；关闭/租约忙不写；并发不同 Key（-race） |
| durability/隐私 | `TestT5DurabilityMapping`、`TestT5MetadataHasNoSecrets` | `meta/full` 同步；metadata 无 URL/AE/Cookie |

**验证：** `go test`/`-race`/`vet`/`-cover`（84.4%）、`verify.sh`、`check-decisions.sh`、`file-size`、`git diff --check` 均通过。未接 HIT/MISS；Store 进程生命周期未接。

### 3.27 Store 生产生命周期集成（已实现并 `Accepted`，2026-12-17 独立复审）

`Engine` 新增 `Open(ctx)`/`Close(ctx)`/`StoreReady()`；`cache/engine_store.go` 按配置构建 layout/limits 并 Recover，成功才 attach。补丁 `0005` 启动时 `Open`，补丁 `0004` 关闭时 10s 内 `Close`，补丁 `0006` 将 `Orchestrator.WaitForShutdown()` 纳入进程级 `wg`，保证正常退出前关闭排空完成。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 禁用 no-op | `TestEngineOpenDisabledIsNoop` | 禁用时不创建 store |
| 启动恢复与写入 | `TestEngineOpenRecoversAndWrites` | Open 后 Ready；写后可重启恢复 |
| 失败 passthrough | `TestEngineOpenFailureLeavesPassthrough` | Open 失败不 attach store；响应完整转发（LIFE-002） |
| 关闭 | `TestEngineCloseIdempotentAndStopsWrites`、`TestEngineCloseBoundsStuckWriter`、`TestEngineCloseCleansTemp` | 关闭后 passthrough；超时有界；tmp 清理（LIFE-003） |
| 幂等/取消 | `TestEngineDoubleOpenIdempotent`、`TestEngineOpenCanceled` | 重复 Open/Close 安全；取消 ctx 不就绪 |

**验证：** `go build ./...`、`go test ./cache/... ./orchestration/ ./cmd/cloudflared/tunnel/`、`-race`、`vet`、`verify.sh`、`patch boundary`、`check-decisions.sh`、`file-size`、`git diff --check` 均通过。关闭顺序：无缓存时 `Close` no-op；有缓存时 `gracePeriod` + 10s 有界；`waitToCloseLastProxy` 关闭 `proxyShutdownC` 后 `Close` 返回并 `close(shutdownDone)`，join goroutine 只等待 `shutdownDone`，无死锁。

### 3.28 T6 HIT + MISS singleflight（已实现并 `Accepted`，2026-12-17 独立复审）

按 D54 冻结：GET 新鲜对象 HIT、同对象 MISS singleflight、HIT 重算 Age、复用请求准入、释读引用。`cache/hit.go`（`lookupIdentity`/`serveHit`/`cacheCurrentAge`/`ceAcceptable`）、`cache/flight.go`（`flightGroup`）、`Engine.flightMiss`/`forwardMiss`。

| 用例 | 测试 | 断言 |
| --- | --- | --- |
| 第二次 HIT 不回源 | `TestT6SecondRequestHitsWithoutOrigin` | origin 仅 1 次 |
| HIT 头/CL/Age | `TestT6HitSynthesizesHeadersAndAge` | `Content-Length`、`Content-Type`、`Age=600` |
| 过期 MISS | `TestT6ExpiredObjectMisses` | 过期对象回源 |
| no-cache 不无验证服务 | `TestT6NoCacheObjectIsNotServedWithoutValidation` | 已存但回源 |
| 条件请求旁路 | `TestT6ClientConditionalBypassesHit` | `If-None-Match` 回源 |
| HEAD 不读缓存 | `TestT6HeadIsNotServedFromCache` | HEAD 回源 |
| 变体隔离 | `TestT6VariantIsolation` | 不同 AE 不共享 |
| 并发只回源一次 | `TestT6ConcurrentMissSingleOrigin` | 100 并发 origin 恰 1 次 |
| 读引用释放 | `TestT6HitCloseReleasesReadRef`、`TestT6HitEarlyCloseReleasesReadRef` | 读后/提前关闭均无残留 |
| 重启后 HIT | `TestT6RestartStillHits` | recover 后可命中 |
| leader 失败释放 | `TestT6LeaderOriginErrorReleasesFlight` | 下一请求可回源 |
| 等待者超限 bypass | `TestT6WaiterBypassStillServes` | 不返回 503，正常响应 |
| 失效后 MISS | `TestT6InvalidatedObjectMisses` | invalidate 后回源 |
| 非 GET 旁路 | `TestT6NonGetBypassesCache` | POST 不读不写 |
| flight 角色/等待者计数 | `TestT6FlightGroupRolesAndWake`、`TestT6FlightGroupWaiterDoneIsInstanceScoped` | leader/follower/bypass；按实例计数 |
| 等待者取消不影响 leader | `TestT6WaiterCancelDoesNotCancelLeader` | waiter 及时退出；leader 完成提交；后续请求 HIT（channel 屏障，无 Sleep） |
| CE 纯函数 | `TestT6CeAcceptable` | CE 与 AE 兼容性表 |

**验证：** `go test ./cache/`、`-race`（含 T6 重复 10 次）、`vet`、`-cover`（84.7%）、`verify.sh`、`check-decisions.sh`、`file-size`、`git diff --check` 均通过。注意：T3c 按 PD-02 Accepted 方案 A 仅允许无 `Content-Encoding` 的响应，因此 v1 只存储 identity 表示；`ceAcceptable` 为防御性纯函数。

### 3.29 T7 条件再验证（已实现并 `Accepted`，2026-12-17 最终独立复审）

按 D57 与 T7 Accepted / Frozen 契约实现同步条件再验证：仅 GET、仅过期或要求再验证的现存 200/203（204 不参与）；validator 优先 ETag 其次 Last-Modified；请求从原始 ingress 快照重建、无条件回退最多一次；客户端条件请求读写全旁路；源站 304 为内部验证响应，不直接返回客户端，客户端收到原缓存对象对应的正常 200/203 响应及 Body；304 合并后重新准入、Vary/freshness/完整性/头过滤；非 AE 的 Vary 变化逻辑退休旧对象而不创建新 variant；200/203 expected-generation 原子替换，不可缓存或不完整 Body 逻辑退休旧对象；404/410 立即逻辑注销且无负缓存；5xx/网络错误保留旧对象且不 stale。存储层使用统一 retired-body ledger、`claimKind` + `claimToken`、两阶段容量账目、双 reader 生命周期与锁外 metadata 删除复核；详见 `docs/review/t7-implementation-plan.md` 与 `docs/architecture.md` §8.4。

**测试文件与映射：**

- `cache/t7_request_test.go`：请求构造/旁路/再验证编排、304 成功刷新与最终响应、200 替换/退休、404/410、零缓存、验证失败回退、generation stale、客户端取消、已验证提交失败退休。
- `cache/t7_304_test.go`：304 合并/Header/Date、独立失败原因、最终响应头校验、FIX-1 两个测试与 FIX-3 缺失 Body 测试。
- `cache/t7_generation_test.go`：统一 ledger 阶段账目、retry token 与迟到回调、metadata retry claim/溢出、rollback、expected-generation lease、退休成功/NotExist/错误回滚/不确定修复/身份不匹配禁止删除、重启 orphan 清理、同 Key 不同 generation 并存。
- `cache/t7_error_test.go`：双 reader 与最后释放清理、旧 generation 清理隔离、retired Body retry token、maintain 清理、shutdown 行为、刷新校验与容量排除、FIX-2 与 FIX-3 其余测试。
- `cache/t7_lock_test.go`：M0-ACC-1 锁门禁补证，四个测试覆盖场景 A/B/C1/C2——同步 retirement 与 maintenance retry 的 metadata 删除/复核 I/O 阻塞期间 `s.mu.TryRLock()` 可获取、retiring 状态与账目一致、失败复核保持 fail-closed；首次运行 `baseline pass`，未伪造红灯。
- 完整用例名与 FIX-1/2/3 红/绿灯记录见 `docs/review/t7-test-matrix.md`；FIX-1/2/3 的红灯与绿灯证据分别记录，不用于补齐或倒推 T7 阶段 7。

**三个实现门禁与遗留事实：**

- 双 reader：已通过测试证据覆盖（copy reader EOF 释放 pin、response reader 独立保持 pin、退休不影响已打开 reader、generation 变化不使用旧 reader、最后 reader 释放后清理）。
- 容量账本：已通过测试证据覆盖（各阶段占用互斥、清理失败保留占用、清理成功只扣一次、刷新排除当前 Key、排除后不足不自淘汰）。
- 锁与文件 I/O：**已通过测试证据覆盖并关闭**。`cache/t7_lock_test.go` 的四个测试覆盖同步 retirement（`retireObjectWithLease`）与 maintenance retry（`retryOneLedgerMetadata`）的 metadata 删除和复核 I/O；阻塞期间验证 `s.mu.TryRLock()` 成功、状态与账目一致以及失败复核 fail-closed。首次运行 `baseline pass`，未伪造红灯。覆盖范围仅限上述 retirement 路径的 metadata 删除/复核，不包含普通 `invalidate`/`evict` 的 `removeObjectGeneration`。
- 保留偏差：T7 阶段 7 测试在实现前编写但未保留独立红灯输出，继续作为 TDD 验收偏差（P3）留档。T7 已于 2026-12-17 最终独立复审 `Accepted`；锁门禁关闭不等于整个 0.1.0 已具备发布准入。
- `PD-02` / `PD-04` 保持 `Accepted + evidence_status=needed`（缺失证据不声称已取得）；E-003 / GTS 304 真实环境采样不在 0.1.0 范围、不再作为交付阻断。T3c 当前按 PD-02 方案 A 仅允许无 CE；§3.28 中“PD-02 未决”为当时历史描述。
- 最终回归依据实施报告记录：`go test ./cache/... -count=1`、`-race`、`go vet ./cache/...`、`go build ./...`、coverage 85.6%、filesize（OK，13 warnings）、patch boundary（OK）、`.build` 同步一致、`git diff --check` 通过；本节不代表在文档修改时重跑这些命令。
- M0-ACC-1 补证执行记录：`go test -run 'TestT7.*Metadata.*Lock' -v -count=1 ./cache` 四个测试首次运行全部 `PASS`（`baseline pass`）；随后 `go test ./cache/... -count=1`、`go test -race ./cache/... -count=1`、`go vet ./cache/...` 通过，`go run ./scripts/filesize/main.go` 为 file-size OK（13 warnings，`t7_lock_test.go` 585 行无告警），`.build/2026.12.0/cache/t7_lock_test.go` 与源文件一致。详见 `docs/review/t7-test-matrix.md`。

## 4. 集成测试场景

可编程源站至少模拟：核心缓存/条件验证场景按当前版本验收；无 Validator 的同长度变化主动探测仅在 PROBE 获批纳入版本后执行。

- 200 + ETag；
- 200 + Last-Modified；
- 200 无 Validator；
- 304；
- （PROBE Deferred）无 Validator 的同长度 Body 变化检测；
- 404/410；
- 500/503；
- 延迟响应；
- 连接重置；
- Chunked/未知长度；
- SSE；
- WebSocket Upgrade；
- Vary（含 `Accept-Encoding` 与 Transport 线上值对照，D42）；
- Cache-Control 重复字段、quoted-string 逗号/转义和非法语法；
- hop-by-hop 响应头、多个 `Connection` 字段及其动态命名字段：断言清洗后可缓存字段仍命中、连接专属字段不回放；Trailer/101 按独立准入规则旁路；
- Set-Cookie；
- Authorization/Cookie/Signature；
- 302 + Location（S3 预签名）；
- 204、206、Range。

## 5. 故障注入

核心存储/刷新路径必须覆盖下列相关故障；PROBE 专属故障（探测超时、探测期间 PURGE、探测队列满）仅在 PROBE 被批准纳入版本后成为该版本验收项。

必须覆盖：

- 写入任意阶段进程退出（重开 Store 验证）；
- 磁盘满；
- 文件损坏；
- 元数据版本不兼容；
- （PROBE 可选增强）探测任务超时；
- （PROBE 可选增强）探测过程中触发 PURGE；
- 两个刷新任务竞态；
- 源站 5xx；
- 队列满；
- 客户端中途断开；
- rename/fsync 失败；
- （PROBE 可选增强）配置热更新期间探测执行。

## 6. 性能测试

至少报告：

- HIT P50/P95/P99；
- MISS P50/P95/P99；
- 读写吞吐；
- 100/1,000/3,000 对象下 RSS 与索引内存；
- 并发 1/10/50/100 下 goroutine 数；
- （PROBE 可选增强）探测带宽与队列积压；
- 2 GiB 缓存启动恢复时间；
- 磁盘满时退化行为。

不得在没有实测的情况下宣称固定命中率或延迟目标。

## 7. 命令

仓库根目录没有 `go.mod`；所有 Go 测试、覆盖率、vet 和 build 命令都必须在组装后的上游模块目录执行。当前验证基线为 `2026.12.2` / commit `73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df` / Go `1.27.5`（D59/D61；`upstream.lock` 仅为人工参考，不决定构建快照）。

```sh
GOTOOLCHAIN=go1.27.5 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df ./scripts/assemble.sh 2026.12.2
cd .build/2026.12.2
export GOTOOLCHAIN=go1.27.5
export GOSUMDB=sum.golang.org
export GOPROXY=https://goproxy.cn,direct

# 缓存包
go test -coverprofile=coverage.out ./cache/...
go tool cover -func=coverage.out
go test -race ./cache/...
go vet ./cache/...

# 接入相关包
go test -skip TestConcurrentRequestsToSameDst ./cache/... ./proxy/... ./ingress/... ./orchestration/... ./config/... ./cmd/cloudflared/tunnel/...

# 全量构建
go build ./...

# 仓库根目录：文件规模门禁与补丁边界
cd ../..
go run ./scripts/filesize/main.go
./scripts/check-patch-boundary.sh 2026.12.2
```

## 8. 日志隐私扫描

除敏感字段外，决策日志字段须符合 OBS-003 固定列表：`TestEngineLogFixedFields` 逐行断言不出现白名单外字段（如 `method`）；`TestEngineDisabledEmitsNoLog` 锁定 LIFE-001：关闭的引擎逐请求零开销透传、不产生决策日志。

测试应自动扫描日志输出，确保不出现：

- `Cookie:`、`Authorization:`、`Signature:`；
- 完整 query 或签名参数；
- Body 内容；
- 管理 token；
- 源站内部地址（除非显式配置允许）。

## 9. 发布门槛

见 `requirements.md` 第 5 节。任何一条适用于当前版本的门槛未通过不得发布；Deferred 功能不作为当前版本的通过条件。周期性无 Validator PROBE 未纳入 v1，只有在维护者重新批准纳入某一版本后，PROBE 测试才成为该版本门槛。`go test -cover` 的总体百分比只代表当前纳入构建的代码；若核心缓存路径尚未实现或未进入测试范围，不得据此宣布缓存需求/发布门槛完成。

## 10. CI 与发布门禁（当前实现）

当前仓库使用统一 `.github/workflows/pipeline.yml`（D64；修订 D63 第 2–4 条），取代原 test-image/candidate-image/promote-release/upstream-check/ai-gate-check；legacy `.github/workflows/release-image.yml` 已于 2026-12-25 删除（历史 runs 保留）。主要路径：

| 任务 | 触发/位置 | 内容 |
| --- | --- | --- |
| `precheck` | 所有 pipeline 触发 | 解析事件/mode、固定一次 upstream snapshot；test 读旧 `:test`、release/schedule 读旧 `:latest` metadata 生成 CF+项目基线（不存在→`none`，labels 不完整→test/release `incomplete`+WARN，schedule 不完整 fail-closed，读取/格式错误 fail-closed）；`release: published` 校验 tag/版本并生成自动 RC 版本（正式 OCI tag 已存在则 `formal_image_exists` 跳过）；`schedule` 无正式 Release 或无 `latest` 镜像时跳过；无正式 Release 的 schedule 不访问 GHCR/上游；已移除手动 `mode=candidate` |
| `verify` | precheck 后（需要构建时） | `scripts/verify.sh`：文件规模、决策校验、CI helper 测试、组装/commit 校验、Go 版本解析、补丁边界、构建、全包测试、cache race/vet 与二进制构建 |
| `ai-gate` | verify 通过后（需要 AI 时） | 先由 `ai-compat-evidence.sh` 生成证据：有基线时提供 CF 变更摘要、项目 commit diff 摘要（patch 摘要仅取 cache/patches 生产源码，测试文件保留在 files/commits）与当前目标上游上下文，无基线时仅提供当前目标上下文；真实 Cloudflare Workers AI 兼容性门禁（输入项目介绍、插入点、证据包；输出仅 `PASS`/`BLOCKER`/`UNCERTAIN`，仅 `PASS` 继续，异常/截断/缺上下文统一 `UNCERTAIN`） |
| `publish` | push main / manual test | 推送 `:test`；PR 只 verify 不发布；旧 `:test` metadata 仅作 AI 基线输入（D65），不参与构建跳过 |
| `candidate` / `prepare` / `release` | release published / promote / recover | release event 经 verify+AI gate 后创建 Candidate Pre-release；`prepare` 自动运行，`release` 经 `release-promotion` Environment 人工审批后写正式 OCI/Git tag、GitHub Release 并更新 `latest`（已发布 recovery 只读校验不回滚；手动 Release-first promote 用 guarded `update-latest`） |
| `publish-upstream` | schedule（上游变化） | verify+AI gate 通过后直接发布 `latest`、`v<CF>-<PROJECT>`、`v<CF>-<PROJECT>-<BUILD_TIME>`、`<BUILD_TIME>`；无 Environment、无 contents write、不创建正式项目 tag/Release；与 `release` 共享 `ghcr-latest-push` 互斥 |

离线契约/行为测试由 `scripts/test-ci-*.sh`（含 `test-ci-resolve-release.sh`）覆盖并接入 `verify.sh`。真实 GitHub Actions、GHCR 与 `v0.1.0` 发布流程历史记录为已于 2026-12-23 完成首次远程验证（2026-12-25 对账待核实，见 `feature-status.md` §4.2a），D62 统一 pipeline 于 2026-12-24 完成远程验证；D63/D64/D65 修正仅本地离线测试，远程复验待执行；T13 最小真实环境与 D58 VPS 验证仍为 `Pending`。本地 `go test`/race/vet 仍应在组装目录 `.build/<tag>/` 中执行（先运行 `scripts/assemble.sh` 或用 `scripts/verify.sh`）。
