// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

/// @notice Read the result of a QWID delivery proof already verified on Ethereum.
/// The bridge binds the Ethereum chain, sale address and order to a dedicated
/// QWID sending account, network and signed transaction nonce.
interface IQwidDeliveryBridge {
    function isSettled(
        address sale,
        uint256 id,
        bytes32 txHash,
        bytes20 recipient,
        uint64 amount,
        uint64 earliestDelivery
    ) external view returns (bool);
}
