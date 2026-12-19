package search

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func retryProvider(base string) *Tavily {
	return NewTavilyWithOptions(base, "private-token-sentinel", TavilyOptions{
		Timeout: time.Second, AttemptTimeout: time.Second, MaxAttempts: 3,
		RetryBaseDelay: time.Millisecond, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
}

func TestTransientStatusesRetryAndReplay(t *testing.T) {
	for _, status := range []int{408, 500, 502, 503, 504, 520, 521, 522, 523, 524} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var calls atomic.Int32
			var originalBody []byte
			var bodyLock sync.Mutex
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				attempt := calls.Add(1)
				bodyLock.Lock()
				if attempt == 1 {
					originalBody = body
				} else if !bytes.Equal(body, originalBody) {
					t.Error("retry did not replay exact request body")
				}
				bodyLock.Unlock()
				if r.Header.Get("Authorization") != "Bearer private-token-sentinel" || r.URL.Path != "/search" {
					t.Error("retry changed credentials or endpoint")
				}
				if attempt < 3 {
					w.WriteHeader(status)
					_, _ = w.Write([]byte("private-upstream-body-sentinel"))
					return
				}
				_, _ = w.Write([]byte(`{"results":[{"title":"Go","url":"https://go.dev/","content":"summary"}],"usage":{"credits":1}}`))
			}))
			defer up.Close()
			provider := retryProvider(up.URL)
			var logs bytes.Buffer
			provider.options.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
			ctx := WithRequestID(context.Background(), "gateway-correlation-id")
			out, err := provider.Search(ctx, Request{Query: "private-query-sentinel", Count: 5})
			if err != nil || len(out.Results) != 1 || calls.Load() != 3 || out.Credits != 1 {
				t.Fatalf("attempts=%d results=%d err=%v", calls.Load(), len(out.Results), err)
			}
			for _, secret := range []string{"private-token-sentinel", "private-query-sentinel", "private-upstream-body-sentinel"} {
				if strings.Contains(logs.String(), secret) {
					t.Error("sensitive data leaked to logs")
				}
			}
			for _, field := range []string{`"request_id":"gateway-correlation-id"`, `"attempt":3`, `"upstream_status":200`, `"retrying":true`} {
				if !strings.Contains(logs.String(), field) {
					t.Errorf("missing diagnostic field %s", field)
				}
			}
		})
	}
}

func TestNonTransientFailuresNeverRetry(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		code   string
	}{
		{400, "private-body", "upstream_error"},
		{401, "private-body", "upstream_authentication_error"},
		{403, "private-body", "upstream_authentication_error"},
		{402, "private-body", "upstream_quota_exceeded"},
		{432, "private-body", "upstream_quota_exceeded"},
		{404, "private-body", "upstream_error"},
		{422, "private-body", "upstream_error"},
		{429, "private-body", "upstream_rate_limited"},
		{200, "private-body", "upstream_invalid_response"},
	} {
		t.Run(tc.code+strconv.Itoa(tc.status), func(t *testing.T) {
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer up.Close()
			_, err := retryProvider(up.URL).Search(context.Background(), Request{Query: "go", Count: 1})
			var problem *Error
			if !errors.As(err, &problem) || problem.Code != tc.code || calls.Load() != 1 {
				t.Fatalf("attempts=%d err=%v", calls.Load(), err)
			}
		})
	}
}

func TestRetryLimitAndTimeoutMapping(t *testing.T) {
	for _, attempts := range []int{1, 3} {
		var calls atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(522)
		}))
		provider := retryProvider(up.URL)
		provider.options.MaxAttempts = attempts
		_, err := provider.Search(context.Background(), Request{Query: "go", Count: 1})
		up.Close()
		var problem *Error
		if !errors.As(err, &problem) || problem.Status != 504 || problem.Code != "upstream_timeout" || int(calls.Load()) != attempts {
			t.Fatalf("attempts=%d err=%v", calls.Load(), err)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAllAttemptsShareOneBudget(t *testing.T) {
	provider := retryProvider("https://example.com")
	provider.options.Timeout = 80 * time.Millisecond
	provider.options.AttemptTimeout = 30 * time.Millisecond
	provider.options.MaxAttempts = 5
	var calls atomic.Int32
	provider.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	start := time.Now()
	_, err := provider.Search(context.Background(), Request{Query: "go", Count: 1})
	var problem *Error
	if !errors.As(err, &problem) || problem.Status != 504 || time.Since(start) > 400*time.Millisecond || calls.Load() > 3 {
		t.Fatalf("budget exceeded: attempts=%d elapsed=%s err=%v", calls.Load(), time.Since(start), err)
	}
}

func TestAttemptTimeoutCanRecoverWithinBudget(t *testing.T) {
	provider := retryProvider("https://example.com")
	provider.options.AttemptTimeout = 20 * time.Millisecond
	var calls atomic.Int32
	provider.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"results":[]}`))}, nil
	})
	_, err := provider.Search(context.Background(), Request{Query: "go", Count: 1})
	if err != nil || calls.Load() != 2 {
		t.Fatalf("per-attempt timeout did not recover: attempts=%d err=%v", calls.Load(), err)
	}
}

func TestCanceledCallerDoesNotContactUpstream(t *testing.T) {
	provider := retryProvider("https://example.com")
	provider.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Error("canceled caller contacted upstream")
		return nil, io.EOF
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := provider.Search(ctx, Request{Query: "go", Count: 1})
	var problem *Error
	if !errors.As(err, &problem) || problem.Status != 499 {
		t.Fatalf("wrong cancellation result: %v", err)
	}
}

func TestTransientTransportFailureCanRecover(t *testing.T) {
	provider := retryProvider("https://example.com")
	var calls atomic.Int32
	provider.Client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"results":[]}`))}, nil
	})
	_, err := provider.Search(context.Background(), Request{Query: "go", Count: 1})
	if err != nil || calls.Load() != 2 {
		t.Fatalf("transient transport error did not recover: attempts=%d err=%v", calls.Load(), err)
	}
}

func TestCancellationDuringBackoff(t *testing.T) {
	first := make(chan struct{})
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(first)
		}
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(503)
	}))
	defer up.Close()
	provider := retryProvider(up.URL)
	provider.options.Timeout = 3 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := provider.Search(ctx, Request{Query: "go", Count: 1})
		done <- err
	}()
	<-first
	// Allow the first response to enter its Retry-After backoff.
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		var problem *Error
		if !errors.As(err, &problem) || problem.Status != 499 || calls.Load() != 1 {
			t.Fatalf("attempts=%d err=%v", calls.Load(), err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("cancellation did not interrupt retry backoff")
	}
}

func TestRetryAfterBeyondBudgetDoesNotRetryEarly(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(503)
	}))
	defer up.Close()
	start := time.Now()
	_, err := retryProvider(up.URL).Search(context.Background(), Request{Query: "go", Count: 1})
	if err == nil || calls.Load() != 1 || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("ignored Retry-After/budget: attempts=%d err=%v", calls.Load(), err)
	}
}

func TestFetchRetriesAndReturnsMarkdown(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/extract" {
			t.Error("wrong extract path")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(522)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.com/","raw_content":"# Example"}],"usage":{"credits":0.1}}`))
	}))
	defer up.Close()
	page, err := retryProvider(up.URL).Fetch(context.Background(), "https://example.com/")
	if err != nil || page.Content != "# Example" || calls.Load() != 2 {
		t.Fatalf("attempts=%d err=%v", calls.Load(), err)
	}
}

func TestRetryDelayAndNetworkClassification(t *testing.T) {
	provider := retryProvider("https://example.com")
	if provider.retryDelay(1, "2") < 2*time.Second || provider.retryDelay(1, time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)) < 50*time.Second {
		t.Fatal("Retry-After was shortened")
	}
	for attempt := 1; attempt <= 5; attempt++ {
		delay := provider.retryDelay(attempt, "invalid")
		base := time.Millisecond * time.Duration(1<<(attempt-1))
		if delay < base/2 || delay > base {
			t.Fatal("backoff outside jitter range")
		}
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{io.EOF, true}, {io.ErrUnexpectedEOF, true},
		{&net.OpError{Op: "dial", Err: errors.New("connection refused")}, true},
		{&net.DNSError{IsNotFound: true}, false},
		{&tls.CertificateVerificationError{Err: errors.New("untrusted certificate")}, false},
		{errors.New("permanent failure"), false},
	} {
		if temporaryNetworkError(tc.err) != tc.want {
			t.Errorf("wrong network classification for %T", tc.err)
		}
	}
}
