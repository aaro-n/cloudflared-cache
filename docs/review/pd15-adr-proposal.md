# ADR D50（Accepted）：v1 缓存身份使用固定 scheme 字面量（PD-15 方案 C1）

- 日期：2026-12-11
- 状态：**Accepted（D50，2026-12-11）。** 正式记录见 `docs/decisions.md` D50；D16 已 Superseded，PD-15 已 accepted。本文件保留为详细草案与实施规格。
- 编号：`D50`。
- 关联：PD-15、F-046、E-001、A-01、D16、CACHE-002、`architecture.md` §5、`security.md` §2.2、`cache/key.go`、`cache/policy.go`、`docs/review/pd15-xfp-trust-evidence.md`。
- 性质：决策详细记录与实施规格；不修改代码、不开放缓存查找/HIT、不启动 T4 存储。实现待独立里程碑。

## 1. 背景

云审计与代码核对（`pd15-xfp-trust-evidence.md`）确认：

1. cloudflared 在缓存接入点不会剥离或覆盖客户端提供的 `X-Forwarded-Proto`；缓存拿到的是入站请求克隆。
2. `cache/key.go` 的 `effectiveScheme` 在 XFP 为单个合法 `http`/`https` 时采用客户端值。
3. Cloudflare Edge 是否覆盖/剥离客户端 XFP 尚无证据（E-001 `planned`，A-01 `unverified`）。
4. cloudflared 的 origin 由 ingress 规则（hostname/path → service URL）选择，eyeball 的 http/https 不改变 origin 内容（`ingress.FindMatchingRule`、`Rule.Matches`）。
5. 入站 `URL.Scheme` 可能来自 HTTP/2 `:scheme` 或连接层 `"http"` 回退；缓存层缺失时回退 `"https"`，两者不一致。

因此，在 Edge 行为未证明前，scheme 分区的取值仍可能受客户端或传输细节影响。安全原则优先于命中率：v1 不应让不可信输入参与缓存身份。

## 2. 决策（方案 C1）

### 2.1 规范

1. v1 Base Key 的 scheme 字段使用**固定字面量**（命名常量 `keySchemeToken = "https"`），不读取 `X-Forwarded-Proto`，也不读取 `req.URL.Scheme` 来决定该字段。
2. 该字面量是**缓存命名空间 token**，不是对请求真实协议的声明。http 与 https 请求共享同一 scheme token。
3. `X-Forwarded-Proto` 不参与请求准入、Base Key 或 Vary；任何值（缺失、合法、非法、空、重复、多值、未知）都**不再触发旁路**（因为该头完全不参与任何缓存判断）。XFP 仍按上游行为原样转发给 origin，本 ADR 不改变代理行为。
4. `URL.Scheme` 只用于**请求有效性检查**，不参与 Base Key；scheme token 不因其取值而改变。
   - 空值：**允许**（见 §2.2 的 ingress 构造证据），使用固定 token。
   - 大小写不敏感的 `http` / `https`：允许，使用固定 token。
   - 其他非空值：`errKeyInvalidScheme` 旁路（fail-closed）。
5. 其他请求目标错误（opaque URL、userinfo、非法 host/port、unsafe path 等）仍按现有规则旁路，不由本 ADR 放宽。
6. 端口归一化使用**独立的命名空间常量** `keyDefaultPort = "443"`，不把 `keySchemeToken` 传给 `defaultPortForScheme`，也不从任何请求协议推导默认端口。
   - 无显式端口与显式 `:443` 归一化相同；显式 `:80`/`:8080` 等其他端口保留为独立键。
   - 规则匹配的 `effectivePort` 使用同一 `keyDefaultPort`（无端口请求视为 443）；规则 `host:443` 匹配无端口请求与显式 `:443`，规则 `host:80` 只匹配显式 `:80`；无端口规则 `host` 仍匹配任意端口。
   - `defaultPortForScheme` 不再用于 key/matcher 路径；如保留，仅用于真实协议场景，不得接收命名空间 token。

### 2.2 `URL.Scheme`：只做有效性检查（C1，已选定）

方案 C1 的核心是“`URL.Scheme` 不决定 scheme 值”。维护者已选择 **C1**：

- `URL.Scheme` 只用于请求目标完整性检查；不参与 Base Key，也不改变固定 token。
- 规范：令 `s = req.URL.Scheme`。
  - `s == ""`：允许（QUIC 相对目标）。
  - 否则做 ASCII 小写（`strings.ToLower`），**不做前后空白裁剪**；仅当结果严格等于 `http` 或 `https` 时允许。
  - 其他任何非空值（含前后空白、`http:`、`http x`、`ftp`、`ws`、`wss`）→ `errKeyInvalidScheme` 旁路。
- 不做 `TrimSpace`：空白不是合法 RFC 3986 scheme 的一部分，裁剪会“意外接受非规范值”。
- 异常 URL 结构继续由现有检查旁路，不由 scheme 检查放宽：
  - `req == nil` / `req.URL == nil` → `errKeyNilRequest`。
  - `URL.Opaque != ""` → `errKeyInvalidPath`。
  - `URL.User != nil` → `errKeyURLUserInfo`。
  - host 缺失 → `errKeyMissingHost`；host/port 非法 → 对应错误。
  - path 非 `/` 开头 → `errKeyInvalidPath`；unsafe dot/encoded separators → 现有 unsafe path 旁路。

**为什么空值必须允许（cloudflared ingress 构造证据）：**

- HTTP/2 路径：`connection/http2.go` 的 `handleMissingRequestParts` 在 `ServeHTTP` 中、进入 `GetOriginProxy`/`ProxyHTTP` 之前，把 TypeHTTP 的空 `URL.Scheme` 填为 `"http"`。因此该路径通常不会把空 scheme 交给缓存。
- QUIC 路径：`connection/quic_connection.go` 的 `buildHTTPRequest` 使用 `http.NewRequestWithContext(ctx, method, dest, body)`；`dest` 可以是相对路径（上游集成测试 `TestServeUDPSession` 使用 `"/second-request"`），此时 `req.URL.Scheme` 为空，且该路径**没有** `handleMissingRequestParts` 等价步骤。请求随后经 `ProxyHTTP` → `proxyHTTPRequest` → `Engine.RoundTrip`。
- 结论：缓存入口必须把空 `URL.Scheme` 视为有效输入；否则 QUIC 相对目标会被错误旁路。由于 scheme token 固定，允许空值不会引入客户端控制的身份分区。

### 2.3 关键假设与适用范围

**假设 H1：** 对同一 host/path，origin 返回的表示不依赖于 eyeball 的 http/https。

- 依据：origin 由 ingress 规则的 hostname/path 匹配决定，scheme 来自规则 `service` 配置（`httpService.url.Scheme`），在 `origin.RoundTrip` 时才写入。
- **这不是“HTTP 与 HTTPS 响应在所有情况下等价”的证明。** 固定 scheme 只是缓存身份规范化。
- 可能反例：origin 根据转发的 `X-Forwarded-Proto` 改变响应体、`Location`/`Content-Location` 的绝对 scheme、或应用层对 http/https 采取不同策略。
- 处理：本 ADR 批准后必须在架构/安全文档声明该限制，并在运维文档要求“同一 host/path 不得对 http 与 https 提供不同内容”。若发现反例，按 §6 重新评估；需要 scheme 区分的部署必须禁用该 host 的缓存或使用不同 hostname。

**适用范围：** cloudflared 进程内、由 ingress hostname/path 选择单一 origin 的 v1 缓存。不适用于旁路代理、多租户共享缓存或按外部 scheme 区分内容的部署。

### 2.4 XFP 透传与 Header 不变性

- 缓存层不删除、不添加、不改写 `X-Forwarded-Proto`，也不修改任何其他请求 Header。
- T2 的变体快照使用 `req.Header.Clone()`，只读；`Engine.RoundTrip` 仍把**原始** `req` 传给 `origin.RoundTrip`。
- 缓存层不设置响应头；T3d 的逐字段 passthrough 测试继续适用。
- 测试规格：请求带 XFP（单值/重复/非法/空）时，`origin` 收到同一 `*http.Request`，XFP 值逐项不变；origin 调用一次；响应逐字段不变。

## 3. 替代 D16 的范围

| 项 | 内容 |
| --- | --- |
| D16 原文 | scheme 解析顺序：`X-Forwarded-Proto` > `URL.Scheme` > `https` |
| 本 ADR 关系 | **完全取代 D16**（D16 只规定 scheme 取值来源，本 ADR 替换该来源） |
| 不改变 | D16 之外的其他 ADR、需求编号、配置字段、Engine 接口、存储/并发/再验证范围 |
| 状态程序 | 批准前 D16 继续有效；批准后 D16 置 `Superseded`，新 ADR 置 `Accepted`，PD-15 置 `accepted`，并同步文档与测试 |

## 4. 兼容性与影响

### 4.1 Base Key 版本

- 当前 `baseKeyVersion = "v1"`，scheme 是哈希输入之一。改变 scheme 来源会改变同一请求的键。
- **不会产生哈希碰撞**；风险是旧对象不可达（成为 miss/orphan），以及新旧语义混用造成排障歧义。
- 当前 **T4 存储尚未实现，没有任何已持久化对象**，因此无迁移成本。
- **本 ADR 决定把 `baseKeyVersion` 提升为 `"v2"`。** v2 请求不得读取 v1 对象；若存在预发布/实验数据，必须将其视为 miss/orphan，不得迁移或回放。
- 版本提升与 `keyDefaultPort` 语义在同一实现中完成；v2 对象使用固定默认端口 443。
- 本 ADR 不改变哈希字段顺序或分隔符；只改变 scheme 取值来源、端口默认值与版本 token。

### 4.2 请求准入行为变化

| 输入 | 当前 T2 | C1 后 |
| --- | --- | --- |
| XFP 缺失 | eligible（若其他条件满足） | 不变 |
| XFP `http`/`https` | 用于键；eligible | 忽略；eligible；键相同 |
| XFP 多值/重复 | `invalid_forwarded_proto` 旁路 | **不再旁路**；忽略；键相同 |
| XFP 空/`ftp`/含逗号 | `invalid_forwarded_proto` 旁路 | **不再旁路**；忽略；键相同 |
| `URL.Scheme` 空 | 回退 `"https"` 参与键 | 允许；使用固定 token；键相同 |
| `URL.Scheme` `http`/`https` | 参与键 | 允许；使用固定 token；键相同 |
| `URL.Scheme` 其他非空（C1） | `invalid_scheme` 旁路 | 仍旁路（防御性） |

**影响：** 删除 `errKeyInvalidForwarded`、`reasonInvalidForwardedProto` 及对应的旁路测试；新增等价性测试。该变化是刻意的：既然 XFP 不参与任何缓存判断，就不应让它成为旁路开关（否则攻击者可用非法 XFP 强制旁路）。

### 4.3 端口与规则匹配

- `keyDefaultPort = "443"` 是缓存命名空间的默认端口常量，**同时**用于 Base Key 的 `normalizedPort` 与规则匹配的 `effectivePort`；`keySchemeToken` 只写入哈希，绝不传给端口逻辑。
- 无端口请求视为 443：
  - `host` 与 `host:443` 归一化相同（键相同）。
  - `host:80`/`:8080` 等显式非默认端口保留为独立键。
- 规则匹配变化（相对当前实现）：
  - 规则 `host:443`：匹配无端口请求与显式 `:443`，不匹配显式 `:80`。
  - 规则 `host:80`：只匹配显式 `:80`；不再匹配无端口请求。
  - 无端口规则（`host`）仍匹配任意端口。
- 这是刻意的确定性选择：不再让 XFP/URL.Scheme 决定默认端口。运维若需要 `:80` 规则匹配无端口请求，必须显式使用带 `:80` 的 Host/请求，或调整规则；此限制写入文档。
- **现有测试需更新**：`TestBaseKeyNormalization/default http port` 改为断言 `http://host:80/a` 与 `http://host/a` **不同键**；`TestRuleHostMatching/explicit http default port` 改为断言规则 `host:80` 不匹配无端口请求。新增固定默认端口的用例。
- 实现建议：抽出 `normalizePort(port string, hasPort bool, defaultPort string) string` 纯函数，key 路径传 `keyDefaultPort`；测试用不同 `defaultPort` 断言行为，证明 token 不参与。

### 4.4 其他影响

- CACHE-002 仍满足：键仍包含 scheme 字段，只是取值固定且不可由请求控制。
- `cache/key.go` 的端口默认值与 `cache/matcher.go` 的 `effectivePort` 改用 `keyDefaultPort`；更新对应测试。
- 当前 `effectiveScheme` 对 `URL.Scheme` 做 `TrimSpace`；实现改为不裁剪，带空白的值旁路。
- `security.md` §2.2 的“scheme 混淆”缓解需改写：明确 XFP 不可信、被忽略；URL.Scheme 不参与身份。
- `architecture.md` §5 的 scheme 优先级需改写；§5.1 变体不受影响（scheme 不是 Vary 维度）。
- 不新增配置字段、依赖、日志或指标；不改 Engine、不开放 HIT、不启动 T4。

## 5. 测试规格（TDD，先写失败测试）

### 5.1 scheme 等价性

| 用例 | 断言 |
| --- | --- |
| XFP 缺失 | 与 XFP `https` 得到相同 `baseKey` |
| XFP 单值 `http` | 与 XFP `https`、缺失得到相同 `baseKey` |
| XFP 重复字段行（两行 `http`/`https`） | 不再旁路；与缺失得到相同 `baseKey` |
| XFP 多值一行（`http, https`） | 不再旁路；相同 `baseKey` |
| XFP 空值、`ftp`、混合大小写、含 OWS | 不再旁路；相同 `baseKey` |
| `URL.Scheme` 空、`http`、`https` | 允许；相同 `baseKey` |
| `URL.Scheme` `"HTTP"`/`"HttpS"` | 允许（大小写不敏感）；相同 `baseKey` |
| `URL.Scheme` `" http"`、`"https "`、`"\thttps"` | `errKeyInvalidScheme` 旁路（不裁剪空白） |
| `URL.Scheme` `"http:"`、`"http x"`、`"ws"`、`"wss"` | `errKeyInvalidScheme` 旁路 |
| QUIC 形态：空 `URL.Scheme` + 相对 path + Host header | eligible；与其他 scheme 相同 `baseKey` |
| opaque URL / userinfo / 缺失 host / 非 `/` 开头 path | 现有对应错误旁路，不被 scheme 检查放宽 |
| 端口：无端口 vs `:443` | 相同 `baseKey` |
| 端口：`:80` vs 无端口 | 不同 `baseKey`（固定默认 443） |
| 端口：`:8080` vs 无端口 | 不同 `baseKey` |
| `keySchemeToken` 独立性 | 端口归一化只使用 `keyDefaultPort`；用纯函数测试不同 `defaultPort` 断言 token 不参与 |
| host/path/query 不同 | 仍不同 `baseKey`（不得因固定 scheme 而合并） |

### 5.2 请求准入

| 用例 | 断言 |
| --- | --- |
| 非法/重复 XFP + 其他条件合格 | eligible；reason 不再是 `invalid_forwarded_proto` |
| 空 `URL.Scheme`（QUIC 相对目标） | 不因 scheme 旁路；其他准入规则正常 |
| 非法/重复 XFP + Authorization/Cookie/Range | 仍按原规则旁路（XFP 不放松其他安全规则） |
| XFP 存在但规则未匹配 | 仍 `rule_unmatched` 旁路 |
| XFP 透传 | `origin.last == req`；`req.Header` 逐项不变；XFP 值不变；origin 调用 1 次 |
| 缓存不改 Header | 比较调用前后 `req.Header` 深拷贝；无新增/删除键 |
| 响应不变 | 沿用 T3d `TestEngineT3dPassthroughEquivalence` 的逐字段断言 |

### 5.3 Key 版本

| 用例 | 断言 |
| --- | --- |
| 版本 token | 新算法使用 `v2`；v1 输入不同 |
| 同一请求不同 XFP/URL.Scheme | `v2` 下 `baseKey` 完全一致 |
| v2 端口语义 | `host` 与 `host:443` 同键；`:80`/`:8080` 独立；规则 `host:80` 不匹配无端口请求 |
| v1 兼容 | 不读取/不匹配 v1 对象；无存储时无迁移 |

### 5.4 现有测试的变更清单

| 现有测试 | 变更 |
| --- | --- |
| `TestBaseKeyNormalization/forwarded proto wins over URL scheme` | 改名/替换为“XFP 不改变键”；断言 XFP `http` 与 `https` 同键 |
| `TestBaseKeyNormalization/URL scheme is used without forwarded proto` | 改名/替换为“URL.Scheme `http`/`https`/空不改变键” |
| `TestBaseKeyNormalization/default http port` | 改为断言 `http://host:80/a` 与 `http://host/a` 不同键 |
| `TestRuleHostMatching/explicit http default port` | 改为断言规则 `host:80` 不匹配无端口请求 |
| `TestParseRequestTargetErrors/invalid forwarded proto`、`unsupported forwarded proto` | 删除（不再旁路）；由等价性测试替代 |
| `TestEvaluateRequestAdmissionBypasses/invalid forwarded proto` | 删除或改为“不旁路”的 eligible 断言 |
| `TestParseRequestTargetErrors/unsupported URL scheme` | 保留（C1 仍旁路）；新增空白/大小写用例 |
| `TestRuleHostMatching/explicit default port`（`:443`） | 保留并通过（固定默认 443） |
| `TestRuleHostMatching/wrong scheme default port` | 保留并通过（`:80` 不匹配无端口） |

## 6. 反例与重新评估条件

出现以下任一情况时，必须重新评估本 ADR，不得静默放宽：

1. 发现 origin 响应依赖 eyeball 的 http/https（响应体、`Location`/`Content-Location`、应用策略）。
2. 部署需要同一 hostname 对 http 与 https 提供不同内容。
3. Edge 行为证据（E-001）显示存在其他必须区分的协议语义。
4. 未来需要多租户或按外部 scheme 分区的共享缓存。

处理方式：先禁用相关 host 的缓存或改用不同 hostname；再按决策流程提出取代本 ADR 的新 Proposed ADR。

## 7. 决策程序与状态

完成情况（2026-12-11）：

1. 维护者批准；D50 已移入 `docs/decisions.md` 并置 `Accepted`。
2. D16 置 `Superseded`；PD-15 置 `accepted`（`evidence_status: not-required`，gate 移除 `evidence` reason）。
3. 已同步 `architecture.md` §5、`security.md` §2.2、`testing.md` §3.19、`implementation-plan.md`、登记册/待决视图、findings/assumptions/evidence。
4. 独立只读审查 ADR 与文档同步：已完成（`docs/review/d50-docs-consistency-review.md`，无遗留 High/Medium）。
5. 实现作为独立里程碑：修改 `cache/key.go`、`cache/matcher.go`、`cache/policy.go`、版本 token 与测试；不开放 HIT。实施计划见 `docs/review/d50-implementation-plan.md`（未编码，独立审查完成）。
6. 之后才进入 T4 存储。

## 8. 本文件不改变的内容

- 不修改 `cache/` 生产代码、测试或 `Engine`。
- 初稿阶段不修改决策状态；批准后的状态迁移已记录在 `decision-register.md`/`decisions.md`（D50 Accepted，D16 Superseded）。
- 不开放缓存查找/HIT，不启动 T4 存储。
- 不修改上游补丁、采样器、日志或配置。
- T3a/T3c 空 Trailer map 差异仍为独立事项，本文件不处理。

## 9. 未采纳的选项

| 选项 | 未采纳理由 |
| --- | --- |
| A：维持 D16 | scheme 仍受客户端控制；E-001 完成前不能开放 HIT |
| B：改用 `URL.Scheme` | 仍需依赖 `:scheme` 稳定性与回退一致性；不如固定 token 确定 |
| D：带 XFP 即旁路 | 若 Edge 注入 XFP 会导致全部旁路；只适合临时保护 |

## 10. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版：PD-15 方案 C 的 Proposed ADR 草案；固定 scheme token、替代 D16、版本兼容、测试规格与反例处理（未批准、未编码） |
| 2026-12-11 | 维护者选定 C1：`URL.Scheme` 只做有效性检查；空值允许（QUIC 相对目标证据）；非空非 http/https 旁路；`baseKeyVersion` 定为 `v2` |
| 2026-12-11 | 明确端口/规则匹配：`keyDefaultPort = "443"` 与 `keySchemeToken` 解耦；补充 URL.Scheme 大小写/空白/异常结构规则；补充 XFP/Header 不变性测试规格；记录两处现有测试的行为变更 |
| 2026-12-11 | 维护者批准；D50 Accepted；D16 Superseded；PD-15 accepted；同步文档；实现待后续里程碑 |
