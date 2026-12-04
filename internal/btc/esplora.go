package btc

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"

	"testnet-gateway/internal/chains"
	"testnet-gateway/internal/reqlog"
	"testnet-gateway/internal/upstream"
)

const (
	// Blocks deeper than this are treated as final for caching height -> hash.
	finalDepth      = 6
	tipCacheTTL     = 3 * time.Second
	prefetchWorkers = 4
	prefetchQueue   = 20000
)

var errNotFound = errors.New("not found")

type esploraBlock struct {
	ID                string  `json:"id"`
	Height            int64   `json:"height"`
	Version           int64   `json:"version"`
	Timestamp         int64   `json:"timestamp"`
	TxCount           int     `json:"tx_count"`
	Size              int     `json:"size"`
	Weight            int     `json:"weight"`
	MerkleRoot        string  `json:"merkle_root"`
	PreviousBlockHash string  `json:"previousblockhash"`
	MedianTime        int64   `json:"mediantime"`
	Nonce             uint64  `json:"nonce"`
	Bits              uint64  `json:"bits"`
	Difficulty        float64 `json:"difficulty"`
}

type esplora struct {
	pool   *upstream.Pool
	params *chains.BitcoinParams

	txHex      *lru.Cache[string, string]
	blockTxids *lru.Cache[string, []string]
	blockMeta  *lru.Cache[string, esploraBlock]
	hashAt     *lru.Cache[int64, string]
	group      singleflight.Group

	tipMu     sync.Mutex
	tipHeight int64
	tipAt     time.Time

	prefetch chan string
	ctx      context.Context
	cancel   context.CancelFunc
}

// NewEsplora builds a Bitcoin Core facade over Esplora REST upstreams.
func NewEsplora(p *chains.BitcoinParams, urls []string, rps float64) (*Server, error) {
	pool, err := upstream.NewPool(urls, rps, "", "", 60*time.Second)
	if err != nil {
		return nil, err
	}
	e := &esplora{pool: pool, params: p, prefetch: make(chan string, prefetchQueue)}
	e.txHex, _ = lru.New[string, string](200000)
	e.blockTxids, _ = lru.New[string, []string](256)
	e.blockMeta, _ = lru.New[string, esploraBlock](4096)
	e.hashAt, _ = lru.New[int64, string](100000)
	e.ctx, e.cancel = context.WithCancel(context.Background())
	for i := 0; i < prefetchWorkers; i++ {
		go e.prefetchWorker()
	}
	return &Server{b: e}, nil
}

func (e *esplora) close() { e.cancel() }

// get performs a GET and maps 400/404 to errNotFound.
func (e *esplora) get(ctx context.Context, path string) ([]byte, error) {
	resp, err := e.pool.Do(ctx, upstream.Request{Method: http.MethodGet, Path: path})
	if err != nil {
		return nil, err
	}
	reqlog.SetUpstream(ctx, resp.Upstream)
	switch {
	case resp.Status >= 200 && resp.Status < 300:
		return resp.Body, nil
	case resp.Status == http.StatusNotFound || resp.Status == http.StatusBadRequest:
		return nil, errNotFound
	}
	return nil, fmt.Errorf("%s: HTTP %d %s", resp.Upstream, resp.Status, strings.TrimSpace(string(resp.Body)))
}

func upstreamErr(err error) *RPCError {
	return rpcErr(errMisc, "upstream error: %v", err)
}

func (e *esplora) height(ctx context.Context) (int64, error) {
	e.tipMu.Lock()
	if time.Since(e.tipAt) < tipCacheTTL {
		h := e.tipHeight
		e.tipMu.Unlock()
		return h, nil
	}
	e.tipMu.Unlock()
	v, err, _ := e.group.Do("tip", func() (any, error) {
		body, err := e.get(ctx, "/blocks/tip/height")
		if err != nil {
			return int64(0), err
		}
		h, err := strconv.ParseInt(strings.TrimSpace(string(body)), 10, 64)
		if err != nil {
			return int64(0), fmt.Errorf("bad tip height %q", body)
		}
		e.tipMu.Lock()
		e.tipHeight, e.tipAt = h, time.Now()
		e.tipMu.Unlock()
		return h, nil
	})
	if err != nil {
		return 0, err
	}
	return v.(int64), nil
}

func (e *esplora) blockHash(ctx context.Context, h int64) (string, *RPCError) {
	if hash, ok := e.hashAt.Get(h); ok {
		return hash, nil
	}
	tip, err := e.height(ctx)
	if err != nil {
		return "", upstreamErr(err)
	}
	if h < 0 || h > tip {
		return "", rpcErr(errInvalidParam, "Block height out of range")
	}
	body, err := e.get(ctx, "/block-height/"+strconv.FormatInt(h, 10))
	if errors.Is(err, errNotFound) {
		return "", rpcErr(errInvalidParam, "Block height out of range")
	}
	if err != nil {
		return "", upstreamErr(err)
	}
	hash := strings.TrimSpace(string(body))
	if h <= tip-finalDepth {
		e.hashAt.Add(h, hash)
	}
	return hash, nil
}

func (e *esplora) meta(ctx context.Context, hash string) (esploraBlock, *RPCError) {
	if !isHex64(hash) {
		return esploraBlock{}, rpcErr(errInvalidParam, "blockhash must be of length 64 (not %d, for '%s')", len(hash), hash)
	}
	hash = strings.ToLower(hash)
	if m, ok := e.blockMeta.Get(hash); ok {
		return m, nil
	}
	body, err := e.get(ctx, "/block/"+hash)
	if errors.Is(err, errNotFound) {
		return esploraBlock{}, rpcErr(errInvalidAddress, "Block not found")
	}
	if err != nil {
		return esploraBlock{}, upstreamErr(err)
	}
	var m esploraBlock
	if err := json.Unmarshal(body, &m); err != nil {
		return esploraBlock{}, upstreamErr(fmt.Errorf("bad block json: %w", err))
	}
	e.blockMeta.Add(hash, m)
	return m, nil
}

// blockTxs returns the block's txids and, when the raw block could be parsed, the transactions.
func (e *esplora) blockTxs(ctx context.Context, hash string) ([]string, []*Tx, *RPCError) {
	if ids, ok := e.blockTxids.Get(hash); ok {
		return ids, nil, nil
	}
	if e.params.RawBlocks {
		body, err := e.get(ctx, "/block/"+hash+"/raw")
		if err == nil {
			if txs, perr := parseBlock(body); perr == nil {
				ids := make([]string, len(txs))
				for i, tx := range txs {
					ids[i] = tx.TxID
					e.txHex.Add(tx.TxID, hex.EncodeToString(tx.Raw))
				}
				e.blockTxids.Add(hash, ids)
				return ids, txs, nil
			} else {
				log.Printf("btc: cannot parse raw block %s: %v", hash, perr)
			}
		} else if !errors.Is(err, errNotFound) {
			log.Printf("btc: raw block %s: %v", hash, err)
		}
	}
	body, err := e.get(ctx, "/block/"+hash+"/txids")
	if errors.Is(err, errNotFound) {
		return nil, nil, rpcErr(errInvalidAddress, "Block not found")
	}
	if err != nil {
		return nil, nil, upstreamErr(err)
	}
	var ids []string
	if err := json.Unmarshal(body, &ids); err != nil {
		return nil, nil, upstreamErr(fmt.Errorf("bad txids json: %w", err))
	}
	e.blockTxids.Add(hash, ids)
	return ids, nil, nil
}

func (e *esplora) rawTx(ctx context.Context, txid string) (string, *RPCError) {
	if !isHex64(txid) {
		return "", rpcErr(errInvalidParam, "txid must be of length 64 (not %d, for '%s')", len(txid), txid)
	}
	txid = strings.ToLower(txid)
	if h, ok := e.txHex.Get(txid); ok {
		return h, nil
	}
	v, err, _ := e.group.Do("tx:"+txid, func() (any, error) {
		body, err := e.get(ctx, "/tx/"+txid+"/hex")
		if err != nil {
			return "", err
		}
		h := strings.TrimSpace(string(body))
		e.txHex.Add(txid, h)
		return h, nil
	})
	if errors.Is(err, errNotFound) {
		return "", rpcErr(errInvalidAddress, "No such mempool or blockchain transaction. Use gettransaction for wallet transactions.")
	}
	if err != nil {
		return "", upstreamErr(err)
	}
	return v.(string), nil
}

// queuePrevTxs warms the cache with the transactions spent by the block,
// because block watchers usually ask getrawtransaction for every input right after getblock.
func (e *esplora) queuePrevTxs(txs []*Tx) {
	seen := map[string]bool{}
	for _, tx := range txs {
		for _, id := range tx.prevTxids() {
			if seen[id] || e.txHex.Contains(id) {
				continue
			}
			seen[id] = true
			select {
			case e.prefetch <- id:
			default:
				return
			}
		}
	}
}

func (e *esplora) prefetchWorker() {
	for {
		select {
		case <-e.ctx.Done():
			return
		case id := <-e.prefetch:
			if e.txHex.Contains(id) {
				continue
			}
			ctx, cancel := context.WithTimeout(e.ctx, time.Minute)
			_, _ = e.rawTx(ctx, id)
			cancel()
		}
	}
}

func blockHeaderJSON(m esploraBlock, tip int64) map[string]any {
	out := map[string]any{
		"hash":          m.ID,
		"confirmations": tip - m.Height + 1,
		"height":        m.Height,
		"version":       m.Version,
		"versionHex":    fmt.Sprintf("%08x", uint32(m.Version)),
		"merkleroot":    m.MerkleRoot,
		"time":          m.Timestamp,
		"mediantime":    m.MedianTime,
		"nonce":         m.Nonce,
		"bits":          fmt.Sprintf("%08x", m.Bits),
		"difficulty":    m.Difficulty,
		"nTx":           m.TxCount,
	}
	if m.PreviousBlockHash != "" {
		out["previousblockhash"] = m.PreviousBlockHash
	}
	return out
}

func (e *esplora) call(ctx context.Context, method string, raw json.RawMessage) (any, *RPCError) {
	p, perr := positional(method, raw)
	if perr != nil {
		return nil, perr
	}
	switch method {
	case "getblockcount":
		h, err := e.height(ctx)
		if err != nil {
			return nil, upstreamErr(err)
		}
		return h, nil

	case "getbestblockhash":
		body, err := e.get(ctx, "/blocks/tip/hash")
		if err != nil {
			return nil, upstreamErr(err)
		}
		return strings.TrimSpace(string(body)), nil

	case "getblockhash":
		h, rerr := p.int(0, "height", -1)
		if rerr != nil {
			return nil, rerr
		}
		if !p.has(0) {
			return nil, rpcErr(errMisc, "missing required parameter height")
		}
		return e.blockHash(ctx, h)

	case "getblockheader":
		hash, rerr := p.str(0, "blockhash")
		if rerr != nil {
			return nil, rerr
		}
		if p.boolOrInt(1, 1) == 0 {
			if !isHex64(hash) {
				return nil, rpcErr(errInvalidParam, "blockhash must be of length 64")
			}
			body, err := e.get(ctx, "/block/"+strings.ToLower(hash)+"/header")
			if errors.Is(err, errNotFound) {
				return nil, rpcErr(errInvalidAddress, "Block not found")
			}
			if err != nil {
				return nil, upstreamErr(err)
			}
			return strings.TrimSpace(string(body)), nil
		}
		m, rerr := e.meta(ctx, hash)
		if rerr != nil {
			return nil, rerr
		}
		tip, err := e.height(ctx)
		if err != nil {
			return nil, upstreamErr(err)
		}
		return blockHeaderJSON(m, tip), nil

	case "getblock":
		hash, rerr := p.str(0, "blockhash")
		if rerr != nil {
			return nil, rerr
		}
		verbosity := p.boolOrInt(1, 1)
		m, rerr := e.meta(ctx, hash)
		if rerr != nil {
			return nil, rerr
		}
		hash = m.ID
		if verbosity == 0 {
			body, err := e.get(ctx, "/block/"+hash+"/raw")
			if err != nil {
				return nil, upstreamErr(err)
			}
			return hex.EncodeToString(body), nil
		}
		ids, txs, rerr := e.blockTxs(ctx, hash)
		if rerr != nil {
			return nil, rerr
		}
		tip, err := e.height(ctx)
		if err != nil {
			return nil, upstreamErr(err)
		}
		out := blockHeaderJSON(m, tip)
		out["size"] = m.Size
		out["weight"] = m.Weight
		out["strippedsize"] = (m.Weight - m.Size) / 3
		if txs != nil {
			e.queuePrevTxs(txs)
		}
		if verbosity >= 2 {
			decoded := make([]any, 0, len(ids))
			for i, id := range ids {
				var tx *Tx
				if txs != nil {
					tx = txs[i]
				} else {
					h, rerr := e.rawTx(ctx, id)
					if rerr != nil {
						return nil, rerr
					}
					var perr error
					if tx, perr = ParseTxHex(h); perr != nil {
						return nil, rpcErr(errDeserialization, "TX decode failed for %s: %v", id, perr)
					}
				}
				d := tx.Decode(e.params)
				d["hex"] = hex.EncodeToString(tx.Raw)
				decoded = append(decoded, d)
			}
			out["tx"] = decoded
		} else {
			out["tx"] = ids
		}
		return out, nil

	case "getrawtransaction":
		txid, rerr := p.str(0, "txid")
		if rerr != nil {
			return nil, rerr
		}
		h, rerr := e.rawTx(ctx, txid)
		if rerr != nil {
			return nil, rerr
		}
		if p.boolOrInt(1, 0) == 0 {
			return h, nil
		}
		tx, err := ParseTxHex(h)
		if err != nil {
			return nil, rpcErr(errDeserialization, "TX decode failed: %v", err)
		}
		out := tx.Decode(e.params)
		out["hex"] = h
		body, err := e.get(ctx, "/tx/"+strings.ToLower(txid)+"/status")
		if err != nil {
			return nil, upstreamErr(err)
		}
		var st struct {
			Confirmed   bool   `json:"confirmed"`
			BlockHeight int64  `json:"block_height"`
			BlockHash   string `json:"block_hash"`
			BlockTime   int64  `json:"block_time"`
		}
		if json.Unmarshal(body, &st) == nil && st.Confirmed {
			tip, err := e.height(ctx)
			if err != nil {
				return nil, upstreamErr(err)
			}
			out["blockhash"] = st.BlockHash
			out["confirmations"] = tip - st.BlockHeight + 1
			out["time"] = st.BlockTime
			out["blocktime"] = st.BlockTime
		}
		return out, nil

	case "decoderawtransaction":
		h, rerr := p.str(0, "hexstring")
		if rerr != nil {
			return nil, rerr
		}
		tx, err := ParseTxHex(strings.TrimSpace(h))
		if err != nil {
			return nil, rpcErr(errDeserialization, "TX decode failed")
		}
		return tx.Decode(e.params), nil

	case "getrawmempool":
		if p.boolOrInt(0, 0) != 0 {
			return nil, rpcErr(errInvalidParam, "verbose=true is not supported by the gateway")
		}
		body, err := e.get(ctx, "/mempool/txids")
		if err != nil {
			return nil, upstreamErr(err)
		}
		var ids []string
		if err := json.Unmarshal(body, &ids); err != nil {
			return nil, upstreamErr(err)
		}
		return ids, nil

	case "validateaddress":
		addr, rerr := p.str(0, "address")
		if rerr != nil {
			return nil, rerr
		}
		return validateAddress(e.params, addr), nil

	case "estimatesmartfee":
		target, rerr := p.int(0, "conf_target", 6)
		if rerr != nil {
			return nil, rerr
		}
		body, err := e.get(ctx, "/fee-estimates")
		if err != nil {
			return nil, upstreamErr(err)
		}
		var est map[string]float64
		if err := json.Unmarshal(body, &est); err != nil || len(est) == 0 {
			return map[string]any{"errors": []string{"Insufficient data or no feerate found"}, "blocks": target}, nil
		}
		keys := make([]int, 0, len(est))
		for k := range est {
			if n, err := strconv.Atoi(k); err == nil {
				keys = append(keys, n)
			}
		}
		sort.Ints(keys)
		chosen := keys[len(keys)-1]
		for _, k := range keys {
			if int64(k) >= target {
				chosen = k
				break
			}
		}
		satPerVB := est[strconv.Itoa(chosen)]
		return map[string]any{"feerate": json.RawMessage(fmt.Sprintf("%.8f", satPerVB*1000/1e8)), "blocks": chosen}, nil

	case "sendrawtransaction":
		h, rerr := p.str(0, "hexstring")
		if rerr != nil {
			return nil, rerr
		}
		hdr := http.Header{}
		hdr.Set("Content-Type", "text/plain")
		resp, err := e.pool.Do(ctx, upstream.Request{Method: http.MethodPost, Path: "/tx", Body: []byte(strings.TrimSpace(h)), Header: hdr})
		if err != nil {
			return nil, upstreamErr(err)
		}
		reqlog.SetUpstream(ctx, resp.Upstream)
		if resp.Status < 200 || resp.Status >= 300 {
			return nil, rpcErr(errVerifyRejected, "%s", strings.TrimSpace(string(resp.Body)))
		}
		return strings.TrimSpace(string(resp.Body)), nil

	case "getblockchaininfo":
		tip, err := e.height(ctx)
		if err != nil {
			return nil, upstreamErr(err)
		}
		hash, rerr := e.blockHash(ctx, tip)
		if rerr != nil {
			return nil, rerr
		}
		m, rerr := e.meta(ctx, hash)
		if rerr != nil {
			return nil, rerr
		}
		return map[string]any{
			"chain":                e.params.Chain,
			"blocks":               tip,
			"headers":              tip,
			"bestblockhash":        hash,
			"difficulty":           m.Difficulty,
			"time":                 m.Timestamp,
			"mediantime":           m.MedianTime,
			"verificationprogress": 1,
			"initialblockdownload": false,
			"pruned":               false,
			"warnings":             "",
		}, nil

	case "getnetworkinfo":
		return map[string]any{
			"version":         280000,
			"subversion":      "/testnet-gateway:1.0/",
			"protocolversion": 70016,
			"connections":     len(e.pool.URLs()),
			"networkactive":   true,
			"relayfee":        json.RawMessage("0.00001000"),
			"incrementalfee":  json.RawMessage("0.00001000"),
			"warnings":        "",
		}, nil

	case "ping":
		return nil, nil

	case "uptime":
		return int64(time.Since(startTime).Seconds()), nil

	case "help":
		return "Supported by testnet-gateway: " + strings.Join(supportedMethods, ", "), nil
	}
	return nil, rpcErr(errMethodNotFound, "Method not found")
}

var startTime = time.Now()

var supportedMethods = []string{
	"getblockcount", "getbestblockhash", "getblockhash", "getblockheader", "getblock",
	"getrawtransaction", "decoderawtransaction", "getrawmempool", "validateaddress",
	"estimatesmartfee", "sendrawtransaction", "getblockchaininfo", "getnetworkinfo", "ping", "uptime", "help",
}
