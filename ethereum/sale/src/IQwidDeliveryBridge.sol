// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

/// @notice Read the result of a QWID delivery settlement already established on Ethereum.
/// The bridge binds the Ethereum chain, sale address and order to a dedicated
/// QWID sending account, network and signed transaction nonce. `settleDeadline`
/// is the latest Ethereum-time second (exclusive) at which the delivery may have
/// been credited on QWID; `earliestDelivery` the earliest at which it may have
/// been included.
interface IQwidDeliveryBridge {
    function isSettled(
        address sale,
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery,
        uint64 settleDeadline
    ) external view returns (bool);
}
