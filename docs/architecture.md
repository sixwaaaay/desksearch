# 架构与工程约束

```text
cmd/desksearch          进程启动、显式管理命令、退出信号
internal/config        环境变量解析与启动校验
internal/httpapi       HTTP 中间件、用户后台、独立协议适配
internal/search        搜索领域类型、Provider 接口、Tavily HTTP 适配
internal/store         PostgreSQL 持久化、事务、迁移
internal/testutil      测试独立 schema，非运行依赖
web/src/lib            前端类型和 HTTP 客户端
web/src/components     登录及展示组件
web/src/features       搜索实验室、接入文档、管理表单
web/embed.go           构建后资源嵌入和静态服务
```

HTTP 适配器只做协议转换；所有搜索共享 Provider，实现可替换上游而不改变用户/额度体系。用户管理和用量是数据库职责，前端仅通过 HTTP 操作。没有 Redis、磁盘缓存或进程内登录状态依赖。

## 12-Factor 对照

| 因子 | 实现 |
| --- | --- |
| Codebase | 一个本地 Git 源码项目，CI 版本化；尚未提交或连接远端 |
| Dependencies | go.mod/go.sum、package-lock.json；构建与运行依赖隔离 |
| Config | 运行参数和凭据只从进程环境读取，示例不含真实密钥 |
| Backing services | PostgreSQL DSN、Tavily 基础地址和 Token 作为可替换资源 |
| Build/release/run | 独立前端构建、Go 编译、迁移发布步骤、serve 运行步骤 |
| Processes | 无状态 Web 进程；会话、额度、限流、引用全部存 PostgreSQL |
| Port binding | HTTP_ADDR 监听端口，不依赖外部 Web 容器 |
| Concurrency | 多 Web 进程实例，用户行锁 + Key 行锁 + rate_windows 原子更新 |
| Disposability | 有界超时、SIGTERM/SIGINT、优雅退出；异常请求可被 cleanup 归档 |
| Dev/prod parity | 同一 PostgreSQL 模型与迁移；不使用 SQLite 模拟生产 |
| Logs | slog JSON 标准输出事件流，平台收集；不写应用日志文件 |
| Admin processes | migrate、bootstrap-admin、cleanup、healthcheck 使用同一二进制 |

## 配额事务

请求先验证 JSON 和字段，然后在一个事务中：查 Key 所属用户 → 锁用户 → 锁 Key 并再次校验吊销/过期/权限 → 检查 UTC 日额度 → 原子更新用户和 Key 的分钟窗口 → 更新日额度 → 创建待完成日志 → 提交。

任何拒绝导致整个事务回滚，不会增加额度或分钟计数。事务提交后才调用上游，不在网络期间持有行锁。结束时以独立有界 context 完成日志，使客户端断连不丢失最后的状态更新。进程崩溃时保留被接受的请求计数，避免通过中断逃避限流。

管理员修改使用 advisory lock 串行化，保护最后一个活跃管理员；变更与审计同一事务提交。Key 吊销只影响对应用户下的 Key。

## 安全边界

- 浏览器后台使用严格同站 Cookie、Origin 校验和 JSON Content-Type；不提供通配 CORS。
- 客户端使用服务发放的 Bearer Key；用户不会接触供应商 Token。
- HTTP 请求体 1 MiB；上游 JSON 10 MiB；连接、读头、读体、上游、写响应和退出超时有限。
- 服务只向配置的 Tavily 地址发送请求，不直接连接用户提交的网址；对明显的内网/loopback/metadata IP、非 HTTP(S)、携带凭据及非标准端口做拒绝。
- **DNS 重绑定、网页重定向和供应商网络的 SSRF 防护属于远程抓取服务边界**，本地词法 URL 检查不能替代供应商的出口策略。部署方需要信任并约束上游；不要将本服务接到不受限制的通用代理。
- 不执行或渲染上游 HTML/脚本；前端用 React 文本节点展示摘要/Markdown 源文。
- 数据库异常和供应商错误不原样回传；SQL 使用参数绑定；未知路径不进入日志明文。

暂未包含公开注册、邮箱找回、MFA、支付、商业账单、多供应商故障转移及图片检索。它们不属于本轮独立搜索网关首版范围。
