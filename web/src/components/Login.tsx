import { useState } from "react";
import { ArrowRight, LoaderCircle, Search, ShieldCheck } from "lucide-react";
import { api, json, type User } from "../lib/api";

export function Login({ onLogin }: { onLogin: (u: User) => void }) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  return (
    <div className="login">
      <div className="login-story">
        <div className="brand">
          <div className="brandmark">
            <Search size={22} />
          </div>
          DeskSearch
        </div>
        <span className="story-label">SEARCH INFRASTRUCTURE, SIMPLIFIED.</span>
        <h1>
          连接信息。
          <br />
          构建可能。
        </h1>
        <p>
          为 AI 客户端和开发者提供统一、可靠、
          <br />
          可观测的搜索基础设施。
        </p>
        <div className="story-graphic">
          <div className="orbit orbit1" />
          <div className="orbit orbit2" />
          <div className="orbit-center">
            <Search size={45} />
          </div>
          <span className="orbit-chip chip1">Kimi Code</span>
          <span className="orbit-chip chip2">Alpha Search</span>
          <span className="orbit-chip chip3">DeepSeek</span>
        </div>
        <small>ONE GATEWAY. EVERY CONNECTION.</small>
      </div>
      <div className="login-form-wrap">
        <form
          className="login-form"
          onSubmit={async (e) => {
            e.preventDefault();
            setBusy(true);
            setError("");
            const fd = new FormData(e.currentTarget);
            try {
              await api<User>(
                "/api/auth/login",
                json("POST", Object.fromEntries(fd)),
              );
              // Verify that the browser accepted the cookie before entering the app.
              try {
                onLogin(await api<User>("/api/me"));
              } catch {
                throw new Error(
                  "登录会话未能保存，请检查 Cookie 设置及 PUBLIC_URL 的 HTTP/HTTPS 配置。",
                );
              }
            } catch (e) {
              setError((e as Error).message);
            } finally {
              setBusy(false);
            }
          }}
        >
          <div className="eyebrow">WELCOME BACK</div>
          <h2>登录工作空间</h2>
          <p>管理你的搜索服务与 API 访问。</p>
          <label>
            邮箱地址
            <input
              type="email"
              name="email"
              placeholder="you@company.com"
              autoComplete="username"
              required
            />
          </label>
          <label>
            密码
            <input
              name="password"
              type="password"
              placeholder="输入你的密码"
              autoComplete="current-password"
              required
              maxLength={72}
            />
          </label>
          {error && <div className="error">{error}</div>}
          <button className="button primary full" disabled={busy}>
            {busy ? (
              <LoaderCircle className="spin" size={17} />
            ) : (
              <>
                登录
                <ArrowRight size={17} />
              </>
            )}
          </button>
          <div className="login-note">
            <ShieldCheck size={15} />
            账号由管理员开通，暂无公开注册。
          </div>
        </form>
        <div className="login-copyright">
          © {new Date().getFullYear()} DeskSearch. Built for discovery.
        </div>
      </div>
    </div>
  );
}
