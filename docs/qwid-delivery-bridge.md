# QWID delivery proofs on Ethereum

## Implementation boundary

QwidSale checks an immutable bridge on every treasury payout. QwidDeliveryBridge implements permissionless receipt publication and rechecks the anchor at payout. QwidLightClient.sol tracks verified branches. Each checkpoint records the post-execution SC and an auxiliary consensus context root. The genesis proof binds both initial roots. Every child proof binds its parent’s two roots, and settlement proofs bind the context of their anchor. Relay.s.sol submits prepared proofs. Production requires a consensus guest, its cryptographic verifier and a working proof generator. The genesis execution guest reconstructs the signed reference network’s initial checkpoint. The guest binds that network’s ChainTag and computes the native SC and auxiliary context from its allocations, signatures and registry. The block-envelope fixtures exercise additional components of block verification. Deployment for a funded campaign requires the production client and an end-to-end proof from the intended network.

## Chain selection

Pin the QWID genesis hash, ChainTag, protocol constants digest and consensus verification program at client deployment. Bind the campaign to one Ethereum chain and one sale contract, and dedicate a fresh QWID delivery account exclusively to that sale. No administrator may replace the client, submit a trusted root, change the verifier key, shorten the confirmation depth or bypass a failed proof. Inspect runtime bytecode and constructor arguments all the way through the verifier, including any proxy or delegatecall dependencies. A deployment with a foundation-controlled upgrade key does not meet the custody requirement.

Use a succinct validity proof for each batch of QWID blocks. Its public inputs include the parent checkpoint, tip hash and height, consensus version and commitments to the full execution state needed for the next transition. The verified program must start at genesis or an already verified parent. It reconstructs the active stake, difficulty, key registry and signature schemes, validates producer eligibility and signatures and executes the block bodies using the QWID consensus rules. Historical inputs outside the native SC root, including the escrow pool, need an authenticated commitment carried forward by the program. Require the QWID-computed roots and block hashes to match the supplied headers.

Anyone can relay competing branches. Compare verified heights and apply QWID's BetterAtEqualHeight rule at the first differing block on equal-height branches. Reject future-dated tips outside the source protocol's tolerance relative to Ethereum time. A checkpoint is eligible while it is an ancestor of the selected tip with at least K verified descendants. Index ancestor hashes by branch so a reorg changes eligibility even for previously submitted receipts. Require a recent tip and a contest interval for competing relayers before releasing funds. Fail closed if updates stop. An isolated sequence of valid headers cannot establish the latest public chain on its own.

K is an immutable deployment parameter. A proposed starting value for **testnet measurement** is 120 descendants beyond settlement, about 20 minutes at ten seconds per block, in addition to the native escrow delay. Choose the production depth, maximum tip age and contest interval from reorg, proof latency and relay measurements before funding. This is probabilistic finality. A deeper QWID reorg after an Ethereum payout cannot reverse that payout.

## Delivery statement

The exact public statement encoding is QwidDeliveryBridge.statementOf. The verifier binds the Ethereum chain ID, sale address, QWID ChainTag, dedicated delivery account, purchase ID, native transaction hash, recipient, amount in QWD base units and earliest permitted delivery time. The signed transfer nonce must equal the purchase ID. The transaction must be an ordinary native payment signed by the dedicated account. The sale creates orders sequentially. The bridge configuration and dedicated account must never be reused for another deployment.

The witness includes the signed transaction, its canonical block inclusion and the state transitions through the block that **credits the full native amount to the specified recipient**. Check inclusion after the withdrawal period, actual execution, and successful settlement of this escrow entry. The proof must exclude cancelled, voided, failed and still-pending transfers. Account balance differences alone are ambiguous when multiple transfers occur. The anchor must be at or after settlement. Bind the public statement and anchor into the verifier's public inputs.

## Relay and failure handling

1. SaleBot reads the Ethereum acceptance at finality, signs the purchase-specific native payment and persists its bytes before broadcast.
2. An independent relayer observes settlement, builds the validity witness, and submits updates and competing branches to the light client. Anyone may perform these steps.
3. The relayer calls QwidDeliveryBridge.submit with the proof. QwidSale.confirm checks the resulting receipt, its current anchor, the order deadline and one-time use of the native hash before paying treasury.
4. If proof or relay availability misses day 15, the buyer can take back the full original payment directly on Ethereum. The seller bears the risk that native QWD already settled. Monitoring must budget time for native escrow, confirmations, proving, relay and Ethereum inclusion.

Acceptance for the separate client includes comparing verified roots against a real node over forks, scheme changes and escrow cancellations, demonstrating rejection of competing orphan receipts and measuring total time and gas from purchase acceptance to treasury payout. Run these checks with the actual verification program, pinned verifier key and deployed bytecode before opening the campaign.

## Proof-system measurements

The lottery benchmark executes the same 128 candidate draws in both zkVMs. Its 34-byte public output is checked against the Go node. The sale adapter expects a different public output, the 32-byte digest for a block transition or settled transfer. Its production program and verifier parameters must be pinned in the campaign deployment. [Reproducible benchmark and results](../ethereum/sale/prover-bench/README.md)

RISC Zero is the selected backend. The first guest verifies block commitments and a Falcon producer signature. Its public journal binds the raw parent, child, network tag and signer. [Implementation and reproduction](../ethereum/sale/prover/README.md)

`submitBatch` supports one verification for up to 32 adjacent transitions. The batch binds its initial parent and both parent roots, its height and the ordered intermediate headers. The contract stores each anchor and checks its branch again at settlement. Overlap with a previously published matching prefix is allowed. A conflicting checkpoint rejects the entire submission. The batch relay accepts the ABI-encoded `BATCH_UPDATE` input. The first batch proving component covers signed block envelopes. The full consensus prover must bind every post-state and context before a campaign can use the batch journal.
