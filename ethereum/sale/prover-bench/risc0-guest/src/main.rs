#![no_main]
risc0_zkvm::guest::entry!(main);

pub fn main() {
    risc0_zkvm::guest::env::commit_slice(&qwid_lottery::tickets());
}
