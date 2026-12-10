# T3b 实施计划：Freshness Lifetime 与 Current Age（纯函数，未编码）

- 日期：2026-12-10
- 状态：`implemented`，独立只读复审完成（`docs/review/t3b-independent-review.md`，无 High/Medium）。
- 前置：T3a 已提交（`4426bb1`），Engine 仍纯透传，无 lookup/store/HIT。
- 范围：仅新增 freshness/age 纯函数与单元测试。不接入 `Engine`、不读写缓存、不生成/修改响应头、不实现 T3c/T5/T6/T7。

## 1. 授权边界（与用户确认项一致）

1. 只实现纯函数和单元测试，不接入 `Engine`。
2. 不读写缓存，不实现 HIT、MISS、存储或重新验证请求。
3. 不修改响应头，不提前实现 T3c。
4. 不改变 PD-01、PD-02、PD-12、PD-15、PD-17 的决策状态。
5. 无法可靠判断的输入 fail-closed，并区分 `undecidable` 与明确不可复用。
6. T3b 只能收窄、不能放宽 T3a 的 `responseDecision`：任何 freshness 结论都必须以 `admission.candidate()` 为前提。
7. 不修改采样器、上游补丁、`engine.go`、`cachecontrol.go` 既有语义。
8. 无生产诊断日志；测试直接断言纯函数输出。

## 2. 权威输入与对齐结论

| 来源 | 结论 |
| --- | --- |
| RFC 9111 §4.2.1 | 首次匹配：`s-maxage`（共享缓存）→ `max-age` → `Expires - Date`（Date 缺失时用接收时间）→ 否则无显式新鲜度。 |
| RFC 9111 §4.2.3 | `apparent_age = max(0, response_time - date_value)`；`corrected_age_value = Age + response_delay`；`corrected_initial_age = max(apparent, corrected)`；`current_age = corrected_initial_age + resident_time`。 |
| RFC 9111 §1.2.2 | delta-seconds 溢出按 `2^31` 或可方便表示的最大正数处理，禁止回绕为负数。 |
| RFC 9111 §5.1 | `Age` 为列表值时 SHOULD 取第一个成员、丢弃后续；值非法或为负数时 SHOULD 忽略该字段，忽略后 §4.2.3 的 `age_value` 按 0 处理。 |
| RFC 9111 §5.3 | 非法 `Expires`（尤其 `"0"`）视为已过期；`max-age`/`s-maxage` 存在时忽略 `Expires`。 |
| RFC 9111 §5.2.2.10 | `s-maxage` 对共享缓存隐含 `proxy-revalidate`。 |
| RFC 9111 §4.2.4 | `no-cache`、`must-revalidate`、`proxy-revalidate`、适用的 `s-maxage` 禁止过期后复用。 |
| D11 | 规则 TTL 只在无显式新鲜度时回退。 |
| D24 / F-049 | `ignore_origin_no_cache` 只忽略 `no-cache`，不得绕过 `private`/`no-store`/`must-revalidate`。 |
| F-036 | 无验证复用 HIT 必须生成 `Age = current_age`；不得复用存储的 Age。T3b 只计算，不发头。 |
| F-037 | 缺失 Date → 接收时间；非法 Date → 待 PD-17；非法 Expires → 过去；Age 多值取首、非法忽略；饱和运算。 |
| F-038 | `s-maxage` 隐含 `proxy-revalidate`；`must-revalidate`/`proxy-revalidate` 过期后不得 stale。 |
| F-042 | `immutable` 只在新鲜期内跳过验证；过期仍需验证。 |

## 3. 规格缺口与确认结果

2026-12-10 维护者确认按下列默认值执行；其中 Age 规则按 §5.3.1 固定，其他五项保持默认：

1. **PD-17 仍未 Accepted。** 计划默认：
   - 缺失 `Date` → 使用 `response_time`（RFC 9111 §4.2.1 / RFC 9110 §6.6.1；F-037 已裁决）；
   - 非法 `Date` / 多个 `Date` → `undecidable`，不自行替换接收时间；
   - “补写 Date 响应头”属于 T3c，不在 T3b。
   若维护者希望 T3b 直接采用 PD-17 推荐值（非法 Date 用接收时间替代），需先明确授权，否则保持 fail-closed。
2. **启发式 freshness 未在任何 ADR 中批准。** 计划默认**禁用启发式**：无显式新鲜度且无规则 TTL → `undecidable/no_explicit_freshness`。包括 `public` 但无显式新鲜度的响应。若维护者希望实现 RFC 9111 §4.2.2 启发式（如 Last-Modified 的 10%），必须另立决策。
3. **多个 `Expires` / 多个 `Date` 的处理未成文。** 计划：
   - 多个 `Expires` 全部解析且完全相等 → 采用；任一非法或值不同 → lifetime=0（已过期，RFC 允许“视为 stale”）；
   - 多个 `Date` → `undecidable`（即使值相同也保守处理）。
4. **`ignore_origin_no_cache` 的接线层未定。** 计划把它作为 T3b 的 `freshnessConfig.IgnoreOriginNoCache`：只清除 `no-cache` 的每次验证要求，不改变 `staleAllowed`，不触碰 `private`/`no-store`/`must-revalidate`。若认为该策略应由 T3d 在调用前处理，可改为 T3d 传入已调整的 admission。
5. **规则 TTL 的解析责任。** T3b 只接收已解析的 `RuleTTL *time.Duration`（规则 `ttl` 或 `defaults.ttl`），不读取 `Rule`/`Config`，避免 T3b 依赖配置层。`nil` 表示无回退；`0` 是合法的“立即过期”。
6. **Age/Date 响应头的写出。** T3b 只返回 `ageSeconds` 与 `dateMissing`；设置 `Age`、补写 `Date` 属于 T3c/T6，不在本轮。

确认结果（2026-12-10）：按上述默认值执行，不再逐项确认；`Age` 规则按 §5.3.1 固定。

## 4. 接口设计（计划）

```go
// freshnessInput 由调用方从同一时钟捕获；T3b 不读取 wall clock。
type freshnessInput struct {
    RequestTime  time.Time // 发起 origin 请求前
    ResponseTime time.Time // 收到响应头时
    Now          time.Time // 决策时刻
}

type freshnessConfig struct {
    RuleTTL             *time.Duration // D11 回退；nil = 无
    IgnoreOriginNoCache bool           // D24；只忽略 no-cache
}

// 零值为 undecidable，未构造完整的决定 fail-closed。
type freshnessState uint8
const (
    freshnessUndecidable freshnessState = iota
    freshnessStale
    freshnessFresh
)

type freshnessSource uint8
const (
    freshnessSourceNone freshnessSource = iota
    freshnessSourceSMaxAge
    freshnessSourceMaxAge
    freshnessSourceExpires
    freshnessSourceRuleTTL
)

type freshnessReason string
// fresh / stale / invalid_input / admission_not_candidate /
// date_invalid / date_multiple / time_anomaly /
// no_explicit_freshness / rule_ttl_invalid

type freshnessDecision struct {
    state  freshnessState
    reason freshnessReason

    lifetime   time.Duration
    currentAge time.Duration
    ageSeconds int64
    source     freshnessSource
    dateMissing bool

    // 复用资格（只收窄，不放宽）
    revalidate   bool // no-cache：每次复用前验证
    staleAllowed bool // 过期后是否允许 stale（must/proxy/s-maxage/no-cache 为 false）
    immutable    bool
}

func evaluateFreshness(
    admission responseDecision,
    resp *http.Response,
    in freshnessInput,
    cfg freshnessConfig,
) freshnessDecision

// 内部纯函数，便于独立测试
func parseResponseDate(h http.Header, responseTime time.Time) (date time.Time, missing bool, ok bool, reason freshnessReason)
func parseAgeSeconds(h http.Header) (seconds int64, present bool, valid bool)
func freshnessLifetime(h http.Header, cc cacheControlPolicy, date time.Time, dateMissing bool, responseTime time.Time, ruleTTL *time.Duration) (lifetime time.Duration, source freshnessSource, ok bool, reason freshnessReason)
func currentAge(h http.Header, in freshnessInput, date time.Time, dateMissing bool) (age time.Duration, ageSeconds int64, ok bool, reason freshnessReason)

// 硬性非放宽契约：即使 d 被伪造为 fresh，admission 不合格也不得复用。
func (d freshnessDecision) usableWithoutValidation(admission responseDecision) bool
func (d freshnessDecision) canServeStale() bool
```

设计约束：

- `evaluateFreshness` 只读 `resp.Header`；不读 `resp.Body`、不关闭、不替换、不修改 Header/Status。
- 不重复解析 Cache-Control：使用 `admission.cacheControl`（T3a 的解析结果），避免两套语义漂移。
- `admission` 按值传入，T3b 不写回。
- `freshnessDecision` 零值与 T3a 一致，fail-closed。
- 不新增依赖；不新增生产日志；不新增预算常量。`2^31` 是 RFC 1.2.2 常量，不是资源预算。

## 5. 算法

### 5.1 前置守卫（顺序固定）

1. `resp == nil`、`in` 任一时间零值 → `undecidable/invalid_input`。
2. `!admission.candidate()` → `undecidable/admission_not_candidate`，不读取响应头。
3. `in.ResponseTime.Before(in.RequestTime)` 或 `in.Now.Before(in.ResponseTime)` → `undecidable/time_anomaly`（防时钟回拨放大新鲜度）。
4. 解析 `Date`：缺失 → `date=ResponseTime`、`dateMissing=true`；非法或存在多个值 → `undecidable/date_invalid|date_multiple`（PD-17 未决）。
5. 解析 `Age`（规则见 §5.3.1）：无 → `age_value=0`；合法单值 → 使用；列表 → 取第一个成员、丢弃后续；第一个成员非法或为负 → 忽略整个 `Age` 字段、`age_value=0`；溢出 → 饱和到 `2^31`。非法 `Age` **不**使 freshness 变为 `undecidable`。
6. 计算 lifetime 与 current age；任一 `ok=false` → `undecidable`。
7. `freshness_lifetime > current_age` → `fresh`，否则 `stale`（严格大于）。

### 5.2 Freshness Lifetime（首次匹配）

1. `cc.SMaxAge != nil` → 使用其 delta-seconds；`source=s-maxage`。
2. 否则 `cc.MaxAge != nil` → 使用其值；`source=max-age`。
3. 否则存在 `Expires`：
   - 全部值非法 → lifetime=0（已过期；`source=expires`）；
   - 多个值不同 → lifetime=0（RFC 允许视为 stale）；
   - 有效 → `max(0, Expires - Date)`；Date 缺失用 `ResponseTime`。
4. 否则 `cfg.RuleTTL != nil` → 使用并向下取整到整秒（负值 → `undecidable/rule_ttl_invalid`）；`source=rule-ttl`。
5. 否则 → `undecidable/no_explicit_freshness`（**不启用启发式**）。

注意：显式新鲜度存在时（包括 `max-age=0` 或非法 `Expires`）**不得**回退到规则 TTL（D11）。

### 5.3 Current Age（RFC 9111 §4.2.3）

```text
apparent_age          = max(0, response_time - date_value)
response_delay        = response_time - request_time
corrected_age_value   = age_value + response_delay
corrected_initial_age = max(apparent_age, corrected_age_value)
resident_time         = now - response_time
current_age           = corrected_initial_age + resident_time
```

- 全部以**整秒**计算并饱和到 `2^31`，避免 `time.Duration` 溢出与负数回绕。
- `date_value`：有效 Date；缺失时用 `response_time`。
- `dateMissing=true` 时 `apparent_age=0`。
- 时间精度：HTTP-date 为秒级；resident 用 `time.Time.Sub` 后向下取整秒。
- `currentAge` 同时输出 `time.Duration` 与 `ageSeconds`（供 T6 生成 Age）。

#### 5.3.1 Age 字段解析（固定规则）

| 输入 | 处理 | 结果 |
| --- | --- | --- |
| 缺失 | 无可用的 `Age` | `age_value=0` |
| 合法单值（如 `Age: 30`） | 使用解析值 | `age_value=30` |
| list-based 多值（一行 `5, 6` 或多行 `Age: 5` / `Age: 6`） | 取第一个成员，丢弃后续 | `age_value=5` |
| 第一个成员非法（如 `abc`、空、`1.5`、`+5`） | SHOULD 忽略整个 `Age` 字段 | `age_value=0` |
| 第一个成员为负数（如 `-5`） | 视为非法，忽略整个 `Age` 字段 | `age_value=0` |
| 数值超出安全范围（> `2^31`） | 饱和处理 | `age_value=2^31` |

- 只有在发生 I/O/输入对象错误（nil、时间倒序、Date 非法等）时才返回 `undecidable`；**非法 `Age` 本身不触发 `undecidable`**。
- 取第一个成员后仍需校验；第一个成员非法时不要继续尝试后续成员。
- 合法但溢出的值饱和后参与后续 `corrected_age_value` 计算，按 §1.2.2 视为“无限旧”。

### 5.4 复用资格

```text
needsValidation = admission.revalidate || cc.NoCache
revalidate      = needsValidation && !cfg.IgnoreOriginNoCache
staleAllowed    = !(needsValidation || cc.MustRevalidate || cc.ProxyRevalidate || cc.SMaxAge != nil)
immutable    = cc.Immutable
```

- `no-cache` 不改变 lifetime，但每次复用都必须验证；`ignore_origin_no_cache` 只清除该要求。
- `must-revalidate`/`proxy-revalidate`/`s-maxage` 过期后 `staleAllowed=false`，即使配置了 Grace（Grace 属后续阶段）。
- `immutable` 不延长 lifetime；过期后仍按 stale 处理。
- `usableWithoutValidation = admission.candidate() && state==fresh && !revalidate`。
- `canServeStale = state==stale && staleAllowed`，但仍需后续 Grace/STALE 策略批准，T3b 不自行授权 stale 服务。

## 6. 与 T3a 的衔接契约（必须测试）

1. `admission.candidate()==false` → T3b 必须 `undecidable`，不得因为响应头有 `max-age` 而变 fresh。
2. `usableWithoutValidation` 再次检查 `admission.candidate()`；伪造的 fresh 决定 + 不合格 admission 必须返回 false。
3. T3b 不修改 `admission`（值传递），不重新解析 Cache-Control，不改变 `admission.revalidate`。
4. T3b 不读取/关闭 Body，不修改请求/响应/Header/Status。
5. T3a 的 `undecidable`/`notAdmissible` 原因不被 T3b 覆盖或“修复”。

## 7. 文件变更清单

实现阶段允许修改：

- 新增 `cache/freshness.go`：类型、`evaluateFreshness`、内部纯函数、饱和运算。
- 新增 `cache/freshness_test.go`、`cache/freshness_age_test.go`：表驱动测试与不变性测试（拆分为两个文件以保持单文件规模）。

明确不改：

- `cache/response_admission.go`、`cache/cachecontrol.go`、`cache/engine.go`、采样器、`patches/`、上游文件。
- 不新增配置字段；`RuleTTL`/`IgnoreOriginNoCache` 由调用方解析后传入。

实现完成后（独立于代码提交）更新：

- `docs/implementation-plan.md`（T3b 小节与就绪度表）
- `docs/testing.md`（新增 §3.16）
- `docs/architecture.md` §7（实现规则、2^31 饱和、禁用启发式、PD-17 状态）
- `docs/README.md`、`cache/README.md`、`docs/review/README.md`
- `docs/review/t3b-independent-review.md`

## 8. 测试矩阵（TDD 先写失败测试）

### 8.1 Freshness Lifetime

| 用例 | 断言 |
| --- | --- |
| `s-maxage` + `max-age` + `Expires` | 取 `s-maxage`，`source=s-maxage` |
| `max-age` + `Expires` | 取 `max-age` |
| 仅 `Expires` + 有效 Date | `Expires - Date` |
| 仅 `Expires` + 缺失 Date | `Expires - ResponseTime` |
| `Expires` 早于/等于 Date | lifetime=0 → stale |
| `Expires: 0` / 非法日期 | lifetime=0 → stale，不回退 RuleTTL |
| 多个相同 `Expires` | 采用 |
| 多个不同 `Expires` | lifetime=0 → stale |
| 无显式新鲜度 + RuleTTL | 使用 RuleTTL |
| 无显式新鲜度 + RuleTTL=0 | lifetime=0 → stale |
| 无显式新鲜度 + RuleTTL 负值 | undecidable |
| 无显式新鲜度 + 无 RuleTTL | undecidable/no_explicit_freshness |
| `max-age=0` + RuleTTL | 不回退，lifetime=0 |
| `max-age` 超大/溢出 | 饱和到 2^31 秒 |
| `s-maxage` 存在 | `staleAllowed=false` |

### 8.2 Current Age

| 用例 | 断言 |
| --- | --- |
| 无 Date/Age | `delay + resident` |
| 有 Date | `max(0, response_time-Date)` 与 Age 取大 |
| Date 在未来 | apparent=0 |
| Age 合法单值 `Age: 30` | `age_value=30`；`corrected_age_value=30+delay` |
| Age 缺失 | `age_value=0` |
| `Age: 5, 6`（一行 list） | `age_value=5`，忽略 6 |
| `Age: 5` + `Age: 6`（多字段行） | `age_value=5`，忽略第二行 |
| 第一个成员非法（`abc`/空/`1.5`/`+5`） | 忽略整个 Age，`age_value=0`，**仍可判 fresh/stale** |
| 第一个成员为负 `Age: -5` | 忽略整个 Age，`age_value=0`，**仍可判 fresh/stale** |
| 第一个非法、第二个合法（`Age: abc, 30`） | 不尝试委补；`age_value=0` |
| Age 溢出（>2^31） | 饱和到 2^31 → 按无限旧参与计算 |
| Now 增加 | current_age 单调增加 |
| 亚秒时间 | 向下取整到秒，边界不受精度影响 |
| Date 非法/多值 | undecidable |
| 时间倒序/零值 | undecidable/time_anomaly 或 invalid_input |

### 8.3 复用资格

| 用例 | 断言 |
| --- | --- |
| fresh + 无指令 | usable=true |
| fresh + `no-cache` | revalidate=true，usable=false |
| fresh + `no-cache` + `IgnoreOriginNoCache` | usable=true，staleAllowed=false |
| stale + `must-revalidate` | staleAllowed=false |
| stale + `proxy-revalidate` | staleAllowed=false |
| stale + `s-maxage` | staleAllowed=false（隐含 proxy-revalidate） |
| stale + `no-cache` | staleAllowed=false |
| fresh + `immutable` | usable=true；lifetime 不被延长 |
| stale + `immutable` | 仍需验证 |
| `public` + 无显式新鲜度 | 不产生 freshness；按 RuleTTL/undecidable |

### 8.4 非放宽与不变性

| 用例 | 断言 |
| --- | --- |
| T3a notAdmissible/undecidable + 新鲜头 | T3b undecidable/admission_not_candidate |
| 伪造 fresh + 非候选 admission | `usableWithoutValidation=false` |
| 响应 Header/Status/Body | 不修改、不读取、不关闭 |
| admission | 调用前后逐字段一致 |
| 决定零值 | `freshnessUndecidable`，所有复用方法为 false |

### 8.5 并发与门禁

- `go test -race ./cache/...`。
- 表驱动测试无共享可变状态；并行子测试只读固定输入。

## 9. 风险

| 风险 | 处理 |
| --- | --- |
| PD-17 未决导致非法 Date 一律 undecidable，可能降低命中率 | 明确记录；PD-17 Accepted 后再放开替代策略；不自行决定 |
| 禁用启发式使“无显式新鲜度且无 RuleTTL”的对象不可 HIT | 通过 RuleTTL 回退（D11）覆盖正常配置；缺少回退时 fail-closed |
| 忽略非法/负数 Age 会让对象显得更“新”（隐含 `age_value=0`） | RFC 9111 §5.1 的 SHOULD ignore；忽略后 §4.2.3 按 0；Date/apparent age 仍生效；**不得**因为非法 Age 把整个 freshness 判为 undecidable；测试覆盖 |
| 时钟回拨/主机时钟不同步 | 使用同一 `time.Time` 来源（含 monotonic）；倒序时间 undecidable |
| 2^31 饱和后的 lifetime/age 比较 | 统一整秒饱和运算；边界测试 |
| `s-maxage` 隐含 proxy-revalidate 影响 stale 策略 | 显式字段与测试；文档写明 |
| `ignore_origin_no_cache` 被误用为绕过安全指令 | 只影响 `no-cache` 验证要求；T3a 已挡 `private`/`no-store`；组合测试 |
| T3b 被错误接线后放宽 T3a | `usableWithoutValidation` 双重检查；T3d 审查门槛 |
| 204/无 Body 响应的 freshness | 与 200 同一计算；不读 Body；T5 另行处理 Body |

## 10. 独立只读审查标准

审查者必须只读，不修改工作区，并逐项确认：

1. **非放宽**：非候选 admission 无法产生 fresh/usable；伪造 fresh 也不能绕过。
2. **优先级**：`s-maxage > max-age > Expires(-Date) > RuleTTL > undecidable`，且显式新鲜度存在时不回退 RuleTTL。
3. **RFC 公式**：apparent/corrected/resident/current age 与 RFC 9111 §4.2.3 一致；fresh 条件为严格大于。
4. **饱和与溢出**：delta-seconds、Age、resident、lifetime 均饱和到 2^31，无负数回绕。
5. **Age 语义**：多值取首、非法忽略、缺失为 0。
6. **Date/Expires**：缺失 Date 用接收时间；非法/多值 Date 为 undecidable；非法 Expires 为过去；多 Expires 规则。
7. **指令语义**：`no-cache`、`must-revalidate`、`proxy-revalidate`、`s-maxage`、`immutable` 对复用资格的影响正确；`public` 不产生新鲜度。
8. **只读性**：不读 Body、不修改 Header/Status/请求/响应、不写回 admission。
9. **无副作用**：无生产日志、无新依赖、无新预算常量、无 Engine/存储接线。
10. **测试质量**：表驱动覆盖上述矩阵；无因错误原因通过的断言；`-race` 通过。
11. **状态保持**：PD-01/02/12/15/17 状态未改；F-103 仍 Open；HIT 仍关闭。
12. **门禁**：`./scripts/verify.sh 2026.12.0`、`-race`、`vet`、覆盖率 >70%、文件规模、补丁边界、decisioncheck。

审查输出 High/Medium/Low；High 必须修复后才能提交。

## 11. 实施记录

1. 先写 `cache/freshness_test.go` / `cache/freshness_age_test.go` 的失败测试（8.1–8.4），确认编译失败。
2. 实现 `cache/freshness.go` 的类型、守卫、lifetime、Age、饱和运算与复用资格。
3. `go test ./cache/...`、`-race`、`vet`、覆盖率均通过（86.4%）。
4. `./scripts/verify.sh 2026.12.0` 通过。
5. 独立只读审查无 High/Medium；Low 已修复/补测/记录。
6. 更新文档；单独提交 T3b，不进入 T3c。

## 12. 完成定义

- 纯函数与测试通过，覆盖率 >70%。
- 完整门禁通过（含 race/vet/补丁边界/文件规模/decisioncheck）。
- 独立审查无 High；Medium 已修复或记录。
- 文档更新，明确未完成项与 PD-17/启发式/多值 Expires 等遗留。
- 不产生 HIT/lookup/store；不修改 `engine.go`；无生产日志。
