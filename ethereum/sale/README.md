# QwidSale

Ethereum contract through which the QWID Foundation sells native QWD for ETH or USDC
(USDT is not supported). It covers pricing and purchases, settlement (`accept`, `confirm`,
`reject`, buyer `cancelPurchase` before day 14, buyer `refund` of an unconfirmed order - a Pending one from day 15, an
Accepted one from day 22 -, `ownerRefund`) and the optional EIP-712 voucher gate
with a per-address USD cap. The QWID side is `cmd/saleBot`; operations are in
`docs/sale-runbook.md`.

QWID post-quantum signatures authorize native transfers and prove control of
the delivery wallet. On Ethereum, vouchers use ECDSA and payments, owner and
confirmer actions rely on Ethereum account security. In attested mode, two
of three configured Ethereum accounts establish delivery.

The website delivers purchased QWD to the external QWID address the buyer enters.
With the local QWID Web UI running on the same computer at `http://127.0.0.1:8080`,
the buyer connects their Ethereum wallet at wallet.qwid.org, enters the external
QWID address and selects **Sign in local QWID wallet**. The local window shows the
recipient, payer, contract and network. **Sign and return** signs with both local
keys and returns the public proof to the sale form. The buyer then confirms the
purchase separately in their Ethereum wallet.

To sign on another computer, select **Sign using a file** and download the challenge.
Build the signer with `go build ./cmd/signSaleRecipient`. Run
`./signSaleRecipient -wallet 0 -challenge qwid-sale-challenge.json` on the wallet
machine and select the resulting public `qwid-sale-proof.json` in the sale form.
For a subsequent challenge use `-out` to choose another output filename.
The website checks the signatures, the native key registry, the payer and the sale
before issuing a voucher. The site rejects its hosted demo addresses. With the
contract voucher gate enabled, direct Ethereum purchases also require a voucher.
With the gate disabled, direct callers choose the delivery address themselves.
The on-chain per-address cap applies to each Ethereum payer.

The constructor requires 8-decimal ETH/USD and USDC/USD feeds (`BadFeedDecimals`), and
`setRemainingQwd` refuses values above int64 max (`RemainingTooLarge`), the QWID chain's
amount type.

The sale is closed until configured: the owner must call `setLimits` (`maxUsd == 0`
means unconfigured) and `setRemainingQwd` before any purchase succeeds.

The permanent campaign cap is 500,000 USD. Book external sales and their full refunds as described in the runbook. The public QWID light client and proof generator are separate prerequisites. The bridge design describes the required verification statement, canonical chain selection and confirmation rule. [Delivery bridge design](../../docs/qwid-delivery-bridge.md)

Settlement terms (R3-WEB-02): the confirmer accepts an order on day 14 (until day 15). The delivery counts only when
the QWID chain credited it before day 15 (`REFUND_TIMEOUT`, the `settleDeadline` the sale passes to the bridge), and
`confirm` may prove such a delivery until day 22 (`PROOF_GRACE`, 7 days). A Pending order refunds from day 15, an
Accepted one from day 22.

Two bridges implement `IQwidDeliveryBridge`. `QwidDeliveryBridge` takes validity proofs through the light client
(the trustless design, which still awaits its reviewed proof programs). `QwidAttestedBridge` is the disclosed
attested mode (owner decision, plan 08 Q1 (b)): three fixed attesters, a delivery counts once 2 of them approved its
exact statement, the seller holds at most one key, and buyers are told before they buy
([Attested mode](../../docs/qwid-delivery-bridge.md#attested-mode)).

DeployLocal runs on chain ID 31337 and takes QWID_CHAIN_TAG and QWID_HOT_ACCOUNT for its test verifier. It simulates receipt publication. A real Ethereum deployment needs the independently verified bridge.

## Setup

Dependencies are not committed (`lib/` is git-ignored). Both are pinned by commit: OpenZeppelin
`69c8def5f222ff96f2b5beff05dfba996368aa79` (the v5.1.0 tag) and chainlink-brownie-contracts
`c6c912f05acd9196a8fab05e50fbe4500d015af4`. Install them once and check their bytes against `libs.sha256`
(CI does both; `check-libs.sh` prints the computed hash of a library that differs and fails, and fails as well when
`libs.sha256` lists no library or `lib/` holds a directory it does not list; `check-libs_test.sh` runs its cases):

```bash
export PATH=$HOME/.foundry/bin:$PATH
cd ethereum/sale
forge install --root "$PWD" --no-git OpenZeppelin/openzeppelin-contracts@69c8def5f222ff96f2b5beff05dfba996368aa79 smartcontractkit/chainlink-brownie-contracts@c6c912f05acd9196a8fab05e50fbe4500d015af4
bash check-libs.sh
```

The project resolves `forge-std` from the pinned Chainlink dependency through
`foundry.toml`.

## Build and test

```bash
forge build
forge test
```

## Deploy

```bash
forge create src/QwidSale.sol:QwidSale --rpc-url $RPC --private-key $KEY --broadcast \
  --constructor-args $OWNER $CONFIRMER $TREASURY $USDC $ETH_USD_FEED $USDC_USD_FEED 10000000 $CAMPAIGN_START $CAMPAIGN_END $QWID_BRIDGE
```

`priceUsd` is USD per whole QWD with 8 decimals (`10000000` = 0.10 USD).
Then, as owner: `setLimits(minUsd, maxUsd)` and `setRemainingQwd(amount)` (both 8 decimals).

## Go bindings for the sale bot

`cmd/saleBot/eth/bindings.go`, `attestedbridge_bindings.go` (and the test-only mock feed and delivery bridge bindings) are generated by
abigen from the forge artifacts. After changing the contract, regenerate them from the repository
root with the abigen of the go-ethereum version in `go.mod` (`go run` uses it):

```bash
export PATH=$HOME/.foundry/bin:$PATH
(cd ethereum/sale && forge build)
T=$(mktemp -d)
for c in QwidSale QwidAttestedBridge MockFeed MockDeliveryBridge; do
  jq -r .abi ethereum/sale/out/$c.sol/$c.json > $T/$c.abi
  jq -r .bytecode.object ethereum/sale/out/$c.sol/$c.json > $T/$c.bin
done
go run github.com/ethereum/go-ethereum/cmd/abigen --abi $T/QwidSale.abi --bin $T/QwidSale.bin --pkg eth --type QwidSale --out cmd/saleBot/eth/bindings.go
go run github.com/ethereum/go-ethereum/cmd/abigen --abi $T/QwidAttestedBridge.abi --bin $T/QwidAttestedBridge.bin --pkg eth --type QwidAttestedBridge --out cmd/saleBot/eth/attestedbridge_bindings.go
go run github.com/ethereum/go-ethereum/cmd/abigen --abi $T/MockFeed.abi --bin $T/MockFeed.bin --pkg eth --type MockFeed --out cmd/saleBot/eth/mockfeed_bindings_test.go
go run github.com/ethereum/go-ethereum/cmd/abigen --abi $T/MockDeliveryBridge.abi --bin $T/MockDeliveryBridge.bin --pkg eth --type MockDeliveryBridge --out cmd/saleBot/eth/mockdeliverybridge_bindings_test.go
```

## Sepolia E2E

### Deploy script

`script/Deploy.s.sol` has three contracts. `Deploy` reads `OWNER`, `CONFIRMER`, `TREASURY`, `USDC`,
`ETH_USD_FEED`, `USDC_USD_FEED`, `CAMPAIGN_START`, `CAMPAIGN_END`, `QWID_BRIDGE` and `PRICE_USD` (8 decimals) from the environment, deploys `QwidSale` and logs its
address. It does not set limits or `remainingQwd`: the sale stays closed until the owner (a Safe)
configures it. `DeployAttested` deploys `QwidAttestedBridge` at the sale's predicted address and then `QwidSale` bound to it
(`DEPLOYER`, `ATTESTER_0`..`ATTESTER_2`, `QWID_CHAIN_TAG`, `QWID_HOT_ACCOUNT` and the sale variables); it refuses zero or
duplicate attesters and an attester that is `OWNER`, `CONFIRMER`, `TREASURY`, `DEPLOYER` or `VOUCHER_SIGNER` (the
seller's keys: the seller holds at most its one attester key), and refuses to run at all until the owner sets
`APPROVED_ATTESTED_COMMITMENT` for the exact attesters, network and hot account. The bot's `Deployment.Check` refuses
an attester that is the sale's owner, pending owner, confirmer, treasury or voucher signer at start. A hot account
serves exactly one deployment: `usedQwidTx` refuses a reused transaction within one sale only. `DeployLocal` also deploys `MockFeed` (ETH/USD 2000) and `MockUSDC` for a local anvil chain.

Sepolia (run by the user; nothing in this repository has been run against Sepolia or any public RPC).
Verify both addresses below against the official Chainlink and Circle documentation before use:

- Chainlink ETH/USD feed, Sepolia: `0x694AA1769357215DE4FAC081bf1f309aDC325306`
- Circle USDC, Sepolia: `0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238`

```bash
export PATH=$HOME/.foundry/bin:$PATH
cd ethereum/sale
# CONFIRMER is the saleBot's confirmer ETHEREUM account (the address of its -confirmer-key),
# not the QWID hot account.
export OWNER=<sepolia Safe address> CONFIRMER=<saleBot confirmer Ethereum address> TREASURY=<treasury address>
export USDC=0x1c7D4B196Cb0C7B01d743Fbc6116a902379C7238
export ETH_USD_FEED=0x694AA1769357215DE4FAC081bf1f309aDC325306
export USDC_USD_FEED=<verified USDC/USD feed> QWID_BRIDGE=<verified bridge bound to predicted sale address>
export CAMPAIGN_START=<unix seconds> CAMPAIGN_END=<exclusive unix seconds>
export PRICE_USD=10000000   # 0.10 USD per QWD, 8 decimals
export ETHERSCAN_API_KEY=<your Etherscan API key>   # required by --verify
forge script script/Deploy.s.sol:Deploy --rpc-url $SEPOLIA_RPC_URL --account <keystore name> --broadcast --verify
```

`--verify` submits the source to Etherscan and needs `ETHERSCAN_API_KEY` in the
environment (or `--etherscan-api-key`); without it, drop `--verify` and verify later with
`forge verify-contract`.

Then, as the Safe: `setLimits`, `setRemainingQwd`, and (optionally) the voucher signer and per-address cap.

### Checklist (run with the QWID testnet, saleBot and the website)

- [ ] QWID testnet: create the hot account per the runbook, run `saleBot`, run the website with `SALE_*` set
- [ ] ETH buy is delivered on QWID and confirmed after settlement
- [ ] USDC buy: same
- [ ] Buyer cancellation before day 14, refund of a Pending order at day 15 and of an Accepted one at day 22, with the bot stopped
- [ ] A delegated-account QWID address is rejected
- [ ] Bot killed between sign and broadcast: one delivery only
- [ ] Delivery cancelled with an escrow cancellation transaction (web UI Cancel; the `CNCL` RPC only answers that one is required): bot halts and alerts, `ownerRefund` done per the runbook
- [ ] Gate on: a buy without voucher fails, with voucher succeeds

External audit of `QwidSale` and the MiCA white paper are launch prerequisites outside this plan.

### Historical anvil run of the earlier contract (2026-12-05)

`anvil --port 18545`, default dev accounts: owner = (0), confirmer = (1), treasury = (2), buyer = (3).
`OWNER/CONFIRMER/TREASURY` exported, then
`forge script script/Deploy.s.sol:DeployLocal --rpc-url http://127.0.0.1:18545 --private-key <key 0> --broadcast`:

```
MockFeed 0x5FbDB2315678afecb367f032d93F642f64180aa3
MockUSDC 0xe7f1725E7734CE288F8367e1Bb143E90bb3F0512
QwidSale 0x9fE46736679d2D9a65F0992F2272de9f3c7fa6e0
remainingQwd() -> 0                     (sale closed after deploy)
quoteETH(1 ether) -> 2000000000000      (20,000 QWD at 2000 USD/ETH, 0.10 USD)
setLimits(10000000000, 100000000000000) status 1   (owner)
setRemainingQwd(100000000000000)        status 1   (owner)
buyWithETH(qwid, 0, 0x) value 1 ether   status 1   (buyer) -> purchase 1, status Pending
accept(1)                               status 1   (confirmer)
confirm(1, 0xabab...ab)                 status 1   (confirmer) -> purchase 1 status Confirmed
buyWithETH second purchase              status 1   -> purchase 2 Pending
evm_increaseTime 86500; evm_mine
refund(2)                               status 1   (buyer) -> purchase 2 Refunded
buyer balance 9997.9998 -> 9998.9998 ETH (1 ETH back); treasury 10001 ETH (1 ETH from purchase 1)
```

Anvil was stopped afterwards.
