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
