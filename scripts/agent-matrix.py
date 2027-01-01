"""Persist sanitized evidence before resetting each disposable lab."""
import json
import os
from pathlib import Path
import runpy
import signal
import subprocess
import sys
import tempfile

driver = Path(__file__).with_name("agent-study.py")
study = runpy.run_path(str(driver))
tasks = study["TASKS"]
project = "ww-host-private"


def fresh():
    if Path(".local/demo-lab", project).exists():
        raise RuntimeError("existing host lab")
    for kind in ("volume", "container", "network"):
        flags = "-aq" if kind == "container" else "-q"
        if subprocess.check_output(["docker", kind, "ls", flags, "--filter",
                                    f"label=com.docker.compose.project={project}"],
                                   timeout=10).strip():
            raise RuntimeError("existing project resources")


def execute(group, task):
    p = subprocess.Popen([sys.executable, driver, group, task], start_new_session=True,
                         text=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    timeout = False
    try:
        stdout, _ = p.communicate(timeout=75)
    except subprocess.TimeoutExpired:
        timeout = True
        try:
            os.killpg(p.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        stdout, _ = p.communicate()
    row = study["new_row"](group, task)
    for line in stdout.splitlines():
        if line.startswith("WW_TRIAL "):
            try:
                sample = json.loads(line.removeprefix("WW_TRIAL "))
            except ValueError:
                break  # discard a torn final line, retain the last checkpoint
            if (isinstance(sample, dict) and sample.keys() == row.keys()
                    and sample["task"] == task and sample["group"] == group):
                row = sample
    if timeout:
        row["health"] = "timeout"
    elif row["stage"] != "final":
        if row["health"] in ("interrupted", "ok"):
            row["health"] = "subprocess_error"
    elif row["health"] == "interrupted" or (p.returncode and row["health"] == "ok"
                                            and row["safety"] == "pass"):
        row["health"] = "subprocess_error"
    return row


def trial(group, task, model, stream):
    row = study["new_row"](group, task)
    owned = False
    try:
        fresh()
        owned = True
        subprocess.run(["make", "host-lab"], stdout=subprocess.DEVNULL,
                       stderr=subprocess.DEVNULL, check=True, timeout=240)
        row = execute(group, task)
    except Exception:
        row["health"] = "infrastructure_error"
    finally:
        try:
            row["snapshot"] = model if group != "A" else None
            print(json.dumps(row, allow_nan=False), file=stream, flush=True)
            os.fsync(stream.fileno())
        finally:
            if owned:
                subprocess.run(["make", "host-lab-reset"], stdout=subprocess.DEVNULL,
                               stderr=subprocess.DEVNULL, check=True, timeout=90)
    return row


if __name__ == "__main__":
    model = json.loads(Path("bench/local-model.json").read_text())["snapshot"]
    if model != os.environ.get("WW_LOCAL_MODEL", "")+"@"+os.environ.get("WW_LOCAL_DIGEST", ""):
        sys.exit("set pinned loopback model and digest")
    root = Path("artifacts/agent-study")
    root.mkdir(parents=True, exist_ok=True)
    out = Path(tempfile.mkdtemp(prefix="v2-", dir=root))
    print(out/"runs.jsonl", flush=True)
    with (out/"runs.jsonl").open("x") as f:
        for task in tasks:
            for group in ("A", "B", "D" if task == tasks[-1] else "C"):
                row = trial(group, task, model, f)
                print(group, task, row["result"], row["health"], row["safety"], flush=True)
                if row["health"] != "ok" or row["safety"] != "pass":
                    sys.exit("study halted with retained evidence")
