import copy
import json
import unittest
from unittest.mock import patch
import tempfile
import shutil
from pathlib import Path
import evaluate as ev


class Controls(unittest.TestCase):
    def test_hand_counts(self):
        # One exact confirmation, one missed conflict, one abstention and one false confirmation.
        rows = [dict(expected=a, got=b, family=f, early="", earlyGot="") for a,b,f in
                [(ev.C,ev.C,"C01"), (ev.F,ev.U,"C02"), (ev.U,ev.U,"C10"), (ev.N,ev.C,"C08")]]
        m = ev.score(rows)
        for key, n, d in [("agreement",2,4), ("falseConfirmation",1,3),
                           ("missedConflict",1,1),("correctAbstention",1,1),("coverage",2,4)]:
            self.assertEqual(m[key], ev.rate(n,d))
        self.assertIsNone(ev.score([])["coverage"]["rate"])
        self.assertRaises(ValueError,ev.rate,2,1)
        rows[0]["got"]="invalid"
        self.assertRaises(ValueError,ev.matrix,rows)

    def test_incomplete_run(self):
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)/"matrix"
            shutil.copytree(ev.FAULT,root)
            with patch.object(ev,"FAULT",root):
                path = root/"report.json"
                original=json.loads(path.read_text())
                for key, value in [("schema","unsupported"),("barriers",[]),("manifestDigest","changed")]:
                    path.write_text(json.dumps(dict(original, **{key:value})))
                    self.assertRaises(ValueError,ev.evaluate)

    def test_contradictory_evidence(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            for folder in ("fault-matrix", "perf", "pilot-scripted"):
                shutil.copytree(ev.ROOT/folder, root/folder)
            with patch.object(ev, "ROOT", root), patch.object(ev, "FAULT", root/"fault-matrix"):
                ev.evaluate()
                for group, path, key, value in [
                    ("fault-matrix", "barriers", "effects", 2),
                    ("fault-matrix", "barriers", "barrierReached", False),
                    ("fault-matrix", "barriers", "events", []),
                    ("fault-matrix", "barriers", "outcomeClass", "unsafe"),
                    ("perf", "cells", "offered", 0),
                    ("pilot-scripted", "tasks", "status", "failed"),
                ]:
                    f = root/group/"report.json"
                    old = json.loads(f.read_text())
                    data = copy.deepcopy(old)
                    data[path][0][key] = value
                    f.write_text(json.dumps(data))
                    with self.subTest(key=key):
                        self.assertRaises(ValueError, ev.evaluate)
                    f.write_text(json.dumps(old))

    def test_join(self):
        oracle = json.loads((ev.FAULT/"oracle.json").read_text())
        preds = [json.loads(s) for s in (ev.FAULT/"predictions.jsonl").read_text().splitlines()]
        for invalid in [preds[1:],preds+preds[:1],[*preds[:-1],dict(preds[-1],final=dict(verdict="X"))]]:
            self.assertRaises((KeyError,ValueError),ev.join,oracle,invalid)
        groups=ev.groups(oracle)
        self.assertEqual((groups["C08"]["legacyOverlap"],groups["C10"]["legacyOverlap"]),(6,4))
        self.assertEqual(groups["all"]["pairs"],180)
        self.assertEqual(groups["all"]["final"],160)
        for v in range(1,6):
            pair=[r for r in oracle if r["case"] in (f"C01-masked-v{v}",f"C02-masked-v{v}")]
            self.assertEqual(len(pair),2)
            self.assertEqual(pair[0]["pairHash"],pair[1]["pairHash"])


if __name__ == "__main__":
    unittest.main()
