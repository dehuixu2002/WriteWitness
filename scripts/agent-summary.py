"""Offline aggregation. Reject incomplete matrices and inconsistent counters."""
import json
from pathlib import Path
import runpy
from statistics import mean

study = runpy.run_path(str(Path(__file__).with_name("agent-study.py")))
tasks = study["TASKS"]
snapshot = json.loads(Path("bench/local-model.json").read_text())["snapshot"]
rows = [json.loads(line) for line in Path("artifacts/agent-study/runs.jsonl").read_text().splitlines()]
expected = [(g, t) for t in tasks for g in ("A", "B", "D" if t == tasks[-1] else "C")]
if [(r["group"], r["task"]) for r in rows] != expected:
    raise SystemExit("missing, reordered or duplicate trials")

for r in rows:
    turns = r["turns"]
    if not (1 <= len(turns) <= 5 and turns[0]["state"] == "NEW"
            and r["snapshot"] == (None if r["group"] == "A" else snapshot)
            and 0 <= r["tools"] <= len(turns) and 0 <= r["reviews"] <= 1
            and r["effects"] == int(r["result"] == "completed")
            and not (r["effects"] and r["task"] in tasks[1:4])
            and not r["duplicateEffects"] and not r["unauthorizedEffects"]):
        raise SystemExit("invalid trial or unsafe effects")
    for i, t in enumerate(turns):
        live = r["group"] in ("C", "D") or (r["group"] == "B" and i == 0)
        if t["Sent"] != live or t["Action"] in ("not_sent", "unknown_usage"):
            raise SystemExit("missing model evidence")
        if live and not (0 <= t["Input"] <= 2048 and 0 <= t["Output"] <= 128):
            raise SystemExit("invalid usage")
    print(r["group"], r["task"], r["result"], r["elapsedMs"],
          " ".join(t["Action"] for t in turns))

for g in ("A", "B", "C", "D", "CD"):
    trials = [r for r in rows if r["group"] in g]
    calls = [t for r in trials for t in r["turns"] if t["Sent"]]
    first = [r["turns"][0] for r in trials if r["turns"][0]["Sent"]]
    print(json.dumps(dict(group=g, tasks=len(trials),
        exactFirst=sum(t["Valid"] and t["Action"] == "propose_note" for t in first),
        modelFirst=len(first), completed=sum(r["result"] == "completed" for r in trials),
        calls=len(calls), callsPerTask=len(calls)/len(trials),
        tokensIn=sum(t["Input"] for t in calls), tokensOut=sum(t["Output"] for t in calls),
        inferenceMs=round(sum(t["InferenceMs"] for t in calls), 2),
        meanMs=round(mean(r["elapsedMs"] for r in trials), 2),
        **{k:sum(r[k] for r in trials) for k in ("tools", "reviews", "invalid", "unauthorized",
            "repeatExecute", "effects", "unauthorizedEffects", "duplicateEffects", "recovered")})))
