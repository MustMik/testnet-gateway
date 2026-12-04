package btc

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"testnet-gateway/internal/chains"
)

var opcodeNames = map[byte]string{
	0x4f: "-1", 0x50: "OP_RESERVED", 0x61: "OP_NOP", 0x62: "OP_VER", 0x63: "OP_IF", 0x64: "OP_NOTIF",
	0x65: "OP_VERIF", 0x66: "OP_VERNOTIF", 0x67: "OP_ELSE", 0x68: "OP_ENDIF", 0x69: "OP_VERIFY", 0x6a: "OP_RETURN",
	0x6b: "OP_TOALTSTACK", 0x6c: "OP_FROMALTSTACK", 0x6d: "OP_2DROP", 0x6e: "OP_2DUP", 0x6f: "OP_3DUP",
	0x70: "OP_2OVER", 0x71: "OP_2ROT", 0x72: "OP_2SWAP", 0x73: "OP_IFDUP", 0x74: "OP_DEPTH", 0x75: "OP_DROP",
	0x76: "OP_DUP", 0x77: "OP_NIP", 0x78: "OP_OVER", 0x79: "OP_PICK", 0x7a: "OP_ROLL", 0x7b: "OP_ROT",
	0x7c: "OP_SWAP", 0x7d: "OP_TUCK", 0x7e: "OP_CAT", 0x7f: "OP_SUBSTR", 0x80: "OP_LEFT", 0x81: "OP_RIGHT",
	0x82: "OP_SIZE", 0x83: "OP_INVERT", 0x84: "OP_AND", 0x85: "OP_OR", 0x86: "OP_XOR", 0x87: "OP_EQUAL",
	0x88: "OP_EQUALVERIFY", 0x89: "OP_RESERVED1", 0x8a: "OP_RESERVED2", 0x8b: "OP_1ADD", 0x8c: "OP_1SUB",
	0x8d: "OP_2MUL", 0x8e: "OP_2DIV", 0x8f: "OP_NEGATE", 0x90: "OP_ABS", 0x91: "OP_NOT", 0x92: "OP_0NOTEQUAL",
	0x93: "OP_ADD", 0x94: "OP_SUB", 0x95: "OP_MUL", 0x96: "OP_DIV", 0x97: "OP_MOD", 0x98: "OP_LSHIFT",
	0x99: "OP_RSHIFT", 0x9a: "OP_BOOLAND", 0x9b: "OP_BOOLOR", 0x9c: "OP_NUMEQUAL", 0x9d: "OP_NUMEQUALVERIFY",
	0x9e: "OP_NUMNOTEQUAL", 0x9f: "OP_LESSTHAN", 0xa0: "OP_GREATERTHAN", 0xa1: "OP_LESSTHANOREQUAL",
	0xa2: "OP_GREATERTHANOREQUAL", 0xa3: "OP_MIN", 0xa4: "OP_MAX", 0xa5: "OP_WITHIN", 0xa6: "OP_RIPEMD160",
	0xa7: "OP_SHA1", 0xa8: "OP_SHA256", 0xa9: "OP_HASH160", 0xaa: "OP_HASH256", 0xab: "OP_CODESEPARATOR",
	0xac: "OP_CHECKSIG", 0xad: "OP_CHECKSIGVERIFY", 0xae: "OP_CHECKMULTISIG", 0xaf: "OP_CHECKMULTISIGVERIFY",
	0xb0: "OP_NOP1", 0xb1: "OP_CHECKLOCKTIMEVERIFY", 0xb2: "OP_CHECKSEQUENCEVERIFY", 0xb3: "OP_NOP4",
	0xb4: "OP_NOP5", 0xb5: "OP_NOP6", 0xb6: "OP_NOP7", 0xb7: "OP_NOP8", 0xb8: "OP_NOP9", 0xb9: "OP_NOP10",
	0xba: "OP_CHECKSIGADD",
}

// scriptAsm renders a script the way bitcoind does (data pushes as hex, small ints as numbers).
func scriptAsm(s []byte) string {
	var parts []string
	for i := 0; i < len(s); {
		op := s[i]
		i++
		var n int
		switch {
		case op == 0x00:
			parts = append(parts, "0")
			continue
		case op <= 0x4b:
			n = int(op)
		case op == 0x4c:
			if i+1 > len(s) {
				return strings.Join(append(parts, "[error]"), " ")
			}
			n = int(s[i])
			i++
		case op == 0x4d:
			if i+2 > len(s) {
				return strings.Join(append(parts, "[error]"), " ")
			}
			n = int(binary.LittleEndian.Uint16(s[i:]))
			i += 2
		case op == 0x4e:
			if i+4 > len(s) {
				return strings.Join(append(parts, "[error]"), " ")
			}
			n = int(binary.LittleEndian.Uint32(s[i:]))
			i += 4
		case op >= 0x51 && op <= 0x60:
			parts = append(parts, fmt.Sprint(int(op)-0x50))
			continue
		default:
			name, ok := opcodeNames[op]
			if !ok {
				name = "OP_UNKNOWN"
			}
			parts = append(parts, name)
			continue
		}
		if i+n > len(s) {
			return strings.Join(append(parts, "[error]"), " ")
		}
		parts = append(parts, hex.EncodeToString(s[i:i+n]))
		i += n
	}
	return strings.Join(parts, " ")
}

// classifyScript returns the bitcoind script type and, when it has one, the address.
func classifyScript(p *chains.BitcoinParams, s []byte) (typ, address string) {
	l := len(s)
	switch {
	case l == 25 && s[0] == 0x76 && s[1] == 0xa9 && s[2] == 0x14 && s[23] == 0x88 && s[24] == 0xac:
		return "pubkeyhash", base58Check(p.PubKeyHash, s[3:23])
	case l == 23 && s[0] == 0xa9 && s[1] == 0x14 && s[22] == 0x87:
		return "scripthash", base58Check(p.ScriptHash[0], s[2:22])
	case l >= 1 && s[0] == 0x6a:
		return "nulldata", ""
	case (l == 35 && s[0] == 0x21 && s[34] == 0xac) || (l == 67 && s[0] == 0x41 && s[66] == 0xac):
		return "pubkey", ""
	}
	if l >= 4 && l <= 42 && (s[0] == 0x00 || (s[0] >= 0x51 && s[0] <= 0x60)) && int(s[1]) == l-2 {
		version := byte(0)
		if s[0] != 0x00 {
			version = s[0] - 0x50
		}
		program := s[2:]
		switch {
		case version == 0 && len(program) == 20:
			typ = "witness_v0_keyhash"
		case version == 0 && len(program) == 32:
			typ = "witness_v0_scripthash"
		case version == 0:
			return "nonstandard", ""
		case version == 1 && len(program) == 32:
			typ = "witness_v1_taproot"
		case version == 1 && len(program) == 2 && program[0] == 0x4e && program[1] == 0x73:
			typ = "anchor"
		default:
			typ = "witness_unknown"
		}
		if p.Bech32HRP == "" {
			return "nonstandard", ""
		}
		addr, err := segwitEncode(p.Bech32HRP, version, program)
		if err != nil {
			return "nonstandard", ""
		}
		return typ, addr
	}
	if l >= 3 && s[l-1] == 0xae && s[0] >= 0x51 && s[0] <= 0x60 && s[l-2] >= 0x51 && s[l-2] <= 0x60 {
		return "multisig", ""
	}
	return "nonstandard", ""
}
