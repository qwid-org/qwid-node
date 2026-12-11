// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Script, console} from "forge-std/Script.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {SafeCast} from "@openzeppelin/contracts/utils/math/SafeCast.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {IQwidDeliveryBridge} from "../src/IQwidDeliveryBridge.sol";
import {QwidSale} from "../src/QwidSale.sol";

/// Sepolia checkout and refund fixture. No order can authorize a treasury payment.
contract SepoliaCheckoutBridge is IQwidDeliveryBridge {
    address public immutable saleContract;

    constructor(address sale) {
        require(block.chainid == 11155111, "Sepolia only");
        saleContract = sale;
    }

    function isSettled(address, uint256, bytes32, bytes20, uint64, uint64, uint64) external pure returns (bool) {
        return false;
    }
}

contract DeploySepoliaCheckout is Script {
    using SafeCast for uint256;

    function run() external returns (QwidSale sale) {
        require(block.chainid == 11155111, "Sepolia only");
        address deployer = vm.envAddress("DEPLOYER");
        address expected = vm.computeCreateAddress(deployer, uint256(vm.getNonce(deployer)) + 1);
        vm.startBroadcast(deployer);
        SepoliaCheckoutBridge bridge = new SepoliaCheckoutBridge(expected);
        sale = new QwidSale(
            vm.envAddress("OWNER"), vm.envAddress("CONFIRMER"), vm.envAddress("TREASURY"),
            IERC20(vm.envAddress("USDC")), AggregatorV3Interface(vm.envAddress("ETH_USD_FEED")),
            AggregatorV3Interface(vm.envAddress("USDC_USD_FEED")), vm.envUint("PRICE_USD"),
            // Fixed start and end across simulation and actual inclusion.
            vm.envUint("CAMPAIGN_START").toUint64(), vm.envUint("CAMPAIGN_END").toUint64(),
            bridge, vm.envAddress("VOUCHER_SIGNER"), vm.envOr("BUYER_CAP_USD", uint256(1000e8))
        );
        if (deployer == sale.owner()) {
            sale.setLimits(1e8, 10e8);
            sale.setMaxFeedAge(25 hours);
            sale.setRemainingQwd(1000e8);
        }
        vm.stopBroadcast();
        require(address(sale) == bridge.saleContract(), "sale nonce mismatch");
        console.log("Sepolia checkout bridge", address(bridge));
        console.log("QwidSale", address(sale));
    }
}
