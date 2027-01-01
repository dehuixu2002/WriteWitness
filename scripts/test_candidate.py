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

    def test_only_reviewed_screenshots(self):
        for name in hygiene.screenshots:
            data = Path(name).read_bytes()
            hygiene.check(name, data)
            self.assertRaises(SystemExit, hygiene.check, name, data+b"x")
            self.assertRaises(SystemExit, hygiene.check, "docs/other.png", data)
            self.assertRaises(SystemExit, hygiene.check, name, b"text")

    def test_stale_or_partial_evidence(self):
        rep = dict(status="pass", mode="full", schema="ww.fault-matrix.v1", exitCode=0, sourceSha="revision", dirtyTree=False, barrierPassed=120)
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


    def test_version(self):
        version = Path("VERSION").read_bytes()
        self.assertEqual(candidate.label(version, "a"*40), version.decode().strip()+"-aaaaaaaaaaaa")
        version = b"0.1.0-rc.3\n"
        self.assertEqual(candidate.label(version, "a"*40), "0.1.0-rc.3-aaaaaaaaaaaa")
        for bad in (b"../x", b"/tmp/x", b"v0.1.0-rc.3\n", b"0.1.0-rc.03\n",
                    b"0.1.0-rc.0\n", version*2, b"01.0.0\n", version+b"/x"):
            self.assertRaises(ValueError, candidate.label, bad, "a"*40)
        for bad in ("", "a"*12, "G"*40, "a"*39+"/"):
            self.assertRaises(ValueError, candidate.label, version, bad)

    def test_stable_release(self):
        version = b"0.1.0\n"
        sha = "a"*40
        self.assertEqual(candidate.label(version, sha), "0.1.0-aaaaaaaaaaaa")
        notes = candidate.release_notes("v0.1.0", version, sha)
        for path in ("README.md#quick-start", "docs/candidate.md", "CHANGELOG.md"):
            self.assertIn("https://github.com/dehuixu2002/WriteWitness/blob/v0.1.0/"+path, notes)
        self.assertIn("github.com/dehuixu2002/WriteWitness/cmd/ww@v0.1.0", notes)
        self.assertIn(sha, notes)
        for tag in ("v0.1.1", "main", "v0.1.0-rc.3", "v0.1.0/extra"):
            self.assertRaises(ValueError, candidate.release_notes, tag, version, sha)
        self.assertRaises(ValueError, candidate.release_notes, "v0.1.0-rc.3", b"0.1.0-rc.3\n", sha)

    def test_reviewed_tree(self):
        names = ("VERSION", "LICENSE", "CHANGELOG.md", "Makefile", "README.md",
                 "docs/candidate.md", "scripts/clean-install.sh", "db/init.sql",
                 "db/sql/dispatch.sql", "bench/evaluation-lock.json", "go.mod", "go.sum",
                 "web/package-lock.json", "db/package-lock.json",
                 "db/isolated/package-lock.json", "db/isolated/sources.sha256")
        files = {name: Path(name).read_bytes() for name in names}
        sha = "b"*40
        version = candidate.label(files["VERSION"], sha)
        path = Path("WriteWitness-"+version+".tar.gz")
        freeze = dict(source=sha, version=version, scope="synthetic lab",
                      **candidate.bindings(files))
        seen = {k:candidate.digest(v) for k,v in files.items()}
        seen["CANDIDATE.json"] = "fixture"
        for name, (table, _, _) in candidate.REPORTS.items():
            for part in ("report.json", "summary.md", table):
                seen["evidence/"+name+"/"+part] = "fixture"
        verify = candidate.verify_source
        verify(path, seen, freeze, sha, files)
        self.assertRaises(ValueError, verify, Path("other.tar.gz"), seen, freeze, sha, files)
        for change in (dict(version="0.1.0-rc.1-"+sha[:12]), dict(source=sha[:12]+"a"*28),
                       dict(locks={"go.sum":seen["go.sum"]}), dict(schema={"db/init.sql":seen["db/init.sql"]}),
                       dict(scope="published")):
            self.assertRaises(ValueError, verify, path, seen, {**freeze, **change}, sha, files)
        for extra in ("local-notes/private", "evidence/raw.jsonl", "runs.jsonl"):
            self.assertRaises(ValueError, verify, path, {**seen,extra:"x"}, freeze, sha, files)
        for name in ("LICENSE", "go.sum", "db/init.sql", "evidence/evaluation/cases.csv"):
            partial = seen.copy()
            del partial[name]
            self.assertRaises(ValueError, verify, path, partial, freeze, sha, files)
            if name in files:
                self.assertRaises(ValueError, verify, path, {**seen,name:"altered"}, freeze, sha, files)
        for name in ("LICENSE", "docs/candidate.md", "CHANGELOG.md"):
            self.assertRaises(ValueError, verify, path, {**seen,name:candidate.digest(b"stale")},
                              freeze, sha, {**files,name:b"stale"})

    def test_report_identity(self):
        report = dict(source="abc", dirty=False, status="pass",
                      metrics=dict(agreement=dict(n=225,d=225,rate=1.0)))
        candidate.check_report(report,"abc","evaluation")
        for name in ("perf-reduced","fault-matrix-full","unknown"):
            self.assertRaises(ValueError,candidate.check_report,report,"abc",name)
        for change in (dict(source="old"),dict(dirty=True),dict(metrics={}),
                       dict(env={"sourceSha":"abc","dirtyTree":False},source="old")):
            self.assertRaises(ValueError,candidate.check_report,{**report,**change},"abc","evaluation")


if __name__=="__main__":
    unittest.main()
