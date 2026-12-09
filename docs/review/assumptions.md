# 未验证假设

- 建立日期：2026-12-08
- 规范：`docs/review/decision-management.md` §8.3
- 说明：假设不是决策。假设被否定时，必须评估依赖它的 Accepted 决策是否需要新 Proposed。
- 当前状态：A-01、A-02、A-03 均为 `unverified`。

## 总表

| ID | 假设 | status | 依赖决策 | 验证证据 |
| --- | --- | --- | --- | --- |
| A-01 | Edge 会覆盖或剥离客户端 X-Forwarded-Proto | unverified | D16, PD-15 | E-001 |
| A-02 | GoToSocial /assets、/fileserver 不使用非 Accept-Encoding 的 Vary | unverified | PD-01 | E-003 |
| A-03 | Edge 入站 Accept-Encoding 足以覆盖主要编码 | unverified | D42, PD-01 | E-002 |

## A-01 Edge 覆盖客户端 X-Forwarded-Proto

```yaml
id: A-01
title: Edge 覆盖客户端 X-Forwarded-Proto
status: unverified
statement: Cloudflare Edge 在转发到 cloudflared 时覆盖或剥离客户端提供的 X-Forwarded-Proto
impact_if_false: D16 的 scheme 解析可能被客户端伪造污染缓存 Key
validated_by: [E-001]
informs: [PD-15, D16]
```

- 若为 `refuted`：D16 的 `XFP > URL.Scheme > https` 不安全，PD-15 需提出新 Proposed 取代 D16。
- 在 E-001 完成前，D16 保持 Accepted 并继续有效。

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
