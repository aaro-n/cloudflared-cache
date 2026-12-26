# VPS 实测证据文件（2026-12-26）

2026-12-26 VPS 实测（27 项通过）的原始输出存档。复现路径与全部命令见
[`../vps-repro-2026-12-26.md`](../vps-repro-2026-12-26.md)；结论与状态归档见
`docs/verification.md` 同日条目。

## 文件清单

| 文件 | 内容 | 备注 |
| --- | --- | --- |
| `t6-core.out` | 行为组首跑（query/Cookie/Auth/POST/no-store/TTL/金丝雀） | **历史首跑原件**：9 个 FAIL 全部为脚本方法错误（journal 绝对计数 + JSON 格式 grep，见复现文档 §8.2）；行为本身由增量判读翻案，日志断言在 `t6-diag.out`/`t6-final.out` 中复验 |
| `t6-diag.out` | 诊断：reset 端点 404、304 真实响应头（CL:0）、strict 稳态、关键日志、journal 逐条、金丝雀命中行原文 | F 段入库前已脱敏：`Cf-Connecting-Ip`/`X-Forwarded-For`/`Cf-Ray`/`Cf-Warp-Tag-Id` → `<redacted>`（其余原文，含 canary 假值——它们是金丝雀证据本身） |
| `t6-304.out` | 304 mapping 等长 CL 修正后的验证 | 含 WireMock 重启窗口的 3 条 `origin_error`（§4/§5 两个假 FAIL 的原因，见复现文档 §8.2）；末行 `05:37:29 reason=revalidated` 为 304 合并打通的首个证据 |
| `t6-final.out` | 最终批 7 项（304 合并/TTL 两档/重启持久化/关头/只读降级/Origin 宕机） | 7/7 PASS 原文 |
| `t6-sites.out` | CFG-010/011 组 7 项（加载/顺序/禁用规则/日志分离/负向 ×3/还原） | 7/7 PASS 原文；首行为 `sudo` 下 `cd ~/cf-cache` 展开为 `/root` 的已知报错（未影响结果，复现文档 §8.2） |
| `t6-image-identity.txt` | 实测镜像身份 | revision/upstream/binary sha256（label 声明值）/RepoDigest/`cloudflared version` |
| `t6-token-selfcheck.txt` | 真实 Token 自检结果 | `发现 Token 的文件： 无`（getpass 方式，见复现文档 §10） |

## 27 项 → 证据映射

| 项 | 文件证据 |
| --- | --- |
| 1 镜像身份 | `t6-image-identity.txt` |
| 2 源站冒烟 | 复现文档 §6.1（会话转录）；`t6-diag.out` E 段 journal 旁证 |
| 3 启动三日志 | 复现文档 §6.1；`t6-final.out` §3、`t6-sites.out` §8 行 |
| 4 公网路由 BYPASS | 复现文档 §6.1（HTTP/2 + `x-cloudflared-cache: BYPASS` + `cf-cache-status: DYNAMIC`） |
| 5/6 MISS→HIT 0 回源 | `t6-304.out` §5（`TTL 内：MISS → HIT，源站 1 次`）；复现文档 §6.2 |
| 7 DEBUG cache_request | 复现文档 §6.2（miss/hit 日志行原文，key_hash 一致） |
| 8 query 隔离 | `t6-core.out` §2（MISS/MISS/HIT，count=4，按 §8.2 增量判读） |
| 9/10 Cookie/Auth BYPASS | `t6-core.out` §3/§4（BYPASS，count=5/6，增量各 1） |
| 11 POST+PD-06A | `t6-core.out` §5（BYPASS/MISS/HIT）+ `t6-diag.out` D 段 `cache_invalidate` 日志 |
| 12 no-store | `t6-core.out` §6 + `t6-diag.out` D 段 `no_store` 日志 ×2 |
| 13 无 ignore 差分 | `t6-diag.out` C 段（每次 +2）+ E 段 INM 条目 |
| 14 304 保守校验 | `t6-diag.out` B 段（304 带 CL:0）+ D 段 `content_length_conflict` |
| 15 304 合并命中 | `t6-304.out` §6 末行 + `t6-final.out` §1 |
| 16 TTL 内 0 回源 | `t6-final.out` §2 |
| 17 TTL 到期条件验证 | `t6-final.out` §2 + `t6-304.out` §5 |
| 18 重启持久化 | `t6-final.out` §3（objects=5、增量 0） |
| 19 STATUS_HEADER=false | `t6-final.out` §4 |
| 20 只读降级 | `t6-final.out` §5（`store_init_failed` + 数据无损恢复） |
| 21 Origin 宕机 | `t6-final.out` §6（502 + `cache_origin_error` + 恢复 MISS） |
| 22 金丝雀 | `t6-core.out` §8（哨兵 2 次均为上游行）+ `t6-diag.out` F 段（已脱敏） |
| 23-27 CFG-010/011 | `t6-sites.out` §1-§7 |

## 入库前安全处理记录

- Token 自检（getpass，VPS 上对同字节文件执行）：无命中（`t6-token-selfcheck.txt`）；入库副本经 tar 原样解包，未引入变更；
- 客户端 IP 与 CF 连接标识脱敏仅覆盖上表四个字段，其余内容与 VPS 原件逐字一致；
- `docker-compose.yml` / `sites.yml`（含 Token）不在证据范围内，留在 VPS 待后续清理步骤处理。
