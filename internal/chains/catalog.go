// Package chains describes the networks the gateway can serve: default ports,
// network variants (testnet3 / testnet4 / ...) and public upstream endpoints.
package chains

// Kind tells the gateway which protocol a chain speaks to its clients.
type Kind string

const (
	KindBitcoin Kind = "bitcoin" // Bitcoin Core compatible JSON-RPC (BTC, LTC, BCH, DOGE)
	KindEVM     Kind = "evm"     // Ethereum JSON-RPC (BSC, Arbitrum)
	KindSolana  Kind = "solana"  // Solana JSON-RPC
	KindTron    Kind = "tron"    // java-tron HTTP API (/wallet/...)
	KindXRP     Kind = "xrp"     // rippled JSON-RPC
	KindEOS     Kind = "eos"     // nodeos /v1 + Hyperion /v2
	KindEGLD    Kind = "egld"    // MultiversX gateway + API
	KindTON     Kind = "ton"     // toncenter API v2
	KindCardano Kind = "cardano" // Rosetta API
)

// Backend tells how a variant obtains data.
type Backend string

const (
	// BackendProxy forwards requests unchanged to an upstream speaking the same protocol.
	BackendProxy Backend = "proxy"
	// BackendEsplora translates Bitcoin Core RPC into Esplora REST calls (mempool.space, blockstream.info).
	BackendEsplora Backend = "esplora"
	// BackendKoios translates the Cardano Rosetta API into Koios REST calls.
	BackendKoios Backend = "koios"
)

// Route sends requests whose path starts with Prefix to dedicated upstreams.
type Route struct {
	Prefix    string
	Upstreams []string
}

// BitcoinParams are the address/serialization parameters of a Bitcoin-family network.
type BitcoinParams struct {
	Chain        string // value reported by getblockchaininfo.chain: "test", "testnet4", "signet"
	PubKeyHash   byte   // base58 version byte of P2PKH addresses
	ScriptHash   []byte // base58 version bytes of P2SH addresses (first one is used for encoding)
	Bech32HRP    string // empty if the network has no segwit
	RawBlocks    bool   // upstream serves /block/:hash/raw and blocks can be parsed (no MWEB/AuxPoW)
	CoinDecimals int
}

// Variant is one concrete network of a chain (e.g. Bitcoin testnet3).
type Variant struct {
	ID        string
	Title     string
	Backend   Backend
	Upstreams []string
	Routes    []Route
	Bitcoin   *BitcoinParams
	// KeyHeader is the HTTP header used to pass an API key to the upstream (empty: keys not supported).
	KeyHeader string
	// NeedsKey marks upstreams that are practically unusable without an API key.
	NeedsKey bool
	// KeyPrefix is prepended to the API key in the header (e.g. "Bearer ").
	KeyPrefix string
	// Network is the network name clients put into requests (Cardano Rosetta: "preprod").
	Network string
	// RPS is the default request rate limit per upstream.
	RPS  float64
	Note string
}

// Chain is a blockchain served on its own local port.
type Chain struct {
	ID             string
	Name           string
	Ticker         string
	Kind           Kind
	DefaultPort    int
	DefaultVariant string
	Variants       []Variant
	// ExtraHint is an additional line shown next to the connection address.
	ExtraHint string
}

// Variant returns the variant with the given id or the default one.
func (c Chain) Variant(id string) Variant {
	for _, v := range c.Variants {
		if v.ID == id {
			return v
		}
	}
	for _, v := range c.Variants {
		if v.ID == c.DefaultVariant {
			return v
		}
	}
	return c.Variants[0]
}

var btcTest = &BitcoinParams{PubKeyHash: 0x6f, ScriptHash: []byte{0xc4}, Bech32HRP: "tb", RawBlocks: true, CoinDecimals: 8}

func btcParams(chain string) *BitcoinParams {
	p := *btcTest
	p.Chain = chain
	return &p
}

// Ports go in the order the chains were requested, starting at 6565.
// 6575 is left free on purpose.
var catalog = []Chain{
	{
		ID: "btc", Name: "Bitcoin", Ticker: "BTC", Kind: KindBitcoin, DefaultPort: 6565, DefaultVariant: "testnet3",
		Variants: []Variant{
			{ID: "testnet3", Title: "Testnet3", Backend: BackendEsplora, RPS: 8, Bitcoin: btcParams("test"),
				Upstreams: []string{"https://mempool.space/testnet/api", "https://blockstream.info/testnet/api"}},
			{ID: "testnet4", Title: "Testnet4", Backend: BackendEsplora, RPS: 8, Bitcoin: btcParams("testnet4"),
				Upstreams: []string{"https://mempool.space/testnet4/api"}},
			{ID: "signet", Title: "Signet", Backend: BackendEsplora, RPS: 8, Bitcoin: btcParams("signet"),
				Upstreams: []string{"https://mempool.space/signet/api", "https://blockstream.info/signet/api"}},
		},
	},
	{
		ID: "ltc", Name: "Litecoin", Ticker: "LTC", Kind: KindBitcoin, DefaultPort: 6566, DefaultVariant: "testnet-tatum",
		Variants: []Variant{
			{ID: "testnet-tatum", Title: "Testnet (Tatum RPC)", Backend: BackendProxy, RPS: 3, KeyHeader: "x-api-key", NeedsKey: true,
				Upstreams: []string{"https://litecoin-testnet.gateway.tatum.io/"},
				Note:      "Without a key Tatum allows 5 requests per minute. Free key: dashboard.tatum.io"},
			{ID: "testnet-litecoinspace", Title: "Testnet (litecoinspace.org)", Backend: BackendEsplora, RPS: 5,
				Bitcoin:   &BitcoinParams{Chain: "test", PubKeyHash: 0x6f, ScriptHash: []byte{0x3a, 0xc4}, Bech32HRP: "tltc", CoinDecimals: 8},
				Upstreams: []string{"https://litecoinspace.org/testnet/api"},
				Note:      "Public indexer, no key needed. Sometimes lags behind the network"},
		},
	},
	{
		ID: "bch", Name: "Bitcoin Cash", Ticker: "BCH", Kind: KindBitcoin, DefaultPort: 6567, DefaultVariant: "testnet-tatum",
		Variants: []Variant{
			{ID: "testnet-tatum", Title: "Testnet3 (Tatum RPC)", Backend: BackendProxy, RPS: 3, KeyHeader: "x-api-key", NeedsKey: true,
				Upstreams: []string{"https://bitcoin-cash-testnet.gateway.tatum.io/"},
				Note:      "Without a key Tatum allows 5 requests per minute. Free key: dashboard.tatum.io"},
		},
	},
	{
		ID: "trx", Name: "Tron (TRC20)", Ticker: "TRX", Kind: KindTron, DefaultPort: 6568, DefaultVariant: "nile",
		ExtraHint: "TRC20 tokens work through the same address.",
		Variants: []Variant{
			{ID: "nile", Title: "Nile", Backend: BackendProxy, RPS: 10, KeyHeader: "TRON-PRO-API-KEY",
				Upstreams: []string{"https://nile.trongrid.io"}},
			{ID: "shasta", Title: "Shasta", Backend: BackendProxy, RPS: 10, KeyHeader: "TRON-PRO-API-KEY",
				Upstreams: []string{"https://api.shasta.trongrid.io"}},
		},
	},
	{
		ID: "doge", Name: "Dogecoin", Ticker: "DOGE", Kind: KindBitcoin, DefaultPort: 6569, DefaultVariant: "testnet-tatum",
		Variants: []Variant{
			{ID: "testnet-tatum", Title: "Testnet (Tatum RPC)", Backend: BackendProxy, RPS: 3, KeyHeader: "x-api-key", NeedsKey: true,
				Upstreams: []string{"https://doge-testnet.gateway.tatum.io/"},
				Note:      "Without a key Tatum allows 5 requests per minute. Free key: dashboard.tatum.io"},
			{ID: "testnet-qed", Title: "Testnet (QED Esplora)", Backend: BackendEsplora, RPS: 5,
				Bitcoin:   &BitcoinParams{Chain: "test", PubKeyHash: 0x71, ScriptHash: []byte{0xc4}, CoinDecimals: 8},
				Upstreams: []string{"https://doge-electrs-testnet-demo.qed.me"},
				Note:      "Community indexer without SLA, sometimes unavailable"},
		},
	},
	{
		ID: "xrp", Name: "Ripple", Ticker: "XRP", Kind: KindXRP, DefaultPort: 6570, DefaultVariant: "testnet",
		Variants: []Variant{
			{ID: "testnet", Title: "Testnet", Backend: BackendProxy, RPS: 10,
				Upstreams: []string{"https://s.altnet.rippletest.net:51234"}},
			{ID: "devnet", Title: "Devnet", Backend: BackendProxy, RPS: 10,
				Upstreams: []string{"https://s.devnet.rippletest.net:51234"}},
		},
	},
	{
		ID: "eos", Name: "EOS", Ticker: "EOS", Kind: KindEOS, DefaultPort: 6571, DefaultVariant: "jungle4",
		ExtraHint: "/v1 requests go to nodeos nodes, /v2 to Hyperion (transaction history).",
		Variants: []Variant{
			{ID: "jungle4", Title: "Jungle4", Backend: BackendProxy, RPS: 10,
				Upstreams: []string{"https://jungle4.cryptolions.io", "https://jungle.eosusa.io", "https://jungle4.api.eosnation.io"},
				Routes: []Route{{Prefix: "/v2/", Upstreams: []string{"https://jungle4.cryptolions.io", "https://jungle.eosusa.io"}}},
			},
		},
	},
	{
		ID: "bsc", Name: "BNB Smart Chain (BEP20)", Ticker: "BNB", Kind: KindEVM, DefaultPort: 6572, DefaultVariant: "testnet",
		ExtraHint: "BEP20 tokens work through the same address.",
		Variants: []Variant{
			{ID: "testnet", Title: "Testnet (chainId 97)", Backend: BackendProxy, RPS: 20,
				Upstreams: []string{"https://bsc-testnet-rpc.publicnode.com", "https://data-seed-prebsc-1-s1.bnbchain.org:8545"},
				Note:      "Public nodes do not support debug_traceTransaction"},
		},
	},
	{
		ID: "egld", Name: "MultiversX (Elrond)", Ticker: "EGLD", Kind: KindEGLD, DefaultPort: 6573, DefaultVariant: "devnet",
		ExtraHint: "One address for both gateway and API: the gateway sends /transactions and /accounts to the API.",
		Variants: []Variant{
			{ID: "devnet", Title: "Devnet", Backend: BackendProxy, RPS: 10,
				Upstreams: []string{"https://devnet-gateway.multiversx.com"},
				Routes: []Route{
					{Prefix: "/transactions", Upstreams: []string{"https://devnet-api.multiversx.com"}},
					{Prefix: "/accounts", Upstreams: []string{"https://devnet-api.multiversx.com"}},
				}},
			{ID: "testnet", Title: "Testnet", Backend: BackendProxy, RPS: 10,
				Upstreams: []string{"https://testnet-gateway.multiversx.com"},
				Routes: []Route{
					{Prefix: "/transactions", Upstreams: []string{"https://testnet-api.multiversx.com"}},
					{Prefix: "/accounts", Upstreams: []string{"https://testnet-api.multiversx.com"}},
				},
				Note: "MultiversX testnet is reset from time to time"},
		},
	},
	{
		ID: "arb", Name: "Arbitrum", Ticker: "ARB", Kind: KindEVM, DefaultPort: 6574, DefaultVariant: "sepolia",
		Variants: []Variant{
			{ID: "sepolia", Title: "Sepolia (chainId 421614)", Backend: BackendProxy, RPS: 20,
				Upstreams: []string{"https://sepolia-rollup.arbitrum.io/rpc", "https://arbitrum-sepolia-rpc.publicnode.com"},
				Note:      "Public nodes do not support debug_traceTransaction"},
		},
	},
	{
		ID: "sol", Name: "Solana", Ticker: "SOL", Kind: KindSolana, DefaultPort: 6576, DefaultVariant: "devnet",
		Variants: []Variant{
			{ID: "devnet", Title: "Devnet", Backend: BackendProxy, RPS: 8, Upstreams: []string{"https://api.devnet.solana.com"}},
			{ID: "testnet", Title: "Testnet", Backend: BackendProxy, RPS: 8, Upstreams: []string{"https://api.testnet.solana.com"}},
		},
	},
	{
		ID: "ton", Name: "TON", Ticker: "TON", Kind: KindTON, DefaultPort: 6577, DefaultVariant: "testnet",
		Variants: []Variant{
			{ID: "testnet", Title: "Testnet (toncenter v2)", Backend: BackendProxy, RPS: 1, KeyHeader: "X-API-Key",
				Upstreams: []string{"https://testnet.toncenter.com/api/v2"},
				Note:      "Without a key toncenter allows 1 request per second. Key: @tonapibot in Telegram"},
		},
	},
	{
		ID: "eth", Name: "Ethereum (ERC20)", Ticker: "ETH", Kind: KindEVM, DefaultPort: 6578, DefaultVariant: "sepolia",
		ExtraHint: "ERC20 tokens (USDT, USDC, DAI) work through the same address.",
		Variants: []Variant{
			{ID: "sepolia", Title: "Sepolia (chainId 11155111)", Backend: BackendProxy, RPS: 20,
				Upstreams: []string{"https://ethereum-sepolia-rpc.publicnode.com", "https://ethereum-sepolia.publicnode.com"},
				Note:      "Public nodes do not support debug_traceTransaction"},
			{ID: "hoodi", Title: "Hoodi (chainId 560048)", Backend: BackendProxy, RPS: 20,
				Upstreams: []string{"https://ethereum-hoodi-rpc.publicnode.com"}},
		},
	},
	{
		ID: "pol", Name: "Polygon (PRC20)", Ticker: "POL", Kind: KindEVM, DefaultPort: 6579, DefaultVariant: "amoy",
		ExtraHint: "Polygon tokens (USDT, WETH) work through the same address.",
		Variants: []Variant{
			{ID: "amoy", Title: "Amoy (chainId 80002)", Backend: BackendProxy, RPS: 20,
				Upstreams: []string{"https://polygon-amoy-bor-rpc.publicnode.com", "https://polygon-amoy.gateway.tenderly.co"},
				Note:      "Public nodes do not support debug_traceTransaction"},
		},
	},
	{
		ID: "hype", Name: "Hyperliquid (HyperEVM)", Ticker: "HYPE", Kind: KindEVM, DefaultPort: 6580, DefaultVariant: "testnet",
		ExtraHint: "HyperEVM tokens (USDC) work through the same address.",
		Variants: []Variant{
			{ID: "testnet", Title: "Testnet (chainId 998)", Backend: BackendProxy, RPS: 10,
				Upstreams: []string{"https://rpc.hyperliquid-testnet.xyz/evm"}},
		},
	},
	{
		ID: "ada", Name: "Cardano", Ticker: "ADA", Kind: KindCardano, DefaultPort: 6581, DefaultVariant: "preprod-koios",
		ExtraHint: "Speaks the Rosetta API (/network/status, /block, /account/balance, /search/transactions).",
		Variants: []Variant{
			{ID: "preprod-koios", Title: "Preprod (Koios)", Backend: BackendKoios, RPS: 8, Network: "preprod",
				KeyHeader: "Authorization", KeyPrefix: "Bearer ",
				Upstreams: []string{"https://preprod.koios.rest/api/v1"},
				Note:      "The gateway translates Rosetta into Koios REST. Without a token Koios allows 5000 requests per day, free token: koios.rest"},
			{ID: "preprod-tatum", Title: "Preprod (Tatum Rosetta)", Backend: BackendProxy, RPS: 3, KeyHeader: "x-api-key", NeedsKey: true, Network: "preprod",
				Upstreams: []string{"https://cardano-preprod.gateway.tatum.io"},
				Note:      "Without a key Tatum allows 5 requests per minute. Free key: dashboard.tatum.io"},
		},
	},
}

// All returns every supported chain in display order.
func All() []Chain {
	out := make([]Chain, len(catalog))
	copy(out, catalog)
	return out
}

// Get returns a chain by id.
func Get(id string) (Chain, bool) {
	for _, c := range catalog {
		if c.ID == id {
			return c, true
		}
	}
	return Chain{}, false
}
