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

Not covered: contract calls and deployment, DEX, tokens, locks for other
addresses, escrow cancellation, policy changes, recovery (`cmd/recoverKey`).
Those stay in the web UI, reachable on a server through an SSH tunnel:
`ssh -L 8080:127.0.0.1:8080 user@server`, then `http://localhost:8080`.
