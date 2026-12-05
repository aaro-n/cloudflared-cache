# 测试与验收

> 需求见 `requirements.md`；架构见 `architecture.md`。
> 原则：先写失败测试，再实现；不得为通过测试删除安全规则。
>
> 本文的需求映射是**目标测试规格**，列出用例不代表代码已实现或已通过。当前可执行测试主要覆盖配置解析、校验和透传骨架；缓存读写、规则运行时匹配、存储、探测、Admin 等仍未实现。当前阶段和最近一次验证结果见 `docs/README.md`。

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
| CACHE-001 | GET/HEAD/POST；HEAD 不覆盖 Body；HEAD 命中 GET 元数据 |
| CACHE-002 | HTTP/2 形态与 QUIC 形态；host 大小写/端口/IPv6；query 顺序；fragment；哈希碰撞 |
| CACHE-003 | `Vary: Accept-Language`；`Vary: *`；多值头；重启后变体命中 |
| CACHE-004 | s-maxage/max-age/Expires/Date/Age 表驱动；no-store/private/no-cache/must-revalidate/immutable |
| CACHE-005 | 200/203/204；500 不覆盖；404/410 默认不缓存；206 不缓存 |

### 3.2 规则与安全

| 需求 | 测试重点 |
| --- | --- |
| RULE-001 | 顺序匹配；路径边界；Host 大小写；请求头/响应头条件（各条件缺失、相等、不等、多条件组合） |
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

### 3.4 新鲜度、验证、探测

> FRESH 条件验证是核心缓存能力；PROBE-001..004 的周期性主动探测、EDF 和内容哈希审计是可选增强，Deferred from v1，不是 v1 发布门槛。未纳入某个版本时应将这些测试标为 N/A/Deferred，而不是失败或通过。

| 需求 | 测试重点 |
| --- | --- |
| FRESH-001 | ETag/Last-Modified；304 合并头；200 替换；404/410；5xx 保留 |
| PROBE-001（Deferred） | 同长度变化；相同内容不重写；超 max bytes；探测绕过缓存 |
| PROBE-002（Deferred） | EDF 顺序；重启恢复；SLA 风险；冷门不饿死；并发/速率上限 |
| PROBE-003（Deferred） | 失败退避；成功清零；min/max 边界 |
| PROBE-004（Deferred） | 旧 generation 提交被拒；PURGE 后不复活；并发刷新只有一个提交 |

### 3.5 Grace、并发、HTTP

| 需求 | 测试重点 |
| --- | --- |
| STALE-001/002/003 | grace 内 stale；must-revalidate；keep 边界；503 stale；404/410 不 stale；max_stale |
| CONC-001/002/003 | 100 并发同 Key；等待者取消；等待者上限；队列满；PROBE 相关的同对象任务去重仅在增强纳入版本后验收 |
| HTTP-001/002/003/004/005 | Range/206；Upgrade/101；SSE/未知长度；逐跳头；HEAD 三种顺序 |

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
| CFG-003 | JSON 多规则；非法 JSON/未知字段/超限规则失败 |
| CFG-004 | 简单变量与 JSON 同时设置 → 启动失败；全局变量两种模式生效 |
| CFG-005 | 缺失路径/非法时长/非法大小/非法 Host 的字段级报错；覆盖 DNS/IP/IPv6、端口 1/65535、空/非数字/越界端口、URL、路径和部分通配符 |
| CFG-006 | 优先级 CLI > env > 独立文件 > 主配置 > 默认；逐对覆盖测试；显式 `TUNNEL_CACHE_ENABLED=false` 的关闭优先级；日志无敏感值。CLI/主配置接线未实现前，将对应项标记为未实现，不得报告通过 |
| CFG-007 | 挂载 JSON/YAML 文件启动；只有文件来源时也能触发加载；YAML 的 `cache.enabled: true` 不依赖 `TUNNEL_CACHE_ENABLED`；显式环境变量 `false` 优先；文件变更重启生效；10+ 规则 |
| CFG-008 | 64 KiB 内联上限/8 KiB 警告/4 MiB 文件/1000 规则/单规则 8 KiB 边界测试 |
| CFG-009 | 可选 rules/reload 端点；默认关闭；非法文件不切换；无远程下发 |

### 3.10 当前已有的可执行配置回归用例

以下是当前代码树中已有的测试名，用于区分“已有测试”与上面的“目标测试规格”；它们不覆盖缓存数据路径，也不等同于需求组已完成。

| 测试 | 覆盖点 | 需求映射 |
| --- | --- | --- |
| `TestFromEnvDefaultDisabled` | 无配置时配置默认关闭（不验证请求路径透传） | CFG-001（默认值部分） |
| `TestRequestedStandaloneYAMLWithoutEnableEnv` | 单独 YAML 来源会触发加载，保留 `cache.enabled: true` | CFG-007 |
| `TestRequestedExplicitFalseOverridesConfigSource` | 显式 false 不因文件来源触发启动加载 | CFG-006 / CFG-007（仅启动门控） |
| `TestRequestedInvalidEnableStillRequestsLoad`、`TestRequestedInvalidEnableThenFromEnvFails` | 非法总开关不会被预先判为“未启用”，并在解析阶段返回字段错误 | CFG-005 |
| `TestFromEnvEnvOverridesYAML`、`TestFromEnvEnvDisabledOverridesYAML` | 环境变量覆盖 YAML 全局值，包括显式关闭 | CFG-006（部分优先级） |
| `TestValidateRuleHosts` | 支持 Host 与拒绝非法格式/端口 | CFG-005 |
| `TestFromEnvJSONRules`、`TestFromEnvFileRules`、`TestFromEnvYAMLRules`、`TestRequestedJSONSourcesWithoutEnableEnv` | JSON、JSON 文件和独立 YAML 的解析路径与请求门控 | CFG-003 / CFG-007 |
| `TestFromEnvJSONUnknownField`、`TestParseYAMLConfigUnknownField` | 严格拒绝未知配置字段 | CFG-003 / CFG-007 |

**尚缺的对应测试：** 通过真实 `prepareTunnelConfig` 验证 YAML-only 启动接线；CLI/主配置优先级；Host 校验错误经过 JSON/YAML 加载后能指出规则和字段。`FromEnv` 层显式环境变量关闭覆盖 YAML 的解析结果已有单元测试，但不能替代上游启动接线集成测试。补齐前不得仅凭这些单元测试宣称整个 CFG 需求组通过。

### 3.11 配置启动门控的补充用例

以下用例把 `Requested`、`FromEnv` 和上游启动接线分层断言，避免只测一个 helper 就误认为完整配置路径通过。

| 用例 | 输入 | 断言 | 当前状态 |
| --- | --- | --- | --- |
| CFG-GATE-001 | 未设置总开关、无规则来源 | 不请求加载；最终保持默认关闭 | 部分已有：`TestFromEnvDefaultDisabled` 未覆盖上游门控 |
| CFG-GATE-002 | 未设置总开关，YAML 文件 `enabled: true` | 请求加载；最终 `Config.Enabled == true` | 已有单元：`TestRequestedStandaloneYAMLWithoutEnableEnv`；上游 `prepareTunnelConfig` 集成待补 |
| CFG-GATE-003 | 环境变量显式 `false`，YAML `enabled: true` | 总开关关闭优先；最终关闭且启动接线不创建缓存行为 | `FromEnv` 单元已有：`TestFromEnvEnvDisabledOverridesYAML`；上游启动接线集成待补 |
| CFG-GATE-004 | 总开关值非法 | 不得当作“未启用”跳过加载；`FromEnv` 必须返回带字段名的错误 | 已有单元：`TestRequestedInvalidEnableThenFromEnvFails` 同时断言加载请求和字段级错误 |
| CFG-GATE-005 | 单独 JSON / JSON 文件规则来源，未设置总开关 | 规则来源触发解析；JSON 规则本身不启用全局缓存，最终保持关闭 | 已有单元：`TestRequestedJSONSourcesWithoutEnableEnv` 覆盖内联与文件来源的请求门控和默认关闭 |

上述三个配置门控单元用例已加入代码树；仍建议新增组装后的 `prepareTunnelConfig` 集成测试，验证真实上游启动接线。测试未实现或未执行前，表中“待补”不得改成“通过”。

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
- Vary；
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

仓库根目录没有 `go.mod`；所有 Go 测试、覆盖率、vet 和 build 命令都必须在组装后的上游模块目录执行。

```sh
./scripts/assemble.sh 2026.3.0
cd .build/2026.3.0
export GOPROXY=https://goproxy.cn,direct
export GOSUMDB=off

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
./scripts/check-patch-boundary.sh 2026.3.0
```

## 8. 日志隐私扫描

测试应自动扫描日志输出，确保不出现：

- `Cookie:`、`Authorization:`、`Signature:`；
- 完整 query 或签名参数；
- Body 内容；
- 管理 token；
- 源站内部地址（除非显式配置允许）。

## 9. 发布门槛

见 `requirements.md` 第 5 节。任何一条适用于当前版本的门槛未通过不得发布；Deferred 功能不作为当前版本的通过条件。周期性无 Validator PROBE 未纳入 v1，只有在维护者重新批准纳入某一版本后，PROBE 测试才成为该版本门槛。`go test -cover` 的总体百分比只代表当前纳入构建的代码；若核心缓存路径尚未实现或未进入测试范围，不得据此宣布缓存需求/发布门槛完成。

## 10. CI 任务建议

| 任务 | 触发 | 内容 |
| --- | --- | --- |
| `unit` | 每次 push | `go test ./cache/...` |
| `race` | 每次 push | `go test -race ./cache/... ./proxy/...` |
| `vet` | 每次 push | `go vet ./cache/...` |
| `integration` | 每次 push | httptest 场景表 |
| `upstream-assemble` | 每日 | 检测 tag、拉取上游 + 复制 cache + 应用 patches、构建、回归、白名单 diff |
| `perf` | 手动/每周 | benchmark、内存、恢复时间 |
| `security` | 每周 | 依赖漏洞、日志扫描 |

说明：以上是 CI 目标建议，不代表 workflow 已存在；当前仓库尚无 `.github/workflows/`。`unit`/`race`/`vet`/`integration` 都应在组装目录 `.build/<tag>/` 中执行，先运行 `scripts/assemble.sh`。
