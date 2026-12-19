import { useState } from "react";
import { Code2, ShieldCheck } from "lucide-react";
import { Code } from "../components/ui";

export function Docs() {
  const [tab, setTab] = useState("deepseek");
  const base = location.origin;
  const examples: Record<string, string> = {
    deepseek: `curl -X POST '${base}/v1/tools/search' \\\n  -H 'Authorization: Bearer <DESKSEARCH_API_KEY>' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"query":"Go PostgreSQL best practices","count":5,"need_content":false}'`,
    kimi: `[services.moonshot_search]\nbase_url = "${base}/kimi/search"\napi_key = "<DESKSEARCH_API_KEY>"\n\n[services.moonshot_fetch]\nbase_url = "${base}/kimi/fetch"\napi_key = "<DESKSEARCH_API_KEY>"`,
    alpha: `curl -X POST '${base}/v1/alpha/search' \\\n  -H 'Authorization: Bearer <DESKSEARCH_API_KEY>' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"commands":{"search_query":[{"q":"Go release notes"}],"response_length":"medium"}}'`,
    native: `curl -X POST '${base}/v1/fetch' \\\n  -H 'Authorization: Bearer <DESKSEARCH_API_KEY>' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"url":"https://go.dev/doc/"}'`,
  };
  return (
    <div className="docs-layout">
      <section className="card">
        <div className="card-title">
          <div>
            <h2>快速接入</h2>
            <p>使用本站创建的 API Key，服务端自动完成上游凭据隔离。</p>
          </div>
          <Code2 size={20} />
        </div>
        <div className="docs-body">
          <div className="tabs">
            {[
              ["deepseek", "DeepSeek"],
              ["kimi", "Kimi Code"],
              ["alpha", "Alpha Search"],
              ["native", "原生 Fetch"],
            ].map(([k, v]) => (
              <button
                key={k}
                className={tab === k ? "selected" : ""}
                onClick={() => setTab(k)}
              >
                {v}
              </button>
            ))}
          </div>
          <Code value={examples[tab]} />
          {tab === "alpha" && (
            <p className="muted">
              独立搜索工具接口，支持
              search_query、open、find。无需模型服务。其他工具操作返回明确的
              unsupported_operation。
            </p>
          )}
          <h3>接口一览</h3>
          <table>
            <thead>
              <tr>
                <th>端点</th>
                <th>用途</th>
              </tr>
            </thead>
            <tbody>
              {[
                ["/v1/search", "统一搜索 JSON"],
                ["/v1/fetch", "统一网页正文 JSON"],
                ["/v1/tools/search", "DeepSeek 搜索兼容"],
                ["/v1/tools/fetch", "DeepSeek 抓取兼容"],
                ["/kimi/search", "Kimi 原生搜索覆盖"],
                ["/kimi/fetch", "Kimi Markdown 网页读取"],
                ["/v1/alpha/search", "独立 Alpha Search 工具适配"],
              ].map(([p, v]) => (
                <tr key={p}>
                  <td>
                    <code>POST {p}</code>
                  </td>
                  <td>{v}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <h3>额度、隐私与错误</h3>
          <p>
            每个通过鉴权和限流的请求消耗 1
            次每日额度；上游失败也会消耗。参数校验、鉴权、限流拒绝不消耗。Alpha
            批量操作每次最多 4 项，共消耗 1 次网关额度，上游成本单独记录。
          </p>
          <p>
            调用日志不存储搜索词、URL 或正文。Alpha 引用仅临时保存 URL，1
            小时后失效，由 cleanup 命令清除。上游可能按其隐私政策处理查询。搜索
            count 范围 1–50，当前 Tavily 最多返回 20
            条；本地化和原始问题不参与上游排序，搜索语法由上游解释。
          </p>
          <Code
            value={
              "400 参数错误  ·  401 凭据无效 / 权限不足\n402 每日额度耗尽  ·  429 请求过于频繁（Retry-After）\n502 上游错误  ·  503 上游未配置 / 限流  ·  504 上游超时"
            }
          />
          <p className="muted">
            完整字段定义与部署说明见项目 docs/ 和 README.md。
          </p>
        </div>
      </section>
      <aside className="doc-aside">
        <div className="card">
          <span className="small-icon">
            <ShieldCheck size={20} />
          </span>
          <h3>安全，从第一行开始</h3>
          <p>
            在服务端使用环境变量保存密钥，为每个应用创建独立凭据，并仅授予必要权限。
          </p>
          <hr />
          <h4>基础地址</h4>
          <code>{base}</code>
          <h4>鉴权方式</h4>
          <code>Authorization: Bearer ds_…</code>
          <h4>响应关联</h4>
          <code>X-Request-ID</code>
        </div>
      </aside>
    </div>
  );
}
