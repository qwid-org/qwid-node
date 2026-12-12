// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {MockDeliveryBridge} from "./mocks/MockDeliveryBridge.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";
import {MockFeedDecimals} from "./mocks/MockFeedDecimals.sol";

/// @dev Buyer that tries to re-enter refund() from its receive hook.
contract ReentrantBuyer {
    QwidSale public sale;
    uint256 public id;
    bool public reentered;
    bool public reentryFailed;

    constructor(QwidSale sale_) {
        sale = sale_;
    }

    function buy(bytes20 qwid) external payable {
        id = sale.buyWithETH{value: msg.value}(qwid, 0, "");
    }

    function claim() external {
        sale.refund(id);
    }

    receive() external payable {
        if (!reentered) {
            reentered = true;
            try sale.refund(id) {} catch {
                reentryFailed = true;
            }
        }
    }
}

contract RejectingBuyer {
    QwidSale public sale;

    constructor(QwidSale sale_) {
        sale = sale_;
    }

    function buy(bytes20 qwid) external payable returns (uint256) {
        return sale.buyWithETH{value: msg.value}(qwid, 0, "");
    }

    receive() external payable {
        revert("no");
    }
}

contract QwidSaleSettlementTest is Test {
    event Accepted(uint256 indexed id);
    event Confirmed(uint256 indexed id, bytes32 qwidTxHash);
    event Refunded(uint256 indexed id, address indexed by);

    QwidSale sale;
    MockFeed feed;
    MockFeed usdFeed = MockFeed(address(0x9901));
    MockDeliveryBridge bridge = MockDeliveryBridge(address(0x9902));
    MockUSDC usdc;

    address owner = address(0xA11CE);
    address confirmer = address(0xC0FFEE);
    address treasury = address(0x7EA5);
    address buyer = address(0xB0B);
    address stranger = address(0xBAD);
    bytes20 qwid = bytes20(uint160(0x1234));
    bytes32 txh = keccak256("qwid tx");

    uint256 constant PRICE = 1e7;
    uint256 constant START_REMAINING = 10_000_000e8;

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
        sale.setRemainingQwd(uint64(START_REMAINING));
        vm.stopPrank();
        vm.deal(buyer, 100 ether);
        usdc.mint(buyer, 1_000_000e6);
    }

    function _buyETH() internal returns (uint256 id) {
        feed.set(3000e8,block.timestamp);
        vm.prank(buyer);
        id = sale.buyWithETH{value: 1 ether}(qwid, 0, "");
        bridge.record(address(sale),id,txh,qwid,30000e8,uint64(block.timestamp + 14 days),uint64(block.timestamp + 15 days));
    }

    function _buyUSDC() internal returns (uint256 id) {
        usdFeed.set(1e8,block.timestamp);
        vm.startPrank(buyer);
        usdc.approve(address(sale), 100e6);
        id = sale.buyWithUSDC(qwid, 100e6, 0, "");
        vm.stopPrank();
        bridge.record(address(sale),id,txh,qwid,1000e8,uint64(block.timestamp + 14 days),uint64(block.timestamp + 15 days));
    }

    function _status(uint256 id) internal view returns (QwidSale.Status) {
        return sale.purchases(id).status;
    }

    // ---- happy path ----

    function test_happyPath_eth() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.expectEmit(true, false, false, false);
        emit Accepted(id);
        vm.prank(confirmer);
        sale.accept(id);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Accepted));

        vm.expectEmit(true, false, false, true);
        emit Confirmed(id, txh);
        vm.prank(confirmer);
        sale.confirm(id, txh);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Confirmed));
        assertEq(treasury.balance, 1 ether);
        assertEq(address(sale).balance, 0);
        assertTrue(sale.usedQwidTx(txh));
    }

    function test_happyPath_usdc() public {
        uint256 id = _buyUSDC();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(confirmer);
        sale.accept(id);
        sale.confirm(id, txh);
        vm.stopPrank();
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Confirmed));
        assertEq(usdc.balanceOf(treasury), 100e6);
        assertEq(usdc.balanceOf(address(sale)), 0);
    }

    function test_confirmedDoesNotRestoreRemaining() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        uint64 afterBuy = sale.remainingQwd();
        vm.startPrank(confirmer);
        sale.accept(id);
        sale.confirm(id, txh);
        vm.stopPrank();
        assertEq(sale.remainingQwd(), afterBuy);
    }

    function test_settlementWorksWhilePaused() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.prank(owner);
        sale.pause();
        vm.startPrank(confirmer);
        sale.accept(id);
        sale.confirm(id, txh);
        vm.stopPrank();
        assertEq(treasury.balance, 1 ether);
        uint256 id2;
        vm.prank(owner);
        sale.unpause();
        id2 = _buyETH();
        vm.prank(owner);
        sale.pause();
        vm.prank(confirmer);
        sale.reject(id2);
        assertEq(uint8(_status(id2)), uint8(QwidSale.Status.Refunded));
    }

    // ---- accept ----

    function test_accept_afterTimeout_reverts() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 15 days);
        vm.prank(confirmer);
        vm.expectRevert(QwidSale.TooLate.selector);
        sale.accept(id);
    }

    function test_accept_lastSecondOk() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 15 days - 1);
        vm.prank(confirmer);
        sale.accept(id);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Accepted));
    }

    function test_accept_requiresPending() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(confirmer);
        sale.accept(id);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Accepted));
        sale.accept(id);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.None));
        sale.accept(999);
        vm.stopPrank();
    }

    // ---- confirm ----

    function test_confirm_requiresAccepted() public {
        uint256 id = _buyETH();
        vm.prank(confirmer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Pending));
        sale.confirm(id, txh);
    }

    function test_confirm_twice_reverts() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(confirmer);
        sale.accept(id);
        sale.confirm(id, txh);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Confirmed));
        sale.confirm(id, keccak256("other"));
        vm.stopPrank();
    }

    function test_confirm_reusedHash_reverts() public {
        uint256 a = _buyETH();
        uint256 b = _buyETH();
        vm.warp(block.timestamp+14 days);
        vm.startPrank(confirmer);
        sale.accept(a);
        sale.accept(b);
        sale.confirm(a, txh);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.QwidTxReused.selector, txh));
        sale.confirm(b, txh);
        vm.stopPrank();
        assertEq(uint8(_status(b)), uint8(QwidSale.Status.Accepted));
    }

    function test_confirm_afterTimeoutReverts() public {
        // an Accepted purchase has been committed to; the delivery may land after 24h
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.prank(confirmer);
        sale.accept(id);
        vm.warp(block.timestamp + 30 days);
        vm.prank(confirmer);
        vm.expectRevert(QwidSale.TooLate.selector);
        sale.confirm(id, txh);
        assertEq(treasury.balance, 0);
    }

    // ---- refunds ----

    function test_buyerRefund_beforeTimeout_reverts() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 15 days - 1);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.TooEarly.selector);
        sale.refund(id);
    }

    function test_buyerRefund_afterTimeout() public {
        uint256 id = _buyETH();
        uint256 before = buyer.balance;
        vm.warp(block.timestamp + 15 days);
        vm.expectEmit(true, true, false, false);
        emit Refunded(id, buyer);
        vm.prank(buyer);
        sale.refund(id);
        assertEq(buyer.balance, before + 1 ether);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Refunded));
    }

    function test_buyerRefund_usdc() public {
        uint256 id = _buyUSDC();
        vm.warp(block.timestamp + 15 days);
        vm.prank(buyer);
        sale.refund(id);
        assertEq(usdc.balanceOf(buyer), 1_000_000e6);
        assertEq(usdc.balanceOf(address(sale)), 0);
    }

    function test_buyerRefund_afterAccept() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.prank(confirmer);
        sale.accept(id);
        vm.warp(block.timestamp + 365 days);
        vm.prank(buyer);
        sale.refund(id);
        assertEq(uint8(_status(id)),uint8(QwidSale.Status.Refunded));
    }

    function test_buyerRefund_onlyBuyer() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 15 days);
        vm.prank(stranger);
        vm.expectRevert(QwidSale.NotBuyer.selector);
        sale.refund(id);
    }

    function test_refund_twice_reverts() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 15 days);
        vm.startPrank(buyer);
        sale.refund(id);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Refunded));
        sale.refund(id);
        vm.stopPrank();
    }

    function test_refund_restoresRemaining() public {
        uint256 id = _buyETH();
        assertEq(sale.remainingQwd(), START_REMAINING - 30000e8);
        vm.warp(block.timestamp + 15 days);
        vm.prank(buyer);
        sale.refund(id);
        assertEq(sale.remainingQwd(), START_REMAINING);
    }

    function test_reject_onlyPending() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        uint256 before = buyer.balance;
        vm.expectEmit(true, true, false, false);
        emit Refunded(id, confirmer);
        vm.prank(confirmer);
        sale.reject(id);
        assertEq(buyer.balance, before + 1 ether);
        assertEq(sale.remainingQwd(), START_REMAINING);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Refunded));

        uint256 id2 = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(confirmer);
        sale.accept(id2);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Accepted));
        sale.reject(id2);
        vm.stopPrank();
    }

    function test_reject_usdc() public {
        uint256 id = _buyUSDC();
        vm.prank(confirmer);
        sale.reject(id);
        assertEq(usdc.balanceOf(buyer), 1_000_000e6);
    }

    function test_ownerRefund_pending() public {
        uint256 id = _buyETH();
        uint256 before = buyer.balance;
        vm.expectEmit(true, true, false, false);
        emit Refunded(id, owner);
        vm.prank(owner);
        sale.ownerRefund(id);
        assertEq(buyer.balance, before + 1 ether);
        assertEq(sale.remainingQwd(), START_REMAINING);
    }

    function test_ownerRefund_accepted() public {
        uint256 id = _buyUSDC();
        vm.warp(block.timestamp + 14 days);
        vm.prank(confirmer);
        sale.accept(id);
        vm.prank(owner);
        sale.ownerRefund(id);
        assertEq(usdc.balanceOf(buyer), 1_000_000e6);
        assertEq(sale.remainingQwd(), START_REMAINING);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Refunded));
    }

    function test_ownerRefund_confirmedOrRefunded_reverts() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(confirmer);
        sale.accept(id);
        sale.confirm(id, txh);
        vm.stopPrank();
        vm.startPrank(owner);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Confirmed));
        sale.ownerRefund(id);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.None));
        sale.ownerRefund(42);
        vm.stopPrank();

        uint256 id2 = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(owner);
        sale.ownerRefund(id2);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Refunded));
        sale.ownerRefund(id2);
        vm.stopPrank();
    }

    function test_refundedCannotBeAcceptedOrConfirmed() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.prank(owner);
        sale.ownerRefund(id);
        vm.startPrank(confirmer);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Refunded));
        sale.accept(id);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Refunded));
        sale.confirm(id, txh);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadStatus.selector, QwidSale.Status.Refunded));
        sale.reject(id);
        vm.stopPrank();
    }

    // ---- roles ----

    function test_roles() public {
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        address[3] memory nobody = [stranger, buyer, owner];
        for (uint256 i = 0; i < nobody.length; i++) {
            vm.startPrank(nobody[i]);
            vm.expectRevert(QwidSale.NotConfirmer.selector);
            sale.accept(id);
            vm.expectRevert(QwidSale.NotConfirmer.selector);
            sale.confirm(id, txh);
            vm.expectRevert(QwidSale.NotConfirmer.selector);
            sale.reject(id);
            vm.stopPrank();
        }
        for (uint256 i = 0; i < 2; i++) {
            address who = i == 0 ? stranger : confirmer;
            vm.prank(who);
            vm.expectRevert(abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, who));
            sale.ownerRefund(id);
        }
        // confirmer cannot set anything
        vm.startPrank(confirmer);
        bytes4 sel = Ownable.OwnableUnauthorizedAccount.selector;
        vm.expectRevert(abi.encodeWithSelector(sel, confirmer));
        sale.setConfirmer(stranger);
        vm.expectRevert(abi.encodeWithSelector(sel, confirmer));
        sale.setTreasury(stranger);
        vm.expectRevert(abi.encodeWithSelector(sel, confirmer));
        sale.setPrice(1);
        vm.expectRevert(abi.encodeWithSelector(sel, confirmer));
        sale.setRemainingQwd(1);
        vm.expectRevert(abi.encodeWithSelector(sel, confirmer));
        sale.pause();
        vm.stopPrank();
    }

    // ---- failure / reentrancy ----

    function test_reentrantBuyerRefund() public {
        ReentrantBuyer rb = new ReentrantBuyer(sale);
        rb.buy{value: 1 ether}(qwid);
        uint256 id = rb.id();
        vm.deal(address(sale), address(sale).balance + 5 ether); // other buyers' funds
        vm.warp(block.timestamp + 15 days);
        rb.claim();
        assertTrue(rb.reentered());
        assertTrue(rb.reentryFailed());
        assertEq(address(rb).balance, 1 ether);
        assertEq(address(sale).balance, 5 ether);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Refunded));
        assertEq(sale.remainingQwd(), START_REMAINING);
    }

    function test_rejectedPayoutReleasesCampaignAndPreservesBuyerClaim() public {
        RejectingBuyer rb = new RejectingBuyer(sale);
        uint256 id = rb.buy{value: 1 ether}(qwid);
        vm.prank(confirmer);
        sale.reject(id);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Refunded));
        assertEq(sale.remainingQwd(), START_REMAINING);
        assertEq(sale.reservedQwd(), 0);
        assertEq(sale.totalRaisedUsd(), 0);
        assertEq(sale.boughtUsd(address(rb)), 0);
        assertEq(sale.refundDue(id), 1 ether);
        vm.expectRevert(QwidSale.NotBuyer.selector);
        sale.claimRefund(id, stranger);
        vm.prank(address(rb));
        sale.claimRefund(id, stranger);
        assertEq(stranger.balance, 1 ether);
        assertEq(sale.refundDue(id), 0);
        vm.prank(address(rb));
        vm.expectRevert(QwidSale.NoRefundDue.selector);
        sale.claimRefund(id, stranger);
    }

    function test_usdcClaimSurvivesTransferRefusalAndOtherOrders() public {
        uint256 id = _buyUSDC();
        uint256 other = _buyUSDC();
        vm.mockCallRevert(address(usdc), abi.encodeWithSelector(IERC20.transfer.selector, buyer, 100e6), "unavailable");
        vm.prank(owner);
        sale.ownerRefund(id);
        assertEq(sale.refundDue(id), 100e6);
        assertEq(usdc.balanceOf(address(sale)), 200e6);
        assertEq(sale.totalRaisedUsd(), 100e8);
        vm.clearMockedCalls();
        vm.prank(buyer);
        sale.claimRefund(id, stranger);
        assertEq(usdc.balanceOf(stranger), 100e6);
        vm.prank(buyer);
        sale.cancelPurchase(other);
        assertEq(usdc.balanceOf(address(sale)), 0);
        assertEq(sale.totalRaisedUsd(), 0);
    }

    function test_confirm_toRejectingTreasury_reverts() public {
        RejectingBuyer rt = new RejectingBuyer(sale);
        vm.prank(owner);
        sale.setTreasury(address(rt));
        uint256 id = _buyETH();
        vm.warp(block.timestamp + 14 days);
        vm.startPrank(confirmer);
        sale.accept(id);
        vm.expectRevert(QwidSale.TransferFailed.selector);
        sale.confirm(id, txh);
        vm.stopPrank();
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Accepted));
        assertFalse(sale.usedQwidTx(txh));
    }

    // ---- int64 bounds of remainingQwd (final review I3) ----

    function test_setRemainingQwd_aboveInt64Max_reverts() public {
        uint64 max = uint64(type(int64).max);
        vm.startPrank(owner);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.RemainingTooLarge.selector, max + 1));
        sale.setRemainingQwd(max + 1);
        sale.setRemainingQwd(max);
        vm.stopPrank();
        assertEq(sale.remainingQwd(), max);
    }

    function test_inventoryCannotOverwriteReservation() public {
        uint256 id = _buyETH();
        uint64 max = uint64(type(int64).max);
        vm.prank(owner);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.RemainingTooLarge.selector,max));
        sale.setRemainingQwd(max);
        vm.prank(owner);
        sale.ownerRefund(id);
        assertEq(sale.remainingQwd(), START_REMAINING);
        assertEq(uint8(_status(id)), uint8(QwidSale.Status.Refunded));
    }

    function test_refund_nearInt64Max_restoresExactly() public {
        uint256 id = _buyETH();
        uint64 max = uint64(type(int64).max);
        uint64 available=max-sale.reservedQwd();
        vm.prank(owner);
        sale.setRemainingQwd(available);
        vm.prank(confirmer);
        sale.reject(id);
        assertEq(sale.remainingQwd(), max);
    }

    // ---- feed decimals (final review I4) ----

    function test_constructor_feedWith18Decimals_reverts() public {
        MockFeedDecimals f18 = new MockFeedDecimals(18);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.BadFeedDecimals.selector, uint8(18)));
        new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(f18)), AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
    }

    function test_constructor_feedWith8Decimals_ok() public {
        MockFeedDecimals f8 = new MockFeedDecimals(8);
        QwidSale s = new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(f8)), AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
        assertEq(address(s.ethUsdFeed()), address(f8));
    }

    // ---- zero-address guards ----

    function test_constructor_zeroAddresses_revert() public {
        IERC20 u = IERC20(address(usdc));
        AggregatorV3Interface f = AggregatorV3Interface(address(feed));
        vm.expectRevert(QwidSale.ZeroAddress.selector);
        new QwidSale(owner, address(0), treasury, u, f, AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
        vm.expectRevert(QwidSale.ZeroAddress.selector);
        new QwidSale(owner, confirmer, address(0), u, f, AggregatorV3Interface(address(usdFeed)), PRICE, 0, type(uint64).max, bridge, address(0), 0);
    }

    function test_setters_zeroAddress_revert() public {
        vm.startPrank(owner);
        vm.expectRevert(QwidSale.ZeroAddress.selector);
        sale.setConfirmer(address(0));
        vm.expectRevert(QwidSale.ZeroAddress.selector);
        sale.setTreasury(address(0));
        sale.setConfirmer(stranger);
        sale.setTreasury(stranger);
        vm.stopPrank();
        assertEq(sale.confirmer(), stranger);
        assertEq(sale.treasury(), stranger);
    }

    // ---- value only reaches the buyer or the treasury ----

    function testFuzz_noPathPaysThirdParty(address caller, uint8 fn, uint256 idSeed, uint32 warp) public {
        uint256 ethId = _buyETH();
        uint256 usdcId = _buyUSDC();
        vm.assume(caller != address(sale));
        vm.assume(caller.code.length == 0);
        vm.assume(uint160(caller) > 0xFFFF); // skip precompiles
        vm.assume(caller != buyer && caller != treasury && caller != confirmer && caller != owner);
        vm.deal(caller, 0);
        uint256 id = idSeed % 3 == 0 ? ethId : (idSeed % 3 == 1 ? usdcId : idSeed);
        vm.warp(block.timestamp + warp);

        uint256 ethBefore = caller.balance;
        uint256 usdcBefore = usdc.balanceOf(caller);
        uint256 saleEthBefore = address(sale).balance;
        uint256 saleUsdcBefore = usdc.balanceOf(address(sale));

        vm.prank(caller);
        if (fn % 5 == 0) {
            try sale.accept(id) {} catch {}
        } else if (fn % 5 == 1) {
            try sale.confirm(id, txh) {} catch {}
        } else if (fn % 5 == 2) {
            try sale.reject(id) {} catch {}
        } else if (fn % 5 == 3) {
            try sale.ownerRefund(id) {} catch {}
        } else {
            try sale.refund(id) {} catch {}
        }

        assertEq(caller.balance, ethBefore);
        assertEq(usdc.balanceOf(caller), usdcBefore);
        assertEq(address(sale).balance, saleEthBefore);
        assertEq(usdc.balanceOf(address(sale)), saleUsdcBefore);
    }

    function testFuzz_authorisedPathsOnlyMoveToBuyerOrTreasury(uint8 path, bool asUsdc) public {
        uint256 id = asUsdc ? _buyUSDC() : _buyETH();
        vm.warp(block.timestamp + 14 days);
        uint256 amount = asUsdc ? 100e6 : 1 ether;
        address third = address(0x7777);
        uint256 thirdEth = third.balance;
        uint256 thirdUsdc = usdc.balanceOf(third);

        if (path % 4 == 0) {
            vm.startPrank(confirmer);
            sale.accept(id);
            sale.confirm(id, txh);
            vm.stopPrank();
            assertEq(asUsdc ? usdc.balanceOf(treasury) : treasury.balance, amount);
        } else {
            if (path % 4 == 1) {
                vm.prank(confirmer);
                sale.reject(id);
            } else if (path % 4 == 2) {
                vm.prank(owner);
                sale.ownerRefund(id);
            } else {
                vm.warp(block.timestamp + 15 days);
                vm.prank(buyer);
                sale.refund(id);
            }
            assertEq(asUsdc ? usdc.balanceOf(buyer) : buyer.balance, asUsdc ? 1_000_000e6 : 100 ether);
        }
        assertEq(third.balance, thirdEth);
        assertEq(usdc.balanceOf(third), thirdUsdc);
        assertEq(address(sale).balance, 0);
        assertEq(usdc.balanceOf(address(sale)), 0);
    }
}
