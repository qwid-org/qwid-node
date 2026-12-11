// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Script} from "forge-std/Script.sol";
import {QwidLightClient} from "../src/QwidLightClient.sol";
import {QwidDeliveryBridge} from "../src/QwidDeliveryBridge.sol";

/// Broadcast a permissionless update prepared by the campaign prover.
contract Relay is Script {
    function header() external {
        QwidLightClient client = QwidLightClient(vm.envAddress("QWID_CLIENT"));
        (bytes32 parent, QwidLightClient.Header memory h, bytes memory proof) =
            abi.decode(vm.envBytes("HEADER_UPDATE"), (bytes32, QwidLightClient.Header, bytes));
        vm.startBroadcast();
        client.submitHeader(parent, h, proof);
        vm.stopBroadcast();
    }

    function batch() external {
        QwidLightClient client = QwidLightClient(vm.envAddress("QWID_CLIENT"));
        (bytes32 parent, QwidLightClient.Header[] memory headers, bytes memory proof) =
            abi.decode(vm.envBytes("BATCH_UPDATE"), (bytes32, QwidLightClient.Header[], bytes));
        vm.startBroadcast();
        client.submitBatch(parent, headers, proof);
        vm.stopBroadcast();
    }

    function delivery() external {
        QwidDeliveryBridge bridge = QwidDeliveryBridge(vm.envAddress("QWID_BRIDGE"));
        (
            uint256 id,
            bytes32 txHash,
            bytes20 recipient,
            uint64 amount,
            uint64 earliest,
            uint64 deadline,
            bytes32 anchor,
            bytes memory proof
        ) = abi.decode(
            vm.envBytes("DELIVERY_RECEIPT"), (uint256, bytes32, bytes20, uint64, uint64, uint64, bytes32, bytes)
        );
        vm.startBroadcast();
        bridge.submit(id, txHash, recipient, amount, earliest, deadline, anchor, proof);
        vm.stopBroadcast();
    }
}
