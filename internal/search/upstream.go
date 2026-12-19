package search

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type requestIDKey struct{}

// WithRequestID adds only the gateway-generated correlation ID, never query data.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

type TavilyOptions struct {
	Timeout, AttemptTimeout, RetryBaseDelay time.Duration
	MaxAttempts                             int
	Logger                                  *slog.Logger
	ProxyURL                                *url.URL
}

type Tavily struct {
	BaseURL, APIKey string
	Client          *http.Client
	options         TavilyOptions
}

func NewTavily(base, key string, timeout time.Duration) *Tavily {
	return NewTavilyWithOptions(base, key, TavilyOptions{Timeout: timeout})
}

func NewTavilyWithOptions(base, key string, options TavilyOptions) *Tavily {
	if options.Timeout <= 0 {
		options.Timeout = 30 * time.Second
	}
	if options.AttemptTimeout <= 0 {
		options.AttemptTimeout = 15 * time.Second
	}
	options.AttemptTimeout = min(options.AttemptTimeout, options.Timeout)
	if options.MaxAttempts <= 0 {
		options.MaxAttempts = 3
	}
	options.MaxAttempts = min(options.MaxAttempts, 5)
	if options.RetryBaseDelay <= 0 {
		options.RetryBaseDelay = 250 * time.Millisecond
	}
	options.RetryBaseDelay = min(options.RetryBaseDelay, 2*time.Second)
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if options.ProxyURL != nil {
		// Scoped to this provider; no model, DB, browser or health traffic changes.
		// TLS continues to verify the original upstream hostname.
		transport.Proxy = http.ProxyURL(options.ProxyURL)
	}
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 20
	transport.ResponseHeaderTimeout = options.AttemptTimeout
	transport.DialContext = newUpstreamDialer(base).DialContext
	return &Tavily{BaseURL: base, APIKey: key, options: options, Client: &http.Client{
		Transport: transport, Timeout: options.Timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (t *Tavily) Configured() bool { return t.APIKey != "" }

// call retries only these read-only search/extract operations. A timeout can
// still have incurred supplier charges; a single gateway reservation covers
// all attempts, but supplier credits on failed attempts cannot be inferred.
func (t *Tavily) call(parent context.Context, path string, body any, out any) error {
	if !t.Configured() {
		return &Error{503, "upstream_not_configured", "search provider is not configured"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, t.options.Timeout)
	defer cancel()
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return contextProblem(ctx.Err())
		}
		start := time.Now()
		attemptCtx, stop := context.WithTimeout(ctx, t.options.AttemptTimeout)
		status, retryAfter, retryable, problem := t.attempt(attemptCtx, path, payload, out)
		stop()
		// Never retry a canceled caller or a depleted overall budget.
		if ctx.Err() != nil {
			problem, retryable = contextProblem(ctx.Err()), false
		}
		delay := t.retryDelay(attempt, retryAfter)
		retry := problem != nil && retryable && attempt < t.options.MaxAttempts
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			retry = false
		}
		fields := []any{"operation", strings.TrimPrefix(path, "/"), "attempt", attempt,
			"max_attempts", t.options.MaxAttempts, "upstream_status", status,
			"duration_ms", time.Since(start).Milliseconds(), "retrying", retry}
		if id, ok := ctx.Value(requestIDKey{}).(string); ok {
			fields = append(fields, "request_id", id)
		}
		level := slog.LevelInfo
		if problem != nil {
			level = slog.LevelWarn
			fields = append(fields, "error_code", problem.Code)
		}
		// No raw errors, headers, upstream bodies, URL parameters or credentials.
		t.options.Logger.Log(ctx, level, "upstream_request", fields...)
		if problem != nil && retryable {
			// Also discard a failed idle edge when this request exhausts retries,
			// so the next client request is not pinned to that same connection.
			t.Client.CloseIdleConnections()
		}
		if !retry {
			if problem != nil {
				return problem
			}
			return nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return contextProblem(ctx.Err())
		case <-timer.C:
		}
	}
}

func (t *Tavily) attempt(ctx context.Context, path string, payload []byte, out any) (int, string, bool, *Error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return 0, "", false, &Error{502, "upstream_unavailable", "invalid search provider configuration"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.APIKey)
	req.Header.Set("User-Agent", "DeskSearch/1.0")
	response, err := t.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, "", errors.Is(ctx.Err(), context.DeadlineExceeded), contextProblem(ctx.Err())
		}
		return 0, "", temporaryNetworkError(err), &Error{502, "upstream_unavailable", "search provider is unavailable"}
	}
	defer response.Body.Close()
	status := response.StatusCode
	if status != http.StatusOK {
		// Bounded drain allows connection reuse without retaining/logging bodies.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		problem, retryable := statusProblem(status)
		return status, response.Header.Get("Retry-After"), retryable, problem
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 10*1024*1024+1))
	if err != nil {
		if ctx.Err() != nil {
			return status, "", errors.Is(ctx.Err(), context.DeadlineExceeded), contextProblem(ctx.Err())
		}
		return status, "", temporaryNetworkError(err), &Error{502, "upstream_invalid_response", "search provider response was interrupted"}
	}
	if len(data) > 10*1024*1024 {
		return status, "", false, &Error{502, "upstream_invalid_response", "search provider response exceeded limits"}
	}
	if json.Unmarshal(data, out) != nil {
		return status, "", false, &Error{502, "upstream_invalid_response", "search provider returned invalid JSON"}
	}
	return status, "", false, nil
}

func statusProblem(status int) (*Error, bool) {
	switch status {
	case 408, 504, 522, 524:
		return &Error{504, "upstream_timeout", "search provider timed out"}, true
	case 429:
		return &Error{503, "upstream_rate_limited", "search provider rate limit exceeded"}, false
	case 401, 403:
		return &Error{502, "upstream_authentication_error", "search provider authentication failed"}, false
	case 402, 432:
		return &Error{503, "upstream_quota_exceeded", "search provider quota exhausted"}, false
	case 500, 502, 503, 520, 521, 523:
		return &Error{502, "upstream_unavailable", "search provider is unavailable"}, true
	default:
		return &Error{502, "upstream_error", "search provider request failed"}, false
	}
}

func contextProblem(err error) *Error {
	if errors.Is(err, context.Canceled) {
		return &Error{499, "request_cancelled", "request was cancelled"}
	}
	return &Error{504, "upstream_timeout", "search provider timed out"}
}

func temporaryNetworkError(err error) bool {
	var certificateError *tls.CertificateVerificationError
	var dnsError *net.DNSError
	if errors.As(err, &certificateError) || (errors.As(err, &dnsError) && dnsError.IsNotFound) {
		return false
	}
	var operationError *net.OpError
	var networkError net.Error
	return errors.As(err, &operationError) || (errors.As(err, &networkError) && networkError.Timeout()) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (t *Tavily) retryDelay(attempt int, retryAfter string) time.Duration {
	delay := min(t.options.RetryBaseDelay*time.Duration(1<<min(attempt-1, 4)), 2*time.Second)
	// Equal jitter avoids synchronized retries across replicas.
	delay = delay/2 + time.Duration(rand.Int64N(int64(delay-delay/2)+1))
	if seconds, err := strconv.ParseInt(retryAfter, 10, 32); err == nil && seconds >= 0 {
		return max(delay, time.Duration(seconds)*time.Second)
	}
	if date, err := http.ParseTime(retryAfter); err == nil {
		return max(delay, time.Until(date))
	}
	return delay
}
