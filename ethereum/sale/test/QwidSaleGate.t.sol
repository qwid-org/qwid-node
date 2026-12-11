// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {AggregatorV3Interface} from "@chainlink/src/v0.8/shared/interfaces/AggregatorV3Interface.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {MockDeliveryBridge} from "./mocks/MockDeliveryBridge.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";

contract QwidSaleGateTest is Test {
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
    uint256 signerKey = 0x5167;
    address signer;

    bytes32 constant VOUCHER_TYPEHASH =
        keccak256("Voucher(address buyer,bytes20 qwid,uint256 maxUsd,uint64 expiry,uint256 nonce)");

    function setUp() public {
        vm.warp(1_000_000);
        signer = vm.addr(signerKey);
        vm.etch(address(usdFeed), type(MockFeed).runtimeCode);
        usdFeed.set(1e8, block.timestamp);
        vm.etch(address(bridge), type(MockDeliveryBridge).runtimeCode);
        feed = new MockFeed(3000e8);
        usdc = new MockUSDC();
        sale = new QwidSale(owner, confirmer, treasury, IERC20(address(usdc)), AggregatorV3Interface(address(feed)), AggregatorV3Interface(address(usdFeed)), 1e7, 0, type(uint64).max, bridge, address(0), 0);
        vm.startPrank(owner);
        sale.setLimits(10e8, 1_000_000e8);
        sale.setRemainingQwd(10_000_000e8);
        vm.stopPrank();
        vm.deal(buyer, 100 ether);
        usdc.mint(buyer, 1_000_000e6);
        vm.prank(buyer);
        usdc.approve(address(sale), type(uint256).max);
    }

    function testCampaignRequiresVouchersEvenAfterOwnerRotation() public {
        bytes memory init = bytes.concat(vm.getCode("QwidSale.sol:QwidSale"), abi.encode(owner,confirmer,treasury,usdc,feed,
            usdFeed,uint256(1e7),uint64(0),type(uint64).max,bridge,signer,uint256(1000e8)));
        bytes32 salt = keccak256("campaign");
        address predicted = address(uint160(uint256(keccak256(abi.encodePacked(hex"ff",address(this),salt,keccak256(init))))));
        MockDeliveryBridge(address(bridge)).configure(predicted,bytes32("network"),bytes20(address(1)));
        address deployed;
        assembly { deployed := create2(0,add(init,32),mload(init),salt) }
        QwidSale campaign = QwidSale(deployed);
        assertEq(address(campaign),predicted);
        vm.startPrank(owner);
        assertEq(campaign.perAddressCapUsd(),1000e8);
        vm.expectRevert(QwidSale.InvalidBuyerCap.selector);
        campaign.setPerAddressCapUsd(0);
        campaign.setVoucherSigner(address(21));
        vm.expectRevert(QwidSale.VoucherRequired.selector);
        campaign.setVoucherSigner(address(0));
        vm.stopPrank();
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
        vm.warp(block.timestamp + 15 days);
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
        bridge.record(address(sale),id,bytes32(uint256(1)),qwid,30000e8,uint64(block.timestamp+14 days),uint64(block.timestamp+15 days));
        vm.warp(block.timestamp+14 days);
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
        assertEq(address(sale), 0x5991A2dF15A8F6A256D3Ec51E99254Cd3fb576A9);
        assertEq(signer, 0xd73764acCE7E1813C35c3B347201d6407DcAdA32);
        bytes32 d = _digest(buyer, qwid, 1000e8, 2_000_000_000, 42);
        assertEq(d, 0xda014576036482aed0d55b7dd252e699aa409dc22d436f4ce9269f8a7718223e);
        (uint8 v, bytes32 r, bytes32 s) = vm.sign(signerKey, d);
        assertEq(
            abi.encodePacked(r, s, v),
            hex"0eaeb4497faf266821da860e02c47b3ff32ad2c3d00a379ff4a089c1915f95cd1908674517e5529b44a55acab24f5d67ea3f4e89e212e2ca01c1dbc54d53e7051c"
        );
        _gateOn();
        vm.warp(1_900_000_000);
        feed.set(3000e8, block.timestamp);
        bytes memory v2 = abi.encode(uint256(1000e8), uint64(2_000_000_000), uint256(42), abi.encodePacked(r, s, v));
        assertEq(_buyEth(0.1 ether, v2), 1);
    }
}
