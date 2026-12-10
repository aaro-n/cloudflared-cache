# T2 独立只读审查记录

日期：2026-12-10
范围：T2 Base Key、运行时规则匹配、请求准入（不包含缓存读写/HIT）

## 审查方式

独立只读 review，检查以下文件与相关测试：

- `cache/key.go`、`cache/matcher.go`、`cache/policy.go`
- `cache/engine.go`、`cache/log.go`、`cache/config.go`
- `cache/key_test.go`、`cache/matcher_test.go`、`cache/policy_test.go`、`cache/engine_test.go`
- `docs/architecture.md` §5/§6、`docs/implementation-plan.md` §4/§5/T2、D42/D44、`docs/config-reference.md` §4.1

结论：**未发现 High 问题**。T2 不读写缓存；未发现 bypass 决策可被当前代码当作 eligible 使用的路径。

## 发现与处理

| 编号 | 级别 | 发现 | 处理 |
| --- | --- | --- | --- |
| M1 | Medium | DNS 尾点与 IPv6 展开形式未统一，可能导致规则绕过或 key 碎片化 | 已修复：`normalizeHostname` 去尾点；IP 使用 `net.ParseIP(...).String()` 规范形式；规则与请求共用 |
| M2 | Medium | `X-Forwarded-Proto` 来源可信度未验证，且参与 key 与默认端口规则匹配 | **未关闭**：只做严格单值 `http`/`https` 校验；U7/AR-14 仍需真实 Edge 行为验证。该问题解决前不得开放 HIT |
| L1 | Low | 目标解析失败时原始 Host 可能被日志回显 | 已修复：`requestHostForLog` 只返回通过 `splitAuthority` 校验的 host；非法/超长值省略 |
| L2 | Low | bypass 决策仍携带 key/rule，未来阶段可能误用 | 已修复：新增 `requestDecision.cacheKey()`，只有 eligible 才返回 key；规则只在 enabled 检查通过后写入决策 |
| L3 | Low | JSON `request_headers` 重复键仍由 `encoding/json` last-wins，YAML 会拒绝 | **延后**：属于 T1b/D43 严格化范围，已记录在 T2 未完成项 |
| L4 | Low | dot-segment / 编码分隔符可能绕过静态路径前缀 | 已修复：`pathHasUnsafeSegments` 对 `.`/`..`、`%2e`/`%2f`/`%5c` 一律 BYPASS，不重写路径 |
| L5 | Low | URL userinfo 未作为身份输入 | 已修复：`req.URL.User != nil` 一律 BYPASS |

## 验证

当前工作区执行：

```sh
./scripts/verify.sh 2026.12.0
```

结果：文件规模门禁（仅既有 warning）、组装、补丁边界、`go build ./...`、相关上游包测试、`go test -race ./cache/...`、`go vet ./cache/...`、二进制构建全部通过。`cache` 包覆盖率 85.4%。

## 未完成风险

- M2 `X-Forwarded-Proto` 信任边界必须在开放缓存查找/HIT 前解决。
- JSON 重复键严格化属于 T1b/D43，不在 T2b/T3 范围内自行扩展。
- `request_headers` 多值语义仍为保守的“所有字段值必须相等”，逗号列表语义需另行决策。
