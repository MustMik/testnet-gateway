// Package upstream sends requests to public endpoints with rate limiting and failover.
package upstream

import (
	"testnet-gateway/internal/i18n"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const maxResponseSize = 64 << 20

// Response is a fully read upstream response.
type Response struct {
	Status   int
	Header   http.Header
	Body     []byte
	Upstream string
}

// Endpoint is one upstream base URL.
type Endpoint struct {
	base    *url.URL
	raw     string
	limiter *rate.Limiter

	mu            sync.Mutex
	coolUntil     time.Time
	lastErr       string
	failuresInRow int
}

// Pool is an ordered list of interchangeable upstreams.
type Pool struct {
	endpoints []*Endpoint
	keyHeader string
	apiKey    string
	client    *http.Client

	mu        sync.Mutex
	preferred int
}

// NewPool builds a pool. rps is the request rate allowed per upstream.
func NewPool(urls []string, rps float64, keyHeader, apiKey string, timeout time.Duration) (*Pool, error) {
	if len(urls) == 0 {
		return nil, errors.New(i18n.T("no upstream configured"))
	}
	if rps <= 0 {
		rps = 5
	}
	burst := int(rps * 2)
	if burst < 2 {
		burst = 2
	}
	p := &Pool{
		keyHeader: keyHeader,
		apiKey:    strings.TrimSpace(apiKey),
		client: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				Proxy:               http.ProxyFromEnvironment,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     90 * time.Second,
				ForceAttemptHTTP2:   true,
			},
		},
	}
	for _, raw := range urls {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, errors.New(i18n.T("invalid upstream address %q", raw))
		}
		p.endpoints = append(p.endpoints, &Endpoint{
			base:    u,
			raw:     strings.TrimRight(raw, "/"),
			limiter: rate.NewLimiter(rate.Limit(rps), burst),
		})
	}
	if len(p.endpoints) == 0 {
		return nil, errors.New(i18n.T("no upstream configured"))
	}
	return p, nil
}

// URLs returns upstream base URLs.
func (p *Pool) URLs() []string {
	out := make([]string, len(p.endpoints))
	for i, e := range p.endpoints {
		out[i] = e.raw
	}
	return out
}

// Request describes an upstream call. Path is appended to the upstream base path.
type Request struct {
	Method string
	Path   string // may contain a query string
	Body   []byte
	Header http.Header
}

// Do sends the request to the preferred upstream and fails over to the others
// on network errors, rate limiting and gateway errors.
func (p *Pool) Do(ctx context.Context, req Request) (*Response, error) {
	p.mu.Lock()
	start := p.preferred
	p.mu.Unlock()

	n := len(p.endpoints)
	var lastErr error
	// Two rounds: the first skips cooling endpoints, the second tries them anyway.
	for round := 0; round < 2; round++ {
		for i := 0; i < n; i++ {
			idx := (start + i) % n
			ep := p.endpoints[idx]
			if round == 0 && ep.cooling() && n > 1 {
				continue
			}
			resp, err := p.try(ctx, ep, req)
			if err == nil {
				ep.ok()
				if idx != start {
					p.mu.Lock()
					p.preferred = idx
					p.mu.Unlock()
				}
				return resp, nil
			}
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}
	return nil, lastErr
}

func (p *Pool) try(ctx context.Context, ep *Endpoint, req Request) (*Response, error) {
	if err := ep.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	target := joinURL(ep.base, req.Path)
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	hr, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	for k, vs := range req.Header {
		for _, v := range vs {
			hr.Header.Add(k, v)
		}
	}
	if hr.Header.Get("User-Agent") == "" {
		hr.Header.Set("User-Agent", "testnet-gateway/1.0")
	}
	if p.keyHeader != "" && p.apiKey != "" {
		hr.Header.Set(p.keyHeader, p.apiKey)
	}
	res, err := p.client.Do(hr)
	if err != nil {
		ep.fail(err.Error(), 0)
		return nil, fmt.Errorf("%s: %w", ep.base.Host, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseSize))
	if err != nil {
		ep.fail(err.Error(), 0)
		return nil, fmt.Errorf("%s: %w", ep.base.Host, err)
	}
	if failoverStatus(res.StatusCode) {
		cool := time.Duration(0)
		if ra, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && ra > 0 {
			cool = time.Duration(ra) * time.Second
		}
		msg := fmt.Sprintf("HTTP %d", res.StatusCode)
		if res.StatusCode == http.StatusTooManyRequests {
			msg += i18n.T(" (rate limit)")
		}
		ep.fail(msg, cool)
		return nil, &StatusError{Host: ep.base.Host, Status: res.StatusCode, Body: snippet(data)}
	}
	return &Response{Status: res.StatusCode, Header: res.Header, Body: data, Upstream: ep.raw}, nil
}

// StatusError is returned when every upstream answered with a failover status.
type StatusError struct {
	Host   string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	if e.Status == http.StatusTooManyRequests {
		return i18n.T("%s: HTTP 429, rate limit exceeded (an API key or lower RPS is needed)", e.Host)
	}
	return fmt.Sprintf("%s: HTTP %d %s", e.Host, e.Status, e.Body)
}

func failoverStatus(code int) bool {
	switch {
	case code == http.StatusTooManyRequests:
		return true
	case code == http.StatusBadGateway, code == http.StatusServiceUnavailable, code == http.StatusGatewayTimeout:
		return true
	case code >= 520 && code <= 530: // Cloudflare origin errors
		return true
	}
	return false
}

func (e *Endpoint) cooling() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Now().Before(e.coolUntil)
}

func (e *Endpoint) ok() {
	e.mu.Lock()
	e.failuresInRow = 0
	e.coolUntil = time.Time{}
	e.mu.Unlock()
}

func (e *Endpoint) fail(msg string, cool time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failuresInRow++
	e.lastErr = msg
	if cool <= 0 {
		cool = time.Duration(e.failuresInRow) * 5 * time.Second
		if cool > time.Minute {
			cool = time.Minute
		}
	}
	e.coolUntil = time.Now().Add(cool)
}

// joinURL appends path (with optional query) to the base URL path.
// An empty path or "/" keeps the base URL exactly as configured (JSON-RPC endpoints like .../rpc).
func joinURL(base *url.URL, path string) string {
	u := *base
	query := ""
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path, query = path[:i], path[i+1:]
	}
	if path != "" && path != "/" {
		u.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(path, "/")
		u.RawPath = ""
	}
	if query != "" {
		if u.RawQuery != "" {
			u.RawQuery += "&" + query
		} else {
			u.RawQuery = query
		}
	}
	return u.String()
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}
