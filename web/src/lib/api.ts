export type User = {
  id: string;
  email: string;
  role: string;
  active: boolean;
  daily_quota: number;
  rpm: number;
  used_today: number;
  created_at: string;
};
export type Key = {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  rpm: number;
  expires_at: string | null;
  revoked_at: string | null;
  last_used_at: string | null;
};
export type Summary = {
  requests: number;
  errors: number;
  average_ms: number;
  upstream_credits: number;
  active_keys: number;
  days: { date: string; requests: number; errors: number }[];
};
export type Log = {
  id: string;
  email: string;
  key_name: string;
  protocol: string;
  operation: string;
  status: number;
  result_count: number;
  duration_ms: number;
  created_at: string;
  error_code: string;
};
export type System = {
  provider: string;
  base_url: string;
  configured: boolean;
  timeout: string;
  retention_days: number;
  config_source: string;
  database: string;
  version: string;
};
export class ApiError extends Error {
  constructor(
    message: string,
    public status: number,
  ) {
    super(message);
  }
}
export async function api<T>(
  path: string,
  options: RequestInit = {},
): Promise<T> {
  const res = await fetch(path, {
    credentials: "same-origin",
    ...options,
    headers: { "Content-Type": "application/json", ...options.headers },
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    if (res.status === 401 && path !== "/api/auth/login")
      window.dispatchEvent(new Event("desksearch:session-expired"));
    const message =
      data?.error?.code === "origin_rejected"
        ? "当前浏览器地址与服务 PUBLIC_URL 不一致，请使用配置的地址登录。"
        : data?.error?.message || `请求失败 (${res.status})`;
    throw new ApiError(message, res.status);
  }
  if (data === null)
    throw new ApiError("服务返回了无效响应，请检查反向代理配置。", res.status);
  return data;
}
export const json = (method: string, body: unknown): RequestInit => ({
  method,
  body: JSON.stringify(body),
});
export const number = (n: number | undefined) =>
  new Intl.NumberFormat("en-US").format(n || 0);
export const date = (v: string | null) =>
  v ? new Date(v).toLocaleString("zh-CN", { hour12: false }) : "—";
