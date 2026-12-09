//! Stateless 3F-2 block commitments. Its journal has a separate domain and cannot authorize a sale.
use blake2::{digest::consts::U32, Blake2b, Digest};
use std::collections::BTreeSet;

mod genesis;

type Hash = [u8; 32];
type Result<T> = std::result::Result<T, &'static str>;
pub const MAX_INPUT: usize = 64 << 20;
const DOMAIN: &[u8] = b"QWID/block-envelope/v1";
fn hash(parts: &[&[u8]]) -> Hash {
    let mut h = Blake2b::<U32>::new();
    for p in parts {
        h.update(p);
    }
    h.finalize().into()
}
fn domain_hash(parts: &[&[u8]]) -> Hash {
    let mut h = Blake2b::<U32>::new();
    for p in parts {
        h.update((p.len() as u32).to_be_bytes());
        h.update(p);
    }
    h.finalize().into()
}
struct Cursor<'a>(&'a [u8]);
impl<'a> Cursor<'a> {
    fn take(&mut self, n: usize) -> Result<&'a [u8]> {
        let (part, rest) = self.0.split_at_checked(n).ok_or("truncated block")?;
        self.0 = rest;
        Ok(part)
    }
    fn field(&mut self) -> Result<&'a [u8]> {
        let n = u32::from_be_bytes(self.take(4)?.try_into().unwrap());
        self.take(n as usize)
    }
    fn group(&mut self) -> Result<u32> {
        let n = u32::from_le_bytes(self.take(4)?.try_into().unwrap());
        if n > 255 {
            return Err("proof count");
        }
        for _ in 0..n {
            self.field()?;
        }
        Ok(n)
    }
}
fn merkle(txs: &[u8]) -> Result<Hash> {
    if txs.len() % 32 != 0 || txs.len() / 32 > 5000 {
        return Err("transaction count");
    }
    let mut seen = BTreeSet::new();
    let mut nodes = Vec::new();
    for tx in txs.chunks_exact(32) {
        if !seen.insert(tx) {
            return Err("repeated transaction");
        }
        nodes.push(hash(&[&[0], tx]));
    }
    while nodes.len() > 1 {
        nodes = nodes
            .chunks(2)
            .map(|p| {
                if p.len() == 2 {
                    hash(&[&[1], &p[0], &p[1]])
                } else {
                    p[0]
                }
            })
            .collect();
    }
    Ok(nodes.first().copied().unwrap_or_default())
}
struct Block<'a> {
    header: &'a [u8],
    transactions: &'a [u8],
    fee: i64,
    id: Hash,
    height: i64,
    timestamp: i64,
    nonce: &'a [u8],
    signing_header: &'a [u8],
    signature: &'a [u8],
    mix: &'a [u8],
    reveal: &'a [u8],
    rand: i64,
    has_attestations: bool,
}
fn parse(raw: &[u8], attest: bool) -> Result<Block<'_>> {
    let mut c = Cursor(raw);
    let header = c.take(181)?;
    c.field()?;
    c.field()?;
    let signing_header = &raw[..raw.len() - c.0.len()];
    let nonce = c.field()?;
    let unsigned = &raw[..raw.len() - c.0.len()];
    let signature = c.field()?;
    let header_hash = c.take(32)?;
    if hash(&[unsigned]) != header_hash {
        return Err("header hash");
    }
    let body_start = c.0;
    let timestamp = i64::from_le_bytes(c.take(8)?.try_into().unwrap());
    let reward = i16::from_le_bytes(c.take(2)?.try_into().unwrap());
    if !(0..=500).contains(&reward) {
        return Err("reward percentage");
    }
    c.take(16)?;
    let rand = i64::from_le_bytes(c.take(8)?.try_into().unwrap());
    c.field()?;
    let rand_data = c.field()?;
    c.group()?;
    let reveal = c.field()?;
    let commit = c.take(32)?;
    let mix = c.take(32)?;
    let has_attestations = attest && c.group()? > 0;
    let body = &body_start[..body_start.len() - c.0.len()];
    if hash(&[body]) != header[117..149] {
        return Err("body hash");
    }
    let id = hash(&[unsigned, header_hash, body]);
    if c.take(32)? != id {
        return Err("block hash");
    }
    let fee = i64::from_le_bytes(c.take(8)?.try_into().unwrap());
    let height = i64::from_le_bytes(header[36..44].try_into().unwrap());
    if height < 0 || timestamp < 0 {
        return Err("negative height or timestamp");
    }
    if height > 0 {
        if merkle(c.0)? != header[85..117] {
            return Err("transaction root");
        }
        if !matches!(reveal.len(), 0 | 32) || commit == [0; 32] || !rand_data.is_empty() {
            return Err("RANDAO fields");
        }
    }
    Ok(Block {
        transactions: c.0,
        fee,
        header,
        id,
        height,
        timestamp,
        nonce,
        signing_header,
        signature,
        mix,
        reveal,
        rand,
        has_attestations,
    })
}
// This is the stateless upper bound in blocks.CheckLottery. Execution must
// separately establish the parent's difficulty and the actual stake bonus.
fn passes_lottery(ticket: Hash, difficulty: i32, attestations: bool) -> bool {
    let value = u128::from_be_bytes(ticket[..16].try_into().unwrap())
        & u128::from_be_bytes(ticket[16..].try_into().unwrap());
    let exponent = 1280 - difficulty / 10;
    if value == 0 || exponent >= 1280 {
        return true;
    }
    if exponent < 0 {
        return false;
    }
    // q=1000 scales the threshold by two, hence adds ten to its exponent.
    let bound =
        num_bigint::BigUint::from(1u8) << (exponent as usize + if attestations { 10 } else { 0 });
    num_bigint::BigUint::from(value).pow(10) <= bound
}
fn verify_signature(block: &Block<'_>, tag: &[u8], key: &[u8]) -> Result<()> {
    use fn_dsa_vrfy::{VerifyingKey, VerifyingKeyStandard, DOMAIN_NONE, HASH_ID_ORIGINAL_FALCON};
    if !matches!(
        (key.len(), block.signature.len()),
        (897, 667) | (1793, 1281)
    ) || block.signature[0] > 1
    {
        return Err("unsupported producer signature");
    }
    let vk = VerifyingKeyStandard::decode(key).ok_or("Falcon key encoding")?;
    let message = hash(&[
        &14u32.to_be_bytes(),
        b"QWID-header-v1",
        tag,
        &hash(&[block.signing_header]),
    ]);
    if !vk.verify(
        &block.signature[1..],
        &DOMAIN_NONE,
        &HASH_ID_ORIGINAL_FALCON,
        &message,
    ) {
        return Err("producer signature");
    }
    Ok(())
}

/// Input is the attestation encoding flag and two big-endian length-prefixed wire blocks.
pub fn verify(witness: &[u8]) -> Result<Vec<u8>> {
    if witness.len() > MAX_INPUT {
        return Err("witness size");
    }
    if let Some(config) = witness.strip_prefix(b"G") {
        return genesis::verify(config);
    }
    if let Some(input) = witness.strip_prefix(b"J") {
        return genesis::verify_signed(input, false);
    }
    if let Some(input) = witness.strip_prefix(b"K") {
        return genesis::verify_signed(input, true);
    }
    let mut c = Cursor(witness);
    let flag = c.take(1)?[0];
    if flag > 1 {
        return Err("attestation flag");
    }
    let parent_wire = c.field()?;
    let child_wire = c.field()?;
    let parent = parse(parent_wire, flag == 1)?;
    let child = parse(child_wire, flag == 1)?;
    let tag = c.take(32)?;
    let key = c.field()?;
    if !c.0.is_empty()
        || parent.height.checked_add(1) != Some(child.height)
        || child.header[..32] != parent.id
        || child.timestamp <= parent.timestamp
    {
        return Err("parent link");
    }
    verify_signature(&child, tag, key)?;
    let height = child.height.to_le_bytes();
    let ts = child.timestamp.to_le_bytes();
    let previous_mix = if parent.height == 0 {
        &parent.id[..]
    } else {
        parent.mix
    };
    let expected_nonce = [
        &13u32.to_be_bytes()[..],
        b"QWID-NONCE-v1",
        &ts,
        &child.header[44..64],
        previous_mix,
        &height,
    ]
    .concat();
    if child.nonce != expected_nonce {
        return Err("lottery nonce");
    }
    let ticket = hash(&[child.nonce]);
    let difficulty = i32::from_le_bytes(child.header[32..36].try_into().unwrap());
    if !passes_lottery(ticket, difficulty, child.has_attestations) {
        return Err("lottery threshold");
    }
    let mix = domain_hash(&[b"QWID-RANDAO-mix-v1", previous_mix, &height, child.reveal]);
    let rand = domain_hash(&[b"QWID-RAND-v1", &mix]);
    if child.mix != mix
        || child.rand as u64 != u64::from_be_bytes(rand[..8].try_into().unwrap()) >> 1
    {
        return Err("RANDAO result");
    }
    // The header stores the state after the parent. Never expose it as a post-execution root.
    Ok([
        DOMAIN,
        &[flag],
        &parent.id,
        &child.id,
        &height,
        &ts,
        &child.header[149..181],
        &ticket,
        &child.header[85..117],
        &hash(&[parent_wire]),
        &hash(&[child_wire]),
        tag,
        &hash(&[key]),
    ]
    .concat())
}
