# Kubernetes 部署

默认是私有 ClusterIP，不创建公网 Ingress、LoadBalancer 或 NodePort。
通过 SSH 加密隧道访问本地回环地址；公网发布必须先确定域名和 TLS。

Windows 首次安装可使用 `scripts/deploy-oracle.ps1 -Image <RELEASE_DIGEST_REFERENCE>`。
该辅助脚本从环境读取上游凭据，管理员及数据库随机密码仅保存于被 Git 忽略的 `.testdata/*.clixml`，使用当前 Windows 用户 DPAPI 加密。
它是首版初始化脚本，不是密码轮换工具。后续升级按下列顺序操作，不要重新初始化已有数据库。

## 发布顺序

1. 验证 GitHub Release 的 `SHA256SUMS`，读取 `image-digest.txt`。把清单中的 `ghcr.io/sixwaaaay/desksearch:1.0.0` 替换为该不可变引用。
2. 应用 `deploy/kubernetes/base.yaml` 创建独立命名空间、数据库、配置和网络策略。
3. 通过安全终端 / 秘密管理器注入两个 Secret，不要将值或渲染后的 Secret YAML 提交到 Git 或 Actions：
   - `desksearch-postgres`：`POSTGRES_PASSWORD`，URL-safe 随机密码。
   - `desksearch-app`：`DATABASE_URL` 和 `TAVILY_API_KEY`。DSN 示例：`postgres://desksearch:<URL_ENCODED_PASSWORD>@postgres:5432/desksearch?sslmode=disable`。
4. 等待 `kubectl -n desksearch rollout status statefulset/postgres`。
5. 应用 `migrate.yaml`，等待迁移 Job 完成。每个新版本使用不同的 Job 名字。
6. 使用同一镜像运行一次 `bootstrap-admin` Job，额外注入临时 `ADMIN_EMAIL` / `ADMIN_PASSWORD` Secret。成功后删除临时 Secret；初始化不会覆盖已有账号。
7. 应用 `app.yaml`，等待 Deployment 就绪，验证 `/readyz`、登录和搜索，再投入使用。

迁移、初始化、清理和应用 Pod 都有有界数据库就绪 initContainer，等待 CNI / NetworkPolicy 成员同步；不能移除隔离策略绕过首次连接拒绝。

配置和 Secret 改变后要显式滚动重启。升级前备份数据库，先迁移后更新镜像。
回滚只回滚兼容的应用版本，禁止盲目回退数据库结构。

## SSH 安全访问

在服务器会话运行（仅监听服务器回环地址）：

```sh
sudo kubectl -n desksearch port-forward --address 127.0.0.1 svc/desksearch 18080:8080
```

本机另开终端：

```sh
ssh -N -L 18080:127.0.0.1:18080 ubuntu@oracle
```

打开 <http://localhost:18080>。浏览器与 SSH 客户端在同一台机器，跨主机部分由 SSH 加密。
不要把 port-forward 绑定到 `0.0.0.0`。

Windows 初始化脚本保存的管理员密码可在当前用户 PowerShell 中读取：

```powershell
$credential = Import-Clixml .testdata/production-admin.clixml
$credential.UserName
$credential.GetNetworkCredential().Password
```

请勿将读取结果贴到 issue、工作流日志或公开终端截图。首次登录后在控制台修改密码；此后本地初始化凭据文件中的旧密码不再有效。

## 公网与运维

### Cloudflare Tunnel（集群内 cloudflared）

Tunnel 的 HTTP 回源地址使用 `http://desksearch.desksearch.svc.cluster.local:8080`。
如果 cloudflared 在 `default` 命名空间且 Pod 标签为 `pod=cloudflared`，可应用：

```sh
kubectl apply -f deploy/kubernetes/cloudflare-tunnel.yaml
```

该策略同时匹配源命名空间和源 Pod 标签，只放行到应用 server Pod 的 TCP 8080，不开放数据库。
其他 cloudflared 部署方式请先核实实际标签，再精确调整两个选择器；不要放行整个集群。

同时将 ConfigMap 的 `PUBLIC_URL` 改为实际 `https://` 公网 origin，`COOKIE_SECURE` 改为 `"true"`，然后滚动重启 Deployment。
从公网验证 `/readyz`、网页登录、Cookie 持续有效、跨站写请求返回 403、退出后返回 401；探针和集群内 HTTP 回源不需要客户端 Cookie。
`base.yaml` 仍是私有部署默认值，再次应用时务必保留生产环境覆盖配置，避免把公网 origin 重置为 localhost。

### 运维注意

- 公网使用自己的域名和可信 TLS 证书，设置 `PUBLIC_URL=https://search.example.com`、`COOKIE_SECURE=true`，在网络策略中只允许选定 Ingress Controller 访问应用。不要放宽 Origin 为通配符。
- 数据库仅允许同命名空间的应用 / 管理 Job 访问。应用无 ServiceAccount Token、非 root、只读根目录、丢弃所有 capabilities。
- 建议启用 Kubernetes Secrets 静态加密、限制 RBAC，并由外部秘密管理器注入凭据。Base64 编码不是加密。
- 单节点 `local-path` PVC 不是高可用或异地备份。必须另行安排加密的异地备份、告警和恢复演练；不要将备份上传公开仓库或工作流产物。
- `desksearch-cleanup` 每小时清除过期会话、引用与保留期外元数据。Alpha 引用短暂保存用户隔离的 URL。
- 两个应用副本共享 PostgreSQL 会话、引用和限流；单节点整体故障时两个副本都会不可用。
