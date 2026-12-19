# 协议范围

本项目仅提供搜索工具服务。没有 `/v1/chat/completions`、`/v1/responses`、模型列表、模型 API Key 或生成过程。

## 原生

`POST /v1/search` 输入 query、count（默认 10，1–50）、need_content、search_depth（basic/advanced）、topic（general/news/finance）、time_range（day/week/month/year）、include_domains/exclude_domains（各最多 20 个纯域名）。实际返回不超过 Tavily 的 20 条。返回统一 query/results，结果含 title/url/snippet/summary/content/score/site_name/date。

`POST /v1/fetch` 输入 url，返回 url/title/content。Tavily 未返回正文时为 404，不生成占位正文。

所有接口需 `Authorization: Bearer ds_…` 和 `Content-Type: application/json`。错误结构为 `{"error":{"message":"...","type":"...","param":null,"code":"..."}}`。

## DeepSeek

`POST /v1/tools/search` 的 count 范围、need_content、未知字段忽略和结果字段按官方 Search API 适配；`need_content=false` 时 content 恒为空字符串。ori_question/localization 接受但当前上游不使用，**不承诺 DeepSeek 的搜索质量或所有搜索操作符语义**。Tavily 的 score 被缩放到 0–3 的 rerank_score，只是相关性映射；authority=-1，site_icon=null，日期未知时 null，不捏造权威性。

`POST /v1/tools/fetch` 返回 title/content，额外提供 url，供支持忽略未知字段的客户端使用。抓取由 Tavily extract 执行，不是 DeepSeek 原生抓取索引。

参数错误 400；Key 无效、吊销、过期或缺少 scope 为 401；日额度耗尽 402；明显不安全 URL 为 403；正文缺失 404；超限 413；非 JSON 415；分钟限流 429（Retry-After）；上游失败 502，上游未配置/429 为 503，上游超时 504。与 DeepSeek 的精确错误状态并非每种情况一一相同，上游不能提供的细分原因不伪造。

来源：[DeepSeek 搜索与抓取](https://api-docs.deepseek.com/zh-cn/guides/search.md)。

## Kimi Code

`POST /kimi/search` 使用 text_query、limit（默认 5，1–20）、enable_page_crawling，返回 search_results，每项含 site_name/title/url/snippet/content/date/icon/mime。timeout_seconds 接受但实际超时受服务器 UPSTREAM_TIMEOUT 控制。

`POST /kimi/fetch` 输入 url，返回 `text/markdown; charset=utf-8` 纯 Markdown，不包 JSON。

来源：[Kimi SearchWeb](https://github.com/MoonshotAI/kimi-cli/blob/main/src/kimi_cli/tools/web/search.py)、[FetchURL](https://github.com/MoonshotAI/kimi-cli/blob/main/src/kimi_cli/tools/web/fetch.py)。

## Alpha Search 独立工具

核对来源：[OpenAI Codex SearchRequest/SearchResponse](https://github.com/openai/codex/blob/main/codex-rs/codex-api/src/search.rs)（2026-12-19）。这是公开客户端结构，不表示 OpenAI 提供稳定公开 API 或保证所有未来版本兼容。

请求 envelope 中使用 commands，接受并忽略客户端附带的 id/model/reasoning/input/max_output_tokens 等字段；它们不参与任何模型调用。commands 必须存在且包含 1–4 个支持的操作：

- search_query: [{q, recency?, domains?}]。short/medium 最多 5 条/查询，long 最多 10 条。recency 向 Tavily day/week/month/year 粗粒度区间映射，并非精确天数。
- open: [{ref_id, lineno?}]。URL 或本服务签发且属于当前用户的 dsref；最多展示 200 行。
- find: [{ref_id, pattern}]。大小写不敏感的字面子串查找，不执行正则；最多返回 50 个匹配行。

settings.filters.allowed_domains/blocked_domains 转发为供应商域名过滤；query 自带 domains 与 allowed_domains 取约束交集，冲突时拒绝。settings.external_web_access 仅支持 true/live，其他模式返回 unsupported_operation。用户位置、搜索上下文大小等供应商不支持的可选 hints 不生效；不把域名 hint 当成安全访问控制，抓取 URL 安全仍由独立检查与可信供应商保证。

返回：

```json
{
  "encrypted_output": null,
  "output": "标题 (https://example.com)\n【dsref_...】\n摘要\n",
  "results": [
    {"type":"search_result","ref_id":"dsref_...","title":"标题","url":"https://example.com","snippet":"摘要"}
  ]
}
```

官方客户端将 results 视为 opaque JSON DTO；本服务的结构化 DTO 使用自己的 result type，不伪装官方内部索引元数据。output 可直接被工具调用方阅读。encrypted_output 为空，引用依靠服务端用户隔离的短期 URL 记录，客户端应在过期后重新搜索。

不支持 image_query、literature_search_query、click、screenshot、finance、weather、sports、time；非空调用会明确报错。该端点不包含模型推理或自动选择工具步骤，也不自动配置用户的 Codex/Kimi 本地客户端。
