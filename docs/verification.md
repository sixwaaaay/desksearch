# 验证记录

2026-12-19 本地验收：Windows/amd64、Node 24、PostgreSQL 18。

- 已复现并修复 localhost / 127.0.0.1 Origin 冲突造成的登录失败。
- 已修复 HTTP + Secure Cookie 配置冲突，启动时校验；浏览器登录后验证会话确实保存。
- 已修复登出 / 账号切换的前端数据残留及低高度窗口侧栏无法操作的问题。
- PostgreSQL 集成测试：并发额度、用户和 Key 限流、吊销 / 过期 / scope、日志 / 引用隔离、UTC 日切换、最后管理员保护、密码重置后禁止旧验证结果创建会话。
- 三个真实 Edge 端到端场景通过：错误及正确登录、刷新、搜索和抓取、密钥创建、用户创建、跨标签登出、普通用户隔离、密码修改、会话过期、Cookie 拒绝。
- TypeScript 严格检查、生产前端构建、Go 测试与 vet、npm 完整依赖审计通过。
- Gitleaks 对精确待提交内容扫描，未发现凭据；测试数据、下载工具、构建目录和浏览器记录不提交。
- 原本机 Go 1.26.5 未通过已知漏洞检查，已升级 Go 1.27.5 和 pgx 5.13.0，重新运行 govulncheck 无已知漏洞。

复现命令（先构建前端，再运行 Go 测试）：

```sh
cd web
npm ci
npm run build
npx playwright install --with-deps chromium
cd ..
TEST_DATABASE_URL='postgres://...' BROWSER_TEST=1 go test -race -count=1 -cover ./...
go vet ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
```

Windows 使用已安装 Edge 可设置 `E2E_BROWSER_CHANNEL=msedge`。数据库测试在随机独立 schema 中执行并清理，不使用生产数据。
本机没有 gcc，race 必须在 Ubuntu CI 上验证。发布工作流复用完整 CI，通过后才公开二进制、校验文件及多架构镜像。
Actions 不使用任何远程缓存。CI 使用确定性供应商替身，不注入真实上游密钥，不上传浏览器跟踪、Cookie 或截图。

真实 Tavily 测试为显式 opt-in：设置 `LIVE_TAVILY_API_KEY`，需要实际额度。协议测试不是对所有第三方客户端版本的保证；Alpha 范围见 [协议边界](protocols.md)。

生产部署仍需关注：域名 / TLS、异地备份、告警和 Kubernetes Secret 静态加密。单节点卷和两个应用副本不构成集群级高可用。

## 首版发布与集群验收

- GitHub Release `v1.0.0` 的完整验证、Linux race、Chromium E2E、镜像构建和跨平台程序发布通过。Actions cache API 查询为 0。
- ARM64 集群运行发布镜像摘要 `sha256:cd6bc1b9645c3415b4f7d3536ff472c47f8520deafa6b52ef235c305890313f8`；两个应用副本、独立 PostgreSQL PVC、迁移、初始化和清理任务均通过。
- 部署首次发现 CNI / NetworkPolicy 同步时序导致短生命周期 Job 首次连接被拒绝，已在部署修订中加入有界 initContainer 就绪等待，不移除网络隔离。
- 仅创建 ClusterIP，通过回环 port-forward 和 SSH 加密隧道访问。真实浏览器登录、Cookie 保持、刷新均通过。临时初始化 Secret 及完成的初始化 Job 已删除。
- 检查应用日志未发现实际上游 Token 或管理员密码；真实运行凭据未进入 GitHub、镜像构建参数或发布产物。
- 上游稳定性限制：集群实时验收出现 `502 upstream_error`，从同一服务器绕过网关直连供应商也复现 HTTP `522`。有成功实时请求，但不能将所有实时调用或供应商可用性标记为稳定通过。
- 首版的 `scripts/verify-deployment.mjs` 曾在验收端进行显式重试；v1.0.1 起不在验收端重试，以免掩盖客户端实际失败率。

## v1.0.1 上游可靠性回归

- 复现：Kimi 专用 Key 的 4 条搜索中有 2 条返回 502；Oracle 绕过 DeskSearch 直连上游搜索及抓取也收到 HTTP 522，耗时约 5s，而服务总超时为 30s。本机走代理的同协议请求成功。这定位到上游/出口路径异常，不能据此保证供应商长期稳定。
- 新增可配置有界重试，共享总预算和取消信号；记录脱敏的逐次上游状态及 request_id。用户日额度、分钟窗口和最终调用日志只预留一次。
- 回归覆盖 522/临时 5xx 恢复、请求体重放、最大次数、单次超时恢复、总预算、取消和退避、Retry-After、不重试永久失败、供应商状态分类，以及密钥/查询/响应正文不进入日志。
- 本地 PostgreSQL 随机 schema 集成测试、完整 Go 测试及 vet 已通过。生产验收必须不做客户端重试，逐条报告实际结果；工作流 race / 浏览器及新镜像上线结果另以对应 Actions 和运行日志为准。
- 发布提交 `392049f` 的 CI 和 Release 完成，Linux race、Chromium、依赖漏洞检查、秘密扫描及多架构构建均通过；Actions caches API 查询为 0。Oracle 两个 server 副本升级到 `sha256:c8a8183cb12c515448d4c34df6edb4838fd09c96ca7159558a058da7509c56a7`。
- **实时稳定性验收未完全通过**：通过公网和原 Kimi 专用 Key 交替执行 12 次原生搜索/抓取，每项只发一次客户端请求，10 次 200、2 次 504；上游日志证实失败调用的 3 次尝试均收到 HTTP 522。完整公网浏览器/协议验收中，登录、持久会话、各协议接口、Alpha search/open/find、吊销、隐私、CSRF 和退出通过，但一次浏览器搜索因连续上游 522 失败。
- 对比直连、两个自有集群出口和上游两个 DNS 地址后仍有 522；不固定 IP、不关闭 TLS、不变更共享代理规则。实验出口不能证明稳定，已撤回 UPSTREAM_PROXY_URL 生产覆盖配置；保留有界重试、状态分类和脱敏诊断。没有将失败验收通过重跑挑选为成功。
- 剩余阻塞是所提供 `tavily.ivanli.cc` 的 TencentEdgeOne/回源路径异常。需要上游方排查回源可达性/连接超时，或提供可信且稳定的新 API/源站地址；当前代码改进不等于上游稳定性已根治。
