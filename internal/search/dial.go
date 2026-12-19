package search

import (
	"context"
	"net"
	"net/url"
	"sort"
	"sync/atomic"
	"time"
)

// Rotate current DNS answers on new connections rather than pinning a failing
// CDN edge in the idle pool. TLS still verifies the original URL hostname.
// Proxy hosts are deliberately left to the standard dialer.
type upstreamDialer struct {
	host   string
	next   atomic.Uint64
	lookup func(context.Context, string) ([]net.IPAddr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
}

func newUpstreamDialer(base string) *upstreamDialer {
	u, _ := url.Parse(base)
	host := ""
	if u != nil {
		host = u.Hostname()
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &upstreamDialer{host: host, lookup: net.DefaultResolver.LookupIPAddr, dial: dialer.DialContext}
}

func (d *upstreamDialer) DialContext(parent context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != d.host || net.ParseIP(host) != nil {
		return d.dial(parent, network, address)
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	addresses, err := d.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addresses) == 0 {
		return nil, &net.DNSError{Err: "no addresses", Name: host, IsNotFound: true}
	}
	// Resolver round-robin ordering must not undo our per-connection rotation.
	addresses = append([]net.IPAddr(nil), addresses...)
	sort.Slice(addresses, func(i, j int) bool { return addresses[i].String() < addresses[j].String() })
	start := int((d.next.Add(1) - 1) % uint64(len(addresses)))
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result)
	launched, completed := 0, 0
	launch := func() {
		ip := addresses[(start+launched)%len(addresses)]
		launched++
		go func() {
			conn, dialErr := d.dial(ctx, network, net.JoinHostPort(ip.String(), port))
			select {
			case results <- result{conn, dialErr}:
			case <-ctx.Done():
				if conn != nil {
					_ = conn.Close()
				}
			}
		}()
	}
	launch()
	// Stagger address races like Happy Eyeballs, so a broken IPv6/TCP path does
	// not consume the complete connection budget before trying another address.
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case item := <-results:
			completed++
			if item.err == nil {
				return item.conn, nil
			}
			if launched < len(addresses) {
				launch()
			} else if completed == launched {
				return nil, item.err
			}
		case <-timer.C:
			if launched < len(addresses) {
				launch()
				timer.Reset(250 * time.Millisecond)
			}
		}
	}
}
