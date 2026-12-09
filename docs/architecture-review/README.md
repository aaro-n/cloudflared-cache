# 架构审查：标准、参考实现与上游兼容性

> 状态：**只读审查（2026-12-06）**。本文只记录证据、差异和建议，不修改任何代码、ADR 或 D 决策状态。
> 目的：回答三个问题：设计是否符合 HTTP 标准；是否重复造轮子或过度实现；是否会干扰锁定版本的 cloudflared。

## 1. 审查基线

| 对象 | 版本/提交 | 证据 |
| --- | --- | --- |
| cloudflared | `2026.3.0` / `d2a87e9b93456ad7f82417400f4209d513668487` | `upstream.lock`、`.build/2026.3.0/` |
| Go | `1.24.4`（本机）；上游 `go 1.24.0` | `go version`、上游 `go.mod` |
| RFC 9111 | 正式文本 | `https://www.rfc-editor.org/rfc/rfc9111.txt` |
| RFC 9110 | 正式文本 | `https://www.rfc-editor.org/rfc/rfc9110.txt` |
| Nginx | `e76b674`（master，浅克隆） | `references/nginx/` |
| Varnish | `0038dd1`（master，浅克隆） | `references/varnish-cache/` |
| Caddy | `23ef0d1`（master，浅克隆） | `references/caddy/` |
| Souin | `723b259`（master，浅克隆） | `references/souin/` |
| ATS / Squid / Envoy / HAProxy | 未本地检出 | 仅作背景，不据此下需要源码证据的结论 |

## 2. 方法

- 只读：未修改 `cache/`、`patches/`、`decisions.md` 或任何 Accepted/Proposed 状态。
- 区分“标准要求”和“项目策略”：只有 RFC 明确使用 MUST/SHOULD/MAY 的条款才按标准判定；项目额外约束单独标注。
- 以锁定上游源码为准，不以最新 master 或 Cloudflare CDN 行为替代 Tunnel 行为。
- 代码状态：缓存数据路径尚未实现。本文多数结论是**设计级**；代码级问题单独标注。

## 3. 结论摘要

**没有发现必须推翻 D42/D43/D44 的根本性错误**，但发现若干必须在 T2/T3/T4/T7 前解决的标准与接入问题：

| 级别 | 问题 | 位置 |
| --- | --- | --- |
| High | `Vary` 匹配未区分“缺失”与“显式空值”，且“规范化”未按头字段语义定义 | `architecture.md` §5.1、`implementation-plan.md` §4.3 |
| High | 缺少从 `baseKey` 找到候选变体的索引/查找算法（`baseKey‖variantHash` 无法反查 Vary 名称） | 同上 |
| High | 未实现 RFC 9111 §4.4 的非安全方法失效（POST/PUT/DELETE 成功后必须使目标 URI 失效） | `architecture.md` §6、§17 |
| High | 304 合并未明确“不得更新 `Content-Length`”及 `Set-Cookie` 处理 | `architecture.md` §10 |
| High | 204 响应不得发送 `Content-Length`（RFC 9110 §15.1/§15.3.5） | `architecture.md` §6.2 |
| High | 请求 `Cache-Control: no-store` 是 MUST NOT 存储，当前准入未覆盖 | `implementation-plan.md` §5.1 |
| High | MISS 后请求对象已被 `httpService.RoundTrip` 原地改写；再验证/探测必须使用新构造的请求 | `phase0-recon.md` §2.4、`architecture.md` §10 |
| High | HIT 回放必须把 `Content-Length` 写入响应头（`WriteRespHeaders` 只看 Header，不读 `resp.ContentLength`） | `.build/2026.3.0/proxy/proxy.go:248-257` |
| Medium | `s-maxage` 隐含 `proxy-revalidate`，当前只检查显式 `must-revalidate`/`proxy-revalidate` | `architecture.md` §7 |
| Medium | `Expires` 无 `Date`、`Date` 缺失/非法、Age 计算未规定回退与单调时钟 | `architecture.md` §7、`implementation-plan.md` §6.2 |
| Medium | `probe.*` 在 v1 被解析和校验，但 PROBE 未实现，`probe.enabled=true` 会静默无效 | `cache/config.go`、`cache/env.go` |
| Medium | `ParseYAMLConfig` 与 `ConfigLayer` 两套 YAML 解析；`FromEnv` 仍有独立合并逻辑，D43 接线后易漂移 | `cache/yaml.go`、`cache/env.go`、`cache/layer.go` |
| Medium | `X-Forwarded-Proto` 参与缓存键，但信任边界未经实测证明 | `architecture.md` §5、`security.md` §2.2 |
| Medium | 磁盘写失败/慢盘不得阻塞或失败客户端响应；tee 错误路径未定义 | `architecture.md` §9、§17 |
| Medium | `Location`/`Content-Location` 可能暴露源站内部地址 | `architecture.md` §8 |
| Low | JSON 规则缺少 `allow_cookie_public`，与 YAML 不一致 | `cache/rules.go` |
| Low | 客户端条件请求、HEAD 更新、RFC 5861、RFC 9211 未定义（可选） | `architecture.md` §10、§14 |

**标准上正确的部分**（不需要改）：D42 的 `Accept-Encoding` 语义与 RFC 9110 §12.5.3 一致；逐跳头过滤符合 RFC 9110 §7.6.1；Authorization/private/no-store/Set-Cookie 的保守旁路与 RFC 9111 §3.5/§5.2.2 一致；Range/206/101/Trailer/SSE 旁路安全。

## 4. 文档索引

| 文档 | 内容 |
| --- | --- |
| `01-standards-compliance.md` | RFC 9111/9110 逐项矩阵与具体问题 |
| `02-reference-and-library-review.md` | Nginx/Varnish/Caddy/Souin 对照、标准库/库评估、最小实现审查 |
| `03-cloudflared-integration.md` | 上游调用链、补丁边界、兼容性风险 |
| `04-findings-and-actions.md` | 合并后的问题清单、建议修改文件、测试用例、待维护者确认项 |

## 5. 限制

- 未运行真实 GoToSocial E2E、性能/内存基准或发布流程。
- ATS、Squid、Envoy、HAProxy 未本地检出；相关比较仅用于背景，不作为强制结论。
- 本文不把 Cloudflare CDN 的缓存行为等同于 cloudflared Tunnel 的行为。
- 本文不把项目策略（如隐式 `Accept-Encoding`、Cookie 旁路）描述成 RFC MUST。
