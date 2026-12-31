import io
import tarfile
import tempfile
import unittest
from pathlib import Path
import candidate
import hygiene


class Candidate(unittest.TestCase):
    def test_unsafe_members(self):
        for name in ("../src","/absolute","src/.env","bin/ww","AGENTS.md","local-notes/private",
                     "web/node_modules/a","log.token","x.pem"):
            self.assertRaises(SystemExit,hygiene.check,name,b"")
        self.assertRaises(SystemExit,hygiene.check,"data",b"\x00")

    def test_stale_or_partial_evidence(self):
        rep = dict(status="pass", mode="full", sourceSha="revision", dirtyTree=False, barrierPassed=120)
        self.assertRaises(ValueError,candidate.check_report,dict(rep,barriers=[]),"revision","fault-matrix-full")
        for key,value in [("dirtyTree",True), ("sourceSha","old"), ("status","fail"), ("barrierPassed",119)]:
            self.assertRaises(ValueError,candidate.check_report,dict(rep,**{key:value}),"revision","fault-matrix-full")

    def test_checksums(self):
        with tempfile.TemporaryDirectory() as d:
            path=Path(d)/"test.tar.gz"
            for body in (b"ok",b"wrong"):
                with tarfile.open(path,"w:gz") as f:
                    sums=(candidate.digest(b"ok")+"  sample\n").encode()
                    for name,data in (("sample",body),("SHA256SUMS",sums)):
                        info=tarfile.TarInfo(name)
                        info.size=len(data)
                        f.addfile(info,io.BytesIO(data))
                if body==b"ok":
                    candidate.verify_inventory(path)
                    self.assertRaises(ValueError,candidate.verify,path)
                else:
                    self.assertRaises(ValueError,candidate.verify,path)


if __name__=="__main__":
    unittest.main()
