use risc0_zkvm::{default_prover, ExecutorEnv, ProverOpts};
use std::time::Instant;
include!(concat!(env!("OUT_DIR"), "/methods.rs"));

fn main() {
    assert!(std::env::var_os("RISC0_DEV_MODE").is_none());
    let env = ExecutorEnv::builder().build().unwrap();
    let start = Instant::now();
    let opts = match std::env::args().nth(2).as_deref() {
        None => ProverOpts::default(),
        Some("groth16") => ProverOpts::groth16(),
        Some(other) => panic!("unknown proof type {other}"),
    };
    let result = default_prover()
        .prove_with_opts(env, QWID_RISC0_GUEST_ELF, &opts)
        .unwrap();
    let prove = start.elapsed();
    let start = Instant::now();
    result.receipt.verify(QWID_RISC0_GUEST_ID).unwrap();
    let verify = start.elapsed();
    assert_eq!(
        result.receipt.journal.bytes.as_slice(),
        include_bytes!("../../expected.bin")
    );
    let bytes = bincode::serialize(&result.receipt).unwrap();
    println!(
        "cycles={} prove={:?} verify={:?} bytes={}",
        result.stats.user_cycles,
        prove,
        verify,
        bytes.len()
    );
    std::fs::write(std::env::args().nth(1).expect("receipt path"), bytes).unwrap();
}
