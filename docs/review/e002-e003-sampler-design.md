# E-002 / E-003 临时只读采样器设计（未实现）

- 日期：2026-12-09
- 状态：设计稿。未实现代码，未改变任何登记状态。
- 前置：`e002-e003-sampling-plan.md`；PD-01 仍 `proposed / needed / n/a`，Gate 0 未关闭。
- 目标：在不改变代理与缓存行为的前提下，取得 E-002 与 E-003 所需的聚合计数。

## 1. 调用链核查结论

| 位置 | 事实 |
| --- | --- |
| `proxy.ProxyHTTP` | `proxy/proxy.go` L95；HTTP 请求入口，匹配 ingress 规则后进入 `proxyHTTPRequest` |
| `proxy.proxyHTTPRequest` | `proxy/proxy.go` L201；设置 Connection、User-Agent、TransferEncoding 后调用 `p.roundTrip`（L236） |
| `Proxy.roundTrip` | `proxy/proxy.go` L71–76；若存在 `cacheEngine`，调用 `cacheEngine.RoundTrip(req, origin)` |
| `cache.Engine.RoundTrip` | `cache/engine.go` L38；当前是透传骨架；`Enabled=false` 时直接 `origin.RoundTrip` |
| `ingress.httpService.RoundTrip` | `ingress/origin_proxy.go` L35–58；在 Engine 之后改写 URL.Host、X-Forwarded-Host、Host 与 SNI |
| Engine 创建 | `cmd/cloudflared/tunnel/configuration.go` 调用 `cache.SetupWithSources`（主配置节点 + CLI selector）；存在 payload source 或启用请求时创建透传 Engine |

由此确认两个观测点都在 `cache.Engine.RoundTrip` 内：

1. **请求侧（E-002）**：Engine 收到的 `req` 尚未经过 `httpService` 的 Host/URL 改写，也尚未进入 `http.Transport`，因此看到的是 cloudflared 收到的入站 `Accept-Encoding`，不会被 Transport 自动补 gzip 污染。
2. **响应侧（E-003）**：Engine 拿到的是 `origin.RoundTrip` 的原始响应，早于 `proxyHTTPRequest` 复制/写入响应头，因此能看到源站 `Vary`。

**结论：无需修改上游文件，也不需要新增 patch；采样器只落在 `cache/` 自有的 `engine.go` 与新增临时文件。**

## 2. 启用条件与配置

- 启用变量：`TUNNEL_CACHE_SAMPLE`，取值 `e002`、`e003`、`both`；未设置时不启用。
- 输出变量：`TUNNEL_CACHE_SAMPLE_OUT`，指向 JSON 快照文件；未设置时只写结构化日志摘要。
- 间隔变量：`TUNNEL_CACHE_SAMPLE_INTERVAL`，默认 5 分钟；允许 `60s` 到 `1h`。
- 采样时必须让 Engine 存在但缓存保持关闭：

```sh
TUNNEL_CACHE_RULES='[{"name":"sample-noop","hosts":["*"],"paths":["/__cache_sample_never__"]}]'
TUNNEL_CACHE_SAMPLE=both
TUNNEL_CACHE_SAMPLE_OUT=/var/tmp/cache-sample.json
```

单独设置 `TUNNEL_CACHE_ENABLED=false` 时不构成 payload source，不请求加载也不会创建 Engine；与 `TUNNEL_CACHE_RULES`/`TUNNEL_CACHE_RULES_FILE` 等 payload source 共存时仍会创建 Engine，但最终配置保持 `Enabled=false`。默认 `Enabled=false` 时 Engine 已是严格透传；Engine 被创建只表示透传 Engine 存在，不等于 Store 已打开或缓存已经启用。

## 3. 采样器结构

### 3.1 文件

| 文件 | 作用 | 生命周期 |
| --- | --- | --- |
| `cache/sample_observe.go` | 分类器、聚合器、快照输出 | 临时，采样结束删除 |
| `cache/sample_observe_test.go` | 分类与聚合测试 | 临时，采样结束删除 |
| `cache/engine.go` | 增加前后两个只读钩子 | 采样结束删除钩子 |

不修改 `Engine` 的公开 API，不新增配置字段，不写磁盘缓存。

### 3.2 钩子

```go
func (e *Engine) RoundTrip(req *http.Request, origin Origin) (*http.Response, error) {
    e.sampleRequest(req)
    resp, err := e.roundTripInner(req, origin) // 原逻辑原样搬入
    e.sampleResponse(req, resp, err)
    return resp, err
}
```

`sampleRequest` 与 `sampleResponse` 在未启用采样时是空操作（一次原子布尔读取），不改变请求/响应对象。

采样器不得改变 `e.cfg.Enabled`，不得读取或写入缓存存储。启用观测前后，`Enabled` 必须保持 false（或运维显式设定值），并在每次快照中记录 `engine_enabled` 以供核对。

### 3.3 内存与并发

- 枚举类计数使用固定大小数组，不随请求增长。
- Vary 字段名与唯一资源标识使用有上限的 map；达到上限后只增加 `overflow` 计数，不继续插入。
- 计数器用 `sync/atomic`；map 用短临界区 `sync.Mutex`。快照在同一锁下复制，不与写入竞争。
- 采样窗口为“进程启动至当前”，不支持运行时重置；若需要新窗口，重启进程并生成新的 `run_id`。
- 每个请求的额外分配必须有界：AE 分类最多扫描 8192 字节；Vary 字段名最多读取 64 字节；唯一资源只计算一次截断哈希。

## 4. E-002 分类

### 4.1 样本选择

- 仅统计方法 `GET`、`HEAD`。
- 带 `Upgrade` 的请求单独计数，不进入 PD-01 统计。
- 每个 `Engine.RoundTrip` 调用计一次请求；响应计数按是否返回 `resp` 计。

### 4.2 分类维度

复用 P3 的解析规则与错误值（`parseAcceptEncoding`、`errors.Is`），只记录分类，不保存 token 原值：

| 维度 | 取值 |
| --- | --- |
| presence | missing / empty / non-empty |
| field lines | 1 / 2 / 3+ |
| length | ≤ 8192 / > 8192 |
| token set | gzip / br / zstd / deflate / identity / other / mixed |
| q | none / full / fractional / zero / invalid |
| syntax | valid / malformed / duplicate / too-large / multi-field |

`>8192` 的输入按现有预算直接归类为 `too-large`，不继续完整解析。

### 4.3 计数

- 使用固定枚举计数（数组），不保存原始 token 组合。
- 一次请求最多几次原子加；不构建 join 字符串。
- `>8192` 的输入只计入 `too-large`，不再调用完整解析，避免为采样重复放大扫描成本。

## 5. E-003 分类

### 5.1 样本选择与统计基数

- 仅统计方法 `GET` 且 `err == nil`、`resp != nil`、`resp.StatusCode == 200`、`resp.Body != nil` 的响应；其他状态只记计数，不进入 PD-01 判定。
- 路径只按前缀分类：`/assets`、`/fileserver`、`other`；不记录完整 URL。
- 每个 `Engine.RoundTrip` 调用计一次响应；错误响应单独计数。

三类基数必须分开记录，不能互相冒充：

| 基数 | 定义 |
| --- | --- |
| 响应次数 | 每个有效 200 响应计 1，同一 host-path 重复请求重复计数 |
| 唯一 host-path 数 | 同一路径分类下，`host + path`（不含 query）的截断哈希首次出现计 1 |
| 路径覆盖数 | 该路径分类下唯一 host-path 数是否达到门槛 |

- 本设计采用方案 A：统计单位为 host-path，不合并也不区分 query。`/assets/a.js?v=1` 与 `/assets/a.js?v=2` 计为**同一个** host-path。
- 这**不**裁决 Base Key 的 query 语义，也不代表完整 URL 资源的唯一性。本文其他章节的“唯一资源数”均指本节定义的唯一 host-path 数。
- 最低门槛是**每条目标路径至少 50 个不同 host-path 的有效 200 响应**；重复响应只增加响应次数。
- 唯一 host-path 标识使用每进程随机盐的 SHA-256 截断值，仅存内存，不输出、不落盘。
- 每条路径的唯一 host-path 集合上限为 10,000（采样器常量，不是缓存预算）；达到上限后记 `unique_overflow`，并将该路径标为覆盖不完整。
- 任一路径不足 50 个唯一 host-path 时，不能用其他路径补足。

### 5.2 响应 Vary 分类

- 逐字段行解析 `resp.Header["Vary"]`，按逗号与 OWS 切分。
- 空成员忽略；精确 `*` 单独计数；非 tchar 成员计入 `invalid`。
- 字段名必须先验证：长度 1–64 字节（采样器常量），字符限 ASCII tchar；否则只计 `invalid_name`，不存名称。
- 合法名称先转为 ASCII 小写再作为 map key；`Accept-Language` 与 `accept-language` 必须合并为同一字段，不得按原始大小写区分。
- 合法名称小写后存入有上限的集合：全局最多 64 个不同名称；超出只计 `name_overflow`，不继续增长。
- 非 AE 字段名计入名称集合（允许记录字段名，不允许记录取值）；`Accept-Encoding` 单独归类。
- 字段名不拼接进日志消息，只作为结构化字段或 JSON 值；避免外部输入造成日志注入。

### 5.3 请求侧取值形态

对每个被 Vary 提名的非 AE 字段：

- 记录 presence：missing / present-empty / present；
- 记录字段行数：1 / 2 / 3+；
- 记录长度分桶：0 / 1–64 / 65–1024 / >1024；
- **不记录值本身**。

`Host` 特殊处理：Go 服务端把 Host 提升到 `req.Host`，因此该字段的 presence 用 `req.Host != ""` 判断；仍不记录取值。是否出现 `Vary: Host` 单独计数，供 F-104 参考。

### 5.4 预算估算

按冻结公式用长度计算，不拼接字符串：

```text
name_len + 1 + value_len_sum + (field_lines - 1)
```

记录观测到的最大值与 `>8192` 次数；不改变预算，不写缓存。

## 6. 输出

### 6.1 JSON 快照

每 `TUNNEL_CACHE_SAMPLE_INTERVAL` 覆盖写一次：

```json
{
  "run_id": "<random per process>",
  "started_at": "2026-12-09T10:00:00+08:00",
  "updated_at": "2026-12-09T10:05:00+08:00",
  "interval_seconds": 300,
  "snapshot_seq": 1,
  "counters_reset": false,
  "mode": "both",
  "engine_enabled": false,
  "requests": {"total": 0, "errors": 0, "websocket": 0, "other_methods": 0},
  "e002": {"presence": {}, "field_lines": {}, "length": {}, "tokens": {}, "q": {}, "syntax": {}},
  "e003": {
    "responses_200": 0,
    "other_status": {},
    "paths": {},
    "vary": {"invalid_name": 0, "name_overflow": 0, "names": {}},
    "unique": {"per_path": {}, "unique_overflow": 0},
    "request_shapes": {},
    "budget": {}
  },
  "gaps": {"missing_intervals": 0}
}
```

### 6.2 日志摘要

未配置输出文件时，只写结构化日志，字段为聚合计数、`run_id`、`started_at`、`updated_at`、`snapshot_seq`；不写单请求日志。

### 6.3 原子写与重启

- 写入方式：同目录 `os.CreateTemp` → `Chmod 0600` → `Write` → `Sync` → `Close` → `os.Rename`。不得直接截断目标文件。
- `run_id` 在进程启动时随机生成；每个快照都携带 `run_id`、`started_at`、`snapshot_seq`。
- `counters_reset` 固定为 false；本设计不支持运行时重置。
- 快照文件固定路径，后一次覆盖前一次；运维必须按 `run_id` 归档，否则重启后的数据会覆盖旧窗口。
- 两次快照间隔超过 2 倍配置间隔时，`gaps.missing_intervals` 加 1，并记录到快照。
- 同一采样窗口内出现多个 `run_id` 时，该窗口必须标为无效；不得合并跨重启计数。
- 写入失败时保留最后一次成功快照；整个窗口无成功快照则样本无效。

## 7. 隐私与安全

- 不记录 Body、Cookie、Authorization、Signature、完整 query、IP、token。
- 不记录原始 AE、请求头值或响应头值；只记分类、字段名、长度分桶。
- 快照文件权限建议 `0600`，路径由运维指定；不写入缓存目录。
- 采样器不参与缓存决策，不读取或写入缓存对象。

## 8. 失败与降级

| 情况 | 行为 |
| --- | --- |
| 分类器 panic | 捕获并计数，采样器禁用，代理继续；记录错误日志 |
| 快照写入失败 | 保留内存计数，记录错误；若整个窗口无有效快照，样本无效 |
| 请求侧与响应侧计数不等 | 记录差值；差值不可解释时标记窗口无效 |
| 长时间无流量 | 计数不增长；按时间窗判断是否达到最低样本 |
| 采样变量非法 | 启动时记录错误并禁用采样，不影响代理 |
| 随机源不可用 | 禁用唯一资源计数，其余计数继续；该窗口标为覆盖不完整 |
| 唯一集合达到上限 | 停止插入，`unique_overflow` 加 1；该路径不得判定为达到门槛 |

采样器的任何错误都不得影响原始请求转发（与 LIFE-002 一致）。

## 9. 测试计划（实现时）

| 测试 | 覆盖 |
| --- | --- |
| AE 分类表 | missing、empty、单行、多行、重复、非法 q、未知参数、非 tchar、>8192 |
| Vary 分类表 | 单行、多行、空成员、`*`、`a*b`、非法成员、AE 与 Host |
| 字段名边界 | 超长名称、非 tchar、全局名称上限、`name_overflow` |
| 统计基数 | 响应次数、唯一资源数、路径覆盖数三者的区别；同资源重复请求不增加唯一数 |
| 唯一集合上限 | 达到 10,000 后只增 `unique_overflow`，不报错、不影响转发 |
| 请求形态 | missing、present-empty、多字段行、长度分桶 |
| 预算估算 | 8192/8193、字段行分隔符、AE canonical |
| 隐私 | 快照中不出现输入 token、请求头值或未哈希路径 |
| 并发 | `-race` 下并发计数无丢失；快照复制无撕裂 |
| 快照原子性 | 写入中断后旧快照仍完整；`run_id`/`snapshot_seq` 正确 |
| 透传不变 | 采样开关前后响应状态、响应头、Body 不被修改；`Enabled` 不被修改 |
| 降级 | 输出路径不可写、采样变量非法、随机源失败时行为不变 |

## 10. 清理计划

采样完成后必须：

1. 删除 `cache/sample_observe.go` 与测试。
2. 删除 `cache/engine.go` 的前后钩子与 `roundTripInner` 拆分（恢复原函数）。
3. 删除采样环境变量与文档中的示例。
4. `grep -rn "TUNNEL_CACHE_SAMPLE\|sampleRequest\|sampleResponse" cache/` 无结果。
5. 运行 `go build ./...`、`go test ./cache/`、`-race`、`vet`、gofmt。
6. 确认 `patches/` 与上游文件未变化。

采样代码不得演变为正式运行时功能；若未来需要常驻观测，另立决策。

## 11. 已知限制

- Engine 层无法可靠区分 HTTP/1.1、HTTP/2 与 QUIC 连接；本设计不声称协议分布。
- 只观测经过 `ProxyHTTP → Engine` 的 HTTP 请求；TCP/WebSocket 流单独计数，不进入 PD-01 样本。
- 重启会重置计数；跨重启数据不得直接合并；同一窗口出现多个 `run_id` 即无效。
- E-003 只覆盖可访问的测试路径，不能推断其他资源。
- 唯一资源识别使用每进程随机盐的截断哈希；盐丢失后无法回溯，也不应回溯。
- 唯一集合达到 10,000 时停止增长并标记覆盖不完整；不得把 `unique_overflow` 当作已达到门槛。

## 12. 非目标

- 不实现缓存、不改变 D42/D42b、不调整预算。
- 不修改 PD-01/E-002/E-003 状态。
- 不修改上游文件或 `patches/`。
- 不启动 T2b，不处理 Base Key。

## 13. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-09 | 初版：确认 Engine 为统一观测点；给出 E-002/E-003 分类、输出、隐私、失败、测试与清理设计 |
| 2026-12-09 | 补充四项约束：统计基数（响应/唯一资源/路径覆盖分开）、字段名验证与上限、有界内存与并发语义、原子快照与重启标识 |
| 2026-12-09 | §5 澄清：采用方案 A，唯一性统计单位为 host-path（不含 query），不裁决 Base Key query 语义；合法 Vary 字段名按 ASCII 小写归一化后计数 |
