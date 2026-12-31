# qwid - terminal wallet

`cmd/qwid` is a wallet for a server without a screen. It signs with a local
wallet file and sends to the node over its RPC (loopback by default). Every
command that sends something first prints what it will send and its fee, and
sends only after `y` - or at once with `-yes`.

```bash
go build -o qwid ./cmd/qwid

qwid balance                                    # wallet 0: liquid balance, policy, staking positions
qwid send     -to qwd2… -amount 12.5
qwid stake    -account 1 -amount 1000 [-operator]
qwid unstake  -account 1 -amount 400
qwid withdraw -account 1 -amount 50             # staking rewards into the liquid balance
qwid approve  -tx <64 hex> -to qwd2…            # one signer's approval of a multisig transfer
qwid register                                   # register the wallet's key (opens an unopened account)
qwid vote     -action replace-spare -scheme ML-DSA-65
qwid deploy   lottery.sol                       # contracts: see below
qwid call     -amount 1 qwd2… "enter()"
qwid read     qwd2… "ticketsSold()(uint256)"
```

Flags of every command: `-wallet N` (default 0), `-node IP` (default
127.0.0.1), `-gas-price P` (1..100000, default 10), `-password-file F` (an
owner-only file, `chmod 600`; without it the password is asked on the
terminal), `-yes`.

- **Amounts** are QWD as typed, at most 8 decimals; no exponent, no sign.
- **Recipients** are `qwd2…` or `0x` and 40 hex digits; bare hex is refused
  (it has no checksum).
- **send** refuses a delegated account: use `stake`, `unstake` or `withdraw`.
- **stake / unstake / withdraw**: the node judges the minimum stake, the
  pacing between operations on one position and the rewards available, and
  answers with its reason when it refuses. `-operator` marks the stake as the
  intent to operate that delegated account; the node refuses it into any
  account but its own `DELEGATED_ACCOUNT`.
- **Escrow and multisig accounts**: `send` pays the hold fee itself; the
  transfer waits in the pool until the delay ends or enough signers approve.
  The multisig account proposes the transfer with `send`, and each signer
  runs `approve` with the printed hash and the same recipient, from its own
  wallet. The proposal's own signature is not an approval.
- **register** sends what the web UI's "Register key" sends: the opening of
  an unopened account (an account that only received coins), the committed
  spare's registration, or a vouched registration of a key the chain lacks.
  It says "nothing to register" for a wallet whose keys are in force.
- **vote** works only with the wallet the node mines with, on the node's
  machine. Actions: `pause-primary`, `unpause-primary`, `replace-primary`,
  `replace-spare` (the last two need `-scheme`; a scheme off the protocol's
  list, already in force, or - for the primary - beyond the handshake bound is
  refused before anything is sent, and the error lists the schemes allowed).
- After a timeout the outcome is unknown: check the transaction before sending
  it again, or it may be paid twice.

Exit status: 0 done, 1 refused (nothing was taken) or the contract failed (the
fee was), 2 wrong command line, 3 sent and the outcome is not known.

## Contracts

```bash
qwid deploy [flags] <file.sol> [constructor arguments]
qwid deploy [flags] -bin <file> [-abi <file>] [constructor arguments]
qwid call   [flags] <contract> <function> [arguments]
qwid read   [flags] <contract> <function> [arguments]
```

**Flags go before the first argument.** One written later is refused, never
taken for an argument of the contract; write `--` before the file or the address if one
really is called like a flag. A negative number needs nothing special.

- **deploy** compiles the file with the `solc` on the PATH, as the web wallet
  does (`--evm-version paris`, no `import`). A file with several contracts needs
  `-contract Name`. `-bin` takes compiled code instead and needs no `solc`;
  constructor arguments then need `-abi`.
- **The function** is a full signature, `"transfer(address,uint256)"`, or just
  its name with the contract's ABI: `-abi <file>` or `-source <file.sol>`
  (`-contract Name` too, if the file holds several). To read a result without
  the ABI, add the returned types: `"balanceOf(address)(uint256)"`.
- **Arguments** are checked against their types; a number that does not fit is
  refused, never rounded or wrapped.

  | type | written as |
  |---|---|
  | `address` | `qwd2…`, or `0x` and 40 hex digits |
  | `uint…`, `int…` | whole number, `1000`, `-5` or `0x3e8`, in the contract's own units (1 QWD is `100000000`) |
  | `bool` | `true`, `false` |
  | `string` | the text |
  | `bytes`, `bytesN` | `0x` and hex digits |
  | arrays | `[1,2,3]`, `[[1,2],[3]]`, `["a, b","c"]` |

  Structs are not supported.
- `-amount` is the QWD sent along (default 0). With an ABI, an amount for a
  function that is not payable is refused before it is sent; with a typed
  signature the contract itself refuses it, for the fee.
- `-gas N` is the gas to declare. **All of it is paid, used or not, also when
  the contract fails.** The default is ten times the least a transaction of that
  size may declare.
- Not sent, since it could only cost its fee or go astray: a call to an address
  of the chain itself (staking, rewards, DEX, recovery) or to the wallet's own;
  from an account with an escrow or multisig policy, which runs no contracts;
  code over 49,152 bytes; gas or a balance that does not suffice. An ordinary
  address without a contract is **not** recognised: it accepts the call and
  keeps the amount, so check the address.
- After sending, `deploy` and `call` wait up to 5 minutes for the block and
  print `completed`, with the contract's address, or `failed` with the reason.
  `-no-wait` returns at once. The address of a deployment is computed by the
  wallet and shown before you confirm; should the node report another, the
  command says so and exits with 3.
- The result is that of the newest block, which the network can still replace
  within seconds. The transaction may then have to be sent again, and a failed one
  may yet succeed. Before a script sends coins to a contract it has just deployed,
  or repeats a failed call, let it wait a minute and check with `read` or on the
  explorer.
- **read** is free and sends nothing. The node answers it for a program on its
  own machine only.

Not covered: DEX, tokens, locks for other
addresses, escrow cancellation, policy changes, recovery (`cmd/recoverKey`).
Those stay in the web UI, reachable on a server through an SSH tunnel:
`ssh -L 8080:127.0.0.1:8080 user@server`, then `http://localhost:8080`.
