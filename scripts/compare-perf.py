"""Print all matched reduced cells without pooling drops into latency."""
import json
import sys
from pathlib import Path
from evaluate import check_perf

def load(path):
    report = json.loads(Path(path).read_text())
    check_perf(report, "reduced")
    env = report["env"]
    if env["dirtyTree"] or env["sourceSha"] == "unknown":
        raise ValueError("require a clean revision")
    print(env["sourceSha"])
    return report

a,b = map(load,sys.argv[1:])
if any(a["env"][k]!=b["env"][k] for k in ("goVersion","os","arch","numCpu")):
    raise ValueError("environment mismatch")
for x,y in zip(a["cells"],b["cells"],strict=True):
    if any(x[k]!=y[k] for k in ("mode","clients","payloadBytes","rateOpsSec","repeat","queueCap","measureMs","warmupMs","offered","durabilityTier")):
        raise ValueError("schedule mismatch")
    print(x["mode"],x["rateOpsSec"],x["repeat"],"completed",x["completed"],y["completed"],
          "offered",x["offered"],"p95_us",x["totalLatencyUs"]["p95Us"],y["totalLatencyUs"]["p95Us"])
