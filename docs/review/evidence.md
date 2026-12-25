# 证据索引

- 建立日期：2026-12-08
- 规范：`docs/review/decision-management.md` §8.2
- 说明：证据对象有独立身份，记录环境、输入、结果与结论。**未实际运行的实验不得标记为 `completed`。**
- 当前状态：E-001～E-006 仍为 `planned`（历史登记值，其中 E-002/E-003 采样不在 0.1.0 范围）；E-007 为 2026-12-25 本地完成的 PD-06A 协议验证（`completed`，仅本地测试，不代替 VPS/远程验收）。

> **范围收敛（2026-12-17）：** E-002/E-003 外部采样执行不再属于 0.1.0 工作范围，且不作为 0.1.0 交付阻断；下表与 YAML 中的 `planned` 保留为历史登记值（不得宣称完成，缺失证据未取得）。PD-02/PD-04 保持 `Accepted + evidence_status=needed` 历史事实，缺口已由维护者按 D57 接受；E-001 已由 D50 信息化。实际功能状态、`Pending` 发布验证与范围说明见 [`feature-status.md`](../feature-status.md)。

## 总表

| ID | 标题 | status | method | informs | validates |
| --- | --- | --- | --- | --- | --- |
| E-001 | Edge X-Forwarded-Proto 行为 | planned | integration-test | PD-15 | A-01 |
| E-002 | Edge 入站 Accept-Encoding 分布 | planned | traffic-sample | PD-01 | A-03 |
| E-003 | GoToSocial 响应与 304 采样 | planned | traffic-sample | PD-01, PD-02, PD-04 | A-02 |
| E-004 | 多行 Accept-Encoding Transport 探针 | planned | unit-probe | PD-13 | — |
| E-005 | no-transform 与 Go Transport 行为 | planned | unit-probe | — | — |
| E-006 | 缓存数据路径性能基准 | planned | benchmark | — | — |
| E-007 | PD-06A target URI 失效本地协议验证 | completed | integration-test | PD-06A | — |

## E-001 Edge X-Forwarded-Proto 行为

```yaml
id: E-001
title: Cloudflare Edge 对 X-Forwarded-Proto 的处理
status: planned
method: integration-test
environment: { cloudflared: "2026.3.0", upstream: "d2a87e9b", go: "go1.24.4 linux/amd64" }
cases:
  - client-supplied-xfp
  - edge-overwrite
  - edge-strip
  - multiple-values
  - http-entry
  - https-entry
result: null
conclusion: null
informs: [PD-15]
relations: { validates: [A-01] }
links: { findings: [F-046], adr: [D16, D50] }
```

判定标准：若 Edge 不覆盖/不剥离客户端 XFP，则 A-01 被否定，D16 存在 Key 污染风险。

2026-12-11：D50/PD-15 Accepted（C1）采用固定 scheme token，不依赖 E-001；本实验保留为信息性记录，不再是否决性证据。

## E-002 Edge 入站 Accept-Encoding 分布

```yaml
id: E-002
title: Edge 到 cloudflared 的入站 Accept-Encoding 分布
status: planned
method: traffic-sample
environment: { cloudflared: "2026.3.0" }
cases: [gzip-only, multi-codec, br-first, absent, multi-line]
result: null
conclusion: null
informs: [PD-01]
relations: { validates: [A-03] }
links: { findings: [F-010, F-012], adr: [D42] }
```

用途：判断 AE-only 是否覆盖真实主路径，以及多行 AE 是否实际出现。

## E-003 GoToSocial 响应与 304 采样

```yaml
id: E-003
title: GoToSocial /assets、/fileserver 响应与 304 采样
status: planned
method: traffic-sample
environment: { gotosocial: "待记录", cloudflared: "2026.3.0" }
cases: [200-with-vary-ae, 200-with-other-vary, 304, set-cookie-on-304, content-encoding]
result: null
conclusion: null
informs: [PD-01, PD-02, PD-04]
relations: { validates: [A-02] }
links: { findings: [F-010, F-013, F-032] }
```

用途：确认是否存在非 AE 的 Vary、实际 Content-Encoding 集合，以及 304 是否带 Set-Cookie。

## E-004 多行 Accept-Encoding Transport 探针

```yaml
id: E-004
title: 多行 Accept-Encoding 在 Go Transport 下的实际行为
status: planned
method: unit-probe
environment: { go: "go1.24.4 linux/amd64" }
cases: [single-line, multi-line, empty-first, duplicate-field-line]
result: null
conclusion: null
informs: [PD-13]
relations: {}
links: { findings: [F-012], adr: [D42] }
```

已知线索：`["", "identity"]` 会被 Transport 追加 gzip 并透明解压；需用测试固化。

## E-005 no-transform 与 Go Transport 行为

```yaml
id: E-005
title: no-transform 在 Go Transport 与 cloudflared 代理链中的实际行为
status: planned
method: unit-probe
environment: { go: "go1.24.4 linux/amd64", cloudflared: "2026.3.0" }
cases: [no-transform-present, transport-auto-decompress, content-length]
result: null
conclusion: null
informs: []
relations: {}
links: { findings: [F-013] }
```

用途：判断是否需要在缓存层额外阻止解压/重编码；结论出来前不新增决策。

## E-006 缓存数据路径性能基准

```yaml
id: E-006
title: 缓存数据路径性能基准
status: planned
method: benchmark
environment: { cloudflared: "2026.3.0", go: "go1.24.4 linux/amd64" }
cases: [hit-latency, miss-latency, concurrent]
result: null
conclusion: null
informs: []
relations: {}
links: { findings: [F-090] }
```

用途：为分片锁、淘汰策略等 P2 优化提供数据；没有基准前不进入实现。

## E-007 PD-06A target URI 失效本地协议验证

```yaml
id: E-007
title: PD-06A 非安全方法 target URI 失效本地协议验证
status: completed
method: integration-test
environment: { cloudflared: "2026.12.2", upstream_commit: "73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df", go: "go1.27.5 linux/amd64" }
cases: [post-2xx-3xx-all-ae-variants, error-status-network-no-invalidate, safe-methods-no-invalidate, cross-uri-and-location-scope, inflight-miss-fence, inflight-304-refresh-fence, retire-race, active-hit-reader]
result: "PASS: go test ./cache/...; go test -race ./cache/...; scripts/verify.sh 2026.12.2 OK"
conclusion: "PD-06A locally implemented and verified; not a VPS or remote release validation"
informs: [PD-06A]
relations: {}
links: { findings: [F-020] }
```

边界：仅证明本地与组装后项目的测试行为，不代表 T13 / D58 VPS 验收、D64/D65 远程 GitHub Actions 复验或漏洞扫描已完成。

## 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：登记 E-001～E-006，全部 planned |
| 2026-12-25 | 新增 E-007（PD-06A 本地协议验证，completed）；E-001～E-006 保留历史登记值 |
