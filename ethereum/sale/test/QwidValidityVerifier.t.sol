// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {QwidValidityVerifier} from "../src/QwidValidityVerifier.sol";

contract StatementFixture {
    function verify(bytes calldata seal, bytes32 imageId, bytes32 digest) external pure {
        require(imageId == bytes32("program") && digest == sha256(abi.encodePacked(bytes32("statement"))) && keccak256(seal) == keccak256("receipt"));
    }
    function verifyProof(bytes32 key, bytes calldata journal, bytes calldata proof) external pure {
        require(key == bytes32("program") && keccak256(journal) == keccak256(abi.encodePacked(bytes32("statement"))) && keccak256(proof) == keccak256("receipt"));
    }
}

contract QwidValidityVerifierTest is Test {
    function testAdaptersBindProgramAndJournalAndPinRuntime() public {
        StatementFixture fixture = new StatementFixture();
        for (uint8 i; i < 2; i++) {
            address impl = address(fixture);
            QwidValidityVerifier adapter = new QwidValidityVerifier(QwidValidityVerifier.System(i), impl, impl.codehash);
            assertTrue(adapter.verify(bytes32("program"), bytes32("statement"), "receipt"));
            assertFalse(adapter.verify(bytes32("other"), bytes32("statement"), "receipt"));
            assertFalse(adapter.verify(bytes32("program"), bytes32("other"), "receipt"));
            assertFalse(adapter.verify(bytes32("program"), bytes32("statement"), "invalid"));
            bytes memory saved = impl.code;
            vm.etch(impl, hex"00");
            assertFalse(adapter.verify(bytes32("program"), bytes32("statement"), "receipt"));
            vm.etch(impl, saved);
        }
    }
}
