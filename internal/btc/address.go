package btc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"testnet-gateway/internal/chains"
)

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func sha256d(b []byte) []byte {
	h := sha256.Sum256(b)
	h = sha256.Sum256(h[:])
	return h[:]
}

func base58Encode(b []byte) string {
	x := new(big.Int).SetBytes(b)
	base := big.NewInt(58)
	mod := new(big.Int)
	var out []byte
	for x.Sign() > 0 {
		x.DivMod(x, base, mod)
		out = append(out, base58Alphabet[mod.Int64()])
	}
	for _, c := range b {
		if c != 0 {
			break
		}
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

func base58Decode(s string) ([]byte, error) {
	x := new(big.Int)
	base := big.NewInt(58)
	for _, c := range []byte(s) {
		i := strings.IndexByte(base58Alphabet, c)
		if i < 0 {
			return nil, errors.New("invalid base58 character")
		}
		x.Mul(x, base)
		x.Add(x, big.NewInt(int64(i)))
	}
	out := x.Bytes()
	zeros := 0
	for zeros < len(s) && s[zeros] == '1' {
		zeros++
	}
	return append(make([]byte, zeros), out...), nil
}

func base58Check(version byte, payload []byte) string {
	b := append([]byte{version}, payload...)
	return base58Encode(append(b, sha256d(b)[:4]...))
}

// ---- bech32 / bech32m (BIP173 / BIP350) ----

const bech32Charset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

const (
	bech32Const  = 1
	bech32mConst = 0x2bc830a3
)

func bech32Polymod(values []byte) uint32 {
	gen := [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>i)&1 == 1 {
				chk ^= gen[i]
			}
		}
	}
	return chk
}

func hrpExpand(hrp string) []byte {
	out := make([]byte, 0, len(hrp)*2+1)
	for _, c := range []byte(hrp) {
		out = append(out, c>>5)
	}
	out = append(out, 0)
	for _, c := range []byte(hrp) {
		out = append(out, c&31)
	}
	return out
}

func convertBits(data []byte, from, to uint, pad bool) ([]byte, error) {
	acc, bits := uint32(0), uint(0)
	maxv := uint32(1)<<to - 1
	var out []byte
	for _, v := range data {
		if uint32(v)>>from != 0 {
			return nil, errors.New("invalid data range")
		}
		acc = acc<<from | uint32(v)
		bits += from
		for bits >= to {
			bits -= to
			out = append(out, byte(acc>>bits&maxv))
		}
	}
	if pad {
		if bits > 0 {
			out = append(out, byte(acc<<(to-bits)&maxv))
		}
	} else if bits >= from || acc<<(to-bits)&maxv != 0 {
		return nil, errors.New("invalid padding")
	}
	return out, nil
}

func segwitEncode(hrp string, version byte, program []byte) (string, error) {
	data, err := convertBits(program, 8, 5, true)
	if err != nil {
		return "", err
	}
	values := append([]byte{version}, data...)
	c := uint32(bech32Const)
	if version > 0 {
		c = bech32mConst
	}
	poly := bech32Polymod(append(append(hrpExpand(hrp), values...), 0, 0, 0, 0, 0, 0)) ^ c
	var sb strings.Builder
	sb.WriteString(hrp)
	sb.WriteByte('1')
	for _, v := range values {
		sb.WriteByte(bech32Charset[v])
	}
	for i := 0; i < 6; i++ {
		sb.WriteByte(bech32Charset[(poly>>uint(5*(5-i)))&31])
	}
	return sb.String(), nil
}

func segwitDecode(hrp, addr string) (byte, []byte, error) {
	if strings.ToLower(addr) != addr && strings.ToUpper(addr) != addr {
		return 0, nil, errors.New("mixed case")
	}
	addr = strings.ToLower(addr)
	pos := strings.LastIndexByte(addr, '1')
	if pos < 1 || pos+7 > len(addr) || len(addr) > 90 || addr[:pos] != hrp {
		return 0, nil, errors.New("wrong prefix")
	}
	var values []byte
	for _, c := range []byte(addr[pos+1:]) {
		i := strings.IndexByte(bech32Charset, c)
		if i < 0 {
			return 0, nil, errors.New("invalid character")
		}
		values = append(values, byte(i))
	}
	poly := bech32Polymod(append(hrpExpand(hrp), values...))
	data := values[:len(values)-6]
	if len(data) == 0 {
		return 0, nil, errors.New("empty data")
	}
	version := data[0]
	if version > 16 {
		return 0, nil, errors.New("invalid witness version")
	}
	want := uint32(bech32Const)
	if version > 0 {
		want = bech32mConst
	}
	if poly != want {
		return 0, nil, errors.New("invalid checksum")
	}
	program, err := convertBits(data[1:], 5, 8, false)
	if err != nil {
		return 0, nil, err
	}
	if len(program) < 2 || len(program) > 40 || (version == 0 && len(program) != 20 && len(program) != 32) {
		return 0, nil, errors.New("invalid witness program length")
	}
	return version, program, nil
}

// validateAddress implements the validateaddress RPC result.
func validateAddress(p *chains.BitcoinParams, addr string) map[string]any {
	invalid := map[string]any{"isvalid": false, "error_locations": []int{}, "error": "Invalid or unsupported address"}

	if p.Bech32HRP != "" && strings.HasPrefix(strings.ToLower(addr), p.Bech32HRP+"1") {
		version, program, err := segwitDecode(p.Bech32HRP, addr)
		if err != nil {
			invalid["error"] = "Invalid Bech32 address: " + err.Error()
			return invalid
		}
		op := byte(0)
		if version > 0 {
			op = 0x50 + version
		}
		script := append([]byte{op, byte(len(program))}, program...)
		return map[string]any{
			"isvalid":         true,
			"address":         addr,
			"scriptPubKey":    hex.EncodeToString(script),
			"isscript":        version == 0 && len(program) == 32,
			"iswitness":       true,
			"witness_version": version,
			"witness_program": hex.EncodeToString(program),
		}
	}

	raw, err := base58Decode(addr)
	if err != nil || len(raw) != 25 || !bytes.Equal(sha256d(raw[:21])[:4], raw[21:]) {
		return invalid
	}
	version, hash := raw[0], raw[1:21]
	var script []byte
	isScript := false
	switch {
	case version == p.PubKeyHash:
		script = append(append([]byte{0x76, 0xa9, 0x14}, hash...), 0x88, 0xac)
	case bytes.IndexByte(p.ScriptHash, version) >= 0:
		script = append(append([]byte{0xa9, 0x14}, hash...), 0x87)
		isScript = true
	default:
		invalid["error"] = "Address belongs to another network"
		return invalid
	}
	return map[string]any{
		"isvalid":      true,
		"address":      addr,
		"scriptPubKey": hex.EncodeToString(script),
		"isscript":     isScript,
		"iswitness":    false,
	}
}
