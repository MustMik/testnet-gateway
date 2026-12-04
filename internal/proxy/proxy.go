// Package proxy forwards requests to public endpoints that already speak the
// client's protocol (EVM, Solana, Tron, XRP, EOS, MultiversX, TON).
package proxy

import (
	"testnet-gateway/internal/i18n"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"testnet-gateway/internal/chains"
	"testnet-gateway/internal/reqlog"
	"testnet-gateway/internal/upstream"
)

const maxRequestSize = 8 << 20

type route struct {
	prefix string
	pool   *upstream.Pool
}

// Handler is a pass-through gateway for one chain.
type Handler struct {
	kind    chains.Kind
	network string
	pool   *upstream.Pool
	routes []route // longest prefix first
}

// New builds a proxy handler. upstreams override the variant's defaults when not empty.
func New(ch chains.Chain, v chains.Variant, upstreams []string, rps float64, apiKey string) (*Handler, error) {
	if len(upstreams) == 0 {
		upstreams = v.Upstreams
	}
	if rps <= 0 {
		rps = v.RPS
	}
	pool, err := upstream.NewPool(upstreams, rps, v.KeyHeader, apiKey, 60*time.Second)
	if err != nil {
		return nil, err
	}
	h := &Handler{kind: ch.Kind, network: v.Network, pool: pool}
	for _, r := range v.Routes {
		rp, err := upstream.NewPool(r.Upstreams, rps, v.KeyHeader, apiKey, 60*time.Second)
		if err != nil {
			return nil, err
		}
		h.routes = append(h.routes, route{prefix: r.Prefix, pool: rp})
	}
	sort.Slice(h.routes, func(i, j int) bool { return len(h.routes[i].prefix) > len(h.routes[j].prefix) })
	return h, nil
}

// Upstreams returns the main upstream list.
func (h *Handler) Upstreams() []string { return h.pool.URLs() }

func (h *Handler) poolFor(path string) *upstream.Pool {
	for _, r := range h.routes {
		if strings.HasPrefix(path, r.prefix) {
			return r.pool
		}
	}
	return h.pool
}

// ServeHTTP forwards the request, answering a few methods locally.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestSize))
	if err != nil {
		http.Error(w, "cannot read request", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	reqlog.SetMethod(ctx, describe(h.kind, r, body))

	if h.intercept(w, r, body) {
		return
	}

	path := r.URL.Path
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	hdr := http.Header{}
	for _, k := range []string{"Content-Type", "Accept"} {
		if v := r.Header.Get(k); v != "" {
			hdr.Set(k, v)
		}
	}
	var reqBody []byte
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		reqBody = body
	}
	resp, err := h.poolFor(r.URL.Path).Do(ctx, upstream.Request{Method: r.Method, Path: path, Body: reqBody, Header: hdr})
	if err != nil {
		reqlog.SetError(ctx, err.Error())
		status := http.StatusBadGateway
		var se *upstream.StatusError
		if errors.As(err, &se) && se.Status == http.StatusTooManyRequests {
			status = http.StatusTooManyRequests
		}
		http.Error(w, "upstream error: "+err.Error(), status)
		return
	}
	reqlog.SetUpstream(ctx, resp.Upstream)
	if resp.Status >= 400 {
		reqlog.SetError(ctx, fmt.Sprintf("HTTP %d", resp.Status))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

// describe returns a short request label for the request log.
func describe(kind chains.Kind, r *http.Request, body []byte) string {
	switch kind {
	case chains.KindEVM, chains.KindSolana, chains.KindXRP:
		var one struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(body, &one) == nil && one.Method != "" {
			return one.Method
		}
		var batch []struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(body, &batch) == nil && len(batch) > 0 {
			return fmt.Sprintf("batch[%d] %s", len(batch), batch[0].Method)
		}
	}
	return r.Method + " " + r.URL.Path
}

var evmAddress = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)

// intercept answers methods that clients call but public nodes do not implement.
func (h *Handler) intercept(w http.ResponseWriter, r *http.Request, body []byte) bool {
	switch h.kind {
	case chains.KindEVM:
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params []any           `json:"params"`
		}
		if json.Unmarshal(body, &req) != nil || req.Method != "validateaddress" {
			return false
		}
		addr, _ := firstString(req.Params)
		writeJSON(w, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": evmAddress.MatchString(addr)})
		return true
	case chains.KindTON:
		if strings.TrimRight(r.URL.Path, "/") != "/validateaddress" {
			return false
		}
		var req struct {
			Address string `json:"address"`
		}
		_ = json.Unmarshal(body, &req)
		if req.Address == "" {
			req.Address = r.URL.Query().Get("address")
		}
		valid := false
		if req.Address != "" {
			resp, err := h.pool.Do(r.Context(), upstream.Request{Path: "/detectAddress?address=" + url.QueryEscape(req.Address)})
			if err != nil {
				reqlog.SetError(r.Context(), err.Error())
				http.Error(w, "upstream error: "+err.Error(), http.StatusBadGateway)
				return true
			}
			reqlog.SetUpstream(r.Context(), resp.Upstream)
			var res struct {
				OK bool `json:"ok"`
			}
			_ = json.Unmarshal(resp.Body, &res)
			valid = resp.Status == http.StatusOK && res.OK
		}
		writeJSON(w, map[string]any{"ok": true, "result": valid})
		return true
	}
	return false
}

// Height returns the current block height (slot / ledger / seqno) of the chain.
func (h *Handler) Height(ctx context.Context) (int64, error) {
	rpc := func(method string, params any) (json.RawMessage, error) {
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		resp, err := h.pool.Do(ctx, upstream.Request{Method: http.MethodPost, Body: payload, Header: jsonHeader()})
		if err != nil {
			return nil, err
		}
		var out struct {
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(resp.Body, &out); err != nil {
			return nil, errors.New(i18n.T("HTTP %d: invalid response", resp.Status))
		}
		if len(out.Error) > 0 && string(out.Error) != "null" {
			return nil, errors.New(i18n.T("node error: %s", out.Error))
		}
		return out.Result, nil
	}
	get := func(method, path string, body []byte) (map[string]any, error) {
		resp, err := h.pool.Do(ctx, upstream.Request{Method: method, Path: path, Body: body, Header: jsonHeader()})
		if err != nil {
			return nil, err
		}
		if resp.Status != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d", resp.Status)
		}
		var m map[string]any
		dec := json.NewDecoder(bytes.NewReader(resp.Body))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			return nil, errors.New(i18n.T("invalid response"))
		}
		return m, nil
	}

	switch h.kind {
	case chains.KindEVM:
		res, err := rpc("eth_blockNumber", []any{})
		if err != nil {
			return 0, err
		}
		var hex string
		if err := json.Unmarshal(res, &hex); err != nil {
			return 0, err
		}
		return strconv.ParseInt(strings.TrimPrefix(hex, "0x"), 16, 64)
	case chains.KindSolana:
		res, err := rpc("getSlot", []any{})
		if err != nil {
			return 0, err
		}
		var slot int64
		err = json.Unmarshal(res, &slot)
		return slot, err
	case chains.KindXRP:
		res, err := rpc("ledger", []any{map[string]any{"ledger_index": "validated"}})
		if err != nil {
			return 0, err
		}
		var out struct {
			LedgerIndex json.Number `json:"ledger_index"`
			Status      string      `json:"status"`
		}
		if err := json.Unmarshal(res, &out); err != nil {
			return 0, err
		}
		return out.LedgerIndex.Int64()
	case chains.KindTron:
		m, err := get(http.MethodPost, "/wallet/getnowblock", []byte("{}"))
		if err != nil {
			return 0, err
		}
		return number(m, "block_header", "raw_data", "number")
	case chains.KindEOS:
		m, err := get(http.MethodGet, "/v1/chain/get_info", nil)
		if err != nil {
			return 0, err
		}
		return number(m, "head_block_num")
	case chains.KindEGLD:
		m, err := get(http.MethodGet, "/network/status/4294967295", nil)
		if err != nil {
			return 0, err
		}
		return number(m, "data", "status", "erd_nonce")
	case chains.KindTON:
		m, err := get(http.MethodGet, "/getMasterchainInfo", nil)
		if err != nil {
			return 0, err
		}
		return number(m, "result", "last", "seqno")
	case chains.KindCardano:
		body, _ := json.Marshal(map[string]any{"network_identifier": map[string]any{"blockchain": "cardano", "network": h.network}})
		m, err := get(http.MethodPost, "/network/status", body)
		if err != nil {
			return 0, err
		}
		return number(m, "current_block_identifier", "index")
	}
	return 0, errors.New(i18n.T("no height check for %s", h.kind))
}

func number(m map[string]any, path ...string) (int64, error) {
	var cur any = m
	for _, p := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			return 0, errors.New(i18n.T("response has no field %s", strings.Join(path, ".")))
		}
		cur = obj[p]
	}
	switch v := cur.(type) {
	case json.Number:
		return v.Int64()
	case string:
		return strconv.ParseInt(v, 10, 64)
	}
	return 0, errors.New(i18n.T("response has no field %s", strings.Join(path, ".")))
}

func firstString(params []any) (string, bool) {
	if len(params) == 0 {
		return "", false
	}
	s, ok := params[0].(string)
	return s, ok
}

func jsonHeader() http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json")
	return h
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
