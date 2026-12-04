<div align="center">

# 🌐 Testnet Gateway

**Тестнет-ноды шестнадцати блокчейнов на localhost — без синхронизации и гигабайтов на диске.**

![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![Fyne](https://img.shields.io/badge/GUI-Fyne%202.8-5C6BC0)
![Ubuntu](https://img.shields.io/badge/Ubuntu-24.04%2B-E95420?logo=ubuntu&logoColor=white)
![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)

[English](README.md) · **Русский**

<img src="docs/main-window.ru.png" width="640" alt="Главное окно">&nbsp;&nbsp;<img src="docs/mini-panel.ru.png" width="200" alt="Мини-панель в трее">

</div>

---

Поднимать ноду Bitcoin ради тестов — это часы синхронизации и сотни гигабайт.
Testnet Gateway делает проще: открываешь `127.0.0.1:6565`, и там «Bitcoin Core».
На деле шлюз ходит в публичные индексаторы и RPC и отвечает на протоколе настоящей ноды.
Клиент разницы не замечает.

## ✨ Что умеет

- **16 сетей, у каждой свой порт.** Bitcoin, Litecoin, Bitcoin Cash, Dogecoin, Ethereum, Tron, Ripple, EOS, BNB Smart Chain, Polygon, MultiversX, Arbitrum, Hyperliquid, Solana, TON, Cardano. Токены (ERC20, TRC20, BEP20 и другие) работают через порт своей сети.
- **Настоящий RPC Bitcoin Core поверх REST.** `getblock`, `getrawtransaction`, `decoderawtransaction` и остальное: транзакции разбираются локально, с segwit и taproot. Ошибки — в формате bitcoind.
- **Переключение сетей на лету:** testnet3 ⇄ testnet4 ⇄ signet, Nile ⇄ Shasta, devnet ⇄ testnet.
- **Работает и при сбоях.** Если эндпоинт отвечает 429, 5xx или обрывает соединение, шлюз переходит на запасной. Есть лимиты запросов и кеш неизменяемых ответов.
- **Живёт в трее.** Если свернуть или закрыть окно, шлюз продолжает работать. Клик по иконке открывает мини-панель со статусом всех сетей.
- **Доступен из Docker.** По умолчанию порты слушают localhost и docker-мосты: контейнеры видят шлюз, локальная сеть — нет.
- **Настройки в одном месте:** сетевой доступ, автозапуск, язык, тема, уведомления о падении и восстановлении сетей, интервал проверок, массовое включение и сброс.
- **Интерфейс на английском и русском**, язык переключается в настройках.
- **Журнал запросов** по каждой сети: метод, время ответа, какой апстрим ответил.
- **Обычное приложение Ubuntu:** `.deb`-пакет, ярлык в меню, удаление через apt.
- **Обновляется само:** проверяет релизы на GitHub, скачивает пакет, сверяет SHA-256, ставит через системное окно пароля и перезапускается.

## 🔌 Сети и порты

| Порт | Сеть | По умолчанию | Ещё варианты |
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
| `6581` | Cardano | Preprod · Rosetta API через Koios | Tatum Rosetta 🔑 |

🔑 — нужен бесплатный API-ключ [Tatum](https://dashboard.tatum.io): без него лимит 5 запросов в минуту.
Порты, сети и апстримы меняются прямо в окне приложения.

## 🚀 Установка

Скачайте `.deb` со страницы Releases и установите:

```bash
sudo apt install ./testnet-gateway_1.4.0_amd64.deb
```

«Testnet Gateway» появится в меню приложений. Удаление: `sudo apt remove testnet-gateway`.

Проверяем, что «нода» отвечает:

```bash
curl -s -d '{"method":"getblockchaininfo","params":[]}' http://127.0.0.1:6565
# {"result":{"chain":"test","blocks":5395836, ...}}
```

<details>
<summary>Собрать пакет самому</summary>

```bash
git clone https://github.com/MustMik/testnet-gateway.git && cd testnet-gateway
scripts/package-deb.sh       # сборка в Docker → dist/testnet-gateway_<версия>_amd64.deb
```

Без Docker: `sudo apt install gcc libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev wayland-protocols`,
затем `scripts/build.sh host` (нужен Go 1.27+). Установить без sudo, в `~/.local`: `scripts/install.sh`.
</details>

<details>
<summary>Без GUI — на сервер или в systemd</summary>

```bash
testnet-gatewayd               # те же порты и тот же конфиг
testnet-gatewayd -status 1m    # печатать статус сетей раз в минуту
```
</details>

## 🔄 Обновления

«Настройки» → «Обновления»:

- **Проверить обновления** — смотрит последний релиз на GitHub. Если версия новее, показывает, что изменилось, скачивает `.deb`, ставит его (пароль спросит системное окно) и перезапускает приложение.
- **Установить из файла…** — то же самое для `.deb`, собранного локально.
- Раз в день проверка идёт сама: о новой версии придёт уведомление, а в меню трея появится «Обновить до …».

Чтобы приложение видело релизы, укажите репозиторий в поле «GitHub» (`owner/name`) или один раз пропишите его в `internal/version/version.go` (`Repo`).
Релиз — это тег `vX.Y.Z` с прикреплённым файлом `testnet-gateway_X.Y.Z_amd64.deb` из `scripts/package-deb.sh`.

## 🐳 Из Docker-контейнера

В режиме «Этот компьютер и Docker-контейнеры» (по умолчанию) шлюз слушает ещё и адреса docker-мостов.
Из контейнера подойдёт любой вариант:

```
http://host.docker.internal:6565   # если в compose есть extra_hosts: ["host.docker.internal:host-gateway"]
http://172.17.0.1:6565             # IP моста docker0 (точные адреса — во вкладке «Подключение»)
```

## 🧠 Как это устроено

```
клиент ──RPC──▶ 127.0.0.1:6565 ──▶ Testnet Gateway ──REST──▶ mempool.space / blockstream.info
                                         │
                                         ├─ разбирает блоки и транзакции локально
                                         ├─ кеширует и заранее подгружает входы транзакций
                                         └─ при сбое переключается на запасной апстрим
```

- **Cardano** — Rosetta API поверх Koios: блоки, транзакции, поиск и балансы. Метаданные блоков и транзакции забираются пачками, чтобы уложиться в дневной лимит Koios.
- **Bitcoin** — фасад Bitcoin Core поверх Esplora. Блок приходит одним запросом (`/block/:hash/raw`), адреса считаются под выбранную сеть.
- **LTC, BCH, DOGE** — прокси на bitcoind-совместимый RPC провайдера (с txindex) с кешем, чтобы экономить лимит.
- **Остальные** — прокси на публичные узлы с маршрутами по пути: у EOS `/v2` уходит в Hyperion, у MultiversX `/transactions` уходит в API. Методы, которых на узлах нет, шлюз отвечает сам: `validateaddress` для EVM и TON.

## ⚖️ Шлюз или своя нода?

Своя нода — это собственная копия блокчейна. Testnet Gateway — переводчик к публичным серверам.
Шлюз выигрывает по скорости старта и месту на диске, нода — по полноте и независимости.

| | Своя нода | Testnet Gateway |
|---|---|---|
| **Запуск** | Синхронизация от часов до дней на каждую сеть | Готово за секунду |
| **Диск** | От десятков до сотен ГБ на сеть | Почти ноль, только кеш в памяти |
| **Обслуживание** | Обновления, место, контроль синхронизации | Не нужно |
| **Откуда данные** | Своя проверенная копия | Публичные индексаторы и RPC |
| **Внешние сервисы** | Не нужны | Нужны: если провайдер упал, сеть недоступна (выручают запасные апстримы) |
| **Лимиты** | Нет | У провайдеров: Tatum без ключа — 5 запросов в минуту, toncenter — 1 в секунду, Koios — 5000 в сутки |
| **Скорость** | Миллисекунды | Запрос идёт в интернет; кеш и предзагрузка сглаживают |
| **Кошелёк** | Есть: адреса, баланс, отправка | Нет |
| **Свежесть** | Блок виден сразу | Индексатор иногда отстаёт |
| **Приватность** | Запросы никто не видит | Провайдер видит, что вы запрашиваете |

**Что работает.** Для BTC: блоки, транзакции и их разбор, мемпул (список txid), проверка адресов,
оценка комиссии, отправка подписанной транзакции (`sendrawtransaction`), сведения о цепи.
Этого хватает, чтобы следить за блоками и находить входящие платежи.
Для остальных сетей доступно всё, что умеют их публичные узлы.

**Чего нет:**
- кошелька Bitcoin Core (`getnewaddress`, `getbalance`, `listunspent`, `sendtoaddress`, `signrawtransactionwithwallet`);
- `gettxout`, `scantxoutset`, `getmempoolentry`, `testmempoolaccept`, подробного мемпула и ZMQ-уведомлений;
- `debug_traceTransaction` в EVM-сетях (Ethereum, BSC, Polygon, Arbitrum) — его не дают публичные узлы;
- в Cardano операций построения транзакций (Construction API); `metadata.size` — полный размер транзакции с подписями.

**Когда что выбрать.** Шлюз — чтобы быстро поднять окружение и проверять приём платежей, слежение за блоками
и разбор транзакций, особенно сразу в нескольких сетях. Своя нода — если нужен кошелёк ноды, полный RPC,
работа без лимитов и внешних сервисов. Для полностью предсказуемых тестов лучше всего подходит regtest.
Подходы можно совмещать: шлюз для всех сетей, нода — только там, где нужен кошелёк.

## 📁 Где что лежит

| | |
|---|---|
| Конфиг | `~/.config/testnet-gateway/config.yaml` (0600, в нём API-ключи) |
| Лог | `~/.local/state/testnet-gateway/gateway.log` |
| Удаление | `sudo apt remove testnet-gateway` (конфиг остаётся) |

<details>
<summary>Структура проекта</summary>

```
cmd/testnet-gateway     GUI: окно, мини-панель, трей
cmd/testnet-gatewayd    консольный демон
internal/chains         каталог сетей, портов и эндпоинтов
internal/btc            фасад Bitcoin Core: Esplora, RPC-прокси, разбор транзакций
internal/cardano        Rosetta API для Cardano поверх Koios
internal/proxy          прокси для остальных сетей
internal/upstream       лимиты, переключение на запасные апстримы, API-ключи
internal/gateway        серверы по портам, статусы, журнал
internal/update         релизы GitHub и установка пакета
internal/i18n           языки интерфейса (исходные строки на английском, русский словарь)
internal/ui             интерфейс на Fyne
```
</details>

## 📄 Лицензия

[MIT](LICENSE): пользуйтесь, меняйте и встраивайте свободно, только сохраните копирайт.
