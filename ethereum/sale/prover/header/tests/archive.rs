use qwid_block_envelope::verify;
const WITNESS: &[u8] = include_bytes!("data/block13.witness");
const EXPECTED: &[u8] = include_bytes!("data/block13.journal");
#[test]
fn node_archive_matches_go() {
    assert_eq!(verify(WITNESS).unwrap(), EXPECTED);
}
#[test]
fn signed_fields_and_witness_are_bound() {
    let mut changed = WITNESS.to_vec();
    let parent_len = u32::from_be_bytes(changed[1..5].try_into().unwrap()) as usize;
    let child_start = 1 + 4 + parent_len + 4;
    let mut field = child_start + 181;
    for _ in 0..3 {
        let n = u32::from_be_bytes(changed[field..field + 4].try_into().unwrap());
        field += 4 + n as usize;
    }
    changed[field + 5] ^= 1;
    assert!(verify(&changed).is_err());
    let child_len =
        u32::from_be_bytes(WITNESS[child_start - 4..child_start].try_into().unwrap()) as usize;
    for index in [
        0,
        child_start,
        child_start + 149,
        child_start + child_len - 1,
        child_start + child_len,
        WITNESS.len() - 1,
    ] {
        let mut changed = WITNESS.to_vec();
        changed[index] ^= 1;
        assert!(verify(&changed).is_err(), "byte {index}");
    }
    assert!(verify(&WITNESS[..WITNESS.len() - 1]).is_err());
}

#[test]
fn initial_context_matches_go() {
    let input = include_bytes!("data/genesis.witness");
    let expected = include_bytes!("data/genesis.journal");
    assert_eq!(verify(input).unwrap(), expected);
    let mut changed = input.to_vec();
    let index = changed
        .windows(11)
        .position(|w| w == b"\"chain_id\":")
        .unwrap()
        + 11;
    changed[index] = if changed[index] == b'1' { b'2' } else { b'1' };
    assert_ne!(verify(&changed).unwrap(), expected);
}
