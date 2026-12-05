// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";

contract QwidSaleGateTest is Test {
    QwidSale sale;
    MockFeed feed;
    MockUSDC usdc;

    address owner = address(0xA11CE);
    address confirmer = address(0xC0FFEE);
    address treasury = address(0x7EA5);
    address buyer = address(0xB0B);
    bytes20 qwid = bytes20(uint160(0x1234));
    uint256 signerKey = 0x5167;
    address signer;

    bytes32 constant VOUCHER_TYPEHASH =
        keccak256("Voucher(address buyer,bytes20 qwid,uint256 maxUsd,uint64 expiry,uint256 nonce)");

    function setUp() public {
        vm.warp(1_000_000);
        signer = vm.addr(signerKey);
        feed = new MockFeed(3000e8);
        usdc = new MockUSDC();
        sale = new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(feed)), 1e7);
        vm.startPrank(owner);
        sale.setLimits(10e8, 1_000_000e8);
        sale.setRemainingQwd(10_000_000e8);
        vm.stopPrank();
        vm.deal(buyer, 100 ether);
        usdc.mint(buyer, 1_000_000e6);
        vm.prank(buyer);
        usdc.approve(address(sale), type(uint256).max);
    }

    function _digest(address b, bytes20 q, uint256 maxUsd, uint64 expiry, uint256 nonce) internal view returns (bytes32) {
        bytes32 domain = keccak256(
            abi.encode(
                keccak256("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"),
                keccak256("QwidSale"),
                keccak256("1"),
                block.chainid,
                address(sale)
            )
        );
        bytes32 structHash = keccak256(abi.encode(VOUCHER_TYPEHASH, b, q, maxUsd, expiry, nonce));
        return keccak256(abi.encodePacked("\x19\x01", domain, structHash));
    }

    function _voucher(uint256 key, address b, bytes20 q, uint256 maxUsd, uint64 expiry, uint256 nonce)
        internal
        view
        returns (bytes memory)
    {
        (uint8 v, bytes32 r, bytes32 s) = vm.sign(key, _digest(b, q, maxUsd, expiry, nonce));
        return abi.encode(maxUsd, expiry, nonce, abi.encodePacked(r, s, v));
    }

    function _good(uint256 nonce) internal view returns (bytes memory) {
        return _voucher(signerKey, buyer, qwid, 1000e8, uint64(block.timestamp + 1 hours), nonce);
    }

    function _gateOn() internal {
        vm.prank(owner);
        sale.setVoucherSigner(signer);
    }

    function _buyEth(uint256 value, bytes memory v) internal returns (uint256) {
        vm.prank(buyer);
        return sale.buyWithETH{value: value}(qwid, 0, v);
    }

    function test_gateOff_emptyVoucherAccepted() public {
        assertEq(_buyEth(1 ether, ""), 1);
    }

    function test_gateOn_emptyVoucherRequired() public {
        _gateOn();
        vm.expectRevert(QwidSale.VoucherRequired.selector);
        _buyEth(1 ether, "");
    }

    function test_gateOn_validVoucherEth() public {
        _gateOn();
        assertEq(_buyEth(0.1 ether, _good(1)), 1);
        assertTrue(sale.usedVoucherNonce(1));
    }

    function test_gateOn_validVoucherUsdc() public {
        _gateOn();
        vm.prank(buyer);
        sale.buyWithUSDC(qwid, 100e6, 0, _good(7));
        assertTrue(sale.usedVoucherNonce(7));
    }

    function test_badVoucher_wrongSigner() public {
        _gateOn();
        bytes memory v = _voucher(0xBAD, buyer, qwid, 1000e8, uint64(block.timestamp + 1 hours), 1);
        vm.expectRevert(QwidSale.BadVoucher.selector);
        _buyEth(0.1 ether, v);
    }

    function test_badVoucher_otherBuyer() public {
        _gateOn();
        bytes memory v = _voucher(signerKey, address(0xDEAD), qwid, 1000e8, uint64(block.timestamp + 1 hours), 1);
        vm.expectRevert(QwidSale.BadVoucher.selector);
        _buyEth(0.1 ether, v);
    }

    function test_badVoucher_otherQwid() public {
        _gateOn();
        bytes memory v = _voucher(signerKey, buyer, bytes20(uint160(0x9999)), 1000e8, uint64(block.timestamp + 1 hours), 1);
        vm.expectRevert(QwidSale.BadVoucher.selector);
        _buyEth(0.1 ether, v);
    }

    function test_badVoucher_garbageSignature() public {
        _gateOn();
        bytes memory v = abi.encode(uint256(1000e8), uint64(block.timestamp + 1 hours), uint256(1), bytes("junk"));
        vm.expectRevert(QwidSale.BadVoucher.selector);
        _buyEth(0.1 ether, v);
    }

    function test_voucherExpired() public {
        _gateOn();
        bytes memory v = _voucher(signerKey, buyer, qwid, 1000e8, uint64(block.timestamp - 1), 1);
        vm.expectRevert(QwidSale.VoucherExpired.selector);
        _buyEth(0.1 ether, v);
    }

    function test_voucherReplayed() public {
        _gateOn();
        _buyEth(0.1 ether, _good(1));
        vm.expectRevert(QwidSale.VoucherUsed.selector);
        _buyEth(0.1 ether, _good(1));
    }

    function test_voucherAmountExceeded() public {
        _gateOn();
        // 1 ETH = 3000 USD > maxUsd 1000 USD
        vm.expectRevert(QwidSale.VoucherAmount.selector);
        _buyEth(1 ether, _good(1));
    }

    function test_revertedPurchaseDoesNotBurnNonce() public {
        _gateOn();
        vm.expectRevert(QwidSale.VoucherAmount.selector);
        _buyEth(1 ether, _good(1));
        assertFalse(sale.usedVoucherNonce(1));
    }

    function test_capOff_unlimited() public {
        _buyEth(10 ether, "");
        _buyEth(10 ether, "");
        assertEq(sale.boughtUsd(buyer), 60_000e8);
    }

    function test_capOn_cumulativeAcrossTwoBuys() public {
        vm.prank(owner);
        sale.setPerAddressCapUsd(5000e8);
        _buyEth(1 ether, ""); // 3000 USD
        assertEq(sale.boughtUsd(buyer), 3000e8);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.CapExceeded.selector, 6000e8, 5000e8));
        _buyEth(1 ether, "");
        _buyEth(0.5 ether, ""); // 4500 total
        assertEq(sale.boughtUsd(buyer), 4500e8);
    }

    function test_capTrackedWhileOff_appliesWhenOn() public {
        _buyEth(1 ether, "");
        vm.prank(owner);
        sale.setPerAddressCapUsd(4000e8);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.CapExceeded.selector, 6000e8, 4000e8));
        _buyEth(1 ether, "");
    }

    function test_refundReleasesCap() public {
        vm.prank(owner);
        sale.setPerAddressCapUsd(5000e8);
        uint256 id = _buyEth(1 ether, "");
        vm.prank(confirmer);
        sale.reject(id);
        assertEq(sale.boughtUsd(buyer), 0);
        _buyEth(1 ether, "");
        assertEq(sale.boughtUsd(buyer), 3000e8);
    }

    function test_ownerRefundAndBuyerRefundRelease() public {
        uint256 a = _buyEth(1 ether, "");
        uint256 b = _buyEth(0.5 ether, "");
        assertEq(sale.boughtUsd(buyer), 4500e8);
        vm.prank(owner);
        sale.ownerRefund(a);
        assertEq(sale.boughtUsd(buyer), 1500e8);
        vm.warp(block.timestamp + 24 hours);
        vm.prank(buyer);
        sale.refund(b);
        assertEq(sale.boughtUsd(buyer), 0);
    }

    function test_refundUsesPurchaseUsdEvenIfPriceMoved() public {
        uint256 id = _buyEth(1 ether, "");
        feed.set(1000e8, block.timestamp);
        vm.prank(confirmer);
        sale.reject(id);
        assertEq(sale.boughtUsd(buyer), 0);
    }

    function test_confirmedKeepsBoughtUsd() public {
        uint256 id = _buyEth(1 ether, "");
        vm.startPrank(confirmer);
        sale.accept(id);
        sale.confirm(id, bytes32(uint256(1)));
        vm.stopPrank();
        assertEq(sale.boughtUsd(buyer), 3000e8);
    }

    function test_onlyOwnerSetters() public {
        vm.expectRevert(abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, buyer));
        vm.prank(buyer);
        sale.setVoucherSigner(signer);
        vm.expectRevert(abi.encodeWithSelector(Ownable.OwnableUnauthorizedAccount.selector, buyer));
        vm.prank(buyer);
        sale.setPerAddressCapUsd(1);
    }

    function test_gateAndCapTogether() public {
        _gateOn();
        vm.prank(owner);
        sale.setPerAddressCapUsd(100e8);
        vm.expectRevert(abi.encodeWithSelector(QwidSale.CapExceeded.selector, 300e8, 100e8));
        _buyEth(0.1 ether, _good(1));
        assertFalse(sale.usedVoucherNonce(1));
    }

    /// @dev Pinned vector for the off-chain signer (Go). Depends on the sale address, chain id 31337.
    function test_pinnedVector() public {
        assertEq(address(sale), 0xF62849F9A0B5Bf2913b396098F7c7019b51A820a);
        assertEq(signer, 0xd73764acCE7E1813C35c3B347201d6407DcAdA32);
        bytes32 d = _digest(buyer, qwid, 1000e8, 2_000_000_000, 42);
        assertEq(d, 0x2c76a98fab2a012d6e0aaa08c6da40ef9ab432eae92f597d155344633d6fd20f);
        (uint8 v, bytes32 r, bytes32 s) = vm.sign(signerKey, d);
        assertEq(
            abi.encodePacked(r, s, v),
            hex"9743f28fde7767a6dc584a8ed1c4480e960dd3d2161e599972995917e8490f345a63181a0b48991c7a7844f859bd1e1f3dcd065e372223ce3167179bb9a34a271b"
        );
        _gateOn();
        vm.warp(1_900_000_000);
        feed.set(3000e8, block.timestamp);
        bytes memory v2 = abi.encode(uint256(1000e8), uint64(2_000_000_000), uint256(42), abi.encodePacked(r, s, v));
        assertEq(_buyEth(0.1 ether, v2), 1);
    }
}
