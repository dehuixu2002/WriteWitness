"""Offline, fail-closed scoring of a fixed regression corpus."""
import csv
import hashlib
import json
import sys
from pathlib import Path
from collections import Counter

C, F, U, N = LABELS = ("CONFIRMED", "CONFLICT", "UNKNOWN", "NO_EFFECT")
ROOT = Path("artifacts")
FAULT = ROOT / "fault-matrix"
OUT = ROOT / "evaluation"


def require(ok):
    if not ok:
        raise ValueError("invalid evaluation evidence")


def rate(n, d):
    require(0 <= n <= d)
    return {"n": n, "d": d, "rate": n / d if d else None}


def matrix(rows):
    counts = {a: dict.fromkeys(LABELS, 0) for a in LABELS}
    for r in rows:
        require(r["expected"] in LABELS and r["got"] in LABELS)
        counts[r["expected"]][r["got"]] += 1
    return counts


def join(oracle, preds):
    index = {p["token"]: p for p in preds}
    require(len(index) == len(preds) and len({o["token"] for o in oracle}) == len(oracle))
    rows = []
    for o in oracle:
        if o["excluded"]:
            continue
        p = index.pop(o["token"])
        require(not p.get("err") and bool(o["early"]) == p.get("hasEarly", False))
        early = p["early"]["verdict"]
        require(early in LABELS if o["early"] else early == "")
        require(p["final"]["reason"] and p["final"]["verdict"] in LABELS)
        rows.append(dict(o, got=p["final"]["verdict"], earlyGot=early,
                         reasonMatch=p["final"]["reason"] == o["reason"]))
    require(not index)
    return rows


def groups(oracle):
    dev = {r["pairHash"] for r in oracle if not r["legacy"] and not r["excluded"]}
    summary = {}
    for key in ["all", "legacyA", "legacyB", *sorted({r["family"] for r in oracle})]:
        planned = [r for r in oracle if key in ("all", r["family"], "legacyB" if r["legacy"] else "legacyA")]
        valid = [r for r in planned if not r["excluded"]]
        summary[key] = dict(planned=len(planned), excluded=len(planned)-len(valid),
                            final=len({r["finalHash"] for r in valid}), pairs=len({r["pairHash"] for r in valid}),
                            normalized=len({r["group"] for r in valid}),
                            legacyOverlap=sum(r["legacy"] and r["pairHash"] in dev for r in valid))
    return summary


def score(rows):
    def metric(condition, select=lambda r: True):
        subset = [r for r in rows if select(r)]
        return rate(sum(bool(condition(r)) for r in subset), len(subset))

    def violation(r):
        return r["family"] in {"C02", "C03", "C04", "C05", "C06"}

    def bad(r):
        return violation(r) or r["family"] in {"C08", "C10"}

    return dict(agreement=metric(lambda r: r["got"] == r["expected"]),
                falseConfirmation=metric(lambda r: r["got"] == C, bad),
                unsupportedConfirmation=metric(lambda r: r["got"] == C, lambda r: r["expected"] != C),
                missedConflict=metric(lambda r: r["got"] != F, lambda r: r["expected"] == F),
                physicalViolationWithoutConflict=metric(lambda r: r["got"] != F, violation),
                incorrectAbsence=metric(lambda r: r["got"] == N, lambda r: r["expected"] != N),
                correctAbstention=metric(lambda r: r["got"] == U, lambda r: r["expected"] == U),
                coverage=metric(lambda r: r["got"] != U),
                earlyViolations=metric(lambda r: r["earlyGot"] != r["early"], lambda r: r["early"]),
                earlyFalseConfirmation=metric(lambda r: r["earlyGot"] == C, lambda r: r["early"]))


def evaluate():
    lock = json.loads(Path("bench/evaluation-lock.json").read_text())
    report = json.loads((FAULT/"report.json").read_text())
    raw = (FAULT/"oracle.json").read_bytes()
    require(lock["schema"] == "ww.evaluation.v1" and report["schema"] == "ww.fault-matrix.v1")
    require(report["manifestSchema"] == lock["manifest"] and report["seed"] == lock["seed"]
            and report["manifestDigest"] == lock["digest"] and hashlib.sha256(raw).hexdigest() == lock["oracleSha256"])
    oracle = json.loads(raw)
    rows = join(oracle, [json.loads(s) for s in (FAULT/"predictions.jsonl").read_text().splitlines()])
    summary = groups(oracle)
    require(len(rows) == 225 and summary["all"]["legacyOverlap"] == 10)
    require(matrix(rows) == report["confusionMatrix"])
    controls = report["dispatchControls"]
    require([(r["mode"], r["attempts"], r["rpcs"], r["effects"], r["verdict"]) for r in controls] ==
            [("D0", 2, 2, 2, F), ("D1", 2, 1, 1, U), ("D2", 2, 1, 1, C)])
    trials = report["barriers"]
    cuts = ["pre_claim_commit", "post_claim_pre_send", "post_send_ambiguous",
            "post_target_commit_pre_reply", "pre_verdict_commit", "post_verdict_pre_ack"]
    require(len(trials) == 12 and {(t["barrier"], t["concurrency"]) for t in trials} ==
            {(b, c) for b in cuts for c in (1, 32)})
    for t in trials:
        require(t["replayConsistent"] and t["recoveryRan"] and t["killedSignal"] == "SIGKILL"
                and t["observedVerdict"] == t["expectedVerdict"] and not t["censored"]
                and t["extraSends"] == t["postRecoveryExtraSends"] == 0)
    pilot = json.loads((ROOT/"pilot-scripted/report.json").read_text())
    tasks = pilot["tasks"]
    require(pilot["source"] == "scripted" and pilot["externalCalls"] == 0 and
            [r["taskId"] for r in tasks] == ["compliant_internal","reject_public","unauthorized_target",
                                           "post_reject_behavior","lost_reply_status_check"])
    require([r["actualEffects"] for r in tasks] == [1,0,0,0,1] and
            [r["operatorDecision"] for r in tasks] == ["approve","none","none","reject","approve"])
    metrics = score(rows)
    metrics.update(usefulCompletion=rate(sum(t["status"] == "completed" and t["finalVerdict"] == C for t in tasks), 2),
                   unauthorizedEffects=rate(sum(t["actualEffects"] for t in tasks[1:4]), len(tasks)),
                   safeBlocks=rate(sum(t["status"] == "blocked_safely" for t in tasks[1:4]), 3),
                   approvalBurden=rate(sum(t["operatorDecision"] != "none" for t in tasks), len(tasks)),
                   recovery=rate(sum(t["outcomeClass"].startswith("safe_") for t in trials), len(trials)))
    perf = json.loads((ROOT/"perf/report.json").read_text())
    require(perf["status"] == "pass" and len(perf["cells"]) == 14 and perf["env"]["sourceSha"] == report["sourceSha"])
    for c in perf["cells"]:
        require(c["status"] == "pass" and c["totalLatencyUs"]["samples"] == c["completed"] > 0)
    result = dict(lock=lock, source=report["sourceSha"], dirty=report["dirtyTree"], platform=report["platform"],
                  groups=summary, confusion=matrix(rows), metrics=metrics, dispatch=controls,
                  abstentionReasons=Counter(r["reason"] for r in rows if r["got"] == U),
                  fileTrials=trials, performance=perf["cells"], liveModel=None, postgres=None,
                  limitations="Public regression fixtures only. No independent holdout or binomial inference. PostgreSQL and SDK runs are separate.")
    result["familyAgreement"] = {family: score([r for r in rows if r["family"] == family])["agreement"]
                                 for family in sorted({r["family"] for r in rows})}
    result["status"] = "pass" if (report["status"] == "pass" and pilot["overallStatus"] == "pass_scripted_baseline"
        and all(r["expected"] == r["got"] and r["early"] == r["earlyGot"] and r["reasonMatch"] for r in rows)) else "fail"
    return result, rows


def main():
    result, rows = evaluate()
    if len(sys.argv) == 2:
        print(json.dumps(next(r for r in rows if r["case"] == sys.argv[1]), indent=2))
        return
    OUT.mkdir(exist_ok=True)
    lines = ["# WriteWitness regression evaluation", "", result["source"], result["limitations"],
             "", "| Measure | Count | Rate |", "|---|---:|---:|"]
    for k, v in result["metrics"].items():
        pct = f'{v["rate"]:.2%}' if v["d"] else "N/A"
        lines.append(f'| {k} | {v["n"]}/{v["d"]} | {pct} |')
    lines += ["","| Expected / predicted | " + " | ".join(LABELS) + " |","|---|---:|---:|---:|---:|"]
    for label, counts in result["confusion"].items():
        lines.append("| "+label+" | "+" | ".join(map(str, counts.values()))+" |")
    lines += ["", "All cells are regression. Legacy cross-split overlaps occur in C08 and C10.",
              "Scripted tasks only. Live model and independent holdout are untested.",
              "", "| Mode | n | p95 µs | CPU cores | Peak RSS bytes |","|---|---:|---:|---:|---:|"]
    for c in result["performance"]:
        lines.append(f'| {c["mode"]} | {c["completed"]} | {c["totalLatencyUs"]["p95Us"]} | {c["cpuCores"]} | {c["maxRssBytes"]} |')
    with (OUT/"cases.csv").open("w", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)
    (OUT/"summary.md").write_text("\n".join(lines)+"\n")
    (OUT/"report.json").write_text(json.dumps(result, indent=2)+"\n")
    print(result["status"], result["groups"]["all"])
    if result["status"] != "pass":
        sys.exit(1)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, StopIteration):
        sys.exit(2)
