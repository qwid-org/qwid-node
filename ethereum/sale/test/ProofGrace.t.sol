// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockDeliveryBridge} from "./mocks/MockDeliveryBridge.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";

/// R3-WEB-02: a delivery settled by day 15 can be proven until day 22; an Accepted purchase refunds from
/// day 22, a Pending one from day 15; accept still ends at day 15.
contract ProofGraceTest is Test {
    QwidSale sale;
    MockDeliveryBridge bridge;
    address confirmer = address(0xC0FFEE);
    address treasury = address(0x7EA5);
    address buyer = address(0xB0B);
    bytes20 qwid = bytes20(uint160(0x1234));
    bytes32 txh = keccak256("qwid tx");
    uint64 constant AMOUNT = 30000e8;
    uint256 t0;
    uint256 id;

    function setUp() public {
        vm.warp(1_000_000);
        bridge = new MockDeliveryBridge();
        sale = new QwidSale(
            address(this),
            confirmer,
            treasury,
            IERC20(address(new MockUSDC())),
            AggregatorV3Interface(address(new MockFeed(3000e8))),
            AggregatorV3Interface(address(new MockFeed(1e8))),
            1e7,
            0,
            type(uint64).max,
            bridge,
            address(0),
            0
        );
        sale.setLimits(10e8, 1_000_000e8);
        sale.setRemainingQwd(10_000_000e8);
        vm.deal(buyer, 1 ether);
        vm.prank(buyer);
        id = sale.buyWithETH{value: 1 ether}(qwid, 0, "");
        t0 = block.timestamp;
    }

    function _accept() internal {
        vm.warp(t0 + 14 days);
        vm.prank(confirmer);
        sale.accept(id);
    }

    /// The settlement the sale asks for: included from day 14, credited before day 15.
    function _recordSettled() internal {
        bridge.record(address(sale), id, txh, qwid, AMOUNT, uint64(t0 + 14 days), uint64(t0 + 15 days));
    }

    function _status() internal view returns (QwidSale.Status) {
        return sale.purchases(id).status;
    }

    function test_constants() public view {
        assertEq(sale.REFUND_TIMEOUT(), 15 days);
        assertEq(sale.PROOF_GRACE(), 7 days);
    }

    function test_pendingRefundFromDay15() public {
        vm.warp(t0 + 15 days - 1);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.TooEarly.selector);
        sale.refund(id);
        vm.warp(t0 + 15 days);
        vm.prank(buyer);
        sale.refund(id);
        assertEq(buyer.balance, 1 ether);
    }

    function test_acceptStillEndsAtDay15() public {
        vm.warp(t0 + 15 days);
        vm.prank(confirmer);
        vm.expectRevert(QwidSale.TooLate.selector);
        sale.accept(id);
    }

    function test_acceptedRefundWaitsForGrace() public {
        _accept();
        vm.warp(t0 + 15 days);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.TooEarly.selector);
        sale.refund(id);
        vm.warp(t0 + 22 days - 1);
        vm.prank(buyer);
        vm.expectRevert(QwidSale.TooEarly.selector);
        sale.refund(id);
        vm.warp(t0 + 22 days);
        vm.prank(buyer);
        sale.refund(id);
        assertEq(buyer.balance, 1 ether);
        assertEq(uint8(_status()), uint8(QwidSale.Status.Refunded));
    }

    function test_confirmOnDay21() public {
        _accept();
        _recordSettled();
        vm.warp(t0 + 21 days);
        vm.prank(confirmer);
        sale.confirm(id, txh);
        assertEq(treasury.balance, 1 ether);
        assertEq(uint8(_status()), uint8(QwidSale.Status.Confirmed));
    }

    function test_confirmEndsWithGrace() public {
        _accept();
        _recordSettled();
        vm.warp(t0 + 22 days);
        vm.prank(confirmer);
        vm.expectRevert(QwidSale.TooLate.selector);
        sale.confirm(id, txh);
        vm.warp(t0 + 22 days - 1);
        vm.prank(confirmer);
        sale.confirm(id, txh);
        assertEq(treasury.balance, 1 ether);
    }

    /// The grace is for proving, not for settling: a credit only before day 22 is not the statement asked.
    function test_confirmAsksForDay15Deadline() public {
        _accept();
        bridge.record(address(sale), id, txh, qwid, AMOUNT, uint64(t0 + 14 days), uint64(t0 + 22 days));
        vm.warp(t0 + 16 days);
        vm.prank(confirmer);
        vm.expectRevert(QwidSale.DeliveryUnproven.selector);
        sale.confirm(id, txh);
    }

    function test_ownerRefundDuringGrace() public {
        _accept();
        vm.warp(t0 + 16 days);
        sale.ownerRefund(id);
        assertEq(buyer.balance, 1 ether);
    }
}
