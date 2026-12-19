# 控制台 HTTP API

后台 API 使用登录返回的 `ds_session` Cookie，不接受搜索用 API Key 替代管理员会话。写操作必须同源、JSON Content-Type（DELETE 可无 body），生产需 HTTPS。所有响应不包含 password_hash、token_hash 或供应商凭据。

| 方法 / 路径 | 权限 | 请求 / 行为 |
| --- | --- | --- |
| POST /api/auth/login | 无 | email/password，设置 HttpOnly 会话 Cookie；连接 IP 每小时最多 30 次尝试 |
| POST /api/auth/logout | 已登录或匿名 | 清除当前会话 |
| GET /api/me | 用户 | 当前账号角色、额度、今日用量和 RPM |
| POST /api/me/password | 用户 | current_password/new_password；注销该账号全部会话 |
| GET /api/keys | 用户 | 仅自己的 Key 元数据 |
| POST /api/keys | 用户 | name、scopes:[search/fetch]、rpm、可选 RFC3339 expires_at；返回 key/token，token 仅此次展示 |
| DELETE /api/keys/{id} | 所属用户 | 立即吊销；对其他用户 Key 返回 404 |
| GET /api/usage | 用户 | 当日请求/错误/平均耗时/credits、活跃 Key、7 天统计；管理员可加 all=true |
| GET /api/logs | 用户 | limit 默认25、最高100，offset 默认0、最高100000；管理员可加 all=true |
| POST /api/playground/search | 用户 | 与 /v1/search 相同，使用账号额度，不需要 API Key |
| POST /api/playground/fetch | 用户 | 与 /v1/fetch 相同 |
| GET /api/admin/users | 管理员 | 最新1000个账号 |
| POST /api/admin/users | 管理员 | email/password、role(user/admin)、daily_quota（默认1000）、rpm（默认60） |
| PATCH /api/admin/users/{id} | 管理员 | 部分更新 role/active/daily_quota/rpm/password；禁止停用或降级最后一个有效管理员 |
| GET /api/admin/system | 管理员 | 上游名称、地址、配置状态、超时、数据库类型、保留期及版本；不读取密钥 |
| GET /api/admin/audit | 管理员 | 最新100项管理审计 |

密码要求 12–72 UTF-8 字节。用户 daily_quota 为0即禁止接受搜索调用；RPM 范围1–10000，日额度最高10000000。每用户最多50个未吊销 Key，Key 权限不能为空，过期 Key 仍计入未吊销数量。列表返回最近200个 Key；需要释放额度时显式吊销历史 Key。

账号停用会删除会话，并在后续 API Key 鉴权时拒绝请求；Key 本身保留，账号重新启用后未吊销且未过期的 Key 会再次有效。重置密码会注销全部登录会话，**不吊销 API Key**。

系统运行配置只由环境变量管理，不允许从后台写入并覆盖。这样数据库与 Web 实例配置不会产生不同来源的冲突。
