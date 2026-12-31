"""Build or verify a private source candidate. No publication or tag creation."""
import hashlib
import io
import json
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

import hygiene
import evaluate


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify_inventory(path):
    seen = {}
    with tarfile.open(path,"r:gz") as tar:
        for member in tar:
            if (str(Path(member.name)) != member.name or "\\" in member.name
                    or any(ord(ch) < 32 for ch in member.name)):
                raise ValueError("unsafe archive path")
            if not member.isfile() or member.name in seen or member.size > 8_000_000:
                raise ValueError("invalid candidate member")
            data=tar.extractfile(member).read()
            hygiene.check(member.name,data)
            seen[member.name]=digest(data)
        manifest=tar.extractfile("SHA256SUMS").read().decode()
    seen.pop("SHA256SUMS")
    if manifest != "".join(f"{seen[k]}  {k}\n" for k in sorted(seen)):
        raise ValueError("inventory mismatch")
    return seen


def verify(path):
    seen = verify_inventory(path)
    required = {"CANDIDATE.json", "Makefile", "README.md", "docs/candidate.md", "scripts/clean-install.sh",
                "db/init.sql", "bench/evaluation-lock.json", "go.mod", "go.sum", "web/package-lock.json",
                "db/package-lock.json", "db/isolated/package-lock.json", "db/isolated/sources.sha256"}
    if not required <= seen.keys():
        raise ValueError("missing source or metadata")
    with tarfile.open(path, "r:gz") as tar:
        freeze = json.load(tar.extractfile("CANDIDATE.json"))
        for key in ("locks", "schema"):
            if not freeze[key] or any(seen.get(n) != d for n,d in freeze[key].items()):
                raise ValueError("invalid frozen dependency")
        for name in ("evaluation", "perf-reduced", "fault-matrix-full"):
            report = json.load(tar.extractfile("evidence/"+name+"/report.json"))
            check_report(report, freeze["source"], name)
    print("Verified candidate members", len(seen)+1)


def check_report(rep, sha, name):
    meta = rep.get("env", rep)
    if (rep["status"] != "pass" or meta.get("sourceSha", meta.get("source")) != sha
            or meta.get("dirtyTree", meta.get("dirty")) is not False):
        raise ValueError("unverified evidence "+name)
    if name == "fault-matrix-full" and (rep["mode"] != "full" or rep["barrierPassed"] != 120):
        raise ValueError("incomplete failure matrix")
    if name == "perf-reduced" and (rep["mode"] != "reduced" or len(rep["cells"]) != 20):
        raise ValueError("incomplete reduced grid")
    if name == "fault-matrix-full":
        evaluate.check_trials(rep, 10)
    if name == "perf-reduced":
        evaluate.check_perf(rep, "reduced")
    if name == "evaluation" and rep["metrics"]["agreement"]["d"] != 225:
        raise ValueError("incomplete evaluation")


def build():
    if hygiene.git("status","--porcelain"):
        raise ValueError("clean tree required")
    sha=hygiene.git("rev-parse","HEAD").decode().strip()
    out=Path("artifacts/candidate")
    out.mkdir(parents=True,exist_ok=True)
    src=hygiene.git("archive","--format=tar",sha)
    files={}
    executable=set()
    with tarfile.open(fileobj=io.BytesIO(src)) as tar:
        for member in tar:
            if member.isdir():
                continue
            if (str(Path(member.name)) != member.name or "\\" in member.name
                    or any(ord(ch) < 32 for ch in member.name)):
                raise ValueError("unsafe archive path")
            if not member.isfile():
                raise ValueError("nonregular source")
            files[member.name]=tar.extractfile(member).read()
            if member.mode & 0o111:
                executable.add(member.name)
    for name in ("evaluation","perf-reduced","fault-matrix-full"):
        folder=Path("artifacts",name)
        rep=json.loads((folder/"report.json").read_text())
        check_report(rep,sha,name)
        for entry in ("report.json","summary.md","cases.csv" if name=="evaluation" else "cells.csv"):
            files["evidence/"+name+"/"+entry]=(folder/entry).read_bytes()
    version="0.1.0-rc.1-"+sha[:12]
    freeze=dict(source=sha,version=version,scope="private synthetic lab",
                go=subprocess.check_output(["go","version"],text=True).strip(),
                node=subprocess.check_output(["node","--version"],text=True).strip(),
                postgres="17",mcp="2026-07-28",journal="ww.journal.v1",
                schema={n:digest(b) for n,b in files.items() if n.endswith(".sql") and n.startswith(("db/init","db/sql/"))},
                locks={n:digest(b) for n,b in files.items() if n.endswith(("package-lock.json","go.mod","go.sum","evaluation-lock.json","sources.sha256"))})
    files["CANDIDATE.json"]=(json.dumps(freeze,indent=2)+"\n").encode()
    files["SHA256SUMS"]="".join(f"{digest(files[k])}  {k}\n" for k in sorted(files)).encode()
    path=out/("WriteWitness-"+version+".tar.gz")
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        draft=Path(tmp)/"candidate.tar.gz"
        with tarfile.open(draft,"w:gz") as tar:
            for name,data in sorted(files.items()):
                info=tarfile.TarInfo(name)
                info.size=len(data)
                info.mode=0o755 if name in executable else 0o644
                tar.addfile(info,io.BytesIO(data))
        verify(draft)
        draft.replace(path)
    Path(str(path)+".sha256").write_text(digest(path.read_bytes())+"  "+path.name+"\n")
    print(path)


if __name__ == "__main__":
    if len(sys.argv)==1:
        build()
    else:
        verify(Path(sys.argv[1]))
