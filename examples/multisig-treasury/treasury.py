#!/usr/bin/env python3
"""Show what waits for signatures in a QWID multi-signature account.

An approval names a payment only by its hash, so a signer must see what the hash
stands for before signing. This script lists every payment of the account that
is waiting: how much, to whom, who has approved it and who has not.

    python3 treasury.py <address of the treasury>

It needs Python 3.8 and nothing else, reads the public API and holds no key.
"""
import argparse
import json
import sys
import urllib.parse
import urllib.request
from decimal import Decimal

UNITS = 10 ** 8  # base units in 1 QWD


class API:
    def __init__(self, base):
        self.base = base

    def get(self, path):
        with urllib.request.urlopen(self.base + path, timeout=15) as r:
            return json.load(r)

    def account(self, address):
        return self.get("/v1/accounts/" + urllib.parse.quote(address))

    def history(self, address):
        """The account's transactions, newest first."""
        cursor = ""
        while True:
            page = self.get("/v1/accounts/%s/transactions?limit=100&cursor=%s" % (
                urllib.parse.quote(address), urllib.parse.quote(cursor)))
            yield from page["transactions"]
            cursor = page["next"]
            if not cursor:
                return


def waiting(history, window):
    """Payments of the account that are held. A payment waits at most `window`
    blocks, so older history cannot hold one."""
    newest, found = None, []
    for tx in history:
        newest = tx["height"] if newest is None else newest
        if tx["height"] < newest - window:
            break
        if tx["direction"] == "sent" and tx["kind"] == "transfer" and tx["state"] == "held":
            found.append(tx)
    return found


def approvals(payments, signers, history_of):
    """hash of a payment -> the signers who approved it, as the chain counts
    them: an approval of a signer, naming the hash and the same recipient."""
    given = {p["hash"]: [] for p in payments}
    if not payments:
        return given
    recipient = {p["hash"]: p["recipient"] for p in payments}
    oldest = min(p["height"] for p in payments)
    for signer in signers:
        for tx in history_of(signer):
            if tx["height"] < oldest:
                break
            target = tx.get("refersTo")
            if (tx["kind"] == "approval" and tx["direction"] != "received" and target in given
                    and tx["recipient"] == recipient[target] and signer not in given[target]):
                given[target].append(signer)
    return given


def main():
    p = argparse.ArgumentParser(description="List the payments of a multi-signature account that wait for approvals.")
    p.add_argument("address", help="the multi-signature account, qwd2...")
    p.add_argument("--api", default="https://wallet.qwid.org")
    a = p.parse_args()
    api = API(a.api)

    account = api.account(a.address)
    policy = account["policy"]
    need, signers = policy["multisigThreshold"], policy["multisigSigners"]
    if not need:
        pending = account.get("pendingPolicy")
        if pending and pending["multisigThreshold"]:
            print("Not a multi-signature account yet: it becomes one at block %s, now %s."
                  % (pending["takesForceAt"], account["height"]))
        else:
            print("Not a multi-signature account.")
        return 1

    print("%s QWD, %d of %d signatures" % (Decimal(account["balance"]) / UNITS, need, len(signers)))
    payments = waiting(api.history(a.address), 60480)
    given = approvals(payments, signers, api.history)
    if not payments:
        print("Nothing is waiting.")
    for tx in payments:
        have = given[tx["hash"]]
        print("\n%s QWD to %s" % (Decimal(tx["amount"]) / UNITS, tx["recipient"]))
        print("  hash %s, block %s, %d of %d signatures" % (tx["hash"], tx["height"], len(have), need))
        for s in signers:
            print("  [%s] %s" % ("x" if s in have else " ", s))
    return 0


if __name__ == "__main__":
    sys.exit(main())
