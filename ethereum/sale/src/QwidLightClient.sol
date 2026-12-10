// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IQwidLightClient} from "./QwidDeliveryBridge.sol";

/// The verified program commits to its public journal. Both proof types
/// use distinct domains and include the network and protocol commitments.
interface IQwidValidityVerifier {
    function verify(bytes32 program, bytes32 journal, bytes calldata proof) external view returns (bool);
}

contract QwidLightClient is IQwidLightClient {
    struct Header {
        bytes32 hash;
        bytes32 state; // State after executing this block.
        bytes32 context; // Auxiliary consensus state after the same block.
        bytes32 ticket;
        uint64 timestamp;
    }

    struct Node {
        Header header;
        uint32 height;
        uint64 canonicalSince;
        bytes32 parent;
        // Ancestor at height h & (h - 1). At odd heights the parent suffices.
        bytes32 skip;
    }

    IQwidValidityVerifier public immutable verifier;
    struct Programs {
        bytes32 genesis;
        bytes32 blockTransition;
        bytes32 batch;
        bytes32 settlement;
    }
    bytes32 public immutable genesisProgram;
    bytes32 public immutable blockProgram;
    bytes32 public immutable batchProgram;
    bytes32 public immutable settlementProgram;
    bytes32 public immutable qwidChainTag;
    bytes32 public immutable genesis;
    uint64 public immutable maxTipAge;
    uint64 public immutable contestInterval;
    mapping(bytes32 => Node) private nodes;
    bytes32 public tip;
    uint32 public constant MAX_REWIND = 128;

    error InvalidCheckpoint();
    event Checkpoint(bytes32 indexed hash, bytes32 indexed parent, uint32 height);
    event TipChanged(bytes32 indexed hash);

    constructor(IQwidValidityVerifier verifier_, Programs memory programs, bytes32 tag, Header memory initial,
        uint64 maxAge, uint64 contest, bytes memory genesisProof) {
        if (address(verifier_).code.length == 0 || programs.genesis == 0 || programs.blockTransition == 0 ||
            programs.batch == 0 || programs.settlement == 0 || tag == 0 || initial.hash == 0 ||
            initial.state == 0 || initial.context == 0 || initial.timestamp > block.timestamp || maxAge == 0 || contest == 0) revert InvalidCheckpoint();
        bytes32 journal = keccak256(abi.encode("QwidSale/genesis/v2", tag, initial));
        if (!verifier_.verify(programs.genesis, journal, genesisProof)) revert InvalidCheckpoint();
        verifier = verifier_;
        genesisProgram = programs.genesis;
        blockProgram = programs.blockTransition;
        batchProgram = programs.batch;
        settlementProgram = programs.settlement;
        genesis = initial.hash;
        qwidChainTag = tag;
        maxTipAge = maxAge;
        contestInterval = contest;
        nodes[initial.hash].header = initial;
        nodes[initial.hash].canonicalSince = uint64(block.timestamp);
        tip = initial.hash;
    }

    function submitHeader(bytes32 parent, Header calldata h, bytes calldata proof) external {
        Node storage p = nodes[parent];
        if (parent == 0 || p.header.hash == 0 || h.hash == 0 || nodes[h.hash].header.hash != 0 ||
            h.state == 0 || h.context == 0 || h.timestamp > block.timestamp) revert InvalidCheckpoint();
        uint32 height = p.height + 1;
        bytes32 journal = keccak256(abi.encode("QwidSale/block/v2", qwidChainTag, genesis, parent, p.header.state, p.header.context, height, h));
        if (!verifier.verify(blockProgram, journal, proof)) revert InvalidCheckpoint();
        _append(parent, height, h);
    }

    uint256 public constant MAX_BATCH = 32;

    /// The guest must validate each full transition in order, committing every intermediate header.
    function submitBatch(bytes32 parent, Header[] calldata headers, bytes calldata proof) external {
        Node storage p = nodes[parent];
        if (p.header.hash == 0 || headers.length == 0 || headers.length > MAX_BATCH) revert InvalidCheckpoint();
        uint32 height = p.height;
        bytes32 journal = keccak256(abi.encode("QwidSale/batch/v1", qwidChainTag, genesis, parent,
            p.header.state, p.header.context, height, keccak256(abi.encode(headers))));
        if (!verifier.verify(batchProgram, journal, proof)) revert InvalidCheckpoint();
        for (uint256 i; i < headers.length; ++i) {
            Header calldata h = headers[i];
            ++height;
            if (h.hash == 0 || h.state == 0 || h.context == 0 || h.timestamp > block.timestamp) revert InvalidCheckpoint();
            Node storage known = nodes[h.hash];
            if (known.header.hash == 0) {
                _append(parent, height, h);
            } else if (known.height != height || known.parent != parent ||
                known.header.state != h.state || known.header.context != h.context ||
                known.header.ticket != h.ticket || known.header.timestamp != h.timestamp) {
                revert InvalidCheckpoint();
            }
            parent = h.hash;
        }
    }

    function _append(bytes32 parent, uint32 height, Header calldata h) private {
        Node storage child = nodes[h.hash];
        child.header = h;
        child.height = height;
        child.parent = parent;
        if ((height & 1) == 0) child.skip = _ancestorAt(parent, height & (height - 1));
        emit Checkpoint(h.hash, parent, height);
        uint32 oldHeight = nodes[tip].height;
        if (height > oldHeight || (height == oldHeight && _winsTie(h.hash, tip))) {
            // Only the newly canonical suffix starts a new contest. A common
            // ancestor keeps its original confirmation time.
            bytes32 old = tip;
            bytes32 fresh = h.hash;
            if (height > oldHeight) fresh = parent;
            bytes32 fork = fresh;
            uint32 rewind;
            while (fork != old) {
                if (++rewind > MAX_REWIND) revert InvalidCheckpoint();
                fork = nodes[fork].parent;
                old = nodes[old].parent;
            }
            fresh = h.hash;
            while (fresh != fork) {
                nodes[fresh].canonicalSince = uint64(block.timestamp);
                fresh = nodes[fresh].parent;
            }
            tip = h.hash;
            emit TipChanged(h.hash);
        }
    }

    function _ancestorAt(bytes32 hash, uint32 target) private view returns (bytes32) {
        uint32 height = nodes[hash].height;
        while (height > target) {
            uint32 skipHeight = height & (height - 1);
            if ((height & 1) == 0 && skipHeight >= target) {
                hash = nodes[hash].skip;
                height = skipHeight;
            } else {
                hash = nodes[hash].parent;
                --height;
            }
        }
        return hash;
    }

    // BetterAtEqualHeight compares the first differing blocks on the common parent.
    function _winsTie(bytes32 a, bytes32 b) private view returns (bool) {
        while (nodes[a].parent != nodes[b].parent) {
            bytes32 x = nodes[a].skip;
            bytes32 y = nodes[b].skip;
            if (x != y) { a = x; b = y; }
            else { a = nodes[a].parent; b = nodes[b].parent; }
        }
        Header storage xh = nodes[a].header;
        Header storage yh = nodes[b].header;
        if (xh.timestamp != yh.timestamp) return xh.timestamp < yh.timestamp;
        uint128 xv = uint128(uint256(xh.ticket) >> 128) & uint128(uint256(xh.ticket));
        uint128 yv = uint128(uint256(yh.ticket) >> 128) & uint128(uint256(yh.ticket));
        if (xv != yv) return xv < yv;
        return a < b;
    }

    function contextRoot(bytes32 anchor) external view returns (bytes32) {
        return nodes[anchor].header.context;
    }

    function isLive() public view returns (bool) {
        return tip != genesis && block.timestamp <= uint256(nodes[tip].header.timestamp) + maxTipAge &&
            block.timestamp >= uint256(nodes[genesis].canonicalSince) + contestInterval;
    }

    function confirmedAnchor(bytes32 anchor, uint32 depth) external view returns (bool) {
        if (!isLive() || anchor == 0 || nodes[anchor].header.hash == 0) return false;
        bytes32 hash = tip;
        uint32 h = nodes[hash].height;
        uint32 target = nodes[anchor].height;
        if (block.timestamp < uint256(nodes[anchor].canonicalSince) + contestInterval) return false;
        if (target > h || h - target < depth) return false;
        return _ancestorAt(hash, target) == anchor;
    }

    function verifySettlement(bytes32 anchor, bytes32 statement, bytes calldata proof) external view returns (bool) {
        if (anchor == 0 || nodes[anchor].header.hash == 0) return false;
        bytes32 journal = keccak256(abi.encode("QwidSale/receipt/v2", qwidChainTag, genesis, anchor, nodes[anchor].header.state, nodes[anchor].header.context, statement));
        return verifier.verify(settlementProgram, journal, proof);
    }
}
