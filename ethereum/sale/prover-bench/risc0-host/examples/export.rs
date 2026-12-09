use risc0_zkvm::{sha::Digest, Receipt};
include!(concat!(env!("OUT_DIR"), "/methods.rs"));

fn main() {
    assert!(std::env::var_os("RISC0_DEV_MODE").is_none());
    let path = std::env::args().nth(1).expect("Groth16 receipt path");
    let receipt: Receipt = bincode::deserialize(&std::fs::read(&path).unwrap()).unwrap();
    receipt.verify(QWID_RISC0_GUEST_ID).unwrap();
    assert_eq!(
        receipt.journal.bytes.as_slice(),
        include_bytes!("../../expected.bin")
    );
    let proof = receipt.inner.groth16().unwrap();
    let mut seal = proof.verifier_parameters.as_bytes()[..4].to_vec();
    seal.extend_from_slice(&proof.seal);
    std::fs::write(format!("{path}.seal"), seal).unwrap();
    println!("program=0x{}", Digest::from(QWID_RISC0_GUEST_ID));
}
