# T3d 独立只读复审

- 日期：2026-12-10
- 范围：`cache/engine.go`、`cache/pipeline.go`、`cache/pipeline_test.go`、`cache/pipeline_engine_test.go`、`cache/pipeline_passthrough_test.go`。
- 方式：独立代理只读审查；未修改工作区。审查前实现已通过 `go test`、`-race`、`vet` 与完整 `./scripts/verify.sh 2026.12.0`。
- 结论：**无 High**；三项 Medium（均为测试缺口）已修复；七项 Low 已修复或记录。

## 1. 审查确认

审查者逐项确认：

- 管线顺序为 T2b → T3a → T3b → T3c；每步 fail-closed；T2b 只调用一次；T3b/T3c 在内部对“非候选/不可判定”早退，Engine 侧不跳过。
- 使用 origin 改写前的 ingress 快照 `variantReq`；T2 资格不被重新计算或放宽；bypass 请求不进入变体计算。
- origin error、nil response、`resp+err` 同时非 nil、管线 panic 四种情况下，Engine 均原样返回原始 `resp`/`err`；`resp+err` 时管线不被调用。
- 时间采样位置正确：`RequestTime` 紧邻 origin 调用前（仅 eligible），`ResponseTime` 紧邻 origin 返回后，`Now` 进入 freshness 前；时钟可注入，生产为 `time.Now`，使用 `time.Time` 原值，不转 Unix。
- `cacheCandidate` 只表示存储/再验证候选，不是 HIT 谓词；stale、`must-revalidate`、`no-cache` 保留 T3b 的验证要求，不因候选成立而改为可直接服务。
- 管线只读取 Header/状态/帧字段，不读、不关、不替换 `resp.Body`；响应 `StatusCode`/`Status`/`Proto*`/`Header`/`ContentLength`/`Trailer`/`TransferEncoding`/`Uncompressed`/`Close` 逐项不变。
- 管线结果赋给 `_`：不落盘、不 HIT、不挂状态、不新增生产日志；现有 `cache_request` 决策日志与 sampler 行为不变。
- 决策状态未改；T3a/T3c 对空 Trailer map 的既有差异未被偷偷统一。

## 2. 发现与处置

| 编号 | 级别 | 发现 | 处置 |
| --- | --- | --- | --- |
| M1 | Medium | 测试时钟 `sequenceClock` 在样本耗尽时的行为未固定，额外采样可能被掩盖 | **已修复**：耗尽后饱和到最后一个样本，并用显式 `calls` 计数断言恰好采样 3 次 |
| M2 | Medium | 未证明 `RequestTime` 确实在 origin 调用前采样 | **已补测**：`clockAwareOrigin` 记录进入 origin 时已发生的采样数，断言恰为 1 |
| M3 | Medium | ingress 快照只在实现中存在，未被运行时测试覆盖 | **已补测**：`t3dMutatingOrigin` 原地改写 Method/Host/Header，`TestEngineT3dUsesIngressSnapshot` 断言管线看到原始 ingress |
| L1 | Low | passthrough 等价性未覆盖“含可过滤 hop-by-hop 头但其余可缓存”的响应 | **已补测**：新增 `filterable hop-by-hop headers` 用例（`Connection`/`Keep-Alive`/`Age`/`Content-Length`） |
| L2 | Low | 仅在断言前检查 Body 未读，未证明断言后内容仍完整可读 | **已补测**：passthrough 用例在字段断言后 `io.ReadAll` 并比对原文 |
| L3 | Low | 零值时间输入未单独覆盖 | **已补测**：`TestEvaluateResponsePipelineZeroTimes`（variant/admission 仍计算，freshness `undecidable`，无候选） |
| L4 | Low | nil response 与 spy 的组合未覆盖 | **已补测**：`TestEngineT3dNilResponseSkipsPipeline`（采样 1 次，管线不调用） |
| L5 | Low | 日志测试可能受外部 `TUNNEL_CACHE_SAMPLE` 影响，非 hermetic | **已修复**：`t.Setenv("TUNNEL_CACHE_SAMPLE", "")` |
| L6 | Low | 逐字段比较遗漏 `resp.Request` | **已修复**：`responseRecord` 记录并比较 `resp.Request` 指针 |
| L7 | Low | `pipeline_engine_test.go` 接近/超过 600 行测试文件阈值 | **已修复**：passthrough 用例拆到 `cache/pipeline_passthrough_test.go` |

## 3. 复审后验证

| 检查 | 结果 |
| --- | --- |
| `go test ./cache/...` | 通过 |
| `go test -race ./cache/...` | 通过 |
| `go vet ./cache/...` | 通过 |
| `go test -cover ./cache/...` | 86.9% |
| `./scripts/verify.sh 2026.12.0` | 通过（文件规模仅既有 2 项 warning；组装、补丁边界、build、上游相关包测试、race、vet、二进制） |
| `./scripts/check-decisions.sh` | 通过 |
| `git diff --check` | 通过 |
| 生产日志敏感字段 | 未新增日志 |

## 4. 遗留（非 T3d 范围）

- 仍未实现 T4 存储、T5 MISS、T6 HIT/singleflight、T7 再验证；`Engine.RoundTrip` 不 lookup/store，HIT 仍关闭。
- PD-01、PD-02、PD-12、PD-15、PD-17 状态未改；PD-15 的 `X-Forwarded-Proto` 信任边界（U7/AR-14）未解决前不得开放缓存查找。
- T3a（非 nil 空 Trailer map 视为 present）与 T3c（`len>0` 才算条目）的差异保持现状；正常流水线由 T3a 的更保守规则决定，需另行决策统一，不静默修改 T3a。
- 启发式 freshness 仍禁用；非法/多值 `Date` 仍 `undecidable`（PD-17）。
