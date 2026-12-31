import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { HardhatPluginError } from "hardhat/plugins";

// The chain runs the Merge instruction set: code for a later EVM can hold
// opcodes it does not know, and its deployment would fail and cost its fee.
const SUPPORTED = ["homestead", "tangerineWhistle", "spuriousDragon", "byzantium", "constantinople",
  "petersburg", "istanbul", "berlin", "london", "paris"];

export function refusal(artifact, evmVersion) {
  if (!/^0x([0-9a-f]{2})+$/i.test(artifact.bytecode)) {
    return `${artifact.contractName} has no code to deploy: it is abstract, an interface, or needs a linked library`;
  }
  if (!SUPPORTED.includes(evmVersion)) {
    return `it was compiled for the EVM version "${evmVersion}", which QWID does not run. ` +
      'Set solidity.settings.evmVersion to "paris" in hardhat.config and compile again';
  }
}

export default async function ({ contract, args, qwid }, hre) {
  await hre.tasks.getTask("build").run({ quiet: true });
  const artifact = await hre.artifacts.readArtifact(contract);
  const id = await hre.artifacts.getBuildInfoId(contract);
  const info = JSON.parse(readFileSync(await hre.artifacts.getBuildInfoPath(id), "utf8"));
  const why = refusal(artifact, info.input.settings.evmVersion);
  if (why) throw new HardhatPluginError("hardhat-qwid", why);

  const dir = mkdtempSync(join(tmpdir(), "hardhat-qwid-"));
  try {
    writeFileSync(join(dir, "code.bin"), artifact.bytecode);
    writeFileSync(join(dir, "code.abi"), JSON.stringify(artifact.abi));
    const [command, ...flags] = qwid.split(/\s+/).filter(Boolean);
    // No shell: an argument is never read as a command. "--" ends qwid's flags.
    const run = spawnSync(command, ["deploy", ...flags, "-bin", join(dir, "code.bin"), "-abi", join(dir, "code.abi"), "--", ...args],
      { stdio: "inherit" });
    if (run.error) throw new HardhatPluginError("hardhat-qwid", `cannot run ${command}: ${run.error.message}`);
    // Killed by a signal: it may have sent the deployment already.
    process.exitCode = run.status ?? 3;
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}
