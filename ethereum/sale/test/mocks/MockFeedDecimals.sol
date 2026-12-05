// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

/// A feed reporting an arbitrary number of decimals (the constructor must refuse anything but 8).
contract MockFeedDecimals {
    uint8 public immutable decimals;

    constructor(uint8 decimals_) {
        decimals = decimals_;
    }

    function latestRoundData() external view returns (uint80, int256, uint256, uint256, uint80) {
        return (1, int256(3000 * 10 ** uint256(decimals)), block.timestamp, block.timestamp, 1);
    }
}
