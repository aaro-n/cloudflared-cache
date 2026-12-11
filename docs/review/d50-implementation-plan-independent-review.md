# D50 实现计划独立只读审查

- 日期：2026-12-11
- 范围：`docs/review/d50-implementation-plan.md`（未编码计划）与 `cache/key.go`、`cache/matcher.go`、`cache/policy.go`、相关测试的现状核对。
- 方式：独立子代理只读审查；未修改工作区。审查时 `./scripts/check-decisions.sh` 为 PASS，`git diff --check` 为 clean（计划文件为未跟踪文件，`git diff --check` 不覆盖其内容）。
- 结论：**READY（无 High）**；3 项 Medium 已修复；6 项 Low 已处理或记录。实现仍未开始；当前代码仍为 D16/v1。

## 1. 审查确认

- 差异表准确：`baseKeyVersion`、`forwardedProtoHeader`、`errKeyInvalidForwarded`、`requestTarget.scheme`、`normalizedPort`、`defaultPortForScheme`、`effectiveScheme`、`baseKeyForTarget` 均已识别。
- 调用方完整：`effectiveScheme`、`defaultPortForScheme`、`errKeyInvalidForwarded`、`reasonInvalidForwardedProto`、`forwardedProtoHeader`、`target.scheme` 在 `key.go`/`policy.go` 及其测试之外无调用方。
- `matcher.go` 无需功能性修改：`compiledHost.matches` 继续使用 `target.effectivePort`；D50 语义由 `key.go` 的 `effectivePort` 决定。
- `policy.go` 删除 `reasonInvalidForwardedProto` 与 `errKeyInvalidForwarded` 分支完整、安全。
- 端口语义一致：无端口与 `:443` 同键；`:80`/`:8080` 独立；规则 `host:80` 只匹配显式 `:80`。
- 空 `URL.Scheme` 允许是 QUIC 相对目标所需；固定 token 不引入客户端分区。
- “不裁剪空白”可在单元测试中构造 `url.URL{Scheme: " http"}` 验证；真实请求行解析通常会拒绝空白，属防御性规则。
- 忽略非法 XFP 不构成缓存投毒通道：XFP 不参与准入/Key/Vary，Header 原样转发。
- 测试矩阵 N1–N11 与 `pd15-adr-proposal.md` §5、`testing.md` §3.19 一致，无虚构测试名。

## 2. 发现与处置

### Medium

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| M1 | 删除两个 XFP 错误用例后，`cache/key_test.go:188` 的 `badProto` 局部变量无引用，测试包编译失败 | **已修复**：§4.2 明确要求同时删除 `badProto` |
| M2 | §4.2 把“大小写用例”放进 `unsupported URL scheme` 错误表，与 N2（`HTTP`/`HttpS` 合法）冲突 | **已修复**：错误表只保留 `ftp` 与空白/非法 token；合法大小写放 N2 |
| M3 | §3.1 只写 `normalizedPort` 改为比较 `keyDefaultPort`，但 N8 要求抽出三参数纯函数 | **已修复**：§3.1 新增 `normalizePort(port, hasPort, defaultPort)` 接口与调用方式 |

### Low

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| L1 | 两个“重命名”用例在 D50 下原断言仍通过，不应被误认为必须失败 | **已注明**：标记为重命名（可选），P0 不强制其失败 |
| L2 | `cache/key.go:14–18` 文件头注释仍写 `"v1" ... scheme` | **已加入** §3.1 文件头注释更新项 |
| L3 | 计划正文未复述 H1 假设/适用范围 | **已加入** §2.1 |
| L4 | N9 v2 隔离未说明如何构造 v1 预映像 | **已明确**：硬编码 v1 预映像并断言 `baseKeyVersion=="v2"` |
| L5 | `requirements.md` CACHE-002 的 scheme 措辞可澄清 | **记录为可选后续**（不改变需求编号/验收） |
| L6 | 覆盖率/`verify.sh` 数值是历史值，未在审查中重跑 | **已注明**：验收目标，实现后重新测量 |

## 3. 会让现有测试失败的完整集合（已核对）

| 文件:测试 | 用例 | 原因 | 计划是否覆盖 |
| --- | --- | --- | --- |
| `key_test.go:61–66` | `TestBaseKeyNormalization/default http port` | `:80` 与无端口在固定 443 下不同键 | 是 |
| `key_test.go:204` | `TestParseRequestTargetErrors/invalid forwarded proto` | XFP 多值不再报错 | 是（删除） |
| `key_test.go:205–211` | `TestParseRequestTargetErrors/unsupported forwarded proto` | XFP `ftp` 不再报错 | 是（删除） |
| `matcher_test.go:68` | `TestRuleHostMatching/explicit http default port` | 规则 `host:80` 与无端口请求不再匹配 | 是 |
| `policy_test.go:107–109` | `TestEvaluateRequestAdmissionBypasses/invalid forwarded proto` | 非法 XFP 不再旁路 | 是（删除/转为 eligible） |

未发现其他会失败的现有测试；`TestBaseKeyNormalization` 其余用例、`unsupported URL scheme`、`TestRuleHostMatching/{explicit default port, wrong scheme default port, ipv4}`、T3d/Engine/variant 测试均仍通过。

## 4. 复审后验证

| 检查 | 结果 |
| --- | --- |
| `./scripts/check-decisions.sh` | PASS |
| `git diff --check` | clean |
| 代码改动 | 无；计划文件未跟踪 |
| 实现状态 | 未开始；代码仍 D16/v1 |
| HIT / T4 | 关闭 / 未启动 |

## 5. 遗留

- 实现在收到明确授权后按计划 P0→P4 执行；不开放 HIT、不启动 T4。
- 现有测试的修改必须保留安全断言；独立实现 review 需逐项确认。

## 6. 计划验收映射复核（2026-12-11）

计划 §11 已补充 7 项实施前映射；逐项核对结果：

| # | 验收项 | 测试映射 | 结论 |
| --- | --- | --- | --- |
| 1 | `normalizePort` 不接收真实请求协议 | N8；§3.1 | 明确：只传 `keyDefaultPort`；`defaultPortForScheme` 不存在 |
| 2 | `validateURLScheme` 不裁剪、拒绝 `http:` | N3；§3.1 | 明确：空白/`http:`/`ftp`/`ws`/`wss` → `errKeyInvalidScheme`；无 `TrimSpace` |
| 3 | XFP 任意值不改变 Key，Header 原样传 Origin | N1、N10 | 明确：不旁路、同键；`origin.last == req`；无 Header 修改 |
| 4 | 无端口规则任意端口；`host:80` 只匹配显式 `:80` | N7 | 明确：与 `effectivePort=443` 一致 |
| 5 | 不改变 T3d passthrough | 既有 `TestEngineT3d*` + N10 | 明确：响应/Header/Body/错误不变；无 HIT |
| 6 | 不放宽其他请求准入 | N11；既有非 XFP 旁路用例 | 明确：Authorization/Cookie/Signature/Range/Upgrade/Body/unsafe path 仍旁路 |
| 7 | v2 严格隔离 v1 | N9 | 明确：硬编码 v1 预映像；即使无存储也测试 |

结论：**计划验收映射完整，可等待实现授权**；本轮未开始 P0、未编码、未修改决策状态。
