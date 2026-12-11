# D50 实施计划：固定 scheme 身份与 Base Key v2（已实现）

- 日期：2026-12-11
- 状态：`implemented`（P0–P3）。独立只读审查完成（`docs/review/d50-implementation-plan-independent-review.md`：无 High，3 项 Medium 已修复）；计划验收映射见 §11；实现结果与测试映射见 `docs/testing.md` §3.19，生产代码在 `cache/key.go`、`cache/policy.go`、`cache/matcher.go`。
- 决策依据：`docs/decisions.md` D50（Accepted 2026-12-11）；D16 已 Superseded。
- 范围：`cache/key.go`、`cache/matcher.go`、`cache/policy.go` 与对应测试；固定 scheme token、`keyDefaultPort=443`、`baseKeyVersion=v2`、`URL.Scheme` 仅有效性检查、XFP 与身份解耦。
- 不做：存储/HIT/MISS/T4、Engine 响应改造、上游补丁、日志/指标、其他决策状态变更。

## 1. 当前代码与 D50 的差异

### 1.1 现状（D16/v1）

| 区域 | 当前实现 |
| --- | --- |
| Base Key 版本 | `cache/key.go` `baseKeyVersion = "v1"` |
| scheme | `effectiveScheme`：单个合法 `X-Forwarded-Proto` 优先；否则 `req.URL.Scheme`（`TrimSpace` + lower）；空值回退 `"https"`；其他协议报错 |
| XFP | 多值、空、逗号、非 `http`/`https` → `errKeyInvalidForwarded` → `reasonInvalidForwardedProto` 旁路 |
| 端口默认 | `defaultPortForScheme`：`http`→80，其他→443 |
| `normalizedPort` | 与 `defaultPortForScheme(t.scheme)` 比较后归一 |
| `effectivePort` | 显式端口，或 `defaultPortForScheme(scheme)`；`matcher.go` 用它与规则端口比较 |
| Key 字段 | `requestTarget.scheme` 写入哈希 |
| 规则匹配 | `compiledHost.matches` 比较 `h.port == target.effectivePort` |

### 1.2 目标（D50）

| 区域 | 目标 |
| --- | --- |
| Base Key 版本 | `baseKeyVersion = "v2"` |
| scheme | 固定命名空间常量 `keySchemeToken = "https"`；不读 XFP/`URL.Scheme` 决定身份 |
| `URL.Scheme` | 仅有效性检查：空值允许；非空须大小写不敏感等于 `http`/`https`；其他非空值（含前后空白）→ `errKeyInvalidScheme`；**不做 TrimSpace** |
| XFP | 不参与准入/Key/Vary；任何值均不再触发旁路；仍按原代理行为转发 |
| 端口默认 | 独立常量 `keyDefaultPort = "443"`；不把 `keySchemeToken` 传给端口逻辑 |
| `normalizedPort` | 与 `keyDefaultPort` 比较：无端口与 `:443` → `""`；`:80`/`:8080` 保留 |
| `effectivePort` | 显式端口，或 `keyDefaultPort`；规则 `host:80` 只匹配显式 `:80` |
| Key 字段 | 写入 `keySchemeToken`；移除 `requestTarget.scheme` |
| 规则匹配 | `matcher.go` 逻辑不变；语义由 `effectivePort` 变化驱动 |

## 2. 行为变化清单

| # | 输入/场景 | D16 现状 | D50 目标 | 影响 |
| --- | --- | --- | --- | --- |
| B1 | 无 XFP、`URL.Scheme=https` | scheme=https；key v1 | 固定 token；key v2 | 所有键变化（v2） |
| B2 | 无 XFP、`URL.Scheme=http` | scheme=http；默认端口 80 | 固定 token；默认端口 443 | 键变化；`:80` 显式仍独立 |
| B3 | XFP=`http`/`https` | 用于键 | 忽略；键相同 | 不再产生 scheme 分区 |
| B4 | XFP 多值/空/`ftp`/逗号 | 旁路（`invalid_forwarded_proto`） | 忽略；继续其他准入 | **不再因 XFP 旁路** |
| B5 | `URL.Scheme` 空 | 回退 `https` | 允许；固定 token | QUIC 相对目标不被误旁路 |
| B6 | `URL.Scheme="HTTP"`/`"HttpS"` | 小写后接受 | 小写后接受 | 行为不变 |
| B7 | `URL.Scheme=" http"`/`"https "`/`"\thttps"` | `TrimSpace` 后接受 | **不裁剪** → 旁路 | 收紧异常输入 |
| B8 | `URL.Scheme="ftp"`/`:"ws"`/`"wss"` | 旁路 | 仍旁路 | 行为不变 |
| B9 | 无端口 vs `:443` | 取决于 scheme：http 下 80/443 不同 | 两者同键（默认 443） | 键归一变化 |
| B10 | `:80` vs 无端口 | http 下同键；https 下不同 | 不同键（固定默认 443） | 规则/键语义变化 |
| B11 | 规则 `host:80` + 无端口请求 | 视 scheme 可能匹配 | **不匹配**；只匹配显式 `:80` | 运维可见的规则行为变化 |
| B12 | 规则 `host:443` + 无端口请求 | https 下匹配；http 下可能不匹配 | 匹配（固定 443） | 行为确定化 |
| B13 | Header 不变性 | 缓存不修改 Header | 不变 | 必须有回归测试 |

### 2.1 假设与适用范围（D50 §2.3）

- **假设 H1：** 同一 host/path 的 origin 内容不依赖 eyeball 的 http/https（origin 由 ingress hostname/path 选择）。
- 需要 scheme 区分的部署必须禁用该 host 缓存或使用不同 hostname。
- 不适用于旁路代理、多租户共享缓存或按外部 scheme 区分内容的部署。

## 3. 受影响文件与函数

### 3.1 `cache/key.go`

| 函数/符号 | 变更 |
| --- | --- |
| `baseKeyVersion` | `"v1"` → `"v2"` |
| 新增 `keySchemeToken` | 常量 `"https"`；仅用于哈希字段 |
| 新增 `keyDefaultPort` | 常量 `"443"`；仅用于端口归一/有效端口 |
| `forwardedProtoHeader` | 删除（不再读取 XFP） |
| `errKeyInvalidForwarded` | 删除 |
| `requestTarget` | 删除 `scheme` 字段；`effectivePort` 注释改为“显式端口或 `keyDefaultPort`” |
| `normalizedPort` | 新增 `normalizePort(port string, hasPort bool, defaultPort string) string`；`requestTarget.normalizedPort` 改为 `return normalizePort(t.port, t.hasPort, keyDefaultPort)` |
| `defaultPortForScheme` | 删除；无其他调用方（已 grep 确认） |
| `effectiveScheme` | 替换为 `validateURLScheme(req) error`（或等价命名）：空值允许；`strings.ToLower` 后严格等于 `http`/`https`；不 `TrimSpace`；否则 `errKeyInvalidScheme` |
| `parseRequestTarget` | 调用 `validateURLScheme`；`effectivePort = keyDefaultPort`（无显式端口）；不再设置 `scheme` 字段 |
| `baseKeyForTarget` | 写入 `keySchemeToken`，而不是 `t.scheme` |
| 文件头注释 | `cache/key.go:14–18` 的 `"v1" ... scheme` 注释更新为 `"v2"` + `keySchemeToken` + `keyDefaultPort` |
| imports | 删除 `net/textproto`（若无其他用途） |

**顺序约束：** 保持现有检查顺序：nil URL → opaque → userinfo → authority → scheme 有效性 → path。`URL.Scheme` 校验只读，不修改请求。

### 3.2 `cache/matcher.go`

- **功能逻辑无需修改**：`compiledHost.matches` 继续使用 `target.effectivePort`；D50 的语义变化由 `key.go` 的 `effectivePort` 决定。
- 更新注释：说明无端口请求的 `effectivePort` 是固定 `keyDefaultPort`，不是请求协议默认端口。
- 测试更新见 §5。

### 3.3 `cache/policy.go`

| 符号 | 变更 |
| --- | --- |
| `reasonInvalidForwardedProto` | 删除（无生产方） |
| `reasonForKeyError` | 删除 `errKeyInvalidForwarded` 分支 |
| `evaluateRequest` | 逻辑不变；不再因 XFP 旁路 |
| 其他 reason | 不变 |

### 3.4 不改动

- `cache/engine.go`（仅调用 `evaluateRequest`）
- `cache/variant_runtime.go`、`cache/vary.go`（scheme 不是 Vary 维度）
- `cache/freshness.go`、`response_*.go`、`pipeline.go`
- 上游补丁、采样器、配置解析

## 4. 测试矩阵

### 4.1 已有测试：保留作为回归

| 测试 | 保留理由 |
| --- | --- |
| `TestBaseKeyNormalization` 的 Host/端口/IPv6/尾点/query/fragment/EscapedPath 用例 | 与 scheme/XFP 无关的规范化必须不变 |
| `TestBaseKeyUsesURLHostFallback` | `req.Host` 为空回退 URL host |
| `TestBaseKeyQueryHash` | query 只存哈希 |
| `TestRequestHostForLogValidates` | 日志 host 校验 |
| `TestRuleFirstMatchWins` / `TestDisabledRuleStillMatches` | 第一条匹配/显式旁路 |
| `TestPathPrefixBoundary` / `TestRuleExactPath` / `TestRuleExtensionsAreAdditionalFilter` / `TestRuleMethods` | 路径/扩展/方法匹配 |
| `TestRuleRequestHeaders*` / `TestRequestHeadersJSONYAMLParity` | 请求头语义 |
| `TestEvaluateRequestEligible` | 普通 eligible 路径 |
| `TestEvaluateRequestCacheDisabled` | 关闭语义 |
| `TestEvaluateRequestAcceptEncodingAdmission` | AE 准入不变 |
| `TestEvaluateRequestEncodedSpaceAllowed` / `TestEvaluateRequestConnectionKeepAliveIsAllowed` | 既有边界 |
| `TestEvaluateRequestRuleSelection` / `TestEvaluateRequestQueryAffectsKey` / `TestEvaluateRequestDoesNotMutateRequest` | 规则/key/不变性 |
| T3d Engine passthrough 测试 | 启用缓存开关后响应/Header/StatusCode/Body/错误不变；无 HIT；Body 不读不关 |
| `TestEngineT3dPassthroughEquivalence` / `TestEngineT3dNoHIT` / `TestEngineT3dTimeSampling` / `TestEngineT3dConcurrentPassthrough` | 作为 D50 回归门禁：逐字段不变、origin 调用次数不变、无 HIT、Body 未消费 |

### 4.2 已有测试：需要修改

| 测试/子用例 | 现状 | D50 修改 |
| --- | --- | --- |
| `TestBaseKeyNormalization/forwarded proto wins over URL scheme` | XFP=https 与 URL=https 同键 | **重命名（可选）**：原断言在 D50 下仍通过；建议改为 XFP 等价性断言并重命名 |
| `TestBaseKeyNormalization/URL scheme is used without forwarded proto` | URL=http 与 absolute http 同键 | **重命名（可选）**：原断言在 D50 下仍通过；建议改为 URL.Scheme 等价性断言并重命名 |
| `TestBaseKeyNormalization/default http port` | `http://host:80` 与 `http://host` 同键 | 改为**不同键**（固定默认 443） |
| `TestParseRequestTargetErrors/invalid forwarded proto`、`unsupported forwarded proto` | 期望 `errKeyInvalidForwarded` | 删除两例；同时删除 `key_test.go:188` 的 `badProto` 局部变量（否则 unused 编译失败）；由 N1 等价性测试替代 |
| `TestParseRequestTargetErrors/unsupported URL scheme` | `ftp` 旁路 | 保留 `ftp`；新增空白/非法 token（`" http"`、`"http:"`、`"ws"`/`"wss"`）；合法大小写（`HTTP`/`HttpS`）放 N2，**不得**加入错误表 |
| `TestRuleHostMatching/explicit http default port` | 规则 `host:80` + 无端口 http → 匹配 | 改为**不匹配**；新增显式 `:80` 匹配用例 |
| `TestEvaluateRequestAdmissionBypasses/invalid forwarded proto` | 期望 `reasonInvalidForwardedProto` | 删除；改为 `TestEvaluateRequestEligible` 的 invalid-XFP eligible 用例 |

> 修改测试时必须保留原有的安全断言（host/port/path/USERINFO/opaque/unsafe path 等），不得用“删除用例”替代行为验证。

### 4.3 新增测试

| ID | 场景 | 输入 | 断言 | 测试文件 |
| --- | --- | --- | --- | --- |
| N1 | XFP 等价性 | XFP 缺失、`http`、`https`、`HTTP`、`ftp`、空、重复字段行、`http, https`、含 OWS | 全部不旁路；`baseKey` 相同 | `key_test.go` / `policy_test.go` |
| N2 | URL.Scheme 合法 | 空、`http`、`https`、`HTTP`、`HttpS` | 允许；`baseKey` 相同 | `key_test.go` |
| N3 | URL.Scheme 异常 | `" http"`、`"https "`、`"\thttps"`、`"http:"`、`"http x"`、`"ftp"`、`"ws"`、`"wss"` | `errKeyInvalidScheme`；不裁剪 | `key_test.go` |
| N4 | 异常 URL 结构 | opaque、userinfo、缺失 host、非 `/` 开头 path | 现有对应错误 | `key_test.go` |
| N5 | QUIC 形态 | 空 `URL.Scheme` + 相对 path + `req.Host` | eligible；与其他 scheme 同键；不误旁路 | `policy_test.go` / `key_test.go` |
| N6 | 端口归一 | 无端口 vs `:443`；`:80` vs 无端口；`:8080` vs 无端口 | `:443` 同键；`:80`/`:8080` 独立 | `key_test.go` |
| N7 | 规则端口匹配 | 规则 `host:443`/`host:80`/无端口 `host`；请求无端口/`:80`/`:443`/`:8080` | `:443` 规则匹配无端口；`:80` 只匹配显式；无端口规则匹配任意 | `matcher_test.go` |
| N8 | `keySchemeToken` 独立性 | 纯函数 `normalizePort(port, hasPort, defaultPort)`；`parseRequestTarget`/`normalizedPort` 只传 `keyDefaultPort` | 不同 `defaultPort` 改变结果；token 不参与；`defaultPortForScheme` 不存在 | `key_test.go` |
| N9 | v2 隔离 | 硬编码 v1 预映像（`"v1\n"+host+"\n"+port+"\n"+scheme+"\n"+path`）与 v2 实现对比；并断言 `baseKeyVersion=="v2"` | 两者哈希不同；v2 不读取 v1 对象（即使当前无存储也必须测试） | `key_test.go` |
| N10 | Header 不变性 | XFP 单值/重复/非法/空 | `origin.last == req`；Header 深拷贝一致；无新增/删除键 | `engine_test.go` |
| N11 | 回归：其他旁路不变 | Authorization/Cookie/Signature/Range/Upgrade/Body/unsafe path | 仍按原 reason 旁路；XFP 不放松任何规则；**不得删除任何非 XFP 的既有旁路用例** | `policy_test.go` |

## 5. 分阶段实现顺序

| 阶段 | 工作 | 退出条件 |
| --- | --- | --- |
| P0 | 先写/改测试：N1–N11，修改 §4.2 中确实会失败的现有测试；重命名类用例可保留 | N1–N11 在旧实现下按预期失败；§4.2 的失败用例在旧实现下失败；重命名类用例不强制失败 |
| P1 | `key.go`：常量、`validateURLScheme`、端口、v2、移除 XFP/scheme 字段 | `key_test.go` 通过；`TestParseRequestTargetErrors` 更新后通过 |
| P2 | `policy.go`：移除 XFP reason/mapping | `policy_test.go` 通过；invalid XFP eligible |
| P3 | `matcher.go` 注释 + 规则端口测试 | `TestRuleHostMatching` 新语义通过 |
| P4 | 全量回归、文档注释、门禁、独立 review | 全部验收项通过；无 High |

> P1/P2/P3 可在同一实现分支内小步提交；不得混入存储/HIT/T4。

## 6. 验收标准

> 以下为验收目标，尚未在实现前验证；覆盖率与 `verify.sh` 数值需在实现后重新测量。

- 新增测试先失败、实现后通过；§4.2 的测试修改是**语义更新**，不是删除安全断言。
- `go test ./cache/...`、`go test -race ./cache/...`、`go vet ./cache/...` 通过。
- 覆盖率 >70%（最近已验证值 86.9%，仅作参考；实现后重新测量，不得显著下降）。
- `./scripts/verify.sh 2026.12.0` 通过；文件规模门禁仅既有 warning；补丁边界不变。
- `./scripts/check-decisions.sh` 通过；D50 仍 Accepted，D16 仍 Superseded。
- 独立只读 review 无 High；Medium 已修复或记录。
- 启用缓存开关后的 passthrough 行为不变；无新日志/指标；无存储/HIT/T4。

## 7. 回滚边界

- 实现以独立提交落地；回滚该提交即恢复 D16/v1 行为，不影响已接受的 D50 文档（决策回滚需另立 ADR）。
- 当前无持久化对象；v2 与 v1 输入不同，旧对象只会不可达，不会被误读。
- 若存在任何预发布/实验数据，v1 对象视为 orphan，不得迁移或回放。
- 不把 D50 实现与 T4 存储放在同一变更中，避免回滚粒度混乱。

## 8. 风险与缓解

| 风险 | 缓解 |
| --- | --- |
| 规则 `host:80` 不再匹配无端口请求（运维可见行为变化） | 文档/运维说明；测试固定新语义；需要 `:80` 的请求显式带端口 |
| 非法 XFP 不再旁路，可能被误解为放宽安全 | XFP 完全不参与任何缓存判断；其他安全旁路不变；测试 N11 覆盖 |
| `URL.Scheme` 不裁剪空白导致异常请求旁路 | 符合 D50；N3 覆盖；不静默接受非规范值 |
| 删除 `defaultPortForScheme`/`requestTarget.scheme` 引入死代码或漏改 | grep 确认无其他调用；编译 + 全量测试 |
| v2 键变化影响测试基线 | 预期；无持久化数据；N9 固定版本隔离 |
| 修改现有测试时削弱安全断言 | §4.2 明确只改 scheme/XFP/端口相关断言；独立 review 检查 |
| QUIC 空 scheme 被误判非法 | N5 覆盖；空值允许；其他非空非 http(s) 仍旁路 |

## 9. 独立审查标准（实现时）

审查者必须只读确认：

1. `key.go` 不再读取 `X-Forwarded-Proto`；`forwardedProtoHeader`/`errKeyInvalidForwarded` 不存在。
2. `URL.Scheme` 只做有效性检查；空值允许；大小写不敏感；不裁剪；非 http(s) 旁路。
3. `baseKeyForTarget` 写入 `keySchemeToken`；`baseKeyVersion="v2"`；`requestTarget.scheme` 不存在。
4. `normalizedPort`/`effectivePort` 使用 `keyDefaultPort="443"`；token 不传给端口逻辑。
5. `matcher.go` 规则端口语义与 N7 一致；无隐藏的 scheme 依赖。
6. `policy.go` 不再产生 `invalid_forwarded_proto`；其他 reason 不变。
7. Header 不变性/Engine passthrough 测试通过；无新日志/指标/存储。
8. 现有测试修改均有明确理由；未删除安全断言。
9. 门禁与覆盖率达标；D50/D16/PD-15 状态未被改动。

## 10. 范围外

- T4 存储、T5 MISS、T6 HIT/singleflight、T7 再验证。
- E-001 实验（保留为信息性）。
- Engine 响应管线、T3a/T3c Trailer 一致性、其他 PD。
- 上游补丁、采样器、配置 schema。
- 可选后续：`docs/requirements.md` CACHE-002 的 scheme 措辞澄清（不改变需求编号与验收）。

## 11. 计划验收映射（实施前）

以下五项检查与两项强调必须在实施前全部有明确测试与验收标准；未满足前不得开始 P0。

| # | 验收项 | 测试映射 | 明确断言 | 验收标准 |
| --- | --- | --- | --- | --- |
| 1 | `normalizePort` 不会把真实请求协议重新传入默认端口计算 | N8；§3.1 `normalizePort` 行 | `parseRequestTarget`/`normalizedPort` 只传 `keyDefaultPort`；`defaultPortForScheme` 不存在；token 不参与 | 纯函数测试 + grep/编译确认无真实 scheme 传入 |
| 2 | `validateURLScheme` 不裁剪空白，且拒绝 `http:` 等非规范值 | N3；§3.1 行 | 空值允许；`http`/`https`/`HTTP`/`HttpS` 允许；`" http"`、`"https "`、`"\thttps"`、`"http:"`、`"http x"`、`ftp`、`ws`、`wss` → `errKeyInvalidScheme`；无 `TrimSpace` | N3 全部通过；代码中无 `TrimSpace` |
| 3 | XFP 单值/多值/非法/空不改变 Key，Header 原样传 Origin | N1、N10；§4.2 删除 XFP 旁路用例 | 全部不旁路；`baseKey` 相同；`origin.last == req`；Header 深拷贝一致；无新增/删除键 | N1/N10 通过；无新日志/无 Header 修改 |
| 4 | 无端口规则匹配任意端口；显式 `host:80` 只匹配显式 `:80` | N7；`TestRuleHostMatching` 更新 | 无端口规则匹配任意端口；`host:443` 匹配无端口/`:443`；`host:80` 只匹配 `:80` | N7 与更新后的 `TestRuleHostMatching` 通过 |
| 5 | D50 不改变 T3d passthrough 行为 | 既有 T3d 测试 + N10；§4.1 回归门禁 | 响应/Header/StatusCode/Body/错误不变；origin 调用次数不变；无 HIT；Body 不读不关 | `TestEngineT3d*` 全部通过；无响应/请求 Header 修改 |
| 6 | 不放宽其他请求准入条件 | N11；既有 `TestEvaluateRequestAdmissionBypasses` 非 XFP 用例 | Authorization/Cookie/Signature/Range/Upgrade/Body/unsafe path 仍按原 reason 旁路 | 既有非 XFP 旁路用例全部保留并通过；仅 XFP 用例删除/改写 |
| 7 | v2 严格隔离 v1 | N9 | 硬编码 v1 预映像与 v2 哈希不同；`baseKeyVersion=="v2"`；不读取 v1 对象 | N9 通过；即使无存储也必须测试 |

**验收结论：** 上述 7 项必须在实施前全部映射到失败测试与验收命令；本轮仅完成映射，不开始 P0。

## 12. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-11 | 初版：D50 实现计划与测试矩阵（未编码；等待审查） |
| 2026-12-11 | 独立只读审查：无 High；3 项 Medium（badProto 删除、URL.Scheme 错误表边界、normalizePort 接口）已修复；关键 Low 已处理 |
| 2026-12-11 | 增加计划验收映射：五项实施前检查 + 不放宽准入 + v2 隔离，逐项绑定测试/验收（未编码） |
| 2026-12-11 | 已实现（P0–P3）：`baseKeyVersion=v2`、`keySchemeToken`、`keyDefaultPort=443`、`validateURLScheme`、`normalizePort`；移除 XFP 读取与 `invalid_forwarded_proto`；matcher 仅注释。测试与门禁见 `docs/testing.md` §3.19 |
