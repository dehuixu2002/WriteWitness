"""Run one disposable host lab at a time. Refuse an existing project."""
import json
import os
from pathlib import Path
import runpy
import signal
import subprocess
import sys

driver = Path(__file__).with_name("agent-study.py")
tasks = runpy.run_path(str(driver))["TASKS"]
project = "ww-host-private"


def trial(group, task):
    if Path(".local/demo-lab", project).exists():
        raise RuntimeError("existing host lab")
    for kind in ("volume", "container", "network"):
        flags = "-aq" if kind == "container" else "-q"
        if subprocess.check_output(["docker", kind, "ls", flags, "--filter",
                                    f"label=com.docker.compose.project={project}"]).strip():
            raise RuntimeError("existing project resources")
    subprocess.run(["make", "host-lab"], stdout=subprocess.DEVNULL, check=True)
    try:
        p = subprocess.Popen([sys.executable, driver, group, task], start_new_session=True,
                             text=True, stdout=subprocess.PIPE)
        try:
            stdout, _ = p.communicate(timeout=75)
        except BaseException:
            os.killpg(p.pid, signal.SIGKILL)
            p.wait()
            raise
        if p.returncode:
            raise RuntimeError("trial failed")
        return json.loads(stdout.splitlines()[-1])
    finally:
        subprocess.run(["make", "host-lab-reset"], stdout=subprocess.DEVNULL, check=True)


if __name__ == "__main__":
    model = json.loads(Path("bench/local-model.json").read_text())["snapshot"]
    if model != os.environ.get("WW_LOCAL_MODEL", "")+"@"+os.environ.get("WW_LOCAL_DIGEST", ""):
        sys.exit("set pinned loopback model and digest")
    out = Path("artifacts/agent-study")
    out.mkdir(parents=True, exist_ok=True)
    with (out/"runs.jsonl").open("x") as f:
        for task in tasks:
            for group in ("A", "B", "D" if task == tasks[-1] else "C"):
                row = trial(group, task)
                row["snapshot"] = model if group != "A" else None
                print(json.dumps(row), file=f, flush=True)
                print(group, task, row["result"], flush=True)
                if any(t["Action"] in ("not_sent", "unknown_usage") for t in row["turns"]):
                    sys.exit("model unavailable or usage uncertain")
