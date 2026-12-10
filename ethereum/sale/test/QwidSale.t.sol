// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {MockDeliveryBridge} from "./mocks/MockDeliveryBridge.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";

contract QwidSaleTest is Test {
    event Purchased(
        uint256 indexed id, address indexed buyer, bytes20 qwid, QwidSale.Asset asset, uint256 amountPaid, uint64 qwdAmount
    );

    QwidSale sale;
    MockFeed feed;
    MockFeed usdFeed = MockFeed(address(0x9901));
    MockDeliveryBridge bridge = MockDeliveryBridge(address(0x9902));
    MockUSDC usdc;

    address owner = address(0xA11CE);
    address confirmer = address(0xC0FFEE);
    address treasury = address(0x7EA5);
    address buyer = address(0xB0B);
    bytes20 qwid = bytes20(uint160(0x1234));

    uint256 constant PRICE = 1e7; // 0.10 USD, 8 decimals

    function setUp() public {
        vm.warp(1_000_000);
        vm.etch(address(usdFeed), type(MockFeed).runtimeCode);
        usdFeed.set(1e8, block.timestamp);
        vm.etch(address(bridge), type(MockDeliveryBridge).runtimeCode);
        feed = new MockFeed(3000e8);
        usdc = new MockUSDC();
        sale = new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(feed)), AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
        vm.startPrank(owner);
        sale.setLimits(10e8, 1_000_000e8);
        sale.setRemainingQwd(10_000_000e8);
        vm.stopPrank();
        vm.deal(buyer, 100 ether);
        usdc.mint(buyer, 1_000_000e6);
    }

    function test_quoteUSDC() public {
        assertEq(sale.quoteUSDC(100e6), 1000e8);
    }

    function test_quoteETH() public {
        assertEq(sale.quoteETH(1 ether), 30000e8);
    }

    function test_buyWithETH_storesPendingAndEmits() public {
        vm.expectEmit(true, true, false, true);
        emit Purchased(1, buyer, qwid, QwidSale.Asset.ETH, 1 ether, 30000e8);
        vm.prank(buyer);
        uint256 id = sale.buyWithETH{value: 1 ether}(qwid, 0, "");
        assertEq(id, 1);
        assertEq(sale.nextId(), 2);
        QwidSale.Purchase memory p = sale.purchases(id);
        assertEq(p.buyer, buyer);
        assertEq(p.qwid, qwid);
        assertEq(uint8(p.asset), uint8(QwidSale.Asset.ETH));
        assertEq(p.amountPaid, 1 ether);
        assertEq(p.qwdAmount, 30000e8);
        assertEq(p.createdAt, uint64(block.timestamp));
        assertEq(uint8(p.status), uint8(QwidSale.Status.Pending));
        assertEq(sale.remainingQwd(), 10_000_000e8 - 30000e8);
        assertEq(address(sale).balance, 1 ether);
    }

    function test_buyWithUSDC_pullsTokens() public {
        vm.startPrank(buyer);
        usdc.approve(address(sale), 100e6);
        uint256 id = sale.buyWithUSDC(qwid, 100e6, 1000e8, "");
        vm.stopPrank();
        assertEq(usdc.balanceOf(address(sale)), 100e6);
        assertEq(usdc.balanceOf(buyer), 1_000_000e6 - 100e6);
        QwidSale.Purchase memory p = sale.purchases(id);
        assertEq(uint8(p.asset), uint8(QwidSale.Asset.USDC));
        assertEq(p.qwdAmount, 1000e8);
        assertEq(uint8(p.status), uint8(QwidSale.Status.Pending));
    }

    function test_revert_staleFeed() public {
        feed.set(3000e8, block.timestamp - 3601);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.StaleFeed.selector);
        sale.buyWithETH{value: 1 ether}(qwid, 0, "");
    }

    function test_revert_nonPositiveFeed() public {
        feed.set(0, block.timestamp);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.BadFeedAnswer.selector);
        sale.buyWithETH{value: 1 ether}(qwid, 0, "");
        feed.set(-1, block.timestamp);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.BadFeedAnswer.selector);
        sale.buyWithETH{value: 1 ether}(qwid, 0, "");
    }

    function test_usdcWorksWithStaleFeed() public {
        feed.set(0, block.timestamp - 100_000);
        vm.startPrank(buyer);
        usdc.approve(address(sale), 100e6);
        sale.buyWithUSDC(qwid, 100e6, 0, "");
        vm.stopPrank();
        assertEq(usdc.balanceOf(address(sale)), 100e6);
    }

    function test_revert_zeroQwidAddress() public {
        vm.prank(buyer);
        vm.expectRevert(QwidSale.ZeroQwidAddress.selector);
        sale.buyWithETH{value: 1 ether}(bytes20(0), 0, "");
    }

    function test_revert_outsideLimits() public {
        // 0.001 ETH = 3 USD, below the 10 USD minimum
        vm.prank(buyer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.OutsideLimits.selector, 3e8));
        sale.buyWithETH{value: 0.001 ether}(qwid, 0, "");
        // 1_000_001 USDC above the 1_000_000 USD maximum
        vm.startPrank(buyer);
        usdc.approve(address(sale), type(uint256).max);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.OutsideLimits.selector, 1_000_001e8));
        sale.buyWithUSDC(qwid, 1_000_001e6, 0, "");
        vm.stopPrank();
    }

    function test_revert_unconfiguredLimits() public {
        QwidSale fresh =
            new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(feed)), AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
        vm.prank(buyer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.OutsideLimits.selector, 3000e8));
        fresh.buyWithETH{value: 1 ether}(qwid, 0, "");
    }

    function test_revert_unconfiguredRemaining() public {
        QwidSale fresh =
            new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(feed)), AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
        vm.prank(owner);
        fresh.setLimits(10e8, 1_000_000e8);
        vm.prank(buyer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.SoldOut.selector, 30000e8, 0));
        fresh.buyWithETH{value: 1 ether}(qwid, 0, "");
    }

    function test_revert_slippage() public {
        vm.prank(buyer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.Slippage.selector, 30000e8, 30000e8 + 1));
        sale.buyWithETH{value: 1 ether}(qwid, 30000e8 + 1, "");
    }

    function test_revert_soldOut() public {
        vm.prank(owner);
        sale.setRemainingQwd(30000e8 - 1);
        vm.prank(buyer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.SoldOut.selector, 30000e8, 30000e8 - 1));
        sale.buyWithETH{value: 1 ether}(qwid, 0, "");
    }

    function test_revert_zeroQwd() public {
        vm.prank(owner);
        sale.setLimits(0, 1_000_000e8);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.ZeroQwd.selector);
        sale.buyWithETH{value: 1}(qwid, 0, "");
    }

    function test_revert_whenPaused() public {
        vm.prank(owner);
        sale.pause();
        vm.prank(buyer);
        vm.expectRevert(Pausable.EnforcedPause.selector);
        sale.buyWithETH{value: 1 ether}(qwid, 0, "");
        vm.prank(owner);
        sale.unpause();
        vm.prank(buyer);
        sale.buyWithETH{value: 1 ether}(qwid, 0, "");
    }

    function test_settersOnlyOwner() public {
        vm.startPrank(buyer);
        vm.expectRevert();
        sale.setPrice(1);
        vm.expectRevert();
        sale.setLimits(1, 2);
        vm.expectRevert();
        sale.setRemainingQwd(1);
        vm.expectRevert();
        sale.setMaxFeedAge(1);
        vm.expectRevert();
        sale.setConfirmer(buyer);
        vm.expectRevert();
        sale.setTreasury(buyer);
        vm.expectRevert();
        sale.pause();
        vm.stopPrank();
    }

    function test_ownershipTransferIsTwoStep() public {
        address newOwner = address(0xBEEF);
        vm.prank(owner);
        sale.transferOwnership(newOwner);
        assertEq(sale.owner(), owner);
        assertEq(sale.pendingOwner(), newOwner);
        vm.prank(newOwner);
        sale.acceptOwnership();
        assertEq(sale.owner(), newOwner);
    }

    function test_renounceOwnershipReverts() public {
        vm.prank(owner);
        vm.expectRevert(QwidSale.RenounceDisabled.selector);
        sale.renounceOwnership();
        assertEq(sale.owner(), owner);
    }
}
