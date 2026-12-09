#![no_std]
use blake2::{digest::consts::U32, Blake2b, Digest};

// One QWID lottery ticket for each of the 128 candidate delegated accounts.
// The known parent mix, height and timestamp are identical in both guests.
pub fn tickets() -> [u8; 34] {
    let mut best = ([255; 16], u16::MAX);
    let mut output = [0; 34];
    for id in 1..=128u16 {
        let mut h = Blake2b::<U32>::new();
        h.update(13u32.to_be_bytes());
        h.update(b"QWID-NONCE-v1");
        h.update(1_730_000_000i64.to_le_bytes());
        h.update(id.to_be_bytes());
        h.update([0; 18]);
        h.update([0x42; 32]);
        h.update(10_001i64.to_le_bytes());
        let ticket = h.finalize();
        let value = core::array::from_fn(|i| ticket[i] & ticket[i + 16]);
        if (value, id) < best {
            best = (value, id);
            output[..2].copy_from_slice(&id.to_be_bytes());
            output[2..].copy_from_slice(&ticket);
        }
    }
    output
}
