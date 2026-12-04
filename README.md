<div align="center">

# 🌐 Testnet Gateway

**Testnet nodes for sixteen blockchains on localhost — no syncing, no gigabytes on disk.**

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![Fyne](https://img.shields.io/badge/GUI-Fyne%202.8-5C6BC0)
![Ubuntu](https://img.shields.io/badge/Ubuntu-24.04%2B-E95420?logo=ubuntu&logoColor=white)
![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)

**English** · [Русский](README.ru.md)

<img src="docs/main-window.png" width="640" alt="Main window">&nbsp;&nbsp;<img src="docs/mini-panel.png" width="200" alt="Tray mini panel">

</div>

---

Running a Bitcoin node for tests means hours of syncing and hundreds of gigabytes.
Testnet Gateway keeps it simple: open `127.0.0.1:6565` and you get "Bitcoin Core".
Under the hood the gateway talks to public indexers and RPC endpoints and answers in the protocol of a real node.
Your client can't tell the difference.

## ✨ Features

- **16 chains, one port each.** Bitcoin, Litecoin, Bitcoin Cash, Dogecoin, Ethereum, Tron, Ripple, EOS, BNB Smart Chain, Polygon, MultiversX, Arbitrum, Hyperliquid, Solana, TON, Cardano. Tokens (ERC20, TRC20, BEP20 and others) work through the port of their chain.
- **Real Bitcoin Core RPC on top of REST.** `getblock`, `getrawtransaction`, `decoderawtransaction` and more: transactions are decoded locally, segwit and taproot included. Errors look exactly like bitcoind's.
- **Switch networks on the fly:** testnet3 ⇄ testnet4 ⇄ signet, Nile ⇄ Shasta, devnet ⇄ testnet.
- **Resilient.** If an endpoint answers 429 or 5xx or drops the connection, the gateway moves to a fallback. Rate limits and a cache for immutable responses are built in.
- **Lives in the tray.** Minimize or close the window and the gateway keeps running. Click the icon for a mini panel with the status of every chain.
- **Reachable from Docker.** By default the ports listen on localhost and on the docker bridges: containers see the gateway, the local network does not.
- **Everything in one place:** network access, autostart, language, theme, notifications when a chain goes down or comes back, check interval, bulk enable and reset.
- **English and Russian interface**, switchable in the settings.
- **Request log** per chain: method, response time, which upstream answered.
- **A regular Ubuntu app:** a `.deb` package, a launcher entry, removal through apt.
- **Updates itself:** checks GitHub releases, downloads the package, verifies SHA-256, installs it through the system password dialog and restarts.

## 🔌 Chains and ports

| Port | Chain | Default | Other options |
|:---:|---|---|---|
| `6565` | Bitcoin | Testnet3 | Testnet4, Signet |
| `6566` | Litecoin | Testnet · Tatum 🔑 | litecoinspace.org |
| `6567` | Bitcoin Cash | Testnet3 · Tatum 🔑 | — |
| `6568` | Tron (TRC20) | Nile | Shasta |
| `6569` | Dogecoin | Testnet · Tatum 🔑 | QED Esplora |
| `6570` | Ripple | Testnet | Devnet |
| `6571` | EOS | Jungle4 | — |
| `6572` | BNB Smart Chain (BEP20) | Testnet · chainId 97 | — |
| `6573` | MultiversX | Devnet | Testnet |
| `6574` | Arbitrum | Sepolia | — |
| `6576` | Solana | Devnet | Testnet |
| `6577` | TON | Testnet · toncenter | — |
| `6578` | Ethereum (ERC20) | Sepolia · chainId 11155111 | Hoodi |
| `6579` | Polygon | Amoy · chainId 80002 | — |
| `6580` | Hyperliquid (HyperEVM) | Testnet · chainId 998 | — |
| `6581` | Cardano | Preprod · Rosetta API via Koios | Tatum Rosetta 🔑 |

🔑 — needs a free [Tatum](https://dashboard.tatum.io) API key: without it the limit is 5 requests per minute.
Ports, networks and upstreams can be changed right in the app window.

## 🚀 Installation

Download the `.deb` from the Releases page and install it:

```bash
sudo apt install ./testnet-gateway_1.4.0_amd64.deb
```

"Testnet Gateway" shows up in the app menu. Removal: `sudo apt remove testnet-gateway`.

Check that the "node" answers:

```bash
curl -s -d '{"method":"getblockchaininfo","params":[]}' http://127.0.0.1:6565
# {"result":{"chain":"test","blocks":5395836, ...}}
```

<details>
<summary>Build the package yourself</summary>

```bash
git clone https://github.com/MustMik/testnet-gateway.git && cd testnet-gateway
scripts/package-deb.sh       # builds in Docker → dist/testnet-gateway_<version>_amd64.deb
```

Without Docker: `sudo apt install gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols`,
then `scripts/build.sh host` (Go 1.27+ required). To install without sudo, into `~/.local`: `scripts/install.sh`.
</details>

<details>
<summary>Without the GUI — for servers or systemd</summary>

```bash
testnet-gatewayd               # same ports, same config
testnet-gatewayd -status 1m    # print chain status every minute
```
</details>

## 🔄 Updates

Settings → Updates:

- **Check for updates** looks at the latest GitHub release. If it is newer, the app shows what changed, downloads the `.deb`, installs it (the system dialog asks for your password) and restarts.
- **Install from file…** does the same for a locally built `.deb`.
- A check also runs once a day: you get a notification and an "Update to …" item in the tray menu.

To let the app see releases, enter the repository in the GitHub field (`owner/name`) or set it once in `internal/version/version.go` (`Repo`).
A release is a `vX.Y.Z` tag with `testnet-gateway_X.Y.Z_amd64.deb` from `scripts/package-deb.sh` attached.

## 🐳 From a Docker container

In the "This computer and Docker containers" mode (the default) the gateway also listens on the docker bridge addresses.
Inside a container either option works:

```
http://host.docker.internal:6565   # if compose has extra_hosts: ["host.docker.internal:host-gateway"]
http://172.17.0.1:6565             # the docker0 bridge IP (exact addresses are in the Connection block)
```

## 🧠 How it works

```
client ──RPC──▶ 127.0.0.1:6565 ──▶ Testnet Gateway ──REST──▶ mempool.space / blockstream.info
                                         │
                                         ├─ decodes blocks and transactions locally
                                         ├─ caches and prefetches transaction inputs
                                         └─ fails over to a fallback upstream
```

- **Bitcoin** — a Bitcoin Core facade on top of Esplora. A block arrives in one request (`/block/:hash/raw`), addresses are encoded for the selected network.
- **LTC, BCH, DOGE** — a proxy to a provider's bitcoind-compatible RPC (with txindex), with a cache to save the quota.
- **Cardano** — the Rosetta API on top of Koios: blocks, transactions, search and balances. Block metadata and transactions are fetched in batches to stay within the Koios daily limit.
- **Everything else** — a proxy to public nodes with path routing: EOS `/v2` goes to Hyperion, MultiversX `/transactions` goes to the API. Methods the nodes lack are answered by the gateway itself: `validateaddress` for EVM and TON.

## ⚖️ Gateway or your own node?

Your own node is your own copy of the blockchain. Testnet Gateway is a translator to public servers.
The gateway wins on startup time and disk space, a node wins on completeness and independence.

| | Own node | Testnet Gateway |
|---|---|---|
| **Startup** | Hours to days of syncing per chain | Ready in a second |
| **Disk** | Tens to hundreds of GB per chain | Next to nothing, just an in-memory cache |
| **Maintenance** | Updates, disk space, watching the sync | None |
| **Data source** | Your own verified copy | Public indexers and RPC |
| **External services** | Not needed | Needed: if a provider is down, the chain is unavailable (fallback upstreams help) |
| **Limits** | None | Providers': Tatum without a key — 5 requests per minute, toncenter — 1 per second, Koios — 5000 per day |
| **Speed** | Milliseconds | Requests go over the internet; caching and prefetching smooth it out |
| **Wallet** | Yes: addresses, balance, sending | No |
| **Freshness** | A block is visible immediately | An indexer sometimes lags |
| **Privacy** | Nobody sees your requests | The provider sees what you request |

**What works.** For BTC: blocks, transactions and their decoding, the mempool (txid list), address validation,
fee estimation, broadcasting a signed transaction (`sendrawtransaction`), chain info.
That is enough to follow blocks and detect incoming payments.
For the other chains, everything their public nodes support is available.

**What is missing:**
- the Bitcoin Core wallet (`getnewaddress`, `getbalance`, `listunspent`, `sendtoaddress`, `signrawtransactionwithwallet`);
- `gettxout`, `scantxoutset`, `getmempoolentry`, `testmempoolaccept`, the verbose mempool and ZMQ notifications;
- `debug_traceTransaction` on EVM chains (Ethereum, BSC, Polygon, Arbitrum) — public nodes don't provide it;
- the Cardano Construction API; `metadata.size` is the full transaction size including witnesses.

**When to use which.** The gateway — to set up an environment quickly and test payment detection, block following
and transaction decoding, especially across several chains at once. Your own node — if you need the node wallet, the full RPC,
or work without limits and external services. For fully deterministic tests, regtest is the best fit.
You can combine them: the gateway for all chains, a node only where you need a wallet.

## 📁 Where things are

| | |
|---|---|
| Config | `~/.config/testnet-gateway/config.yaml` (0600, it contains API keys) |
| Log | `~/.local/state/testnet-gateway/gateway.log` |
| Removal | `sudo apt remove testnet-gateway` (the config stays) |

<details>
<summary>Project layout</summary>

```
cmd/testnet-gateway     GUI: window, mini panel, tray
cmd/testnet-gatewayd    headless daemon
internal/chains         catalog of chains, ports and endpoints
internal/btc            Bitcoin Core facade: Esplora, RPC proxy, transaction decoding
internal/cardano        Cardano Rosetta API on top of Koios
internal/proxy          proxy for the other chains
internal/upstream       rate limits, failover, API keys
internal/gateway        per-port servers, status, request log
internal/update         GitHub releases and package installation
internal/i18n           interface languages (English source strings, Russian dictionary)
internal/ui             Fyne interface
```
</details>

## 📄 License

[MIT](LICENSE): use, modify and embed freely, just keep the copyright notice.
