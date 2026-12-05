// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Script, console} from "forge-std/Script.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockFeed} from "../test/mocks/MockFeed.sol";
import {MockUSDC} from "../test/mocks/MockUSDC.sol";

/// Deploys QwidSale from environment variables. Limits and remainingQwd are NOT set:
/// the sale stays closed until the owner (the Safe) configures it.
///   OWNER, CONFIRMER, TREASURY, USDC, ETH_USD_FEED, PRICE_USD (8 decimals)
contract Deploy is Script {
    function run() external returns (QwidSale sale) {
        address owner = vm.envAddress("OWNER");
        address confirmer = vm.envAddress("CONFIRMER");
        address treasury = vm.envAddress("TREASURY");
        address usdc = vm.envAddress("USDC");
        address feed = vm.envAddress("ETH_USD_FEED");
        uint256 price = vm.envUint("PRICE_USD");

        vm.startBroadcast();
        sale = new QwidSale(owner, confirmer, treasury, IERC20(usdc), AggregatorV3Interface(feed), price);
        vm.stopBroadcast();

        console.log("QwidSale deployed at", address(sale));
    }
}

/// Local anvil only: also deploys MockFeed (ETH/USD 2000, 8 decimals) and MockUSDC.
/// OWNER, CONFIRMER, TREASURY are read from the environment; PRICE_USD defaults to 1e7 (0.10 USD).
contract DeployLocal is Script {
    function run() external returns (QwidSale sale, MockFeed feed, MockUSDC usdc) {
        address owner = vm.envAddress("OWNER");
        address confirmer = vm.envAddress("CONFIRMER");
        address treasury = vm.envAddress("TREASURY");
        uint256 price = vm.envOr("PRICE_USD", uint256(1e7));

        vm.startBroadcast();
        feed = new MockFeed(2000e8);
        usdc = new MockUSDC();
        sale = new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(feed)), price);
        vm.stopBroadcast();

        console.log("MockFeed", address(feed));
        console.log("MockUSDC", address(usdc));
        console.log("QwidSale", address(sale));
    }
}
