# 独立日志配置与站点目录设计（L1/L2，2026-12-26）

来源：维护者任务书《Cloudflared-cache：实机测试准备与配置系统改进指南（更新版）》（2026-12-26）。
本文是该任务书的落地设计：记录侦察结论、两处必须修正任务书的技术事实、字段/优先级/校验的精确语义、需求编号与测试计划。

## 1. 侦察结论（只读核实）

1. **Logger 注入**：`patches/0005-tunnel-config.patch` 在 `prepareTunnelConfig` 中调用
   `cache.SetupWithSources(ctx, *log, os.Getenv, …)`，`log` 是 cloudflared 进程级 `*zerolog.Logger`。
   `cache.New(cfg, log)` 仅做 `log.With().Str("component","cache")`；等级/输出/格式完全继承 cloudflared。
2. **cloudflared logger 结构**（`.build/2026.12.2/logger/create.go`）：
   `zerolog.New(resilientMultiWriter{level, writers, mgmt})`，writer 侧携带 `--loglevel` 解析出的等级过滤
   （`WriteLevel` 仅在 `t.level <= level` 时写入普通 writer）。
3. **关键发现（改变任务书两处方案）**：
   - **等级过滤在 writer 层**。Cache 子 logger 即使调成 debug，事件仍会被继承 writer 的
     `t.level`（典型 info）过滤掉。任务书 §三 "Cache DEBUG + 输出继承 Cloudflared" **看不到 debug 日志**。
   - **继承 writer 不可获取**。zerolog 不暴露 writer，无法对继承流重排格式。
4. **配置机制**（D43/D56 分层）：`ConfigLayer`（`Optional[T]` + 严格 YAML 节点校验）按
   Default < 主配置 < 独立文件 < env 逐字段合并；`Validate` 统一校验（CFG-005 域）；
   D55 把配置错误降级为禁用 Cache + 静态 WARN。
5. **扁平规则 schema**：`TUNNEL_CACHE_RULES` JSON 规则（`jsonRule`）是扁平字段
   （name/host/path_prefix/local_ttl/…）。任务书 §二.3 的站点文件示例也是扁平字段，两者天然一致。

## 2. 与任务书的偏差（4 处，均有技术依据）

| # | 任务书原文 | 实施方案 | 理由 |
| --- | --- | --- | --- |
| 1 | §一.1 示例 `output: {type: file, path: …}` 嵌套结构 | 扁平字段：`output: file` + `file: /path` | 与 `CLOUDFLARED_CACHE_LOG_FILE` 一一对应；与 ConfigLayer 扁平 Set-marker 设计一致 |
| 2 | §一.1 "三个维度独立控制" | `format: json|text` **必须**搭配显式 `output`，`format` 显式 + `output: inherit` 报 CFG-010 配置错误 | 继承 writer 不可获取，无法重排继承流格式；fail-closed 优于静默无效 |
| 3 | §一.1 示例 "只提高等级：level: debug"（输出继承）；§三 阶段一 "Cache DEBUG + 输出继承" | `level: debug` + 输出继承**允许**但启动时发一条静态 WARN；实机测试阶段一改为 `level: debug` + `output: stderr`（或 file） | writer 层过滤会丢弃 debug 事件；WARN 文本直接告诉运维原因与修法 |
| 4 | （未写明）独立输出时 level/format 的默认值 | 显式 output + level 未设 → `info`；显式 output + format 未设 → `json` | 防日志风暴；文件流机器可解析 |

另有一条范围声明：`CLOUDFLARED_CACHE_LOG_*` 四个变量**不构成** Cache 请求来源
（不加入 `envPayloadSourceKeys`）：只设日志变量、其余不配置时 Cache 保持不请求。
理由：日志变量是纯覆盖层；若计入请求来源，会在用户只调日志时意外激活 sampler 观察模式。

## 3. L1：日志配置语义

### 3.1 字段与取值

```
cache:
  logging:
    level:  inherit | debug | info | warn | error   # 默认 inherit
    output: inherit | stdout | stderr | file         # 默认 inherit
    file:   /var/log/cloudflared-cache/cache.log      # output=file 时必填
    format: inherit | text | json                    # 默认 inherit
```

环境变量（仅覆盖对应字段，空白视为未设置）：
`CLOUDFLARED_CACHE_LOG_LEVEL` / `CLOUDFLARED_CACHE_LOG_OUTPUT` / `CLOUDFLARED_CACHE_LOG_FILE` / `CLOUDFLARED_CACHE_LOG_FORMAT`。

优先级（沿用 CFG-006）：Default < 主配置 `cache:` < 独立文件 < env 逐字段。

### 3.2 解析后的有效语义矩阵

| output | level 有效值 | format 有效值 | 引擎 logger 来源 |
| --- | --- | --- | --- |
| inherit（默认） | inherit / info / warn / error（**debug 触发 WARN**） | 仅 inherit（显式 json/text 报错） | 注入 logger 的子 logger（仅调等级阈值） |
| stdout / stderr / file | 未设→info；显式→按值 | 未设→json；text→`zerolog.ConsoleWriter` | `zerolog.New(新writer).With().Timestamp()` |

### 3.3 校验规则（CFG-010，错误进 D55 禁用链路）

- level ∉ {inherit,debug,info,warn,error} → `logging.level` 错误
- output ∉ {inherit,stdout,stderr,file} → `logging.output` 错误
- format ∉ {inherit,text,json} → `logging.format` 错误
- output=file 且 file 为空 → `logging.file` 错误
- file 非空且 output≠file → `logging.file` 错误（误导性配置 fail-closed）
- format 显式（json/text）且 output=inherit → `logging.format` 错误
- level=debug 且 output=inherit → 非错误，追加 cfg.Warnings 静态提示

### 3.4 文件输出生命周期

- 打开：父目录 `MkdirAll(0o750)` + `OpenFile(O_CREATE|O_APPEND|O_WRONLY, 0o640)`，
  对齐 cloudflared 自身 file logger 语义（支持 logrotate copytruncate；日志是写出文件而非可信输入，不做符号链接拒绝）。
- 失败：不失败启动、不失败 New——回退继承 logger 并发一条静态 WARN（不含路径）。
- 写入错误：zerolog 事件写入为尽力而为，不进入请求路径（沿用 D55 fail-writer 语义）。
- 关闭：`Engine.Close` 最后关闭日志文件（best-effort，错误不阻断关闭）。
- 轮转：v1 不内置，由 Docker 日志驱动 / journald / logrotate 负责（任务书 §一.4）。

### 3.5 脱敏

新输出通道复用既有脱敏路径：所有 Cache 事件经 `logDecision`/observability 静态字段与
`RedactLogValue`；DEBUG 等级同样受限。新增 WARN 文本全部静态、不含路径/值。

## 4. L2：站点目录语义

### 4.1 字段

```
cache:
  sites_directory: /etc/cloudflared-cache/sites-enabled
```

YAML-only（主配置 `cache:` 与独立文件两个 layer；不设 env 变量、不加 CLI flag）。

### 4.2 加载规则（CFG-011）

- 目录不存在 → 配置错误（config_unreadable）；空目录合法。
- 只处理直接子文件，不递归；子目录忽略；非 `.yaml`/`.yml` 文件忽略。
- `.yaml`/`.yml` 符号链接一律拒绝（Lstat，不跟随）。
- 文件名 ASCII 字典序稳定加载；单文件 ≤ 4 MiB（`maxRulesBytes`）；文件数 ≤ 256。
- 每文件 schema：顶层仅 `rules:`（扁平规则字段，与 `TUNNEL_CACHE_RULES` JSON schema 完全一致），
  未知字段/非小写重复键/null/alias 拒绝；支持注释。
- 站点规则追加到合并后 `cfg.Rules` **末尾**（first-match 下主/独立/env 规则优先）。
- 跨主配置/站点的重复规则名由既有 Validate 统一拒绝。
- 仅启动时加载，无热加载。

## 5. 需求编号

- **CFG-010**：Cache 日志 level/output/file/format 独立配置（YAML + 4 个 env 覆盖变量）。
- **CFG-011**：`sites_directory` 站点规则目录（NGINX 风格 sites-enabled）。

`ClassifyConfigError`：CFG-010/CFG-011 → `config_invalid`；站点目录不存在 → `config_unreadable`。

## 6. 测试计划（对应任务书 §四验收）

**L1**：YAML/env 逐字段解析与非法值；Default<YAML<env 优先级（含逐字段独立覆盖）；
语义矩阵（inherit 子 logger 只升阈值、stdout/stderr/file 独立流、text/json 格式合法性）；
校验 6 条规则；file 打开/回退/关闭；磁盘满不影响请求（复用 D55 fail-writer 模式）；
并发安全（`-race`）；脱敏 sentinel（新输出通道）；debug+inherit WARN。

**L2**：加载顺序/空目录/缺目录/符号链接/子目录/非 yaml 忽略；注释解析；未知字段拒绝；
重复规则名（站点内 + 与主配置跨源）；追加顺序（主配置规则优先）；大小/数量上限；
SetupWithSources 端到端（main+sites+env 三源合并）。

**L4**：cache 全量 / race / vet / 集成 8 包 / `verify.sh`（`VERIFY_SKIP_ASSEMBLE=1`）。

## 7. 日志安全策略（强制 L1 验收项，2026-12-26追加）

来源：维护者第二次任务书补充（NGINX/Traefik/OWASP 对照）。结论先行：**本项目现有日志是固定 default-deny 白名单，严格程度高于 Traefik 的默认配置**；安全验收以金丝雀测试落地为强制项，可配置字段过滤引擎本期裁定不实现。

### 7.1 现状对照（任务书字段表 vs 当前实现）

| 数据 | 任务书建议 | 当前实现 |
| --- | --- | --- |
| Method / Status / HIT-MISS-BYPASS / Rule / Host | 保留 | 保留（Host 可 `redact_host`，是既有明确配置选择） |
| 完整 URL / Path / Query / Authorization / Cookie / Set-Cookie / Referer / User-Agent / Body | drop 或脱敏 | **无记录路径**：事件从构造上就不携带这些字段 |
| 原始错误文本 | 分类后记录 | 静态 reason 枚举（origin_timeout / metadata_write_failed 等） |
| DEBUG | 不得绕过 | DEBUG 与 INFO 共用同一 emit 路径，无独立字段通道 |

即：任务书表中的 drop 项不需要"配置成 drop"——引擎里无物可滤。新增 keep/redact 能力只会创造新的泄漏面。

### 7.2 强制验收：金丝雀测试（`cache/logging_canary_test.go`）

同一哨兵 `SECRET_CANARY_12345` 注入：请求 Authorization、Cookie、Referer、query token、响应 Set-Cookie、响应 Body、origin 错误文本；驱动 MISS、HIT、BYPASS、origin error、正常关闭；在 DEBUG 等级扫描全部输出通道：inherited / stdout / stderr / file×json / file×text，断言哨兵不出现。每个通道同时验证双向条件：预期事件确实被输出（防止空日志假阳性），且哨兵不出现。

**保证边界**：金丝雀证明的是 **Cache 自身生成的日志事件**不含注入的敏感内容；它不代表 Cloudflared 自身的全部日志经过相同的脱敏验证。Cloudflared 原生日志仍遵循其自身日志行为与安全边界（本仓库对其唯一介入是 `patches/0005` 的 `RedactLogValue` env 值脱敏）。不得将 Cache 的字段白名单保证扩展解读为整个 Tunnel 进程的日志安全保证。

三条强制规则由构造保证并被测试钉死：
1. 脱敏在输出之前完成（事件字段静态构造，非事后清理）；
2. 错误日志同样脱敏（D55 禁用日志只带静态 field 名，测试断言不含详细错误文本）；
3. DEBUG 不能绕过（金丝雀全部在 DEBUG 等级跑）。

### 7.3 裁决：不实现可配置 keep/drop/redact 引擎（v1）

理由：(1) 当前固定白名单已比建议默认更严；(2) keep/redact 只会新增泄漏面，与冻结的日志安全基线相悖；(3) 无被 drop 字段需要放行。若未来需要按需放行 Host/User-Agent 等字段，须作为独立决策重议（对应任务书"不必第一版做成通用过滤引擎"）。

### 7.4 裁决：不新增访问日志（request_complete）事件（v1）

现有 DEBUG 级 `cache_request` 事件已承担每请求诊断（result/reason/host/key_hash，全静态）；新增 access log 属功能扩展，不属于"日志输出分离"的 L1 范围。

另：任务书 §三 阶段一的"Cache DEBUG + 输出继承"组合按本文 §1 的 writer 层过滤事实修正为"Cache DEBUG + `output: stderr`（或 file）"。

## 8. 明确不在范围

同任务书 §五：不改缓存语义、不动 PD-06A journal、无热加载、无 Loki/Prometheus、
不引入 Markdown DSL、不改 cloudflared 全局日志行为、env 覆盖本期仅日志四变量。
另据 §7.3/§7.4：不实现可配置日志字段过滤引擎，不新增访问日志事件。
