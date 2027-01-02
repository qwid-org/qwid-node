import { task } from "hardhat/config";

// npx hardhat qwid-deploy <contract> [constructor arguments and qwid flags]
const plugin = {
  id: "hardhat-qwid",
  npmPackage: "hardhat-qwid",
  tasks: [
    task("qwid-deploy", "Deploy a contract on QWID with the qwid command")
      .addPositionalArgument({ name: "contract", description: "The contract's name, or its full name file.sol:Name" })
      .addVariadicArgument({ name: "args", description: "Constructor arguments", defaultValue: [] })
      .addOption({ name: "qwid", description: "The qwid command and its own flags, for example \"qwid -api https://… -wallet 1\"", defaultValue: "qwid" })
      .setAction(() => import("./deploy.js"))
      .build(),
  ],
};

export default plugin;
