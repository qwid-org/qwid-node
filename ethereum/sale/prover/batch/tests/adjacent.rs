use qwid_envelope_batch::verify_batch;
const W12: &[u8] = include_bytes!("../../header/tests/data/block12.witness");
const W13: &[u8] = include_bytes!("../../header/tests/data/block13.witness");
fn pack(items: &[&[u8]]) -> Vec<u8> {
    let mut b = vec![b'B', items.len() as u8];
    for v in items {
        b.extend_from_slice(&(v.len() as u32).to_be_bytes());
        b.extend_from_slice(v);
    }
    b
}
#[test]
fn each_go_checkpoint_is_preserved() {
    let j = verify_batch(&pack(&[W12, W13])).unwrap();
    let expected = [
        &b"QWID/block-envelope-batch/v1"[..],
        &[2],
        include_bytes!("../../header/tests/data/block12.journal"),
        include_bytes!("../../header/tests/data/block13.journal"),
    ]
    .concat();
    assert_eq!(j, expected);
}
#[test]
fn wrong_order_duplicate_or_trailing_data_is_rejected() {
    for entries in [vec![W13, W12], vec![W13, W13], vec![]] {
        assert!(verify_batch(&pack(&entries)).is_err())
    }
    let mut b = pack(&[W12, W13]);
    b.push(0);
    assert!(verify_batch(&b).is_err());
}
