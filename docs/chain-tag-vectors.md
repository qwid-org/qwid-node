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
DefaultScheme1=46616c636f6e2d7061646465642d35313200000000000000000000000000000081030000010500009a02000000
DefaultScheme2=4d41594f2d3200000000000000000000000000000000000000000000000000003013000018000000ba00000000
DexMinimumLiquidity=1000
DexTokenCallGas=210000
DexViewsPerOrder=2
DifficultyGain=4
DifficultyMaxStep=120
DifficultyWindow=4
EVMForks=ArrowGlacierBlock=0,BerlinBlock=0,ByzantiumBlock=0,CancunBlock=nil,ChainID=chain_id,Clique=nil,ConstantinopleBlock=0,DAOForkBlock=nil,DAOForkSupport=false,EIP150Block=0,EIP150Hash=0000000000000000000000000000000000000000000000000000000000000000,EIP155Block=0,EIP158Block=0,Ethash=set,GrayGlacierBlock=0,HomesteadBlock=0,IstanbulBlock=0,LondonBlock=0,MergeNetsplitBlock=nil,MuirGlacierBlock=0,PetersburgBlock=0,Rules.IsBerlin=true,Rules.IsByzantium=true,Rules.IsConstantinople=true,Rules.IsEIP150=true,Rules.IsEIP155=true,Rules.IsEIP158=true,Rules.IsHomestead=true,Rules.IsIstanbul=true,Rules.IsLondon=true,Rules.IsMerge=true,Rules.IsPetersburg=true,Rules.IsShanghai=false,Rules.isCancun=false,ShanghaiBlock=nil,TerminalTotalDifficulty=nil,TerminalTotalDifficultyPassed=false
EVMGasSchedule=eb825b68a3c6755f6c96f1fcfaae2d1bbee2ae1bf6e0bd562170b122a4064d28
EVMRules=merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails+bn256-geth-1.17.11+dex-transfer-result
EcrecoverGas=3000
FixedLengthSignatureSchemes=Dilithium2,Dilithium3,Dilithium5,Falcon-padded-1024,Falcon-padded-512,MAYO-1,MAYO-2,MAYO-3,MAYO-5,ML-DSA-44,ML-DSA-65,ML-DSA-87,SPHINCS+-SHA2-128s-simple,SPHINCS+-SHAKE-128s-simple,cross-rsdp-128-fast,cross-rsdp-128-small,cross-rsdp-192-fast,cross-rsdp-192-small,cross-rsdp-256-fast,cross-rsdp-256-small,cross-rsdpg-128-fast,cross-rsdpg-192-fast,cross-rsdpg-256-fast
HeldTxFeePerWeek=100000000
ImplicitViewGas=50000
InitCodeWordGas=2
LockExpiryCleanupPerBlock=64
MaxActiveLocks=8
MaxActiveStakingNodes=128
MaxAttestationBudgetBytes=524288
MaxBlockForwardInTime=15
MaxBlockTimeInterval=2000
MaxCodeSize=24576
MaxDifficulty=12800
MaxForeignLocks=7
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
MaxPrimaryPubKeyHandshakeBytes=15095
MaxPrimarySchemeHandshakeBytes=15215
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
NativeRecordTag=08
NativeTreeTags=06,07
NativeType.account=01
NativeType.delegated-account=03
NativeType.dex-pool=05
NativeType.dex-share=06
NativeType.recovery-bind=02
NativeType.scheme-breaks=08
NativeType.staking-entry=04
NativeType.supply-totals=07
OperatorChangeDelayBlocks=8640
PolicyCancelMarker=515749445f504f4c4943595f43414e43454c5f5631
ProtocolVersion=3G-3
QwidOracleGas=100
RandaoCommitExpiry=8640
RecordHashTag=04
RecoveryBindDelayBlocks=360
RecoveryBindExpiryBlocks=120960
RecoveryBindWindowBlocks=231
RecoveryCommitMaturityBlocks=60480
RewardAccumulatorScaleBits=64
SchemeChangeSpacingBlocks=60480
SchemeNameFieldBytes=32
SecondFactorKeyAgeBlocks=60480
SigningDomains=QWID-NONCE-SIG2-v1,QWID-NONCE-v1,QWID-RAND-v1,QWID-RANDAO-commit-v1,QWID-RANDAO-mix-v1,QWID-RANDAO-seed-v1,QWID-chain-v1,QWID-genesis-v2,QWID-header-v1,QWID-identity-v2,QWID-key-pop-v1,QWID-key-v2,QWID-nonce-v1,QWID-opening-partner-v1,QWID-p2p-v3,QWID-protocol-v1,QWID-rpc-v1,QWID-tx-v1,qwid-address-open,qwid-address-open-payload,qwid-recovery-bind-key,qwid-recovery-commit-v2,qwid-recovery-payload,qwid-recovery-secret,qwid-recovery-tag
StateRootEVMSection=evm
StateRootNativeSection=native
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

protocol_constants_digest: df5dd74b5a34697f2749094686888bba0bc4c37f39e08b2d1662c08bd24daa6b
genesis_config_json_hash: e77da90d5bd22d12c3e375b91fdf08e373c02f04f4eac5df217458c07a449a74
genesis_config_digest_preimage: 0000000f515749442d67656e657369732d7632e77da90d5bd22d12c3e375b91fdf08e373c02f04f4eac5df217458c07a449a74df5dd74b5a34697f2749094686888bba0bc4c37f39e08b2d1662c08bd24daa6b
genesis_config_digest: 1b5930aa7a0cd291a4a131d5d521208b20af5492003ee13990f3363536715d08
chain_tag_preimage: 0000000d515749442d636861696e2d76311b5930aa7a0cd291a4a131d5d521208b20af5492003ee13990f3363536715d08
chain_tag: 0854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41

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
tx_signing_preimage: 0000000a515749442d74782d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f
tx_signing_message: 7561e4e2d57580d443cbda4008adb80b7c42576a8581d3565647715bec9ee9e7

### Validator nonce, kind `QWID-nonce-v1`

example_nonce_hash: 202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f
nonce_signing_preimage: 0000000d515749442d6e6f6e63652d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f
nonce_signing_message: 5a13b08316e158d55c5782983b55f56e78a6c615c85e3dcef2f506f9f5ecfebc

### Block header, kind `QWID-header-v1`

example_header_hash: 404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f
header_signing_preimage: 0000000e515749442d6865616465722d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f
header_signing_message: 20dd47eba8b5e1408a02683b14f3aa183c7422ea3e17d8b24707ff03795a04ef

### Signed RPC request, kind `QWID-rpc-v1`

The example is `LB("ACCT" || 20 bytes 0xcd)` followed by a guard (time
1700000000, sixteen bytes 0xa5). The signature signs the message of its hash.

example_rpc_request_and_guard: 0000001841434354cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd00f1536500000000a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5a5
rpc_request_hash: c40aec9dd5f764d8b55158864d88c993c7c69beca294a4548df689eee8bdae13
rpc_signing_preimage: 0000000b515749442d7270632d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41c40aec9dd5f764d8b55158864d88c993c7c69beca294a4548df689eee8bdae13
rpc_signing_message: fe36145beecf51238913a15fa279a8b87ac326dceee949875b1840ec1d64ac37

### Nonce second signature

A validator nonce may carry a second signature (a spare key) in the third
length-prefixed field after its votes. It signs
`H( LB("QWID-NONCE-SIG2-v1") || ChainTag || hash )`, where `hash` is the hash of the
nonce with that field set to `LB("")` (empty). The first signature covers the whole
nonce, second signature included.

example_nonce_core_hash: 606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f
second_signature_preimage: 00000012515749442d4e4f4e43452d534947322d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f
second_signature_message: ccf1a751656d05846891b5c061321ccf637cb6ac4cd8ed2753cdf850d60e3125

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
address_open_preimage: 00000011717769642d616464726573732d6f70656e000000141111111111111111111111111111111111111111000000142222222222222222222222222222222222222222000000143333333333333333333333333333333333333333000000144444444444444444444444444444444444444444000000200854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41
address_open_message: fbf357f4c15da3dfa19bbbc5608ebd71c038e70cd8ed2e46b8f250ebb710837f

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
identity_address_first_second: 9ea63d5e954df20d5e3869f2476447c0ae2b355f
identity_address_second_first: 0a1493ada716b30caf2d916338b006e1a7210be4

### Opening registration

The first transaction of an identity that has no key registered: signed by one of
its two keys, sent from the identity address, enclosing that key's public key.
`Recipient` is `RecoveryCommitAddress` (18 bytes of 0xff, then `R`, `C`) and
`OptData` is `P` (the partner key id, 20 bytes), optionally followed by `C` (the
recovery commitment, 20 bytes). Under 3F-2, an opening signed by a paused key carries `P || uint32_be(len(partnerPub)) || partnerPub || flaggedPartnerSignature`. The live partner signs the network-bound `QWID-opening-partner-v1` message for the transaction hash computed with `OptData = P`; the opening key signs the complete transaction including this witness. The paused-key opening carries no recovery commitment. An existing registration of the partner under another identity stays with that identity.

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
possession_preimage: 0000000f515749442d6b65792d706f702d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f41d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1
possession_message: d23f219ff6ae2955915beff0dfe41f4db1564f75847583aa7374c5daf2d7e63f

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
recovery_secret_preimage: 00000014717769642d7265636f766572792d7365637265740854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f410000004007070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707aa0000000000000000000000000000000000000000000000
recovery_secret_n0: 9ac61e9b2dcb983cc6c1b57be37d6baea140c06888f8df1e8fe64553ffff2127
randao_seed_preimage: 00000013515749442d52414e44414f2d736565642d76310854ddd2031bce73c098dd183cd2bf7c58ed3515520ac8f4ed34ed5f8c977f4100000040070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070707070a00000000000000
randao_seed_height_10: 157e7569dfd4c52a6a356d237925160446ae6f01d889ae285db302bb3d2ccd46
