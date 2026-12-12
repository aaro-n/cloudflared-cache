# T5 测试矩阵（单请求 MISS 写入，已冻结，D53）

- 状态：**已冻结（2026-12-12，D53）；已执行并通过并验收（2026-12-12）。**
- 范围：T5 单请求 MISS 写路径与响应接入。**不含** HIT/lookup、singleflight、304、stale、失效、Range、Admin、指标。
- 设计基线：`cf55a72` + D50/D51/D52；上游 `2026.12.0` / commit `735442ba3f83806cb7e9c350d94b1b3904de1638` / Go `1.27.4`。

## 1. 测试用例

| ID | 领域 | 场景 | 预期结果 | 优先级 |
| --- | --- | --- | --- | --- |
| T5-001 | Write | GET MISS，完整 200 响应 | 客户端收到完整 Body；EOF 后对象已提交；重启可恢复索引 | P0 |
| T5-002 | Write | 空 Body 200（`Content-Length: 0`） | 提交空对象；BodyLength=0；SHA-256 为空输入 | P0 |
| T5-003 | Write | 首次请求仍流式 | 客户端在 origin 未读完前即可读取；无 `io.ReadAll`、无二次读取 | P0 |
| T5-004 | Abort | 客户端 Close 早于 EOF | 不提交；临时文件删除；无索引/无 Body 残留 | P0 |
| T5-005 | Abort | origin Body 读错误 | 不提交；错误原样返回客户端；无半成品 | P0 |
| T5-006 | Abort | 写入长度与 `Content-Length` 不符 | 不提交；已发布文件回滚；客户端仍收完整错误/短读语义 | P0 |
| T5-007 | Limit | Body 超过 `max_object_size` | 不缓存；临时文件删除；客户端响应完整转发 | P0 |
| T5-008 | Isolation | 临时文件写失败（盘满/IO 错误） | 缓存放弃；客户端响应逐字节完整；Store 按 T4e 记录不可写 | P0 |
| T5-009 | Capacity | `max_size` 不足 | 不写；无对象；读取不受影响 | P0 |
| T5-010 | Capacity | `MinFreeBytes` 低于阈值 | 不写；无对象；读取不受影响 | P0 |
| T5-011 | Lease | 同 Key 已有写租约 | 第二个写者不缓存，原样回源；不阻塞客户端 | P0 |
| T5-012 | Trailer | HTTP/2 pending trailer 在 EOF 出现 | 不提交；已发布文件回滚 | P0 |
| T5-013 | Trailer | HTTP/2 无 trailer | 正常提交 | P0 |
| T5-014 | Method | HEAD | 不写；响应原样 | P0 |
| T5-015 | Method | 204 | 不写，且不创建空 Body 对象；响应原样（D53） | P1 |
| T5-016 | Representation | 缺省/空 AE（Transport 透明解压） | 不进入写路径；BYPASS | P0 |
| T5-017 | Representation | 非 AE Vary / `Vary: *` / 非法 Vary | 不进入写路径；BYPASS | P0 |
| T5-018 | Representation | 显式可解析 AE | 进入写路径；variant 身份与 T2b/T4a 一致 | P0 |
| T5-019 | Generation | 提交前并发 invalidate/evict 推进 fence | 提交回滚，不覆盖新 generation | P0 |
| T5-020 | Close | Store 关闭中开始写 | 写路径不启动或中止；响应原样 | P0 |
| T5-021 | Durability | `none` 不 fsync；`meta`/`full` fsync Body+metadata+目录 | 与 D52/D53 映射一致 | P0 |
| T5-022 | Passthrough | 缓存启用但响应不可存储 | 请求/响应/Header/StatusCode/Body/错误与未启用时逐字段一致；无写盘 | P0 |
| T5-023 | Scope | 无 HIT/lookup/singleflight | 请求路径不调用 `openObject`；无 HIT 符号接入 | P0 |
| T5-024 | Concurrency | 并发不同 Key MISS | 各自写入，无数据竞争（`-race`） | P0 |
| T5-025 | Restart | 提交后重启 | 对象可被 T4 recover 恢复；无半成品 | P0 |
| T5-026 | Scope | metadata 隐私 | 持久化内容不含 URL/query/Cookie/Authorization/原始 AE | P0 |

## 2. 验收条件对应（D53）

| 验收条件 | 测试 |
| --- | --- |
| 缓存写失败不影响客户端响应 | T5-004、T5-005、T5-007、T5-008、T5-009、T5-010、T5-020、T5-022 |
| 只有完整读到 EOF 才提交 | T5-004、T5-005、T5-006、T5-012 |
| 不提前提交（长度+Trailer 校验后） | T5-006、T5-012、T5-013 |
| 不改变响应语义 | T5-003、T5-016、T5-017、T5-022、T5-026 |
| 不开放 HIT/MISS | T5-023 |
| 不增加缓存读取路径 | T5-023 |
| HEAD/204 不写 | T5-014、T5-015 |
| durability 映射 | T5-021 |

## 3. 覆盖映射

| 子阶段 | 主要测试 |
| --- | --- |
| T5 单请求 MISS 写入 | T5-001..026（实现于 `cache/t5_test.go`、`cache/t5_edge_test.go`） |

## 4. 验收命令

```sh
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct ./scripts/assemble.sh 2026.12.0
cd .build/2026.12.0
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -race -count=1 ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go vet ./cache/...
GOTOOLCHAIN=go1.27.4 GOSUMDB=sum.golang.org GOPROXY=https://goproxy.cn,direct go test -count=1 -cover ./cache/...
```

外加 `./scripts/verify.sh 2026.12.0`、`./scripts/check-decisions.sh`、`go run ./scripts/filesize/main.go`、`git diff --check`。
