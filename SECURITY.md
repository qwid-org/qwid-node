# Security policy

## Reporting a vulnerability

Report privately in one of two ways:

- on GitHub: [Report a vulnerability](https://github.com/qwid-org/qwid-node/security/advisories/new)
  (needs a GitHub account)
- by e-mail to **support@qwid.org**, with the subject `SECURITY`

Please do not open a public issue, and keep the details private for as long as
"What happens next" below asks.

A useful report has:

- what is affected: the program or file, and the release tag or commit
- what an attacker gains, and what they need to start with
- steps, a test or a script that reproduces it on a network of your own
- your QWID address (`qwd2…`), if you want a reward

Never send a private key, a recovery phrase or a wallet password. We will not
ask for one.

## What happens next

| Step | When |
|---|---|
| We confirm that we received the report | within 3 days |
| We say whether we accept it, and at what severity | within 14 days |
| We release a fix, or tell you the plan for one | critical and high: as soon as we can, with news at least every 14 days |
| You may publish | once the fix is released, or 90 days after the report, whichever is first |

If a fix needs every operator to upgrade, we may ask you to wait a little longer.
We name you in the release notes if you wish.

## Rewards

Rewards are paid in QWD by the QWID foundation, to the address in your report,
within 30 days of the fix. QWD is not traded on an exchange today, so we state no
value in another currency.

| Severity | Reward | Examples |
|---|---|---|
| Critical | 50,000 to 100,000 QWD | spending coins without the owner's key; creating coins outside the rules; making honest nodes disagree about the state; stopping the whole network with little stake or cost; reading a private key remotely |
| High | 10,000 to 50,000 QWD | crashing or stalling a node remotely with a few messages; taking over a delegated account or an escrow or multisig account's policy; blocking a user from their funds; taking over another user's account on wallet.qwid.org |
| Medium | 2,000 to 10,000 QWD | a wallet that shows one transaction and signs another; making one node do far more work than the sender pays for; bypassing a limit with a real effect |
| Low | 500 to 2,000 QWD | a defect with a small but real security effect |

- We set the amount by effect, by how easy the attack is and by the quality of the
  report. A working test or a correct fix raises it.
- The programme holds 500,000 QWD in total. When it is used up, we say so here.
  Reports accepted before that are paid.
- The first report of a defect is the one rewarded. Several effects of one cause
  are one report.
- A defect we already know about is not rewarded. In that case we tell you when
  we recorded it.
- The people who wrote or were paid to review the affected code are not eligible.

## In scope

- the latest `mainnet-v…` release and the `main` branch of this repository: the
  node, consensus, networking, contract execution, wallets, public API and
  explorer
- the latest `desktop-v…` release of the desktop wallet, and the phone app's code
  in `mobile/`
- the live services wallet.qwid.org, explorer.qwid.org and qwid.org, within the
  testing rules below

## Out of scope

- the limits listed under "Known limits" on
  [qwid.org/audit.html](https://qwid.org/audit.html) and in
  [CLAUDE.md](CLAUDE.md), unless you show a worse effect than the one described
- plain traffic floods, spam that pays its fees, and attacks that need control of
  most of the stake
- attacks that need the victim's unlocked computer, password or recovery phrase
- social engineering, phishing and physical access
- contracts and tokens that users deployed themselves
- the QWD sale contracts and programs (`ethereum/sale`, `cmd/saleBot`), which are
  not in use
- defects in liboqs, RocksDB or another library, unless the way QWID uses it makes
  them exploitable. Please report the others to their authors
- scanner output, missing headers and old version numbers without a working attack

## Testing rules

- Test on a network of your own. [docs/genesis-procedure.md](docs/genesis-procedure.md)
  describes how to start one.
- Do not attack the mainnet or other people's nodes, and do not overload the live
  services.
- Use only accounts that are yours. If you come across another person's data, stop,
  do not keep it and tell us.
- Take no more than you need to show the defect, and return any coins you moved.

If you follow this policy in good faith, we will treat your research as authorised
and will take no legal action over it. We cannot give that promise for third
parties, such as hosting providers.
