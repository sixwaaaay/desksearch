// Package search is the provider-independent search domain and Tavily adapter.
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type Request struct {
	Query          string   `json:"query"`
	Count          int      `json:"count"`
	NeedContent    bool     `json:"need_content"`
	Depth          string   `json:"search_depth"`
	Topic          string   `json:"topic"`
	TimeRange      string   `json:"time_range,omitempty"`
	IncludeDomains []string `json:"include_domains,omitempty"`
	ExcludeDomains []string `json:"exclude_domains,omitempty"`
}
type Result struct {
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	Snippet  string  `json:"snippet"`
	Summary  string  `json:"summary"`
	Content  string  `json:"content"`
	Score    float64 `json:"score"`
	SiteName string  `json:"site_name"`
	Date     string  `json:"date"`
}
type Response struct {
	Query   string   `json:"query"`
	Results []Result `json:"results"`
	Credits float64  `json:"-"`
}
type Page struct {
	URL     string  `json:"url"`
	Title   string  `json:"title"`
	Content string  `json:"content"`
	Credits float64 `json:"-"`
}
type Provider interface {
	Search(context.Context, Request) (Response, error)
	Fetch(context.Context, string) (Page, error)
	Configured() bool
}
type Error struct {
	Status        int
	Code, Message string
}

func (e *Error) Error() string     { return e.Message }
func Invalid(message string) error { return &Error{400, "invalid_request_error", message} }

func Validate(r *Request, max int) error {
	r.Query = strings.TrimSpace(r.Query)
	if utf8.RuneCountInString(r.Query) < 1 || utf8.RuneCountInString(r.Query) > 10000 {
		return Invalid("query must contain 1..10000 characters")
	}
	if r.Count == 0 {
		r.Count = 10
	}
	if r.Count < 1 || r.Count > max {
		return Invalid("count is outside the supported range")
	}
	if r.Depth == "" {
		r.Depth = "basic"
	}
	if r.Depth != "basic" && r.Depth != "advanced" {
		return Invalid("search_depth must be basic or advanced")
	}
	if r.Topic == "" {
		r.Topic = "general"
	}
	if r.Topic != "general" && r.Topic != "news" && r.Topic != "finance" {
		return Invalid("unsupported topic")
	}
	switch r.TimeRange {
	case "", "day", "week", "month", "year":
	default:
		return Invalid("invalid time_range")
	}
	for _, list := range [][]string{r.IncludeDomains, r.ExcludeDomains} {
		if len(list) > 20 {
			return Invalid("too many domain filters")
		}
		for _, d := range list {
			if len(d) > 253 || !strings.Contains(d, ".") || strings.ContainsAny(d, "/:@?# \t\r\n") {
				return Invalid("domain filters must contain host names only")
			}
		}
	}
	return nil
}
func ValidateURL(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 8192 || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return Invalid("url must be a public HTTP(S) URL without credentials")
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, e := netip.ParseAddr(h); e == nil {
		a = a.Unmap()
		if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
			return &Error{403, "unsafe_url", "private addresses are not allowed"}
		}
	} else if !strings.Contains(h, ".") || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return &Error{403, "unsafe_url", "private host names are not allowed"}
	}
	if u.Port() != "" && u.Port() != "80" && u.Port() != "443" {
		return &Error{403, "unsafe_url", "only standard web ports are allowed"}
	}
	return nil
}

type Tavily struct {
	BaseURL, APIKey string
	Client          *http.Client
}

func NewTavily(base, key string, timeout time.Duration) *Tavily {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = 100
	t.MaxIdleConnsPerHost = 20
	t.ResponseHeaderTimeout = timeout
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &Tavily{base, key, &http.Client{Transport: t, Timeout: timeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (t *Tavily) Configured() bool { return t.APIKey != "" }
func (t *Tavily) call(ctx context.Context, path string, body any, out any) error {
	if !t.Configured() {
		return &Error{503, "upstream_not_configured", "search provider is not configured"}
	}
	b, e := json.Marshal(body)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, t.BaseURL+path, bytes.NewReader(b))
	if e != nil {
		return errors.New("invalid upstream URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.APIKey)
	req.Header.Set("User-Agent", "DeskSearch/1.0")
	res, e := t.Client.Do(req)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			return &Error{504, "upstream_timeout", "search provider timed out"}
		}
		return &Error{502, "upstream_unavailable", "search provider is unavailable"}
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		status := 502
		code := "upstream_error"
		if res.StatusCode == 429 {
			status = 503
			code = "upstream_rate_limited"
		}
		if res.StatusCode == 408 || res.StatusCode == 504 {
			status = 504
			code = "upstream_timeout"
		}
		return &Error{status, code, "search provider request failed"}
	}
	data, e := io.ReadAll(io.LimitReader(res.Body, 10*1024*1024+1))
	if e != nil || len(data) > 10*1024*1024 {
		return &Error{502, "upstream_invalid_response", "search provider response exceeded limits"}
	}
	if e = json.Unmarshal(data, out); e != nil {
		return &Error{502, "upstream_invalid_response", "search provider returned invalid JSON"}
	}
	return nil
}
func (t *Tavily) Search(ctx context.Context, r Request) (Response, error) {
	var raw struct {
		Results *[]struct {
			Title         string  `json:"title"`
			URL           string  `json:"url"`
			Content       string  `json:"content"`
			RawContent    *string `json:"raw_content"`
			Score         float64 `json:"score"`
			PublishedDate string  `json:"published_date"`
		} `json:"results"`
		Usage struct {
			Credits float64 `json:"credits"`
		} `json:"usage"`
	}
	// HTTP adapters cap count at the provider's limit before invoking this method.
	if r.Count > 20 {
		return Response{}, Invalid("Tavily supports at most 20 results")
	}
	request := map[string]any{"query": r.Query, "max_results": r.Count, "search_depth": r.Depth, "topic": r.Topic, "include_raw_content": r.NeedContent, "include_answer": false, "include_usage": true}
	if r.TimeRange != "" {
		request["time_range"] = r.TimeRange
	}
	if len(r.IncludeDomains) > 0 {
		request["include_domains"] = r.IncludeDomains
	}
	if len(r.ExcludeDomains) > 0 {
		request["exclude_domains"] = r.ExcludeDomains
	}
	if e := t.call(ctx, "/search", request, &raw); e != nil {
		return Response{}, e
	}
	if raw.Results == nil {
		return Response{}, &Error{502, "upstream_invalid_response", "search provider omitted results"}
	}
	out := Response{Query: r.Query, Results: []Result{}, Credits: safeCredits(raw.Usage.Credits)}
	for _, v := range *raw.Results {
		u, e := url.Parse(v.URL)
		if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		content := ""
		if r.NeedContent && v.RawContent != nil {
			content = *v.RawContent
		}
		date := ""
		if d, e := time.Parse(time.RFC3339, v.PublishedDate); e == nil {
			date = d.UTC().Format(time.RFC3339)
		} else if d, e = time.Parse("2006-01-02", v.PublishedDate); e == nil {
			date = d.UTC().Format(time.RFC3339)
		}
		score := v.Score
		if math.IsNaN(score) || math.IsInf(score, 0) {
			score = 0
		}
		score = math.Max(0, math.Min(1, score))
		out.Results = append(out.Results, Result{v.Title, v.URL, v.Content, v.Content, content, score, u.Hostname(), date})
		if len(out.Results) >= r.Count {
			break
		}
	}
	return out, nil
}
func safeCredits(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100000 {
		return 0
	}
	return v
}
func (t *Tavily) Fetch(ctx context.Context, rawURL string) (Page, error) {
	var raw struct {
		Results []struct {
			URL     string `json:"url"`
			Title   string `json:"title"`
			Content string `json:"raw_content"`
		} `json:"results"`
		Usage struct {
			Credits float64 `json:"credits"`
		} `json:"usage"`
	}
	if e := t.call(ctx, "/extract", map[string]any{"urls": []string{rawURL}, "format": "markdown", "extract_depth": "basic", "include_usage": true}, &raw); e != nil {
		return Page{}, e
	}
	if len(raw.Results) == 0 || strings.TrimSpace(raw.Results[0].Content) == "" {
		return Page{}, &Error{404, "page_unavailable", "page could not be extracted"}
	}
	v := raw.Results[0]
	return Page{rawURL, v.Title, v.Content, safeCredits(raw.Usage.Credits)}, nil
}
