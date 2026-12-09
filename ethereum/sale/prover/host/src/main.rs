use risc0_zkvm::{default_prover, sha::Digest, ExecutorEnv, ProverOpts};
use std::{error::Error, fs, io, io::Read};
include!(concat!(env!("OUT_DIR"), "/methods.rs"));
fn main() -> Result<(), Box<dyn Error>> {
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    if args.len() != 2 {
        return Err("usage: qwid-envelope-host WITNESS RECEIPT".into());
    }
    if std::env::var_os("RISC0_DEV_MODE").is_some() {
        return Err("disable RISC0_DEV_MODE".into());
    }
    let mut witness = Vec::new();
    fs::File::open(&args[0])?
        .take((qwid_block_envelope::MAX_INPUT + 1) as u64)
        .read_to_end(&mut witness)?;
    let (expected, elf, image_id) = if witness.first() == Some(&b'B') {
        (
            qwid_envelope_batch::verify_batch(&witness),
            QWID_BATCH_GUEST_ELF,
            QWID_BATCH_GUEST_ID,
        )
    } else {
        (
            qwid_block_envelope::verify(&witness),
            QWID_ENVELOPE_GUEST_ELF,
            QWID_ENVELOPE_GUEST_ID,
        )
    };
    let expected = expected.map_err(io::Error::other)?;
    let env = ExecutorEnv::builder()
        .write_slice(&(witness.len() as u32).to_be_bytes())
        .write_slice(&witness)
        .build()?;
    let proof = default_prover().prove_with_opts(env, elf, &ProverOpts::groth16())?;
    proof.receipt.verify(image_id)?;
    if proof.receipt.journal.bytes != expected {
        return Err("journal mismatch".into());
    }
    let inner = proof.receipt.inner.groth16()?;
    let mut seal = inner.verifier_parameters.as_bytes()[..4].to_vec();
    seal.extend_from_slice(&inner.seal);
    let sidecar = |suffix: &str| {
        let mut path = args[1].clone();
        path.push(suffix);
        path
    };
    fs::write(sidecar(".seal"), seal)?;
    fs::write(sidecar(".journal"), expected)?;
    fs::write(&args[1], bincode::serialize(&proof.receipt)?)?;
    println!("program=0x{}", Digest::from(image_id));
    Ok(())
}
