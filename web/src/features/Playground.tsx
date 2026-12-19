import { useState } from "react";
import { ExternalLink, LoaderCircle, Search } from "lucide-react";
import { api, json } from "../lib/api";
import { Code, Empty } from "../components/ui";

export function Playground() {
  const [mode, setMode] = useState("search"),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [data, setData] = useState<any>(null),
    [raw, setRaw] = useState(false),
    [elapsed, setElapsed] = useState(0);
  return (
    <div className="playground-grid">
      <section className="card playground-form">
        <div className="tabs">
          <button
            className={mode === "search" ? "selected" : ""}
            onClick={() => {
              setMode("search");
              setData(null);
            }}
          >
            网页搜索
          </button>
          <button
            className={mode === "fetch" ? "selected" : ""}
            onClick={() => {
              setMode("fetch");
              setData(null);
            }}
          >
            网页读取
          </button>
        </div>
        <form
          key={mode}
          onSubmit={async (e) => {
            e.preventDefault();
            const fd = new FormData(e.currentTarget);
            setBusy(true);
            setError("");
            const start = performance.now();
            try {
              setData(
                await api(
                  "/api/playground/" + mode,
                  json(
                    "POST",
                    mode === "search"
                      ? {
                          query: fd.get("query"),
                          count: Number(fd.get("count")),
                          search_depth: fd.get("depth"),
                          need_content: fd.get("content") === "on",
                        }
                      : { url: fd.get("url") },
                  ),
                ),
              );
              setElapsed(Math.round(performance.now() - start));
            } catch (e) {
              setError((e as Error).message);
            } finally {
              setBusy(false);
            }
          }}
        >
          {mode === "search" ? (
            <>
              <label>
                搜索内容
                <textarea
                  name="query"
                  placeholder="搜索任何你想了解的内容…"
                  rows={5}
                  maxLength={10000}
                  required
                />
              </label>
              <div className="form-row">
                <label>
                  结果数量
                  <input
                    type="number"
                    name="count"
                    min="1"
                    max="20"
                    defaultValue="5"
                    required
                  />
                </label>
                <label>
                  搜索深度
                  <select name="depth">
                    <option value="basic">Basic · 标准</option>
                    <option value="advanced">Advanced · 深入</option>
                  </select>
                </label>
              </div>
              <label className="checkbox">
                <input name="content" type="checkbox" />
                包含网页正文
              </label>
            </>
          ) : (
            <label>
              网页地址
              <input
                name="url"
                type="url"
                placeholder="https://example.com/article"
                required
              />
            </label>
          )}
          {error && <div className="error">{error}</div>}
          <button disabled={busy} className="button primary full">
            {busy ? (
              <LoaderCircle className="spin" size={16} />
            ) : (
              <Search size={16} />
            )}{" "}
            {busy
              ? "正在请求上游…"
              : mode === "search"
                ? "执行搜索"
                : "读取网页"}
          </button>
          <p className="muted tiny">
            每个被接受的请求消耗 1 次额度，包含上游失败。参数错误不扣额度。
          </p>
        </form>
      </section>
      <section className="card result-panel">
        <div className="card-title">
          <h2>
            返回结果{" "}
            {data && (
              <span className="count-badge">{data.results?.length || 1}</span>
            )}
          </h2>
          <div className="result-actions">
            {data && <span className="muted tiny">{elapsed} ms</span>}
            <button
              className={"tag-button " + (raw ? "selected" : "")}
              onClick={() => setRaw(!raw)}
            >
              JSON
            </button>
          </div>
        </div>
        {busy ? (
          <div className="empty">
            <LoaderCircle className="spin" />
            <h3>正在探索网络…</h3>
            <p>搜索结果由上游服务实时提供。</p>
          </div>
        ) : !data ? (
          <Empty
            title="从一个好问题开始"
            detail="输入搜索词或网页地址，查看统一接口的真实返回结果。"
          />
        ) : raw ? (
          <Code value={JSON.stringify(data, null, 2)} />
        ) : data.results ? (
          <div className="results">
            {data.results.map((v: any, i: number) => (
              <article key={i}>
                <div className="result-domain">
                  <span>{String(i + 1).padStart(2, "0")}</span>
                  {v.site_name}
                </div>
                <a href={v.url} target="_blank" rel="noreferrer">
                  {v.title || v.url}
                  <ExternalLink size={13} />
                </a>
                <p>{v.snippet}</p>
                {v.content && (
                  <details>
                    <summary>查看正文</summary>
                    <pre>{v.content}</pre>
                  </details>
                )}
              </article>
            ))}
            {!data.results.length && (
              <Empty title="没有找到匹配结果" detail="试试更具体的搜索词。" />
            )}
          </div>
        ) : (
          <article className="fetch-result">
            <h3>{data.title || "网页正文"}</h3>
            <pre>{data.content}</pre>
          </article>
        )}
      </section>
    </div>
  );
}
