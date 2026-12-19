# 运行配置与运维

| 环境变量 | 默认值 | 约束 / 用途 |
| --- | --- | --- |
| DATABASE_URL | 无，必填 | PostgreSQL URL，生产验证 TLS 证书 |
| HTTP_ADDR | :8080 | 端口绑定 |
| PUBLIC_URL | http://localhost:8080 | 浏览器实际访问的 origin，不含子路径、查询参数 |
| COOKIE_SECURE | 随 PUBLIC_URL 协议 | 本地 HTTP 为 false，HTTPS 强制 true；冲突时拒绝启动 |
| TAVILY_BASE_URL | https://tavily.ivanli.cc/api/tavily | 固定可信上游，不能带凭据和查询参数 |
| TAVILY_API_KEY | 空 | 通过密钥管理器注入，空时 readyz 为 503 |
| UPSTREAM_TIMEOUT | 30s | 1s–2m；Alpha 整个批量操作共享此预算 |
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

前端显示的 upstream_credits 是供应商返回值，缺失则为 0；当请求中途失败，只能记录已成功子操作返回的 credits，失败子操作是否产生费用取决于供应商。不要直接用该字段做财务结算。

遇到迁移 checksum 不一致，恢复正确版本迁移源码并排查发布产物；不要手工篡改 schema_migrations。升级前备份；回滚应用需保证向后兼容 schema，本版不执行自动降级/删表。
