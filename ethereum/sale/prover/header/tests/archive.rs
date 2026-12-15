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
#[ignore = "fixture of protocol 3F-2: regenerate tests/data from the owner's genesis signed for protocol 3G-1 (export)"]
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

#[test]
#[ignore = "fixture of protocol 3F-2: regenerate tests/data from the owner's genesis signed for protocol 3G-1 (export)"]
fn signed_genesis_matches_node_archive() {
    let witness = include_bytes!("data/signed-genesis.witness");
    let expected = include_bytes!("data/signed-genesis.journal");
    assert_eq!(verify(witness).unwrap(), expected);
    let config_len = u32::from_be_bytes(witness[1..5].try_into().unwrap()) as usize;
    let block = 9 + config_len;
    let mut signature = block + 181;
    for _ in 0..3 {
        signature +=
            4 + u32::from_be_bytes(witness[signature..signature + 4].try_into().unwrap()) as usize;
    }
    for i in [block + 149, signature + 4, signature + 5, witness.len() - 1] {
        let mut changed = witness.to_vec();
        changed[i] ^= 1;
        assert!(verify(&changed).is_err());
    }
    let mut trailing = witness.to_vec();
    trailing.push(0);
    assert!(verify(&trailing).is_err());
}

#[test]
#[ignore = "fixture of protocol 3F-2: regenerate tests/data from the owner's genesis signed for protocol 3G-1 (export)"]
fn executed_genesis_matches_ethereum_journal_from_go_node() {
    let mut witness = include_bytes!("data/signed-genesis.witness").to_vec();
    witness[0] = b'K';
    assert_eq!(
        verify(&witness).unwrap(),
        include_bytes!("data/executed-genesis.journal")
    );
    // A changed but syntactically valid configuration cannot certify that checkpoint.
    let date = witness
        .windows(10)
        .position(|w| w == b"1796797351")
        .unwrap();
    witness[date + 9] = b'2';
    assert!(verify(&witness).is_err());
}

#[test]
#[ignore = "fixture of protocol 3F-2: regenerate tests/data from the owner's genesis signed for protocol 3G-1 (export)"]
fn live_genesis_matches_node_checkpoint() {
    assert_eq!(
        verify(include_bytes!("data/live-genesis.witness")).unwrap(),
        include_bytes!("data/live-genesis.journal")
    );
}
