// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IQwidDeliveryBridge} from "../../src/IQwidDeliveryBridge.sol";

/// Local tests supply individual receipts. Never deploy this as the production bridge.
contract MockDeliveryBridge is IQwidDeliveryBridge {
    address public saleContract;
    bytes32 public qwidChainTag;
    bytes20 public deliveryAccount;

    function configure(address sale, bytes32 tag, bytes20 account) external {
        saleContract = sale;
        qwidChainTag = tag;
        deliveryAccount = account;
    }
    mapping(bytes32 => bool) private receipts;

    function record(
        address sale,
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery,
        uint64 settleDeadline
    ) external {
        receipts[keccak256(abi.encode(sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline))] = true;
    }

    function isSettled(
        address sale,
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery,
        uint64 settleDeadline
    ) external view returns (bool) {
        return receipts[keccak256(abi.encode(sale, id, txHash, recipient, amount, earliestDelivery, settleDeadline))];
    }
}
