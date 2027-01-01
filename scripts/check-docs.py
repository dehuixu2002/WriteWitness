"""Offline checks for the project overview and command reference."""
import re
import subprocess
from pathlib import Path

root = Path(__file__).resolve().parents[1]
tracked = None
if (root / ".git").exists():
    tracked = set(subprocess.check_output(
        ["git", "ls-files"], cwd=root, text=True).splitlines())

makefile = (root / "Makefile").read_text()
overview = (root / "README.md").read_text()
links = 0
commands = set()
for page in ("README.md", "docs/commands.md", "docs/README.md"):
    path = root / page
    body = path.read_text()
    for url in re.findall(r'\]\(([^)]+)\)', body):
        if url.startswith(("http:", "https:")):
            continue
        name, _, fragment = url.partition("#")
        target = (path.parent / name).resolve() if name else path
        if not target.is_file() or (tracked is not None and
                                    str(target.relative_to(root)) not in tracked):
            raise SystemExit(f"{page}: missing {name}")
        if fragment:
            anchors = {re.sub(r"[^\w -]", "", title.lower()).replace(" ", "-")
                       for title in re.findall(r"^#+ (.+)$", target.read_text(), re.M)}
            if fragment not in anchors:
                raise SystemExit(f"{page}: missing {url}")
        links += 1
    commands.update(re.findall(r"\bmake ([a-z][a-z0-9-]*)", body))

for name in commands:
    if not re.search(r"^(?:[\w-]+ +)*" + re.escape(name) + r"(?: +[\w-]+)*:", makefile, re.M):
        raise SystemExit(f"missing make target: {name}")

workflow = "https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml"
if not (root / ".github/workflows/ci.yml").is_file() or workflow + "/badge.svg?branch=main" not in overview:
    raise SystemExit("check workflow badge")
study = (root / "docs/journal-study.md").read_text()
row = re.search(r"^\| 500 \| ([\d.]+) → ([\d.]+) \| ([\d.]+) → ([\d.]+) \|", study, re.M)
a, b, p, q = map(float, row.groups())
for item in ("```mermaid\nsequenceDiagram", "```mermaid\nflowchart",
             f"{a} to {b}/s ({b/a:.2f}×)", f"{p:.2f} to {q:.2f} ms ({100*(1-q/p):.1f}%)"):
    if item not in overview:
        raise SystemExit(f"check overview: {item}")
print(f"PASS {links} local links, {len(commands)} make targets, workflow and journal medians")

# GitHub resolves relative release links differently from repository Markdown.
# The archived RC3 announcement stays pinned when VERSION advances.
tag = "v0.1.0-rc.3"
base = f"https://github.com/dehuixu2002/WriteWitness/blob/{tag}/"
notes = (root / "docs/release-review.md").read_text().split("## WW-29", 1)[0]
for target in ("README.md#quick-start", "docs/candidate.md"):
    if f"]({base}{target})" not in notes:
        raise SystemExit(f"missing pinned release link: {target}")
print(f"PASS pinned release links for {tag}")
