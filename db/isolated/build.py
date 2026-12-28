"""Assemble a private Linux initramfs for the optional native PostgreSQL smoke test."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
from pathlib import Path
import stat
import subprocess
import tarfile
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
CACHE = ROOT / ".local/ww-linux"
ALPINE = "https://dl-cdn.alpinelinux.org/alpine/v3.22/"
SPECIAL = {
    "vmlinuz-lts": ALPINE + "releases/x86/netboot/vmlinuz-lts",
    "seabios.bin": "https://raw.githubusercontent.com/copy/v86/3b34a0f/bios/seabios.bin",
}


def fetch(line):
    digest, name = line.split()
    if name != Path(name).name or not (name.endswith(".apk") or name in SPECIAL):
        raise ValueError("Unexpected asset")
    path = CACHE / name
    if not path.is_file():
        url = SPECIAL.get(name, ALPINE + "main/x86/" + name)
        with tempfile.NamedTemporaryFile(dir=CACHE) as tmp:
            subprocess.run(["curl", "-fsSL", "--proto", "=https", "--proto-redir",
                            "=https", "--max-time", "90", "--retry", "2",
                            url, "-o", tmp.name], check=True)
            data = Path(tmp.name).read_bytes()
            if hashlib.sha256(data).hexdigest() != digest:
                raise ValueError("Unrecognized upstream revision for " + name)
            path.write_bytes(data)
    if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
        raise ValueError("Cache checksum mismatch for " + name)
    return path


# Construct a newc archive in memory. No guest filesystem paths are extracted on the host.
entries = {}


def add(name, mode, data=b"", major=0, minor=0):
    p = Path(name)
    if p.is_absolute() or ".." in p.parts:
        raise ValueError(name)
    for parent in reversed(p.parents):
        if str(parent) != ".":
            entries.setdefault(str(parent), (stat.S_IFDIR | 0o755, b"", 0, 0))
    entries[name] = (mode, data, major, minor)


def package(path):
    with tarfile.open(path, ignore_zeros=True) as archive:
        for entry in archive:
            name = entry.name
            if name.startswith(".") or entry.isdir():
                continue
            if entry.isfile():
                add(name, stat.S_IFREG | entry.mode, archive.extractfile(entry).read())
            elif entry.issym():
                add(name, stat.S_IFLNK | 0o777, entry.linkname.encode())
            elif entry.islnk():
                add(name, stat.S_IFREG | entry.mode, entries[entry.linkname][1])


def pack():
    add("TRAILER!!!", 0)
    with (CACHE / "fixture.cpio").open("wb") as out:
        for i, (name, (mode, data, major, minor)) in enumerate(entries.items()):
            label = name.encode() + b"\0"
            fields = (i+1, mode, 0, 0, 1, 1731000000, len(data), 0, 1, major, minor, len(label), 0)
            out.write(b"070701" + b"".join(b"%08x" % n for n in fields) + label)
            out.write(bytes(-out.tell() % 4) + data)
            out.write(bytes(-out.tell() % 4))


if __name__ == "__main__":
    CACHE.mkdir(parents=True, exist_ok=True)
    with ThreadPoolExecutor(5) as pool:
        assets = list(pool.map(fetch, (HERE / "sources.sha256").read_text().splitlines()))
    for asset in assets:
        if asset.suffix == ".apk":
            package(asset)
    for name in ("dev", "sys", "proc", "root", "run", "etc", "home/postgres",
                 "tmp", "var/run", "sbin", "usr/sbin"):
        add(name, stat.S_IFDIR | 0o755)
    add("dev/console", stat.S_IFCHR | 0o600, b"", 5, 1)
    for name in ("sh", "busybox"):
        add("bin/" + name, stat.S_IFLNK | 0o777, b"busybox.static")
    for name in ("init", "run-ww", "passwd", "group"):
        dest = name if name in {"init", "run-ww"} else "etc/" + name
        add(dest, stat.S_IFREG | 0o755, (HERE / name).read_bytes())
    for name in ("db/init.sql", "db/review-checks.sh", "db/fence-checks.sh", "db/native-smoke.sh", "db/checks.sh",
                 "db/test-boundary.sql", "db/test-journal.sql", "db/test-review.sql", "db/test-ticket.sql",
                 "db/sql/events.sql", "db/sql/dispatch.sql", "db/sql/review.sql", "db/sql/journal.sql", "db/sql/ticket.sql", "db/sql/roles.sql", "db/sql/databases.sql"):
        add("ww/" + name, stat.S_IFREG | 0o644, (ROOT / name).read_bytes())
    add("ww/bin/proposal.test", stat.S_IFREG | 0o755, (CACHE / "proposal.test").read_bytes())
    add("ww/bin/operator.test", stat.S_IFREG | 0o755, (CACHE / "operator.test").read_bytes())
    add("ww/bin/ww", stat.S_IFREG | 0o755, (CACHE / "ww").read_bytes())
    pack()
