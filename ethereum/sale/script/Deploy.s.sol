// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Script, console} from "forge-std/Script.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {QwidValidityVerifier} from "../src/QwidValidityVerifier.sol";
import {QwidLightClient} from "../src/QwidLightClient.sol";
import {QwidDeliveryBridge} from "../src/QwidDeliveryBridge.sol";
import {IQwidDeliveryBridge} from "../src/IQwidDeliveryBridge.sol";
import {MockDeliveryBridge} from "../test/mocks/MockDeliveryBridge.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockFeed} from "../test/mocks/MockFeed.sol";
import {MockUSDC} from "../test/mocks/MockUSDC.sol";

/// Deploys QwidSale from environment variables. Limits and remainingQwd are NOT set:
/// the sale stays closed until the owner (the Safe) configures it.
///   OWNER, CONFIRMER, TREASURY, USDC, ETH_USD_FEED, PRICE_USD (8 decimals)
contract Deploy is Script {
    function _date(string memory key) internal view returns (uint64) {
        uint256 n = vm.envUint(key);
        require(n <= type(uint64).max);
        return uint64(n);
    }

    function run() external returns (QwidSale sale) {
        address owner = vm.envAddress("OWNER");
        address confirmer = vm.envAddress("CONFIRMER");
        address treasury = vm.envAddress("TREASURY");
        address usdc = vm.envAddress("USDC");
        address feed = vm.envAddress("ETH_USD_FEED");
        uint256 price = vm.envUint("PRICE_USD");

        address signer = vm.envAddress("VOUCHER_SIGNER");
        require(signer != address(0), "campaign signer required");
        QwidDeliveryBridge bridge = QwidDeliveryBridge(vm.envAddress("QWID_BRIDGE"));
        require(address(bridge).code.length > 0 && address(bridge).codehash == vm.envBytes32("BRIDGE_CODEHASH"), "bridge code");
        address client = address(bridge.client());
        require(client.code.length > 0 && client.codehash == vm.envBytes32("CLIENT_CODEHASH"), "client code");
        QwidLightClient lc = QwidLightClient(client);
        address verifier = address(lc.verifier());
        require(verifier.code.length > 0 && verifier.codehash == vm.envBytes32("VERIFIER_CODEHASH"), "verifier code");
        require(QwidValidityVerifier(verifier).system() == QwidValidityVerifier.System.RiscZero, "campaign proof system");
        require(lc.contextRoot(lc.genesis()) == vm.envBytes32("QWID_GENESIS_CONTEXT"), "genesis context");
        address backend = QwidValidityVerifier(verifier).implementation();
        require(backend.code.length > 0 && backend.codehash == vm.envBytes32("PROOF_BACKEND_CODEHASH"), "proof backend");
        require(lc.program() == vm.envBytes32("QWID_PROGRAM") && lc.genesis() == vm.envBytes32("QWID_GENESIS"), "consensus program");
        require(lc.qwidChainTag() == bridge.qwidChainTag(), "client network");
        require(bridge.confirmations() == vm.envUint("QWID_CONFIRMATIONS"), "confirmation depth");
        require(bridge.qwidChainTag() == vm.envBytes32("QWID_CHAIN_TAG"), "chain tag");
        require(bridge.deliveryAccount() == bytes20(vm.envAddress("QWID_HOT_ACCOUNT")), "hot account");
        vm.startBroadcast();
        sale = new QwidSale(
            owner,
            confirmer,
            treasury,
            IERC20(usdc),
            AggregatorV3Interface(feed),
            AggregatorV3Interface(vm.envAddress("USDC_USD_FEED")),
            price,
            _date("CAMPAIGN_START"),
            _date("CAMPAIGN_END"),
            bridge, signer
        );
        vm.stopBroadcast();

        require(
            QwidDeliveryBridge(address(sale.deliveryBridge())).saleContract() == address(sale), "wrong sale in bridge"
        );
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
        require(block.chainid == 31337, "local chain only");
        uint256 price = vm.envOr("PRICE_USD", uint256(1e7));

        vm.startBroadcast();
        feed = new MockFeed(2000e8);
        usdc = new MockUSDC();
        sale = new QwidSale(
            owner,
            confirmer,
            treasury,
            IERC20(address(usdc)),
            AggregatorV3Interface(address(feed)),
            AggregatorV3Interface(address(new MockFeed(1e8))),
            price,
            uint64(block.timestamp),
            uint64(block.timestamp + 365 days),
            new MockDeliveryBridge(), address(0)
        );
        MockDeliveryBridge(address(sale.deliveryBridge()))
            .configure(address(sale), vm.envBytes32("QWID_CHAIN_TAG"), bytes20(vm.envAddress("QWID_HOT_ACCOUNT")));
        vm.stopBroadcast();

        console.log("MockFeed", address(feed));
        console.log("MockUSDC", address(usdc));
        console.log("QwidSale", address(sale));
    }
}
