// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {IQwidLightClient, QwidDeliveryBridge} from "../src/QwidDeliveryBridge.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";
import {MockDeliveryBridge} from "./mocks/MockDeliveryBridge.sol";

contract FixtureClient is IQwidLightClient {
    bytes32 public statement;
    bytes32 public anchor;

    function set(bytes32 s, bytes32 a) external {
        statement = s;
        anchor = a;
    }

    function confirmedAnchor(bytes32 a, uint32 k) external view returns (bool) {
        return a == anchor && k == 120;
    }

    function verifySettlement(bytes32 a, bytes32 s, bytes calldata proof) external view returns (bool) {
        return a == anchor && s == statement && keccak256(proof) == keccak256("fixture");
    }
}

contract QwidSaleCampaignTest is Test {
    QwidSale sale;
    MockFeed usdcPrice;
    MockFeed ethPrice;
    MockUSDC usdc;
    address buyer = address(42);
    bytes20 recipient = bytes20(uint160(123));
    uint64 constant START = 5000;
    uint64 constant END = 6000;

    function setUp() public {
        vm.warp(START);
        usdcPrice = new MockFeed(98e6);
        ethPrice = new MockFeed(2000e8);
        usdc = new MockUSDC();
        sale = new QwidSale(
            address(this),
            address(this),
            address(123),
            IERC20(address(usdc)),
            AggregatorV3Interface(address(ethPrice)),
            AggregatorV3Interface(address(usdcPrice)),
            1e8,
            START,
            END,
            new MockDeliveryBridge(), address(0), 0
        );
        sale.setRemainingQwd(1_000_000e8);
        sale.setLimits(1, 500_000e8);
        vm.deal(buyer, 2 ether);
        usdc.mint(buyer, 10e6);
        vm.prank(buyer);
        usdc.approve(address(sale), 10e6);
    }

    function testCombinedHardCapAndExactOriginalRefund() public {
        vm.prank(buyer);
        uint256 id = sale.buyWithUSDC(recipient, 10e6, 0, "");
        vm.prank(buyer);
        sale.buyWithETH{value: 1 ether}(recipient, 0, "");
        uint256 booked = 2000e8 + 980000000;
        assertEq(sale.totalRaisedUsd(), booked);
        assertEq(sale.reservedQwd(), booked);
        uint256 cap = sale.hardCapUsd();
        sale.recordExternalSale(bytes32("invoice"), cap - booked);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.CapExceeded.selector, cap + 1, cap));
        sale.recordExternalSale(bytes32("extra"), 1);
        usdcPrice.set(123e6, block.timestamp);
        sale.pause();
        vm.prank(buyer);
        sale.cancelPurchase(id);
        assertEq(usdc.balanceOf(buyer), 10e6);
        assertEq(sale.totalRaisedUsd(), cap - 980000000);
        assertEq(sale.reservedQwd(), 2000e8);
        sale.recordExternalRefund(bytes32("invoice"));
        assertEq(sale.totalRaisedUsd(), 2000e8);
        vm.expectRevert(QwidSale.InvalidExternalSale.selector);
        sale.recordExternalRefund(bytes32("invoice"));
        vm.expectRevert(QwidSale.InvalidExternalSale.selector);
        sale.recordExternalSale(bytes32("invoice"), 1);
    }

    function testCampaignDatesAndLateRefund() public {
        vm.warp(START - 1);
        vm.expectRevert(QwidSale.CampaignClosed.selector);
        sale.recordExternalSale(bytes32("early"), 1);
        vm.warp(END - 1);
        vm.prank(buyer);
        uint256 id = sale.buyWithETH{value: 1 ether}(recipient, 0, "");
        vm.warp(END);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.CampaignClosed.selector);
        sale.buyWithETH{value: 1 ether}(recipient, 0, "");
        vm.warp(END - 1 + 14 days - 1);
        vm.expectRevert(QwidSale.TooEarly.selector);
        sale.accept(id);
        vm.warp(END - 1 + 14 days);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.TooLate.selector);
        sale.cancelPurchase(id);
        sale.accept(id);
        vm.expectRevert(QwidSale.DeliveryUnproven.selector);
        sale.confirm(id, bytes32("unproven"));
        // Accepted: the delivery may have settled by day 15 and be proven during the 7-day grace.
        vm.warp(END - 1 + 22 days - 1);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.TooEarly.selector);
        sale.refund(id);
        vm.warp(END - 1 + 22 days);
        sale.pause();
        vm.prank(buyer);
        sale.refund(id);
        assertEq(buyer.balance, 2 ether);
        assertEq(sale.totalRaisedUsd(), 0);
        assertEq(sale.reservedQwd(), 0);
    }

    function testBridgeBindsEveryDeliveryAndRechecksCanonicalAnchor() public {
        FixtureClient client = new FixtureClient();
        QwidDeliveryBridge bridge =
            new QwidDeliveryBridge(client, bytes32("network"), bytes20(uint160(5)), address(sale), 120);
        bytes32 h = bytes32("tx");
        bytes32 a = bytes32("anchor");
        client.set(bridge.statementOf(1, h, recipient, 100, START, START + 1 days), a);
        vm.expectRevert(QwidDeliveryBridge.InvalidDelivery.selector);
        bridge.submit(1, h, recipient, 999, START, START + 1 days, a, "fixture");
        bridge.submit(1, h, recipient, 100, START, START + 1 days, a, "fixture");
        assertTrue(bridge.isSettled(address(sale), 1, h, recipient, 100, START, START + 1 days));
        assertFalse(bridge.isSettled(address(sale), 1, h, recipient, 100, START, START + 2 days));
        assertFalse(bridge.isSettled(address(sale), 2, h, recipient, 100, START, START + 1 days));
        assertFalse(bridge.isSettled(address(1), 1, h, recipient, 100, START, START + 1 days));
        client.set(bytes32(0), bytes32("replacement anchor"));
        assertFalse(bridge.isSettled(address(sale), 1, h, recipient, 100, START, START + 1 days));
    }

    function testReceiptThroughRealBridgeReleasesOnlyThisOrder() public {
        FixtureClient client = new FixtureClient();
        address predicted = vm.computeCreateAddress(address(this), vm.getNonce(address(this)) + 1);
        QwidDeliveryBridge bridge = new QwidDeliveryBridge(
            client, bytes32("network"), bytes20(uint160(5)), predicted, 120
        );
        QwidSale campaign = new QwidSale(
            address(this),
            address(this),
            address(123),
            IERC20(address(usdc)),
            AggregatorV3Interface(address(ethPrice)),
            AggregatorV3Interface(address(usdcPrice)),
            1e8,
            START,
            END,
            bridge, address(0), 0
        );
        assertEq(address(campaign), predicted);
        campaign.setRemainingQwd(10000e8);
        campaign.setLimits(1, 10000e8);
        vm.prank(buyer);
        uint256 id = campaign.buyWithETH{value: 1 ether}(recipient, 0, "");
        vm.warp(START + 14 days);
        campaign.accept(id);
        bytes32 h = bytes32("settled tx");
        bytes32 a = bytes32("verified anchor");
        uint64 earliest = START + 14 days;
        uint64 deadline = START + 15 days;
        client.set(bridge.statementOf(id, h, recipient, 2000e8, earliest, deadline), a);
        vm.prank(address(987));
        bridge.submit(id, h, recipient, 2000e8, earliest, deadline, a, "fixture");
        campaign.confirm(id, h);
        assertEq(address(123).balance, 1 ether);
        assertEq(campaign.totalRaisedUsd(), 2000e8);
        assertEq(campaign.reservedQwd(), 0);
    }
}
