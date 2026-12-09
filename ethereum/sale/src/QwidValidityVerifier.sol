// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IQwidValidityVerifier} from "./QwidLightClient.sol";

interface IRiscZeroProofVerifier {
    function verify(bytes calldata seal, bytes32 imageId, bytes32 journalDigest) external view;
}

interface ISP1ProofVerifier {
    function verifyProof(bytes32 programKey, bytes calldata publicValues, bytes calldata proof) external view;
}

/// The consensus guest must commit exactly the 32-byte QWID statement digest.
/// Deploy against the reviewed, version-specific verifier implementation.
contract QwidValidityVerifier is IQwidValidityVerifier {
    enum System { RiscZero, SP1 }
    System public immutable system;
    address public immutable implementation;
    bytes32 public immutable implementationHash;

    error InvalidImplementation();

    constructor(System selected, address target, bytes32 expectedRuntimeHash) {
        if (target.code.length == 0 || target.codehash != expectedRuntimeHash) revert InvalidImplementation();
        system = selected;
        implementation = target;
        implementationHash = expectedRuntimeHash;
    }

    function verify(bytes32 program, bytes32 journal, bytes calldata proof) external view returns (bool) {
        if (implementation.codehash != implementationHash || program == 0 || proof.length == 0) return false;
        if (system == System.RiscZero) {
            try IRiscZeroProofVerifier(implementation).verify(proof, program, sha256(abi.encodePacked(journal))) {
                return true;
            } catch { return false; }
        }
        try ISP1ProofVerifier(implementation).verifyProof(program, abi.encodePacked(journal), proof) {
            return true;
        } catch { return false; }
    }
}
