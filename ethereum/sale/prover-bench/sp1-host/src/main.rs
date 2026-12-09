use sp1_sdk::{prelude::*, ProverClient};
use std::time::Instant;

#[tokio::main]
async fn main() {
    let elf = Elf::from(std::fs::read(std::env::args().nth(1).expect("ELF path")).unwrap());
    let client = ProverClient::builder().cpu().build().await;
    let (_, report) = client.execute(elf.clone(), SP1Stdin::new()).await.unwrap();
    let pk = client.setup(elf).await.unwrap();
    let start = Instant::now();
    let builder = client.prove(&pk, SP1Stdin::new());
    let proof = match std::env::args().nth(3).as_deref() {
        None => builder.core().await,
        Some("groth16") => builder.groth16().await,
        Some(other) => panic!("unknown proof type {other}"),
    }
    .unwrap();
    let prove = start.elapsed();
    let start = Instant::now();
    client.verify(&proof, pk.verifying_key(), None).unwrap();
    let verify = start.elapsed();
    assert_eq!(
        proof.public_values.as_slice(),
        include_bytes!("../../expected.bin")
    );
    let path = std::env::args().nth(2).expect("proof path");
    proof.save(&path).unwrap();
    if matches!(std::env::args().nth(3).as_deref(), Some("groth16")) {
        std::fs::write(format!("{path}.seal"), proof.bytes()).unwrap();
        println!("program={}", pk.verifying_key().bytes32());
    }
    println!(
        "cycles={} prove={:?} verify={:?} bytes={}",
        report.total_instruction_count(),
        prove,
        verify,
        std::fs::metadata(path).unwrap().len()
    );
}
