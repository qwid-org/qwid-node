import argparse
import unittest

from watch_payment import base_units, judge, tx_hash

ME, HEX = "qwd2me", "ab" * 20


def tx(**change):
    t = {"kind": "transfer", "state": "confirmed", "recipient": ME, "recipientHex": HEX,
         "amount": "500000000", "creditHeight": 30, "confirmations": 5}
    t.update(change)
    return t


def verdict(t, address=ME, confirmations=5):
    return judge(t, address, 5 * 10 ** 8, confirmations)[0]


class Judge(unittest.TestCase):
    def test_paid_only_once_credited_and_deep_enough(self):
        self.assertTrue(verdict(tx()))
        self.assertTrue(verdict(tx(), address="0x" + HEX))
        self.assertIsNone(verdict(tx(confirmations=4)))
        self.assertIsNone(verdict(tx(creditHeight=0)))
        self.assertIsNone(verdict(tx(state="held", confirmations=999)))
        self.assertIsNone(verdict({"state": "pending"}))

    def test_never_paid(self):
        for t in (tx(state="cancelled"), tx(state="expired"), tx(kind="other"), tx(kind="contract"),
                  tx(recipient="qwd2other", recipientHex="cd" * 20), tx(amount="499999999"),
                  tx(amount="500000001"), tx(state="held", amount="1")):
            self.assertIs(verdict(t), False, t)


class Arguments(unittest.TestCase):
    def test_amounts_are_exact(self):
        self.assertEqual(base_units("12.5"), 1250000000)
        self.assertEqual(base_units("0.00000001"), 1)
        for bad in ("0", "-1", "0.000000001", "x", "nan", "inf"):
            with self.assertRaises(argparse.ArgumentTypeError, msg=bad):
                base_units(bad)

    def test_hash(self):
        self.assertEqual(tx_hash("AB" * 32), "ab" * 32)
        with self.assertRaises(argparse.ArgumentTypeError):
            tx_hash("ab")


if __name__ == "__main__":
    unittest.main()
