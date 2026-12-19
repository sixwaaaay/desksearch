package httpapi

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"desksearch/internal/search"
)

func (s *Server) doSearch(w http.ResponseWriter, r *http.Request, protocol string, console bool) {
	var in struct {
		search.Request
		Count              *int    `json:"count"`
		TextQuery          string  `json:"text_query"`
		Limit              *int    `json:"limit"`
		EnablePageCrawling bool    `json:"enable_page_crawling"`
		OriQuestion        *string `json:"ori_question"`
		Localization       string  `json:"localization"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.OriQuestion != nil && (utf8.RuneCountInString(*in.OriQuestion) < 1 || utf8.RuneCountInString(*in.OriQuestion) > 10000) {
		fail(w, 400, "invalid_request_error", "ori_question must contain 1..10000 characters")
		return
	}
	q := in.Request
	if in.Count != nil {
		q.Count = *in.Count
		if q.Count == 0 {
			fail(w, 400, "invalid_request_error", "count must be positive")
			return
		}
	}
	max := 50
	if protocol == "kimi" {
		q.Query = in.TextQuery
		q.NeedContent = in.EnablePageCrawling
		q.Count = 5
		max = 20
		if in.Limit != nil {
			q.Count = *in.Limit
			if q.Count == 0 {
				fail(w, 400, "invalid_request_error", "limit must be positive")
				return
			}
		}
	}
	if e := search.Validate(&q, max); e != nil {
		fail(w, 400, "invalid_request_error", e.Error())
		return
	}
	// Tavily returns at most 20 results. count is an upper bound, not a guarantee.
	if q.Count > 20 {
		q.Count = 20
	}
	if !s.reserve(w, r, protocol, "search", console) {
		return
	}
	start := time.Now()
	out, e := s.Provider.Search(r.Context(), q)
	if e != nil {
		s.providerError(w, r, start, e)
		return
	}
	s.finish(r, start, 200, len(out.Results), out.Credits, "")
	switch protocol {
	case "kimi":
		results := []map[string]any{}
		for _, v := range out.Results {
			results = append(results, map[string]any{"site_name": v.SiteName, "title": v.Title, "url": v.URL, "snippet": v.Snippet, "content": v.Content, "date": v.Date, "icon": "", "mime": "text/html"})
		}
		respond(w, 200, map[string]any{"search_results": results})
	case "deepseek":
		results := []map[string]any{}
		for _, v := range out.Results {
			var date any
			if v.Date != "" {
				date = v.Date
			}
			results = append(results, map[string]any{"rerank_score": v.Score * 3, "title": v.Title, "url": v.URL, "snippet": v.Snippet, "summary": v.Summary, "content": v.Content, "site_name": v.SiteName, "site_icon": nil, "date": date, "authority": -1})
		}
		respond(w, 200, map[string]any{"results": results})
	default:
		respond(w, 200, out)
	}
}
func (s *Server) doFetch(w http.ResponseWriter, r *http.Request, protocol string, console bool) {
	var in struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &in) {
		return
	}
	if e := search.ValidateURL(in.URL); e != nil {
		if se, ok := e.(*search.Error); ok {
			fail(w, se.Status, se.Code, se.Message)
		}
		return
	}
	if !s.reserve(w, r, protocol, "fetch", console) {
		return
	}
	start := time.Now()
	out, e := s.Provider.Fetch(r.Context(), in.URL)
	if e != nil {
		s.providerError(w, r, start, e)
		return
	}
	s.finish(r, start, 200, 1, out.Credits, "")
	if protocol == "kimi" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(out.Content))
		return
	}
	respond(w, 200, out)
}

// Alpha is a standalone tool API. It has no model, chat or Responses API dependency.
// The action schema is adapted to the client wire contract in alpha.go.
func trimLines(content string, start, count int) ([]string, int) {
	lines := strings.Split(content, "\n")
	total := len(lines)
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	if count <= 0 || count > 200 {
		count = 200
	}
	end := min(start+count, total)
	return lines[start:end], total
}
