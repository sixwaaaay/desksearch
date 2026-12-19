import { useEffect, useState, type ReactNode } from "react";
import { Check, Copy, ExternalLink, Search, X } from "lucide-react";
import { number, date, type Summary, type Log } from "../lib/api";

export function Metric({
  label,
  value,
  unit,
  icon,
  footer,
}: {
  label: string;
  value: string;
  unit: string;
  icon: ReactNode;
  footer: string;
}) {
  return (
    <div className="card metric">
      <div className="metric-label">
        {label}
        <span>{icon}</span>
      </div>
      <div className="metric-value">
        {value}
        <small>{unit}</small>
      </div>
      <div className="metric-footer">{footer}</div>
    </div>
  );
}
export function Chart({ summary }: { summary: Summary | null }) {
  const days =
    summary?.days ||
    Array.from({ length: 7 }, (_, i) => ({
      date: `— ${i + 1}`,
      requests: 0,
      errors: 0,
    }));
  const max = Math.max(4, ...days.map((x) => x.requests));
  const points = days
    .map((x, i) => `${60 + i * 90},${172 - (x.requests / max) * 132}`)
    .join(" ");
  return (
    <div className="chart">
      <svg viewBox="0 0 650 215" role="img" aria-label="过去七天请求趋势">
        <defs>
          <linearGradient id="area" x1="0" x2="0" y1="0" y2="1">
            <stop offset="0%" stopColor="#39bd8d" stopOpacity=".19" />
            <stop offset="100%" stopColor="#39bd8d" stopOpacity="0" />
          </linearGradient>
        </defs>
        {[0, 1, 2, 3, 4].map((i) => (
          <g key={i}>
            <line
              x1="45"
              x2="617"
              y1={172 - i * 33}
              y2={172 - i * 33}
              stroke="#edf0ee"
              strokeDasharray="3 5"
            />
            <text
              x="32"
              y={176 - i * 33}
              textAnchor="end"
              className="chart-text"
            >
              {Math.round((max * i) / 4)}
            </text>
          </g>
        ))}
        <polygon points={`60,172 ${points} 600,172`} fill="url(#area)" />
        <polyline
          points={points}
          fill="none"
          stroke="#299773"
          strokeWidth="2.5"
          strokeLinejoin="round"
        />
        {days.map((d, i) => (
          <g key={d.date}>
            <circle
              cx={60 + i * 90}
              cy={172 - (d.requests / max) * 132}
              r="3.5"
              fill="#299773"
              stroke="white"
              strokeWidth="2"
            >
              <title>
                {d.date}: {d.requests} 次请求
              </title>
            </circle>
            <text
              x={60 + i * 90}
              y="203"
              textAnchor="middle"
              className="chart-text"
            >
              {d.date}
            </text>
          </g>
        ))}
      </svg>
    </div>
  );
}
export function LogTable({
  logs,
  showUser = false,
}: {
  logs: Log[];
  showUser?: boolean;
}) {
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr>
            <th>请求 / 协议</th>
            {showUser && <th>用户</th>}
            <th>API 密钥</th>
            <th>状态</th>
            <th>结果数</th>
            <th>响应时间</th>
            <th>调用时间</th>
          </tr>
        </thead>
        <tbody>
          {logs.map((l) => (
            <tr key={l.id}>
              <td>
                <div className="operation">
                  <span className="op-icon">
                    {l.operation === "fetch" ? (
                      <ExternalLink size={13} />
                    ) : (
                      <Search size={13} />
                    )}
                  </span>
                  <strong>{l.operation}</strong>
                  <span className="tag">{l.protocol}</span>
                </div>
                <code className="request-id">{l.id.slice(0, 14)}</code>
              </td>
              {showUser && <td>{l.email}</td>}
              <td>{l.key_name}</td>
              <td>
                <span
                  title={l.error_code}
                  className={
                    "badge " +
                    (l.status === 200
                      ? "success"
                      : l.status === 0
                        ? "neutral"
                        : "warning")
                  }
                >
                  <i />
                  {l.status === 0
                    ? "处理中"
                    : l.status === 200
                      ? "200 OK"
                      : l.status}
                </span>
              </td>
              <td>{l.result_count}</td>
              <td className="mono">
                {number(l.duration_ms)} <span className="muted">ms</span>
              </td>
              <td className="muted">{date(l.created_at)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {!logs.length && (
        <Empty
          title="还没有请求记录"
          detail="在搜索实验室发起查询，或使用 API Key 调用服务后，记录会显示在这里。"
        />
      )}
    </div>
  );
}
export function Empty({ title, detail }: { title: string; detail: string }) {
  return (
    <div className="empty">
      <div>
        <Search size={23} />
      </div>
      <h3>{title}</h3>
      <p>{detail}</p>
    </div>
  );
}
export function Code({ value }: { value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="code-block">
      <pre>{value}</pre>
      <button
        title="复制代码"
        className="copy"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value);
            setCopied(true);
            setTimeout(() => setCopied(false), 2000);
          } catch {
            setCopied(false);
          }
        }}
      >
        {copied ? <Check size={15} /> : <Copy size={15} />}
      </button>
    </div>
  );
}
export function Modal({
  title,
  close,
  children,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
}) {
  useEffect(() => {
    const h = (e: KeyboardEvent) => {
      if (e.key === "Escape") close();
    };
    document.addEventListener("keydown", h);
    return () => document.removeEventListener("keydown", h);
  }, [close]);
  return (
    <div
      className="modal-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) close();
      }}
    >
      <section
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className="modal"
      >
        <div className="card-title">
          <h2>{title}</h2>
          <button className="icon-button" aria-label="关闭" onClick={close}>
            <X size={19} />
          </button>
        </div>
        <div className="modal-body">{children}</div>
      </section>
    </div>
  );
}
