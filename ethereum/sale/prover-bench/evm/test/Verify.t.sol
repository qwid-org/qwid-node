// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {ControlID} from "risc0/groth16/ControlID.sol";
import {RiscZeroGroth16Verifier} from "risc0/groth16/RiscZeroGroth16Verifier.sol";
import {SP1Verifier} from "sp1/v6.1.0/SP1VerifierGroth16.sol";

interface Vm {
    function envBytes32(string calldata name) external view returns (bytes32);
    function envBytes(string calldata name) external view returns (bytes memory);
    function expectRevert() external;
}

contract VerifyTest {
    Vm constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));
    event log_named_uint(string name, uint256 value);

    function testRiscZero() external {
        RiscZeroGroth16Verifier verifier =
            new RiscZeroGroth16Verifier(ControlID.CONTROL_ROOT, ControlID.BN254_CONTROL_ID);
        bytes32 id = vm.envBytes32("QWID_BENCH_PROGRAM");
        bytes memory seal = vm.envBytes("QWID_BENCH_SEAL");
        bytes32 journalDigest = sha256(vm.envBytes("QWID_BENCH_PUBLIC"));
        uint256 beforeCall = gasleft();
        verifier.verify(seal, id, journalDigest);
        uint256 used = beforeCall - gasleft();
        emit log_named_uint("verify gas", used);
        vm.expectRevert();
        verifier.verify(seal, id, journalDigest ^ bytes32(uint256(1)));
    }

    function testSP1() external {
        SP1Verifier verifier = new SP1Verifier();
        bytes32 id = vm.envBytes32("QWID_BENCH_PROGRAM");
        bytes memory seal = vm.envBytes("QWID_BENCH_SEAL");
        bytes memory publicValues = vm.envBytes("QWID_BENCH_PUBLIC");
        uint256 beforeCall = gasleft();
        verifier.verifyProof(id, publicValues, seal);
        uint256 used = beforeCall - gasleft();
        emit log_named_uint("verify gas", used);
        publicValues[0] ^= 0x01;
        vm.expectRevert();
        verifier.verifyProof(id, publicValues, seal);
    }
}
