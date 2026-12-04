// Package btc exposes a Bitcoin Core compatible JSON-RPC interface backed either by
// an Esplora REST indexer or by a remote Bitcoin-compatible JSON-RPC provider.
package btc

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"testnet-gateway/internal/reqlog"
)

// Bitcoin Core RPC error codes.
const (
	errMisc            = -1
	errTypeError       = -3
	errInvalidAddress  = -5
	errInvalidParam    = -8
	errDeserialization = -22
	errVerify          = -25
	errVerifyRejected  = -26
	errMethodNotFound  = -32601
	errInvalidRequest  = -32600
	errParse           = -32700
	errInternal        = -32603
)

// RPCError is a JSON-RPC error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("%d: %s", e.Code, e.Message) }

func rpcErr(code int, format string, args ...any) *RPCError {
	return &RPCError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// backend executes RPC methods.
type backend interface {
	call(ctx context.Context, method string, params json.RawMessage) (any, *RPCError)
	height(ctx context.Context) (int64, error)
	close()
}

// Server is an http.Handler speaking bitcoind JSON-RPC.
type Server struct {
	b backend
}

// Height returns the current chain height.
func (s *Server) Height(ctx context.Context) (int64, error) { return s.b.height(ctx) }

// Close stops background workers.
func (s *Server) Close() { s.b.close() }

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcResponse struct {
	Result any             `json:"result"`
	Error  *RPCError       `json:"error"`
	ID     json.RawMessage `json:"id"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = w.Write([]byte(`{"result":null,"error":{"code":-32600,"message":"JSONRPC server handles only POST requests"},"id":null}` + "\n"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		writeResp(w, http.StatusInternalServerError, rpcResponse{Error: rpcErr(errParse, "Parse error")})
		return
	}
	ctx := r.Context()
	trimmed := bytes.TrimSpace(body)

	if len(trimmed) > 0 && trimmed[0] == '[' {
		var reqs []rpcRequest
		if err := json.Unmarshal(trimmed, &reqs); err != nil {
			reqlog.SetError(ctx, "parse error")
			writeResp(w, http.StatusInternalServerError, rpcResponse{Error: rpcErr(errParse, "Parse error")})
			return
		}
		out := make([]rpcResponse, len(reqs))
		for i, req := range reqs {
			out[i] = s.exec(ctx, req)
		}
		writeResp(w, http.StatusOK, out)
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		reqlog.SetError(ctx, "parse error")
		writeResp(w, http.StatusInternalServerError, rpcResponse{Error: rpcErr(errParse, "Parse error")})
		return
	}
	resp := s.exec(ctx, req)
	status := http.StatusOK
	if resp.Error != nil {
		// Legacy bitcoind behaviour: errors come with HTTP 500 (404 for unknown methods).
		status = http.StatusInternalServerError
		switch resp.Error.Code {
		case errMethodNotFound:
			status = http.StatusNotFound
		case errInvalidRequest:
			status = http.StatusBadRequest
		}
	}
	writeResp(w, status, resp)
}

func (s *Server) exec(ctx context.Context, req rpcRequest) rpcResponse {
	if req.ID == nil {
		req.ID = json.RawMessage("null")
	}
	if req.Method == "" {
		return rpcResponse{ID: req.ID, Error: rpcErr(errInvalidRequest, "Method must be a string")}
	}
	reqlog.SetMethod(ctx, req.Method)
	res, rerr := s.b.call(ctx, req.Method, req.Params)
	if rerr != nil {
		reqlog.SetError(ctx, rerr.Message)
		return rpcResponse{ID: req.ID, Error: rerr}
	}
	return rpcResponse{ID: req.ID, Result: res}
}

func writeResp(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		data = []byte(`{"result":null,"error":{"code":-32603,"message":"internal error"},"id":null}`)
	}
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

// ---- parameter helpers ----

// paramNames lists positional parameter names for named-parameter requests.
var paramNames = map[string][]string{
	"getblockhash":         {"height"},
	"getblock":             {"blockhash", "verbosity"},
	"getblockheader":       {"blockhash", "verbose"},
	"getrawtransaction":    {"txid", "verbose", "blockhash"},
	"decoderawtransaction": {"hexstring", "iswitness"},
	"getrawmempool":        {"verbose", "mempool_sequence"},
	"validateaddress":      {"address"},
	"sendrawtransaction":   {"hexstring", "maxfeerate"},
	"estimatesmartfee":     {"conf_target", "estimate_mode"},
}

type params []json.RawMessage

// positional converts params given as array or object into a positional list.
func positional(method string, raw json.RawMessage) (params, *RPCError) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var p []json.RawMessage
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, rpcErr(errInvalidRequest, "Params must be an array or object")
		}
		return p, nil
	}
	var named map[string]json.RawMessage
	if err := json.Unmarshal(raw, &named); err != nil {
		return nil, rpcErr(errInvalidRequest, "Params must be an array or object")
	}
	names := paramNames[method]
	out := make(params, 0, len(names))
	for i, n := range names {
		if v, ok := named[n]; ok {
			for len(out) < i {
				out = append(out, json.RawMessage("null"))
			}
			out = append(out, v)
		}
	}
	return out, nil
}

func (p params) has(i int) bool {
	return i < len(p) && string(bytes.TrimSpace(p[i])) != "null"
}

func (p params) str(i int, name string) (string, *RPCError) {
	if !p.has(i) {
		return "", rpcErr(errMisc, "missing required parameter %s", name)
	}
	var s string
	if err := json.Unmarshal(p[i], &s); err != nil {
		return "", rpcErr(errTypeError, "JSON value of type %s is not of expected type string", jsonType(p[i]))
	}
	return s, nil
}

func (p params) int(i int, name string, def int64) (int64, *RPCError) {
	if !p.has(i) {
		return def, nil
	}
	var n json.Number
	if err := json.Unmarshal(p[i], &n); err != nil {
		return 0, rpcErr(errTypeError, "JSON value of type %s for field %s is not of expected type number", jsonType(p[i]), name)
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		return 0, rpcErr(errTypeError, "%s must be an integer", name)
	}
	return v, nil
}

// boolOrInt accepts true/false as well as 0/1/2 (verbosity).
func (p params) boolOrInt(i int, def int64) int64 {
	if !p.has(i) {
		return def
	}
	var b bool
	if json.Unmarshal(p[i], &b) == nil {
		if b {
			return 1
		}
		return 0
	}
	var n int64
	if json.Unmarshal(p[i], &n) == nil {
		return n
	}
	return def
}

func jsonType(raw json.RawMessage) string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 {
		return "null"
	}
	switch t[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "bool"
	case 'n':
		return "null"
	}
	return "number"
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	return strings.Trim(strings.ToLower(s), "0123456789abcdef") == ""
}
