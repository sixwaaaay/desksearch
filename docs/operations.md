# 运行配置与运维

| 环境变量 | 默认值 | 约束 / 用途 |
| --- | --- | --- |
| DATABASE_URL | 无，必填 | PostgreSQL URL，生产验证 TLS 证书 |
| HTTP_ADDR | :8080 | 端口绑定 |
| PUBLIC_URL | http://localhost:8080 | 浏览器实际访问的 origin，不含子路径、查询参数 |
| COOKIE_SECURE | 随 PUBLIC_URL 协议 | 本地 HTTP 为 false，HTTPS 强制 true；冲突时拒绝启动 |
| TAVILY_BASE_URL | https://tavily.ivanli.cc/api/tavily | 固定可信上游，不能带凭据和查询参数 |
| TAVILY_API_KEY | 空 | 通过密钥管理器注入，空时 readyz 为 503 |
| UPSTREAM_PROXY_URL | 空 | 可选可信 HTTP(S)/SOCKS5(H) 出口，仅用于搜索供应商 HTTP；无路径/查询/片段。含凭据时放 Secret |
| UPSTREAM_TIMEOUT | 30s | 1s–2m；包含全部尝试、退避和响应读取；Alpha 整个批量操作共享此预算 |
| UPSTREAM_ATTEMPT_TIMEOUT | 15s | 100ms–2m；单次尝试上限，实际不超过剩余总预算 |
| UPSTREAM_MAX_ATTEMPTS | 3 | 1–5，包含首次请求；设为 1 禁用自动重试 |
| UPSTREAM_RETRY_BASE_DELAY | 250ms | 10ms–2s；指数退避、等幅抖动，退避上限 2s；尊重更长的 Retry-After |
| SHUTDOWN_TIMEOUT | 15s | 1s–1m；超过后强制关闭，按实际平台调大 |
| DB_MAX_CONNS | 20 | 每实例 2–200，结合副本数控制数据库总连接数 |
| SESSION_TTL | 12h | 1m–168h，固定有效期，退出/密码重置会提前失效 |
| LOG_LEVEL | info | debug / info / warn / error |
| LOG_RETENTION_DAYS | 30 | 1–3650，由 cleanup 执行物理清理 |
| ADMIN_EMAIL / ADMIN_PASSWORD | 无 | 仅 bootstrap-admin 使用，密码 12–72 UTF-8 字节 |
| TEST_DATABASE_URL | 空 | 仅测试，随机 schema 的建表/删除权限 |
| LIVE_TAVILY_API_KEY | 空 | 仅可选真实上游验收测试 |

## 进程生命周期

1. `desksearch migrate`：事务执行内嵌 SQL，advisory lock 防止并发迁移；保存并验证 checksum。不要修改已发布迁移，新增编号文件。
2. `desksearch bootstrap-admin`：显式创建账号；若邮箱已存在则失败，不更新密码。创建后从平台配置移除 ADMIN_PASSWORD。
3. `desksearch serve`：检查迁移完整性后监听端口；收到 SIGINT/SIGTERM 停止接受新连接，在 SHUTDOWN_TIMEOUT 内等待活动请求。
4. `desksearch cleanup`：删除过期会话/引用/速率窗口，归档中断日志，清理超出保留期的调用及审计记录。请至少每小时调度一次；不启动后台永久 goroutine。

`GET /healthz` 仅进程存活；`GET /readyz` 检查数据库连通和上游凭据存在。就绪检查**不会请求付费上游，也不保证上游 Key 仍有效**，因此需监控真实请求的 502/503/504。

## 反向代理与部署建议

- 使用 TLS，PUBLIC_URL 与外部域名一致；保留 Origin，不允许代理替用户改写为可信值。
- 目前登录限流基于实际连接 IP，不信任任何 `X-Forwarded-For`。反向代理后多个用户会共享 30 次/小时的登录桶；请在可信边缘再实施账户/客户端 IP 级限流并评估此限制，不要直接信任任意转发头。
- 每用户日额度及分钟限流在所有实例间共享；用户 RPM 与 Key RPM 同时生效。若单分钟边界突发需更平滑控制，可在网关增加 token bucket，但不要移除数据库总量控制。
- 外层代理读超时应大于 UPSTREAM_TIMEOUT + 日志写入预算；`stop_grace_period` 应大于 SHUTDOWN_TIMEOUT。
- 不将 5432 暴露公网；迁移账号可有 DDL 权限，运行账号可收紧为应用表 SELECT/INSERT/UPDATE/DELETE。
- 每日备份并定期恢复演练；目前没有硬删除用户操作，避免破坏审计关联。用户禁用使其所有会话和 Key 失效。
- API Key 和上游 Token 若泄露应立即吊销/轮换；本项目没有将用户提供的真实上游 Token 写入源码、前端或示例文件。

## 观察与排错

JSON HTTP 日志含 request_id、路由模板、状态码及耗时；通过响应 `X-Request-ID` 与 request_logs 关联。数据库错误只记录 request_id，不输出 DSN。日志查询支持 limit/offset，最高 100 条/页、最大 offset 100000。

`upstream_request` 日志使用同一 request_id，记录 operation、attempt、max_attempts、upstream_status（网络失败时为 0）、duration_ms、retrying 和失败时的 error_code。不记录查询文本、待抓取 URL、密钥、原始错误或供应商响应正文。成功恢复时可以看到先失败、后成功的尝试；最终 HTTP 日志和数据库仍只保存一次客户端请求。

仅只读 `/search`、`/extract` 的临时网络错误及 HTTP 408、500、502、503、504、520–524（不含其他状态）可以重试。401/403、402/432、429、参数错误、无效 JSON、超限响应和证书校验错误不重试。522/524 映射为 `504 upstream_timeout`，鉴权、额度及限流分别有独立错误代码。客户端取消立即结束请求及退避，不再联系上游。Retry-After 超出剩余预算时直接返回当前失败，不提前重试。

重试共用一次 DeskSearch 额度预留，不重复扣减客户端日额度或分钟限流；但供应商可能对超时/失败尝试收费，最终 upstream_credits 无法推断这些费用。供应商没有可靠的幂等计费保证，需要避免重复供应商收费时设 UPSTREAM_MAX_ATTEMPTS=1。重试不能修复持续的 CDN 回源或出口线路故障，应结合 upstream_status 和重试耗尽比例监控，而不是仅看最终 HTTP 状态码。

临时失败触发重试前关闭空闲连接，避免一直复用绑定异常 CDN 节点的连接。新建上游直连时重新解析 DNS，并轮换当前解析结果；TCP 地址竞争受 5s 总连接预算约束，250ms 后尝试下一地址，不因 IPv6 黑洞耗尽预算。只改变 TCP 连接目的地址，HTTP Host、TLS SNI 和证书主机名校验仍使用配置域名；不固定 IP、不关闭证书验证。标准 HTTP_PROXY/HTTPS_PROXY/NO_PROXY 行为保留，代理地址交由系统拨号器处理。

`UPSTREAM_PROXY_URL` 显式配置时只覆盖供应商客户端的标准代理选择，不影响 PostgreSQL、健康检查或模型配置；未配置时保留标准代理环境变量语义。仅使用自有/可信的出口，通过 HTTPS 上游保持端到端 TLS。不要在自动重试时静默改用未授权的供应商或第三方出口。若使用已有集群 SOCKS 服务，可以在部署覆盖配置中注入 `socks5h://<service>.<namespace>.svc.cluster.local:<port>`，无需把具体基础设施地址或凭据写入公共模板。

前端显示的 upstream_credits 是供应商返回值，缺失则为 0；当请求中途失败，只能记录已成功子操作返回的 credits，失败子操作是否产生费用取决于供应商。不要直接用该字段做财务结算。

遇到迁移 checksum 不一致，恢复正确版本迁移源码并排查发布产物；不要手工篡改 schema_migrations。升级前备份；回滚应用需保证向后兼容 schema，本版不执行自动降级/删表。
