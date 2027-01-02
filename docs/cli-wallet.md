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
terminal), `-yes`, `-api URL` and `-chain-tag T` ([without a node](#without-a-node)).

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
fee was), 2 wrong command line, 3 sent and the outcome is not known. With `-api`
a signed transaction that was handed to the API never ends with 1: its "refused"
or "failed" is what the API says, not what the chain did, so it ends with 3. A
script must not send another transaction in its place on that word.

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
- Before anything is signed, the call or deployment is **tried out** without a
  transaction. If it fails there, the reason is printed and nothing is sent
  (`-force` sends it all the same).
- `-gas N` is the gas to declare. **All of it is paid, used or not, also when
  the contract fails.** The default is what the trial run needed and a margin.
  It is an estimate: the block has another time and random value than the trial,
  and other transactions may come first.
  Where no trial can be made (an older node, an API with it switched off) the
  command says so and declares ten times the least a transaction of that size
  may.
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
- **read** is free, sends nothing and needs no wallet. A node from before this
  operation answers reads for a program on its own machine only, and asks for the
  wallet's password.

## Without a node

`-api https://…` uses a public QWID API ([api-v1.md](api-v1.md)) in place of a
node, for every command but `vote`:

```bash
qwid balance -api https://api.example.org
qwid deploy  -api https://api.example.org lottery.sol
```

The address must be `https://`, or `http://` on this machine; redirects are not
followed. A computer that never ran a node needs one settings file and a wallet
first. The first command does nothing where the settings file exists already.

```bash
mkdir -p ~/.qwid && [ ! -e ~/.qwid/.env ] && printf 'DELEGATED_ACCOUNT=1\nREWARD_PERCENTAGE=0\nHEIGHT_OF_NETWORK=0\n' > ~/.qwid/.env
go run ./cmd/generateNewWallet -genesis
```

### Whom you trust

Your keys and password never leave your computer: the API is sent a signed
transaction. It is somebody else's program all the same. What it can and cannot
do by lying:

- **It cannot change the recipient, the amount, the function or its arguments.**
  They are what you typed, and the signature covers them.
- **It cannot make you sign for another network.** The program signs for the
  mainnet, whose chain tag is built in, and stops if the API names another tag or
  chain ID. `-chain-tag <64 hex>` signs for another network instead; its chain ID
  then comes from the API, and a wrong one only makes a transaction no node takes.
- **It cannot name the signature schemes freely.** They must be the wallet file's
  own. After a chain vote that changed a scheme, open the wallet once with a node
  of your own.
- **It can raise the fee you are shown**: by the gas it says a contract needs, or
  by calling your account an escrow or multisig account. Look at the fee before
  `y`. With `-yes` a fee over ten times the usual one (for a contract: the
  estimate above, itself ten times the least) is refused; a real escrow or
  multisig account therefore sends without `-yes`.
- **It can make a transaction fail for its fee**, with a gas figure that is too low.
- **It can lie about the outcome**: say "refused" or "not in a block" and send the
  transaction on later, for a day or a few. A height the mainnet cannot have
  reached by your computer's clock is refused, since a transaction made for it
  could be kept for months; for another network the height is shown. After
  a "refused" (exit status 3) or another outcome you doubt, ask a node or another
  API about the hash before you send anything in its place. That they do not know
  it is no proof within those days: the API may still be holding it.
- **It can show a false balance, a false result of `read` or a false
  `completed`.** Do not base a payment on them alone. The address of a contract you
  deploy is computed on your computer, never taken from the API.
- **`register` acts on what it says about your keys.** Over an API it therefore
  opens an account **without a recovery commitment**: with one, a false answer
  could make an account that was once recovered (`cmd/recoverKey`) commit to a
  secret that is public already, and anybody could take it. Until you set the
  commitment through a node of your own (web wallet, "Set recovery commitment"),
  your recovery phrase cannot replace a lost or broken key; it still restores the
  wallet. What a false answer can still do is publish a public key early, cancel a
  recovery commitment you set less than a week ago, or set the spare key back to
  the wallet's first one. So `register` never opens an account with `-yes`, nor
  from a wallet whose keys were replaced: use a node of your own for those.
- It learns your address and your IP address.

Not covered: DEX, tokens, locks for other
addresses, escrow cancellation, policy changes, recovery (`cmd/recoverKey`).
Those stay in the web UI, reachable on a server through an SSH tunnel:
`ssh -L 8080:127.0.0.1:8080 user@server`, then `http://localhost:8080`.
