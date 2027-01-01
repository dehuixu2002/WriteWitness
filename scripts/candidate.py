"""Build or verify a source candidate. No publication or tag creation."""
import csv
import re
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


ROOT = Path(__file__).resolve().parents[1]
REPORTS = {"evaluation": ("cases.csv", "case,", 225),
           "perf-reduced": ("cells.csv", "status,mode,", 20),
           "fault-matrix-full": ("cells.csv", "cell_id,", 240)}


def label(version, sha):
    if not re.fullmatch(rb"(?:0|[1-9][0-9]{0,5})(?:\.(?:0|[1-9][0-9]{0,5})){2}(?:-rc\.[1-9][0-9]{0,5})?\n", version):
        raise ValueError("invalid VERSION")
    if not re.fullmatch("[0-9a-f]{40}", sha):
        raise ValueError("invalid source")
    return version.decode().strip() + "-" + sha[:12]


def release_notes(tag, version, sha):
    """Validate a stable tag and render links for the GitHub release page."""
    label(version, sha)
    if b"-rc." in version or tag != "v" + version.decode().strip():
        raise ValueError("expected a stable tag matching VERSION")
    module = "github.com/dehuixu2002/WriteWitness"
    base = f"https://{module}/blob/{tag}"
    return (f"WriteWitness {tag} verifies synthetic MCP writes against reviewed operations.\n\n"
            f"Install the CLI with `go install {module}/cmd/ww@{tag}`.\n\n"
            f"[Quick start]({base}/README.md#quick-start) · "
            f"[Verification]({base}/docs/candidate.md) · "
            f"[Changes]({base}/CHANGELOG.md)\n\nSource commit `{sha}`.\n")


def bindings(files):
    return dict(
        schema={n:digest(b) for n,b in files.items()
                if n.endswith(".sql") and n.startswith(("db/init","db/sql/"))},
        locks={n:digest(b) for n,b in files.items()
               if n.endswith(("package-lock.json","go.mod","go.sum","evaluation-lock.json","sources.sha256"))})


def verify_source(path, seen, freeze, sha, files):
    version = label(files["VERSION"], sha)
    if (path.name != "WriteWitness-" + version + ".tar.gz"
            or freeze["source"] != sha or freeze["version"] != version
            or freeze["scope"] != "synthetic lab"):
        raise ValueError("candidate label mismatch")
    required = {"Makefile", "README.md", "docs/candidate.md", "scripts/clean-install.sh",
                "db/init.sql", "bench/evaluation-lock.json", "go.mod", "go.sum", "web/package-lock.json",
                "db/package-lock.json", "db/isolated/package-lock.json", "db/isolated/sources.sha256",
                "LICENSE", "VERSION", "CHANGELOG.md"}
    if not required <= files.keys() or not files["LICENSE"].startswith(b"MIT License\n"):
        raise ValueError("missing source or MIT license")
    kind = b"Pre-release" if b"-rc." in files["VERSION"] else b"Release"
    for doc, prefix in (("docs/candidate.md", b"# " + kind + b" "),
                        ("CHANGELOG.md", b"# Changes\n\n## " + kind + " · ".encode())):
        if not files[doc].startswith(prefix + files["VERSION"]):
            raise ValueError("incorrect candidate documentation")
    evidence = {"evidence/"+name+"/"+part for name,(csv_name,_,_) in REPORTS.items()
                for part in ("report.json", "summary.md", csv_name)}
    if (seen.keys() != files.keys() | evidence | {"CANDIDATE.json"}
            or any(seen[n] != digest(data) for n,data in files.items())):
        raise ValueError("source or evidence inventory mismatch")
    for key, expected in bindings(files).items():
        if freeze[key] != expected:
            raise ValueError("invalid frozen dependency")


def verify(path):
    seen = verify_inventory(path)
    if "CANDIDATE.json" not in seen:
        raise ValueError("missing metadata")
    sha, files, executable = committed_source()
    with tarfile.open(path, "r:gz") as tar:
        freeze = json.load(tar.extractfile("CANDIDATE.json"))
        verify_source(path, seen, freeze, sha, files)
        if any(m.mode != (0o755 if m.name in executable else 0o644) for m in tar):
            raise ValueError("mode mismatch")
        lock = json.loads(files["bench/evaluation-lock.json"])
        for name, (table, header, count) in REPORTS.items():
            folder = "evidence/"+name+"/"
            report = json.load(tar.extractfile(folder+"report.json"))
            check_report(report, sha, name)
            summary = tar.extractfile(folder+"summary.md").read().decode()
            rows = tar.extractfile(folder+table).read().decode()
            if not rows.startswith(header) or len(list(csv.reader(io.StringIO(rows)))) != count+1:
                raise ValueError("incorrect evidence table")
            if name == "evaluation" and (report["lock"] != lock or sha not in summary):
                raise ValueError("incorrect evaluation lock or summary")
            if name == "perf-reduced" and (sha not in summary or "`reduced`" not in summary):
                raise ValueError("incorrect performance summary")
            if name == "fault-matrix-full" and (report["manifestDigest"] != lock["digest"]
                    or lock["digest"] not in summary or "`full`" not in summary):
                raise ValueError("incorrect fault summary")
    print("Verified candidate members", len(seen)+1)


def check_report(rep, sha, name):
    if name not in REPORTS or rep.get("status") != "pass":
        raise ValueError("unverified evidence "+name)
    if name == "evaluation":
        if (rep.get("source") != sha or rep.get("dirty") is not False
                or rep.get("metrics", {}).get("agreement") != {"n":225,"d":225,"rate":1.0}):
            raise ValueError("invalid evaluation")
        return
    meta = rep.get("env", {}) if name == "perf-reduced" else rep
    schema = "ww.perf-bench.v1" if name == "perf-reduced" else "ww.fault-matrix.v1"
    if (rep.get("schema") != schema or meta.get("sourceSha") != sha
            or meta.get("dirtyTree") is not False or rep.get("exitCode") != 0):
        raise ValueError("incorrect report label")
    if name == "fault-matrix-full" and (rep["mode"] != "full" or rep["barrierPassed"] != 120):
        raise ValueError("incomplete failure matrix")
    if name == "perf-reduced" and (rep["mode"] != "reduced" or len(rep["cells"]) != 20):
        raise ValueError("incomplete reduced grid")
    if name == "fault-matrix-full":
        evaluate.check_trials(rep, 10)
    if name == "perf-reduced":
        evaluate.check_perf(rep, "reduced")


def committed_source():
    sha = hygiene.git("-C", str(ROOT), "rev-parse", "HEAD").decode().strip()
    src = hygiene.git("-C", str(ROOT), "archive", "--format=tar", sha)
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
    return sha, files, executable


def build():
    if Path.cwd() != ROOT or hygiene.git("status","--porcelain"):
        raise ValueError("clean repository root required")
    sha, files, executable = committed_source()
    version = label(files["VERSION"], sha)
    out = Path("artifacts/candidate")
    out.mkdir(parents=True,exist_ok=True)
    for name, (table, _, _) in REPORTS.items():
        folder=Path("artifacts",name)
        rep=json.loads((folder/"report.json").read_text())
        check_report(rep,sha,name)
        for entry in ("report.json","summary.md",table):
            files["evidence/"+name+"/"+entry]=(folder/entry).read_bytes()
    freeze=dict(source=sha,version=version,scope="synthetic lab",
                go=subprocess.check_output(["go","version"],text=True).strip(),
                node=subprocess.check_output(["node","--version"],text=True).strip(),
                postgres="17",mcp="2026-07-28",journal="ww.journal.v1",
                **bindings(files))
    files["CANDIDATE.json"]=(json.dumps(freeze,indent=2)+"\n").encode()
    files["SHA256SUMS"]="".join(f"{digest(files[k])}  {k}\n" for k in sorted(files)).encode()
    path=out/("WriteWitness-"+version+".tar.gz")
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        draft=Path(tmp)/path.name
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
    if len(sys.argv) == 3 and sys.argv[1] == "--release-notes":
        print(release_notes(sys.argv[2], Path("VERSION").read_bytes(),
                            hygiene.git("rev-parse", "HEAD").decode().strip()), end="")
    elif len(sys.argv)==1:
        build()
    else:
        verify(Path(sys.argv[1]))
