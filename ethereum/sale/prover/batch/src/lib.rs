//! One proof for contiguous block envelopes. Keep intermediate results for anchors.
const ENVELOPE: &[u8] = b"QWID/block-envelope/v1";
const BATCH: &[u8] = b"QWID/block-envelope-batch/v1";
pub fn verify_batch(raw: &[u8]) -> Result<Vec<u8>, &'static str> {
    if raw.len() > qwid_block_envelope::MAX_INPUT
        || raw.len() < 2
        || raw[0] != b'B'
        || !(1..=32).contains(&raw[1])
    {
        return Err("batch framing");
    }
    let mut remaining = &raw[2..];
    let mut result = BATCH.to_vec();
    result.push(raw[1]);
    let mut previous: Option<Vec<u8>> = None;
    for _ in 0..raw[1] {
        let (size, rest) = remaining.split_at_checked(4).ok_or("batch length")?;
        let (input, rest) = rest
            .split_at_checked(u32::from_be_bytes(size.try_into().unwrap()) as usize)
            .ok_or("short envelope")?;
        remaining = rest;
        if !matches!(input.first(), Some(0 | 1)) {
            return Err("expected a block envelope");
        }
        let journal = qwid_block_envelope::verify(input)?;
        let fields = journal.strip_prefix(ENVELOPE).ok_or("envelope domain")?;
        // flag | parent | child | height | timestamp | SC | ticket | tx root |
        // parent wire hash | child wire hash | ChainTag | signer key hash.
        if fields.len() != 305 {
            return Err("envelope schema");
        }
        if let Some(p) = previous.as_ref() {
            if fields[0] != p[0]
                || fields[1..33] != p[33..65]
                || fields[177..209] != p[209..241]
                || fields[241..273] != p[241..273]
            {
                return Err("batch discontinuity");
            }
            let height = |f: &[u8]| i64::from_le_bytes(f[65..73].try_into().unwrap());
            if height(p).checked_add(1) != Some(height(fields)) {
                return Err("batch height");
            }
        }
        previous = Some(fields.to_vec());
        result.extend_from_slice(&journal);
    }
    if !remaining.is_empty() {
        return Err("trailing batch data");
    }
    Ok(result)
}
