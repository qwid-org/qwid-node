//! Genesis registry commitment based on the canonical JSON already bound by ChainTag.
use super::{hash, Hash, Result};
mod execution;
use blake2::{digest::consts::U20, Blake2b, Digest};
use serde::Deserialize;
use std::collections::BTreeMap;

// genesis.ProtocolConstantsDigest() of protocol 3G-1 under consensus_rules "v2"
// (docs/genesis-procedure.md names it); checked against Go in the fixture.
const PROTOCOL: Hash = [
    0x91, 0xe7, 0x89, 0xd9, 0x05, 0x7f, 0x37, 0xa2, 0xd2, 0x40, 0xcf, 0x0f, 0x46, 0xd4, 0xdd, 0x9e,
    0xdf, 0x61, 0xe1, 0x49, 0x64, 0x03, 0x11, 0x85, 0xe5, 0x31, 0x83, 0x6e, 0xc4, 0xa4, 0x2a, 0xe3,
];
#[derive(Deserialize)]
struct Config {
    date: i64,
    difficulty: i32,
    #[serde(default)]
    attestation_slots: i64,
    signature: String,
    operator_pub_key: String,
    operator_pub_key_2: String,
    staked_balances: Option<Vec<Stake>>,
}
#[derive(Deserialize)]
struct Stake {
    account: String,
    pub_key: String,
    #[serde(default)]
    pub_key_2: String,
}
fn h160(parts: &[&[u8]]) -> [u8; 20] {
    let mut h = Blake2b::<U20>::new();
    for p in parts {
        h.update(p)
    }
    h.finalize().into()
}
fn registry_pair(map: &mut BTreeMap<Hash, Hash>, first: &str, second: &str) -> Result<[u8; 20]> {
    let keys = [
        hex::decode(first).map_err(|_| "primary key hex")?,
        hex::decode(second).map_err(|_| "secondary key hex")?,
    ];
    // This component currently supports the reference genesis scheme pair only.
    if keys[0].len() != 897 || keys[1].len() != 4912 {
        return Err("unsupported genesis scheme pair");
    }
    // Protocol 3G-1: a key id names its scheme (common.KeyID),
    // H160(LB("QWID-key-v2") ‖ LB(scheme name) ‖ key), and the identity is
    // H160(LB("QWID-identity-v2") ‖ id1 ‖ id2).
    let names: [&[u8]; 2] = [b"Falcon-padded-512", b"MAYO-2"];
    let key_id = |i: usize| {
        h160(&[
            &11u32.to_be_bytes(),
            b"QWID-key-v2",
            &(names[i].len() as u32).to_be_bytes(),
            names[i],
            &keys[i],
        ])
    };
    let ids = [key_id(0), key_id(1)];
    let owner = h160(&[&16u32.to_be_bytes(), b"QWID-identity-v2", &ids[0], &ids[1]]);
    for i in 0..2 {
        let path = hash(&[&[0x01], &ids[i]]);
        let value = hash(&[&[i as u8], &owner, &hash(&[&keys[i]])]);
        if let Some(prev) = map.insert(path, value) {
            if prev != value {
                return Err("conflicting genesis key owner");
            }
        }
    }
    Ok(owner)
}
fn root(entries: &[(Hash, Hash)], depth: usize, tags: [u8; 2]) -> Hash {
    match entries {
        [] => [0; 32],
        [(k, v)] => hash(&[&tags[..1], k, v]),
        _ => {
            let mid = entries.partition_point(|(k, _)| k[depth / 8] & (0x80 >> (depth % 8)) == 0);
            hash(&[
                &tags[1..],
                &root(&entries[..mid], depth + 1, tags),
                &root(&entries[mid..], depth + 1, tags),
            ])
        }
    }
}
struct InitialContext {
    owner: [u8; 20],
    tag: Hash,
    digest: Hash,
    registry: Hash,
    context: Hash,
}

fn initial_context(raw: &[u8], g: &Config) -> Result<InitialContext> {
    if !g.signature.is_empty() {
        return Err("canonical config requires empty signature");
    }
    let digest = hash(&[
        &15u32.to_be_bytes(),
        b"QWID-genesis-v2",
        &hash(&[raw]),
        &PROTOCOL,
    ]);
    let tag = hash(&[&13u32.to_be_bytes(), b"QWID-chain-v1", &digest]);
    let mut keys = BTreeMap::new();
    let owner = registry_pair(&mut keys, &g.operator_pub_key, &g.operator_pub_key_2)?;
    for s in g.staked_balances.as_deref().unwrap_or_default() {
        if s.pub_key.is_empty() && s.pub_key_2.is_empty() {
            continue;
        }
        let owner = registry_pair(&mut keys, &s.pub_key, &s.pub_key_2)?;
        if hex::decode(&s.account).map_err(|_| "account hex")? != owner {
            return Err("staking key ownership");
        }
    }
    let entries: Vec<_> = keys.into_iter().collect();
    let registry = root(&entries, 0, [0xa0, 0xa1]);
    let context = hash(&[b"QWID/context/v1", &digest, &registry, &[0; 32]]);
    Ok(InitialContext {
        owner,
        tag,
        digest,
        registry,
        context,
    })
}

pub(super) fn verify(raw: &[u8]) -> Result<Vec<u8>> {
    let g = serde_json::from_slice(raw).map_err(|_| "genesis JSON")?;
    let initial = initial_context(raw, &g)?;
    Ok([
        &b"QWID/genesis-context/v1"[..],
        &initial.tag,
        &initial.digest,
        &initial.registry,
        &initial.context,
    ]
    .concat())
}

pub(super) fn verify_signed(input: &[u8], execute: bool) -> Result<Vec<u8>> {
    let mut c = super::Cursor(input);
    let config = c.field()?;
    let wire = c.field()?;
    if !c.0.is_empty() {
        return Err("trailing signed genesis data");
    }
    let g: Config = serde_json::from_slice(config).map_err(|_| "genesis JSON")?;
    let initial = initial_context(config, &g)?;
    let block = super::parse(wire, g.attestation_slots > 0)?;
    let mut delegated = [0; 20];
    delegated[1] = 1;
    if block.fee != 0
        || super::merkle(block.transactions)? != block.header[85..117]
        || block.height != 0
        || block.header[..32] != [0; 32]
        || block.timestamp != g.date
        || block.header[32..36] != g.difficulty.to_le_bytes()
        || block.header[44..64] != delegated
        || block.header[64] != 0
        || block.header[65..85] != initial.owner
        || block.header[149..181] != initial.digest
        || block.signature.first() != Some(&0)
        || block.nonce != block.signing_header
    {
        return Err("genesis header fields");
    }
    let key = hex::decode(&g.operator_pub_key).map_err(|_| "operator key hex")?;
    super::verify_signature(&block, &initial.tag, &key)?;
    if execute {
        return execution::run(config, &initial, &block, &key);
    }
    Ok([
        &b"QWID/signed-genesis/v1"[..],
        &initial.tag,
        &initial.digest,
        &initial.registry,
        &initial.context,
        &block.id,
    ]
    .concat())
}
