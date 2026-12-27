#!/usr/bin/env python3
"""Watch one QWID payment until it is safe to act on, or cancelled.

A payment from an escrow account is included in a block at once, but its coins
arrive only when the sender's delay ends, and until then the sender can cancel
it. A payment from a multi-signature account waits for its signatures likewise. A shop must therefore not ship on "included". This script waits for the
credit and says which of the two happened.

    python3 watch_payment.py <transaction hash> <your address> <amount in QWD>

It needs Python 3.8 and nothing else, reads the public API and holds no key.
Exit status: 0 paid, 1 not paid (cancelled, expired or not what you expect),
2 wrong arguments.
"""
import argparse
import json
import re
import sys
import time
import urllib.error
import urllib.request
from decimal import Decimal, InvalidOperation

UNITS = 10 ** 8  # base units in 1 QWD


def base_units(text):
    """'12.5' -> 1250000000, exactly; the API writes amounts in base units."""
    try:
        units = Decimal(text) * UNITS
    except InvalidOperation:
        raise argparse.ArgumentTypeError("not an amount: " + text)
    if not units.is_finite() or units <= 0 or units != units.to_integral_value():
        raise argparse.ArgumentTypeError("not an amount: " + text)
    return int(units)


def tx_hash(text):
    if not re.fullmatch(r"[0-9a-fA-F]{64}", text):
        raise argparse.ArgumentTypeError("a transaction hash is 64 hex digits")
    return text.lower()


def judge(tx, address, amount, confirmations):
    """What a transaction from the API means for the receiver.

    Returns (verdict, text): verdict True is paid, False is not paid and
    never will be, None is not decided yet.
    """
    state = tx.get("state")
    if state in ("cancelled", "expired"):
        return False, state + ": the coins never moved"
    if state == "pending":
        return None, "pending: no block includes it yet"

    # The hash comes from the buyer: check that it is a payment, to you, of
    # the agreed amount.
    if tx.get("kind") != "transfer":
        return False, "not a payment but: %s" % tx.get("kind")
    if address not in (tx.get("recipient"), "0x" + str(tx.get("recipientHex"))):
        return False, "pays another address: %s" % tx.get("recipient")
    if int(tx.get("amount", "0")) != amount:
        return False, "pays %s QWD" % (Decimal(tx.get("amount", "0")) / UNITS)

    if state == "held":
        return None, "held: the coins have not moved yet"
    if state == "confirmed" and tx.get("creditHeight"):
        have = tx.get("confirmations", 0)
        text = "credited in block %s, %s of %s confirmations" % (
            tx["creditHeight"], have, confirmations)
        return (True if have >= confirmations else None), text
    return None, "state: %s" % state


def fetch(api, tx):
    """The transaction as the API sees it, or None when it does not know it."""
    try:
        with urllib.request.urlopen(api + "/v1/transactions/" + tx, timeout=15) as r:
            return json.load(r)
    except urllib.error.HTTPError as e:
        if e.code == 404:
            return None
        raise


def main():
    p = argparse.ArgumentParser(description="Wait until a QWID payment is safe to act on.")
    p.add_argument("hash", type=tx_hash)
    p.add_argument("address", help="your address, qwd2...")
    p.add_argument("amount", type=base_units, help="the agreed amount in QWD")
    p.add_argument("--confirmations", type=int, default=129,
                   help="blocks to wait after the credit (default 129, about 22 minutes)")
    p.add_argument("--api", default="https://wallet.qwid.org")
    p.add_argument("--every", type=float, default=10, help="seconds between two looks")
    a = p.parse_args()

    last = None
    while True:
        try:
            tx = fetch(a.api, a.hash)
            verdict, text = (None, "not known yet") if tx is None else judge(
                tx, a.address.lower(), a.amount, a.confirmations)
        except (OSError, ValueError) as e:  # network or a broken reply: decides nothing
            verdict, text = None, "no answer from the API (%s)" % e
        if text != last:
            print(time.strftime("%H:%M:%S"), text, flush=True)
            last = text
        if verdict is not None:
            print("PAID" if verdict else "NOT PAID")
            return 0 if verdict else 1
        time.sleep(a.every)


if __name__ == "__main__":
    sys.exit(main())
