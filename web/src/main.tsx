import React, { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  Activity,
  ArrowDownLeft,
  ArrowRight,
  BookOpen,
  Check,
  ChevronLeft,
  ChevronRight,
  CircleHelp,
  Code2,
  Fingerprint,
  Gauge,
  KeyRound,
  Layers3,
  LoaderCircle,
  LogOut,
  Plus,
  Search,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  Terminal,
  Trash2,
  Users,
  Zap,
} from "lucide-react";
import "./style.css";

import {
  api,
  json,
  number,
  date,
  type User,
  type Key,
  type Summary,
  type Log,
  type System,
} from "./lib/api";
import { Login } from "./components/Login";
import { Metric, Chart, LogTable, Empty, Code, Modal } from "./components/ui";
import { Playground } from "./features/Playground";
import { Docs } from "./features/Docs";
import { KeyForm, UserForm, PasswordForm, Audit } from "./features/Management";
const icons = {
  overview: Gauge,
  playground: Terminal,
  keys: KeyRound,
  logs: Activity,
  docs: BookOpen,
  users: Users,
  settings: Settings2,
};
type Page = keyof typeof icons;
const names: Record<Page, string> = {
  overview: "总览",
  playground: "搜索实验室",
  keys: "API 密钥",
  logs: "请求日志",
  docs: "接入文档",
  users: "用户管理",
  settings: "系统设置",
};

function App() {
  const [user, setUser] = useState<User | null>(null);
  const [boot, setBoot] = useState(true);
  useEffect(() => {
    const clear = () => setUser(null);
    window.addEventListener("desksearch:session-expired", clear);
    const channel = new BroadcastChannel("desksearch-auth");
    channel.onmessage = clear;
    api<User>("/api/me")
      .then(setUser)
      .catch(() => {})
      .finally(() => setBoot(false));
    return () => {
      window.removeEventListener("desksearch:session-expired", clear);
      channel.close();
    };
  }, []);
  function signOut() {
    setUser(null);
    const channel = new BroadcastChannel("desksearch-auth");
    channel.postMessage("signed-out");
    channel.close();
  }
  if (boot)
    return (
      <div className="boot">
        <LoaderCircle className="spin" /> 正在连接工作空间
      </div>
    );
  if (!user) return <Login onLogin={setUser} />;
  return <Workspace key={user.id} initialUser={user} onSignOut={signOut} />;
}

// All account-specific state is destroyed on logout/expiry/account switch.
function Workspace({
  initialUser,
  onSignOut,
}: {
  initialUser: User;
  onSignOut: () => void;
}) {
  const [user, setUser] = useState<User>(initialUser),
    [page, setPage] = useState<Page>("overview"),
    [notice, setNotice] = useState("");
  const [summary, setSummary] = useState<Summary | null>(null),
    [keys, setKeys] = useState<Key[]>([]),
    [logs, setLogs] = useState<Log[]>([]),
    [users, setUsers] = useState<User[]>([]),
    [system, setSystem] = useState<System | null>(null);
  const [offset, setOffset] = useState(0),
    [hasMore, setHasMore] = useState(false),
    [all, setAll] = useState(false),
    [loading, setLoading] = useState(false),
    [error, setError] = useState("");
  const [modal, setModal] = useState<"key" | "user" | "password" | null>(null),
    [secret, setSecret] = useState(""),
    [edit, setEdit] = useState<User | null>(null);
  useEffect(() => {
    if (user.role !== "admin") {
      setUsers([]);
      setSystem(null);
      setAll(false);
      if (page === "users" || page === "settings") setPage("overview");
    }
  }, [user.role, page]);
  useEffect(() => {
    if (notice) {
      const t = setTimeout(() => setNotice(""), 3500);
      return () => clearTimeout(t);
    }
  }, [notice]);
  async function load() {
    if (!user) return;
    setLoading(true);
    setError("");
    try {
      const suffix = all && user.role === "admin" ? "?all=true" : "";
      if (page === "overview") {
        const [s, k, l] = await Promise.all([
          api<Summary>("/api/usage" + suffix),
          api<Key[]>("/api/keys"),
          api<{ items: Log[] }>(
            "/api/logs" + (suffix || "?") + (suffix ? "&" : "") + "limit=5",
          ),
        ]);
        setSummary(s);
        setKeys(k);
        setLogs(l.items);
        const u = await api<User>("/api/me");
        setUser(u);
      }
      if (page === "keys") setKeys(await api<Key[]>("/api/keys"));
      if (page === "logs") {
        const l = await api<{ items: Log[]; has_more: boolean }>(
          `/api/logs?offset=${offset}&limit=25&all=${all}`,
        );
        setLogs(l.items);
        setHasMore(l.has_more);
      }
      if (page === "users") setUsers(await api<User[]>("/api/admin/users"));
      if (page === "settings")
        setSystem(await api<System>("/api/admin/system"));
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }
  useEffect(() => {
    void load();
  }, [page, offset, all, user?.id]);
  function navigate(p: Page) {
    setPage(p);
    setOffset(0);
    setError("");
  }
  async function logout() {
    try {
      await api("/api/auth/logout", json("POST", {}));
      onSignOut();
    } catch (e) {
      setNotice((e as Error).message);
    }
  }
  const admin = user.role === "admin";
  return (
    <div className="app">
      <aside className="sidebar">
        <a
          className="brand"
          href="#"
          onClick={(e) => {
            e.preventDefault();
            navigate("overview");
          }}
        >
          <div className="brandmark">
            <Search size={21} />
          </div>
          DeskSearch<span className="brand-dot">®</span>
        </a>
        <div className="workspace">
          <span className="workspace-avatar">D</span>
          <div>
            我的工作空间<small>{admin ? "Administrator" : "Developer"}</small>
          </div>
          <Layers3 size={15} />
        </div>
        <div className="nav-label">WORKSPACE</div>
        <nav>
          {(["overview", "playground", "keys", "logs"] as Page[]).map((p) => (
            <Nav key={p} p={p} page={page} go={navigate} />
          ))}
        </nav>
        <div className="nav-label section-gap">RESOURCES</div>
        <nav>
          <Nav p="docs" page={page} go={navigate} />
          {admin && (
            <>
              <Nav p="users" page={page} go={navigate} />
              <Nav p="settings" page={page} go={navigate} />
            </>
          )}
        </nav>
        <div className="sidebar-bottom">
          <div className="status">
            <span className="pulse" /> 独立搜索 · 统一接入
            <ArrowDownLeft size={14} />
          </div>
          <button
            className="account"
            onClick={() => setModal("password")}
            title="修改密码"
          >
            <span className="avatar">{user.email[0].toUpperCase()}</span>
            <span className="account-info">
              {user.email.split("@")[0]}
              <small>{admin ? "管理员账户" : "开发者账户"}</small>
            </span>
            <Settings2 size={15} />
          </button>
          <button className="logout" onClick={logout}>
            <LogOut size={14} />
            退出登录
          </button>
        </div>
      </aside>
      <main>
        <header className="topbar">
          <div className="breadcrumb">
            工作空间 <ChevronRight size={13} />
            <span>{names[page]}</span>
          </div>
          <div className="topright">
            <span className="env">PRODUCTION</span>
            <a
              href="#"
              onClick={(e) => {
                e.preventDefault();
                navigate("docs");
              }}
            >
              <CircleHelp size={17} />
            </a>
            <div className="avatar small">{user.email[0].toUpperCase()}</div>
          </div>
        </header>
        <div className="content">
          <div className="page-heading">
            <div>
              <div className="eyebrow">
                {page === "overview"
                  ? "YOUR SEARCH, CONNECTED."
                  : "DESKSEARCH CONSOLE"}
              </div>
              <h1>
                {names[page]}
                {page === "overview" && (
                  <span className="live-badge">
                    <span />
                    实时数据
                  </span>
                )}
              </h1>
              <p>
                {
                  {
                    overview: "让每一次搜索，都成为可靠的连接。",
                    playground:
                      "直接探索搜索与网页读取能力，实时验证返回结果。",
                    keys: "为你的应用创建独立凭据，安全地访问搜索服务。",
                    logs: "追踪每一次调用，掌握性能与使用情况。",
                    docs: "一个搜索核心，连接你熟悉的开发工具。",
                    users: "管理工作空间成员、调用额度与访问权限。",
                    settings:
                      "查看服务运行配置。所有运行参数均由环境变量管理。",
                  }[page]
                }
              </p>
            </div>
            <div className="heading-actions">
              {(page === "overview" || page === "logs") && admin && (
                <button
                  className={"button subtle " + (all ? "selected" : "")}
                  onClick={() => {
                    setAll(!all);
                    setOffset(0);
                  }}
                >
                  <SlidersHorizontal size={14} />
                  {all ? "全部用户" : "我的数据"}
                </button>
              )}
              {page === "overview" && (
                <button
                  className="button primary"
                  onClick={() => navigate("playground")}
                >
                  <Terminal size={15} />
                  开始搜索
                  <ArrowRight size={15} />
                </button>
              )}
              {page === "keys" && (
                <button
                  className="button primary"
                  onClick={() => setModal("key")}
                >
                  <Plus size={16} />
                  创建密钥
                </button>
              )}
              {page === "users" && (
                <button
                  className="button primary"
                  onClick={() => {
                    setEdit(null);
                    setModal("user");
                  }}
                >
                  <Plus size={16} />
                  添加用户
                </button>
              )}
            </div>
          </div>
          {error && (
            <div className="error">
              <span>{error}</span>
              <button onClick={() => void load()}>重试</button>
            </div>
          )}
          {loading && <div className="loading-line" />}
          {page === "overview" && (
            <>
              <section className="metrics">
                <Metric
                  label="今日请求量"
                  value={number(summary?.requests)}
                  unit="次"
                  icon={<Activity size={17} />}
                  footer="UTC 00:00 重置统计"
                />
                <Metric
                  label="请求成功率"
                  value={
                    summary && summary.requests
                      ? ((1 - summary.errors / summary.requests) * 100).toFixed(
                          1,
                        )
                      : "—"
                  }
                  unit={summary?.requests ? "%" : ""}
                  icon={<ShieldCheck size={17} />}
                  footer={
                    summary?.requests
                      ? `${number(summary.errors)} 次失败请求`
                      : "还没有请求记录"
                  }
                />
                <Metric
                  label="平均响应时间"
                  value={
                    summary?.requests
                      ? number(Math.round(summary.average_ms))
                      : "—"
                  }
                  unit="ms"
                  icon={<Zap size={17} />}
                  footer="包含上游搜索耗时"
                />
                <Metric
                  label="活跃 API 密钥"
                  value={number(summary?.active_keys)}
                  unit="个"
                  icon={<KeyRound size={17} />}
                  footer="已启用且未过期的密钥"
                />
              </section>
              <section className="overview-grid">
                <div className="card chart-card">
                  <div className="card-title">
                    <div>
                      <h2>请求趋势</h2>
                      <p>过去 7 天的 API 调用情况</p>
                    </div>
                    <span className="period">
                      近 7 天 <ChevronRight size={13} />
                    </span>
                  </div>
                  <Chart summary={summary} />
                  <div className="chart-legend">
                    <span>
                      <i />
                      请求量
                    </span>
                    <span className="legend-fail">
                      <i />
                      失败请求
                    </span>
                  </div>
                </div>
                <div className="card quota-card">
                  <div className="card-title">
                    <h2>今日额度</h2>
                    <Fingerprint size={18} />
                  </div>
                  <div
                    className="quota-ring"
                    style={
                      {
                        "--progress": `${Math.min(100, (user.used_today / Math.max(1, user.daily_quota)) * 100)}%`,
                      } as React.CSSProperties
                    }
                  >
                    <div>
                      <strong>
                        {Math.round(
                          (user.used_today / Math.max(1, user.daily_quota)) *
                            100,
                        )}
                        <small>%</small>
                      </strong>
                      <span>已使用</span>
                    </div>
                  </div>
                  <div className="quota-count">
                    <strong>{number(user.used_today)}</strong>
                    <span> / {number(user.daily_quota)} 次</span>
                  </div>
                  <div className="quota-bottom">
                    <span>每分钟请求上限</span>
                    <strong>{user.rpm} RPM</strong>
                  </div>
                  <p className="muted tiny">额度在每日 00:00 UTC 重置</p>
                </div>
              </section>
              <section className="card quickstart">
                <div className="quick-icon">
                  <Code2 size={24} />
                </div>
                <div>
                  <span className="eyebrow">BUILT FOR YOUR WORKFLOW</span>
                  <h2>几行配置，接入你的下一个灵感。</h2>
                  <p>
                    兼容 Kimi Code、DeepSeek Search 与独立 Alpha Search 协议。
                  </p>
                  <button
                    className="text-link"
                    onClick={() => navigate("docs")}
                  >
                    查看接入指南 <ArrowRight size={14} />
                  </button>
                </div>
                <div className="code-preview">
                  <span className="code-comment">
                    // 一套 API，连接所有搜索
                  </span>
                  <code>
                    <span>POST</span> /v1/tools/search
                    <br />
                    {'{ "query": "Hello, world", "count": 5 }'}
                  </code>
                </div>
              </section>
              <section className="card">
                <div className="card-title">
                  <div>
                    <h2>
                      最近请求{" "}
                      <span className="count-badge">{logs.length}</span>
                    </h2>
                    <p>搜索服务的最新调用记录</p>
                  </div>
                  <button
                    className="text-link"
                    onClick={() => navigate("logs")}
                  >
                    查看全部 <ArrowRight size={14} />
                  </button>
                </div>
                <LogTable logs={logs} />
              </section>
            </>
          )}
          {page === "keys" && (
            <>
              <div className="callout">
                <ShieldCheck size={19} />
                <span>
                  密钥仅在创建时完整展示一次。请存储在服务端环境变量中，不要提交到代码仓库。
                </span>
              </div>
              <section className="card">
                <div className="card-title">
                  <h2>
                    访问密钥 <span className="count-badge">{keys.length}</span>
                  </h2>
                  <span className="muted tiny">最多 50 个有效密钥</span>
                </div>
                <div className="table-wrap">
                  <table>
                    <thead>
                      <tr>
                        <th>名称 / 密钥前缀</th>
                        <th>权限</th>
                        <th>限流</th>
                        <th>最近使用</th>
                        <th>状态</th>
                        <th />
                      </tr>
                    </thead>
                    <tbody>
                      {keys.map((k) => (
                        <tr key={k.id}>
                          <td>
                            <strong>{k.name}</strong>
                            <code className="subline">{k.prefix}••••••••</code>
                          </td>
                          <td>
                            {k.scopes.map((s) => (
                              <span key={s} className="tag">
                                {s}
                              </span>
                            ))}
                          </td>
                          <td>{k.rpm} RPM</td>
                          <td>{date(k.last_used_at)}</td>
                          <td>
                            <span
                              className={
                                "badge " +
                                (k.revoked_at
                                  ? "neutral"
                                  : k.expires_at &&
                                      new Date(k.expires_at) < new Date()
                                    ? "warning"
                                    : "success")
                              }
                            >
                              {k.revoked_at
                                ? "已吊销"
                                : k.expires_at &&
                                    new Date(k.expires_at) < new Date()
                                  ? "已过期"
                                  : "有效"}
                            </span>
                          </td>
                          <td>
                            {!k.revoked_at && (
                              <button
                                className="icon-button danger"
                                title="吊销密钥"
                                onClick={async () => {
                                  if (
                                    !confirm(
                                      `吊销 ${k.name}？使用此密钥的应用将立即失去访问权限。`,
                                    )
                                  )
                                    return;
                                  try {
                                    await api(`/api/keys/${k.id}`, {
                                      method: "DELETE",
                                    });
                                    await load();
                                    setNotice("密钥已吊销");
                                  } catch (e) {
                                    setError((e as Error).message);
                                  }
                                }}
                              >
                                <Trash2 size={15} />
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  {!keys.length && (
                    <Empty
                      title="创建你的第一个 API 密钥"
                      detail="为每个应用使用单独的密钥，便于管理权限和追踪用量。"
                    />
                  )}
                </div>
              </section>
            </>
          )}
          {page === "logs" && (
            <section className="card">
              <div className="card-title">
                <h2>调用记录</h2>
                <button className="button subtle" onClick={() => void load()}>
                  刷新
                </button>
              </div>
              <LogTable logs={logs} showUser={all} />
              <div className="pagination">
                <span>
                  第 {Math.floor(offset / 25) + 1} 页 ·
                  仅保留元数据，不记录搜索词和正文
                </span>
                <div>
                  <button
                    className="icon-button"
                    disabled={offset === 0}
                    onClick={() => setOffset(Math.max(0, offset - 25))}
                  >
                    <ChevronLeft size={17} />
                  </button>
                  <button
                    className="icon-button"
                    disabled={!hasMore}
                    onClick={() => setOffset(offset + 25)}
                  >
                    <ChevronRight size={17} />
                  </button>
                </div>
              </div>
            </section>
          )}
          {page === "playground" && <Playground />}
          {page === "docs" && <Docs />}
          {page === "users" && (
            <section className="card">
              <div className="card-title">
                <h2>
                  工作空间用户{" "}
                  <span className="count-badge">{users.length}</span>
                </h2>
                <span className="muted tiny">额度与限流在多个实例间共享</span>
              </div>
              <div className="table-wrap">
                <table>
                  <thead>
                    <tr>
                      <th>用户</th>
                      <th>角色</th>
                      <th>今日使用 / 额度</th>
                      <th>限流</th>
                      <th>状态</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {users.map((u) => (
                      <tr key={u.id}>
                        <td>
                          <strong>{u.email}</strong>
                          <span className="subline">{date(u.created_at)}</span>
                        </td>
                        <td>
                          <span className="tag">{u.role}</span>
                        </td>
                        <td>
                          {number(u.used_today)} / {number(u.daily_quota)}
                        </td>
                        <td>{u.rpm} RPM</td>
                        <td>
                          <span
                            className={
                              "badge " + (u.active ? "success" : "neutral")
                            }
                          >
                            {u.active ? "已启用" : "已停用"}
                          </span>
                        </td>
                        <td>
                          <button
                            className="text-link"
                            onClick={() => {
                              setEdit(u);
                              setModal("user");
                            }}
                          >
                            管理
                          </button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
          )}
          {page === "settings" && system && (
            <>
              <section className="card system-card">
                <div className="card-title">
                  <h2>上游搜索服务</h2>
                  <span
                    className={
                      "badge " + (system.configured ? "success" : "warning")
                    }
                  >
                    {system.configured ? "已配置" : "待配置"}
                  </span>
                </div>
                <dl>
                  <dt>服务商</dt>
                  <dd>{system.provider}</dd>
                  <dt>基础地址</dt>
                  <dd>
                    <code>{system.base_url}</code>
                  </dd>
                  <dt>凭据</dt>
                  <dd>由 TAVILY_API_KEY 环境变量注入 · 不可读取</dd>
                  <dt>请求超时</dt>
                  <dd>{system.timeout}</dd>
                  <dt>数据库</dt>
                  <dd>{system.database}</dd>
                  <dt>日志保留</dt>
                  <dd>{system.retention_days} 天 · 使用 cleanup 命令清理</dd>
                  <dt>版本</dt>
                  <dd>{system.version}</dd>
                </dl>
              </section>
              <div className="callout">
                <Settings2 size={19} />
                <span>
                  遵循
                  12-Factor：修改部署环境变量后滚动重启服务。控制台不会覆盖运行配置或持久化上游明文凭据。
                </span>
              </div>
              <Audit />
            </>
          )}
          <footer>
            <span>
              DeskSearch <span className="footer-dot">/</span>{" "}
              为开发者而构建的搜索基础设施
            </span>
            <span>
              Go + PostgreSQL <span className="footer-dot">·</span> v1.0.0
            </span>
          </footer>
        </div>
      </main>
      {notice && (
        <div className="toast">
          <Check size={16} />
          {notice}
        </div>
      )}
      {modal === "key" && (
        <Modal title="创建 API 密钥" close={() => setModal(null)}>
          <KeyForm
            user={user}
            onSave={async (token) => {
              setModal(null);
              setSecret(token);
              await load();
            }}
          />
        </Modal>
      )}
      {secret && (
        <Modal title="密钥已创建" close={() => setSecret("")}>
          <div className="callout">
            这是完整密钥唯一一次展示的机会，请立即妥善保存。
          </div>
          <Code value={secret} />
          <button className="button primary full" onClick={() => setSecret("")}>
            已安全保存
          </button>
        </Modal>
      )}
      {modal === "user" && (
        <Modal
          title={edit ? "管理用户" : "添加用户"}
          close={() => setModal(null)}
        >
          <UserForm
            user={edit}
            onSave={async () => {
              setModal(null);
              await load();
              setNotice("用户已保存");
            }}
          />
        </Modal>
      )}
      {modal === "password" && (
        <Modal title="修改登录密码" close={() => setModal(null)}>
          <PasswordForm
            onSave={() => {
              setModal(null);
              onSignOut();
            }}
          />
        </Modal>
      )}
    </div>
  );
}
function Nav({ p, page, go }: { p: Page; page: Page; go: (p: Page) => void }) {
  const Icon = icons[p];
  return (
    <button
      className={"nav-item " + (p === page ? "active" : "")}
      onClick={() => go(p)}
    >
      <Icon size={17} />
      <span>{names[p]}</span>
      {p === page && <span className="nav-dot" />}
      {p === "playground" && <span className="nav-new">LAB</span>}
    </button>
  );
}

createRoot(document.getElementById("root")!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
