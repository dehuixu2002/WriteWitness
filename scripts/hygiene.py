"""Check source paths and common secret markers without printing matched data."""
import hashlib
import re
import subprocess
import sys
from pathlib import Path

private = {".local", ".git", ".dev", "local-notes", "AGENTS.md", "bin", "node_modules",
           "dist", "dist-operator", "dist-timeline", "artifacts", "__pycache__"}
markers = re.compile(rb"-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----|gh[pousr]_[A-Za-z0-9]{36}|sk-[A-Za-z0-9_-]{40,}|AIza[\w-]{35}|(?:/Users/|/home/)[a-zA-Z0-9._-]+/")


# Only these reviewed, synthetic Chromium captures may contain binary data.
screenshots = {
    "docs/images/approval.png": "879d0c75d5f1872026025be01df9f7d1b583e7e9cca49b7ca94db060eb7c4823",
    "docs/images/timeline.png": "73b0874fc5876a9e2d34f133cfb72f3941630646b07738cacf3f8b8879d0c305",
}


def check(name, data):
    p = Path(name)
    if name == "internal/budget/ledger_test.go":
        data=data.replace(b"AIza" + b"-synthetic-should-never-enable-spend",b"")
    if name == "internal/report/report_test.go":
        data=data.replace(b"/Users/" + b"alice/private/key.txt",b"")
    if (private.intersection(p.parts) or p.is_absolute() or ".." in p.parts
        or p.suffix in {".log",".zip",".tgz",".token",".pem",".pyc",".mp4",".webm"}
        or (p.name.startswith(".env") and p.name != ".env.example")
        or ((b"\x00" in data or p.suffix.lower() == ".png")
            and screenshots.get(name) != hashlib.sha256(data).hexdigest())
        or markers.search(data)):
        raise SystemExit("review blocked file: "+name)


def git(*args):
    return subprocess.check_output(["git",*args])


if __name__ == "__main__":
    count=0
    if "--history" in sys.argv:
        for line in git("rev-list","--objects","--all").decode().splitlines():
            oid,_,name=line.partition(" ")
            if name and git("cat-file","-t",oid).strip()==b"blob":
                check(name,git("cat-file","blob",oid))
                count+=1
    else:
        for name in git("ls-files","-z").decode().split("\0"):
            if name:
                if Path(name).is_symlink():
                    raise SystemExit("symlink refused")
                check(name,Path(name).read_bytes())
                count+=1
    print("Source guard passed",count,"entries")
