# ChainTag test vectors

For anyone writing an independent wallet or tool. Every hex value below is
lowercase and is recomputed by `TestChainTagVectorsDocumentMatchesCode`
(`genesis/chainTag_vectors_test.go`), which fails when this document or the
code changes alone. A line of the form `label: hex` is a vector; the prose
around them is not checked.

## Primitives

- `H(x)` is BLAKE2b with a 32-byte output and no key (`common.CalcHashToByte`,
  `blake2b.New256(nil)`).
- `LB(x)` is a 4-byte big-endian length of `x` followed by `x`
  (`common.BytesToLenAndBytes`). `LB("QWID-tx-v1")` is `0000000a` followed by the
  ten ASCII bytes.
- `||` is concatenation. Integers in derivations are fixed width: a 32-bit
  index is big-endian, a block height is 8 bytes little-endian
  (`common.GetByteInt64`).

## ChainTag

```
ProtocolConstantsDigest = H( LB("QWID-protocol-v1") || u32BE(n) || LB(line_1) || ... || LB(line_n) )
GenesisConfigDigest     = H( LB("QWID-genesis-v2") || H(canonical JSON of the genesis config, "signature" set to "") || ProtocolConstantsDigest )
ChainTag                = H( LB("QWID-chain-v1") || GenesisConfigDigest )     (32 bytes)
```

GenesisConfigDigest covers the config AND the binary's protocol constants (stage 3E): two builds
whose compiled consensus values differ give two ChainTags for one genesis.json, so operators compare
tags made with the same release binary (`go run ./cmd/genesisTool tag -genesis <file>` prints the tag
and the protocol digest).

The canonical JSON is Go's `encoding/json` marshal of the `genesis.Genesis`
struct (field order of the struct, `omitempty` fields absent when empty,
`[]byte` as base64, `<`, `>`, `&` escaped as `\u003c`, `\u003e`, `\u0026`) with the
top-level `signature` field blanked. The digest covers this RE-MARSHAL, not the raw
bytes of the `genesis.json` file: whitespace and key order do not change it. A config
carrying a field stage 3E removed (`difficulty_multiplier`, `difficulty_change`,
`max_transactions_per_block`, `max_transaction_in_pool`, `attestation_bonus_denominator`)
is refused, not hashed. A tool that does not run Go must reproduce the marshal exactly (float
fields use Go's shortest representation; `2e-8` below is `reward_ratio`). The pinned config
below is the one pinned by `TestChainTagOfPinnedConfig`; its marshal, on one line, is:

```json
{"date":1700000000,"chain_id":23,"difficulty":100,"reward_ratio":2e-8,"block_time_interval":10,"max_total_supply":2300000000000000000,"init_supply":1000000000000000000,"max_gas_usage":13700000,"max_gas_price":100000,"max_peers_connected":6,"number_of_hashes_in_bucket":100,"number_of_blocks_in_bucket":100,"min_staking_for_node":100000000000000,"min_staking_user":100000000000,"oracles_height_distance":6,"voting_height_distance":60,"staked_balances":[{"account":"aa","amount":5,"locked_amount":0,"released_per_block":0,"delegated_account":1,"operational_account":true,"pub_key":"bb"}],"transactions":[{"account":"cc","amount":7,"locked_amount":0,"released_per_block":0,"delegated_account":0,"pub_key":"dd","signature":"ee","escrow_transactions_delay":0,"multi_sign_number":0,"multi_sign_addresses":""}],"signature":"","operator_pub_key":"bb","max_transaction_delay":60480,"max_transaction_in_multi_sig_pool":100,"message_initialization":"CQIAAg==","max_message_size_bytes":151126018}
```

### Protocol constants

The compiled consensus values of the binary (`genesis.ProtocolConstants`), one line
`<name>=<value>` each, printable ASCII, sorted bytewise: integers in decimal, strings verbatim,
lists comma-joined in sorted order, scheme configs as the lowercase hex of their 33-byte header
encoding. `n` is the number of lines, `u32BE` a 4-byte big-endian integer. This binary's list:

```text
AttestationBonusResolution=1000
ContractTreeTags=02,03
DefaultScheme1=46616c636f6e2d7061646465642d35313200000081030000010500009a02000000
DefaultScheme2=4d41594f2d3200000000000000000000000000003013000018000000ba00000000
DexTokenCallGas=210000
DexViewsPerOrder=2
DifficultyGain=4
DifficultyMaxStep=120
DifficultyWindow=4
EVMForks=ArrowGlacierBlock=0,BerlinBlock=0,ByzantiumBlock=0,CancunBlock=nil,ChainID=chain_id,Clique=nil,ConstantinopleBlock=0,DAOForkBlock=nil,DAOForkSupport=false,EIP150Block=0,EIP150Hash=0000000000000000000000000000000000000000000000000000000000000000,EIP155Block=0,EIP158Block=0,Ethash=set,GrayGlacierBlock=0,HomesteadBlock=0,IstanbulBlock=0,LondonBlock=0,MergeNetsplitBlock=nil,MuirGlacierBlock=0,PetersburgBlock=0,Rules.IsBerlin=true,Rules.IsByzantium=true,Rules.IsConstantinople=true,Rules.IsEIP150=true,Rules.IsEIP155=true,Rules.IsEIP158=true,Rules.IsHomestead=true,Rules.IsIstanbul=true,Rules.IsLondon=true,Rules.IsMerge=true,Rules.IsPetersburg=true,Rules.IsShanghai=false,Rules.isCancun=false,ShanghaiBlock=nil,TerminalTotalDifficulty=nil,TerminalTotalDifficultyPassed=false
EVMGasSchedule=eb825b68a3c6755f6c96f1fcfaae2d1bbee2ae1bf6e0bd562170b122a4064d28
EVMRules=merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails
EcrecoverGas=3000
FixedLengthSignatureSchemes=Dilithium2,Dilithium3,Dilithium5,Falcon-padded-1024,Falcon-padded-512,MAYO-1,MAYO-2,MAYO-3,MAYO-5,ML-DSA-44,ML-DSA-65,ML-DSA-87,OV-III,OV-III-pkc,OV-III-pkc-skc,OV-Ip,OV-Ip-pkc,OV-Ip-pkc-skc,OV-Is,OV-Is-pkc,OV-Is-pkc-skc,OV-V,OV-V-pkc,OV-V-pkc-skc,cross-rsdp-128-fast,cross-rsdp-128-small,cross-rsdp-192-fast,cross-rsdp-192-small,cross-rsdp-256-fast,cross-rsdp-256-small,cross-rsdpg-128-fast,cross-rsdpg-192-fast,cross-rsdpg-256-fast
HeldTxFeePerWeek=100000000
ImplicitViewGas=50000
InitCodeWordGas=2
MaxActiveStakingNodes=128
MaxAttestationBudgetBytes=524288
MaxBlockForwardInTime=15
MaxBlockTimeInterval=2000
MaxCodeSize=24576
MaxDifficulty=12800
MaxGasUsagePerBlock=150000000
MaxInitCodeSize=49152
MaxKeysPerIdentity=32
MaxLockBlocks=15768000
MaxModExpLen=1024
MaxOracleProofBudgetBytes=4194304
MaxOracleProofBytes=16777216
MaxOracleProofSize=1048576
MaxOracleProofs=255
MaxOraclesHeightDistance=64
MaxPrimaryPubKeyHandshakeBytes=15131
MaxPrimarySchemeHandshakeBytes=15251
MaxTokenDecimals=18
MaxTokenTextBytes=64
MaxTransactionAgeBlocks=8640
MaxTransactionInPool=50000
MaxTransactionsPerBlock=5000
MinDifficulty=500
MinNumberOfBlocksInStake=36
ModExpLongExponentMultiplier=16
ModExpMinGas=500
ModExpSmallComplexity=16
OperatorChangeDelayBlocks=8640
PolicyCancelMarker=515749445f504f4c4943595f43414e43454c5f5631
ProtocolVersion=3E-1
QwidOracleGas=100
RandaoCommitExpiry=8640
RecordHashTag=04
RecoveryBindDelayBlocks=360
RecoveryBindExpiryBlocks=120960
RecoveryCommitMaturityBlocks=60480
SchemeChangeSpacingBlocks=60480
SchemeNameFieldBytes=20
SecondFactorKeyAgeBlocks=60480
SigningDomains=QWID-NONCE-SIG2-v1,QWID-NONCE-v1,QWID-RAND-v1,QWID-RANDAO-commit-v1,QWID-RANDAO-mix-v1,QWID-RANDAO-seed-v1,QWID-chain-v1,QWID-genesis-v2,QWID-header-v1,QWID-identity-v1,QWID-key-pop-v1,QWID-nonce-v1,QWID-p2p-v2,QWID-protocol-v1,QWID-rpc-v1,QWID-tx-v1,qwid-address-open,qwid-address-open-payload,qwid-recovery-bind-key,qwid-recovery-commit,qwid-recovery-payload,qwid-recovery-secret,qwid-recovery-tag
StakingDetailsRetentionBlocks=8640
StorageTreeTags=00,01
TokenHashTag=05
TokenSelectors=06fdde03,313ce567,6afd307b,70a08231,95d89b41
TokenViewsPerDeploy=3
TxMerkleTags=00,01
```

Changing a constant on purpose changes this list, the digests and every tagged vector below:
regenerate the document with
`go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v`
and paste the logged digest and tag into `genesis/chainTag_test.go`.

protocol_constants_digest: 39859dcc0fb1b12bd4bff0afa43140bcf0e42acd32bd89ba3d9acf0dd6201ba0
genesis_config_json_hash: e77da90d5bd22d12c3e375b91fdf08e373c02f04f4eac5df217458c07a449a74
genesis_config_digest_preimage: 0000000f515749442d67656e657369732d7632e77da90d5bd22d12c3e375b91fdf08e373c02f04f4eac5df217458c07a449a7439859dcc0fb1b12bd4bff0afa43140bcf0e42acd32bd89ba3d9acf0dd6201ba0
genesis_config_digest: cda6e97b243f4a0aa6da9461938a0e130d769ddc1c1f3d87de9aab746878ff20
chain_tag_preimage: 0000000d515749442d636861696e2d7631cda6e97b243f4a0aa6da9461938a0e130d769ddc1c1f3d87de9aab746878ff20
chain_tag: bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce

## Signing messages

Every signature of a transaction, validator nonce, block header or signed RPC
request signs not the bare hash but

```
SigningMessage(kind, hash) = H( LB(kind) || ChainTag || hash )
```

| Signature | kind | `hash` |
|---|---|---|
| transaction | `QWID-tx-v1` | the transaction hash |
| validator nonce (also oracle proofs and attestations) | `QWID-nonce-v1` | the nonce transaction's hash |
| block header | `QWID-header-v1` | `H(header bytes without the signature)` |
| signed RPC request | `QWID-rpc-v1` | `H(LB(line) || guard)`, guard = 8-byte LE unix time + 16 random bytes |

Genesis TRANSACTIONS are the one exception (their signatures are inside the
digest) and sign the bare hash. The genesis header signs the tagged message like
every other header. The vectors use the pinned config's ChainTag above and example
hashes of 32 bytes (`00..1f`, `20..3f`, `40..5f`).

### Transaction, kind `QWID-tx-v1`

example_tx_hash: 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f
tx_signing_preimage: 0000000a515749442d74782d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f
tx_signing_message: 68f2235a6fc80677c97a7be40b073165de730f5b3687d8798469de465acf9c24

### Validator nonce, kind `QWID-nonce-v1`

example_nonce_hash: 202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f
nonce_signing_preimage: 0000000d515749442d6e6f6e63652d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f
nonce_signing_message: 2553aa70e5ab3f7f6ff22f075bf05f54ee47f2f9507e41b3fd9ba0720c586813

### Block header, kind `QWID-header-v1`

example_header_hash: 404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f
header_signing_preimage: 0000000e515749442d6865616465722d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f
header_signing_message: 5cd7b69413b126a788a0b7741845605f686438da5d82edf142c0b5daed6fd88e

### Signed RPC request, kind `QWID-rpc-v1`

The example is `LB("ACCT" || 20 bytes 0xcd)` followed by a guard (time
1700000000, sixteen bytes 0xa5). The signature signs the message of its hash.

example_rpc_request_and_guard: 0000001841434354cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd00f1536500000000a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5
rpc_request_hash: c40aec9dd5f764d8b55158864d88c993c7c69beca294a4548df689eee8bdae13
rpc_signing_preimage: 0000000b515749442d7270632d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dcec40aec9dd5f764d8b55158864d88c993c7c69beca294a4548df689eee8bdae13
rpc_signing_message: 92b286b437e188de1dbe294a7915080046f1d9d884c716664560a351c73390cf

### Nonce second signature

A validator nonce may carry a second signature (a spare key) in the third
length-prefixed field after its votes. It signs
`H( LB("QWID-NONCE-SIG2-v1") || ChainTag || hash )`, where `hash` is the hash of the
nonce with that field set to `LB("")` (empty). The first signature covers the whole
nonce, second signature included.

example_nonce_core_hash: 606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f
second_signature_preimage: 00000012515749442d4e4f4e43452d534947322d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f
second_signature_message: 08652478e6a495111fffdcb7de6a8ce7e21ee804b0277b4da97d7f20adae57fd

### Address opening, domain `qwid-address-open`

An address opening (an account that never registered a key, opened by revealing
one of the two keys its address is the identity of, which proves the address
together with the partner's key id; the revealed key must be of a scheme the
chain retired - an address whose keys are both of schemes in force opens with
an opening registration) signs, with that old key,

```
AddressOpenMessage = H( LB("qwid-address-open") || LB(identity) || LB(newKey) || LB(next) || LB(spare) || LB(ChainTag) )
```

where `identity`, `newKey` (the address of the key registered), `next` (the next
recovery commitment) and `spare` (the spare key's address) are 20-byte addresses.
The ChainTag is LB-wrapped like the other parts. The example inputs are those four
addresses in that order: 20 bytes of 0x11, 0x22, 0x33 and 0x44.

example_address_open_inputs: 1111111111111111111111111111111111111111222222222222222222222222222222222222222233333333333333333333333333333333333333334444444444444444444444444444444444444444
address_open_preimage: 00000011717769642d616464726573732d6f70656e00000014111111111111111111111111111111111111111100000014222222222222222222222222222222222222222200000014333333333333333333333333333333333333333300000014444444444444444444444444444444444444444400000020bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce
address_open_message: aeed530940c76fb79bb334977eabfded4be6e69a180bffab255aab6a7bc9b95f

## Identities and key registration (stage 2B)

An address is not the hash of one key. It commits to both keys of the identity,
the primary (slot 1) and the spare (slot 2); each key is named by its key id, the
20-byte address derived from the public key (`PubKeyToAddress`).

```
IdentityAddress(first, second) = H160( LB("QWID-identity-v1") || first(20) || second(20) )
```

`H160` is BLAKE2b with a 20-byte output. The two key ids are NOT length-prefixed
inside the hash (they are fixed width). The order matters: the primary's key id
comes first. `ProvesIdentity(identity, key, partner)` holds when
`IdentityAddress(key, partner)` or `IdentityAddress(partner, key)` equals the
identity, the partner is non-zero and differs from the key. The first two vectors
are also pinned by `common/identity_test.go`.

identity_first_key_id: 0102030405060708090a0b0c0d0e0f1011121314
identity_second_key_id: 65666768696a6b6c6d6e6f707172737475767778
identity_preimage: 00000010515749442d6964656e746974792d76310102030405060708090a0b0c0d0e0f101112131465666768696a6b6c6d6e6f707172737475767778
identity_address_first_second: 94347c31cf8adc247c0c4abe4460ba526fe68061
identity_address_second_first: 87f5bcffe7e47372a797ac7cce60aae9c8a7429f

### Opening registration

The first transaction of an identity that has no key registered: signed by one of
its two keys, sent from the identity address, enclosing that key's public key.
`Recipient` is `RecoveryCommitAddress` (18 bytes of 0xff, then `R`, `C`) and
`OptData` is `P` (the partner key id, 20 bytes), optionally followed by `C` (the
recovery commitment, 20 bytes). A key of a paused scheme opens with `P` only.

opening_recipient: ffffffffffffffffffffffffffffffffffff5243
opening_partner_key_id: b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1
opening_recovery_commitment: c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1
opening_optdata_partner_only: b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1
opening_optdata_with_commitment: b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1

### Address reveal

An account that never registered a key, whose address keys are of schemes the
chain retired, is opened by revealing one of the two keys its address is the
identity of (`ProvesIdentity(old key id, partner)`). Its `OptData` (longer than the 52 bytes of a commitment
reveal) is

```
next(20) || spare(20) || partner(20) || LB(oldScheme) || LB(oldPub) || LB(oldSig)
```

`partner` is the id of the address's other key and is not signed; `oldSig` signs
`AddressOpenMessage` (above). A worked example with next = 0x11 x 20, spare =
0x22 x 20, partner = 0x33 x 20, scheme `old` (6f6c64), a 3-byte "key" 010203 and a
2-byte "signature" 0405 (not real key material):

reveal_next: 1111111111111111111111111111111111111111
reveal_spare: 2222222222222222222222222222222222222222
reveal_partner: 3333333333333333333333333333333333333333
reveal_old_scheme: 6f6c64
reveal_old_pub: 010203
reveal_old_sig: 0405
address_reveal_optdata: 111111111111111111111111111111111111111122222222222222222222222222222222222222223333333333333333333333333333333333333333000000036f6c6400000003010203000000020405

### Proof of possession and the vouched registration

A key joins an identity on another key's signature (a vouched registration, sent
to `KeyRegisterAddress`, 18 bytes of 0xff then `R`, `K`) only together with a
proof that the new key is held by the one registering it: a signature BY THE NEW
KEY over

```
KeyPossessionMessage(identity, keyID) = H( LB("QWID-key-pop-v1") || ChainTag || identity(20) || keyID(20) )
```

key_register_recipient: ffffffffffffffffffffffffffffffffffff524b
possession_identity: d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1
possession_key_id: e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1
possession_preimage: 0000000f515749442d6b65792d706f702d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dced1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1
possession_message: 307a1af048ed04f417f5d98c615be4e5fe3e99566c3662ec68224b127c938c4d

### Stored records (node database)

For anyone reading a node's database. The registration record of a key (prefix
`PR` + key id) is the registration height, 8 bytes little-endian, followed for a
voidable key by one byte, the slot mask (1 = vouched by slot 1, 2 = slot 2, 3 =
both); a key on its own authority has the 8 bytes alone. The scheme-break record
(`PB`, one record) is a list of 9-byte entries: height (8 bytes little-endian),
then the mask of the slots the block broke (1 = the primary, 2 = the spare, 3 =
both). A break voids a key when the two masks meet. Height 1000 is `e803000000000000`.

registration_record_slot2: e80300000000000002
registration_record_not_voidable: e803000000000000
scheme_break_entry: e80300000000000003

## Derived secrets (per network)

Both take the ChainTag, so the same phrase gives different values on different
networks, and are refused while the tag is unknown.

```
RecoverySecret S_n = H( LB("qwid-recovery-secret") || ChainTag || LB(seed) || main || uint32_be(n) )
RandaoSeed(height) = H( LB("QWID-RANDAO-seed-v1")   || ChainTag || LB(secret) || int64_le(height) )
```

`seed` is the 64-byte BIP39 seed, `main` the 20-byte main address, `secret` the BIP39
seed (or, for a wallet without a phrase, its primary secret key). The values below
use an obviously fake seed (64 bytes of 0x07) and a main address of 0xaa followed by
zeros; they are not secrets.

example_fake_seed: 07070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707
example_main_address: aa00000000000000000000000000000000000000
recovery_secret_preimage: 00000014717769642d7265636f766572792d736563726574bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce0000004007070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707aa0000000000000000000000000000000000000000000000
recovery_secret_n0: 56fb6a931d5e458627876764d886d0dc1c5bf4a25d81f5768963a9671db7da44
randao_seed_preimage: 00000013515749442d52414e44414f2d736565642d7631bd0a7ae138c4b713e63ba0cdc8b86f832ba7b9fc6b24f24f52f4ea15948a2dce00000040070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070a00000000000000
randao_seed_height_10: 6435b3df23b8c09da04b9cf6f6f82d331288c78f88833cc911f83168c9266f9c
