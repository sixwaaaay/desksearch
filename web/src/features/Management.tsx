import { useEffect, useState } from "react";
import { api, json, date, type User } from "../lib/api";
import { Empty } from "../components/ui";

export function KeyForm({
  user,
  onSave,
}: {
  user: User;
  onSave: (token: string) => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        const fd = new FormData(e.currentTarget);
        setBusy(true);
        try {
          const expires = fd.get("expires");
          const d = await api<{ token: string }>(
            "/api/keys",
            json("POST", {
              name: fd.get("name"),
              rpm: Number(fd.get("rpm")),
              scopes: ["search", "fetch"].filter((v) => fd.get(v) === "on"),
              expires_at: expires
                ? new Date(String(expires)).toISOString()
                : null,
            }),
          );
          await onSave(d.token);
        } catch (e) {
          setError((e as Error).message);
        } finally {
          setBusy(false);
        }
      }}
    >
      <label>
        密钥名称
        <input
          name="name"
          autoFocus
          placeholder="例如：Kimi Code · 工作电脑"
          required
          maxLength={80}
        />
      </label>
      <div className="form-row">
        <label>
          每分钟限流
          <input
            name="rpm"
            type="number"
            defaultValue={user.rpm}
            min={1}
            max={10000}
            required
          />
        </label>
        <label>
          过期时间（可选）
          <input type="datetime-local" name="expires" />
        </label>
      </div>
      <label>访问权限</label>
      <div className="scope-options">
        <label className="checkbox">
          <input type="checkbox" name="search" defaultChecked />
          搜索
        </label>
        <label className="checkbox">
          <input type="checkbox" name="fetch" defaultChecked />
          网页读取
        </label>
      </div>
      {error && <div className="error">{error}</div>}
      <button disabled={busy} className="button primary full">
        {busy ? "正在创建…" : "创建密钥"}
      </button>
    </form>
  );
}
export function UserForm({
  user,
  onSave,
}: {
  user: User | null;
  onSave: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        setBusy(true);
        const fd = new FormData(e.currentTarget);
        const body: Record<string, unknown> = {
          role: fd.get("role"),
          daily_quota: Number(fd.get("quota")),
          rpm: Number(fd.get("rpm")),
        };
        if (user) body.active = fd.get("active") === "on";
        else body.email = fd.get("email");
        if (fd.get("password")) body.password = fd.get("password");
        try {
          await api(
            user ? `/api/admin/users/${user.id}` : "/api/admin/users",
            json(user ? "PATCH" : "POST", body),
          );
          await onSave();
        } catch (e) {
          setError((e as Error).message);
        } finally {
          setBusy(false);
        }
      }}
    >
      <label>
        邮箱
        <input
          name="email"
          type="email"
          defaultValue={user?.email}
          disabled={!!user}
          required
        />
      </label>
      <label>
        {user ? "重置密码（留空则保留）" : "初始密码"}
        <input
          name="password"
          type="password"
          minLength={12}
          maxLength={72}
          required={!user}
          autoComplete="new-password"
        />
      </label>
      <div className="form-row">
        <label>
          角色
          <select name="role" defaultValue={user?.role || "user"}>
            <option value="user">开发者</option>
            <option value="admin">管理员</option>
          </select>
        </label>
        <label>
          每日额度
          <input
            name="quota"
            type="number"
            defaultValue={user?.daily_quota ?? 1000}
            min={0}
            max={10000000}
            required
          />
        </label>
      </div>
      <label>
        每分钟限流
        <input
          name="rpm"
          type="number"
          defaultValue={user?.rpm ?? 60}
          min={1}
          max={10000}
          required
        />
      </label>
      {user && (
        <label className="checkbox">
          <input name="active" type="checkbox" defaultChecked={user.active} />
          启用账户
        </label>
      )}
      {error && <div className="error">{error}</div>}
      <button className="button primary full" disabled={busy}>
        {busy ? "保存中…" : "保存用户"}
      </button>
    </form>
  );
}
export function PasswordForm({ onSave }: { onSave: () => void }) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <form
      onSubmit={async (e) => {
        e.preventDefault();
        const fd = new FormData(e.currentTarget);
        setBusy(true);
        try {
          await api("/api/me/password", json("POST", Object.fromEntries(fd)));
          onSave();
        } catch (e) {
          setError((e as Error).message);
        } finally {
          setBusy(false);
        }
      }}
    >
      <label>
        当前密码
        <input
          name="current_password"
          type="password"
          required
          autoComplete="current-password"
        />
      </label>
      <label>
        新密码
        <input
          name="new_password"
          type="password"
          required
          minLength={12}
          maxLength={72}
          autoComplete="new-password"
        />
      </label>
      <p className="muted tiny">修改后所有登录会话将失效，API 密钥保持有效。</p>
      {error && <div className="error">{error}</div>}
      <button disabled={busy} className="button primary full">
        {busy ? "保存中…" : "修改密码并退出"}
      </button>
    </form>
  );
}
export function Audit() {
  const [items, setItems] = useState<any[]>([]),
    [error, setError] = useState("");
  useEffect(() => {
    api<any[]>("/api/admin/audit")
      .then(setItems)
      .catch((e) => setError(e.message));
  }, []);
  return (
    <section className="card">
      <div className="card-title">
        <h2>管理审计</h2>
        <span className="muted tiny">最近 100 项</span>
      </div>
      {error && <div className="error">{error}</div>}
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>操作者</th>
              <th>操作</th>
              <th>目标 ID</th>
              <th>时间</th>
            </tr>
          </thead>
          <tbody>
            {items.map((v) => (
              <tr key={v.id}>
                <td>{v.actor}</td>
                <td>
                  <code>{v.action}</code>
                </td>
                <td className="mono">{v.target_id.slice(0, 14)}</td>
                <td>{date(v.created_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {!items.length && (
          <Empty
            title="暂无审计记录"
            detail="用户和密钥的管理操作将记录在这里。"
          />
        )}
      </div>
    </section>
  );
}
