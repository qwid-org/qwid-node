// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {QwidDeliveryBridge} from "../src/QwidDeliveryBridge.sol";
import {Test} from "forge-std/Test.sol";
import {QwidLightClient, IQwidValidityVerifier} from "../src/QwidLightClient.sol";

contract JournalFixture is IQwidValidityVerifier {
    mapping(bytes32 => bytes32) public approved;
    function allow(bytes32 image, bytes32 expected) external { approved[expected] = image; }
    function verify(bytes32 program, bytes32 journal, bytes calldata proof) external view returns (bool) {
        return program != 0 && program == approved[journal] && keccak256(proof) == keccak256("test");
    }
}

contract QwidLightClientTest is Test {
    JournalFixture verifier;
    QwidLightClient client;
    bytes32 constant G = bytes32("genesis");
    bytes32 constant TAG = bytes32("network");

    function setUp() public {
        vm.warp(1000);
        verifier = new JournalFixture();
        QwidLightClient.Header memory initial = QwidLightClient.Header(G,G,G,0,10);
        verifier.allow("genesis", keccak256(abi.encode("QwidSale/genesis/v2", TAG, initial)));
        client = new QwidLightClient(verifier, QwidLightClient.Programs("genesis","block","batch","receipt"), TAG, initial, 100,10,"test");
    }

    function add(bytes32 parent, bytes32 hash, uint32 height, uint64 ts, bytes32 ticket) private {
        QwidLightClient.Header memory h = QwidLightClient.Header(hash,hash,hash,ticket,ts);
        verifier.allow("block", keccak256(abi.encode("QwidSale/block/v2",TAG,G,parent,parent,parent,height,h)));
        client.submitHeader(parent,h,"test");
    }

    function testCanonicalAncestryFreshnessAndReceiptBinding() public {
        bytes32 a = bytes32("a"); bytes32 b = bytes32("b");
        add(G,a,1,995,0);
        add(a,bytes32("a2"),2,998,0);
        vm.warp(1011);
        assertTrue(client.confirmedAnchor(a,1));
        assertFalse(client.confirmedAnchor(a,2));
        bytes32 statement = keccak256("order");
        verifier.allow("receipt", keccak256(abi.encode("QwidSale/receipt/v2",TAG,G,a,a,a,statement)));
        assertTrue(client.verifySettlement(a,statement,"test"));
        assertFalse(client.verifySettlement(a,bytes32("different"),"test"));
        add(G,b,1,994,0);
        add(b,bytes32("b2"),2,999,0);
        assertEq(client.tip(),bytes32("b2"));
        assertFalse(client.confirmedAnchor(b,1));
        vm.warp(1021);
        assertFalse(client.confirmedAnchor(a,1));
        assertTrue(client.confirmedAnchor(b,1));
        vm.warp(1100);
        assertFalse(client.confirmedAnchor(b,1));
    }

    function testRapidExtensionCannotSkipNewAnchorsContestInterval() public {
        add(G, bytes32("a"), 1, 999, 0);
        vm.warp(1020);
        add(bytes32("a"), bytes32("b"), 2, 1019, 0);
        add(bytes32("b"), bytes32("c"), 3, 1020, 0);
        assertTrue(client.isLive());
        assertFalse(client.confirmedAnchor(bytes32("b"), 1));
        vm.warp(1030);
        assertTrue(client.confirmedAnchor(bytes32("b"), 1));
    }

    function testContextBoundAtGenesisAndOnEachBranch() public {
        QwidLightClient.Header memory initial = QwidLightClient.Header(G,G,bytes32("other"),0,10);
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        new QwidLightClient(verifier, QwidLightClient.Programs("genesis","block","batch","receipt"), TAG, initial, 100,10,"test");
        QwidLightClient.Header memory h = QwidLightClient.Header(bytes32("b"),G,bytes32("new context"),0,999);
        verifier.allow("block", keccak256(abi.encode("QwidSale/block/v2",TAG,G,G,G,bytes32("other"),uint32(1),h)));
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        client.submitHeader(G,h,"test");
        verifier.allow("block", keccak256(abi.encode("QwidSale/block/v2",TAG,G,G,G,G,uint32(1),h)));
        client.submitHeader(G,h,"test");
        assertEq(client.contextRoot(h.hash), h.context);
        assertEq(client.contextRoot(G), G);
    }

    function allowBatch(QwidLightClient.Header[] memory hs) private {
        verifier.allow("batch", keccak256(abi.encode("QwidSale/batch/v1",TAG,G,G,G,G,uint32(0),keccak256(abi.encode(hs)))));
    }

    function testBatchOverlapForkAndIntermediateAnchors() public {
        QwidLightClient.Header[] memory hs = new QwidLightClient.Header[](3);
        for (uint256 i; i < hs.length; ++i) {
            bytes32 hash = bytes32(i+1);
            hs[i] = QwidLightClient.Header(hash,hash,hash,0,uint64(983+3*i));
        }
        allowBatch(hs);
        client.submitBatch(G,hs,"test");
        vm.warp(1011);
        assertTrue(client.confirmedAnchor(hs[1].hash,1));
        bytes32 old = hs[1].hash;
        QwidDeliveryBridge bridge = new QwidDeliveryBridge(client,TAG,bytes20(address(11)),address(this),1);
        bytes32 txHash = bytes32("native payment");
        bytes20 recipient = bytes20(address(12));
        bytes32 statement = bridge.statementOf(9,txHash,recipient,100,900,2000);
        verifier.allow("receipt", keccak256(abi.encode("QwidSale/receipt/v2",TAG,G,old,old,old,statement)));
        bridge.submit(9,txHash,recipient,100,900,2000,old,"test");
        assertTrue(bridge.isSettled(address(this),9,txHash,recipient,100,900,2000));
        hs[1] = QwidLightClient.Header(bytes32("fork"),G,G,0,985);
        hs[2] = QwidLightClient.Header(bytes32("tip"),G,G,0,990);
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        client.submitBatch(G,hs,"test");
        allowBatch(hs);
        client.submitBatch(G,hs,"test");
        assertEq(client.tip(),hs[2].hash);
        assertTrue(client.confirmedAnchor(hs[0].hash,2));
        assertFalse(client.confirmedAnchor(hs[1].hash,1));
        vm.warp(1022);
        assertTrue(client.confirmedAnchor(hs[1].hash,1));
        assertFalse(client.confirmedAnchor(old,1));
        assertFalse(bridge.isSettled(address(this),9,txHash,recipient,100,900,2000));
        client.submitBatch(G,hs,"test");
        assertTrue(client.confirmedAnchor(hs[1].hash,1));
    }

    function testBatchIsAtomicAndBounded() public {
        QwidLightClient.Header[] memory hs = new QwidLightClient.Header[](2);
        hs[0] = QwidLightClient.Header(bytes32("one"),G,G,0,995);
        hs[1] = QwidLightClient.Header(G,G,G,0,999);
        allowBatch(hs);
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        client.submitBatch(G,hs,"test");
        assertEq(client.contextRoot(hs[0].hash),0);
        assertEq(client.tip(),G);
        hs = new QwidLightClient.Header[](client.MAX_BATCH()+1);
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        client.submitBatch(G,hs,"test");
    }

    function testGasForThirtyTwoNewAnchors() public {
        QwidLightClient.Header[] memory hs = new QwidLightClient.Header[](client.MAX_BATCH());
        for (uint256 i; i < hs.length; ++i) {
            bytes32 hash = bytes32(i+1);
            hs[i] = QwidLightClient.Header(hash,hash,hash,hash,uint64(900+i));
        }
        allowBatch(hs);
        uint256 beforeCall = gasleft();
        client.submitBatch(G,hs,"test");
        emit log_named_uint("batch insertion gas (fixture verifier, heights 1-32)",beforeCall-gasleft());
        assertEq(client.tip(),hs[31].hash);
    }

    function testUnverifiedHeaderRejected() public {
        vm.expectRevert(QwidLightClient.InvalidCheckpoint.selector);
        client.submitHeader(G,QwidLightClient.Header(bytes32("new"),bytes32("state"),G,0,999),"test");
    }
}
