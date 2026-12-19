package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"desksearch/internal/search"
)

type alphaQuery struct {
	Q       string   `json:"q"`
	Recency *int     `json:"recency"`
	Domains []string `json:"domains"`
}
type alphaOpen struct {
	RefID  string `json:"ref_id"`
	LineNo *int   `json:"lineno"`
}
type alphaFind struct {
	RefID   string `json:"ref_id"`
	Pattern string `json:"pattern"`
}
type alphaCommands struct {
	Search         []alphaQuery `json:"search_query"`
	Open           []alphaOpen  `json:"open"`
	Find           []alphaFind  `json:"find"`
	ResponseLength string       `json:"response_length"`
}

// Alpha accepts the standalone Codex SearchCommands envelope, not model requests.
// Results include a readable output and structured source records. References are
// user-scoped PostgreSQL entries so opens/finds work across multiple instances.
func (s *Server) alpha(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		Commands json.RawMessage `json:"commands"`
		Settings struct {
			Filters struct {
				Allowed []string `json:"allowed_domains"`
				Blocked []string `json:"blocked_domains"`
			} `json:"filters"`
			ExternalWebAccess json.RawMessage `json:"external_web_access"`
		} `json:"settings"`
	}
	if !decode(w, r, &raw) {
		return
	}
	if len(raw.Commands) == 0 || string(raw.Commands) == "null" {
		fail(w, 400, "invalid_request_error", "commands is required")
		return
	}
	if len(raw.Settings.ExternalWebAccess) > 0 {
		v := string(raw.Settings.ExternalWebAccess)
		if v != "null" && v != "true" && v != `"live"` {
			fail(w, 400, "unsupported_operation", "only live web access is supported")
			return
		}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw.Commands, &fields) != nil {
		fail(w, 400, "invalid_request_error", "commands must be an object")
		return
	}
	for k, v := range fields {
		if k != "search_query" && k != "open" && k != "find" && k != "response_length" && string(v) != "null" && string(v) != "[]" {
			fail(w, 400, "unsupported_operation", "supported Alpha commands are search_query, open and find")
			return
		}
	}
	var cmd alphaCommands
	if json.Unmarshal(raw.Commands, &cmd) != nil {
		fail(w, 400, "invalid_request_error", "invalid commands")
		return
	}
	n := len(cmd.Search) + len(cmd.Open) + len(cmd.Find)
	if n < 1 || n > 4 {
		fail(w, 400, "invalid_request_error", "provide 1..4 operations per request")
		return
	}
	if cmd.ResponseLength != "" && cmd.ResponseLength != "short" && cmd.ResponseLength != "medium" && cmd.ResponseLength != "long" {
		fail(w, 400, "invalid_request_error", "invalid response_length")
		return
	}
	queries := make([]search.Request, len(cmd.Search))
	for i, q := range cmd.Search {
		domains := q.Domains
		if len(raw.Settings.Filters.Allowed) > 0 {
			if len(domains) == 0 {
				domains = raw.Settings.Filters.Allowed
			} else {
				filtered := []string{}
				for _, d := range domains {
					for _, allowed := range raw.Settings.Filters.Allowed {
						if strings.EqualFold(d, allowed) || strings.HasSuffix(strings.ToLower(d), "."+strings.ToLower(allowed)) {
							filtered = append(filtered, d)
							break
						}
					}
				}
				if len(filtered) == 0 {
					fail(w, 400, "invalid_request_error", "query domains conflict with allowed_domains")
					return
				}
				domains = filtered
			}
		}
		queries[i] = search.Request{Query: q.Q, Count: 5, IncludeDomains: domains, ExcludeDomains: raw.Settings.Filters.Blocked}
		if cmd.ResponseLength == "long" {
			queries[i].Count = 10
		}
		if q.Recency != nil {
			switch {
			case *q.Recency < 1:
				fail(w, 400, "invalid_request_error", "recency must be positive")
				return
			case *q.Recency <= 1:
				queries[i].TimeRange = "day"
			case *q.Recency <= 7:
				queries[i].TimeRange = "week"
			case *q.Recency <= 31:
				queries[i].TimeRange = "month"
			default:
				queries[i].TimeRange = "year"
			}
		}
		if e := search.Validate(&queries[i], 20); e != nil {
			fail(w, 400, "invalid_request_error", e.Error())
			return
		}
	}
	scopes := []string{}
	op := "fetch"
	if len(cmd.Search) > 0 {
		scopes = append(scopes, "search")
		op = "search"
	}
	if len(cmd.Open)+len(cmd.Find) > 0 {
		scopes = append(scopes, "fetch")
	}
	token := bearer(r)
	if token == "" {
		fail(w, 401, "authentication_error", "a DeskSearch Bearer key is required")
		return
	}
	user, e := s.DB.KeyUser(r.Context(), token, scopes)
	if e != nil {
		fail(w, 401, "authentication_error", "invalid key or missing operation scope")
		return
	}
	resolve := func(ref string) (string, error) {
		if strings.HasPrefix(ref, "dsref_") {
			url, e := s.DB.ResolveRef(r.Context(), user, ref)
			if e != nil {
				return "", search.Invalid("reference is missing or expired")
			}
			if e := search.ValidateURL(url); e != nil {
				return "", e
			}
			return url, nil
		}
		if e := search.ValidateURL(ref); e != nil {
			return "", e
		}
		return ref, nil
	}
	openURLs := make([]string, len(cmd.Open))
	findURLs := make([]string, len(cmd.Find))
	for i, v := range cmd.Open {
		if v.LineNo != nil && *v.LineNo < 0 {
			fail(w, 400, "invalid_request_error", "lineno must not be negative")
			return
		}
		u, e := resolve(v.RefID)
		if e != nil {
			fail(w, 400, "invalid_request_error", e.Error())
			return
		}
		openURLs[i] = u
	}
	for i, v := range cmd.Find {
		if strings.TrimSpace(v.Pattern) == "" || len(v.Pattern) > 1000 {
			fail(w, 400, "invalid_request_error", "pattern must contain 1..1000 bytes")
			return
		}
		u, e := resolve(v.RefID)
		if e != nil {
			fail(w, 400, "invalid_request_error", e.Error())
			return
		}
		findURLs[i] = u
	}
	if !s.reserve(w, r, "alpha", op, false) {
		return
	}
	start := time.Now()
	credits := 0.0
	count := 0
	upstreamError := func(e error) {
		s.providerError(w, r, start, e)
		if credits > 0 {
			var p *search.Error
			status, code := 502, "upstream_error"
			if errors.As(e, &p) {
				status, code = p.Status, p.Code
			}
			s.finish(r, start, status, count, credits, code)
		}
	}
	var output strings.Builder
	results := []map[string]any{}
	ctx, cancel := context.WithTimeout(r.Context(), s.Config.UpstreamTimeout)
	defer cancel()
	for _, q := range queries {
		out, e := s.Provider.Search(ctx, q)
		if e != nil {
			upstreamError(e)
			return
		}
		credits += out.Credits
		for _, v := range out.Results {
			ref, e := s.DB.SaveRef(ctx, user, v.URL)
			if e != nil {
				s.finish(r, start, 503, count, credits, "database_unavailable")
				s.internal(w, r, e)
				return
			}
			fmt.Fprintf(&output, "%s (%s)\n【%s】\n%s\n\n", v.Title, v.URL, ref, v.Snippet)
			results = append(results, map[string]any{"type": "search_result", "ref_id": ref, "title": v.Title, "url": v.URL, "snippet": v.Snippet})
			count++
		}
	}
	for i, v := range cmd.Open {
		page, e := s.Provider.Fetch(ctx, openURLs[i])
		if e != nil {
			upstreamError(e)
			return
		}
		credits += page.Credits
		line := 0
		if v.LineNo != nil {
			line = *v.LineNo
		}
		lines, total := trimLines(page.Content, line, 200)
		ref, e := s.DB.SaveRef(ctx, user, page.URL)
		if e != nil {
			s.finish(r, start, 503, count, credits, "database_unavailable")
			s.internal(w, r, e)
			return
		}
		fmt.Fprintf(&output, "%s (%s)\n【%s】 Total lines: %d\n", page.Title, page.URL, ref, total)
		for j, text := range lines {
			fmt.Fprintf(&output, "L%d: %s\n", line+j, text)
		}
		results = append(results, map[string]any{"type": "open_result", "ref_id": ref, "url": page.URL, "title": page.Title, "content": strings.Join(lines, "\n"), "total_lines": total, "lineno": line})
		count++
	}
	for i, v := range cmd.Find {
		page, e := s.Provider.Fetch(ctx, findURLs[i])
		if e != nil {
			upstreamError(e)
			return
		}
		credits += page.Credits
		matches := []map[string]any{}
		fmt.Fprintf(&output, "Find %q in %s\n", v.Pattern, page.URL)
		for line, text := range strings.Split(page.Content, "\n") {
			if strings.Contains(strings.ToLower(text), strings.ToLower(v.Pattern)) {
				matches = append(matches, map[string]any{"lineno": line, "text": text})
				fmt.Fprintf(&output, "L%d: %s\n", line, text)
				if len(matches) >= 50 {
					break
				}
			}
		}
		results = append(results, map[string]any{"type": "find_result", "url": page.URL, "pattern": v.Pattern, "matches": matches})
		count++
	}
	s.finish(r, start, 200, count, credits, "")
	respond(w, 200, map[string]any{"output": output.String(), "results": results, "encrypted_output": nil})
}
