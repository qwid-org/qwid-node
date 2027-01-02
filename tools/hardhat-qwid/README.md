# hardhat-qwid

Deploys a contract of a Hardhat 3 project on QWID. It compiles with Hardhat and
hands the code to the [`qwid` command](../../docs/cli-wallet.md), which signs
with your wallet, shows the fee and asks before it sends.

Install `qwid` and add the plugin from this folder:

```bash
npm install --save-dev --install-links /path/to/qwid-node/tools/hardhat-qwid
```

`--install-links` copies the plugin; with a link it would not find your project's
Hardhat. Install it again after you update this repository.

```js
// hardhat.config.js
import qwid from "hardhat-qwid";

export default {
  plugins: [qwid],
  solidity: { version: "0.8.24", settings: { evmVersion: "paris" } },
};
```

`evmVersion: "paris"` is required: newer versions produce instructions the chain
does not have. The plugin refuses such a build before anything is paid.

```bash
npx hardhat qwid-deploy Counter 7
npx hardhat qwid-deploy --qwid "qwid -api https://… -wallet 1" Counter 7
```

Constructor arguments follow the contract's name; write `--` before the first
one that starts with `-`. The exit status is that of `qwid`, and 3 when it was killed.

The gas grows with the size of the code. If your optimizer is on only in the
`production` profile, build with it: `npx hardhat --build-profile production
qwid-deploy …`.

`--qwid` is split at spaces, so a path in it cannot hold one, and it must start
with the `qwid` program itself: `devnet/devnet.sh qwid` does not work there.

It only deploys. Hardhat's own network, tests and console do not talk to QWID,
which has no Ethereum JSON-RPC: use `qwid call` and `qwid read`.
