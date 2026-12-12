// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {DeployAttested} from "../script/Deploy.s.sol";
import {QwidSale} from "../src/QwidSale.sol";
import {QwidAttestedBridge} from "../src/QwidAttestedBridge.sol";
import {MockFeed} from "./mocks/MockFeed.sol";
import {MockUSDC} from "./mocks/MockUSDC.sol";

/// DeployAttested with an approved commitment, as the owner sets it after approving a set.
contract ApprovedDeployAttested is DeployAttested {
    bytes32 internal immutable commitment;

    constructor(bytes32 c) {
        commitment = c;
    }

    function approvedCommitment() public view override returns (bytes32) {
        return commitment;
    }
}

/// The attested deployment refuses bad attester sets, an attester holding a seller role and, until the owner
/// approves one, every set; past the gate only the approved set deploys (review rev-attested-a L-1, I-7).
contract DeployAttestedTest is Test {
    uint256 constant SIGNER_KEY = 0x5161;
    address constant OWNER = address(0x0E);
    address constant CONFIRMER = address(0xC0FFEE);
    address constant TREASURY = address(0x7EA5);
    address constant DEPLOYER = address(0xD3);
    address constant A0 = address(0xA0);
    address constant A1 = address(0xA1);
    address constant A2 = address(0xA2);
    bytes20 constant QWID = bytes20(uint160(0x1234));

    function _env(address a0, address a1, address a2, bytes32 tag, address hot, address signer) internal {
        vm.setEnv("ATTESTER_0", vm.toString(a0));
        vm.setEnv("ATTESTER_1", vm.toString(a1));
        vm.setEnv("ATTESTER_2", vm.toString(a2));
        vm.setEnv("QWID_CHAIN_TAG", vm.toString(tag));
        vm.setEnv("QWID_HOT_ACCOUNT", vm.toString(hot));
        vm.setEnv("VOUCHER_SIGNER", vm.toString(signer));
    }

    function _attesters(address a0, address a1, address a2) internal {
        _env(a0, a1, a2, bytes32("network"), address(5), vm.addr(SIGNER_KEY));
    }

    function _digest(QwidSale sale, address b, uint256 maxUsd, uint64 expiry, uint256 nonce)
        internal
        view
        returns (bytes32)
    {
        bytes32 domain = keccak256(
            abi.encode(
                keccak256("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"),
                keccak256("QwidSale"),
                keccak256("1"),
                block.chainid,
                address(sale)
            )
        );
        return keccak256(
            abi.encodePacked(
                "\x19\x01", domain, keccak256(abi.encode(sale.VOUCHER_TYPEHASH(), b, QWID, maxUsd, expiry, nonce))
            )
        );
    }

    /// One test: vm.setEnv writes the process environment, which forge's parallel tests would share.
    function test_refusesBadSetsAndDeploysTheApprovedOne() public {
        vm.warp(1_000_000);
        MockUSDC usdc = new MockUSDC();
        vm.setEnv("OWNER", vm.toString(OWNER));
        vm.setEnv("CONFIRMER", vm.toString(CONFIRMER));
        vm.setEnv("TREASURY", vm.toString(TREASURY));
        vm.setEnv("DEPLOYER", vm.toString(DEPLOYER));
        vm.setEnv("USDC", vm.toString(address(usdc)));
        vm.setEnv("ETH_USD_FEED", vm.toString(address(new MockFeed(3000e8))));
        vm.setEnv("USDC_USD_FEED", vm.toString(address(new MockFeed(1e8))));
        vm.setEnv("PRICE_USD", "10000000");
        vm.setEnv("CAMPAIGN_START", vm.toString(block.timestamp));
        vm.setEnv("CAMPAIGN_END", vm.toString(block.timestamp + 365 days));
        vm.setEnv("BUYER_CAP_USD", "1000000000000"); // 10,000 USD
        address signer = vm.addr(SIGNER_KEY);

        // Without the owner's approval nothing deploys; zero and duplicate attesters and attesters holding a seller
        // role are refused before that.
        DeployAttested unapproved = new DeployAttested();
        _attesters(A0, address(0), A2);
        vm.expectRevert(bytes("zero attester"));
        unapproved.run();
        address[3][3] memory dups = [[A0, A0, A2], [A0, A1, A0], [A0, A1, A1]];
        for (uint256 i = 0; i < 3; i++) {
            _attesters(dups[i][0], dups[i][1], dups[i][2]);
            vm.expectRevert(bytes("duplicate attester"));
            unapproved.run();
        }
        address[5] memory roles = [OWNER, CONFIRMER, TREASURY, DEPLOYER, signer];
        for (uint256 j = 0; j < 5; j++) {
            address[3] memory att = [A0, A1, A2];
            att[j % 3] = roles[j];
            _attesters(att[0], att[1], att[2]);
            vm.expectRevert(bytes("an attester holds a seller role"));
            unapproved.run();
        }
        _attesters(A0, A1, A2);
        vm.expectRevert(bytes("attested deployment awaits the owner's approval"));
        unapproved.run();

        // Past the gate: every element of the approved commitment is checked.
        DeployAttested d = new ApprovedDeployAttested(
            keccak256(abi.encode(uint256(31337), [A0, A1, A2], bytes32("network"), bytes20(address(5))))
        );
        bytes memory differ = bytes("attesters, network or hot account differ from the approved set");
        _env(A0, A1, address(0xA3), bytes32("network"), address(5), signer);
        vm.expectRevert(differ);
        d.run();
        _env(A1, A0, A2, bytes32("network"), address(5), signer);
        vm.expectRevert(differ);
        d.run();
        _env(A0, A1, A2, bytes32("other"), address(5), signer);
        vm.expectRevert(differ);
        d.run();
        _env(A0, A1, A2, bytes32("network"), address(6), signer);
        vm.expectRevert(differ);
        d.run();
        _attesters(A0, A1, A2);
        vm.chainId(1);
        vm.expectRevert(differ);
        d.run();
        vm.chainId(31337);
        _env(A0, A1, A2, bytes32("network"), address(5), address(0));
        vm.expectRevert(bytes("campaign signer required"));
        d.run();
        // The seller's owner and confirmer keys as two attesters: refused, even with a commitment approving them.
        DeployAttested sellerKeys = new ApprovedDeployAttested(
            keccak256(abi.encode(uint256(31337), [OWNER, CONFIRMER, A2], bytes32("network"), bytes20(address(5))))
        );
        _attesters(OWNER, CONFIRMER, A2);
        vm.expectRevert(bytes("an attester holds a seller role"));
        sellerKeys.run();

        // The approved set deploys, the bridge at the deployer's nonce, the sale at nonce + 1, bound to each other.
        _attesters(A0, A1, A2);
        uint64 n = vm.getNonce(DEPLOYER);
        QwidSale sale = d.run();
        assertEq(address(sale), vm.computeCreateAddress(DEPLOYER, n + 1));
        QwidAttestedBridge bridge = QwidAttestedBridge(address(sale.deliveryBridge()));
        assertEq(address(bridge), vm.computeCreateAddress(DEPLOYER, n));
        assertEq(bridge.saleContract(), address(sale));
        assertEq(bridge.deliveryAccount(), bytes20(address(5)));
        assertEq(bridge.qwidChainTag(), bytes32("network"));
        assertTrue(bridge.attester0() == A0 && bridge.attester1() == A1 && bridge.attester2() == A2);
        assertEq(sale.owner(), OWNER);
        assertEq(sale.confirmer(), CONFIRMER);
        assertEq(sale.treasury(), TREASURY);
        assertEq(sale.voucherSigner(), signer);
        assertTrue(sale.voucherRequired());

        // A voucher purchase, delivered and approved by two attesters, confirms and pays the treasury.
        vm.startPrank(OWNER);
        sale.setLimits(10e8, 1_000_000e8);
        sale.setRemainingQwd(10_000_000e8);
        vm.stopPrank();
        address buyer = address(0xB0B);
        vm.deal(buyer, 1 ether);
        uint64 expiry = uint64(block.timestamp + 1 hours);
        (uint8 v, bytes32 r, bytes32 s) = vm.sign(SIGNER_KEY, _digest(sale, buyer, 3000e8, expiry, 1));
        vm.prank(buyer);
        uint256 id = sale.buyWithETH{value: 1 ether}(
            QWID, 0, abi.encode(uint256(3000e8), expiry, uint256(1), abi.encodePacked(r, s, v))
        );
        uint64 t0 = uint64(block.timestamp);
        vm.warp(t0 + 14 days);
        vm.prank(CONFIRMER);
        sale.accept(id);
        bytes32 h = keccak256("qwid delivery");
        uint64 amount = sale.purchases(id).qwdAmount;
        vm.prank(A0);
        bridge.approve(id, h, QWID, amount, t0 + 14 days, t0 + 15 days);
        vm.prank(A2);
        bridge.approve(id, h, QWID, amount, t0 + 14 days, t0 + 15 days);
        vm.prank(CONFIRMER);
        sale.confirm(id, h);
        assertEq(TREASURY.balance, 1 ether);
    }
}
