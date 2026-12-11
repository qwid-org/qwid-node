// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {DeployAttested} from "../script/Deploy.s.sol";

/// The attested deployment refuses bad attester sets and, until the owner approves one, every set.
contract DeployAttestedTest is Test {
    function _env(address a0, address a1, address a2) internal {
        vm.setEnv("ATTESTER_0", vm.toString(a0));
        vm.setEnv("ATTESTER_1", vm.toString(a1));
        vm.setEnv("ATTESTER_2", vm.toString(a2));
        vm.setEnv("QWID_CHAIN_TAG", vm.toString(bytes32("network")));
        vm.setEnv("QWID_HOT_ACCOUNT", vm.toString(address(5)));
    }

    function test_refusesZeroAttester() public {
        _env(address(0xA0), address(0), address(0xA2));
        DeployAttested d = new DeployAttested();
        vm.expectRevert(bytes("zero attester"));
        d.run();
    }

    function test_refusesDuplicateAttester() public {
        _env(address(0xA0), address(0xA1), address(0xA0));
        DeployAttested d = new DeployAttested();
        vm.expectRevert(bytes("duplicate attester"));
        d.run();
    }

    function test_refusesUntilApproved() public {
        _env(address(0xA0), address(0xA1), address(0xA2));
        DeployAttested d = new DeployAttested();
        vm.expectRevert(bytes("attested deployment awaits the owner's approval"));
        d.run();
    }
}
