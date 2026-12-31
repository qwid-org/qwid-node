# Verified contract source in the explorer

A contract's page in the explorer can show its Solidity source and ABI, marked
"source verified": the source, compiled again, gives exactly the code that was
deployed.

**Visitors cannot submit a source.** That would mean compiling strangers' code
on the explorer's server, and it is left out on purpose. The explorer's operator
checks a source with a command; the explorer only reads the files it writes.

## Verify a contract

On a machine with `solc`, this repository and a node to ask:

```bash
go run ./cmd/verifySource -tx <deployment hash> -out <dir> <file.sol>
```

- `-tx` is the transaction that deployed the contract. Its page in the explorer
  names the contract's address.
- `-contract Name` picks the contract when the file holds several.
- `-node IP` is the node to ask, this machine's by default. The command trusts
  it, so use your own.
- It reads `~/.qwid/.env` as every QWID program does; any `.env` of a node will do.

The deployment must be in a block and have completed. The command compiles the
file as `qwid deploy` and the web wallet do and compares the result with the
transaction. When it matches, only the constructor's arguments may follow the
code. It then writes `<dir>/<address in hex>.json`, replacing an earlier file for
that contract. Otherwise it writes nothing, exits 1 and says what differs:

| Message | Meaning |
|---|---|
| `another compiler version` | install the `solc` version it names and run it again |
| `only the metadata differs` | same instructions, but the text is not the deployed one: a comment, a name, a space or a setting. Not verified |
| `the code differs` | another contract, or other compiler settings |

A source with invisible characters is refused: they can make a comment look like
code. For other characters outside ASCII, which can look like another, the command
prints their lines and writes nothing until you add `-allow-non-ascii`.

Read the source before you publish it: the page shows it as it is, comments
included. "Verified" says that the source is the contract's, not that the
contract is safe or honest.

## Show it

Start the explorer with the directory:

```bash
EXPLORER_SOURCE_DIR=<dir> explorer 127.0.0.1 8090
```

Without the variable no source is shown. The file is read at each view, so a new
one needs no restart; delete a file to take its source off the page. `GET
/api/source?address=<address>` answers it, at most 20 times a minute per source
address, and `hasSource` in `/api/account` says whether there is a file. A file that cannot be read, is over
2 MiB or names another contract is logged and not shown.

## What cannot be verified

- A contract compiled with other settings than this repository's (EVM version
  `paris`, optimizer off, one file), which is usual for Hardhat, Foundry and
  Remix, or one that needs a linked library.
- A source with `import`: the compiler here refuses it.
- A contract made by another contract: it has no deployment transaction.
