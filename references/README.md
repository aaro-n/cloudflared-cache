# 参考项目源码

本目录存放只读的第三方参考源码，用于架构审查与实现对照。**不是本项目的依赖**，不参与构建，不进入 `go.mod`。

## 使用约束

- **只读**：不得修改本目录下的第三方源码；所有项目代码改动都在仓库其他目录进行。
- **浅克隆**：只保留最新提交，不下载历史（`git clone --depth 1`）。
- **不提交**：第三方源码由 `.gitignore` 排除，仅本 README 入库。
- **不作为权威**：参考实现只提供工程实践；行为正确性以 RFC 为准，cloudflared 侧行为以锁定版本实测为准。
- **版本固定**：cloudflared 对照始终使用 `upstream.lock` 锁定的版本，不跟随参考仓库的最新提交。

## 当前清单

同步时间：2026-12-06。分支均为 `master`，均为浅克隆（深度 1）。

| 项目 | 官方仓库 | 提交 | 提交日期 | 研究重点 |
| --- | --- | --- | --- | --- |
| Nginx | <https://github.com/nginx/nginx.git> | `e76b6746c92d8b1167f361977032d123f8f92393` | 2026-11-27 | 反向代理、缓存、`Vary`、响应头、配置继承、gzip |
| Varnish Cache | <https://github.com/varnishcache/varnish-cache.git> | `0038dd19804fd92cd8bd4bfe92e5a515a57d5e8e` | 2026-02-16 | 缓存状态机、准入、请求合并、Grace |
| Caddy | <https://github.com/caddyserver/caddy.git> | `23ef0d17ecbf79da414e48e2918886d4d1356d34` | 2026-12-02 | Go HTTP 中间件、模块化、代理接入 |
| Souin | <https://github.com/darkweak/souin.git> | `723b259feecebe7725702114105e93403a1d3caa` | 2026-12-03 | Go HTTP 缓存实现（RFC 9111 / RFC 9211）参照 |

## 初始化或更新

首次拉取（浅克隆，仅最新版）：

```sh
git clone --depth 1 https://github.com/nginx/nginx.git
git clone --depth 1 https://github.com/varnishcache/varnish-cache.git
git clone --depth 1 https://github.com/caddyserver/caddy.git
git clone --depth 1 https://github.com/darkweak/souin.git
```

更新到远端最新提交且继续保持浅克隆：

```sh
for dir in nginx varnish-cache caddy souin; do
    git -C "$dir" fetch --depth 1 origin master
    git -C "$dir" reset --hard FETCH_HEAD
done
```

更新后请同步本文档「当前清单」中的提交与日期。

## 按模块查阅

| 项目模块 | 第一参考 |
| --- | --- |
| Engine / 缓存状态机 | Varnish、Souin |
| Cache-Control / Vary | Nginx、Varnish、Souin |
| Transport / 代理接入 | Caddy、Nginx |
| Store / 文件存储 | Nginx |
| FlightGroup / 请求合并 | Varnish、Go `x/sync` |
| ConfigLayer | Nginx、Caddy |
| HTTP Body 处理 | Go 标准库、Caddy |
