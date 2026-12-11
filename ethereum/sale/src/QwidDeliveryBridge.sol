// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IQwidDeliveryBridge} from "./IQwidDeliveryBridge.sol";

/// @dev The light client specifies the proof system and the canonical QWID chain.
/// See docs/qwid-delivery-bridge.md for the required validity statement.
interface IQwidLightClient {
    function verifySettlement(bytes32 anchor, bytes32 statement, bytes calldata proof) external view returns (bool);
    function confirmedAnchor(bytes32 anchor, uint32 descendants) external view returns (bool);
}

/// @notice Permissionless publication of proven native QWD settlements on Ethereum.
contract QwidDeliveryBridge is IQwidDeliveryBridge {
    IQwidLightClient public immutable client;
    bytes32 public immutable qwidChainTag;
    bytes20 public immutable deliveryAccount;
    address public immutable saleContract;
    uint32 public immutable confirmations;
    mapping(bytes32 => bytes32) public anchorOf;

    error InvalidDelivery();
    event DeliveryProven(uint256 indexed id, bytes32 indexed txHash, bytes32 anchor);

    constructor(IQwidLightClient client_, bytes32 tag, bytes20 account, address sale, uint32 depth) {
        if (address(client_).code.length == 0 || tag == 0 || account == 0 || sale == address(0) || depth == 0) {
            revert InvalidDelivery();
        }
        client = client_;
        qwidChainTag = tag;
        deliveryAccount = account;
        saleContract = sale;
        confirmations = depth;
    }

    /// @dev The proven statement. The guest must check, on the credited branch of
    /// a final anchor, that the settlement block's timestamp is below
    /// `settleDeadline` and the inclusion block's at or above `earliestDelivery`
    /// (R4-BRIDGE-01 (j), R3-WEB-02): a proof that skips the deadline lets a late
    /// settlement collect a payment the buyer could already have refunded.
    function statementOf(
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery,
        uint64 settleDeadline
    ) public view returns (bytes32) {
        return keccak256(
            abi.encode(
                "QwidSale/settled/v2",
                block.chainid,
                saleContract,
                qwidChainTag,
                deliveryAccount,
                id,
                txHash,
                recipient,
                amount,
                earliestDelivery,
                settleDeadline
            )
        );
    }

    function submit(
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery,
        uint64 settleDeadline,
        bytes32 anchor,
        bytes calldata proof
    ) external {
        bytes32 statement = statementOf(id, txHash, recipient, amount, earliestDelivery, settleDeadline);
        if (
            anchor == 0 || txHash == 0 || !client.confirmedAnchor(anchor, confirmations)
                || !client.verifySettlement(anchor, statement, proof)
        ) revert InvalidDelivery();
        anchorOf[statement] = anchor;
        emit DeliveryProven(id, txHash, anchor);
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
        bytes32 anchor = anchorOf[statementOf(id, txHash, recipient, amount, earliestDelivery, settleDeadline)];
        return sale == saleContract && anchor != 0 && client.confirmedAnchor(anchor, confirmations);
    }
}
