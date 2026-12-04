package btc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"

	"testnet-gateway/internal/reqlog"
	"testnet-gateway/internal/upstream"
)

// rpcProxy forwards calls to a remote bitcoind-compatible JSON-RPC provider
// and caches answers that never change, to save the provider's request quota.
type rpcProxy struct {
	pool  *upstream.Pool
	cache *lru.Cache[string, json.RawMessage]

	tipMu     sync.Mutex
	tipHeight int64
	tipAt     time.Time
}

// NewRPCProxy builds a facade over a remote JSON-RPC provider (Tatum, GetBlock, NOWNodes, own node...).
func NewRPCProxy(urls []string, rps float64, keyHeader, apiKey string) (*Server, error) {
	pool, err := upstream.NewPool(urls, rps, keyHeader, apiKey, 60*time.Second)
	if err != nil {
		return nil, err
	}
	c, _ := lru.New[string, json.RawMessage](100000)
	return &Server{b: &rpcProxy{pool: pool, cache: c}}, nil
}

func (r *rpcProxy) close() {}

func (r *rpcProxy) forward(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, *RPCError) {
	if len(bytes.TrimSpace(params)) == 0 {
		params = json.RawMessage("[]")
	}
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "1.0", "id": "gw", "method": method, "params": params})
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/json")
	resp, err := r.pool.Do(ctx, upstream.Request{Method: http.MethodPost, Body: payload, Header: hdr})
	if err != nil {
		return nil, upstreamErr(err)
	}
	reqlog.SetUpstream(ctx, resp.Upstream)
	var out struct {
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		body := strings.TrimSpace(string(resp.Body))
		if len(body) > 200 {
			body = body[:200]
		}
		if resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden {
			return nil, rpcErr(errMisc, "upstream rejected the API key (HTTP %d): %s", resp.Status, body)
		}
		return nil, rpcErr(errInternal, "upstream HTTP %d: %s", resp.Status, body)
	}
	if out.Error != nil && (out.Error.Code != 0 || out.Error.Message != "") {
		return nil, out.Error
	}
	if resp.Status != http.StatusOK && len(out.Result) == 0 {
		return nil, rpcErr(errInternal, "upstream HTTP %d", resp.Status)
	}
	if len(out.Result) == 0 {
		out.Result = json.RawMessage("null")
	}
	return out.Result, nil
}

// cacheKey returns a key for calls whose result never changes, or "" when the call is not cacheable.
func (r *rpcProxy) cacheKey(ctx context.Context, method string, raw json.RawMessage) string {
	p, perr := positional(method, raw)
	if perr != nil {
		return ""
	}
	switch method {
	case "getrawtransaction":
		txid, err := p.str(0, "txid")
		if err != nil || p.boolOrInt(1, 0) != 0 || !isHex64(txid) {
			return ""
		}
		return "rawtx:" + strings.ToLower(txid)
	case "decoderawtransaction":
		h, err := p.str(0, "hexstring")
		if err != nil {
			return ""
		}
		sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(h))))
		return "decode:" + hex.EncodeToString(sum[:]) + fmt.Sprint(len(p))
	case "getblockhash":
		h, err := p.int(0, "height", -1)
		if err != nil || h < 0 {
			return ""
		}
		r.tipMu.Lock()
		tip := r.tipHeight
		r.tipMu.Unlock()
		if tip == 0 || h > tip-finalDepth {
			return ""
		}
		return fmt.Sprintf("hash:%d", h)
	}
	return ""
}

func (r *rpcProxy) call(ctx context.Context, method string, params json.RawMessage) (any, *RPCError) {
	key := r.cacheKey(ctx, method, params)
	if key != "" {
		if v, ok := r.cache.Get(key); ok {
			return v, nil
		}
	}
	res, rerr := r.forward(ctx, method, params)
	if rerr != nil {
		return nil, rerr
	}
	if key != "" && string(res) != "null" {
		r.cache.Add(key, res)
	}
	if method == "getblockcount" {
		var h int64
		if json.Unmarshal(res, &h) == nil {
			r.setTip(h)
		}
	}
	return res, nil
}

func (r *rpcProxy) setTip(h int64) {
	r.tipMu.Lock()
	r.tipHeight, r.tipAt = h, time.Now()
	r.tipMu.Unlock()
}

func (r *rpcProxy) height(ctx context.Context) (int64, error) {
	r.tipMu.Lock()
	if time.Since(r.tipAt) < tipCacheTTL {
		h := r.tipHeight
		r.tipMu.Unlock()
		return h, nil
	}
	r.tipMu.Unlock()
	res, rerr := r.forward(ctx, "getblockcount", nil)
	if rerr != nil {
		return 0, rerr
	}
	var h int64
	if err := json.Unmarshal(res, &h); err != nil {
		return 0, fmt.Errorf("bad getblockcount result %s", res)
	}
	r.setTip(h)
	return h, nil
}
