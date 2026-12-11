// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IQwidDeliveryBridge} from "./IQwidDeliveryBridge.sol";

/// @notice Disclosed attested settlement (plan 08, owner decision 2026-12-11): a delivery counts once
/// 2 of 3 fixed attesters approved its exact statement. The seller holds at most one key. Each attester
/// approves only a delivery its own QWID node shows credited at least 129 blocks deep, by a block stamped
/// before `settleDeadline`, and included by a block stamped at or after `earliestDelivery`
/// (docs/qwid-delivery-bridge.md, "Attested mode"). No rotation and no administrator: other attesters
/// need a new deployment.
contract QwidAttestedBridge is IQwidDeliveryBridge {
    uint8 public constant THRESHOLD = 2;

    address public immutable attester0;
    address public immutable attester1;
    address public immutable attester2;
    bytes32 public immutable qwidChainTag;
    bytes20 public immutable deliveryAccount;
    address public immutable saleContract;

    /// @notice Distinct attesters that approved a statement.
    mapping(bytes32 => uint8) public approvals;
    mapping(bytes32 => mapping(address => bool)) public approved;
    /// @notice The one statement an attester approved for a QWID transaction.
    mapping(address => mapping(bytes32 => bytes32)) public approvedFor;

    error InvalidBridge();
    error NotAttester();
    error InvalidStatement();
    error AlreadyApproved();
    error TxHashApprovedElsewhere(bytes32 txHash, bytes32 statement);

    event Approved(
        bytes32 indexed statement, address indexed attester, uint256 indexed id, bytes32 txHash, uint8 approvals
    );
    event DeliverySettled(bytes32 indexed statement, uint256 indexed id, bytes32 txHash);

    constructor(address[3] memory attesters, bytes32 tag, bytes20 account, address sale) {
        (address a, address b, address c) = (attesters[0], attesters[1], attesters[2]);
        if (a == address(0) || b == address(0) || c == address(0) || a == b || a == c || b == c) {
            revert InvalidBridge();
        }
        if (tag == 0 || account == 0 || sale == address(0)) revert InvalidBridge();
        (attester0, attester1, attester2) = (a, b, c);
        qwidChainTag = tag;
        deliveryAccount = account;
        saleContract = sale;
    }

    function isAttester(address who) public view returns (bool) {
        return who != address(0) && (who == attester0 || who == attester1 || who == attester2);
    }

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
                "QwidSale/attested/v1",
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

    /// @notice The caller attests that QWID credited this delivery as the statement says.
    function approve(
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery,
        uint64 settleDeadline
    ) external {
        if (!isAttester(msg.sender)) revert NotAttester();
        if (txHash == 0 || recipient == 0 || amount == 0 || earliestDelivery >= settleDeadline) {
            revert InvalidStatement();
        }
        bytes32 s = statementOf(id, txHash, recipient, amount, earliestDelivery, settleDeadline);
        if (approved[s][msg.sender]) revert AlreadyApproved();
        // One delivery settles one order: each attester approves one statement per transaction. The
        // binding is per attester, not global, so a single attester (the seller's, say) cannot block the
        // honest statement by approving a junk one first; and two statements of one transaction can never
        // both reach 2 of 3, since that takes 4 approvals from 3 attesters.
        bytes32 bound = approvedFor[msg.sender][txHash];
        if (bound != 0) revert TxHashApprovedElsewhere(txHash, bound);
        approvedFor[msg.sender][txHash] = s;
        approved[s][msg.sender] = true;
        uint8 n = approvals[s] + 1;
        approvals[s] = n;
        emit Approved(s, msg.sender, id, txHash, n);
        if (n == THRESHOLD) emit DeliverySettled(s, id, txHash);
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
        return sale == saleContract
            && approvals[statementOf(id, txHash, recipient, amount, earliestDelivery, settleDeadline)] >= THRESHOLD;
    }
}
