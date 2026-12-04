// Package cardano serves the Cardano Rosetta API on top of the Koios REST API.
package cardano

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"

	"testnet-gateway/internal/reqlog"
	"testnet-gateway/internal/upstream"
)

const (
	// Blocks deeper than this are cached; newer ones may still be rolled back.
	finalDepth = 10
	// Metadata of this many consecutive blocks is fetched in one request.
	metaBatch = 100
	// Transactions of up to this many blocks are fetched in one request.
	txBatch     = 10
	tipCacheTTL = 5 * time.Second
)

var errNotFound = errors.New("not found")

type blockMeta struct {
	Hash    string `json:"hash"`
	Height  int64  `json:"block_height"`
	Time    int64  `json:"block_time"`
	Parent  string `json:"parent_hash"`
	TxCount int    `json:"tx_count"`
	Epoch   int64  `json:"epoch_no"`
	Slot    int64  `json:"abs_slot"`
	Size    int64  `json:"block_size"`
	Pool    string `json:"pool"`
}

const metaFields = "hash,block_height,block_time,parent_hash,tx_count,epoch_no,abs_slot,block_size,pool"

type koiosAsset struct {
	PolicyID  string `json:"policy_id"`
	AssetName string `json:"asset_name"`
	Quantity  string `json:"quantity"`
}

type koiosIO struct {
	PaymentAddr *struct {
		Bech32 string `json:"bech32"`
	} `json:"payment_addr"`
	TxHash    string       `json:"tx_hash"`
	TxIndex   int          `json:"tx_index"`
	Value     string       `json:"value"`
	AssetList []koiosAsset `json:"asset_list"`
}

func (io koiosIO) address() string {
	if io.PaymentAddr != nil {
		return io.PaymentAddr.Bech32
	}
	return ""
}

type koiosTx struct {
	TxHash       string    `json:"tx_hash"`
	BlockHash    string    `json:"block_hash"`
	BlockHeight  int64     `json:"block_height"`
	TxBlockIndex int       `json:"tx_block_index"`
	TxSize       int64     `json:"tx_size"`
	Inputs       []koiosIO `json:"inputs"`
	Outputs      []koiosIO `json:"outputs"`
}

// Koios is an http.Handler speaking (a subset of) the Rosetta Data API.
type Koios struct {
	pool    *upstream.Pool
	network string

	metaByHeight *lru.Cache[int64, blockMeta]
	txsByBlock   *lru.Cache[string, []koiosTx]
	txByHash     *lru.Cache[string, koiosTx]
	group        singleflight.Group

	tipMu sync.Mutex
	tip   blockMeta
	tipAt time.Time
}

// NewKoios builds the Rosetta facade. apiKey (optional) is a Koios bearer token.
func NewKoios(urls []string, rps float64, keyHeader, apiKey, network string) (*Koios, error) {
	pool, err := upstream.NewPool(urls, rps, keyHeader, apiKey, 60*time.Second)
	if err != nil {
		return nil, err
	}
	k := &Koios{pool: pool, network: network}
	k.metaByHeight, _ = lru.New[int64, blockMeta](20000)
	k.txsByBlock, _ = lru.New[string, []koiosTx](500)
	k.txByHash, _ = lru.New[string, koiosTx](20000)
	return k, nil
}

// ---------- Koios calls ----------

func (k *Koios) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var payload []byte
	hdr := http.Header{}
	hdr.Set("Accept", "application/json")
	if body != nil {
		payload, _ = json.Marshal(body)
		hdr.Set("Content-Type", "application/json")
	}
	resp, err := k.pool.Do(ctx, upstream.Request{Method: method, Path: path, Body: payload, Header: hdr})
	if err != nil {
		return nil, err
	}
	reqlog.SetUpstream(ctx, resp.Upstream)
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, fmt.Errorf("koios HTTP %d: %s", resp.Status, strings.TrimSpace(string(resp.Body)))
	}
	return resp.Body, nil
}

// Tip returns the latest block.
func (k *Koios) Tip(ctx context.Context) (blockMeta, error) {
	k.tipMu.Lock()
	if time.Since(k.tipAt) < tipCacheTTL {
		t := k.tip
		k.tipMu.Unlock()
		return t, nil
	}
	k.tipMu.Unlock()
	v, err, _ := k.group.Do("tip", func() (any, error) {
		body, err := k.do(ctx, http.MethodGet, "/tip", nil)
		if err != nil {
			return blockMeta{}, err
		}
		var tips []blockMeta
		if err := json.Unmarshal(body, &tips); err != nil || len(tips) == 0 {
			return blockMeta{}, fmt.Errorf("bad tip response")
		}
		k.tipMu.Lock()
		k.tip, k.tipAt = tips[0], time.Now()
		k.tipMu.Unlock()
		return tips[0], nil
	})
	if err != nil {
		return blockMeta{}, err
	}
	return v.(blockMeta), nil
}

// Height implements the gateway status probe.
func (k *Koios) Height(ctx context.Context) (int64, error) {
	t, err := k.Tip(ctx)
	return t.Height, err
}

func (k *Koios) blockByHeight(ctx context.Context, h int64) (blockMeta, error) {
	if m, ok := k.metaByHeight.Get(h); ok {
		return m, nil
	}
	tip, err := k.Tip(ctx)
	if err != nil {
		return blockMeta{}, err
	}
	if h < 0 || h > tip.Height {
		return blockMeta{}, errNotFound
	}
	q := fmt.Sprintf("/blocks?block_height=gte.%d&block_height=lte.%d&select=%s&order=block_height.asc", h, h+metaBatch-1, metaFields)
	body, err := k.do(ctx, http.MethodGet, q, nil)
	if err != nil {
		return blockMeta{}, err
	}
	var metas []blockMeta
	if err := json.Unmarshal(body, &metas); err != nil {
		return blockMeta{}, fmt.Errorf("bad blocks response: %w", err)
	}
	var found *blockMeta
	for i := range metas {
		m := metas[i]
		if m.Height <= tip.Height-finalDepth {
			k.metaByHeight.Add(m.Height, m)
		}
		if m.Height == h {
			found = &metas[i]
		}
	}
	if found == nil {
		return blockMeta{}, errNotFound
	}
	return *found, nil
}

func (k *Koios) blockByHash(ctx context.Context, hash string) (blockMeta, error) {
	body, err := k.do(ctx, http.MethodGet, "/blocks?hash=eq."+url.QueryEscape(hash)+"&select="+metaFields, nil)
	if err != nil {
		return blockMeta{}, err
	}
	var metas []blockMeta
	if err := json.Unmarshal(body, &metas); err != nil || len(metas) == 0 {
		return blockMeta{}, errNotFound
	}
	return metas[0], nil
}

// blockTxs returns the transactions of a block, fetching neighbours in the same request.
func (k *Koios) blockTxs(ctx context.Context, m blockMeta) ([]koiosTx, error) {
	if m.TxCount == 0 {
		return nil, nil
	}
	if txs, ok := k.txsByBlock.Get(m.Hash); ok {
		return txs, nil
	}
	tip, err := k.Tip(ctx)
	if err != nil {
		return nil, err
	}
	hashes := []string{m.Hash}
	final := m.Height <= tip.Height-finalDepth
	if final {
		for h := m.Height + 1; h <= m.Height+metaBatch && len(hashes) < txBatch; h++ {
			next, ok := k.metaByHeight.Get(h)
			if !ok {
				break
			}
			if next.TxCount > 0 && !k.txsByBlock.Contains(next.Hash) {
				hashes = append(hashes, next.Hash)
			}
		}
	}
	body, err := k.do(ctx, http.MethodPost, "/block_tx_info", map[string]any{
		"_block_hashes": hashes, "_inputs": true, "_assets": true,
		"_metadata": false, "_withdrawals": false, "_certs": false, "_scripts": false, "_bytecode": false,
	})
	if err != nil {
		return nil, err
	}
	var all []koiosTx
	if err := json.Unmarshal(body, &all); err != nil {
		return nil, fmt.Errorf("bad block_tx_info response: %w", err)
	}
	byBlock := map[string][]koiosTx{}
	for _, tx := range all {
		byBlock[tx.BlockHash] = append(byBlock[tx.BlockHash], tx)
	}
	for _, h := range hashes {
		txs := byBlock[h]
		sort.Slice(txs, func(i, j int) bool { return txs[i].TxBlockIndex < txs[j].TxBlockIndex })
		if final {
			k.txsByBlock.Add(h, txs)
			for _, tx := range txs {
				k.txByHash.Add(tx.TxHash, tx)
			}
		}
	}
	return byBlock[m.Hash], nil
}

func (k *Koios) txInfo(ctx context.Context, hash string) (koiosTx, error) {
	if tx, ok := k.txByHash.Get(hash); ok {
		return tx, nil
	}
	body, err := k.do(ctx, http.MethodPost, "/tx_info", map[string]any{
		"_tx_hashes": []string{hash}, "_inputs": true, "_assets": true,
		"_metadata": false, "_withdrawals": false, "_certs": false, "_scripts": false, "_bytecode": false,
	})
	if err != nil {
		return koiosTx{}, err
	}
	var txs []koiosTx
	if err := json.Unmarshal(body, &txs); err != nil {
		return koiosTx{}, fmt.Errorf("bad tx_info response: %w", err)
	}
	if len(txs) == 0 {
		return koiosTx{}, errNotFound
	}
	tx := txs[0]
	if tip, err := k.Tip(ctx); err == nil && tx.BlockHeight > 0 && tx.BlockHeight <= tip.Height-finalDepth {
		k.txByHash.Add(hash, tx)
	}
	return tx, nil
}

// ---------- Rosetta rendering ----------

var ada = map[string]any{"symbol": "ADA", "decimals": 6}

func tokenBundle(assets []koiosAsset) []map[string]any {
	byPolicy := map[string][]map[string]any{}
	var order []string
	for _, a := range assets {
		if _, ok := byPolicy[a.PolicyID]; !ok {
			order = append(order, a.PolicyID)
		}
		byPolicy[a.PolicyID] = append(byPolicy[a.PolicyID], map[string]any{
			"value":    a.Quantity,
			"currency": map[string]any{"symbol": a.AssetName, "decimals": 0},
		})
	}
	out := make([]map[string]any, 0, len(order))
	for _, p := range order {
		out = append(out, map[string]any{"policyId": p, "tokens": byPolicy[p]})
	}
	return out
}

func rosettaTx(tx koiosTx) map[string]any {
	ops := make([]map[string]any, 0, len(tx.Inputs)+len(tx.Outputs))
	idx := 0
	add := func(typ string, io koiosIO, value, coinID, action string) {
		op := map[string]any{
			"operation_identifier": map[string]any{"index": idx},
			"type":                 typ,
			"status":               "success",
			"account":              map[string]any{"address": io.address()},
			"amount":               map[string]any{"value": value, "currency": ada},
			"coin_change": map[string]any{
				"coin_identifier": map[string]any{"identifier": coinID},
				"coin_action":     action,
			},
		}
		if len(io.AssetList) > 0 {
			op["metadata"] = map[string]any{"tokenBundle": tokenBundle(io.AssetList)}
		}
		ops = append(ops, op)
		idx++
	}
	for _, in := range tx.Inputs {
		add("input", in, "-"+in.Value, fmt.Sprintf("%s:%d", in.TxHash, in.TxIndex), "coin_spent")
	}
	for _, out := range tx.Outputs {
		add("output", out, out.Value, fmt.Sprintf("%s:%d", tx.TxHash, out.TxIndex), "coin_created")
	}
	return map[string]any{
		"transaction_identifier": map[string]any{"hash": tx.TxHash},
		"operations":             ops,
		"metadata":               map[string]any{"size": tx.TxSize, "scriptSize": 0},
	}
}

func blockID(m blockMeta) map[string]any {
	return map[string]any{"index": m.Height, "hash": m.Hash}
}

// ---------- HTTP ----------

type rosettaError struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	Retriable bool   `json:"retriable"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (k *Koios) fail(w http.ResponseWriter, r *http.Request, code int, msg string, retriable bool) {
	reqlog.SetError(r.Context(), msg)
	writeJSON(w, http.StatusInternalServerError, rosettaError{Code: code, Message: msg, Retriable: retriable})
}

type rosettaRequest struct {
	Network *struct {
		Blockchain string `json:"blockchain"`
		Network    string `json:"network"`
	} `json:"network_identifier"`
	Block *struct {
		Index *json.Number `json:"index"`
		Hash  string       `json:"hash"`
	} `json:"block_identifier"`
	Transaction *struct {
		Hash string `json:"hash"`
	} `json:"transaction_identifier"`
	Account *struct {
		Address string `json:"address"`
	} `json:"account_identifier"`
}

func (k *Koios) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path := strings.TrimRight(r.URL.Path, "/")
	reqlog.SetMethod(ctx, path)
	if r.Method != http.MethodPost {
		k.fail(w, r, 4000, "Rosetta endpoints accept POST only", false)
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var req rosettaRequest
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			k.fail(w, r, 4000, "Invalid request body", false)
			return
		}
	}
	if req.Network != nil && req.Network.Network != "" && req.Network.Network != k.network {
		k.fail(w, r, 4002, fmt.Sprintf("Network not found: gateway serves %s, request asks for %s", k.network, req.Network.Network), false)
		return
	}
	upErr := func(err error) { k.fail(w, r, 5000, "Upstream error: "+err.Error(), true) }

	switch path {
	case "/network/list":
		writeJSON(w, http.StatusOK, map[string]any{"network_identifiers": []any{
			map[string]any{"blockchain": "cardano", "network": k.network}}})

	case "/network/options":
		writeJSON(w, http.StatusOK, map[string]any{
			"version": map[string]any{"rosetta_version": "1.4.13", "node_version": "koios", "middleware_version": "testnet-gateway"},
			"allow": map[string]any{
				"operation_statuses":        []any{map[string]any{"status": "success", "successful": true}},
				"operation_types":           []string{"input", "output"},
				"errors":                    []any{},
				"historical_balance_lookup": false,
			},
		})

	case "/network/status":
		tip, err := k.Tip(ctx)
		if err != nil {
			upErr(err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"current_block_identifier": blockID(tip),
			"current_block_timestamp":  tip.Time * 1000,
			"peers":                    []any{},
		})

	case "/block", "/block/transaction":
		if req.Block == nil {
			k.fail(w, r, 4000, "block_identifier is required", false)
			return
		}
		var m blockMeta
		var err error
		switch {
		case req.Block.Index != nil:
			h, perr := strconv.ParseInt(req.Block.Index.String(), 10, 64)
			if perr != nil {
				k.fail(w, r, 4000, "Invalid block index", false)
				return
			}
			m, err = k.blockByHeight(ctx, h)
		case req.Block.Hash != "":
			m, err = k.blockByHash(ctx, req.Block.Hash)
		default:
			m, err = k.Tip(ctx)
			if err == nil {
				m, err = k.blockByHeight(ctx, m.Height)
			}
		}
		if errors.Is(err, errNotFound) {
			k.fail(w, r, 4001, "Block not found", false)
			return
		}
		if err != nil {
			upErr(err)
			return
		}
		txs, err := k.blockTxs(ctx, m)
		if err != nil {
			upErr(err)
			return
		}
		if path == "/block/transaction" {
			if req.Transaction == nil {
				k.fail(w, r, 4000, "transaction_identifier is required", false)
				return
			}
			for _, tx := range txs {
				if tx.TxHash == req.Transaction.Hash {
					writeJSON(w, http.StatusOK, map[string]any{"transaction": rosettaTx(tx)})
					return
				}
			}
			k.fail(w, r, 4006, "Transaction not found", false)
			return
		}
		rtxs := make([]any, 0, len(txs))
		for _, tx := range txs {
			rtxs = append(rtxs, rosettaTx(tx))
		}
		block := map[string]any{
			"block_identifier": blockID(m),
			"timestamp":        m.Time * 1000,
			"transactions":     rtxs,
			"metadata": map[string]any{
				"transactionsCount": m.TxCount, "size": m.Size, "epochNo": m.Epoch, "slotNo": m.Slot, "createdBy": m.Pool,
			},
		}
		if m.Height > 0 {
			block["parent_block_identifier"] = map[string]any{"index": m.Height - 1, "hash": m.Parent}
		} else {
			block["parent_block_identifier"] = blockID(m)
		}
		writeJSON(w, http.StatusOK, map[string]any{"block": block})

	case "/search/transactions":
		if req.Transaction == nil || req.Transaction.Hash == "" {
			k.fail(w, r, 4000, "Only search by transaction_identifier is supported", false)
			return
		}
		tx, err := k.txInfo(ctx, req.Transaction.Hash)
		if errors.Is(err, errNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"transactions": []any{}, "total_count": 0})
			return
		}
		if err != nil {
			upErr(err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"transactions": []any{map[string]any{
				"block_identifier": map[string]any{"index": tx.BlockHeight, "hash": tx.BlockHash},
				"transaction":      rosettaTx(tx),
			}},
			"total_count": 1,
		})

	case "/account/balance":
		if req.Account == nil || req.Account.Address == "" {
			k.fail(w, r, 4000, "account_identifier.address is required", false)
			return
		}
		tip, err := k.Tip(ctx)
		if err != nil {
			upErr(err)
			return
		}
		body, err := k.do(ctx, http.MethodPost, "/address_info", map[string]any{"_addresses": []string{req.Account.Address}})
		if err != nil {
			upErr(err)
			return
		}
		var infos []struct {
			Balance string `json:"balance"`
		}
		_ = json.Unmarshal(body, &infos)
		balance := "0"
		if len(infos) > 0 && infos[0].Balance != "" {
			balance = infos[0].Balance
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"block_identifier": blockID(tip),
			"balances":         []any{map[string]any{"value": balance, "currency": ada}},
		})

	default:
		writeJSON(w, http.StatusNotFound, rosettaError{Code: 4004, Message: "Endpoint not supported by the gateway: " + path})
	}
}
