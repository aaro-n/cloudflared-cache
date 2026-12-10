# T3d 实施计划：Engine 响应管线接线（纯 passthrough）

- 日期：2026-12-10
- 状态：`implemented`，独立只读复审完成（`docs/review/t3d-independent-review.md`，无 High，Medium/Low 已处理）。
- 前置：T2（`3bea108`）、T2b（`d17fee2`）、T3a（`4426bb1`）、T3b（`df44db5`）、T3c（`208bab3`）均已提交。
- 范围：把 T2/T2b/T3a/T3b/T3c 串联进 `Engine.roundTrip`，形成内部候选结果；仍为纯 passthrough。不实现存储、HIT/MISS、singleflight、再验证。

## 1. 授权边界

1. 只修改 `Engine` 响应侧接线；不修改 T2/T2b/T3a/T3b/T3c 的判定语义。
2. 不读写磁盘、不创建缓存目录、不产生 HIT/MISS、不实现 singleflight/304/stale。
3. 不读取、不消费、不关闭、不替换 `resp.Body`。
4. 不修改 `resp.Header`、`StatusCode`、`Status`、`Proto*`、`ContentLength`、`Trailer`、`TransferEncoding`、`Uncompressed`、`Close` 或请求对象。
5. 不新增生产日志；不改变 sampler 统计语义。
6. 不改变 PD-01、PD-02、PD-12、PD-15、PD-17 的状态；不开放 HIT。
7. 不修改上游补丁、采样器、`response_admission.go`、`freshness.go`、`response_headers.go`、`response_snapshot.go`。
8. 缓存内部异常必须 fail-open：返回原始 `resp`/`err`，不得因管线失败改变代理行为。

## 2. 当前基线

`Engine.roundTrip` 在 enabled 时：

1. `evaluateRequest` 得到 T2 `requestDecision`；
2. 记录现有 `cache_request` 决策日志（`result=bypass`、eligible 时 `reason=cache_not_implemented`）；
3. 为 eligible 请求复制 ingress `*http.Request`（含 Header clone），因为 cloudflared origin 会原地改写 URL/Host；
4. 调用 `origin.RoundTrip(req)`；
5. 若 `err == nil && resp != nil && variantReq != nil`，调用 `safeEvaluateResponseVariant`，结果丢弃。

T3d 保持 1–4 不变，把第 5 步扩展为完整响应管线；请求日志与 sampler 行为不变。

## 3. 响应管线接口（计划）

```go
// responsePipeline is the internal candidate result. It is computed and
// discarded in T3d; it never causes storage or a HIT.
type responsePipeline struct {
    variant       variantDecision
    admission     responseDecision
    freshness     freshnessDecision
    snapshot      responseSnapshot
    internalError bool
}

// cacheCandidate reports whether the response passed the internal snapshot
// candidate decision. It does NOT mean "serve now" and must never be used as a
// HIT predicate: stale, must-revalidate and no-cache results remain candidates
// only in the storage/revalidation sense, and T3b's flags are preserved.
func (p responsePipeline) cacheCandidate() bool

// Internal seams. They are unexported and are not public configuration.
type clockFunc func() time.Time
type pipelineFunc func(
    req *http.Request,
    decision requestDecision,
    resp *http.Response,
    in freshnessInput,
    admissionCfg responseAdmissionConfig,
    freshnessCfg freshnessConfig,
) responsePipeline

func evaluateResponsePipeline(
    req *http.Request,        // ingress snapshot, never the origin-mutated request
    decision requestDecision, // T2 result, used as-is
    resp *http.Response,
    in freshnessInput,
    admissionCfg responseAdmissionConfig,
    freshnessCfg freshnessConfig,
) responsePipeline

// safeResponsePipeline converts any cache-internal panic into internalError.
func safeResponsePipeline(fn func() responsePipeline) responsePipeline

// freshnessConfigFor resolves D11/D24 inputs from the matched rule/defaults.
func freshnessConfigFor(decision requestDecision, defaults Freshness) freshnessConfig
```

`evaluateResponsePipeline` 的顺序：

1. `req == nil || resp == nil || !decision.eligible` → 零值结果（fail-closed；bypass 不进入 variant 计算）。
2. `variant := evaluateResponseVariant(req, decision, resp)`（T2b；不重复计算 AE）。
3. `admission := evaluateResponseAdmission(req, decision, resp, admissionCfg)`（T3a）。
4. `freshness := evaluateFreshness(admission, resp, in, freshnessCfg)`（T3b）。
5. `snapshot := buildResponseSnapshot(admission, freshness, resp)`（T3c）。
6. 返回四项结果。

说明：

- 第 3–5 步无条件调用；每个函数内部已对“非候选/undecidable”做 fail-closed，不在 Engine 侧跳过，避免漏掉某一步的守卫。
- `req` 必须是 ingress 快照；T2b 的 Vary 维度与 T3a 的 HEAD 判断都基于收到的请求，而不是 origin 改写后的请求。
- T3a/T3b/T3c 只读 Header/状态/帧字段，不读 Body。
- `cacheCandidate` 要求：`variant.usableKey()`、`admission.candidate()`、`freshness.state != freshnessUndecidable`、`snapshot.ready()`、`!internalError`。stale/no-cache 仍可为 true（供后续 T5/T7），不代表当前可 HIT。

## 4. Engine 接线（计划）

```go
func (e *Engine) roundTrip(req *http.Request, origin Origin) (*http.Response, error) {
    if !e.cfg.Enabled {
        return origin.RoundTrip(req)
    }

    decision := e.evaluateRequest(req)
    // ... existing decision log unchanged ...
    // ... existing ingress snapshot (variantReq) unchanged ...

    var requestTime time.Time
    if variantReq != nil {
        requestTime = e.nowTime() // immediately before origin.RoundTrip
    }
    resp, err := origin.RoundTrip(req)
    if err == nil && resp != nil && variantReq != nil {
        responseTime := e.nowTime() // immediately after origin returns
        now := e.nowTime()           // at freshness evaluation
        _ = safeResponsePipeline(func() responsePipeline {
            return e.evaluatePipeline(
                variantReq,
                decision,
                resp,
                freshnessInput{RequestTime: requestTime, ResponseTime: responseTime, Now: now},
                responseAdmissionConfig{MaxObjectSize: e.cfg.MaxObjectSize},
                freshnessConfigFor(decision, e.cfg.Defaults),
            )
        })
    }
    return resp, err
}
```

- 时间：`RequestTime` 仅对 eligible 请求、紧邻 origin 调用前采样；`ResponseTime` 紧邻 origin 返回后；`Now` 在进入 freshness 计算前。三者均使用 `time.Time` 原值（保留 monotonic reading），不转换为 Unix 时间戳。
- 时钟注入：`Engine.now clockFunc`，生产环境 `New` 设为 `time.Now`；测试可设为固定序列。`Engine.nowTime()` 在 nil 时回退到 `time.Now`，避免直接构造的测试 Engine 空指针。
- 管线注入：`Engine.pipeline pipelineFunc`，`New` 设为 `evaluateResponsePipeline`；测试可替换为 spy 捕获 `freshnessInput`，或注入 panic 验证 fail-open。`Engine.evaluatePipeline()` 在 nil 时回退到纯函数。
- 两种注入都不扩展公开配置，不改变生产行为。
- 只在 `err == nil && resp != nil && variantReq != nil` 时运行管线；origin 错误、nil response、both non-nil 都直接返回。
- 管线结果赋给 `_`，不落盘、不记日志、不挂到请求/响应对象上。
- 删除原独立的 `safeEvaluateResponseVariant` 调用；T2b 只在管线内调用一次。`safeEvaluateResponseVariant` 仍保留供直接测试/后续使用。
- `freshnessConfigFor`：
  - `RuleTTL`：匹配规则的 `TTL` 非 nil 则用其值，否则用 `defaults.TTL`；
  - `IgnoreOriginNoCache`：取匹配规则的字段；
  - 不使用 Grace/Keep（属于后续阶段）。
- `admissionCfg.MaxObjectSize` 取 `e.cfg.MaxObjectSize`（配置校验已保证 >0）。

## 5. Fail-open 与不变性

- `safeResponsePipeline` 使用 `defer recover()`；任何 panic 转为 `responsePipeline{internalError: true}`，Engine 忽略该结果。
- Engine 级 fail-open 通过把 `Engine.pipeline` 替换为 panic 闭包测试；即使管线 panic，原始 `resp`/`err` 仍原样返回。
- 不 recover origin 的 panic/错误；origin 行为保持原样。
- 管线函数不修改任何输入；Engine 不包装/替换 Body，不关闭 Body，不设置 `Age`/`X-Cache`/`Cache-Status`。
- 无论管线结果是 ready、notAdmissible 还是 undecidable，`resp` 与 `err` 原样返回。
- 请求对象不被改写；`variantReq` 只用于读取。

## 6. 观测与决策状态

- 不新增生产日志、指标或事件；现有 `cache_request` 决策日志字段与值保持不变（eligible 仍为 `reason=cache_not_implemented`）。
- 不改变 `sampler` 的调用点、统计字段或 `attachSampler` 行为；cache enabled 时 sampler 仍不挂载。
- 不改变 PD-01/02/12/15/17 状态；T3d 只是接线，不构成任何决策 Accepted 的证据。
- T3a/T3c 对空 Trailer map 的差异保持现状：T3a 更保守，正常流水线不会放宽；T3d 不统一两者。

## 7. 文件变更清单

实现阶段允许修改：

- `cache/engine.go`：新增 `now clockFunc` 与 `pipeline pipelineFunc` 内部字段、`nowTime`/`evaluatePipeline` 回退方法；接入管线、按固定位置采样时间、移除独立 T2b 调用。
- 新增 `cache/pipeline.go`：`responsePipeline`、`evaluateResponsePipeline`、`safeResponsePipeline`、`freshnessConfigFor`、`cacheCandidate`。
- 新增 `cache/pipeline_test.go`：纯管线测试。
- `cache/engine_test.go`：passthrough 等价性、错误、Body、日志、无写入测试。

明确不改：

- `cache/response_admission.go`、`cache/freshness.go`、`cache/response_headers.go`、`cache/response_snapshot.go`、`cache/variant_runtime.go`、`cache/policy.go`、采样器、`patches/`、上游文件。
- 不新增配置字段、依赖或预算常量。

实现完成后更新：

- `docs/review/t3d-implementation-plan.md`（结果/复审）
- `docs/review/t3d-independent-review.md`
- `docs/implementation-plan.md`（T3d 小节、就绪度表）
- `docs/testing.md`（§3.18）
- `docs/architecture.md` §3/§6.2/§7（Engine 管线顺序与 passthrough 契约）
- `docs/README.md`、`cache/README.md`、`docs/review/README.md`

## 8. 测试矩阵

### 8.1 纯管线组合

| 用例 | 断言 |
| --- | --- |
| 200 + `Date` + `max-age=60` + `Vary: Accept-Language` + 有效帧 | variant computed；admission candidate；freshness fresh；snapshot ready；`cacheCandidate=true` |
| `Set-Cookie` | admission notAdmissible；snapshot not ready；`cacheCandidate=false` |
| `Content-Encoding: gzip` | admission undecidable；freshness/snapshot 不可用；`cacheCandidate=false` |
| `Vary: *` | variant 不计算；admission notAdmissible；`cacheCandidate=false` |
| `max-age=0` | snapshot ready，freshness stale；`cacheCandidate=true`（供后续再验证） |
| `no-cache` + `max-age=60` | snapshot ready；`freshness.revalidate=true`；`cacheCandidate=true` |
| 非 eligible decision | 零值结果；不计算 variant；`cacheCandidate=false` |
| `resp == nil` / 时间零值 | 零值结果；`cacheCandidate=false` |
| Body tracking | 管线不读/不关 Body；响应不变 |

### 8.2 Fail-open

| 用例 | 断言 |
| --- | --- |
| `safeResponsePipeline` 闭包 panic | 返回 `internalError=true`；`cacheCandidate=false`；不向外 panic |
| 正常闭包 | 原样返回结果 |
| 管线内部输入导致 panic（如有） | Engine 仍返回原始 resp/err |

### 8.3 Engine passthrough 等价性（核心）

对每个场景比较“引擎返回的响应”与 origin 返回的同一个 `*http.Response`：

| 场景 | 断言 |
| --- | --- |
| 普通 200 + 多字段 Header + tracking Body | `got == originResp`；字段逐项不变；Body 未被读/关；调用者读取后内容正确 |
| 204 / 空 Body | 同上；`ContentLength=0`；无 CL/TE 变更 |
| `Set-Cookie` / `Vary: *` / CE / Trailer | 响应逐字段不变；origin 只调用一次 |
| origin 返回 error | 返回同一 error、同一 resp（若有）；不 panic |
| origin 返回 resp + error | 两者原样返回；管线未被调用；Body 未被消费 |
| origin 返回 nil resp + nil err | 原样返回 nil,nil；不 panic |
| 非 eligible 请求（Authorization） | origin 只调用一次；响应不变 |
| 连续两次相同请求 | origin 调用两次（无 HIT） |
| enabled + 配置了 DiskPath | 请求后 DiskPath 仍不存在（无写入） |

字段比较清单：`StatusCode`、`Status`、`Proto`、`ProtoMajor`、`ProtoMinor`、`Header`（DeepEqual）、`Body` 指针、`ContentLength`、`TransferEncoding`、`Trailer`、`Uncompressed`、`Close`。

### 8.4 日志与 sampler

| 用例 | 断言 |
| --- | --- |
| enabled eligible 请求 | 仅现有 `cache_request` 记录；无 `cache_response`/`snapshot`/`freshness`/`admission` 新事件 |
| enabled bypass 请求 | reason 仍为 T2 的原因；无新增字段 |
| disabled 请求 | 无日志（沿用现有测试） |
| cache enabled | sampler 仍不挂载（沿用 `attachSampler` 测试） |

### 8.5 配置解析

| 用例 | 断言 |
| --- | --- |
| 规则 TTL 非 nil | 使用规则 TTL |
| 规则 TTL nil | 使用 `defaults.TTL` |
| `IgnoreOriginNoCache` | 原样传入 freshnessConfig |
| 无匹配规则/非 eligible | 不调用管线 |

### 8.6 并发

- 50 个并发请求（相同或不同 URL）调用 enabled Engine；origin 计数正确；无共享可变状态；`-race` 通过。

### 8.7 时间采样

使用固定时钟替身 `Engine.now`：

| 用例 | 断言 |
| --- | --- |
| eligible 200 成功 | 依次采样 `t0`（RequestTime）、`t0+2s`（ResponseTime）、`t0+10s`（Now）；pipeline spy 捕获的 `freshnessInput` 精确等于这三个 `time.Time` 原值 |
| 时钟调用次数 | 仅 3 次；不因日志或快照重复采样 |
| origin error | 只采样 RequestTime；pipeline 不被调用 |
| ineligible 请求 | 不采样时间；pipeline 不被调用 |
| 单调时钟语义 | 使用 `time.Time` 原值，不转 Unix；`Now` 不早于 `ResponseTime`，`ResponseTime` 不早于 `RequestTime` |

### 8.8 候选语义（不是 HIT 谓词）

| 用例 | 断言 |
| --- | --- |
| fresh + 无指令 | `cacheCandidate=true`，`freshness.state=fresh` |
| fresh + `no-cache` | `cacheCandidate=true`，`freshness.revalidate=true`（复用前仍需验证） |
| stale + `must-revalidate` | `cacheCandidate=true`，`freshness.state=stale`，`staleAllowed=false` |
| stale + 普通 max-age=0 | `cacheCandidate=true`，`staleAllowed=true`（仅供后续 stale 策略） |
| freshness undecidable / Set-Cookie / CE / 非候选 | `cacheCandidate=false` |
| 任意候选 | 不得被解释为“可立即 HIT”；测试名称/注释明确 storage candidate 语义 |

## 9. 风险

| 风险 | 处理 |
| --- | --- |
| 管线 panic 影响代理 | `safeResponsePipeline` recover；Engine 返回原 resp/err |
| 管线读取/关闭 Body | 纯函数只读 Header/帧字段；tracking Body 测试 |
| Engine 修改响应头/状态 | 不设置任何头；字段逐项比较 |
| 非 eligible 请求进入 T2b | Engine 只在 `variantReq != nil` 时运行管线 |
| origin 错误/nil 响应 | 提前返回，不调用管线 |
| 时间倒序/时钟问题 | `Engine.now` 注入；生产 `time.Now`、测试固定序列；保留 `time.Time` 原值；T3b 对异常返回 undecidable，不影响 passthrough |
| RuleTTL 解析错误 | 使用已解析的 `Rule.TTL`/`Defaults.TTL`；不重新解析字符串 |
| 新增日志/指标 | 不新增；仅沿用现有 `cache_request` |
| 误以为已有 HIT | 连续请求仍回源；日志仍 `cache_not_implemented` |
| T3a/T3c Trailer 语义差异 | 保持现状；T3d 不统一，不放宽 |
| 并发/竞态 | 管线无共享状态；并发测试 + race 门禁 |

## 10. 独立只读审查标准

审查者必须只读，并逐项确认：

1. **调用顺序**：T2b → T3a → T3b → T3c；每步使用正确输入；T2b 只调用一次。
2. **ingress 快照**：使用 origin 改写前的请求；不重新计算/放宽 T2 资格。
3. **异常**：origin error、nil resp、resp+err、管线 panic 均安全返回原值；resp+err 时管线不得被调用。
4. **时间采样**：`RequestTime` 在 origin 前、`ResponseTime` 在 origin 后、`Now` 在 freshness 前；固定时钟测试精确断言；保留 `time.Time` 原值。
5. **候选语义**：`cacheCandidate` 只表示存储候选，不是 HIT；stale/no-cache 必须保留 T3b 的验证要求。
6. **Body**：不读、不关、不替换；响应字段逐项不变。
7. **候选结果**：不落盘、不 HIT、不挂状态；`cacheCandidate` 只读且语义正确。
8. **日志/sampler**：无新日志/指标；现有决策日志与 sampler 行为不变。
9. **配置**：RuleTTL/IgnoreOriginNoCache 解析正确；不读未批准字段。
10. **决策状态**：PD 状态未改；HIT 仍关闭；T3a/T3c Trailer 差异未偷偷修改。
11. **测试质量**：passthrough 等价性逐字段、错误矩阵、时间采样、候选语义、无写入、日志、并发；无因错误原因通过的断言。
12. **门禁**：`./scripts/verify.sh 2026.12.0`、`-race`、`vet`、覆盖率 >70%、文件规模、补丁边界、decisioncheck。

## 11. 实施记录

按 TDD 完成，实际落地：

1. 新增 `cache/pipeline.go`：`responsePipeline`、`cacheCandidate`、`evaluateResponsePipeline`、`safeResponsePipeline`、`freshnessConfigFor`、`clockFunc`/`pipelineFunc` 内部 seam。
2. 修改 `cache/engine.go`：新增 `now`/`pipeline` 内部字段与 `nowTime`/`evaluatePipeline` nil 回退；`RoundTrip` 按“eligible → RequestTime → origin → ResponseTime/Now → 管线 → 丢弃结果”接线；删除原独立 T2b 调用（T2b 只在管线内调用一次）。
3. 新增 `cache/pipeline_test.go`（纯管线组合/拒绝/候选语义/非法输入/零值时间/panic/freshnessConfigFor）、`cache/pipeline_engine_test.go`（时间采样、origin 错误/nil 响应、panic fail-open、resp+err、ingress 快照、无写入、无 HIT、无新日志、并发）、`cache/pipeline_passthrough_test.go`（逐字段 passthrough 等价性）。
4. 测试在 `.build/2026.12.0` 内通过 `go test`、`-race`、`vet`；覆盖率 86.9%。
5. 完整 `./scripts/verify.sh 2026.12.0` 通过；`check-decisions.sh`、`git diff --check` 通过；文件规模仅既有 2 项 warning。
6. 独立只读复审无 High；3 项 Medium（测试时钟饱和、采样位置、ingress 快照覆盖）与 7 项 Low 均已修复/记录，见 `docs/review/t3d-independent-review.md`。
7. 文档同步后单独提交 T3d；未进入 T4/T5。

## 12. 完成定义

- 管线与 Engine 测试通过，覆盖率 >70%（实际 86.9%）。
- 完整门禁通过。
- 独立审查无 High；Medium/Low 已修复或记录。
- 文档更新，明确未完成项（存储/HIT/MISS/304/singleflight）与遗留决策。
- enabled 引擎对每类响应均与原始 passthrough 行为一致；无缓存写入、无 HIT、无 Body 消费。
