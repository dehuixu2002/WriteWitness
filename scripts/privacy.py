"""Check public surfaces. Never print a matching value or raw log."""
from pathlib import Path
import os
import subprocess
import sys
import tempfile

markers = [b"SECRET-NOTE-SENTINEL", b"ww_secret_sentinel", b"local-notes/",
           b"Reviewed", b"WW_DEMO_GW_PASS=", b"PGPASSWORD=", b"sk-ww-private-control"]


def leaked(data):
    return any(marker in data for marker in markers)


def main():
    if not all(leaked(b"prefix" + m) for m in markers):
        raise SystemExit("privacy negative control failed")
    if len(sys.argv) > 1:
        for name in sys.argv[1:]:
            if leaked(Path(name).read_bytes()):
                raise SystemExit("log marker found")
        return
    with tempfile.TemporaryDirectory() as tmp:
        env = dict(PATH=os.environ["PATH"], WW_DISPOSABLE="yes", PGHOST=tmp+"/absent",
                   PGPASSWORD=markers[-1].decode())
        for args in (["recover","demo","missing"], ["replay"]):
            p = subprocess.run(["bin/ww", *args], env=env, capture_output=True,
                               input=markers[-1], timeout=10)
            if p.returncode == 0 or leaked(p.stdout+p.stderr):
                raise SystemExit("unavailable database or malformed history control failed")
    files = []
    for folder in ["web/dist","web/dist-operator","web/dist-timeline",
                   "artifacts/verify-report","artifacts/evaluation","artifacts/pilot-scripted",
                   "artifacts/fault-matrix"]:
        found = [p for p in Path(folder).rglob("*") if p.is_file()]
        if not found or any(leaked(p.read_bytes()) for p in found):
            raise SystemExit("missing or unsafe export group")
        files.extend(found)
    if not {"html","xml","csv","md","json"} <= {p.suffix[1:] for p in files}:
        raise SystemExit("incomplete privacy coverage")
    print("PASS: privacy scan",len(files),"files and two failure controls")


if __name__ == "__main__":
    main()
