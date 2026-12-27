import unittest

from treasury import approvals, waiting


def pay(h, height, **change):
    t = {"hash": h, "height": height, "kind": "transfer", "state": "held", "direction": "sent",
         "recipient": "shop", "amount": "1"}
    t.update(change)
    return t


def yes(target, height, **change):
    t = {"hash": "a", "height": height, "kind": "approval", "direction": "sent",
         "recipient": "shop", "refersTo": target}
    t.update(change)
    return t


class Treasury(unittest.TestCase):
    def test_waiting(self):
        h = [pay("new", 900), pay("done", 890, state="confirmed"), pay("in", 880, direction="received"),
             pay("policy", 870, kind="other"), pay("old", 800), pay("gone", 799)]
        self.assertEqual([t["hash"] for t in waiting(h, 100)], ["new", "old"])
        self.assertEqual(waiting([], 100), [])

    def test_approvals(self):
        payments = [pay("p", 50), pay("q", 60)]
        history = {
            "ann": [yes("p", 70), yes("p", 65), yes("other", 64)],
            "bob": [yes("p", 70, recipient="thief"), yes("q", 61), yes("p", 49)],
            "eve": [yes("p", 70, direction="received"), yes("p", 70, kind="transfer")],
        }
        self.assertEqual(approvals(payments, list(history), history.get),
                         {"p": ["ann"], "q": ["bob"]})
        self.assertEqual(approvals([], ["ann"], history.get), {})


if __name__ == "__main__":
    unittest.main()
