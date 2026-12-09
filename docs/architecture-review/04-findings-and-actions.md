# 04 问题清单、建议修改与测试

> 本文件是审查的可执行输出。所有条目均为建议；未修改任何决策状态或代码。
> 级别：High = 进入 T2/T3/T5/T6/T7 前必须解决；Medium = 进入 v1 前解决或明确接受；Low = 可延后/记录。

## 1. 合并问题清单

| ID | 级别 | 问题 | 证据 | 建议 | 目标任务 |
| --- | --- | --- | --- | --- | --- |
| AR-01 | High | Vary 匹配未区分 absent/空值，规范化未按头字段语义 | RFC 9111 §4.1；`architecture.md` §5.1；`implementation-plan.md` §4.3 | 定义 `varyFieldValue`；默认原值，白名单头才规范化 | T3 |
| AR-02 | High | 缺少 baseKey→候选变体的查找算法 | RFC 9111 §4.1；Nginx `ngx_http_file_cache_reopen`；Souin `varyVoter` | 设计变体索引/候选扫描；处理 Vary 变化 | T3/T4 |
| AR-03 | High | 未实现非安全方法失效 | RFC 9111 §4.4；`requirements.md` CACHE-001 只写旁路 | 2xx/3xx 后失效目标 URI；处理在途任务 | T2/T4 |
| AR-04 | High | 304 合并未排除 `Content-Length`、未处理 `Set-Cookie`/`Vary` 变化 | RFC 9111 §3.2/§4.3.4；`architecture.md` §10 | 明确更新白名单/黑名单与变体重索引 | T7 |
| AR-05 | High | 204 HIT 可能发送 `Content-Length` | RFC 9110 §8.6/§15.3.5；`architecture.md` §6.2 | 204 不设 CL/TE，Body 用 `http.NoBody` | T3/T6 |
| AR-06 | High | 请求 `Cache-Control: no-store` 未处理 | RFC 9111 §5.2.1.5 | 请求 no-store 读写旁路 | T2 |
| AR-07 | High | 再验证/探测复用被 origin 改写的请求 | `ingress/origin_proxy.go:35-59`；`phase0-recon.md` §2.4 | 快照键输入；每次 origin 调用构造新请求 | T7 |
| AR-08 | High | HIT 只设 `resp.ContentLength` 不写 Header | `proxy/proxy.go:248-257` | HIT 同时设置 Header 和字段 | T6 |
| AR-09 | Medium | `s-maxage` 未隐含 `proxy-revalidate` | RFC 9111 §5.2.2.10；`architecture.md` §7 | 新鲜度判定把 s-maxage 视为 proxy-revalidate | T3/T8 |
| AR-10 | Medium | `Expires`/`Date`/`Age` 缺回退与非法值策略 | RFC 9111 §4.2.1/§4.2.3/§5.1 | 无 Date 用接收时间；非法值视为 stale/忽略；单调时钟 | T3 |
| AR-11 | Medium | 磁盘写失败/慢盘可能影响客户端 | `architecture.md` §9/§17 | 写失败停止落盘、继续转发；故障注入 | T5 |
| AR-12 | Medium | `Location`/`Content-Location` 可能泄漏内部地址 | `security.md` §2.7；`architecture.md` §8 | 旁路或重写内部 Location；测试 | T3 |
| AR-13 | Medium | `probe.*` 被接受/校验但未实现 | `cache/config.go`、`cache/env.go`；PROBE Deferred | v1 拒绝 `probe.enabled=true` 或明确 warning | T1 |
| AR-14 | Medium | `X-Forwarded-Proto` 参与键但信任未证明 | `architecture.md` §5；`security.md` §2.2 | 实测 Edge 行为；无法证明则固定 https 或改来源 | T2 |
| AR-15 | Medium | GET/HEAD 带 Body 未旁路 | HTTP 语义无通用 GET Body；键不含 Body | 旁路非空 Body 的 GET/HEAD | T2 |
| AR-16 | Medium | 两套 YAML 解析 + 两套合并逻辑 | `cache/yaml.go`、`cache/env.go`、`cache/layer.go` | T1 统一到 ConfigLayer | T1 |
| AR-17 | Low | JSON 规则缺 `allow_cookie_public` | `cache/rules.go` vs `cache/yaml.go` | 解析/拒绝行为一致 | T1/T2 |
| AR-18 | Low | 请求 `no-cache`/`max-age` 未处理 | RFC 9111 §5.2.1（advisory） | 至少 no-cache 强制验证 | T2 |
| AR-19 | Low | 客户端条件请求/HEAD 更新未定义 | RFC 9111 §4.3.2/§4.3.5 | 记录行为；可选实现 | T7 |
| AR-20 | Low | RFC 5861/9211 未支持 | 可选扩展 | 后续评估 `stale-*`/`Cache-Status` | v2 |
| AR-21 | Low | HIT 未设置 `resp.Request`/Proto 字段 | `proxyHTTPRequest` 不直接依赖，但 tracing 可能用 | 设置合理值 | T6 |
| AR-22 | Low | `logDecision` 的 `cache_key_hash` 与实际对象键不同 | `cache/log.go` | 改名为诊断 hash 或使用完整键哈希 | T10 |

## 2. 建议修改的文档

| 文档 | 修改 |
| --- | --- |
| `docs/architecture.md` | §3 接口/错误；§5.1 Vary 匹配与索引；§6 请求准入（no-store、GET Body、失效）；§6.2 204；§7 s-maxage/Date/Expires/Age；§8 Location；§9 tee 错误；§10 304 例外；§17 失效/写失败 |
| `docs/implementation-plan.md` | §4.3 Vary 规范化与查找；§5.1 请求准入；§5.2 204；§6.1/6.2 新鲜度；T2/T3/T5/T6/T7 的测试清单 |
| `docs/testing.md` | 增加 AR-01/02/03/04/05/06/07/08 的用例；增加“缺失 vs 空值”“候选变体查找”“304 Content-Length”“204 无 CL” |
| `docs/requirements.md` | 建议新增需求编号（需维护者确认）：非安全方法失效、请求 no-store、Vary 匹配规范、204 头规则；不要直接改 Accepted 决策 |
| `docs/security.md` | §2.2 增加 X-Forwarded-Proto 信任验证；§2.7/§2.3 增加 Location/Content-Location 内部地址 |
| `docs/config-reference.md` | 明确 PROBE v1 行为；`allow_cookie_public` 的 JSON/YAML 一致性 |
| `docs/decisions.md` | **不改状态**；如维护者同意，可新增 Proposed 决策记录“v1 失效/Vary 匹配/请求 no-store” |

## 3. 建议新增测试

| 测试 | 覆盖 |
| --- | --- |
| `TestVaryAbsentVsEmpty` | 缺失与显式空值不互相匹配 |
| `TestVaryMultiLineAndCase` | 多行合并、大小写敏感/不敏感头、含逗号/分号值 |
| `TestVaryVariantLookup` | 同 baseKey 多变体、Vary 名称变化、重启恢复、候选上限 |
| `TestUnsafeMethodInvalidation` | POST/PUT/DELETE 2xx/3xx 后 GET 不命中；5xx 不失效；跨源 Location 不失效 |
| `TestRevalidationUsesFreshRequest` | MISS→304/200 的第二次 origin 请求 URL/Host/Header 正确 |
| `TestHitContentLengthHeader` | HIT Header 含 CL；Body 长度一致；`resp.Request` 设置 |
| `TestNoContentResponse` | 204 MISS/HIT 无 CL/TE/Body |
| `TestRequestNoStore` | 请求 no-store 不读不写 |
| `TestSMaxAgeImpliesProxyRevalidate` | s-maxage 过期 + Grace 不返回 stale |
| `TestDateExpiresInvalid` | 无 Date、非法 Date/Expires、Age 多值/非法 |
| `TestGetWithBodyBypass` | 非空 Body 的 GET/HEAD 旁路 |
| `TestDiskWriteFailureKeepsClientResponse` | 磁盘满/写错/慢盘时客户端响应完整 |
| `TestInternalLocationNotCached` | 内部 Location/Content-Location 不缓存/不回放 |
| `TestXForwardedProtoTrust` | 客户端伪造 XFP 不污染键（需先确认真实 Edge 行为） |
| `TestProbeConfigRejectedOrWarned` | v1 `probe.enabled=true` 的行为明确 |
| `TestRulesJSONYAMLParity` | `allow_cookie_public` 等字段解析一致 |
| `TestCacheDisabledTransparency` | 关闭缓存时请求/响应/错误/日志/磁盘无变化 |
| `TestBypassTransparency` | 旁路请求不消费 Body、不改 Transport、不产生后台任务 |
| `TestFaultIsolation` | 存储故障不影响源站响应 |

## 4. 待维护者确认

1. **Vary 规范化白名单**：默认原值 + 仅 `Accept-Encoding`（可选 `Accept-Charset`/`Accept-Language`）是否可接受？
2. **变体索引模型**：baseKey 下候选列表 vs 单独 Vary 元数据记录；是否允许候选扫描上限？
3. **失效范围**：只失效目标 URI（RFC MUST），是否也失效同源 `Location`/`Content-Location`（MAY）？
4. **请求 no-store/no-cache**：no-store 纳入 v1（建议）；no-cache/max-age 是否 v1 或 v1.1？
5. **GET 带 Body**：一律旁路是否可接受？
6. **X-Forwarded-Proto**：是否有 Edge 覆盖/剥离的实测证据？没有时是否固定 https？
7. **PROBE 配置**：v1 拒绝还是 warning？
8. **新增需求/决策**：是否新增 CACHE-006（失效）、CACHE-007（请求 no-store）、CACHE-008（Vary 匹配）等编号；是否新增 Proposed 决策。

## 5. 明确不建议修改的部分

- D42 的 `Accept-Encoding` 语义（与 RFC 9110 §12.5.3 一致）。
- Cookie/Authorization/Signature 默认旁路（比 RFC 更严格，安全）。
- `private`/`no-store`/`Set-Cookie` 不存储（符合/更严格）。
- 逐跳头过滤（符合 RFC 9110 §7.6.1）。
- 状态码 200/203/204、Range/206/101/Trailer/SSE 旁路（安全）。
- 标准库文件存储（D4）与自定义 FlightGroup（tee 语义）。
- 4 个上游补丁的边界（`proxy`/`orchestration`/`cmd`，不碰 `connection`/`ingress`/`cfio`）。
