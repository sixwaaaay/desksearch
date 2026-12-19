package search

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDialRotatesDNSAnswersAndPreservesProxyRouting(t *testing.T) {
	dialer := newUpstreamDialer("https://upstream.example/api")
	var lookups atomic.Int32
	dialer.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		lookups.Add(1)
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.2")}, {IP: net.ParseIP("192.0.2.1")}}, nil
	}
	var lock sync.Mutex
	var addresses []string
	dialer.dial = func(_ context.Context, _, address string) (net.Conn, error) {
		lock.Lock()
		addresses = append(addresses, address)
		lock.Unlock()
		conn, peer := net.Pipe()
		_ = peer.Close()
		return conn, nil
	}
	for range 2 {
		conn, err := dialer.DialContext(context.Background(), "tcp", "upstream.example:443")
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	conn, err := dialer.DialContext(context.Background(), "tcp", "proxy.example:8080")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	lock.Lock()
	defer lock.Unlock()
	if lookups.Load() != 2 || len(addresses) != 3 || addresses[0] != "192.0.2.1:443" || addresses[1] != "192.0.2.2:443" || addresses[2] != "proxy.example:8080" {
		t.Fatalf("rotation/proxy routing incorrect: %v", addresses)
	}
}

func TestDialFallsBackAndCancelsLosingConnections(t *testing.T) {
	dialer := newUpstreamDialer("https://upstream.example")
	dialer.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}, {IP: net.ParseIP("192.0.2.2")}}, nil
	}
	loserDone := make(chan struct{})
	dialer.dial = func(ctx context.Context, _, address string) (net.Conn, error) {
		if address == "192.0.2.1:443" {
			<-ctx.Done()
			close(loserDone)
			return nil, ctx.Err()
		}
		conn, peer := net.Pipe()
		_ = peer.Close()
		return conn, nil
	}
	start := time.Now()
	conn, err := dialer.DialContext(context.Background(), "tcp", "upstream.example:443")
	if err != nil || time.Since(start) > time.Second {
		t.Fatalf("alternate address did not recover: %v", err)
	}
	_ = conn.Close()
	select {
	case <-loserDone:
	case <-time.After(time.Second):
		t.Fatal("losing connection attempt was not canceled")
	}
}

func TestDialDNSFailureAndCancellation(t *testing.T) {
	dialer := newUpstreamDialer("https://upstream.example")
	dialer.lookup = func(context.Context, string) ([]net.IPAddr, error) { return nil, nil }
	if _, err := dialer.DialContext(context.Background(), "tcp", "upstream.example:443"); err == nil {
		t.Fatal("empty DNS answer was accepted")
	}
	dialer.lookup = func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := dialer.DialContext(ctx, "tcp", "upstream.example:443"); !errors.Is(err, context.Canceled) {
		t.Fatal("DNS lookup ignored cancellation")
	}
}

func TestRotatedDialStillVerifiesTLSHostname(t *testing.T) {
	var expectedHost atomic.Value
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != expectedHost.Load().(string) {
			t.Error("original TLS SNI was not preserved")
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer up.Close()
	host := up.Certificate().DNSNames[0]
	expectedHost.Store(host)
	parsed, _ := url.Parse(up.URL)
	base := "https://" + net.JoinHostPort(host, parsed.Port())
	provider := retryProvider(base)
	transport := provider.Client.Transport.(*http.Transport)
	transport.Proxy = nil
	pool := x509.NewCertPool()
	pool.AddCert(up.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	dialer := newUpstreamDialer(base)
	dialer.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	transport.DialContext = dialer.DialContext
	if _, err := provider.Search(context.Background(), Request{Query: "go", Count: 1}); err != nil {
		t.Fatal(err)
	}
	if transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLS verification was disabled")
	}
}

func TestRetryDoesNotReuseFailedIdleConnection(t *testing.T) {
	var calls atomic.Int32
	var first, second string
	var lock sync.Mutex
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		if calls.Add(1) == 1 {
			first = r.RemoteAddr
			w.WriteHeader(522)
			return
		}
		second = r.RemoteAddr
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer up.Close()
	if _, err := retryProvider(up.URL).Search(context.Background(), Request{Query: "go", Count: 1}); err != nil {
		t.Fatal(err)
	}
	lock.Lock()
	defer lock.Unlock()
	if first == "" || first == second {
		t.Fatal("retry reused a connection to the failed edge")
	}
}

func TestExplicitProxyUsesTLSTunnelWithoutLeakingUpstreamAuth(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-token-sentinel" {
			t.Error("upstream auth missing inside TLS tunnel")
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer upstream.Close()
	target, _ := url.Parse(upstream.URL)
	var tunnels atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != target.Host || r.Header.Get("Authorization") != "" {
			t.Error("proxy saw upstream credentials or wrong target")
			w.WriteHeader(400)
			return
		}
		remote, err := net.Dial("tcp", target.Host)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer remote.Close()
		client, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer client.Close()
		_, _ = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = buffered.Flush()
		tunnels.Add(1)
		copied := make(chan struct{})
		go func() {
			_, _ = io.Copy(remote, buffered)
			_ = remote.Close()
			close(copied)
		}()
		_, _ = io.Copy(client, remote)
		_ = client.Close()
		<-copied
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	provider := NewTavilyWithOptions(upstream.URL, "private-token-sentinel", TavilyOptions{
		Timeout: time.Second, MaxAttempts: 1, ProxyURL: proxyURL,
	})
	defer provider.Client.CloseIdleConnections()
	pool := x509.NewCertPool()
	pool.AddCert(upstream.Certificate())
	provider.Client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	if _, err := provider.Search(context.Background(), Request{Query: "go", Count: 1}); err != nil || tunnels.Load() != 1 {
		t.Fatalf("explicit TLS proxy failed: tunnels=%d err=%v", tunnels.Load(), err)
	}
}
