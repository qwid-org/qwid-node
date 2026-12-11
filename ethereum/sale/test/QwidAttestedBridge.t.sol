// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {QwidAttestedBridge} from "../src/QwidAttestedBridge.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";

contract QwidAttestedBridgeTest is Test {
    event DeliverySettled(bytes32 indexed statement, uint256 indexed id, bytes32 txHash);

    address a0 = address(0xA0);
    address a1 = address(0xA1);
    address a2 = address(0xA2);
    bytes32 constant TAG = bytes32("network");
    bytes20 constant HOT = bytes20(uint160(5));
    address sale = address(0x5A1E);
    QwidAttestedBridge bridge;
    MockUSDC usdc;
    MockFeed ethFeed;
    MockFeed usdcFeed;

    bytes32 h = bytes32("qwid tx");
    bytes20 r = bytes20(uint160(123));
    uint64 constant AMOUNT = 100;
    uint64 constant E = 1000;
    uint64 constant D = 2000;

    function setUp() public {
        bridge = new QwidAttestedBridge([a0, a1, a2], TAG, HOT, sale);
        usdc = new MockUSDC();
        ethFeed = new MockFeed(3000e8);
        usdcFeed = new MockFeed(1e8);
    }

    function _approve(address who, uint256 id, uint64 amount) internal {
        vm.prank(who);
        bridge.approve(id, h, r, amount, E, D);
    }

    function _settled(uint256 id) internal view returns (bool) {
        return bridge.isSettled(sale, id, h, r, AMOUNT, E, D);
    }

    function test_twoOfThreeSettle() public {
        _approve(a0, 1, AMOUNT);
        assertFalse(_settled(1));
        bytes32 s = bridge.statementOf(1, h, r, AMOUNT, E, D);
        vm.expectEmit(true, true, false, true);
        emit DeliverySettled(s, 1, h);
        _approve(a2, 1, AMOUNT);
        assertTrue(_settled(1));
        assertEq(bridge.approvals(s), 2);
    }

    function test_oneAloneDoesNot() public {
        _approve(a1, 1, AMOUNT);
        assertFalse(_settled(1));
    }

    function test_nonAttesterRefused() public {
        vm.prank(address(0xBAD));
        vm.expectRevert(QwidAttestedBridge.NotAttester.selector);
        bridge.approve(1, h, r, AMOUNT, E, D);
        vm.prank(address(0));
        vm.expectRevert(QwidAttestedBridge.NotAttester.selector);
        bridge.approve(1, h, r, AMOUNT, E, D);
        assertFalse(bridge.isAttester(address(0)));
        assertTrue(bridge.isAttester(a1));
    }

    function test_duplicateApprovalCountsOnce() public {
        _approve(a0, 1, AMOUNT);
        vm.prank(a0);
        vm.expectRevert(QwidAttestedBridge.AlreadyApproved.selector);
        bridge.approve(1, h, r, AMOUNT, E, D);
        assertEq(bridge.approvals(bridge.statementOf(1, h, r, AMOUNT, E, D)), 1);
        assertFalse(_settled(1));
    }

    function test_invalidStatementRefused() public {
        vm.startPrank(a0);
        vm.expectRevert(QwidAttestedBridge.InvalidStatement.selector);
        bridge.approve(1, 0, r, AMOUNT, E, D);
        vm.expectRevert(QwidAttestedBridge.InvalidStatement.selector);
        bridge.approve(1, h, 0, AMOUNT, E, D);
        vm.expectRevert(QwidAttestedBridge.InvalidStatement.selector);
        bridge.approve(1, h, r, 0, E, D);
        vm.expectRevert(QwidAttestedBridge.InvalidStatement.selector);
        bridge.approve(1, h, r, AMOUNT, D, D);
        vm.stopPrank();
    }

    /// Every field is in the statement: approvals of one statement settle no other.
    function test_everyFieldBindsTheStatement() public {
        _approve(a0, 1, AMOUNT);
        _approve(a1, 1, AMOUNT);
        assertTrue(_settled(1));
        assertFalse(bridge.isSettled(sale, 2, h, r, AMOUNT, E, D));
        assertFalse(bridge.isSettled(sale, 1, bytes32("other tx"), r, AMOUNT, E, D));
        assertFalse(bridge.isSettled(sale, 1, h, bytes20(uint160(124)), AMOUNT, E, D));
        assertFalse(bridge.isSettled(sale, 1, h, r, AMOUNT + 1, E, D));
        assertFalse(bridge.isSettled(sale, 1, h, r, AMOUNT, E - 1, D));
        assertFalse(bridge.isSettled(sale, 1, h, r, AMOUNT, E, D + 1));
        assertFalse(bridge.isSettled(address(0xBEEF), 1, h, r, AMOUNT, E, D));
        bytes32 s = bridge.statementOf(1, h, r, AMOUNT, E, D);
        assertTrue(new QwidAttestedBridge([a0, a1, a2], bytes32("other"), HOT, sale).statementOf(1, h, r, AMOUNT, E, D) != s);
        assertTrue(new QwidAttestedBridge([a0, a1, a2], TAG, bytes20(uint160(6)), sale).statementOf(1, h, r, AMOUNT, E, D) != s);
        assertTrue(new QwidAttestedBridge([a0, a1, a2], TAG, HOT, address(0xBEEF)).statementOf(1, h, r, AMOUNT, E, D) != s);
        vm.chainId(5);
        assertTrue(bridge.statementOf(1, h, r, AMOUNT, E, D) != s);
        assertFalse(_settled(1));
    }

    function test_txHashBoundPerAttester() public {
        _approve(a0, 1, AMOUNT);
        bytes32 s1 = bridge.statementOf(1, h, r, AMOUNT, E, D);
        vm.prank(a0);
        vm.expectRevert(abi.encodeWithSelector(QwidAttestedBridge.TxHashApprovedElsewhere.selector, h, s1));
        bridge.approve(2, h, r, AMOUNT, E, D);
        assertEq(bridge.approvedFor(a0, h), s1);
    }

    /// Attester 1 binds a junk statement first; attesters 2 and 3 still settle the honest one. Two statements
    /// of one transaction cannot both reach 2 of 3: that takes 4 approvals from 3 attesters.
    function test_junkBindingDoesNotBlockHonest() public {
        _approve(a0, 1, 999);
        _approve(a1, 1, AMOUNT);
        _approve(a2, 1, AMOUNT);
        assertTrue(_settled(1));
        assertFalse(bridge.isSettled(sale, 1, h, r, 999, E, D));
        vm.prank(a1);
        vm.expectRevert();
        bridge.approve(1, h, r, 999, E, D);
        vm.prank(a2);
        vm.expectRevert();
        bridge.approve(1, h, r, 999, E, D);
        assertFalse(bridge.isSettled(sale, 1, h, r, 999, E, D));
    }

    function test_twoStatementsOfOneTxNeverBothSettle() public {
        _approve(a0, 1, AMOUNT);
        _approve(a1, 1, AMOUNT);
        _approve(a2, 2, AMOUNT);
        vm.prank(a0);
        vm.expectRevert();
        bridge.approve(2, h, r, AMOUNT, E, D);
        vm.prank(a1);
        vm.expectRevert();
        bridge.approve(2, h, r, AMOUNT, E, D);
        assertTrue(_settled(1));
        assertFalse(_settled(2));
    }

    function test_constructorRefuses() public {
        address z = address(0);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([z, a1, a2], TAG, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, z, a2], TAG, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a1, z], TAG, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a0, a2], TAG, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a1, a0], TAG, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a1, a1], TAG, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a1, a2], 0, HOT, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a1, a2], TAG, 0, sale);
        vm.expectRevert(QwidAttestedBridge.InvalidBridge.selector);
        new QwidAttestedBridge([a0, a1, a2], TAG, HOT, z);
    }

    function _newSale(QwidAttestedBridge b, address signer) internal returns (QwidSale) {
        return new QwidSale(
            address(this),
            address(0xC0FFEE),
            address(0x7EA5),
            IERC20(address(usdc)),
            AggregatorV3Interface(address(ethFeed)),
            AggregatorV3Interface(address(usdcFeed)),
            1e7,
            0,
            type(uint64).max,
            b,
            signer,
            signer == address(0) ? 0 : 1000e8
        );
    }

    /// A voucher campaign accepts only an attested bridge bound to it.
    function test_saleRequiresBridgeBoundToIt() public {
        vm.expectRevert(QwidSale.DeliveryUnproven.selector);
        _newSale(bridge, address(1));
        address predicted = vm.computeCreateAddress(address(this), vm.getNonce(address(this)) + 1);
        QwidAttestedBridge bound = new QwidAttestedBridge([a0, a1, a2], TAG, HOT, predicted);
        assertEq(address(_newSale(bound, address(1))), predicted);
    }

    function test_endToEndThroughQwidSale() public {
        address predicted = vm.computeCreateAddress(address(this), vm.getNonce(address(this)) + 1);
        QwidAttestedBridge b = new QwidAttestedBridge([a0, a1, a2], TAG, HOT, predicted);
        QwidSale s = _newSale(b, address(0));
        assertEq(address(s), predicted);
        s.setLimits(10e8, 1_000_000e8);
        s.setRemainingQwd(10_000_000e8);
        address buyer = address(0xB0B);
        vm.deal(buyer, 1 ether);
        vm.prank(buyer);
        uint256 id = s.buyWithETH{value: 1 ether}(r, 0, "");
        uint64 t0 = uint64(block.timestamp);
        vm.warp(t0 + 14 days);
        vm.prank(address(0xC0FFEE));
        s.accept(id);
        uint64 amount = s.purchases(id).qwdAmount;
        uint64 earliest = t0 + 14 days;
        uint64 deadline = t0 + 15 days;
        vm.prank(a0);
        b.approve(id, h, r, amount, earliest, deadline);
        vm.warp(t0 + 20 days);
        vm.prank(address(0xC0FFEE));
        vm.expectRevert(QwidSale.DeliveryUnproven.selector);
        s.confirm(id, h);
        vm.prank(a1);
        b.approve(id, h, r, amount, earliest, deadline);
        vm.prank(address(0xC0FFEE));
        s.confirm(id, h);
        assertEq(address(0x7EA5).balance, 1 ether);
        assertEq(uint8(s.purchases(id).status), uint8(QwidSale.Status.Confirmed));
    }
}
