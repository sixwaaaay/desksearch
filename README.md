# DeskSearch

面向 AI 客户端的多用户独立搜索网关。Go + PostgreSQL，React/TypeScript 前后端分离开发；生产构建将前端通过 `go:embed` 打包进一个 Go 可执行文件。**不包含模型代理、聊天补全或回答生成。**

## 已实现

- Tavily 搜索与 Markdown 正文提取，供应商独立接口、超时、响应大小限制、错误脱敏。
- 原生搜索/抓取、DeepSeek Search/Fetch、Kimi Code 原生工具覆盖，以及独立 `/v1/alpha/search` 的搜索、打开网页、页内查找。
- 管理员开通用户；账号启停、角色、每日额度、每分钟限流、密码重置及修改。
- 多 API Key、用途命名、search/fetch 权限、过期、吊销；完整 Key 仅展示一次。
- PostgreSQL 事务式额度与固定窗口限流，多实例共享；用量、7 天趋势、调用元数据和管理审计。
- 中文控制台、真实搜索实验室、内置接入示例。
- 显式数据库迁移、健康检查、JSON 标准输出日志、优雅退出、非 root 容器、CI。

## 本地启动

需要 Go 1.27.5+、Node.js 24+、PostgreSQL 16+。构建工具链固定到已修复安全问题的补丁版本。

```powershell
# Windows：构建前端与嵌入式后端
./scripts/build.ps1

# 通过实际进程环境配置；程序不会自动读取 .env
$env:DATABASE_URL='postgres://desksearch:YOUR_PASSWORD@127.0.0.1:5432/desksearch?sslmode=disable'
$env:PUBLIC_URL='http://localhost:8080'
$env:COOKIE_SECURE='false' # 仅本地 HTTP 开发
$env:TAVILY_BASE_URL='https://tavily.ivanli.cc/api/tavily'
$env:TAVILY_API_KEY='<YOUR_UPSTREAM_TOKEN>'

./bin/desksearch.exe migrate

# 仅首次创建管理员；不会覆盖已有账号或密码
$env:ADMIN_EMAIL='admin@example.com'
$env:ADMIN_PASSWORD='<12-72 UTF-8 bytes>'
./bin/desksearch.exe bootstrap-admin
Remove-Item Env:ADMIN_PASSWORD

./bin/desksearch.exe serve
```

访问 <http://localhost:8080>，登录后在「API 密钥」创建客户端使用的 `ds_…` Key。**不要向客户端分发上游 Tavily Token。**

Linux/macOS：运行 `make build`，使用环境变量运行 `./bin/desksearch migrate`、`bootstrap-admin` 和 `serve`。

### 前后端独立开发

```sh
# 后端，先完成 migrate 和 bootstrap-admin
go run ./cmd/desksearch serve

# 另一个终端；将后端 PUBLIC_URL 设置为 http://127.0.0.1:5173
cd web
npm ci
npm run dev
```

Vite 将 `/api` 和 `/v1` 转发至 `localhost:8080`。`PUBLIC_URL` 应与浏览器地址一致；仅本地 HTTP 同端口允许回环别名，线上 HTTPS 严格校验。Cookie Secure 默认跟随 PUBLIC_URL 协议，冲突时拒绝启动；非回环地址必须使用 HTTPS。每次发布必须先构建前端，再编译 Go。

## Docker Compose

复制 `.env.example` 为 `.env` 并填写 `POSTGRES_PASSWORD`、`TAVILY_API_KEY`、`ADMIN_EMAIL`、`ADMIN_PASSWORD`。这里 `.env` 由 **Compose** 读取，不是由应用读取。数据库密码请使用 URL-safe 随机字符，或自行提供正确 URL 编码的 DSN。

```sh
docker compose up -d --build
docker compose --profile tools run --rm admin
# 创建管理员后从部署配置移除 ADMIN_PASSWORD
```

Compose 先等待 PostgreSQL，再执行一次迁移，最后启动服务；默认只向本机暴露 8080。生产环境应在反向代理终止 HTTPS，并设置 `PUBLIC_URL=https://search.example.com`、`COOKIE_SECURE=true`。不要将本地测试账号或 trust 鉴权数据库用于生产。

```sh
# 部署滚动升级：先备份数据库，再执行迁移，再更新进程
docker compose run --rm migrate
docker compose up -d --build app

# 由 cron / Kubernetes CronJob / 平台调度器定期运行，例如每小时
docker compose --profile tools run --rm cleanup
```

容器是只读、非 root、丢弃 Linux capabilities 的单进程；PostgreSQL 数据放独立 volume。生产数据库建议使用托管服务、独立凭据和 `sslmode=verify-full`，并设置备份及恢复演练。迁移采用前向迁移，不提供破坏性自动降级。

## 客户端接入

### DeepSeek Search 兼容

```sh
curl http://localhost:8080/v1/tools/search \
  -H 'Authorization: Bearer <DESKSEARCH_API_KEY>' \
  -H 'Content-Type: application/json' \
  -d '{"query":"Go PostgreSQL best practices","count":5,"need_content":true}'
```

抓取使用 `POST /v1/tools/fetch`，请求 `{"url":"https://go.dev/doc/"}`，返回 `title` 和 Markdown `content`。未知请求字段按 DeepSeek 行为忽略。

### Kimi Code 原生覆盖

在 Kimi 配置中加入（不是模型提供方配置）：

```toml
[services.moonshot_search]
base_url = "http://localhost:8080/kimi/search"
api_key = "<DESKSEARCH_API_KEY>"

[services.moonshot_fetch]
base_url = "http://localhost:8080/kimi/fetch"
api_key = "<DESKSEARCH_API_KEY>"
```

### 独立 Alpha Search

```sh
curl http://localhost:8080/v1/alpha/search \
  -H 'Authorization: Bearer <DESKSEARCH_API_KEY>' \
  -H 'Content-Type: application/json' \
  -d '{"commands":{"search_query":[{"q":"Go release notes","domains":["go.dev"]}],"response_length":"medium"}}'
```

返回 `output` 文本、结构化 `results` 和 `encrypted_output: null`。`results[].ref_id` 可在 1 小时内用于同一用户的 `open`/`find`，多个实例共用 PostgreSQL 引用表。也可以直接使用公开网页 URL：

```json
{"commands":{"open":[{"ref_id":"https://go.dev/doc/","lineno":0}]}}
```

```json
{"commands":{"find":[{"ref_id":"https://go.dev/doc/","pattern":"Getting Started"}]}}
```

这是 Alpha 搜索命令协议适配，不是官方搜索索引或全量 Alpha 产品复刻。仅支持 `search_query`、`open`、`find`；图片、论文专用搜索、click、PDF 截图、财经/天气/体育/时间工具返回 `400 unsupported_operation`。不接受缺少 `commands` 的自然语言模型请求。客户端是否允许独立配置搜索地址，由客户端版本决定；不能通过覆盖模型 API 来替换搜索。详见 [协议边界](docs/protocols.md)。

## 额度和隐私

- 每个**被接受**的 HTTP 搜索/抓取请求扣 1 次每日额度，包含上游失败、超时、空结果；UTC 00:00 自动切换日期。参数无效、鉴权、限流和额度拒绝不扣。
- Alpha 每次最多 4 个子操作，共扣 1 个网关请求额度；可能产生多次上游调用。上游 `usage.credits` 单独记录；如果供应商未返回，则为 0，**不是人民币账单或成本估算**。
- 用户与 Key 都有固定 1 分钟窗口限流；有效速率取两者约束。上游不做自动重试，避免隐藏的额外扣费。
- 密码用 bcrypt；API Key 和会话 Token 只保存 SHA-256 摘要。会话为 HttpOnly、SameSite=Strict Cookie；HTTPS 强制 Secure。
- 调用日志不记录搜索词、URL、响应正文、IP 或明文 Key。**例外：Alpha 为支持跨请求引用，临时存储用户隔离的 URL，1 小时后不可使用，定期 `cleanup` 物理删除。**供应商会接收到查询和抓取 URL。
- 日志及审计默认保留 30 天，通过 `cleanup` 清理。异常中断请求会在清理时标记 499，不自动退回已接受的额度。

## 验证

发布与部署见 [Kubernetes 操作指南](docs/kubernetes.md)。GitHub Actions 显式禁用 Go / Buildx 缓存，不配置 Node、Docker 或 `actions/cache` 的任何缓存。

```powershell
# go:embed 需要先生成前端资源（干净 checkout 上尤其如此）
Push-Location web
npm ci
npm run build
npm audit --registry=https://registry.npmjs.org
Pop-Location

# 使用专用测试库；测试创建随机 schema，完成后仅删除自己的 schema
$env:TEST_DATABASE_URL='postgres://desksearch:PASSWORD@127.0.0.1:5432/desksearch_test?sslmode=disable'
go test -count=1 -cover ./...
go vet ./...
```

未设置 `TEST_DATABASE_URL` 时数据库集成测试会明确跳过；不能把这种运行视为完整验收。CI 使用真实 PostgreSQL 并运行 `go test -race`。本地 Windows 未安装 C 编译器时不能运行 Go race detector；常规并发集成测试仍可运行。

可选真实上游回归：设置 `LIVE_TAVILY_API_KEY`，执行 `go test -count=1 -run TestLiveTavily ./internal/httpapi`，会产生少量上游请求。

项目结构、12-Factor 对照、配置及运维见 [架构](docs/architecture.md)、[运行配置](docs/operations.md)、[API 契约](docs/openapi.yaml)、[后台 API](docs/management-api.md)。
