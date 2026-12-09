#![no_main]
use risc0_zkvm::guest::env;
risc0_zkvm::guest::entry!(main);
fn main() {
    let mut len = [0u8; 4];
    env::read_slice(&mut len);
    let n = u32::from_be_bytes(len) as usize;
    assert!(n <= qwid_block_envelope::MAX_INPUT);
    let mut witness = vec![0; n];
    env::read_slice(&mut witness);
    env::commit_slice(&qwid_envelope_batch::verify_batch(&witness).unwrap());
}
