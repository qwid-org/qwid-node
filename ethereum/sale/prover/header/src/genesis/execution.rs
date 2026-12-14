//! Execution of the supported testnet genesis configurations. Pin the input configuration,
//! never a post-state supplied by the prover. Other configurations require review
//! of their transaction kinds, staking rules and initial consensus context.
use super::{hash, root, Hash, InitialContext, Result};
use crate::Block;
use fn_dsa_vrfy::{VerifyingKey, VerifyingKeyStandard, DOMAIN_NONE, HASH_ID_ORIGINAL_FALCON};
use serde::Deserialize;
use std::collections::BTreeMap;
use tiny_keccak::{Hasher, Keccak};

type Address = [u8; 20];
const REFERENCE_NETWORK: Hash = [
    0xb9, 0x72, 0x83, 0x69, 0xe4, 0xf6, 0x22, 0x9e, 0x57, 0xf2, 0xb4, 0xdc, 0x26, 0x89, 0x78, 0x71,
    0x9a, 0xe9, 0xed, 0x08, 0xfd, 0x08, 0x37, 0xb5, 0x76, 0x47, 0x1d, 0x22, 0xe8, 0x20, 0x5a, 0x07,
];

const LIVE_TESTNET: Hash = [
    0x30, 0x4e, 0xce, 0x61, 0x72, 0x5f, 0x23, 0xc7, 0xe6, 0xf3, 0x3d, 0x6c, 0x19, 0x01, 0xc3, 0xf4,
    0x63, 0x66, 0x16, 0xcc, 0x8c, 0x3f, 0xe0, 0xd8, 0xd4, 0xbd, 0xa5, 0x19, 0x2d, 0xfa, 0x38, 0x54,
];

#[derive(Deserialize)]
struct Allocation {
    account: String,
    amount: i64,
    locked_amount: i64,
    released_per_block: i64,
    delegated_account: i16,
    operational_account: bool,
}
#[derive(Deserialize)]
struct Transfer {
    account: String,
    amount: i64,
    signature: String,
    locked_amount: i64,
    released_per_block: i64,
    delegated_account: i16,
    escrow_transactions_delay: i64,
    multi_sign_number: u8,
    multi_sign_addresses: String,
}
#[derive(Deserialize)]
struct Genesis {
    chain_id: i16,
    date: i64,
    init_supply: i64,
    max_total_supply: i64,
    reward_ratio: f64,
    staked_balances: Vec<Allocation>,
    transactions: Vec<Transfer>,
}
fn address(s: &str) -> Result<Address> {
    let mut a = [0; 20];
    hex::decode_to_slice(s, &mut a).map_err(|_| "genesis address")?;
    Ok(a)
}
fn field(v: &mut Vec<u8>, b: &[u8]) {
    v.extend_from_slice(&(b.len() as u32).to_be_bytes());
    v.extend_from_slice(b);
}
impl Transfer {
    fn hash(
        &self,
        g: &Genesis,
        owner: Address,
        nonce: i64,
        recipient: Address,
        signers: &[Address],
    ) -> Hash {
        let mut b = Vec::new();
        b.extend(g.chain_id.to_le_bytes());
        b.push(0);
        b.extend(owner);
        b.extend(g.date.to_le_bytes());
        b.extend(nonce.to_le_bytes());
        field(&mut b, &[0; 32]);
        b.push(0);
        b.extend(recipient);
        b.extend(self.amount.to_le_bytes());
        let mut data = Vec::new();
        field(&mut data, &[]);
        let mut empty_key_owner = [0; 21];
        empty_key_owner[0] = 1;
        field(&mut data, &empty_key_owner);
        field(&mut data, &[]);
        field(&mut data, &self.locked_amount.to_le_bytes());
        field(&mut data, &self.released_per_block.to_le_bytes());
        let mut delegated = [0; 20];
        delegated[..2].copy_from_slice(&self.delegated_account.to_be_bytes());
        field(&mut data, &delegated);
        field(&mut data, &self.escrow_transactions_delay.to_le_bytes());
        field(&mut data, &[self.multi_sign_number]);
        for signer in signers {
            field(&mut data, signer);
        }
        field(&mut b, &data);
        b.extend([0; 24]); // Height, price and gas usage are zero in genesis.
        hash(&[&b])
    }
}
#[derive(Default)]
struct Native(BTreeMap<Hash, Hash>);
impl Native {
    fn put(&mut self, kind: u8, key: &[u8], bytes: &[u8]) -> Result<()> {
        let path = hash(&[&[kind], key]);
        let value = hash(&[&[8, kind], bytes]);
        if self.0.insert(path, value).is_some() {
            return Err("duplicate genesis record");
        }
        Ok(())
    }
    fn finish(self) -> Hash {
        let native = root(&self.0.into_iter().collect::<Vec<_>>(), 0, [6, 7]);
        let mut data = Vec::new();
        for b in [&b"native"[..], &native, &b"evm"[..], &[0; 32]] {
            data.extend((b.len() as u64).to_le_bytes());
            data.extend(b);
        }
        hash(&[&data])
    }
}
fn spend(balance: &mut i64, amount: i64) -> Result<()> {
    if amount <= 0 || *balance < amount {
        return Err("genesis allocation exceeds funds");
    }
    *balance -= amount;
    Ok(())
}
fn staking(native: &mut Native, g: &Genesis, balance: &mut i64, reward: i64) -> Result<()> {
    for s in &g.staked_balances {
        if !(1..=255).contains(&s.delegated_account)
            || !s.operational_account
            || s.locked_amount != 0
            || s.released_per_block != 0
        {
            return Err("unsupported genesis stake");
        }
        let id = s.delegated_account as u8;
        let owner = address(&s.account)?;
        spend(balance, s.amount)?;
        // Each pool in this genesis has exactly one operational staker.
        let mut pool = Vec::new();
        pool.extend(s.amount.to_le_bytes());
        pool.extend(1u32.to_le_bytes());
        pool.extend(g.date.to_le_bytes());
        pool.extend(owner);
        pool.extend([0; 68]); // pending operator and height, RANDAO commitment and height
        let minted = if id == 1 { reward } else { 0 };
        let scaled = (minted as u128) << 64;
        pool.extend((scaled / s.amount as u128).to_le_bytes());
        pool.extend((scaled % s.amount as u128).to_le_bytes());
        pool.extend(minted.to_le_bytes());
        pool.extend(0u16.to_le_bytes()); // genesis stake is already mature
        native.put(3, &[id], &pool)?;

        let mut entry = Vec::new();
        entry.extend(s.amount.to_le_bytes());
        entry.extend([0; 32]); // rewards, accumulator paid and last stake height
        entry.push(1);
        entry.extend(g.date.to_le_bytes());
        entry.extend([0; 6]); // no locks or immature deposits
        native.put(4, &[&[id][..], &owner].concat(), &entry)?;
    }
    Ok(())
}
fn journal(tag: Hash, block: Hash, sc: Hash, context: Hash, time: i64) -> Vec<u8> {
    // abi.encode(string,bytes32,(bytes32,bytes32,bytes32,bytes32,uint64)).
    let word = |n: u64| {
        let mut w = [0; 32];
        w[24..].copy_from_slice(&n.to_be_bytes());
        w
    };
    let domain = b"QwidSale/genesis/v2";
    let mut data = Vec::new();
    for w in [
        word(7 * 32),
        tag,
        block,
        sc,
        context,
        [0; 32],
        word(time as u64),
        word(domain.len() as u64),
    ] {
        data.extend(w);
    }
    data.extend(domain);
    data.resize(9 * 32, 0);
    let mut out = [0; 32];
    let mut h = Keccak::v256();
    h.update(&data);
    h.finalize(&mut out);
    out.to_vec()
}
pub(super) fn run(
    config: &[u8],
    initial: &InitialContext,
    block: &Block<'_>,
    key: &[u8],
) -> Result<Vec<u8>> {
    if !matches!(initial.tag, REFERENCE_NETWORK | LIVE_TESTNET) {
        return Err("unsupported execution genesis");
    }
    let g: Genesis = serde_json::from_slice(config).map_err(|_| "genesis execution JSON")?;
    let ratio = (g.reward_ratio * 1e10).round() as i128;
    let reward = (((g.max_total_supply - g.init_supply) as i128 * ratio + 5_000_000_000)
        / 10_000_000_000) as i64;
    let supply = g
        .init_supply
        .checked_add(reward)
        .ok_or("genesis supply overflow")?;
    let mut body = [0; 118]; // this genesis enables the attestation count field
    body[..8].copy_from_slice(&g.date.to_le_bytes());
    body[10..18].copy_from_slice(&supply.to_le_bytes());
    if hash(&[&body]) != block.header[117..149] {
        return Err("genesis settlement body");
    }
    let mut schemes = Vec::new();
    for (name, pk, sk, sig, paused) in [
        (b"Falcon-padded-512".as_slice(), 897u32, 1281u32, 666u32, 0),
        (b"MAYO-2".as_slice(), 4912, 24, 186, 1),
    ] {
        let mut enc = name.to_vec();
        enc.resize(32, 0); // the scheme-name field is 32 bytes since protocol 3G-1
        enc.extend(pk.to_le_bytes());
        enc.extend(sk.to_le_bytes());
        enc.extend(sig.to_le_bytes());
        enc.push(paused);
        field(&mut schemes, &enc);
    }
    if block.signing_header[181..] != schemes {
        return Err("genesis key schemes");
    }
    let mut native = Native::default();
    let mut balance = g.init_supply;
    staking(&mut native, &g, &mut balance, reward)?;
    let staked = g.init_supply - balance;
    let vk = VerifyingKeyStandard::decode(key).ok_or("genesis transaction key")?;
    if block.transactions.len() != 32 * g.transactions.len() {
        return Err("genesis transaction count");
    }
    for (i, t) in g.transactions.iter().enumerate() {
        let recipient = address(&t.account)?;
        let signers = t
            .multi_sign_addresses
            .split(',')
            .filter(|s| !s.is_empty())
            .map(address)
            .collect::<Result<Vec<_>>>()?;
        let tx = t.hash(&g, initial.owner, i as i64, recipient, &signers);
        let sig = hex::decode(&t.signature).map_err(|_| "genesis signature hex")?;
        if block.transactions[i * 32..(i + 1) * 32] != tx
            || sig.len() != 667
            || sig[0] != 0
            || !vk.verify(&sig[1..], &DOMAIN_NONE, &HASH_ID_ORIGINAL_FALCON, &tx)
        {
            return Err("genesis transaction signature or hash");
        }
        spend(&mut balance, t.amount)?;
        let policy = t.escrow_transactions_delay != 0 || t.multi_sign_number != 0;
        let mut record = vec![u8::from(policy)];
        record.extend(t.amount.to_le_bytes());
        if policy {
            record.extend(t.escrow_transactions_delay.to_le_bytes());
            record.push(t.multi_sign_number);
            record.push(signers.len() as u8);
            for s in signers {
                record.extend(s);
            }
        }
        native.put(1, &recipient, &record)?;
    }
    let mut operator = vec![0];
    operator.extend(balance.to_le_bytes());
    native.put(1, &initial.owner, &operator)?;
    let mut totals = Vec::new();
    for n in [g.init_supply - staked, staked, reward] {
        totals.extend(n.to_le_bytes());
    }
    native.put(7, &[], &totals)?;
    Ok(journal(
        initial.tag,
        block.id,
        native.finish(),
        initial.context,
        g.date,
    ))
}
