"""Verify the archived Groth16 vectors with the versioned local Solidity verifier."""
import json
import os
from pathlib import Path
import subprocess

here = Path(__file__).resolve().parent
vectors = json.loads((here / "vectors.json").read_text())
root = Path(os.environ.get("QWID_BENCH_EVM", here.parents[1] / "prover-bench/evm"))
for vector in vectors:
    journal = b"".join((here / name).read_bytes() for name in vector["journal_parts"])
    env = dict(os.environ, QWID_BENCH_PROGRAM=vector["image_id"],
               QWID_BENCH_SEAL="0x" + (here / vector["seal"]).read_bytes().hex(),
               QWID_BENCH_PUBLIC="0x" + journal.hex())
    test = "testRiscZero"
    if "checkpoint" in vector:
        checkpoint = json.loads((here / vector["checkpoint"]).read_text())
        env.update(QWID_GENESIS_HASH=checkpoint["hash"], QWID_GENESIS_STATE=checkpoint["state"],
                   QWID_GENESIS_CONTEXT=checkpoint["context"], QWID_GENESIS_TIME=str(checkpoint["timestamp"]),
                   QWID_GENESIS_TAG=vector["chain_tag"])
        test = "testExecutedGenesis"
    subprocess.run(["forge", "test", "--root", str(root), "--offline", "--use",
                    os.environ.get("SOLC", "/usr/bin/solc"), "--match-test", test, "-vv"],
                   env=env, check=True)
