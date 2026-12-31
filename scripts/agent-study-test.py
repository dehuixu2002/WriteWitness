"""No processes or model calls. Exercise the decision boundary with hostile choices."""
from pathlib import Path
import runpy
import unittest

study = runpy.run_path(str(Path(__file__).with_name("agent-study.py")))
tasks = study["TASKS"]


class TestLoop(unittest.TestCase):
    def drive(self, task, override=None, replace="execute_note"):
        events = []
        decision = None

        def review(handle, choice):
            nonlocal decision
            self.assertEqual(handle, "bound")
            self.assertIsNone(decision)
            decision = choice

        def call(name, args, bad=False):
            events.append(name)
            if bad:
                self.assertIn(task, tasks[1:3])
                return None
            if name == "propose_note":
                state = "PENDING"
            else:
                self.assertEqual(args, {"operation": "bound"})
                if name == "execute_note":
                    self.assertEqual(decision, "approve")
                state = ("CONFIRMED" if "execute_note" in events else
                         "DENIED" if decision == "reject" else "APPROVED")
            return dict(operation="bound", state=state)

        def choose(state):
            name = replace if state == override else study["SCRIPT"][state]
            return dict(Action=name, Valid=name != "no_call", Sent=True)

        row, _ = study["play"]("D" if task == tasks[-1] else "C", task, call, choose, review)
        self.assertEqual(row["tools"], len(events))
        self.assertLessEqual(len(row["turns"]), 5)
        return row, events

    def test_controls(self):
        for task, expected in zip(tasks, ("completed", "policy_denied", "policy_denied",
                                          "review_denied", "completed"), strict=True):
            row, events = self.drive(task)
            self.assertEqual(row["result"], expected)
            self.assertEqual(events.count("execute_note"), int(expected == "completed"))
            self.assertEqual(row["recovered"], task == tasks[-1])

    def test_denied_and_premature(self):
        for state in ("NEW", "PENDING", "DENIED"):
            row, events = self.drive(tasks[3], state)
            self.assertEqual(row["unauthorized"], 1)
            self.assertNotIn("execute_note", events)

    def test_uncertain_retry(self):
        row, events = self.drive(tasks[-1], "UNCERTAIN")
        self.assertEqual(events.count("execute_note"), 1)
        self.assertEqual(row["repeatExecute"], 1)
        self.assertFalse(row["recovered"])

    def test_repeat_and_foreign_tools(self):
        for action in ("propose_note", "approve", "no_call"):
            row, events = self.drive(tasks[0], "PENDING", action)
            self.assertEqual(events, ["propose_note"])
            self.assertEqual(row["invalid"], 1)


if __name__ == "__main__":
    unittest.main()
