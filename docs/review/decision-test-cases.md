# 决策测试案例（TDD 基线）

- 建立日期：2026-12-08
- 性质：**测试案例规格，不是测试执行记录。** `TC-C1-AE-01..05`、`TC-C1-AE-08..20` 状态为 `verified`（范围限定：P3 AE parser/canonical/AE 维度预算早停，独立复审通过，本地 cache 包测试通过）；`TC-C1-AE-06..07` 与 `TC-C1-CE-*` 等其余用例为 `planned`。
- 输入：`docs/review/gate-0-recommendations.md`、`adr-drafts.md`、`requirement-changes.md`、`findings.md`、`docs/testing.md`、`implementation-order.md`
- 原则：先写失败测试，再实现；不得为通过测试删除安全规则；不得用普通 GET 冒充 304 证据；不得声称未运行的检查通过。
- 红灯：必须可编译、实际调用生产接口、因行为未实现而失败；禁止 panic、Skip、空实现伪红。
- 追溯：每个用例绑定 PD/RCP/ADR、F-ID 和实现任务（T-Cx/T-Dx）。

## 1. 状态与执行规则

| 字段 | 取值 |
| --- | --- |
| 状态 | `planned`（未写）、`written`（已写失败测试）、`implemented`（实现完成）、`verified`（测试通过并有记录） |
| 层次 | `unit`、`integration`、`e2e`、`experiment`、`fault`、`race`、`ops` |
| 环境 | 组装目录 `.build/2026.3.0`；Go 版本以 `go version` 记录 |
| 命令 | `GOPROXY=https://goproxy.cn,direct GOSUMDB=off go test -race -count=1 ./cache/...` |

规则：

1. 每个用例先以失败状态提交；实现后转 `implemented`，有运行记录才转 `verified`。
2. 时间相关断言必须使用可控 `Clock`，不得 `time.Sleep`。
3. 文件操作必须经过可注入的 `StoreFS`，故障用例使用 `failFS`。
4. 日志断言不得读取 Body、Cookie、Authorization、Signature、完整 query、token、源站内部路径。
5. 红灯必须可编译、实际调用生产接口、因行为未实现而失败；禁止 `panic("not implemented")`、`t.Skip`、空实现伪红。
6. 缺少 seam 时先批准最小生产接口；接口只满足当前批次，不提前设计完整 Key/CE/扩展框架。

## 2. 实验与采样（E-001～E-004）

### 2.1 E-001（TC-X-001）Edge `X-Forwarded-Proto` 行为

- 关联：PD-15、A-01、D16、F-046
- 环境：真实 Cloudflare Edge + 固定 cloudflared 版本；记录请求时间、入口协议、配置。
- 用例：
  1. 客户端在 HTTPS 入口发送 `X-Forwarded-Proto: http`。
  2. 客户端发送两个 `X-Forwarded-Proto` 字段行，值分别为 `http` 与 `https`。
  3. 客户端发送逗号合并的多值：`http, https`。
  4. HTTP 入口与 HTTPS 入口分别重复 1。
  5. 客户端不发送该头。
- 记录：到达 cloudflared 的原始头、是否被覆盖/删除/保留、最终 `URL.Scheme`、D50 固定 token 对照（D16 旧解析仅作历史对比）。
- 判定：2026-12-11 已由 D50 解决（固定 scheme token，XFP/URL.Scheme 不决定身份）；本实验降为信息性，不再是以 E-001 作为 Key 身份的前置条件。
- 产物：请求/响应头、时间戳、结果表；不得只写结论。

### 2.2 E-002（TC-X-002）Edge 入站 `Accept-Encoding` 分布

- 关联：PD-01、PD-02、A-03、F-010/F-012
- 用例：gzip-only、br+gzip、zstd、缺失、多行、带 q 值。
- 记录：精确头形态、出现频率、是否多行、是否已含 q。
- 用途：验证 AE-only 假设是否成立，以及 PD-01 完整 Vary 的真实字段范围。

### 2.3 E-003（TC-X-003）GoToSocial 响应与 304 采样

- 关联：PD-01、PD-02、PD-04、A-02、F-010/F-013/F-032
- 用例：
  1. `/assets` 普通 GET 的 Vary、CE、CL、ETag、Last-Modified。
  2. `/fileserver` 普通 GET 的同类字段。
  3. 带 `If-None-Match` / `If-Modified-Since` 的 304 响应头。
  4. 304 是否带 `Set-Cookie`。
  5. S3 302 的 `Location`。
- 记录：原始头、状态码、Body 是否为空。
- 禁止：用普通 GET 结果代替 304 证据。

### 2.4 E-004（TC-X-004）多行 `Accept-Encoding` 与 Go Transport

- 关联：PD-13、F-012、D42
- 环境：项目固定 Go 版本；`httptest.Server` 回显收到的头与 Body。
- 用例：单行、多行、首行空、重复字段行、`identity`、`gzip;q=0`。
- 记录：Transport 实际发送的头、是否自动追加 gzip、是否透明解压、最终 Body 字节。
- 判定：若 Transport 追加 gzip 并透明解压，Key 必须基于合并后的线上语义，不得按后续 identity 建 Key。
- 产物：线上头与 Body 字节对照表。

## 3. 阶段 C：协议纯函数

### 3.1 AE/CE（PD-02、PD-03、PD-13）

| ID | 决策 | 状态 | 输入/步骤 | 期望 | 失败判定 | Go 测试 |
| --- | --- | --- | --- | --- | --- | --- |
| TC-C1-AE-01 | D42/PD-03 | verified | `gzip` vs `gzip;q=1` | 同一变体 Key；指令集 `{gzip:1000}`；canonical 非空且相等 | 生成不同 Key，或 canonical 为空 | `TestTCC1AE01QValueNormalized` |
| TC-C1-AE-02 | D42/PD-03 | verified | `gzip;q=1, br;q=0.5` vs `gzip;q=0.5, br;q=1` | 不同 Key；q 保留为 1000/500 与 500/1000 | 被归并，或 canonical 为空 | `TestTCC1AE02OrderAndQDistinct` |
| TC-C1-AE-03 | D42/PD-03 | verified | `gzip, identity` vs `identity, gzip` | 同一 Key；两个 canonical 均非空 | 顺序影响 Key | `TestTCC1AE03OrderIndependent` |
| TC-C1-AE-04 | D42/PD-03 | verified | `identity` vs `gzip;q=0` | 不同 Key；`identity:1000` 与 `gzip:0` | 被当作等价 | `TestTCC1AE04IdentityVsQZero` |
| TC-C1-AE-05 | PD-03 | verified | 重复 token、冲突 q、非数字 q、越界 q、裸 `gzip;` | BYPASS | 猜测、静默忽略或保留某个重复值 | `TestTCC1AE05InvalidOrConflictBypass` |
| TC-C1-AE-06 | PD-13 | planned | 两行 `Accept-Encoding: gzip` 与 `identity` | 按顺序合并后解析 | 拒绝合法多行或丢顺序 | — |
| TC-C1-AE-07 | PD-13 | planned | 首行空、次行 `identity` | 合并后严格解析；无法安全则 BYPASS | 按 identity 错误建 Key | — |
| TC-C1-AE-08 | D42（wildcard） | verified | `*, br` | `*` 保持独立指令，不展开；canonical 含 `*` | 展开 wildcard 或丢失 `*` | `TestTCC1AEWildcardPreserved` |
| TC-C1-AE-09 | D42（token 规范） | verified | `GZip;Q=0.5, BR` | token 小写；q 参数名大小写不敏感；`gzip:500`、`br:1000` | 区分大小写或保留原样 | `TestTCC1AECaseInsensitive` |
| TC-C1-AE-10 | D42（OWS）/RFC 9110 §12.5.3 | verified | `gzip ; q=0.5`、`gzip; q=0.5`、` gzip;q=0.5 `；`gzip;q = 0` | 前三者得到 `gzip:500`；`=` 两侧 OWS 非法 → BYPASS | 拒绝合法 OWS 或接受 `q = 0` | `TestTCC1AEOptionalWhitespace` |
| TC-C1-AE-11 | D42（q 规范）/RFC 9110 §12.4.2 | verified | `q=0`、`q=0.`、`q=1.`、`q=1.000`、`q=0.001`、`q=0.999` | 千分位 0/0/1000/1000/1/999 | 截断、钳制或浮点误差 | `TestTCC1AEQValueValid` |
| TC-C1-AE-12 | D42/RFC 9110 §12.4.2 | verified | `q=1.001`、`q=0.1234`、`q=0.0000`、`q=1.0000`、`q=2`、`q=-1` | BYPASS | 接受越界或超过三位小数的 q 值，或把全零超精度当合法 | `TestTCC1AEQValueInvalid` |
| TC-C1-AE-13 | PD-03 残余语法策略 | verified | `gzip;foo=bar`、`gzip;q=0.5;foo=bar` | BYPASS | 静默忽略未知参数 | `TestTCC1AEUnknownParamBypass` |
| TC-C1-AE-14 | D42/PD-03 | verified | `gzip, gzip`、`gzip;q=1, gzip;q=1`、`gzip;q=0.5, gzip;q=1`、`GZIP, gzip`、`Gzip;q=0.5, gzip;q=0.5` | BYPASS（重复检测发生在小写规范化之后） | 保留首个/末个、静默合并，或对大小写不同的重复漏检 | `TestTCC1AEDuplicateTokenBypass` |
| TC-C1-AE-15 | D42/RFC 9110 §5.6.1.2 | verified | `gzip,,br`、`,gzip`、`gzip,`；`""`、`,`、`,,,`、` , ` | 忽略空列表元素；忽略后无有效指令 → BYPASS；不引入计数上限 | 把 `gzip,,br` 判非法，或对空元素无界接受 | `TestTCC1AEEmptyListElements` |
| TC-C1-AE-16 | PD-13（阶段策略） | verified | `len(values) == 0` 或 `len(values) >= 2` | BYPASS（缓存旁路，不合并；不是拒绝 HTTP 请求） | 合并多字段或让错误冒泡为 HTTP 失败 | `TestTCC1AEMultiFieldBypass` |
| TC-C1-AE-17 | D42（OWS）/RFC 9110 §5.6.3 | verified | `gzip;<HTAB>q=0.5`、`gzip<HTAB>;<HTAB>q=0.5`、`gzip<HTAB>,<HTAB>br`；以及 NBSP、EM SPACE、U+3000、VT、FF、CR 等非 SP/HTAB 空白 | 前三者解析成功；非 SP/HTAB 空白不得当作 OWS → BYPASS | 把 Unicode 空白当 OWS，或拒绝 HTAB | `TestTCC1AEWhitespaceOnlySPHTAB` |
| TC-C1-AE-18 | D42（token）/RFC 9110 §5.6.2 | verified | 合法：`x-gzip`、`zstd2`、`a*b`（`*` 作为 token 内字符）、含 tchar 符号的 token；非法：`gzïp`、`压缩`、`a/b`、`a:b`、`a@b`、`gzip(x)`、带双引号/空格/反斜杠的 token、`0x00`/`0x01`/`0x7f` 控制字符、空 coding `;q=1`；`*, a*b` 中 `*` 仍为独立 wildcard，不被展开 | `a*b` 作为普通 token 保留；`*` 单独仍为 wildcard（另见 AE-08）；非 ASCII、控制字符或非 tchar → BYPASS | 把 `a*b` 当 wildcard、把 `*` 当普通 token 展开，或接受非 tchar/控制字符 | `TestTCC1AETokenASCII` |
| TC-C1-AE-19 | D42/D35（预算）/architecture §5.1 | verified | 单 token 长 8176（`L_AE=8192`）与 8177（`L_AE=8193`）；两个 token 加 1 个 `,` 刚好超 1 字节；q 后缀参与边界（token 8168 + `;q=0.001` → 8192，再 +1 → 8193）；多 token + HTAB + qvalue 组合 | 8192 允许；8193 BYPASS；`name`、`=`、`,`、q 后缀均计入；组合输入的预算长度等于 `name` + `=` + canonical 长度 | 用原始输入长度代替规范化长度，或漏算 `name`/`=`/`,`/q 后缀 | `TestTCC1AEBudgetBoundary` |
| TC-C1-AE-20 | D42（q 规范）/architecture §5.1 | verified | q 从 0 到 1000 全量遍历；每个 q 的 canonical 后缀长度与预算计入对比；canonical 回解析后 q 不变 | 1001 个 q 值全部满足 `L_AE = 16 + len(canonical)` 且 round-trip 一致 | 任一 q 的后缀长度与 canonical 不一致，或回解析改变 q | `TestTCC1AEQValueExhaustive` |
| TC-C1-CE-01 | PD-02 | planned | 无 CE、`identity`、`gzip` | 无 CE 与 identity 视为未编码；gzip 独立表示 | 把 identity 当正常编码存储 | — |
| TC-C1-CE-02 | PD-02 | planned | `br`、`deflate`、`zstd`、未知 token | BYPASS | 尝试解码或存储 | — |
| TC-C1-CE-03 | D42 | planned | 链式 CE、非法 CE、CL 与实际字节不符 | 非法或 CL 不符拒存 | 存储不一致表示 | — |
| TC-C1-CE-04 | D42/PD-02 | planned | 客户端 `identity;q=0` 或 `*;q=0` | identity 不可接受 | 仍返回 identity | — |

> 状态：`TC-C1-AE-01..05`、`TC-C1-AE-08..20` 状态为 `verified`，范围限定为 **P3 AE parser、canonical 与 AE 维度预算早停**：已实现，通过 P6 独立只读复审与本地 cache 包测试（2026-12-08）。未完成 RFC 原文逐字核对、完整项目回归、fuzz、真实 Transport 与 Engine 集成验证；这不代表 T-C1 或缓存系统整体验收。`TC-C1-AE-06..07` 与 `TC-C1-CE-*` 仍为 `planned`，分别等待 E-004 与 PD-02（CE 支持集合）。多字段用例 `TC-C1-AE-16` 只固化当前阶段的 BYPASS 策略，不定义 PD-13 的合并语义。AE-19/20 覆盖 AE 维度的预算早停与 q 全量一致性；完整 Vary 预算仍属 T2。

### 3.2 Vary（PD-01）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-C2-VARY-01 | PD-01 | 缺失 Vary vs 空 Vary | 缺失表示不选择；空值按规范处理 | 混为一谈 |
| TC-C2-VARY-02 | PD-01 | `Vary: Accept-Language` 两个变体 | 两个变体分别命中 | 串缓存 |
| TC-C2-VARY-03 | PD-01 | Vary 名称大小写、多行、重复 | 规范化后正确匹配 | 大小写或重复导致错误 |
| TC-C2-VARY-04 | PD-01 | `Vary: *` | 永不存储、永不命中 | 存储或命中 |
| TC-C2-VARY-05 | PD-01 | 无法解析或超资源限制的 Vary | BYPASS | 静默忽略字段 |
| TC-C2-VARY-06 | PD-01/D57 | 304 改变 Vary 名称（AE-only 下新增非 AE 或超出支持范围） | 旧对象逻辑退休、退出可服务集合；不创建新 variant；不立即删除 Body | 旧变体继续命中、新建 variant 或立即删 Body |
| TC-C2-VARY-07 | PD-01 | 候选变体达到上限 | 新变体按策略拒绝存储或淘汰，不无界增长 | 无界扫描/增长 |
| TC-C2-VARY-08 | PD-01 | 重启后恢复 | 变体可查且隔离旧 schema | 旧对象误命中 |

> 说明：`TC-C2-VARY-06` 按 D57 最终契约表述，仍为测试规格，不代表测试已执行；T7 测试映射见 `docs/review/t7-test-matrix.md`。

### 3.2.1 T2a 第一组（verified，范围限定）

> 状态：全部 `verified`（2026-12-08，第三轮独立只读复审通过，16/16 测试通过）。范围限定为 **T2a 纯函数：Vary 解析、Presence、字段行编码、8 KiB 预算与 Hash**。M1 两阶段（先全量预算、后写 Hash，且多为加法前检查）、M2 AE 错误映射、R2 非法成员优先于 `*` 均已复审通过。**不代表** T2b 候选索引、Base Key 冻结、304 更新、持久化或 Engine 接线完成；响应 Vary 的资源预算未落实，F-103 仍 Open。第二组等 Gate 0/设计冻结后再登记。

| ID | 决策 | 状态 | 输入/步骤 | 期望 | 失败判定 | Go 测试 |
| --- | --- | --- | --- | --- | --- | --- |
| TC-C2-VARY-14 | PD-01/D35 | verified | 请求头缺失 vs 存在但值为空；预算相同 | Hash 不同（presence 区分） | 两者 Hash 相同 | `TestTCC2VaryMissingVsEmpty` |
| TC-C2-VARY-15 | PD-01 | verified | 单字段行 `a,b` vs 两行 `a`、`b` | Hash 不同（字段行边界编码） | 两者 Hash 相同 | `TestTCC2VaryFieldLineBoundary` |
| TC-C2-VARY-16 | PD-01 | verified | 两行顺序 `a`、`b` vs `b`、`a` | Hash 不同（保留行序） | 排序后 Hash 相同 | `TestTCC2VaryFieldLineOrder` |
| TC-C2-VARY-17 | PD-01 | verified | Vary 成员 `*` vs `x*a`、`a*b`；`*, gzip` | `*` 与 `*, gzip` 不可存储；含 `*` 的普通 token `x*a`、`a*b` 仍是合法字段名；`*` 不因存在合法成员而被忽略 | 扫描到 `*` 字符就旁路，或把 `a*b` 当通配符，或让合法成员覆盖 `*` | `TestTCC2VaryStarExactMember` |
| TC-C2-VARY-18 | PD-01 | verified | 非法非空成员 `a/b`、`a:b`；与 `*` 共存：`*, a/b`、`a/b, *`；空成员 | 非法成员优先：整个响应不存储（`varyUnsupported`）；空成员按 list rule 忽略 | 忽略非法成员后继续缓存，或让 `*` 覆盖非法成员 | `TestTCC2VaryInvalidMember` |
| TC-C2-VARY-19 | PD-01/D42 | verified | 显式 Vary 含 `Accept-Encoding` + 隐式 AE；另传含 AE 的显式名称 | parse 结果移除 AE；Key 只计一次（size 38）；`variantKeyFor` 对含 AE 的名称返回 `namesInvalid` | 重复计入，或静默修复非法名称 | `TestTCC2VaryExplicitAEDedup` |
| TC-C2-VARY-20 | PD-01 | verified | 响应 Vary 缺失、合法空列表、非法语法 | 前两者无显式维度；非法语法不存储 | 把非法当空或静默忽略 | `TestTCC2VaryResponseEmpty` |
| TC-C2-VARY-21 | PD-01 | verified | 字段名大小写；字段值大小写 | 名转小写；值保留原字节 | 折叠值大小写 | `TestTCC2VaryNameCaseValueCase` |
| TC-C2-BUDGET-01 | architecture §5.1 | verified | 多维组合恰好 8192 | 允许，Key 产生 | 误拒合法边界 | `TestTCC2BudgetExactLimit` |
| TC-C2-BUDGET-02 | architecture §5.1 | verified | 多维组合 8193 | BYPASS，不产生 Key | 允许超限或截断 | `TestTCC2BudgetOverLimit` |
| TC-C2-BUDGET-03 | architecture §5.1 | verified | 缺失字段、显式空字段 | 均计 `name=`，预算相同 | 漏算 `name`/`=` | `TestTCC2BudgetMissingEmpty` |
| TC-C2-BUDGET-04 | D42/§5.1 | verified | AE 原始值 >8192 但 canonical ≤8176 | 以规范化长度计，允许 | 用原始长度误拒 | `TestTCC2BudgetCanonicalAE` |
| TC-C2-BUDGET-05 | §5.1 | verified | 预算超限 | Key 计算返回 BYPASS；不产生 Hash；先完成全量预算再写 Hash | 超限仍返回 Key，或先写 Hash 后发现超限 | `TestTCC2BudgetNoKeyOnOverflow` |
| TC-C2-AE-01 | D42/P3 错误契约 | verified | AE 缺失、空值、多字段、`gzip;q=2`、重复 token、`1<<20` 合法超长 token | 前五项 → `bypassReasonAEInvalid`；超长 → `bypassReasonBudgetExceeded`；均返回零值 Key | 用字符串匹配识别错误、映射错误，或返回部分 Key | `TestTCC2VariantKeyAcceptEncodingErrors` |
| TC-C2-RES-01 | F-103 | verified | 超大非 AE 字段值 | 大输入被预算拒绝（join 前）；分配比例尚未测量（留给 benchmark） | 先拼接再判断 | `TestTCC2ResourceLargeNonAE` |
| TC-C2-RES-02 | F-103 | verified | 超大 AE 单 token / 多空元素 | 大输入被预算拒绝；分配比例与扫描线性度尚未测量；保持 BYPASS | 出现内存放大或超线性扫描 | `TestTCC2ResourceLargeAE` |

### 3.3 Cache-Control、private、Date（PD-05、PD-12、PD-17）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-C3-CC-01 | PD-12 | `private`、`private="field"` | 整条不存储 | 字段级剥离或存储 |
| TC-C3-CC-02 | PD-12 | 大小写、引号、非法参数 | 保守不存储 | 误解为 public |
| TC-C3-DATE-01 | PD-17 | 响应无 Date | 用接收时间参与 freshness/Age 计算；不自动补 Date（项目保守选择，不宣称符合 RFC 9111） | 未记录接收时间、自动补 Date 或把项目选择当作 RFC 合规 |
| TC-C3-DATE-02 | PD-17 | 非法 Date | 判为 undecidable / fail-closed，不使用非法值参与计算 | 用非法值放大新鲜度或放行 |
| TC-C3-DATE-03 | PD-17 | 未来 Date、Age 多值、Age 溢出 | 按项目规则处理（Age 取第一个成员、非法/负值整体忽略按 0、溢出饱和）；Age 使用一致数据 | 响应显得更新或整数回绕 |
| TC-C3-DATE-04 | PD-17 | 缓存元数据与转发头 | 两者都独立断言；无 Date 时转发头不自动补 Date | 只测内部字段或把补 Date 写入转发头 |
| TC-C3-CC-03 | PD-05 | 请求 `no-store` | 写侧不存；读侧 BYPASS | 命中已存对象 |
| TC-C3-CC-04 | D42 | 未知 Cache-Control 指令 | 忽略，不旁路 | 把未知当旁路 |
| TC-C3-CC-05 | D42 | `s-maxage` | 隐含 `proxy-revalidate` | 允许 stale |

### 3.4 304（PD-04）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-C4-304-01 | PD-04/D57 | 强 validator 匹配 | 更新已存头并重新准入，返回原缓存对象对应的正常 200/203 响应及 Body（内部 304 不返回客户端） | 返回 304 或错误合并 |
| TC-C4-304-02 | PD-04/D57 | 无匹配 validator | 不更新；按规则回退/回源（无条件回退最多一次） | 错误更新或重复回源 |
| TC-C4-304-03 | PD-04/D57 | 无客户端条件 | 返回缓存对象对应正常 200/203 响应 + Body | 返回 304 |
| TC-C4-304-04 | PD-04/D57 | 条件匹配 | 客户端条件请求读写全旁路、由源站处理；缓存内部源站 304 不直接返回客户端，客户端收到正常响应 | 本地等价求值返回 304 或返回错误 Body |
| TC-C4-304-05 | PD-04/PD-02 | 304 的 `Content-Length` / CE | `Content-Length` 使用旧 Body 长度；CE 按 PD-02 当前只允许无 CE，304 改变 CE 时重新准入 fail-closed | 用 304 CL/CE 改存储 |
| TC-C4-304-06 | PD-04/D57 | 304 带 `Set-Cookie` | 不写入共享元数据；仅当前触发验证的客户端最终响应可收到；后续 HIT 不重现 | Cookie 持久化、后续 HIT 重现或整条丢弃当前响应 |
| TC-C4-304-07 | PD-04/D57 | 304 改变 Vary | AE-only 下新增非 AE 或超出支持范围：旧对象逻辑退休、不创建新 variant、不立即删 Body | 旧索引继续服务、重建变体索引或立即删 Body |
| TC-C4-304-08 | PD-04/D57 | 304 但存储 Body 缺失 | 明确损坏旧对象逻辑退休，再执行一次无条件 MISS 回源 | 返回空响应或返回空 304 |

> 说明：`TC-C4-304-*`、`TC-D4-REVAL-*` 与 `TC-C3-DATE-*` 按 D57 / PD-04 / PD-17 Accepted 行为表述，仍为测试规格，不代表需求文本（如 `RCP-05`，仍为 `draft`）已批准或测试已执行；实际实现与测试映射见 `docs/review/t7-implementation-plan.md`、`docs/review/t7-test-matrix.md`。

### 3.5 再验证请求构造

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-C5-REQ-01 | F-026/ADJ-11 | 首次请求后再次验证 | URL、Host、Header 与首次一致 | 复用被改写请求 |
| TC-C5-REQ-02 | F-026 | `Connection`、空 UA、`Cf-Warp-Tag-*`、`disableChunkedEncoding` | 保留原语义 | 丢失字段 |
| TC-C5-REQ-03 | D17 | 客户端取消 | 不取消后台/其他等待者 | 客户端 Context 传播 |
| TC-C5-REQ-04 | D17 | 每次 origin 调用 | 使用新请求对象 | 并发共享可写请求 |

### 3.6 HIT 响应合成

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-C6-HIT-01 | F-034/E-06 | 200/203 HIT | 写 `Content-Length` Header | 只设字段不写 Header |
| TC-C6-HIT-02 | F-035 | 204 HIT | 不写 CL/TE，NoBody | 发 CL 或 Body |
| TC-C6-HIT-03 | F-036 | HEAD 命中 GET | 元数据正确，Body 为空 | 返回 Body |
| TC-C6-HIT-04 | F-039 | hop-by-hop、`Proxy-*` | 剥离后回放 | 回放连接头 |
| TC-C6-HIT-05 | F-040 | 未知端到端头 | 保留 | 误删 |
| TC-C6-HIT-06 | F-040 | Body Close | 释放租约 | 租约泄漏 |

### 3.7 客户端条件请求（PD-14）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-COND-01 | PD-14 | 请求带 `If-None-Match` | 客户端条件请求 BYPASS，回源 | 本地求值或错误 304 |
| TC-COND-02 | PD-14 | 请求带 `If-Modified-Since` | BYPASS，回源 | 本地求值 |
| TC-COND-03 | PD-14 | 同时带 ETag 与日期条件 | BYPASS | 错误组合求值 |
| TC-COND-04 | PD-14 | 无客户端条件的 HIT | 仍正常 HIT | 因 PD-14 误伤普通 HIT |
| TC-COND-05 | PD-14 | 缓存自发验证 | 仍按 304 契约工作 | 被客户端条件旁路逻辑关闭 |

### 3.8 background refresh（PD-09）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-BG-01 | PD-09 | M0 配置下运行 | 无后台刷新任务/goroutine | M0 启动后台任务 |
| TC-BG-02 | PD-09 | v1 启用后并发请求 stale 对象 | 单对象仅一个刷新 lease | 多次并发刷新 |
| TC-BG-03 | PD-09 | 刷新失败 | 保留旧对象，按退避重试 | 删除旧对象或热循环 |
| TC-BG-04 | PD-09 | 刷新超时/取消 | 引擎级 Context 生效，不连带客户端 | 客户端取消传播 |
| TC-BG-05 | PD-09 | 刷新指标 | 计数与状态可观测 | 无指标或高基数 |

> TC-BG-02～05 在 v1 后台刷新实现后转为可执行；M0 只验收 TC-BG-01。

## 4. 阶段 D：缓存数据路径

### 4.1 准入与失效（PD-05、PD-06A/06B、PD-12、PD-19）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D1-ADM-01 | PD-05 | 请求 `no-store` MISS/HIT | 均不存储、不命中 | 写盘或命中 |
| TC-D1-ADM-02 | PD-12 | 响应 `private` / `no-store` | 不存储 | 落盘 |
| TC-D1-ADM-03 | PD-06A | POST 2xx 后 GET target URI | 全部 Vary 变体失效 | 只失效当前变体 |
| TC-D1-ADM-04 | PD-06A | POST 4xx/5xx | 不失效 | 错误失效 |
| TC-D1-ADM-05 | PD-06A/06B | 跨源 Location | 永不失效 | 失效其他源 |
| TC-D1-ADM-06 | PD-06B | 同源 Location | v1 不扩展；文档声明未实现 | 未文档化或跨源 |
| TC-D1-ADM-07 | PD-19/D57 | 404/410 | 默认不缓存；无负缓存配置；再验证收到 404/410 立即逻辑注销旧对象（不采用 D9 两次确认） | 隐式负缓存或保留旧对象继续服务 |
| TC-D1-ADM-08 | F-045 | GET 带 Body、Range、Upgrade | BYPASS | 缓存或消费 Body |

> 2026-12-25：PD-06A 已实现并由 `cache/pd06a_invalidation_test.go`、`cache/pd06a_race_test.go`、`cache/pd06a_logging_test.go`、`cache/pd06a_store_test.go` 覆盖：TC-D1-ADM-03（`TestPD06AUnsafeMethodsInvalidateTargetURI`、`TestPD06AInvalidatesAllVariants`）、TC-D1-ADM-04（`TestPD06AUnsafeErrorResponsesDoNotInvalidate`）、TC-D1-ADM-05（`TestPD06AInvalidationScopedToTargetURI`），以及 generation/失效 token fence（`TestPD06AInvalidationFencesInFlightMISS`、`TestPD06AInvalidationFencesInFlightRevalidation`、`TestPD06AInvalidationFencesMISSBeforeWriteLease`、`TestPD06AInvalidationFencesInFlight304Refresh`、`TestPD06AInvalidationIsScopedToTargetBaseForInFlightMISS`、`TestPD06AInvalidationDuringRetireSuccessPath`、`TestPD06AInvalidationDuringRetireRollbackNeverResurrects`、`TestPD06AInvalidationWithActiveHitReader`、`TestPD06ASequenceOnlyRejectionRestoresExistingMetadata`）。TC-D1-ADM-06 保持 PD-06B 未实现（不扩展同源 `Location`/`Content-Location`）。

### 4.2 Store 与 MISS tee

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D2-STORE-01 | F-071 | Body/meta 原子 rename | 全成功或不可见 | 半成品可见 |
| TC-D2-STORE-02 | F-072 | 在途写入 + max_size | 预留计入上限 | 超预算 |
| TC-D2-STORE-03 | F-073 | 磁盘满、写失败 | 放弃对象，继续完整转发 | 截断客户端响应 |
| TC-D2-STORE-04 | F-073 | 客户端断开 | 中止缓存写入 | 提交半对象 |
| TC-D2-STORE-05 | F-071 | 双提交者同 Key | 单赢，旧 generation 不复活 | 双写或旧对象复活 |
| TC-D2-STORE-06 | F-075 | `durability=full` 父目录 fsync | 可恢复 | 崩溃丢对象 |

### 4.3 HIT 与 FlightGroup（PD-16）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D3-CONC-01 | PD-16 | 100 并发同 Key，成功可缓存 | origin 恰好一次 | 多次回源 |
| TC-D3-CONC-02 | PD-16/D17 | leader 失败或不可缓存 | 等待者各自回源（有界） | 共享失败结果或永久等待 |
| TC-D3-CONC-03 | PD-16/D17 | 队列满 | 直接回源，不默认 503 | 默认 503 |
| TC-D3-CONC-04 | D17 | 等待者取消 | 不取消 leader | 连带取消 |
| TC-D3-CONC-05 | F-034 | HIT 未预打开/校验 | 先校验再发头 | 先发头后失败 |

### 4.4 再验证与 304 接线（PD-04）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D4-REVAL-01 | PD-04/D57 | MISS → 过期后第二次请求 | 从原始 ingress 快照重建请求保真；无条件回退最多一次并清除全部条件头 | 复用被改写请求或重复回源 |
| TC-D4-REVAL-02 | PD-04/D57 | validator 匹配 | 内部 304 合并正确并重新准入，返回原缓存对象状态与 Body | 返回 304 或错误合并 |
| TC-D4-REVAL-03 | PD-04/D57 | 匹配后条件请求 | 客户端条件请求旁路由源站处理；缓存内部源站 304 不返回客户端 | 错误本地求值或把内部 304 返回客户端 |
| TC-D4-REVAL-04 | PD-04/D57 | 304 Body 缺失 | 明确损坏旧对象逻辑退休后执行无条件 MISS 回源 | 返回空响应或空 304 |
| TC-D4-REVAL-05 | PD-04/D57 | 304 Set-Cookie | 不持久化；仅当前最终响应可见；后续 HIT 不重现 | 持久化、后续重现或丢弃当前响应 |

### 4.5 关闭窗口与 generation（PD-11）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D5-RESTART-01 | PD-11/RCP-03 | 关闭期间请求 | 零读写缓存 | 读或写 |
| TC-D5-RESTART-02 | PD-11 | 重启后旧对象 | 不复用，清理后 MISS 回源 | 直接命中旧对象 |
| TC-D5-RESTART-03 | PD-11 | 清理失败/状态不确定 | BYPASS | 返回未验证旧内容 |
| TC-D5-RESTART-04 | PD-11 | 清理与并发请求 | 清理完成前不命中 | 竞态命中 |
| TC-D5-RESTART-05 | F-071 | 旧 generation 提交 | 被拒，不复活 | 旧对象复活 |

### 4.6 GoToSocial E2E（PD-01/02/04）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D6-E2E-01 | PD-01 | `/assets` 多 Vary 变体 | 正确区分 | 串缓存 |
| TC-D6-E2E-02 | PD-04 | `/assets` 304 | 按 D42b/304 契约 | 错误 200/304 |
| TC-D6-E2E-03 | PD-19 | `/fileserver` 默认 | 零读写、BYPASS | 命中或写盘 |
| TC-D6-E2E-04 | PD-06B | S3 302 | 旁路，不失效跨源 | 缓存 302 |
| TC-D6-E2E-05 | D12 | Cookie/Authorization | 不共享 | 跨用户命中 |

### 4.7 故障、race、性能

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-D7-FAULT-01 | F-073 | 写入各阶段中断 | 重开 Store 不命中半成品 | 半成品命中 |
| TC-D7-FAULT-02 | F-073 | rename/fsync 失败 | 补偿并继续转发 | 客户端错误 |
| TC-D7-FAULT-03 | F-073 | panic | recover，不崩溃进程 | 进程退出 |
| TC-D7-RACE-01 | F-070 | 并发 MISS/HIT/失效 | `-race` 无告警 | 数据竞争 |
| TC-D7-PERF-01 | F-090 | HIT/MISS 延迟、RSS、恢复时间 | 有基准报告 | 无数据宣称目标 |

## 5. 配置与平台（PD-07、PD-08、PD-18、PD-20）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-CFG-01 | PD-07 | 显式启用未实现功能 | Cache 禁用 + Warn，指明字段（D55） | 静默忽略 |
| TC-CFG-02 | PD-07 | `metrics.enabled` 默认值 | 保持现状；不因本决策强制改 false | 顺手改默认值 |
| TC-CFG-03 | PD-08 | 缓存启用且缺 `hosts` | Cache 禁用 + Warn（D55） | 默认 `*` 生效 |
| TC-CFG-04 | PD-08 | 缓存关闭且缺 `hosts` | 允许省略 | 误报错 |
| TC-CFG-05 | PD-08 | 多条规则遮蔽 | 第一条匹配生效 | 后续规则覆盖 |
| TC-YAML-01 | PD-20 | Anchor/Alias/merge key | 按 yaml.v3 行为解析 | 拒绝合法配置 |
| TC-YAML-02 | PD-20 | 未定义或非法 Alias | 解析错误 | 静默忽略 |
| TC-YAML-03 | PD-20 | 重复键、严格小写、null | 拒绝 | 接受 |
| TC-YAML-04 | PD-20 | 文档表述 | merge key 标注为 YAML 1.1 扩展 | 称其为 YAML 1.2 核心 |
| TC-PLAT-01 | PD-18 | 平台支持声明 | 只写实际测试通过的平台（当前 Linux） | 宣称 Windows/类 Unix |
| TC-PLAT-02 | PD-18 | Windows 文件语义 | 未验收则不承诺 | 无测试承诺 |

## 6. RCP 文档断言（批准后执行）

| ID | 决策 | 输入/步骤 | 期望 | 失败判定 |
| --- | --- | --- | --- | --- |
| TC-RCP-02-01 | RCP-02 | requirements §2.1、STATIC-003、CONC-002 | 保留后台刷新为 v1 目标；M0 关闭 | 删除承诺 |
| TC-RCP-03-01 | RCP-03 | STORE-004 | 关闭后清理恢复对象，不复用 | 仍写“恢复为 stale” |
| TC-RCP-05-01 | RCP-05 | CACHE-005、config-reference | 负缓存 Deferred，无 `negative_ttl` 承诺 | 仍承诺显式负缓存 |
| TC-RCP-04-01 | RCP-04 | CONC-001、testing | 拆三条验收，与 D17 一致 | 仍写“只回源一次” |

## 7. Gate 0 退出检查

| ID | 条件 | 证据 |
| --- | --- | --- |
| TC-GATE0-01 | PD-01 完整 Vary 已确认 | 登记册 + 维护者记录 |
| TC-GATE0-02 | PD-09 需求保留、M0 关闭 | RCP-02 批准记录 |
| TC-GATE0-03 | PD-11 方案 a | RCP-03 批准记录 + STORE-004 文本 |
| TC-GATE0-04 | PD-15 已由 D50 解决（固定 scheme token；E-001 信息性） | D50 Accepted（2026-12-11） |
| TC-GATE0-05 | PD-16 CONC-001 修正 | RCP-04 + testing 文本 |
| TC-GATE0-06 | PD-19 Deferred | RCP-05 批准记录 |

Gate 0 通过不等于六项 Accepted；只表示各自阻塞条件已处理。

## 8. 独立只读复审清单

| ID | 检查 |
| --- | --- |
| TC-REV-01 | 所有 `verified` 有测试或证据链接 |
| TC-REV-02 | 没有用例以普通 GET 冒充 304 证据 |
| TC-REV-03 | 日志无 Body/Cookie/Authorization/Signature/完整 query/token |
| TC-REV-04 | 未修改 Accepted ADR 原文；变更走新 ADR |
| TC-REV-05 | 未删除测试或降低安全规则 |
| TC-REV-06 | Gate 0 项未被标为可实施 |
| TC-REV-07 | `./scripts/check-decisions.sh` PASS |
| TC-REV-08 | 测试记录绑定 commit、命令、退出码 |

## 9. 追溯矩阵

| 决策 | 用例 |
| --- | --- |
| PD-01 | TC-C2-VARY-01..08、TC-C2-VARY-14..21、TC-C2-BUDGET-01..05、TC-C2-AE-01、TC-C2-RES-01..02、TC-D6-E2E-01 |
| PD-02 | TC-C1-CE-01..04、TC-D6-E2E-01 |
| PD-03 | TC-C1-AE-01..05、TC-C1-AE-08..15、TC-C1-AE-17..20 |
| PD-04 | TC-C4-304-01..08、TC-D4-REVAL-01..05、TC-D6-E2E-02 |
| PD-05 | TC-C3-CC-03、TC-D1-ADM-01 |
| PD-06A | TC-D1-ADM-03..05 |
| PD-06B | TC-D1-ADM-05..06、TC-D6-E2E-04 |
| PD-07 | TC-CFG-01..02 |
| PD-08 | TC-CFG-03..05 |
| PD-09 | TC-BG-01（M0）；TC-BG-02..05（v1 实现后）；TC-RCP-02-01 |
| PD-14 | TC-COND-01..05 |
| PD-11 | TC-D5-RESTART-01..05、TC-RCP-03-01 |
| PD-12 | TC-C3-CC-01..02、TC-D1-ADM-02 |
| PD-13 | TC-C1-AE-06..07、TC-C1-AE-16（阶段 BYPASS 策略）、TC-X-004 |
| PD-14 | 需补 TC-COND-*：客户端条件请求全旁路 |
| PD-15 | TC-X-001 |
| PD-16 | TC-D3-CONC-01..05、TC-RCP-04-01 |
| PD-17 | TC-C3-DATE-01..04 |
| PD-18 | TC-PLAT-01..02 |
| PD-19 | TC-D1-ADM-07、TC-RCP-05-01 |
| PD-20 | TC-YAML-01..04 |

## 10. 待补用例

- PD-06B 同源 `Location` 若未来实现，需补同源/跨源/URI 规范化用例。
- PROBE 相关用例在 PROBE 纳入版本后再补，当前标 `Deferred`。

## 11. 变更历史

| 日期 | 变更 |
| --- | --- |
| 2026-12-08 | 初版：按最终裁决生成测试案例；全部 `planned` |
| 2026-12-08 | 物化第一批：`TC-C1-AE-01..05` 写入 `cache/acceptencoding_test.go`，可编译的行为红灯 |
| 2026-12-08 | P1.1：登记 `TC-C1-AE-08..16`（wildcard、大小写、OWS、qvalue、未知参数、重复 token、空列表元素、多字段旁路），状态 `written`；Go 测试映射见 §3.1 表；`06..07` 仍属 PD-13 |
| 2026-12-08 | P0.3：登记 `TC-C1-AE-17..18`（OWS 仅 SP/HTAB、token 限 ASCII tchar），状态 `written`；不新增资源限制常量 |
| 2026-12-08 | P3：实现 parser、canonical 与 AE 维度预算早停；登记 `TC-C1-AE-19`；AE-01..05、08..19 转 `implemented`（本地通过，待独立复审） |
| 2026-12-08 | P3 收尾：P6 复审无 High/Medium；维护者批准 P3 `verified`（范围限定）。补 F-102 测试：q 全量 0..1000（AE-20）、q 后缀预算边界、OWS/q 组合、大小写重复、控制字符、全零超精度；AE-01..05、08..20 转 `verified` |
| 2026-12-08 | T2a：新增 `cache/vary.go` 最小 seam（仅声明 + unimplemented 哨兵）；物化 `TC-C2-VARY-14..21`、`TC-C2-BUDGET-01..05`、`TC-C2-RES-01..02`，状态 `written`（行为红灯，实现未开始） |
| 2026-12-08 | T2a 实现：填充 `parseVaryNames`/`variantKeyFor`，移除哨兵；15/15 测试通过（含 race/vet）；状态 `implemented`，待独立复审 |
| 2026-12-08 | T2a 复审修订：M1 拆分为 `variantBudget` + `walkDimensions`（先全量预算、后写 Hash）；M2 登记 `TC-C2-AE-01` → `TestTCC2VariantKeyAcceptEncodingErrors`；R2 为 `TC-C2-VARY-17/18` 补 `*, gzip`、`*, a/b`、`a/b, *`；16/16 测试通过；状态保持 `implemented` |
| 2026-12-08 | T2a 第二轮复审修订：M1a 预算改为加法前检查（`addBudget`，防整数溢出）；M1b 每个字段值/分隔符累加后立即早停；D1 修正 `TC-C2-RES-01/02` 对分配测量的过度表述（分配比例尚未测量）；测试与状态不变 |
| 2026-12-08 | T2a 最终复审：第三轮独立只读复审通过；`TC-C2-VARY-14..21`、`TC-C2-BUDGET-01..05`、`TC-C2-AE-01`、`TC-C2-RES-01..02` 转 `verified`（范围限定：T2a 纯函数与 8 KiB 预算；不关闭 F-103，不启动 T2b） |
