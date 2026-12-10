# 未验证假设

- 建立日期：2026-12-08
- 规范：`docs/review/decision-management.md` §8.3
- 说明：假设不是决策。假设被否定时，必须评估依赖它的 Accepted 决策是否需要新 Proposed。
- 当前状态：A-01 为 `retired`（D50 不再依赖 Edge XFP 行为）；A-02、A-03 为 `unverified`。

## 总表

| ID | 假设 | status | 依赖决策 | 验证证据 |
| --- | --- | --- | --- | --- |
| A-01 | Edge 会覆盖或剥离客户端 X-Forwarded-Proto | retired | D16（Superseded by D50）, PD-15（accepted） | E-001 |
| A-02 | GoToSocial /assets、/fileserver 不使用非 Accept-Encoding 的 Vary | unverified | PD-01 | E-003 |
| A-03 | Edge 入站 Accept-Encoding 足以覆盖主要编码 | unverified | D42, PD-01 | E-002 |

## A-01 Edge 覆盖客户端 X-Forwarded-Proto

```yaml
id: A-01
title: Edge 覆盖客户端 X-Forwarded-Proto
status: retired
statement: Cloudflare Edge 在转发到 cloudflared 时覆盖或剥离客户端提供的 X-Forwarded-Proto
impact_if_false: D16 的 scheme 解析可能被客户端伪造污染缓存 Key
validated_by: [E-001]
informs: [PD-15, D50]
```

- 2026-12-11：D50/PD-15 Accepted（C1）：缓存身份使用固定 scheme token，不再依赖 Edge 是否覆盖/剥离 XFP；A-01 标记为 `retired`。E-001 保留为信息性证据。
- 若未来重新引入 XFP 作为身份输入，必须重新激活本假设并完成 E-001。

## A-02 GoToSocial 不使用非 AE 的 Vary

```yaml
id: A-02
title: GoToSocial /assets、/fileserver 不使用非 Accept-Encoding 的 Vary
status: unverified
statement: GoToSocial 静态资源的 Vary 只涉及 Accept-Encoding
impact_if_false: AE-only 方案会漏掉真实变体，导致错误命中
validated_by: [E-003]
informs: [PD-01]
```

- 若为 `refuted`：PD-01 的 AE-only（B）理由削弱，需重新评估完整 Vary。

## A-03 Edge 入站 AE 覆盖主要编码

```yaml
id: A-03
title: Edge 入站 Accept-Encoding 足以覆盖主要编码
status: unverified
statement: Edge 到 cloudflared 的入站 Accept-Encoding 以 gzip 为主，且不会出现无法归一的形态
impact_if_false: AE-only Key 与 CE 支持集合可能覆盖不到真实主路径
validated_by: [E-002]
informs: [PD-01, PD-02, D42]
```

## 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：登记 A-01～A-03，全部 unverified |
