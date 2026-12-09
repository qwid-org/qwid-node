// SPDX-License-Identifier: Apache-2.0
pragma solidity ^0.8.24;

import {ControlID} from "risc0/groth16/ControlID.sol";
import {RiscZeroGroth16Verifier} from "risc0/groth16/RiscZeroGroth16Verifier.sol";
import {QwidLightClient} from "qwid-sale/QwidLightClient.sol";
import {QwidValidityVerifier} from "qwid-sale/QwidValidityVerifier.sol";

interface GenesisVm {
    function envBytes32(string calldata name) external view returns (bytes32);
    function envBytes(string calldata name) external view returns (bytes memory);
    function envUint(string calldata name) external view returns (uint256);
    function warp(uint256 time) external;
    function expectRevert(bytes4 selector) external;
}

contract GenesisTest {
    GenesisVm constant vm = GenesisVm(address(uint160(uint256(keccak256("hevm cheat code")))));

    function testExecutedGenesis() external {
        QwidLightClient.Header memory h = QwidLightClient.Header(
            vm.envBytes32("QWID_GENESIS_HASH"), vm.envBytes32("QWID_GENESIS_STATE"),
            vm.envBytes32("QWID_GENESIS_CONTEXT"), bytes32(0), uint64(vm.envUint("QWID_GENESIS_TIME"))
        );
        bytes32 tag = vm.envBytes32("QWID_GENESIS_TAG");
        bytes32 image = vm.envBytes32("QWID_BENCH_PROGRAM");
        bytes memory seal = vm.envBytes("QWID_BENCH_SEAL");
        vm.warp(h.timestamp);
        address target = address(new RiscZeroGroth16Verifier(ControlID.CONTROL_ROOT, ControlID.BN254_CONTROL_ID));
        QwidValidityVerifier adapter = new QwidValidityVerifier(QwidValidityVerifier.System.RiscZero, target, target.codehash);
        QwidLightClient client = new QwidLightClient(adapter, QwidLightClient.Programs(image,"block","batch","settlement"), tag, h, 600, 60, seal);
        require(client.genesis() == h.hash && client.tip() == h.hash && client.contextRoot(h.hash) == h.context);

        h.state ^= bytes32(uint256(1));
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        new QwidLightClient(adapter, QwidLightClient.Programs(image,"block","batch","settlement"), tag, h, 600, 60, seal);
    }
}
