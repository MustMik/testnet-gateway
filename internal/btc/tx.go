package btc

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"testnet-gateway/internal/chains"
)

var errShort = errors.New("unexpected end of data")

type reader struct {
	b   []byte
	pos int
}

func (r *reader) take(n int) ([]byte, error) {
	if n < 0 || r.pos+n > len(r.b) {
		return nil, errShort
	}
	out := r.b[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *reader) u32() (uint32, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (r *reader) u64() (uint64, error) {
	b, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (r *reader) varint() (uint64, error) {
	b, err := r.take(1)
	if err != nil {
		return 0, err
	}
	switch b[0] {
	case 0xfd:
		v, err := r.take(2)
		if err != nil {
			return 0, err
		}
		return uint64(binary.LittleEndian.Uint16(v)), nil
	case 0xfe:
		v, err := r.u32()
		return uint64(v), err
	case 0xff:
		return r.u64()
	}
	return uint64(b[0]), nil
}

func (r *reader) varbytes() ([]byte, error) {
	n, err := r.varint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(r.b)) {
		return nil, errShort
	}
	return r.take(int(n))
}

type txIn struct {
	prevHash []byte // internal byte order
	prevN    uint32
	script   []byte
	sequence uint32
	witness  [][]byte
}

type txOut struct {
	value  uint64
	script []byte
}

// Tx is a parsed transaction.
type Tx struct {
	Version  int32
	Inputs   []txIn
	Outputs  []txOut
	LockTime uint32
	Raw      []byte // full serialization (with witness)
	TxID     string
	Hash     string // wtxid
	Size     int
	VSize    int
	Weight   int
}

func reverseHex(b []byte) string {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[len(b)-1-i]
	}
	return hex.EncodeToString(out)
}

// parseTx parses one transaction from the start of r.
func parseTx(r *reader) (*Tx, error) {
	start := r.pos
	tx := &Tx{}
	v, err := r.u32()
	if err != nil {
		return nil, err
	}
	tx.Version = int32(v)

	segwit := false
	if r.pos+2 <= len(r.b) && r.b[r.pos] == 0x00 && r.b[r.pos+1] != 0x00 {
		if r.b[r.pos+1] != 0x01 {
			return nil, fmt.Errorf("unsupported transaction flag 0x%02x", r.b[r.pos+1])
		}
		segwit = true
		r.pos += 2
	}
	bodyStart := r.pos

	nIn, err := r.varint()
	if err != nil {
		return nil, err
	}
	if nIn > uint64(len(r.b)) {
		return nil, errShort
	}
	tx.Inputs = make([]txIn, nIn)
	for i := range tx.Inputs {
		in := &tx.Inputs[i]
		if in.prevHash, err = r.take(32); err != nil {
			return nil, err
		}
		if in.prevN, err = r.u32(); err != nil {
			return nil, err
		}
		if in.script, err = r.varbytes(); err != nil {
			return nil, err
		}
		if in.sequence, err = r.u32(); err != nil {
			return nil, err
		}
	}
	nOut, err := r.varint()
	if err != nil {
		return nil, err
	}
	if nOut > uint64(len(r.b)) {
		return nil, errShort
	}
	tx.Outputs = make([]txOut, nOut)
	for i := range tx.Outputs {
		out := &tx.Outputs[i]
		if out.value, err = r.u64(); err != nil {
			return nil, err
		}
		if out.script, err = r.varbytes(); err != nil {
			return nil, err
		}
	}
	bodyEnd := r.pos
	if segwit {
		for i := range tx.Inputs {
			n, err := r.varint()
			if err != nil {
				return nil, err
			}
			if n > uint64(len(r.b)) {
				return nil, errShort
			}
			for j := uint64(0); j < n; j++ {
				item, err := r.varbytes()
				if err != nil {
					return nil, err
				}
				tx.Inputs[i].witness = append(tx.Inputs[i].witness, item)
			}
		}
	}
	lockStart := r.pos
	if tx.LockTime, err = r.u32(); err != nil {
		return nil, err
	}
	tx.Raw = r.b[start:r.pos]
	tx.Size = len(tx.Raw)

	// txid is the hash of the serialization without marker, flag and witness.
	stripped := make([]byte, 0, 4+(bodyEnd-bodyStart)+4)
	stripped = append(stripped, r.b[start:start+4]...)
	stripped = append(stripped, r.b[bodyStart:bodyEnd]...)
	stripped = append(stripped, r.b[lockStart:r.pos]...)
	tx.TxID = reverseHex(sha256d(stripped))
	tx.Hash = tx.TxID
	if segwit {
		tx.Hash = reverseHex(sha256d(tx.Raw))
	}
	tx.Weight = len(stripped)*3 + tx.Size
	tx.VSize = (tx.Weight + 3) / 4
	return tx, nil
}

// ParseTxHex parses a hex encoded transaction that must be consumed completely.
func ParseTxHex(s string) (*Tx, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, err
	}
	r := &reader{b: b}
	tx, err := parseTx(r)
	if err != nil {
		return nil, err
	}
	if r.pos != len(b) {
		return nil, errors.New("extra data after transaction")
	}
	return tx, nil
}

// parseBlock parses a raw block (80 byte header followed by transactions).
func parseBlock(b []byte) ([]*Tx, error) {
	r := &reader{b: b}
	if _, err := r.take(80); err != nil {
		return nil, err
	}
	n, err := r.varint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(b)) {
		return nil, errShort
	}
	txs := make([]*Tx, 0, n)
	for i := uint64(0); i < n; i++ {
		tx, err := parseTx(r)
		if err != nil {
			return nil, fmt.Errorf("tx %d: %w", i, err)
		}
		txs = append(txs, tx)
	}
	if r.pos != len(b) {
		return nil, errors.New("extra data after block transactions")
	}
	return txs, nil
}

func isCoinbase(in txIn) bool {
	if in.prevN != 0xffffffff {
		return false
	}
	for _, c := range in.prevHash {
		if c != 0 {
			return false
		}
	}
	return true
}

// amount formats satoshis as a JSON number with fixed decimals (0.00012345).
func amount(sat uint64, decimals int) json.RawMessage {
	div := uint64(1)
	for i := 0; i < decimals; i++ {
		div *= 10
	}
	return json.RawMessage(fmt.Sprintf("%d.%0*d", sat/div, decimals, sat%div))
}

// Decode renders the transaction like bitcoind's decoderawtransaction.
func (tx *Tx) Decode(p *chains.BitcoinParams) map[string]any {
	vin := make([]map[string]any, 0, len(tx.Inputs))
	for _, in := range tx.Inputs {
		item := map[string]any{}
		if isCoinbase(in) {
			item["coinbase"] = hex.EncodeToString(in.script)
		} else {
			item["txid"] = reverseHex(in.prevHash)
			item["vout"] = in.prevN
			item["scriptSig"] = map[string]any{"asm": scriptAsm(in.script), "hex": hex.EncodeToString(in.script)}
		}
		if len(in.witness) > 0 {
			w := make([]string, len(in.witness))
			for i, it := range in.witness {
				w[i] = hex.EncodeToString(it)
			}
			item["txinwitness"] = w
		}
		item["sequence"] = in.sequence
		vin = append(vin, item)
	}
	vout := make([]map[string]any, 0, len(tx.Outputs))
	for n, out := range tx.Outputs {
		typ, addr := classifyScript(p, out.script)
		spk := map[string]any{
			"asm":  scriptAsm(out.script),
			"hex":  hex.EncodeToString(out.script),
			"type": typ,
		}
		if addr != "" {
			spk["address"] = addr
		}
		vout = append(vout, map[string]any{"value": amount(out.value, p.CoinDecimals), "n": n, "scriptPubKey": spk})
	}
	return map[string]any{
		"txid":     tx.TxID,
		"hash":     tx.Hash,
		"version":  tx.Version,
		"size":     tx.Size,
		"vsize":    tx.VSize,
		"weight":   tx.Weight,
		"locktime": tx.LockTime,
		"vin":      vin,
		"vout":     vout,
	}
}

// prevTxids returns the distinct previous transaction ids spent by the transaction.
func (tx *Tx) prevTxids() []string {
	var out []string
	for _, in := range tx.Inputs {
		if !isCoinbase(in) {
			out = append(out, reverseHex(in.prevHash))
		}
	}
	return out
}
